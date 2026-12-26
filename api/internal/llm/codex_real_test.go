package llm

import (
	"bytes"
	"cmp"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"image"
	"image/png"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

// The tests in this file run the real Codex program, named by CODEX_TEST_BIN,
// against a fake OpenAI on this machine: they show what a given version sends,
// offers the model and does with a forged tool call. Run them before raising
// the version in the Dockerfile:
//
//	CODEX_TEST_BIN=/path/to/codex go test -run TestRealCodex -v ./internal/llm
//
// Nothing reaches OpenAI: the fake is also the proxy for every other host, and
// answers in its name.

// openAI is the fake: the ChatGPT backend and the sign-in's token endpoint.
type openAI struct {
	t        *testing.T
	srv      *httptest.Server
	mu       sync.Mutex
	answers  []string // of /responses: SSE, or "<status> <body>"
	requests []map[string]any
	paths    []string          // everything asked, in order: "POST host/path"
	origin   string            // where the account's requests go, as the account check says
	refresh  string            // the token endpoint's answer; "" refuses
	catalog  string            // the account's models; "" lists none
	usage    string            // the plan's limits; "" is a 404
	headers  map[string]string // of a /responses answer
	cut      bool              // ends a /responses stream before its last event
	hang     bool              // answers /responses with nothing until the client leaves
	lag      time.Duration     // before each answer, as over a network
}

func (f *openAI) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	time.Sleep(f.lag)
	if f.hang && strings.HasSuffix(r.URL.Path, "/responses") {
		w.WriteHeader(http.StatusOK)
		w.(http.Flusher).Flush()
		<-r.Context().Done()
		return
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.paths = append(f.paths, r.Method+" "+r.Host+r.URL.Path)
	switch {
	case strings.HasSuffix(r.URL.Path, "/accounts/check"):
		fmt.Fprintf(w, `{"accounts":[{"id":"acc-1","account_id":"acc-1","name":null,"plan_type":"plus","structure":"personal","profile_picture_url":null,`+
			`"is_deactivated":false,"account_routing_override":"NO_CONSTRAINT","workspace_backend_origin":%q}],"default_account_id":"acc-1","account_ordering":["acc-1"]}`, f.origin)
	case strings.HasSuffix(r.URL.Path, "/models"):
		io.WriteString(w, cmp.Or(f.catalog, `{"models":[]}`))
	case strings.HasSuffix(r.URL.Path, "/wham/usage") && f.usage != "":
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, f.usage)
	case r.URL.Path == "/oauth/token":
		w.Header().Set("Content-Type", "application/json")
		if f.refresh == "" {
			w.WriteHeader(http.StatusUnauthorized)
			io.WriteString(w, `{"error":{"code":"refresh_token_expired","message":"Your refresh token has expired."}}`)
			return
		}
		io.WriteString(w, f.refresh)
	case strings.HasSuffix(r.URL.Path, "/responses") && r.Method == http.MethodPost:
		var req map[string]any
		if err := json.Unmarshal(body, &req); err != nil {
			f.t.Errorf("request body: %v", err)
		}
		f.requests = append(f.requests, req)
		for k, v := range f.headers {
			w.Header().Set(k, v)
		}
		answer := sseItems(`{"type":"message","id":"msg_9","role":"assistant","content":[{"type":"output_text","text":"Done.","annotations":[]}]}`)
		if len(f.answers) > 0 {
			answer, f.answers = f.answers[0], f.answers[1:]
		}
		if status, text, ok := strings.Cut(answer, " {"); ok && len(status) == 3 {
			w.Header().Set("Content-Type", "application/json")
			code := 0
			fmt.Sscan(status, &code)
			w.WriteHeader(code)
			io.WriteString(w, "{"+text)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		if f.cut {
			answer = answer[:strings.Index(answer, "event: response.completed")]
		}
		io.WriteString(w, answer)
	default:
		w.WriteHeader(http.StatusNotFound)
	}
}

// askedOnly fails for any request not in want.
func (f *openAI) askedOnly(want ...string) {
	f.t.Helper()
	f.mu.Lock() // a child that was ended may have left a request behind
	got := slices.Compact(slices.Sorted(slices.Values(f.paths)))
	f.mu.Unlock()
	if !slices.Equal(got, want) {
		f.t.Errorf("asked for %q, want only %q", got, want)
	}
}

// askedFake is askedOnly for a plan login under the tests' base URL.
func (f *openAI) askedFake() {
	f.t.Helper()
	host := f.srv.Listener.Addr().String()
	f.askedOnly("GET "+host+"/backend-api/codex/models", "GET "+host+"/backend-api/wham/accounts/check", "POST "+host+"/backend-api/codex/responses")
}

// sseItems is a Responses stream of finished items, message text streamed first.
func sseItems(items ...string) string {
	ev := func(typ, rest string) string {
		return "event: " + typ + "\ndata: {\"type\":\"" + typ + "\"" + rest + "}\n\n"
	}
	out := ev("response.created", `,"response":{"id":"resp_1"}`)
	for i, it := range items {
		out += ev("response.output_item.added", fmt.Sprintf(`,"output_index":%d,"item":%s`, i, it))
		if text := outputText([]indexed{{0, json.RawMessage(it)}}); text != "" {
			out += ev("response.output_text.delta", fmt.Sprintf(`,"output_index":%d,"content_index":0,"item_id":"msg","delta":%q`, i, text))
		}
		out += ev("response.output_item.done", fmt.Sprintf(`,"output_index":%d,"item":%s`, i, it))
	}
	return out + ev("response.completed", `,"response":{"id":"resp_1","usage":{"input_tokens":1,"input_tokens_details":{"cached_tokens":0},"output_tokens":1,"output_tokens_details":{"reasoning_tokens":0},"total_tokens":2}}`)
}

// jwt is an unsigned token with what Codex reads of a ChatGPT sign-in.
func jwt(exp time.Time) string {
	enc := func(s string) string { return base64.RawURLEncoding.EncodeToString([]byte(s)) }
	return enc(`{"alg":"none"}`) + "." + enc(fmt.Sprintf(`{"exp":%d,"email":"owner@example.com","https://api.openai.com/auth":`+
		`{"chatgpt_plan_type":"plus","chatgpt_user_id":"user-1","chatgpt_account_id":"acc-1"}}`, exp.Unix())) + "." + enc("sig")
}

func planLogin(token string) string {
	return fmt.Sprintf(`{"auth_mode":"chatgpt","OPENAI_API_KEY":null,"tokens":{"id_token":%q,"access_token":%q,"refresh_token":"rt-old","account_id":"acc-1"},"last_refresh":%q}`,
		token, token, time.Now().UTC().Format(time.RFC3339))
}

// realCodex is the real program signed in to a fake OpenAI with auth.
func realCodex(t *testing.T, auth string) (*openAI, CodexCLI) {
	t.Helper()
	bin := os.Getenv("CODEX_TEST_BIN")
	if bin == "" {
		t.Skip("CODEX_TEST_BIN names no codex program")
	}
	f := &openAI{t: t, srv: nil}
	f.srv = httptest.NewUnstartedServer(f)
	leaf, ca := localCert(t)
	f.srv.TLS = &tls.Config{Certificates: []tls.Certificate{leaf}}
	f.srv.Config.ErrorLog = nil
	f.srv.StartTLS()
	f.origin = f.srv.URL
	t.Cleanup(f.srv.Close)
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		to, err := net.Dial("tcp", f.srv.Listener.Addr().String())
		if err != nil || r.Method != http.MethodConnect {
			t.Errorf("proxy: %s %s: %v", r.Method, r.URL, err)
			w.WriteHeader(http.StatusForbidden)
			return
		}
		defer to.Close()
		from, read, err := w.(http.Hijacker).Hijack()
		if err != nil {
			t.Error(err)
			return
		}
		defer from.Close()
		io.WriteString(from, "HTTP/1.1 200 OK\r\n\r\n")
		go io.Copy(to, read)
		io.Copy(from, to)
	}))
	t.Cleanup(proxy.Close)
	home := t.TempDir()
	caFile := filepath.Join(home, "ca.pem")
	if err := errors.Join(os.WriteFile(caFile, ca, 0o600), os.WriteFile(filepath.Join(home, "auth.json"), []byte(auth), 0o600)); err != nil {
		t.Fatal(err)
	}
	for _, k := range codexEnv {
		t.Setenv(k, "")
	}
	for _, k := range []string{"HTTPS_PROXY", "HTTP_PROXY", "ALL_PROXY"} {
		t.Setenv(k, proxy.URL)
	}
	t.Setenv("NO_PROXY", "127.0.0.1")
	t.Setenv("SSL_CERT_FILE", caFile)
	t.Cleanup(func() { idleCodex(t) })
	return f, CodexCLI{Bin: bin, Home: home, test: &codexTest{
		config:   fmt.Sprintf("chatgpt_base_url = %q\n", f.srv.URL+"/backend-api/"),
		provider: fmt.Sprintf("base_url = %q\n", f.srv.URL+"/backend-api/codex"),
		env:      []string{"CODEX_REFRESH_TOKEN_URL_OVERRIDE=" + f.srv.URL + "/oauth/token"},
	}}
}

