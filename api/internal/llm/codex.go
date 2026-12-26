package llm

import (
	"bufio"
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

// CodexCLI locates OpenAI's Codex command-line tool and its sign-in. Both come
// from the server's environment only (CODEX_BIN, CODEX_HOME), never from the
// admin console: a console that could name the program to run would be a shell.
type CodexCLI struct {
	Bin  string // "" → codex on PATH
	Home string // the folder `codex login` wrote auth.json to; "" → ~/.codex

	test *codexTest // points the real program at a local fake server
}

type codexTest struct {
	config, provider string   // lines added to config.toml: at the top, and to each provider
	env              []string // added to the child's
}

// CodexStatus is what the admin console shows about the CLI on the server.
type CodexStatus struct {
	Found    bool   `json:"found"`
	Version  string `json:"version"` // "0.180.0"; "" when it doesn't say
	SignedIn bool   `json:"signedIn"`
	Error    string `json:"error"` // what to do next, "" when ready
}

// codexWire makes each model call with one short-lived `codex app-server`
// child, spoken to in JSON-RPC lines over its pipes.
//
// Codex is an agent with a shell, file, web and MCP tools, and Foretrade's
// prompts hold web pages anyone can write. So a call never uses that agent. It
// starts a thread with isolatedDynamicTools, which holds only the
// instructions and function tools given here, hands it the conversation as
// Responses items and takes the raw output items of one model response. Then
// the child is stopped: Foretrade runs its own tools and starts the next call.
// `codex exec` can't do this: it takes no function tools and keeps some of its
// own whatever is turned off.
//
// The walls, each enough to keep a prompt from running or reading anything:
//   - the thread has no built-in tools. The CLI must confirm that in its reply,
//     before any of the conversation is sent (else it is too old to be used);
//   - any sign of a built-in tool at work ends the call (allowed);
//   - the features behind those tools are off, approvals are never given and
//     the sandbox is read-only (codexConfig);
//   - the child's environment is a short list without Foretrade's secrets, its
//     PATH holds no programs, its working folder is empty and its Codex home
//     is a private one without the owner's config, rules, skills or servers;
//   - a child sees one conversation and is stopped. One may be started before
//     it is needed (spare), but none is used twice.
type codexWire struct {
	cli   CodexCLI
	model string // "" → Codex's own default
}

var ( // tests shorten them
	codexReady = 30 * time.Second       // for each answer before the model is asked
	codexIdle  = 6 * time.Minute        // without a message during the model call: Codex gives up on a silent stream after 5
	codexTail  = 250 * time.Millisecond // after an answer, for the plan's limits, which Codex reports last
)

const (
	codexGrace = 2 * time.Second // to finish saving a refreshed sign-in once told to stop

	maxCodexOut = 32 << 20 // bytes read from one child, besides the conversation it echoes
	maxCodexErr = 4 << 10  // bytes kept of its stderr
)

// codexConfig is the private home's config.toml. Unknown keys and features are
// only warned about, so a newer CLI that renames one still starts; what keeps
// tools out then is the thread's isolation, which is checked on every call.
//
// The provider entries are Codex's own OpenAI provider with plain HTTP and
// known retries: base URL and headers follow from the sign-in.
const codexConfig = `# Written by Foretrade, which runs Codex only as a model: anything it could run, read or fetch with is off.
approval_policy = "never"
sandbox_mode = "read-only"
web_search = "disabled"
cli_auth_credentials_store = "file"
check_for_update_on_startup = false
model_provider = "foretrade"
%s
[analytics]
enabled = false

[history]
persistence = "none"

[agents]
enabled = false

[features]
%s
[model_providers.foretrade]
name = "OpenAI"
wire_api = "responses"
requires_openai_auth = true
supports_websockets = false
request_max_retries = 2
stream_max_retries = 0
%[3]s
[model_providers.foretrade-once]
name = "OpenAI"
wire_api = "responses"
requires_openai_auth = true
supports_websockets = false
request_max_retries = 0
stream_max_retries = 0
%[3]s`

// codexOff are the features turned off: each tool, each way to reach beyond
// the prompt, background work at start, and reconnecting without end.
var codexOff = strings.Fields(`shell_tool unified_exec shell_snapshot code_mode_host view_image apps plugins remote_plugin
	plugin_sharing browser_use browser_use_external browser_use_full_cdp_access in_app_browser computer_use
	image_generation hooks memories goals sleep_tool tool_suggest skill_mcp_dependency_install
	workspace_dependencies daemon_auto_start daemon_updates statsig_gates unbounded_connection_retries
	enable_request_compression`)

// codexEnv are the only variables a child gets from Foretrade's environment:
// how to reach the network, nothing secret of Foretrade's.
var codexEnv = []string{"HTTPS_PROXY", "https_proxy", "HTTP_PROXY", "http_proxy", "ALL_PROXY", "all_proxy", "NO_PROXY", "no_proxy",
	"SSL_CERT_FILE", "SSL_CERT_DIR", "CODEX_CA_CERTIFICATE"}

const codexSignIn = "Run `codex login` on the server, as the user that runs Foretrade; with Docker, `docker compose run --rm codex login --device-auth`"

// What an admin can do about a CLI that isn't ready. Nothing was sent to the
// provider yet, so each counts as a rejection, not as an unknown outcome.
var (
	errCodexMissing = &ProviderError{Msg: "the Codex CLI wasn't found. Install it on the server (npm install -g @openai/codex) or set " +
		"CODEX_BIN to its full path; with Docker, add compose.codex.yaml (README, \"Codex CLI\")"}
	errCodexLauncher = &ProviderError{Msg: "the codex command on this server is a launcher script. Set CODEX_BIN to the native program " +
		"it starts (…/vendor/<platform>/bin/codex in the @openai/codex package)"}
	errCodexSignedOut = &ProviderError{Problem: ProblemSignIn, Msg: "Codex isn't signed in. " + codexSignIn}
	errCodexOld       = &ProviderError{Msg: "this Codex CLI is too old to run without its own tools, so Foretrade won't use it. " +
		"Update it to 0.180.0 or newer (npm install -g @openai/codex@latest)"}
)

func (w *codexWire) turn(ctx context.Context, c *call, onEvent func(Event) error, onRaw func()) (reply, error) {
	r, err := w.run(ctx, c, onEvent, onRaw)
	var cb callbackError
	if errors.As(err, &cb) {
		return reply{}, cb.err // the caller's own error, e.g. client went away
	}
	if err != nil {
		return reply{}, upstream("codex", err)
	}
	return r, nil
}

func (w *codexWire) run(ctx context.Context, c *call, onEvent func(Event) error, onRaw func()) (reply, error) {
	input, err := responsesInput(c.turns, true) // Codex takes no input_file
	if err != nil {
		return reply{}, err
	}
	items, err := jsonBody(input)
	if err != nil {
		return reply{}, err
	}
	note, auth, background := w.cli.note(), w.cli.signedInAt(), priorityOf(ctx).background
	if background {
		if err := note.paused(); err != nil {
			return reply{}, err // nothing is started only to be refused
		}
	}
	echo := 4 * int64(len(items)) // the echo repeats the items, and may escape them
	p, spared, err := w.cli.start(ctx, echo, background)
	if err != nil {
		return reply{}, err
	}
	defer func() { p.stop() }()
	thread, err := p.open(ctx, w.thread(c, p.cmd.Dir))
	if err != nil && spared && ctx.Err() == nil { // it went bad while it waited, and was given nothing yet
		p.stop()
		if p, err = w.cli.startNew(ctx, echo, background); err != nil {
			return reply{}, err
		}
		thread, err = p.open(ctx, w.thread(c, p.cmd.Dir))
	}
	if err != nil {
		return reply{}, err
	}
	if len(c.tools) > 0 { // a tool loop: the next step comes as soon as this one's tools have run
		w.cli.warmUp()
	}
	// From here on errors never quote Codex's own wording of a refusal to parse
	// or its stderr: both may hold parts of the conversation.
	go p.send("3", "thread/inject_items", obj{"threadId": thread, "items": items}) // not waited for: the echo must be read meanwhile
	if _, err := p.answer(ctx, "3"); err != nil {
		return reply{}, private(err, "the conversation")
	}
	start := obj{"threadId": thread, "input": []obj{}} // the last injected item is the user's or a tool result: nothing to add
	if c.effort != "" {
		start["effort"] = c.effort
	}
	p.send("4", "turn/start", start)
	r, err := p.reply(ctx, onEvent, onRaw, note.limits)
	note.outcome(err, auth)
	return r, private(err, "the request")
}

// thread is the isolated thread's description. There is no token ceiling to
// give (c.maxTokens): Codex has none, like the ChatGPT plan's own route.
func (w *codexWire) thread(c *call, dir string) obj {
	tools := []obj{}
	for _, t := range c.tools {
		tools = append(tools, obj{"type": "function", "name": t.Name, "description": t.Description, "inputSchema": t.Schema})
	}
	thread := obj{"isolatedDynamicTools": true, "dynamicTools": tools, "environments": []string{}, "ephemeral": true, "cwd": dir,
		"sandbox": "read-only", "approvalPolicy": "never", "experimentalRawEvents": true, "modelProvider": "foretrade",
		"baseInstructions": c.system, "developerInstructions": ""} // an isolated thread wants both spelled out, even empty
	if c.noRetries {
		thread["modelProvider"] = "foretrade-once"
	}
	if w.model != "" {
		thread["model"] = w.model
	}
	return thread
}

// hello starts the session. Its answer is read later (answer "1").
func (p *codexChild) hello() {
	p.send("1", "initialize", obj{"clientInfo": obj{"name": "foretrade", "title": "Foretrade", "version": "1"},
		"capabilities": obj{"experimentalApi": true}})
}

// open starts the isolated thread, and returns its id.
func (p *codexChild) open(ctx context.Context, thread obj) (string, error) {
	if _, err := p.answer(ctx, "1"); err != nil {
		return "", err
	}
	p.send("", "initialized", nil)
	p.send("2", "thread/start", thread)
	res, err := p.answer(ctx, "2")
	if err != nil {
		return "", err
	}
	var started struct {
		Isolated bool `json:"isolatedDynamicTools"`
		Thread   struct {
			ID string `json:"id"`
		} `json:"thread"`
	}
	if json.Unmarshal(res, &started) != nil || !started.Isolated || started.Thread.ID == "" {
		return "", errCodexOld // it ignored the flag: this thread has a shell
	}
	return started.Thread.ID, nil
}

// reply reads one model response: text as it streams, then the raw output
// items when the response is complete. Codex would go on to wait for tool
// results; the caller stops it instead. onLimits gets each report of how much of
// the plan is used.
func (p *codexChild) reply(ctx context.Context, onEvent func(Event) error, onRaw func(), onLimits func(json.RawMessage)) (reply, error) {
	raw := func() {
		if onRaw != nil {
			onRaw()
		}
	}
	var s responsesStream
	turn := "" // set by turn/started, which comes before any of the turn's items
	for {
		m, err := p.next(ctx, codexIdle)
		if err != nil {
			return reply{}, err
		}
		if m.Error != nil {
			return reply{}, m.Error
		}
		var ev struct {
			TurnID string          `json:"turnId"`
			Delta  json.RawMessage `json:"delta"`
			Item   json.RawMessage `json:"item"`
			Error  *codexFailure   `json:"error"`
			Turn   struct {
				ID    string        `json:"id"`
				Error *codexFailure `json:"error"`
			} `json:"turn"`
		}
		switch m.Method {
		case "account/rateLimits/updated":
			onLimits(m.Params)
			continue
		case "turn/started", "turn/completed", "error", "item/started", "item/agentMessage/delta", "rawResponseItem/completed", "rawResponse/completed":
			if json.Unmarshal(m.Params, &ev) != nil {
				return reply{}, errors.New("Codex sent a message Foretrade can't read")
			}
		default:
			continue
		}
		if ev.TurnID != "" && ev.TurnID != turn {
			continue // the echo of the injected conversation
		}
		switch m.Method {
		case "turn/started":
			turn = ev.Turn.ID
		case "item/started": // reasoning, a message or a call has begun
			raw()
		case "item/agentMessage/delta":
			raw()
			var text string
			if json.Unmarshal(ev.Delta, &text) != nil {
				return reply{}, errors.New("Codex sent a message Foretrade can't read")
			}
			s.text.WriteString(text)
			if err := emit(onEvent, text); err != nil {
				return reply{}, err
			}
		case "rawResponseItem/completed":
			var item struct{ Type, Role string }
			_ = json.Unmarshal(ev.Item, &item) // unreadable: no type, refused below
			switch item.Type {
			case "message", "reasoning", "function_call":
				if item.Role == "" || item.Role == "assistant" {
					raw()
					s.items = append(s.items, indexed{len(s.items), ev.Item})
				}
			case "additional_tools", "function_call_output": // the request's own parts, and Codex's "unsupported call" to a made-up tool name
			default:
				raw()
				return reply{}, fmt.Errorf("the model used something Foretrade didn't offer it (%s)", clip(item.Type))
			}
		case "rawResponse/completed":
			raw()
			s.done, s.stop = true, stopEnd
			if s.text.Len() == 0 { // nothing streamed: the finished message is the first sight of the text
				s.text.WriteString(outputText(s.items))
				if err := emit(onEvent, s.text.String()); err != nil {
					return reply{}, err
				}
			}
			p.tail(onLimits)
			return s.reply()
		case "error": // also one it would retry: that would repeat what was streamed
			return reply{}, ev.Error.err()
		case "turn/completed":
			return reply{}, ev.Turn.Error.err()
		}
	}
}

// tail reads on for the report of the plan's limits, which follows an answer
// within a millisecond, on its own time: the answer doesn't wait for it.
func (p *codexChild) tail(onLimits func(json.RawMessage)) {
	p.lingers = true
	go func() {
		defer p.end()
		for end := time.Now().Add(codexTail); time.Now().Before(end); {
			m, err := p.next(context.Background(), time.Until(end))
			if err != nil || m.Method == "turn/completed" {
				return
			}
			if m.Method == "account/rateLimits/updated" {
				onLimits(m.Params)
				return
			}
		}
	}()
}

// outputText is the text of the message items.
func outputText(items []indexed) string {
	var sb strings.Builder
	for _, it := range items {
		var m struct {
			Type    string `json:"type"`
			Content []struct {
				Text string `json:"text"`
			} `json:"content"`
		}
		if json.Unmarshal(it.item, &m) == nil && m.Type == "message" {
			for _, c := range m.Content {
				sb.WriteString(c.Text)
			}
		}
	}
	return sb.String()
}

// codexFailure is Codex's report of a failed model call.
type codexFailure struct {
	Message string          `json:"message"`
	Info    json.RawMessage `json:"codexErrorInfo"` // "usageLimitExceeded", or {"httpConnectionFailed": {"httpStatusCode": 401}}
}

// err is what the failure means for an admin. A ProviderError is a rejection
// by OpenAI; anything else may have reached the model.
func (f *codexFailure) err() error {
	if f == nil {
		return errors.New("Codex ended the call without a model response")
	}
	var code string
	var status int
	if json.Unmarshal(f.Info, &code) != nil {
		var kinds map[string]struct {
			HTTPStatusCode int `json:"httpStatusCode"`
		}
		_ = json.Unmarshal(f.Info, &kinds) // unknown shape: the message says it
		for k, v := range kinds {
			code, status = k, v.HTTPStatusCode
		}
	}
	msg, rejected := f.Message, status != 0
	var body struct {
		Detail string `json:"detail"`
	}
	if json.Unmarshal([]byte(msg), &body) == nil && body.Detail != "" {
		msg, rejected = body.Detail, true // the ChatGPT plan's own error body, passed on as text
	}
	msg = clip(msg)
	switch {
	case code == "unauthorized" || status == 401:
		return &ProviderError{Status: 401, Problem: ProblemSignIn, Msg: "OpenAI refused Codex's sign-in. " + codexSignIn}
	case strings.HasSuffix(code, "LimitExceeded"):
		return &ProviderError{Status: status, Code: code, Problem: ProblemLimit, Msg: "the account Codex is signed in with has reached its limit: " + msg}
	case code == "modelNotFound" || strings.Contains(msg, "model is not supported"):
		return &ProviderError{Status: status, Code: "modelNotFound", Problem: ProblemModel, Msg: strings.TrimSuffix(msg, ".") + ". Choose another model, or leave it empty for Codex's own default."}
	case rejected || code != "" && code != "other" && !strings.HasPrefix(code, "http") && !strings.HasPrefix(code, "response"):
		return &ProviderError{Status: status, Code: strings.TrimPrefix(code, "other"), Msg: msg}
	}
	return errors.New("Codex lost its connection to OpenAI: " + msg)
}

func upperFirst(s string) string { return strings.ToUpper(s[:1]) + s[1:] }

// models lists what the signed-in account may use, as the CLI's own picker
// does, its default first; without an answer, the catalogue built into the CLI.
func (w *codexWire) models(ctx context.Context) ([]ModelInfo, error) {
	models, err := w.accountModels(ctx)
	if err == nil && len(models) > 0 {
		return models, nil
	}
	var pe *ProviderError
	if ctx.Err() != nil || errors.As(err, &pe) && !errors.As(err, new(*codexRefusal)) { // missing, signed out: no use in asking again
		return nil, upstream("codex", err)
	}
	return w.bundledModels(ctx)
}

func (w *codexWire) accountModels(ctx context.Context) ([]ModelInfo, error) {
	p, _, err := w.cli.start(ctx, 0, false)
	if err != nil {
		return nil, err
	}
	defer p.stop()
	if _, err := p.answer(ctx, "1"); err != nil {
		return nil, err
	}
	p.send("", "initialized", nil)
	p.send("2", "model/list", obj{"modelProvider": "foretrade", "limit": 100})
	res, err := p.answer(ctx, "2")
	if err != nil {
		return nil, err
	}
	var list struct {
		Data []struct {
			Model, DisplayName, Description string
			Hidden, IsDefault               bool
			SupportedReasoningEfforts       []struct{ ReasoningEffort string }
		}
	}
	if err := json.Unmarshal(res, &list); err != nil {
		return nil, err
	}
	var models []ModelInfo
	for _, m := range list.Data {
		if m.Hidden || m.Model == "" {
			continue
		}
		info := ModelInfo{ID: m.Model, Label: cmp.Or(m.DisplayName, m.Model)}
		if m.Description != "" {
			info.Label += ": " + strings.TrimSuffix(clip(m.Description), ".")
		}
		if m.IsDefault {
			info.Label += " (Codex's default)"
		}
		for _, e := range m.SupportedReasoningEfforts {
			info.Efforts = append(info.Efforts, e.ReasoningEffort)
		}
		models = append(models, info)
	}
	return models, nil
}

// bundledModels lists the catalogue built into the CLI, without a network call.
func (w *codexWire) bundledModels(ctx context.Context) ([]ModelInfo, error) {
	out, _, err := w.cli.output(ctx, "debug", "models", "--bundled")
	var exit *exec.ExitError
	if err != nil && !errors.As(err, &exit) {
		return nil, upstream("codex", err)
	}
	var list struct {
		Models []struct {
			Slug        string `json:"slug"`
			DisplayName string `json:"display_name"`
			Visibility  string `json:"visibility"`
		} `json:"models"`
	}
	if exit != nil || json.Unmarshal(out, &list) != nil {
		return nil, upstream("codex", errors.New("this Codex CLI can't list its models: type a model id, or leave it empty for Codex's own default"))
	}
	var models []ModelInfo
	for _, m := range list.Models {
		if m.Visibility == "list" {
			models = append(models, ModelInfo{ID: m.Slug, Label: cmp.Or(m.DisplayName, m.Slug)})
		}
	}
	return models, nil
}

// Status looks for the CLI and its sign-in. It runs `codex login status`, which
// needs no network and only looks at the file, when both are there; a refusal
// by OpenAI since then is told too.
func (cli CodexCLI) Status(ctx context.Context) CodexStatus {
	path, err := cli.path()
	if err != nil {
		return CodexStatus{Error: sentence(err)}
	}
	st := CodexStatus{Found: true}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	version := exec.Command(path, "--version") // without a home: there is none before the sign-in
	version.Dir, version.Env = "/", []string{"CODEX_HOME=/nonexistent", "HOME=/nonexistent", "PATH=/nonexistent"}
	ownGroup(version)
	if out, _, err := printed(ctx, version); err == nil { // "codex-cli 0.180.0"
		if f := strings.Fields(string(out)); len(f) > 1 {
			st.Version = clip(f[1])
		}
	}
	_, text, err := cli.output(ctx, "login", "status")
	var exit *exec.ExitError
	switch {
	case err == nil:
		st.SignedIn = true
		if at := cli.note().refusal(cli.signedInAt()); !at.IsZero() {
			st.Error = "OpenAI refused this sign-in on " + at.UTC().Format("2 Jan at 15:04 UTC") + ". " + codexSignIn + "."
		}
	case !errors.As(err, &exit) || strings.Contains(text, "Not logged in"):
		if exit != nil {
			err = errCodexSignedOut
		}
		st.Error = sentence(err)
	default: // its own words may quote the file
		st.Error = "The Codex sign-in (auth.json) can't be read. " + codexSignIn + "."
	}
	return st
}

// sentence makes an error's text one for the console.
func sentence(err error) string {
	return upperFirst(strings.TrimSuffix(err.Error(), ".")) + "."
}

// path is the native codex program. npm puts a Node.js launcher on PATH, which
// would look for node on the child's PATH; the program it starts is used
// instead.
func (cli CodexCLI) path() (string, error) {
	path, err := exec.LookPath(cmp.Or(cli.Bin, "codex"))
	if err == nil {
		path, err = filepath.Abs(path)
	}
	if err == nil {
		path, err = filepath.EvalSymlinks(path)
	}
	if err != nil {
		return "", errCodexMissing
	}
	if filepath.Ext(path) == ".js" {
		root := filepath.Dir(filepath.Dir(path)) // the @openai/codex package; its platform package is inside or beside it
		for _, dir := range []string{"node_modules/@openai/codex-*", "../codex-*", "."} {
			if found, _ := filepath.Glob(filepath.Join(root, dir, "vendor", "*", "bin", "codex")); len(found) > 0 {
				return found[0], nil // npm installs only this machine's platform
			}
		}
		return "", errCodexLauncher
	}
	f, err := os.Open(path)
	if err != nil {
		return path, nil // executable but not readable: starting it will tell
	}
	defer f.Close()
	head, _ := io.ReadAll(io.LimitReader(f, 4<<10))
	if bytes.HasPrefix(head, []byte("#!")) && bytes.Contains(head, []byte("codex.js")) {
		return "", errCodexLauncher // pnpm's shell launcher
	}
	return path, nil
}

// owner is the owner's Codex home.
func (cli CodexCLI) owner() (string, error) {
	owner := cli.Home
	if owner == "" {
		user, err := os.UserHomeDir()
		if err != nil {
			return "", &ProviderError{Msg: "set CODEX_HOME to the folder `codex login` uses: this server's user has no home folder"}
		}
		owner = filepath.Join(user, ".codex")
	}
	return filepath.Abs(owner)
}

var codexHomeMu sync.Mutex // one goroutine at a time writes the private home

// home prepares the Codex home a child gets: a private folder inside the
// owner's, holding codexConfig and a link to the owner's auth.json. The
// owner's own config, AGENTS.md, rules, skills and MCP servers stay out, and a
// sign-in Codex refreshes is written through the link, so `codex` on the
// command line and Foretrade share it.
func (cli CodexCLI) home() (string, error) {
	owner, err := cli.owner()
	if err != nil {
		return "", err
	}
	auth := filepath.Join(owner, "auth.json")
	if _, err := os.Stat(auth); errors.Is(err, fs.ErrNotExist) {
		return "", errCodexSignedOut // checked first, so an unused provider creates nothing
	}
	codexHomeMu.Lock()
	defer codexHomeMu.Unlock()
	dir := filepath.Join(owner, "foretrade")
	if err := cli.prepare(dir, auth); err != nil {
		return "", &ProviderError{Msg: fmt.Sprintf("Codex's folder must be writable by the user that runs Foretrade: %v", err)}
	}
	return dir, nil
}

func (cli CodexCLI) prepare(dir, auth string) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	conf := filepath.Join(dir, "config.toml")
	extra := cmp.Or(cli.test, &codexTest{})
	want := fmt.Sprintf(codexConfig, extra.config, strings.Join(codexOff, " = false\n")+" = false\n", extra.provider)
	if have, err := os.ReadFile(conf); err != nil || string(have) != want {
		tmp := conf + "." + strconv.Itoa(os.Getpid()) // renamed into place: a child starting now reads the old one or the new one
		if err := os.WriteFile(tmp, []byte(want), 0o600); err != nil {
			return err
		}
		if err := os.Rename(tmp, conf); err != nil {
			return err
		}
	}
	link := filepath.Join(dir, "auth.json")
	li, err := os.Lstat(link)
	if err == nil && li.Mode()&fs.ModeSymlink != 0 {
		return nil
	}
	if err == nil {
		// A Codex that saves by renaming replaced the link with the refreshed
		// sign-in, the only one still valid, unless the owner signed in again since.
		if oi, statErr := os.Stat(auth); statErr == nil && oi.ModTime().After(li.ModTime()) {
			err = os.Remove(link)
		} else {
			err = os.Rename(link, auth)
		}
		if err != nil {
			return err
		}
	}
	return os.Symlink(filepath.Join("..", "auth.json"), link)
}

