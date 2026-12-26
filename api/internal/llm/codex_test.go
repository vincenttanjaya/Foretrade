package llm

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

// TestMain lets the test binary stand in for the codex program: the wire runs
// it with codex's own arguments. Its environment is cleared like the real
// one's, so it finds what to do beside the sign-in, in fake.json.
func TestMain(m *testing.M) {
	if len(os.Args) > 1 {
		switch os.Args[1] {
		case "--version": // asked without a home
			fmt.Println("codex-cli 0.180.0")
			os.Exit(0)
		case "app-server", "login", "debug":
			fakeCodex()
			os.Exit(0)
		}
	}
	os.Exit(m.Run())
}

// codexScript is what the fake codex does.
type codexScript struct {
	Turns  [][]string // messages sent after turn/start, one list per app-server started; TURN is the turn's id
	Old    bool       // ignores isolatedDynamicTools, like a CLI that doesn't know it
	Refuse string     // the method it answers with an error
	Die    string     // the method it exits at, with a word on stderr
	Hang   bool       // starts a grandchild, then ignores everything after turn/start, the end of its input too
	Flood  bool       // sends output without end after turn/start
	Login  string     // what `login status` prints
	Exit   int        // its exit status
	Models string     // what `debug models --bundled` prints
	List   string     // the answer to model/list; "" refuses, like a CLI that doesn't know it
	Usage  string     // the answer to account/rateLimits/read; "" refuses
	Who    string     // the account in account/read's answer
}

// codexSeen is what one app-server was given.
type codexSeen struct {
	Args, Env, Cwd []string // Cwd: the folder, then what is in it
	Config         string
	Auth           string // auth.json as read through the private home
	Got            []codexMessage
	PIDs           []int
}

func (s codexSeen) params(t *testing.T, method string) map[string]any {
	t.Helper()
	for _, m := range s.Got {
		if m.Method == method {
			var p map[string]any
			if err := json.Unmarshal(m.Params, &p); err != nil {
				t.Fatal(err)
			}
			return p
		}
	}
	t.Fatalf("no %s in %+v", method, s.Got)
	return nil
}