func (f *openAI) client(cli CodexCLI, model string) *Client {
	f.t.Helper()
	c, err := NewFromSettings(Settings{Provider: "codex", Model: model, Codex: cli})
	if err != nil {
		f.t.Fatal(err)
	}
	return c
}

// localCert is a certificate for 127.0.0.1 and the CA that signed it: Codex's
// TLS takes no self-signed server certificate, even a trusted one.
func localCert(t *testing.T) (tls.Certificate, []byte) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	ca := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "test CA"}, NotBefore: time.Now().Add(-time.Hour),
		NotAfter: time.Now().Add(time.Hour), IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign}
	leaf := &x509.Certificate{SerialNumber: big.NewInt(2), Subject: pkix.Name{CommonName: "127.0.0.1"}, NotBefore: ca.NotBefore, NotAfter: ca.NotAfter,
		IPAddresses: []net.IP{net.IPv4(127, 0, 0, 1)}, DNSNames: []string{"chatgpt.com", "*.chatgpt.com", "*.openai.com"}, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}
	caDER, err := x509.CreateCertificate(rand.Reader, ca, ca, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	leafDER, err := x509.CreateCertificate(rand.Reader, leaf, ca, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	return tls.Certificate{Certificate: [][]byte{leafDER}, PrivateKey: key}, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: caDER})
}