// command is codex with args in its private home: nothing of Foretrade's
// environment but codexEnv, no programs on PATH, its own process group.
func (cli CodexCLI) command(args ...string) (*exec.Cmd, error) {
	path, err := cli.path()
	if err != nil {
		return nil, err
	}
	home, err := cli.home()
	if err != nil {
		return nil, err
	}
	cmd := exec.Command(path, args...)
	cmd.Dir = home
	cmd.Env = append([]string{"CODEX_HOME=" + home, "HOME=" + home, "PATH=/nonexistent", "RUST_LOG=off"}, cmp.Or(cli.test, &codexTest{}).env...)
	for _, k := range codexEnv {
		if v := os.Getenv(k); v != "" {
			cmd.Env = append(cmd.Env, k+"="+v)
		}
	}
	ownGroup(cmd)
	return cmd, nil
}

// output runs a codex command that ends by itself and returns its stdout, and
// all it printed as text.
func (cli CodexCLI) output(ctx context.Context, args ...string) ([]byte, string, error) {
	cmd, err := cli.command(args...)
	if err != nil {
		return nil, "", err
	}
	return printed(ctx, cmd)
}

func printed(ctx context.Context, cmd *exec.Cmd) ([]byte, string, error) {
	out, stderr := &head{left: maxCodexOut}, &head{left: maxCodexErr}
	cmd.Stdout, cmd.Stderr, cmd.WaitDelay = out, stderr, codexGrace
	if err := cmd.Start(); err != nil {
		return nil, "", notStarted(err)
	}
	unwatch := context.AfterFunc(ctx, func() { killGroup(cmd) })
	err := cmd.Wait()
	unwatch()
	if ctx.Err() != nil {
		err = fmt.Errorf("Codex didn't answer in time: %w", ctx.Err())
	}
	return out.buf.Bytes(), out.buf.String() + stderr.buf.String(), err
}