func fakeCodex() {
	home := os.Getenv("CODEX_HOME")
	owner := filepath.Dir(home)
	var sc codexScript
	if b, err := os.ReadFile(filepath.Join(owner, "fake.json")); err != nil || json.Unmarshal(b, &sc) != nil {
		fmt.Fprintln(os.Stderr, "no fake.json", err)
		os.Exit(9)
	}
	switch args := strings.Join(os.Args[1:], " "); args {
	case "login status":
		fmt.Fprintln(os.Stderr, sc.Login)
		os.Exit(sc.Exit)
	case "debug models --bundled":
		fmt.Println(sc.Models)
		os.Exit(sc.Exit)
	case "app-server":
	default:
		fmt.Fprintln(os.Stderr, "unexpected arguments", args)
		os.Exit(9)
	}
	n := 0
	var seenAt string
	for ; ; n++ { // the first number not taken
		seenAt = filepath.Join(owner, fmt.Sprintf("seen%d.json", n))
		if f, err := os.OpenFile(seenAt, os.O_CREATE|os.O_EXCL, 0o600); err == nil {
			f.Close()
			break
		}
	}
	seen := codexSeen{Args: os.Args[1:], Env: os.Environ(), PIDs: []int{os.Getpid()}}
	dir, _ := os.Getwd()
	seen.Cwd = []string{dir}
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		seen.Cwd = append(seen.Cwd, e.Name())
	}
	conf, _ := os.ReadFile(filepath.Join(home, "config.toml"))
	auth, _ := os.ReadFile(filepath.Join(home, "auth.json"))
	seen.Config, seen.Auth = string(conf), string(auth)
	save := func() {
		b, _ := json.Marshal(seen)
		_ = os.WriteFile(seenAt+".tmp", b, 0o600)
		_ = os.Rename(seenAt+".tmp", seenAt)
	}

	out := bufio.NewWriter(os.Stdout)
	say := func(line string) { fmt.Fprintln(out, line); out.Flush() }
	in := bufio.NewReader(os.Stdin)
	for {
		line, err := in.ReadBytes('\n')
		if err != nil {
			save()
			return // as the real one leaves
		}
		var m codexMessage
		if json.Unmarshal(line, &m) != nil {
			os.Exit(8)
		}
		seen.Got = append(seen.Got, m)
		save()
		if m.Method == sc.Die {
			fmt.Fprintln(os.Stderr, "warming up\nfatal: could not start, last read "+string(line))
			if self, err := os.FindProcess(os.Getpid()); err == nil { // not Exit: with -cover that adds a line to stderr
				self.Kill()
			}
			select {}
		}
		if m.Method == sc.Refuse {
			say(fmt.Sprintf(`{"id":%s,"error":{"code":-32600,"message":"bad request near SECRET-PROMPT"}}`, m.ID))
			continue
		}
		switch m.Method {
		case "initialize":
			say(`{"id":` + string(m.ID) + `,"result":{"userAgent":"foretrade/0.180.0"}}`)
			say(`{"method":"configWarning","params":{"summary":"noise","details":null}}`)
		case "model/list", "account/rateLimits/read", "account/read":
			res := map[string]string{"model/list": sc.List, "account/rateLimits/read": sc.Usage, "account/read": `{"account":` + sc.Who + `}`}[m.Method]
			if res == "" {
				say(`{"id":` + string(m.ID) + `,"error":{"code":-32603,"message":"SECRET-ANSWER"}}`)
				continue
			}
			say(`{"id":` + string(m.ID) + `,"result":` + res + `}`)
		case "thread/start":
			echo := `"isolatedDynamicTools":true,`
			if sc.Old {
				echo = ""
			}
			say(`{"id":` + string(m.ID) + `,"result":{` + echo + `"thread":{"id":"THREAD"}}}`)
			say(`{"method":"thread/started","params":{"thread":{"id":"THREAD","turn":7}}}`)
		case "thread/inject_items": // echoed before the answer, as the real one does
			var p struct {
				ThreadID string            `json:"threadId"`
				Items    []json.RawMessage `json:"items"`
			}
			if json.Unmarshal(m.Params, &p) != nil || p.ThreadID != "THREAD" {
				os.Exit(7)
			}
			for _, it := range p.Items {
				say(`{"method":"rawResponseItem/completed","params":{"threadId":"THREAD","turnId":"auto-compact-0","item":` + string(it) + `}}`)
			}
			say(`{"id":` + string(m.ID) + `,"result":{}}`)
		case "turn/start":
			say(`{"id":` + string(m.ID) + `,"result":{"turn":{"id":"TURN","status":"inProgress","error":null}}}`)
			say(`{"method":"turn/started","params":{"threadId":"THREAD","turn":{"id":"TURN","status":"inProgress","error":null}}}`)
			say(`{"method":"rawResponseItem/completed","params":{"turnId":"TURN","item":{"type":"additional_tools","role":"developer","tools":[]}}}`)
			if sc.Hang {
				child := exec.Command("/bin/sleep", "300")
				if err := child.Start(); err != nil {
					os.Exit(6)
				}
				seen.PIDs = append(seen.PIDs, child.Process.Pid)
				save()
				select {}
			}
			for sc.Flood {
				if _, err := out.WriteString(`{"method":"warning","params":{"message":"` + strings.Repeat("x", 1<<20) + "\"}}\n"); err != nil {
					return
				}
			}
			if n < len(sc.Turns) {
				for _, l := range sc.Turns[n] {
					say(l)
				}
			}
		}
	}
}