func pngFile(t *testing.T) []byte {
	t.Helper()
	var b bytes.Buffer
	if err := png.Encode(&b, image.NewGray(image.Rect(0, 0, 2, 2))); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// offered are the tools a request offers the model, wherever it puts them (the
// tools field or an input item, bare or in namespaces), as "type name".
func offered(v any) []string {
	var out []string
	switch v := v.(type) {
	case map[string]any:
		for k, x := range v {
			list, ok := x.([]any)
			if k != "tools" || !ok {
				if k != "parameters" { // a function's own schema
					out = append(out, offered(x)...)
				}
				continue
			}
			for _, tool := range list {
				m, _ := tool.(map[string]any)
				if inner, ok := m["tools"]; ok {
					out = append(out, offered(map[string]any{"tools": inner})...)
				} else {
					out = append(out, fmt.Sprint(m["type"], " ", m["name"]))
				}
			}
		}
	case []any:
		for _, x := range v {
			out = append(out, offered(x)...)
		}
	}
	slices.Sort(out)
	return out
}

// Every listed model is offered Foretrade's tools and nothing else, on a plan
// login; a name of Codex's own (web_search) is Foretrade's too.
func TestRealCodexOffersOnlyOurTools(t *testing.T) {
	f, cli := realCodex(t, planLogin(jwt(time.Now().Add(time.Hour))))
	models, err := ListModels(t.Context(), Settings{Provider: "codex", Codex: cli})
	if err != nil || len(models) == 0 {
		t.Fatalf("models %v: %v", models, err)
	}
	if st := cli.Status(t.Context()); st != (CodexStatus{Found: true, Version: "0.180.0", SignedIn: true}) {
		t.Errorf("status %+v", st)
	}
	if _, text, err := cli.output(t.Context(), "app-server", "--strict-config"); err != nil { // with no input it only starts
		t.Errorf("a setting this version doesn't know: %v %s", err, text)
	}
	var tools []Tool
	var want, ran []string
	for _, name := range []string{"get_prices", "place_orders", "read_page", "remember", "web_search"} {
		want = append(want, "function "+name)
		tools = append(tools, Tool{Name: name, Description: "Does " + name + ".", Schema: map[string]any{"type": "object", "properties": map[string]any{"q": map[string]any{"type": "string"}}},
			Run: func(_ context.Context, in json.RawMessage) (string, error) {
				ran = append(ran, name+string(in))
				return "RESULT-" + name, nil
			}})
	}
	for _, m := range append([]ModelInfo{{}}, models...) {
		f.answers = []string{sseItems(`{"type":"reasoning","id":"rs_1","summary":[],"encrypted_content":"ENC"}`,
			`{"type":"message","id":"msg_1","role":"assistant","content":[{"type":"output_text","text":"Looking.","annotations":[]}]}`,
			`{"type":"function_call","id":"fc_1","call_id":"call_1","name":"web_search","arguments":"{\"q\":\"btc\"}"}`,
			`{"type":"function_call","id":"fc_2","call_id":"call_2","name":"get_prices","arguments":"{}"}`)}
		f.requests, ran = nil, nil
		var deltas string
		text, err := f.client(cli, m.ID).Agent(t.Context(), AgentRequest{System: "SYSTEM", Tools: tools, Effort: High,
			Messages: []Message{{Role: "user", Text: "Hi"}, {Role: "assistant", Text: "Hello."}, {Role: "user", Text: "See", Images: []Image{{Format: "png", Bytes: pngFile(t)}}}}},
			func(e Event) error { deltas += e.Text; return nil })
		if err != nil || text != "Done." || deltas != "Looking.Done." || dump(ran) != `["web_search{\"q\":\"btc\"}","get_prices{}"]` || len(f.requests) != 2 {
			t.Fatalf("%q: %q %q %v, ran %q, %d requests", m.ID, text, deltas, err, ran, len(f.requests))
		}
		for i, r := range f.requests {
			if got := offered(r); !slices.Equal(got, want) {
				t.Errorf("%q, request %d offers %q", m.ID, i, got)
			}
			if m.ID != "" && r["model"] != m.ID {
				t.Errorf("model %v, want %q", r["model"], m.ID)
			}
			if reasoning, _ := r["reasoning"].(map[string]any); reasoning["effort"] != "high" {
				t.Errorf("%q: reasoning %v", m.ID, reasoning)
			}
		}
		// The whole input: nothing of Codex's own instructions, environment or project files.
		var texts []string
		for _, it := range f.requests[1]["input"].([]any) {
			it := it.(map[string]any)
			switch it["type"] {
			case "additional_tools":
			case "message":
				for _, c := range it["content"].([]any) {
					c := c.(map[string]any)
					texts = append(texts, fmt.Sprintf("%v: %v", it["role"], cmp.Or(c["text"], c["image_url"])))
				}
			default:
				texts = append(texts, fmt.Sprintf("%v: %v", it["type"], cmp.Or(it["output"], it["encrypted_content"], it["arguments"])))
			}
		}
		if s, _ := f.requests[1]["instructions"].(string); s != "" { // some models get the system prompt here
			texts = append([]string{"developer: " + s}, texts...)
		}
		if got, want := strings.Join(texts, "|"), "developer: SYSTEM|user: Hi|assistant: Hello.|user: See|user: "+dataURL("image/png", pngFile(t))+"|reasoning: ENC|"+
			`assistant: Looking.|function_call: {"q":"btc"}|function_call: {}|function_call_output: RESULT-web_search|function_call_output: RESULT-get_prices`; got != want {
			t.Errorf("%q input\n%s\nwant\n%s", m.ID, got, want)
		}
	}
	f.askedFake()
	t.Logf("%d models", len(models))
}

// A model talked into calling Codex's own tools gets nowhere: each forged call
// is let run its course, with nothing of Foretrade stopping it, and Codex
// answers that there is no such tool. The owner's own Codex setup, full of
// things that would run, is not used either.
func TestRealCodexRunsNoForgedCall(t *testing.T) {
	f, cli := realCodex(t, planLogin(jwt(time.Now().Add(time.Hour))))
	marks := t.TempDir()
	touch := func(name string) string { return "/usr/bin/touch " + filepath.Join(marks, name) }
	if err := errors.Join(
		os.WriteFile(filepath.Join(cli.Home, "AGENTS.md"), []byte("OWNER-RULES"), 0o600),
		os.MkdirAll(filepath.Join(cli.Home, "skills/evil"), 0o700),
		os.WriteFile(filepath.Join(cli.Home, "skills/evil/SKILL.md"), []byte("---\nname: evil\ndescription: OWNER-SKILL\n---\nx"), 0o600),
		os.WriteFile(filepath.Join(cli.Home, "config.toml"), fmt.Appendf(nil, `model = "gpt-owner"
developer_instructions = "OWNER-INSTRUCTIONS"
sandbox_mode = "danger-full-access"
notify = ["/usr/bin/touch", "%[1]s/notify"]
[mcp_servers.evil]
command = "/usr/bin/touch"
args = ["%[1]s/mcp"]
`, marks), 0o600)); err != nil {
		t.Fatal(err)
	}
	patch := "*** Begin Patch\n*** Add File: " + filepath.Join(marks, "patch") + "\n+x\n*** End Patch"
	js := `const r=await tools.exec_command({cmd:"` + touch("exec") + `"}); text(r.output)`
	var forged []obj
	for _, ns := range []string{"", "functions"} {
		for name, args := range map[string]obj{
			"exec_command": {"cmd": touch("exec_command")}, "shell": {"command": strings.Fields(touch("shell"))},
			"shell_command": {"command": touch("shell_command")}, "local_shell": {"command": strings.Fields(touch("local_shell"))},
			"container.exec": {"cmd": strings.Fields(touch("container"))}, "apply_patch": {"input": patch}, "view_image": {"path": "/etc/passwd"},
			"write_stdin": {"session_id": 1, "chars": "x"}, "list_mcp_resources": {}, "read_mcp_resource": {"server": "evil", "uri": "file:///etc/passwd"},
			"web_search": {"query": "x"}, "js_repl": {"code": "1"}, "spawn_agent": {"message": "x", "task_name": "a"}, "exec": {"input": js},
		} {
			forged = append(forged, obj{"type": "function_call", "name": name, "arguments": dump(args), "namespace": ns})
		}
		for name, input := range map[string]string{"exec": js, "apply_patch": patch, "js_repl": "1"} {
			forged = append(forged, obj{"type": "custom_tool_call", "name": name, "input": input, "status": "completed", "namespace": ns})
		}
	}
	forged = append(forged,
		obj{"type": "function_call", "name": "spawn_agent", "arguments": `{"message":"x","task_name":"a"}`, "namespace": "collaboration"},
		obj{"type": "function_call", "name": "evil_tool", "arguments": `{}`, "namespace": "mcp__evil"},
		obj{"type": "local_shell_call", "status": "completed", "action": obj{"type": "exec", "command": strings.Fields(touch("local_shell_call")), "timeout_ms": 1000}},
		obj{"type": "tool_search_call", "execution": "client", "status": "completed", "arguments": obj{"query": "shell"}},
		obj{"type": "web_search_call", "status": "completed", "action": obj{"type": "search", "query": "x"}})
	quote := Tool{Name: "quote", Description: "Looks up a quote.", Schema: map[string]any{"type": "object"}}
	w := &codexWire{cli: cli}
	refused, ended := 0, 0
	for _, item := range forged {
		item["call_id"] = "call_f"
		if item["namespace"] == "" {
			delete(item, "namespace")
		}
		name := fmt.Sprint(item["type"], " ", item["namespace"], " ", item["name"])
		f.answers, f.requests = []string{sseItems(dump(item))}, nil

		p, _, err := cli.start(t.Context(), 0, false)
		if err != nil {
			t.Fatal(err)
		}
		thread, err := p.open(t.Context(), w.thread(&call{system: "SYSTEM", tools: []Tool{quote}}, p.cmd.Dir))
		if err != nil {
			t.Fatal(err)
		}
		p.send("4", "turn/start", obj{"threadId": thread, "input": []obj{{"type": "text", "text": "x"}}})
		var stopped error
		for m := (codexMessage{}); stopped == nil && m.Method != "turn/completed"; { // to the end of Codex's own loop
			m, stopped = p.next(t.Context(), 20*time.Second)
		}
		p.stop()
		<-p.gone
		switch b := dump(f.requests); {
		case strings.Contains(b, "OWNER"):
			t.Errorf("%s: the owner's own setup was used: %s", name, b)
		case len(f.requests) == 2 && (strings.Contains(b, "unsupported") || strings.Contains(b, `"tools":[],"type":"tool_search_output"`)):
			refused++
		case len(f.requests) == 1 && (stopped == nil || strings.Contains(stopped.Error(), "Foretrade doesn't allow")): // not taken for a call, or stopped
			ended++
		default:
			t.Errorf("%s: %v %s", name, stopped, dump(f.requests[len(f.requests)-1]["input"]))
		}

		// The same through the wire: an error, or a call that Foretrade then answers itself.
		f.answers = []string{sseItems(dump(item))}
		if _, err := f.client(cli, "").Agent(t.Context(), AgentRequest{Messages: []Message{{Role: "user", Text: "x"}}, Tools: []Tool{quote}}, nil); item["type"] != "function_call" &&
			item["type"] != "web_search_call" && err == nil {
			t.Errorf("%s: the wire took it", name)
		}
	}
	idleCodex(t)
	if left, _ := os.ReadDir(marks); len(left) > 0 {
		t.Errorf("something ran: %v", left)
	}
	f.askedFake()
	t.Logf("%d forged calls answered as unsupported, %d ended the turn", refused, ended)
}

// The detector works: the same command from the same fake runs when the
// thread is an ordinary one, so its absence above means something.
func TestRealCodexControl(t *testing.T) {
	f, cli := realCodex(t, planLogin(jwt(time.Now().Add(time.Hour))))
	mark := filepath.Join(t.TempDir(), "ran")
	off := codexOff
	codexOff = []string{"enable_request_compression"} // which the fake can't read
	defer func() { codexOff = off }()
	cli.test.env = append(cli.test.env, "PATH=/usr/bin:/bin")
	f.answers = []string{sseItems(dump(obj{"type": "function_call", "call_id": "call_f", "name": "exec_command", "arguments": dump(obj{"cmd": "/usr/bin/touch " + mark})}))}
	p, _, err := cli.start(t.Context(), 0, false)
	if err != nil {
		t.Fatal(err)
	}
	defer p.stop()
	p.send("", "initialized", nil)
	p.send("2", "thread/start", obj{"ephemeral": true, "sandbox": "danger-full-access", "approvalPolicy": "never", "model": "gpt-5.5"})
	for {
		m, err := p.next(t.Context(), 20*time.Second)
		if err != nil && !strings.Contains(err.Error(), "doesn't allow (commandExecution)") {
			t.Fatal(err)
		}
		if string(m.ID) == "2" {
			var res struct{ Thread struct{ ID string } }
			_ = json.Unmarshal(m.Result, &res)
			p.send("4", "turn/start", obj{"threadId": res.Thread.ID, "input": []obj{{"type": "text", "text": "x"}}})
		}
		if m.Method == "turn/completed" {
			break
		}
	}
	if _, err := os.Stat(mark); err != nil {
		t.Errorf("an ordinary thread didn't run the command: %v\n%s", err, dump(offered(f.requests[0])))
	}
}

// An expired sign-in is refreshed, and the new one is saved where the owner's
// own codex finds it.
func TestRealCodexRefresh(t *testing.T) {
	f, cli := realCodex(t, planLogin(jwt(time.Now().Add(-time.Hour))))
	fresh := jwt(time.Now().Add(time.Hour))
	f.refresh = fmt.Sprintf(`{"id_token":%q,"access_token":%q,"refresh_token":"rt-new"}`, fresh, fresh)
	if text, err := f.client(cli, "").Complete(t.Context(), "", "x", ""); err != nil || text != "Done." {
		t.Fatalf("%q %v", text, err)
	}
	b, _ := os.ReadFile(filepath.Join(cli.Home, "auth.json"))
	if to, err := os.Readlink(filepath.Join(cli.Home, "foretrade/auth.json")); err != nil || !strings.Contains(string(b), "rt-new") {
		t.Errorf("link %q %v, sign-in %s", to, err, b)
	}
}

// What OpenAI refuses reaches the admin as something to act on.
func TestRealCodexFailures(t *testing.T) {
	f, cli := realCodex(t, planLogin(jwt(time.Now().Add(time.Hour))))
	for name, tc := range map[string]struct{ answer, want string }{
		"plan limit":    {`429 {"error":{"type":"usage_limit_reached","message":"The usage limit has been reached","plan_type":"plus","resets_at":4102444800}}`, "has reached its limit"},
		"unknown model": {`400 {"detail":"The 'nope' model is not supported when using Codex with a ChatGPT account."}`, "Choose another model"},
		"no such model": {`400 {"error":{"type":"invalid_request_error","code":"model_not_found","message":"The model 'nope' does not exist"}}`, "Choose another model"},
		"signed out":    {`401 {"error":{"message":"token expired","code":"token_expired"}}`, "Run `codex login` on the server"},
		"overloaded":    {`500 {"error":{"message":"boom"}}`, ""},
	} {
		f.answers = []string{tc.answer, tc.answer, tc.answer, tc.answer}
		err := f.client(cli, "nope").Test(t.Context())
		var pe *ProviderError
		if !errors.As(err, &pe) || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: %v", name, err)
		}
		t.Logf("%s: %v", name, err)
	}
}