func notStarted(err error) error {
	return &ProviderError{Msg: fmt.Sprintf("the Codex CLI can't be started: %v. Set CODEX_BIN to the program for this machine", err)}
}

// head keeps the first left bytes written to it and drops the rest. The buffer
// isn't embedded: io.Copy would find its ReadFrom and pass the limit by.
type head struct {
	buf  bytes.Buffer
	left int
}

func (h *head) Write(b []byte) (int, error) {
	n := min(len(b), h.left)
	h.left -= n
	h.buf.Write(b[:n])
	return len(b), nil
}

// codexChild is one running app-server.
type codexChild struct {
	cmd     *exec.Cmd
	in      io.WriteCloser
	lines   chan []byte   // its messages; closed when stdout ends
	quit    chan struct{} // closed by stop: drop what still comes
	gone    chan struct{} // closed when the process group is dead and reaped
	out     *allowance
	stderr  *head // read only once gone
	stopped sync.Once
	lingers bool        // tail stops it
	overdue *time.Timer // set by stop
}

// start waits for a free slot and gives a child that was told hello: the
// spare (then spared), or a new `codex app-server` in an empty folder. echo is
// how much output to allow for the conversation's echo.
func (cli CodexCLI) start(ctx context.Context, echo int64, background bool) (p *codexChild, spared bool, err error) {
	if err := codexSlots.acquire(ctx, background); err != nil {
		return nil, false, err
	}
	if p = cli.takeSpare(echo); p == nil {
		p, err = cli.launch(echo, background)
		return p, false, err
	}
	p.holds(background)
	return p, true, nil
}