// codexHome is a signed-in Codex home with the fake's script in it.
func codexHome(t *testing.T, sc codexScript) string {
	t.Helper()
	home := t.TempDir()
	b, err := json.Marshal(sc)
	if err != nil {
		t.Fatal(err)
	}
	for name, body := range map[string]string{"fake.json": string(b), "auth.json": "SIGN-IN"} {
		if err := os.WriteFile(filepath.Join(home, name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() { idleCodex(t) })
	return home
}

func codexClient(t *testing.T, home, model string) *Client {
	t.Helper()
	bin, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	c, err := NewFromSettings(Settings{Provider: "codex", Model: model, Codex: CodexCLI{Bin: bin, Home: home}})
	if err != nil {
		t.Fatal(err)
	}
	return c
}

// idleCodex waits until every child is gone and its slot is free again.
func idleCodex(t *testing.T) {
	t.Helper()
	for end := time.Now().Add(10 * time.Second); codexLive.Load() > 0; time.Sleep(5 * time.Millisecond) {
		spare.mu.Lock()
		dropSpare()
		spare.mu.Unlock()
		if time.Now().After(end) {
			t.Fatal("a codex child is still running")
		}
	}
}

// codexCalls are the app-servers the fake ran a call in, in order: a spare
// nobody needed was only told hello.
func codexCalls(t *testing.T, home string) []codexSeen {
	t.Helper()
	idleCodex(t)
	var out []codexSeen
	for n := 0; ; n++ {
		b, err := os.ReadFile(filepath.Join(home, fmt.Sprintf("seen%d.json", n)))
		if err != nil {
			return out
		}
		var s codexSeen
		if err := json.Unmarshal(b, &s); err != nil && len(b) > 0 { // empty: stopped as it started
			t.Fatal(err)
		}
		if len(s.Got) == 0 || len(s.Got) == 1 && s.Got[0].Method == "initialize" {
			continue
		}
		out = append(out, s)
	}
}

func cItem(item string) string {
	return `{"method":"rawResponseItem/completed","params":{"threadId":"THREAD","turnId":"TURN","item":` + item + `}}`
}
func cDelta(s string) string {
	return fmt.Sprintf(`{"method":"item/agentMessage/delta","params":{"threadId":"THREAD","turnId":"TURN","itemId":"m","delta":%q}}`, s)
}
func cStarted(typ string) string {
	return `{"method":"item/started","params":{"threadId":"THREAD","turnId":"TURN","item":{"type":"` + typ + `","id":"i"}}}`
}
func cMessage(text string) string {
	return cItem(fmt.Sprintf(`{"type":"message","id":"msg_1","role":"assistant","content":[{"type":"output_text","text":%q}]}`, text))
}
func cCall(id, name, args string) string {
	return cItem(fmt.Sprintf(`{"type":"function_call","id":"fc_%s","call_id":%q,"name":%q,"arguments":%q}`, id, id, name, args))
}
func cFailed(info, msg string) string {
	return fmt.Sprintf(`{"method":"error","params":{"threadId":"THREAD","turnId":"TURN","willRetry":false,"error":{"message":%q,"codexErrorInfo":%s}}}`, msg, info)
}

const cDone = `{"method":"rawResponse/completed","params":{"threadId":"THREAD","turnId":"TURN"}}`

func cAnswer(text string) []string { return []string{cDelta(text), cMessage(text), cDone} }

func dump(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}

// A tool loop: text streams as it comes, parallel calls run Foretrade's own
// tools, and the next call replays the run's own items, encrypted reasoning
// included, with the results. What the child is given is checked whole: the
// isolated thread, and an environment without Foretrade's secrets.
func TestCodexToolLoop(t *testing.T) {
	for k, v := range map[string]string{"SECRET_KEY": "s3cret", "DATABASE_URL": "postgres://s3cret", "OPENAI_API_KEY": "s3cret",
		"CODEX_API_KEY": "s3cret", "HTTPS_PROXY": "http://proxy:1", "SSL_CERT_FILE": "/ca.pem"} {
		t.Setenv(k, v)
	}
	for _, k := range codexEnv {
		if k != "HTTPS_PROXY" && k != "SSL_CERT_FILE" {
			t.Setenv(k, "")
		}
	}
	reasoning := `{"type":"reasoning","id":"rs_1","summary":[],"encrypted_content":"ENC"}`
	home := codexHome(t, codexScript{Turns: [][]string{
		{cStarted("reasoning"), cItem(reasoning), cStarted("agentMessage"), cDelta("Let me "), cDelta("look."), cMessage("Let me look."),
			cCall("c1", "quote", `{"symbol":"BTC"}`), `{"id":0,"method":"item/tool/call","params":{"turnId":"TURN","callId":"c1"}}`,
			cCall("c2", "rm_rf", `{}`), cCall("c3", "quote", `{"symbol":`), cStarted("dynamicToolCall"),
			cItem(`{"type":"function_call_output","call_id":"c2","output":"unsupported call: rm_rf"}`), cDone},
		{cMessage("BTC is 1."), cDone}, // not streamed: emitted whole at the end
	}})
	c := codexClient(t, home, "gpt-x")
	var ran, events []string
	raw := 0
	quote := Tool{Name: "quote", Description: "Looks up quote.", Schema: map[string]any{"type": "object"},
		Run: func(_ context.Context, in json.RawMessage) (string, error) {
			ran = append(ran, string(in))
			return "1", nil
		}}
	text, err := c.Agent(t.Context(), AgentRequest{System: "desk", Tools: []Tool{quote}, Effort: High, OnProviderEvent: func() { raw++ }, Messages: []Message{
		{Role: "user", Text: "hi"}, {Role: "assistant", Text: "Hello."}, {Role: "user", Text: "BTC?"}}},
		func(e Event) error { events = append(events, e.Kind+":"+e.Text+e.ToolName+e.Output); return nil })
	if err != nil || text != "BTC is 1." || dump(ran) != `["{\"symbol\":\"BTC\"}"]` || raw == 0 {
		t.Fatalf("%q %v %q %d", text, err, ran, raw)
	}
	got := strings.Join(events, "|")
	for _, want := range []string{"delta:Let me |delta:look.|", `unknown tool "rm_rf"`, "delta:BTC is 1."} {
		if !strings.Contains(got, want) {
			t.Errorf("events miss %q: %s", want, got)
		}
	}

	calls := codexCalls(t, home)
	if len(calls) != 2 {
		t.Fatalf("%d children, want one per model call", len(calls))
	}
	private := filepath.Join(home, "foretrade")
	s := calls[0]
	slices.Sort(s.Env)
	if want := []string{"CODEX_HOME=" + private, "HOME=" + private, "HTTPS_PROXY=http://proxy:1", "PATH=/nonexistent", "RUST_LOG=off", "SSL_CERT_FILE=/ca.pem"}; !slices.Equal(s.Env, want) {
		t.Errorf("environment %q", s.Env)
	}
	if len(s.Cwd) != 1 || !strings.HasPrefix(s.Cwd[0], private+"/cwd-") {
		t.Errorf("working folder %q: want an empty one of its own", s.Cwd)
	}
	if _, err := os.Stat(s.Cwd[0]); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the working folder stayed: %v", err)
	}
	if s.Auth != "SIGN-IN" || !strings.Contains(s.Config, "shell_tool = false\n") || !strings.Contains(s.Config, "sandbox_mode = \"read-only\"\n") {
		t.Errorf("home: %q\n%s", s.Auth, s.Config)
	}
	var methods []string
	for _, m := range s.Got {
		methods = append(methods, m.Method)
	}
	if dump(methods) != `["initialize","initialized","thread/start","thread/inject_items","turn/start"]` {
		t.Errorf("methods %q", methods)
	}
	thread := s.params(t, "thread/start")
	delete(thread, "cwd")
	if want := `{"approvalPolicy":"never","baseInstructions":"desk","developerInstructions":"","dynamicTools":[{"description":"Looks up quote.","inputSchema":{"type":"object"},"name":"quote","type":"function"}],` +
		`"environments":[],"ephemeral":true,"experimentalRawEvents":true,"isolatedDynamicTools":true,"model":"gpt-x","modelProvider":"foretrade","sandbox":"read-only"}`; dump(thread) != want {
		t.Errorf("thread %s\nwant %s", dump(thread), want)
	}
	first := `{"content":[{"text":"hi","type":"input_text"}],"role":"user","type":"message"},{"content":[{"text":"Hello.","type":"output_text"}],"role":"assistant","type":"message"},` +
		`{"content":[{"text":"BTC?","type":"input_text"}],"role":"user","type":"message"}`
	if items := dump(s.params(t, "thread/inject_items")["items"]); items != "["+first+"]" {
		t.Errorf("items %s", items)
	}
	if start := dump(s.params(t, "turn/start")); start != `{"effort":"high","input":[],"threadId":"THREAD"}` {
		t.Errorf("turn/start %s", start)
	}
	items := dump(calls[1].params(t, "thread/inject_items")["items"])
	if want := "[" + first + `,{"encrypted_content":"ENC","id":"rs_1","summary":[],"type":"reasoning"},{"content":[{"text":"Let me look.","type":"output_text"}],"id":"msg_1","role":"assistant","type":"message"},` +
		`{"arguments":"{\"symbol\":\"BTC\"}","call_id":"c1","id":"fc_c1","name":"quote","type":"function_call"},{"arguments":"{}","call_id":"c2","id":"fc_c2","name":"rm_rf","type":"function_call"},` +
		`{"arguments":"{\"symbol\":","call_id":"c3","id":"fc_c3","name":"quote","type":"function_call"},{"call_id":"c1","output":"1","type":"function_call_output"},` +
		`{"call_id":"c2","output":`; !strings.HasPrefix(items, want) {
		t.Errorf("replay %s\nwant %s…", items, want)
	}
	if tail := items[strings.Index(items, `"call_id":"c2","output"`):]; !strings.Contains(tail, `unknown tool \"rm_rf\"`) || !strings.Contains(tail, "JSON") {
		t.Errorf("results %s", tail)
	}
}

// One-shot calls: no effort and no model leave both to Codex, Test asks once
// without Codex's own retries, and a JSON answer is parsed as on every wire.
func TestCodexOneShot(t *testing.T) {
	home := codexHome(t, codexScript{Turns: [][]string{cAnswer("OK"), cAnswer("Sure: {\"n\":3}")}})
	bin, _ := os.Executable()
	c, err := NewFromSettings(Settings{Provider: "codex", Effort: "off", Codex: CodexCLI{Bin: bin, Home: home}})
	if err != nil || c.Model() != "default" {
		t.Fatalf("%v, model %q", err, c.Model())
	}
	if err := c.Test(t.Context()); err != nil {
		t.Fatal(err)
	}
	var out struct{ N int }
	if err := c.CompleteJSON(t.Context(), "", "x", "", &out); err != nil || out.N != 3 {
		t.Fatalf("%v %+v", err, out)
	}
	calls := codexCalls(t, home)
	if got := calls[0].params(t, "thread/start"); got["modelProvider"] != "foretrade-once" || got["model"] != nil || dump(got["dynamicTools"]) != "[]" {
		t.Errorf("Test's thread %s", dump(got))
	}
	if got := calls[1].params(t, "thread/start"); got["modelProvider"] != "foretrade" {
		t.Errorf("thread %s", dump(got))
	}
	if got := calls[0].params(t, "turn/start"); got["effort"] != nil {
		t.Errorf("turn %s", dump(got))
	}
}

// Images go as data URLs and documents as text; a PDF, which Codex can't be
// given, fails before anything is started.
func TestCodexAttachments(t *testing.T) {
	home := codexHome(t, codexScript{Turns: [][]string{cAnswer("Seen.")}})
	c := codexClient(t, home, "")
	m := Message{Text: "What is this?", Images: []Image{{Format: "png", Bytes: []byte("PNG")}}, Documents: []Document{{Format: "csv", Name: "Trades", Bytes: []byte("a,b")}}}
	if text, err := c.CompleteWith(t.Context(), "", m, ""); err != nil || text != "Seen." {
		t.Fatalf("%q %v", text, err)
	}
	if items := dump(codexCalls(t, home)[0].params(t, "thread/inject_items")["items"]); items != `[{"content":[{"text":"What is this?","type":"input_text"},`+
		`{"text":"\u003cfile name=\"Trades.csv\"\u003e\na,b\n\u003c/file\u003e","type":"input_text"},{"detail":"auto","image_url":"data:image/png;base64,UE5H","type":"input_image"}],"role":"user","type":"message"}]` {
		t.Errorf("items %s", items)
	}
	m.Documents[0].Format = "pdf"
	if _, err := c.CompleteWith(t.Context(), "", m, ""); !errors.Is(err, ErrUnreadableDoc) || !errors.Is(err, ErrUpstream) {
		t.Errorf("pdf: %v", err)
	}
	if n := len(codexCalls(t, home)); n != 1 {
		t.Errorf("%d children: the PDF started one", n)
	}
}

// Each failure tells an admin what to do, and counts as settled only when
// OpenAI (or the CLI, before sending) refused the call. None quotes the
// conversation, which errors are logged with.
func TestCodexFailures(t *testing.T) {
	turn := func(lines ...string) codexScript { return codexScript{Turns: [][]string{lines}} }
	for name, tc := range map[string]struct {
		sc      codexScript
		want    string
		settled bool
	}{
		"too old":             {codexScript{Old: true}, "too old to run without its own tools", true},
		"thread refused":      {codexScript{Refuse: "thread/start"}, "Foretrade needs Codex 0.180.0 or newer", true},
		"conversation":        {codexScript{Refuse: "thread/inject_items"}, "didn't accept the conversation (code -32600)", true},
		"turn refused":        {codexScript{Refuse: "turn/start"}, "didn't accept the request (code -32600)", true},
		"dies at start":       {codexScript{Die: "initialize"}, "Codex stopped before it answered: fatal: could not start", false},
		"dies later":          {codexScript{Die: "turn/start"}, "Codex stopped before it answered", false},
		"signed out":          {turn(cFailed(`{"httpConnectionFailed":{"httpStatusCode":401}}`, "unexpected status 401")), "Run `codex login` on the server", true},
		"unauthorized":        {turn(cFailed(`"unauthorized"`, "token revoked")), "Run `codex login` on the server", true},
		"plan limit":          {turn(cFailed(`"usageLimitExceeded"`, "You've hit your usage limit. Try again at 3:00 PM.")), "has reached its limit: You've hit your usage limit. Try again at 3:00 PM.", true},
		"rate limit":          {turn(cFailed(`{"responseTooManyFailedAttempts":{"httpStatusCode":429}}`, "exceeded retry limit")), "HTTP 429", true},
		"unknown model":       {turn(cFailed(`"modelNotFound"`, "The model 'nope' does not exist.")), "Choose another model, or leave it empty", true},
		"model not on plan":   {turn(cFailed(`"other"`, `{"detail":"The 'nope' model is not supported when using Codex with a ChatGPT account."}`)), "ChatGPT account. Choose another model", true},
		"other rejection":     {turn(cFailed(`"other"`, `{"detail":"Unsupported thing"}`)), "codex: Unsupported thing", true},
		"overloaded":          {turn(cFailed(`"serverOverloaded"`, "busy")), "serverOverloaded: busy", true},
		"unreachable":         {turn(cFailed(`{"httpConnectionFailed":{"httpStatusCode":null}}`, "dns error")), "lost its connection to OpenAI: dns error", false},
		"cut off":             {turn(cFailed(`"other"`, "stream disconnected before completion")), "lost its connection to OpenAI: stream disconnected", false},
		"failed turn":         {turn(`{"method":"turn/completed","params":{"turn":{"id":"TURN","status":"failed","error":{"message":"busy","codexErrorInfo":"serverOverloaded"}}}}`), "serverOverloaded: busy", true},
		"no response":         {turn(`{"method":"turn/completed","params":{"turn":{"id":"TURN","status":"completed","error":null}}}`), "without a model response", false},
		"runs a command":      {turn(cStarted("commandExecution")), "began something Foretrade doesn't allow (commandExecution)", false},
		"calls MCP":           {turn(cStarted("mcpToolCall")), "doesn't allow (mcpToolCall)", false},
		"asks for approval":   {turn(`{"id":0,"method":"item/commandExecution/requestApproval","params":{}}`), "asked for something Foretrade doesn't allow (item/commandExecution/requestApproval)", false},
		"shell call":          {turn(cItem(`{"type":"local_shell_call","action":{"command":["id"]}}`)), "didn't offer it (local_shell_call)", false},
		"agent-style tool":    {turn(cItem(`{"type":"custom_tool_call","name":"exec","call_id":"c","input":"id"}`)), "didn't offer it (custom_tool_call)", false},
		"unreadable":          {turn("fatal SECRET-PROMPT"), "can't read", false},
		"unreadable event":    {turn(`{"method":"error","params":[]}`), "can't read", false},
		"output without end":  {codexScript{Flood: true}, "more output than Foretrade accepts", false},
		"call without a name": {turn(cItem(`{"type":"function_call","call_id":"c"}`), cDone), "tool call missing call_id or name", false},
	} {
		t.Run(name, func(t *testing.T) {
			var outcome RequestOutcome
			_, err := codexClient(t, codexHome(t, tc.sc), "").Agent(t.Context(), AgentRequest{System: "s", Messages: []Message{{Role: "user", Text: "SECRET-PROMPT"}},
				OnRequestDone: func(o RequestOutcome) { outcome = o }}, nil)
			if !errors.Is(err, ErrUpstream) || !strings.Contains(err.Error(), tc.want) || outcome.Settled != tc.settled {
				t.Errorf("settled %v, want %v: %v", outcome.Settled, tc.settled, err)
			}
			if err != nil && strings.Contains(err.Error(), "SECRET-PROMPT") && tc.sc.Refuse != "thread/start" {
				t.Errorf("the error quotes the conversation: %v", err)
			}
		})
	}
}

// A CLI that isn't there, is only a launcher or isn't signed in.
func TestCodexNotReady(t *testing.T) {
	bin, _ := os.Executable()
	signedIn, signedOut := codexHome(t, codexScript{Login: "Logged in using ChatGPT", Models: `{"models":[
		{"slug":"gpt-a","display_name":"GPT A","visibility":"list"},{"slug":"gpt-hidden","visibility":"hide"},{"slug":"gpt-b","visibility":"list"}]}`}), t.TempDir()
	pnpm := filepath.Join(t.TempDir(), "codex")
	if err := os.WriteFile(pnpm, []byte("#!/bin/sh\nexec node \"$basedir/../@openai/codex/bin/codex.js\" \"$@\"\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	broken := filepath.Join(t.TempDir(), "codex")
	if err := os.WriteFile(broken, []byte("\x7fNOT-A-PROGRAM"), 0o700); err != nil {
		t.Fatal(err)
	}
	for name, tc := range map[string]struct {
		cli   CodexCLI
		found bool
		want  string
	}{
		"missing":        {CodexCLI{Bin: "/nope/codex", Home: signedIn}, false, "npm install -g @openai/codex"},
		"launcher":       {CodexCLI{Bin: pnpm, Home: signedIn}, false, "Set CODEX_BIN to the native program"},
		"broken":         {CodexCLI{Bin: broken, Home: signedIn}, true, "can't be started"},
		"signed out":     {CodexCLI{Bin: bin, Home: signedOut}, true, "codex isn't signed in. run `codex login`"},
		"status says so": {CodexCLI{Bin: bin, Home: codexHome(t, codexScript{Login: "Not logged in", Exit: 1})}, true, ""},
	} {
		st := tc.cli.Status(t.Context())
		if st.Found != tc.found || st.SignedIn || !strings.Contains(strings.ToLower(st.Error), strings.ToLower(tc.want)) || !strings.HasSuffix(st.Error, ".") {
			t.Errorf("%s: status %+v", name, st)
		}
		if tc.want == "" {
			if st.Error != sentence(errCodexSignedOut) {
				t.Errorf("%s: status %+v", name, st)
			}
			continue
		}
		c, err := NewFromSettings(Settings{Provider: "codex", Codex: tc.cli})
		if err != nil {
			t.Fatal(err)
		}
		var pe *ProviderError
		if err := c.Test(t.Context()); !errors.As(err, &pe) || !strings.Contains(strings.ToLower(err.Error()), strings.ToLower(tc.want)) {
			t.Errorf("%s: Test: %v", name, err)
		}
	}
	if entries, _ := os.ReadDir(signedOut); len(entries) != 0 {
		t.Errorf("a signed-out home was written to: %v", entries)
	}

	ready := CodexCLI{Bin: bin, Home: signedIn}
	if st := ready.Status(t.Context()); st != (CodexStatus{Found: true, Version: "0.180.0", SignedIn: true}) {
		t.Errorf("ready: %+v", st)
	}
	unreadable := CodexCLI{Bin: bin, Home: codexHome(t, codexScript{Login: "Error checking login status: bad token sk-s3cret", Exit: 1})}
	if st := unreadable.Status(t.Context()); st.SignedIn || !strings.Contains(st.Error, "can't be read") || strings.Contains(st.Error, "s3cret") {
		t.Errorf("unreadable: %+v", st)
	}
	models, err := ListModels(t.Context(), Settings{Provider: "codex", Codex: ready})
	if err != nil || dump(models) != `[{"id":"gpt-a","label":"GPT A"},{"id":"gpt-b","label":"gpt-b"}]` {
		t.Errorf("models: %s %v", dump(models), err)
	}
	if _, err := ListModels(t.Context(), Settings{Provider: "codex", Codex: unreadable}); err == nil || !strings.Contains(err.Error(), "can't list its models") {
		t.Errorf("models of another CLI: %v", err)
	}
}

// npm's codex is a Node.js launcher; the native program it would start is run.
func TestCodexNpmLauncher(t *testing.T) {
	bin, _ := os.Executable()
	for name, native := range map[string]string{"nested": "codex/node_modules/@openai/codex-linux-x64", "beside": "codex-linux-x64", "old layout": "codex"} {
		scope := filepath.Join(t.TempDir(), "lib/node_modules/@openai")
		program := filepath.Join(scope, native, "vendor/x86_64-unknown-linux-musl/bin/codex")
		launcher := filepath.Join(scope, "codex/bin/codex.js")
		for _, dir := range []string{filepath.Dir(program), filepath.Dir(launcher)} {
			if err := os.MkdirAll(dir, 0o700); err != nil {
				t.Fatal(err)
			}
		}
		onPath := t.TempDir()
		if err := errors.Join(os.WriteFile(launcher, []byte("#!/usr/bin/env node\n"), 0o700), os.Symlink(launcher, filepath.Join(onPath, "codex"))); err != nil {
			t.Fatal(err)
		}
		t.Setenv("PATH", onPath)
		if _, err := (CodexCLI{}).path(); err != errCodexLauncher {
			t.Errorf("%s, no native program: %v", name, err)
		}
		if err := os.Symlink(bin, program); err != nil {
			t.Fatal(err)
		}
		if got, err := (CodexCLI{}).path(); err != nil || got != program {
			t.Errorf("%s: %q %v", name, got, err)
		}
	}
}

// The private home is written once, and a sign-in that Codex saved over the
// link goes back to the owner's folder unless the owner signed in again since.
func TestCodexHome(t *testing.T) {
	owner := codexHome(t, codexScript{})
	cli := CodexCLI{Home: owner}
	dir, err := cli.home()
	if err != nil || dir != filepath.Join(owner, "foretrade") {
		t.Fatalf("%q %v", dir, err)
	}
	conf, link, auth := filepath.Join(dir, "config.toml"), filepath.Join(dir, "auth.json"), filepath.Join(owner, "auth.json")
	before, err := os.Stat(conf)
	if err != nil {
		t.Fatal(err)
	}
	read := func(want string) {
		t.Helper()
		if _, err := cli.home(); err != nil {
			t.Fatal(err)
		}
		a, _ := os.ReadFile(auth)
		if to, err := os.Readlink(link); err != nil || to != "../auth.json" || string(a) != want {
			t.Errorf("link %q %v, sign-in %q, want %q", to, err, a, want)
		}
	}
	read("SIGN-IN")
	if after, err := os.Stat(conf); err != nil || !os.SameFile(before, after) {
		t.Errorf("config.toml was written again: %v", err)
	}
	save := func(body string, age time.Duration) {
		t.Helper()
		at := time.Now().Add(-age)
		if err := errors.Join(os.Remove(link), os.WriteFile(link, []byte(body), 0o600), os.Chtimes(link, at, at)); err != nil {
			t.Fatal(err)
		}
	}
	save("REFRESHED", -time.Minute)
	read("REFRESHED")
	if err := os.Chtimes(auth, time.Now(), time.Now()); err != nil {
		t.Fatal(err)
	}
	save("STALE", time.Hour)
	read("REFRESHED")
	if err := os.WriteFile(conf, []byte("[features]\nshell_tool = true\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	read("REFRESHED")
	if b, _ := os.ReadFile(conf); !strings.Contains(string(b), "shell_tool = false\n") {
		t.Errorf("an edited config.toml stayed:\n%s", b)
	}
}

// A cancelled call returns at once and its whole process group is killed, even
// when the child ignores the end of its input.
func TestCodexCancel(t *testing.T) {
	home := codexHome(t, codexScript{Hang: true})
	c := codexClient(t, home, "")
	ctx, cancel := context.WithCancel(t.Context())
	var pids []int
	go func() {
		defer cancel()
		for end := time.Now().Add(10 * time.Second); len(pids) < 2 && time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
			var s codexSeen
			b, _ := os.ReadFile(filepath.Join(home, "seen0.json"))
			_ = json.Unmarshal(b, &s)
			pids = s.PIDs
		}
	}()
	_, err := c.Complete(ctx, "", "x", "")
	returned := time.Now()
	if !errors.Is(err, context.Canceled) || len(pids) != 2 {
		t.Fatalf("%v, pids %v", err, pids)
	}
	idleCodex(t)
	if took := time.Since(returned); took > codexGrace+3*time.Second {
		t.Errorf("the child outlived the call by %s", took)
	}
	for _, pid := range pids {
		// Killed is not gone at once: on a busy machine the grandchild takes a moment to leave.
		for end := time.Now().Add(3 * time.Second); ; time.Sleep(5 * time.Millisecond) {
			stat, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
			if err != nil || strings.Contains(string(stat), ") Z ") {
				break
			}
			if time.Now().After(end) {
				t.Errorf("process %d is still running: %s", pid, stat)
				break
			}
		}
	}
	if left, _ := filepath.Glob(filepath.Join(home, "foretrade/cwd-*")); len(left) > 0 {
		t.Errorf("working folders left: %q", left)
	}
}

// Silence ends a call, at the handshake and during the model's turn.
func TestCodexTimeouts(t *testing.T) {
	ready, idle := codexReady, codexIdle
	t.Cleanup(func() { codexReady, codexIdle = ready, idle })
	codexIdle = 50 * time.Millisecond
	_, err := codexClient(t, codexHome(t, codexScript{Hang: true}), "").Complete(t.Context(), "", "x", "")
	if err == nil || !strings.Contains(err.Error(), "didn't answer within 50ms") {
		t.Errorf("model turn: %v", err)
	}
	codexReady = time.Nanosecond
	_, err = codexClient(t, codexHome(t, codexScript{}), "").Complete(t.Context(), "", "x", "")
	if err == nil || !strings.Contains(err.Error(), "didn't answer within 1ns") {
		t.Errorf("handshake: %v", err)
	}
}

// Only so many children run at once; the next call waits for its turn.
func TestCodexSlots(t *testing.T) {
	home := codexHome(t, codexScript{Hang: true})
	c := codexClient(t, home, "")
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	for range codexCap {
		go c.Complete(ctx, "", "x", "")
	}
	for codexLive.Load() < codexCap {
		time.Sleep(time.Millisecond)
	}
	short, stop := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer stop()
	if _, err := c.Complete(short, "", "x", ""); !errors.Is(err, context.DeadlineExceeded) || !strings.Contains(err.Error(), "every Codex slot was busy") {
		t.Errorf("one more: %v", err)
	}
	cancel()
	if n := len(codexCalls(t, home)); n > codexCap {
		t.Errorf("%d children ran, the cap is %d", n, codexCap)
	}
}

// A client that goes away mid-answer ends the call with its own error.
func TestCodexCallbackError(t *testing.T) {
	gone := errors.New("client went away")
	_, err := codexClient(t, codexHome(t, codexScript{Turns: [][]string{cAnswer("x")}}), "").Agent(t.Context(),
		AgentRequest{Messages: []Message{{Role: "user", Text: "x"}}}, func(Event) error { return gone })
	if err != gone {
		t.Errorf("%v", err)
	}
}