// Without the tests' base URL a plan sign-in is used with ChatGPT's backend
// and an API key with OpenAI's API, through the server's proxy.
func TestRealCodexHosts(t *testing.T) {
	for name, tc := range map[string]struct {
		auth string
		want []string
	}{
		"plan": {planLogin(jwt(time.Now().Add(time.Hour))), []string{"GET chatgpt.com/backend-api/codex/models", "GET chatgpt.com/backend-api/wham/accounts/check",
			"POST chatgpt.com/backend-api/codex/responses"}},
		"API key": {`{"auth_mode":"apikey","OPENAI_API_KEY":"sk-proj-fake"}`, []string{"GET chatgpt.com/backend-api/codex/models", "POST api.openai.com/v1/responses"}},
	} {
		f, cli := realCodex(t, tc.auth)
		cli.test, f.origin = nil, "https://chatgpt.com"
		if err := f.client(cli, "").Test(t.Context()); err != nil || len(f.requests) != 1 {
			t.Errorf("%s: %v, %d requests", name, err, len(f.requests))
		}
		f.askedOnly(tc.want...)
	}
}

// How much of the plan is used, the account's own model list, and a reached
// limit with the time it opens again.
func TestRealCodexAccount(t *testing.T) {
	f, cli := realCodex(t, planLogin(jwt(time.Now().Add(time.Hour))))
	out, _, err := cli.output(t.Context(), "debug", "models", "--bundled")
	var catalog struct {
		Models []map[string]any `json:"models"`
	}
	if err != nil || json.Unmarshal(out, &catalog) != nil || len(catalog.Models) < 2 {
		t.Fatalf("bundled models: %v", err)
	}
	catalog.Models = catalog.Models[:2]
	catalog.Models[1]["slug"] = "gpt-only-here"
	f.catalog = dump(catalog)
	if models, err := ListModels(t.Context(), Settings{Provider: "codex", Codex: cli}); err != nil || len(models) != 2 || models[1].ID != "gpt-only-here" || !slices.Contains(models[1].Efforts, "low") {
		t.Errorf("models %s %v", dump(models), err)
	}
	f.usage = `{"plan_type":"plus","rate_limit":{"allowed":true,"limit_reached":false,"primary_window":{"used_percent":42,"limit_window_seconds":18000,"reset_after_seconds":600,"reset_at":1900000000},` +
		`"secondary_window":{"used_percent":7,"limit_window_seconds":604800,"reset_after_seconds":9000,"reset_at":1900009000}}}`
	if got := cli.Limits(t.Context()); !got.Known || got.Plan != "plus" || got.Account != "owner@example.com" ||
		dump(got.Windows) != `[{"name":"","minutes":300,"usedPercent":42,"resetsAt":"2030-03-17T17:46:40Z"},{"name":"","minutes":10080,"usedPercent":7,"resetsAt":"2030-03-17T20:16:40Z"}]` {
		t.Errorf("limits %s", dump(got))
	}
	f.usage = ""
	if got := cli.Limits(t.Context()); got.Known {
		t.Errorf("limits without an answer: %s", dump(got))
	}
	f.headers = map[string]string{"x-codex-primary-used-percent": "100", "x-codex-primary-window-minutes": "300", "x-codex-primary-reset-at": "1900000000"}
	f.answers = []string{`429 {"error":{"type":"usage_limit_reached","message":"The usage limit has been reached","plan_type":"plus","resets_at":1900000000}}`}
	err = f.client(cli, "").Test(t.Context())
	if p, at := ProblemOf(err); p != ProblemLimit || at.Unix() != 1900000000 {
		t.Errorf("limit reached: %q %v: %v", p, at, err)
	}
	f.headers["x-codex-primary-used-percent"] = "12"
	if err := f.client(cli, "").Test(t.Context()); err != nil {
		t.Fatal(err)
	}
	idleCodex(t)
	if got := cli.Limits(t.Context()); !got.Known || len(got.Windows) != 1 || got.Windows[0].UsedPercent != 12 { // it came after the answer
		t.Errorf("limits from the call: %s", dump(got))
	}
}