// startNew is start without the spare.
func (cli CodexCLI) startNew(ctx context.Context, echo int64, background bool) (*codexChild, error) {
	if err := codexSlots.acquire(ctx, background); err != nil {
		return nil, err
	}
	return cli.launch(echo, background)
}

// launch runs a new child in the slot just acquired.
func (cli CodexCLI) launch(echo int64, background bool) (*codexChild, error) {
	p, err := cli.spawn(echo)
	if err != nil {
		codexSlots.release(background)
		return nil, err
	}
	p.hello()
	p.holds(background)
	return p, nil
}

// holds gives the slot back once the child is gone.
func (p *codexChild) holds(background bool) {
	go func() {
		<-p.gone
		codexSlots.release(background)
	}()
}

func (cli CodexCLI) spawn(echo int64) (p *codexChild, err error) {
	cmd, err := cli.command("app-server")
	if err != nil {
		return nil, err
	}
	if cmd.Dir, err = os.MkdirTemp(cmd.Dir, "cwd-"); err != nil { // in the private home: no one else's files in the folders above it
		return nil, err
	}
	defer func() {
		if err != nil {
			_ = os.Remove(cmd.Dir)
		}
	}()
	p = &codexChild{cmd: cmd, lines: make(chan []byte), quit: make(chan struct{}), gone: make(chan struct{}), stderr: &head{left: maxCodexErr}}
	cmd.Stderr, cmd.WaitDelay = p.stderr, codexGrace
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if p.in, err = cmd.StdinPipe(); err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, notStarted(err)
	}
	p.out = &allowance{r: stdout}
	p.out.left.Store(maxCodexOut + echo)
	codexLive.Add(1)
	go p.watch(stdout)
	return p, nil
}

// watch hands on the child's messages until it ends or stop is called, then
// sees to it that nothing of it is left.
func (p *codexChild) watch(stdout io.Reader) {
	r := bufio.NewReaderSize(p.out, 64<<10)
read:
	for {
		line, err := r.ReadBytes('\n')
		if err != nil {
			break
		}
		select {
		case p.lines <- line:
		case <-p.quit:
			break read
		}
	}
	close(p.lines)
	p.end()
	_, _ = io.Copy(io.Discard, stdout) // until it has left: a full pipe would hold it up
	p.overdue.Stop()
	killGroup(p.cmd) // whatever it may have started; the group can't be another's before Wait
	_ = p.cmd.Wait()
	_ = os.RemoveAll(p.cmd.Dir)
	close(p.gone)
	codexLive.Add(-1)
}

// stop ends the child, unless tail is still reading from it and will.
func (p *codexChild) stop() {
	if !p.lingers {
		p.end()
	}
}

// end ends the child without waiting for it: it leaves by itself once its
// input ends, or is killed after the grace period.
func (p *codexChild) end() {
	p.stopped.Do(func() {
		close(p.quit)
		p.overdue = time.AfterFunc(codexGrace, func() { killGroup(p.cmd) })
		p.in.Close()
	})
}

// send writes one JSON-RPC message; id "" is a notification. A failed write
// needs no report: the child is gone, which the reader sees.
func (p *codexChild) send(id, method string, params any) {
	m := obj{"method": method}
	if id != "" {
		m["id"] = json.RawMessage(id)
	}
	if params != nil {
		m["params"] = params
	}
	if b, err := jsonBody(m); err == nil {
		_, _ = p.in.Write(append(b, '\n'))
	}
}