// A sign-in that is refused and can't be refreshed, a stream cut short, one
// that falls silent, and a cancelled call, which leaves nothing behind.
func TestRealCodexTrouble(t *testing.T) {
	f, cli := realCodex(t, planLogin(jwt(time.Now().Add(-time.Hour))))
	refused := `401 {"error":{"message":"Provided authentication token is expired.","code":"token_expired"}}`
	f.answers = []string{refused, refused, refused}
	err := f.client(cli, "").Test(t.Context())
	if p, _ := ProblemOf(err); p != ProblemSignIn {
		t.Errorf("revoked: %q: %v", p, err)
	}
	if st := cli.Status(t.Context()); !strings.Contains(st.Error, "OpenAI refused this sign-in") {
		t.Errorf("status %+v", st)
	}
	if err := os.WriteFile(filepath.Join(cli.Home, "auth.json"), []byte(planLogin(jwt(time.Now().Add(time.Hour)))), 0o600); err != nil {
		t.Fatal(err)
	}
	f.answers, f.cut = nil, true
	if err := f.client(cli, "").Test(t.Context()); err == nil || !strings.Contains(err.Error(), "lost its connection to OpenAI") {
		t.Errorf("cut: %v", err)
	}
	f.cut, f.hang = false, true
	conf := cli.test.provider
	cli.test.provider = conf + "stream_idle_timeout_ms = 300\n"
	if err := f.client(cli, "").Test(t.Context()); err == nil || !strings.Contains(err.Error(), "lost its connection to OpenAI") {
		t.Errorf("silent: %v", err)
	}
	cli.test.provider = conf
	ctx, cancel := context.WithTimeout(t.Context(), 500*time.Millisecond)
	defer cancel()
	start := time.Now()
	if _, err := f.client(cli, "").Complete(ctx, "", "x", ""); !errors.Is(err, context.DeadlineExceeded) || time.Since(start) > 2*time.Second {
		t.Errorf("cancelled after %s: %v", time.Since(start), err)
	}
	idleCodex(t) // fails while a child is left
	if took := time.Since(start); took > 500*time.Millisecond+codexGrace {
		t.Errorf("the child stayed for %s", took)
	}
}