// codexMessage is a JSON-RPC response, notification or request from the child.
type codexMessage struct {
	ID     json.RawMessage `json:"id"`
	Method string          `json:"method"`
	Params json.RawMessage `json:"params"`
	Result json.RawMessage `json:"result"`
	Error  *codexRefusal   `json:"error"`
}

// codexRefusal is the CLI's own refusal of a request; nothing reached OpenAI.
type codexRefusal struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

func (e *codexRefusal) Error() string {
	return "the Codex CLI refused Foretrade's request (" + clip(e.Message) + "). Foretrade needs Codex 0.180.0 or newer"
}

func (e *codexRefusal) Unwrap() error { return &ProviderError{Msg: "refused by the Codex CLI"} }

// next is the child's next message, checked by allowed.
func (p *codexChild) next(ctx context.Context, limit time.Duration) (codexMessage, error) {
	var m codexMessage
	t := time.NewTimer(limit)
	defer t.Stop()
	select {
	case line, ok := <-p.lines:
		if !ok {
			return m, p.exited()
		}
		if json.Unmarshal(line, &m) != nil {
			return m, errors.New("Codex sent a message Foretrade can't read")
		}
		return m, m.allowed()
	case <-ctx.Done():
		return m, ctx.Err()
	case <-t.C:
		return m, fmt.Errorf("Codex didn't answer within %s", limit)
	}
}

// allowed refuses every sign of Codex acting as an agent: work items other
// than text, reasoning and Foretrade's own function tools, and any request
// (to approve a command, say) other than to run one of those.
func (m codexMessage) allowed() error {
	switch {
	case m.Method == "item/started":
		var p struct {
			Item struct {
				Type string `json:"type"`
			} `json:"item"`
		}
		_ = json.Unmarshal(m.Params, &p) // unreadable: no type, refused
		switch p.Item.Type {
		case "userMessage", "agentMessage", "reasoning", "dynamicToolCall":
			return nil
		}
		return fmt.Errorf("Codex was stopped: it began something Foretrade doesn't allow (%s)", clip(p.Item.Type))
	case m.Method != "" && len(m.ID) > 0 && m.Method != "item/tool/call":
		return fmt.Errorf("Codex was stopped: it asked for something Foretrade doesn't allow (%s)", clip(m.Method))
	}
	return nil
}

// answer reads up to the response to request id.
func (p *codexChild) answer(ctx context.Context, id string) (json.RawMessage, error) {
	for {
		m, err := p.next(ctx, codexReady)
		if err != nil {
			return nil, err
		}
		if m.Method == "" && string(m.ID) == id {
			if m.Error != nil {
				return nil, m.Error
			}
			return m.Result, nil
		}
	}
}

// exited is why the child's output ended early.
func (p *codexChild) exited() error {
	if p.out.left.Load() <= 0 {
		return errors.New("Codex sent more output than Foretrade accepts")
	}
	<-p.gone // at most the grace period: its output has ended already
	lines := strings.Split(strings.TrimSpace(p.stderr.buf.String()), "\n")
	return &codexExit{clip(lines[len(lines)-1])}
}

type codexExit struct{ stderr string }

func (e *codexExit) Error() string {
	return strings.TrimSuffix("Codex stopped before it answered: "+e.stderr, ": ")
}

// private drops Codex's own words from errors that come after it was given the
// conversation: they may quote it, and errors are logged.
func private(err error, what string) error {
	var refusal *codexRefusal
	var exit *codexExit
	switch {
	case errors.As(err, &refusal):
		return &ProviderError{Msg: fmt.Sprintf("the Codex CLI didn't accept %s (code %d). Foretrade needs Codex 0.180.0 or newer", what, refusal.Code)}
	case errors.As(err, &exit):
		return errors.New("Codex stopped before it answered")
	}
	return err
}