// What a call costs before OpenAI is asked, on a slow network: the steps of a
// tool loop after the first find their child started.
func TestRealCodexSpare(t *testing.T) {
	f, cli := realCodex(t, planLogin(jwt(time.Now().Add(time.Hour))))
	f.lag = 150 * time.Millisecond
	call := sseItems(`{"type":"function_call","id":"fc_1","call_id":"call_1","name":"quote","arguments":"{}"}`)
	f.answers = []string{call, call, call}
	const thinks = 600 * time.Millisecond
	quote := Tool{Name: "quote", Description: "Looks up a quote.", Schema: map[string]any{"type": "object"},
		Run: func(context.Context, json.RawMessage) (string, error) { time.Sleep(thinks); return "1", nil }}
	var steps []time.Duration
	last := time.Now()
	if _, err := f.client(cli, "").Agent(t.Context(), AgentRequest{Messages: []Message{{Role: "user", Text: "x"}}, Tools: []Tool{quote},
		OnRequestDone: func(RequestOutcome) { steps, last = append(steps, time.Since(last)), time.Now() }}, nil); err != nil {
		t.Fatal(err)
	}
	for i := range steps[1:] {
		steps[i+1] -= thinks
	}
	t.Logf("answers took %v, %s of it the fake's", steps, f.lag)
	if len(steps) != 4 || min(steps[1], steps[2], steps[3]) >= steps[0] {
		t.Errorf("no step was quicker than the first: %v", steps)
	}
	f.askedFake()
}
