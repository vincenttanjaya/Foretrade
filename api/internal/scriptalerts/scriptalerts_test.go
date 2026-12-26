package scriptalerts

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/vincenttanjaya/Foretrade/api/internal/app"
	"github.com/vincenttanjaya/Foretrade/api/internal/app/apptest"
	"github.com/vincenttanjaya/Foretrade/api/internal/httpx"
	"github.com/vincenttanjaya/Foretrade/api/internal/store/storetest"
)

type state struct {
	Address *Address
	Server  Server
	Signals []Signal
}

func newEnv(t *testing.T) *apptest.Env {
	e := apptest.New(t, func(mux *http.ServeMux, d *app.Deps) { Register(mux, mux, d) }, apptest.Options{})
	e.AppURL = "https://trade.example.com"
	return e
}

// address makes the env user's address and returns its path.
func address(t *testing.T, e *apptest.Env) string {
	t.Helper()
	w := e.Do("POST", "/api/script-alerts/address", nil)
	url := apptest.JSON[struct{ URL string }](t, w).URL
	path, ok := strings.CutPrefix(url, "https://trade.example.com")
	if w.Code != 201 || !ok || !strings.HasPrefix(path, httpx.HookPath+httpx.HookTokenPrefix) || len(path) != len(httpx.HookPath)+4+43 || w.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("create: %d %s", w.Code, w.Body)
	}
	return path
}

func read(t *testing.T, e *apptest.Env) state {
	t.Helper()
	return apptest.JSON[state](t, e.Do("GET", "/api/script-alerts?limit=500", nil))
}

func exec(t *testing.T, e *apptest.Env, sql string, args ...any) {
	t.Helper()
	if _, err := e.DB.Exec(context.Background(), sql, args...); err != nil {
		t.Fatal(err)
	}
}

func TestReceive(t *testing.T) {
	e := newEnv(t)
	if s := read(t, e); s.Address != nil || s.Signals == nil || len(s.Signals) != 0 || s.Server.Origin != "https://trade.example.com" || !s.Server.HTTPS || s.Server.Problem != "" {
		t.Fatalf("before: %+v", s)
	}
	if w := e.Do("POST", "/api/script-alerts/test", map[string]string{"message": "Buy NVDA"}); w.Code != 409 {
		t.Fatalf("test without an address: %d %s", w.Code, w.Body)
	}
	if w := e.Do("PATCH", "/api/script-alerts/address", map[string]bool{"notify": false}); w.Code != 404 {
		t.Fatalf("notify without an address: %d", w.Code)
	}
	path := address(t, e)
	token := strings.TrimPrefix(path, httpx.HookPath)

	// The token is stored only as its hash.
	var stored string
	e.DB.QueryRow(context.Background(), "select script_webhooks::text from script_webhooks where user_id = $1", e.User).Scan(&stored)
	if stored == "" || strings.Contains(stored, token) || !strings.Contains(stored, fmt.Sprintf("%x", hash(token))) {
		t.Fatalf("stored %q", stored)
	}

	send := func(body, status string) {
		t.Helper()
		w := e.DoAs(nil, "POST", path, body) // no session
		if w.Code != 200 || apptest.JSON[struct{ Status string }](t, w).Status != status || len(w.Result().Cookies()) != 0 {
			t.Fatalf("%s: %d %s", body, w.Code, w.Body)
		}
	}
	send(`{"symbol":"NVDAUSDT","action":"buy","price":"180.5","interval":"60","note":"cross <b>up</b>"}`, statusOK)
	send("sell NYSE:AMC", statusNoMap)
	send(`{"event":"alert","symbol":"NVDA","price":180}`, statusBad)
	s := read(t, e).Signals
	if len(s) != 3 {
		t.Fatalf("signals %+v", s)
	}
	if n := s[2]; n.Status != statusOK || *n.Symbol != "NVDA" || n.Ticker != "NVDAUSDT" || *n.Action != "buy" || *n.Price != 180.5 || n.Interval != "60" || n.Note != "cross <b>up</b>" || n.Count != 1 || n.Test {
		t.Errorf("signal %+v", n)
	}
	if n := s[1]; n.Symbol != nil || n.Ticker != "NYSE:AMC" || *n.Action != "sell" {
		t.Errorf("unknown %+v", n)
	}
	if n := s[0]; n.Symbol != nil || n.Action != nil || n.Reason == "" || n.Raw != `{"event":"alert","symbol":"NVDA","price":180}` {
		t.Errorf("not understood %+v", n)
	}

	// A limit and another user's view.
	if n := len(apptest.JSON[state](t, e.Do("GET", "/api/script-alerts?limit=1", nil)).Signals); n != 1 {
		t.Errorf("limit 1: %d", n)
	}
	for _, bad := range []string{"0", "501", "x"} {
		if w := e.Do("GET", "/api/script-alerts?limit="+bad, nil); w.Code != 400 {
			t.Errorf("limit %s: %d", bad, w.Code)
		}
	}
	other := storetest.User(t, e.DB)
	if s := apptest.JSON[state](t, e.DoAs(e.Session(other), "GET", "/api/script-alerts", nil)); s.Address != nil || len(s.Signals) != 0 {
		t.Errorf("another user sees %+v", s)
	}

	for body, code := range map[string]int{"": 400, " \n\x00 ": 400, strings.Repeat("x", maxBody+1): 413, strings.Repeat("x", maxBody): 200} {
		if w := e.DoAs(nil, "POST", path, body); w.Code != code {
			t.Errorf("%d bytes: %d %s, want %d", len(body), w.Code, w.Body, code)
		}
	}
	if raw := read(t, e).Signals[0].Raw; len([]rune(raw)) != maxRaw {
		t.Errorf("kept %d characters of a long message", len([]rune(raw)))
	}
}

// Unknown, replaced and deleted addresses and a disabled account's answer
// alike and store nothing.
func TestReceiveRefusals(t *testing.T) {
	e := newEnv(t)
	first := address(t, e)
	second := address(t, e) // replaces it
	const buy = `{"symbol":"NVDA","action":"buy"}`
	want := e.DoAs(nil, "POST", httpx.HookPath+"fth_"+strings.Repeat("A", 43), buy)
	if want.Code != 404 {
		t.Fatalf("unknown token: %d %s", want.Code, want.Body)
	}
	refused := func(name, path string) {
		t.Helper()
		w := e.DoAs(nil, "POST", path, buy)
		if w.Code != 404 || w.Body.String() != want.Body.String() || fmt.Sprint(w.Header()) != fmt.Sprint(want.Header()) {
			t.Errorf("%s: %d %v %s", name, w.Code, w.Header(), w.Body)
		}
	}
	refused("replaced", first)
	refused("no token shape", httpx.HookPath+"x")
	exec(t, e, "update users set disabled_at = now() where id = $1", e.User)
	refused("disabled", second)
	if _, err := save(context.Background(), e.DB, e.User, hash(strings.TrimPrefix(second, httpx.HookPath)), buy, false); err == nil {
		t.Error("stored for an account disabled after the look-up")
	}
	exec(t, e, "update users set disabled_at = null where id = $1", e.User)
	if _, err := save(context.Background(), e.DB, e.User, hash(strings.TrimPrefix(first, httpx.HookPath)), buy, false); err == nil {
		t.Error("stored for an address replaced after the look-up")
	}
	if n := len(read(t, e).Signals); n != 0 {
		t.Fatalf("%d signals stored", n)
	}
	if w := e.DoAs(nil, "POST", second, buy); w.Code != 200 {
		t.Fatalf("current address: %d %s", w.Code, w.Body)
	}
	if w := e.Do("DELETE", "/api/script-alerts/address", nil); w.Code != 204 {
		t.Fatalf("delete: %d", w.Code)
	}
	refused("deleted", second)
	if s := read(t, e); s.Address != nil || len(s.Signals) != 1 {
		t.Errorf("after delete: %+v", s)
	}
	if w := e.Do("DELETE", "/api/script-alerts/address", nil); w.Code != 204 {
		t.Errorf("delete again: %d", w.Code)
	}
}

func TestRepeats(t *testing.T) {
	e := newEnv(t)
	path := address(t, e)
	send := func(body string) { t.Helper(); e.DoAs(nil, "POST", path, body) }
	counts := func() string {
		var out []string
		for _, s := range read(t, e).Signals {
			out = append(out, fmt.Sprintf("%s%s×%d", s.Ticker, map[bool]string{true: "t"}[s.Test], s.Count))
		}
		return strings.Join(out, " ")
	}
	send(`{"symbol":"NVDA","action":"buy","price":180,"time":"2026-10-20T10:00:00Z"}`)
	send(`{"symbol":"NVDA","action":"buy","price":181,"time":"2026-10-20T10:01:00Z"}`) // the price and time may move
	send(`{"symbol":"TSLA","action":"buy"}`)
	send(`{"symbol":"NVDA","action":"buy"}`)
	if got := counts(); got != "TSLA×1 NVDA×3" {
		t.Fatalf("repeats: %s", got)
	}
	if s := read(t, e).Signals[1]; *s.Price != 180 || !s.LastAt.After(s.ReceivedAt) {
		t.Errorf("the first is kept: %+v", s)
	}
	e.Do("POST", "/api/script-alerts/test", map[string]string{"message": `{"symbol":"NVDA","action":"buy"}`}) // a test never counts on a real one
	send(`{"symbol":"NVDA","action":"sell"}`)
	send(`{"symbol":"NVDA","action":"buy"}`) // after a sell it is news again
	send("gibberish")
	send("gibberish")
	send("other gibberish")
	if got := counts(); got != "×1 ×2 NVDA×1 NVDA×1 NVDAt×1 TSLA×1 NVDA×3" {
		t.Fatalf("mixed: %s", got)
	}
	exec(t, e, "update script_signals set received_at = received_at - interval '6 minutes'")
	send(`{"symbol":"TSLA","action":"buy"}`)
	if got := counts(); !strings.HasPrefix(got, "TSLA×1 ") {
		t.Fatalf("after the window: %s", got)
	}
}

func TestSendATest(t *testing.T) {
	e := newEnv(t)
	address(t, e)
	for message, want := range map[string]string{
		`{"symbol":"{{symbol}}","action":"buy","price":"{{close}}"}`: "ok NVDA buy",
		`{"symbol":"{{ticker}}","exchange":"{{exchange}}","action":"{{strategy.order.action}}","price":"{{close}}","interval":"{{interval}}","time":"{{time}}"}`: "ok NVDA buy",
		`{"symbol":"{{sybmol}}","action":"buy"}`: "not_understood",
	} {
		w := e.Do("POST", "/api/script-alerts/test", map[string]string{"message": message})
		s := apptest.JSON[struct{ Signal Signal }](t, w).Signal
		got := s.Status
		if s.Symbol != nil {
			got += " " + *s.Symbol + " " + *s.Action
		}
		if w.Code != 201 || got != want || !s.Test || s.Status == statusOK && (s.Price == nil || *s.Price != 180.5) {
			t.Errorf("%s: %d %+v", message, w.Code, s)
		}
	}
	for _, bad := range []string{`{"message":""}`, `{"message":"` + strings.Repeat("x", maxBody+1) + `"}`, `{}`, `[]`} {
		if w := e.Do("POST", "/api/script-alerts/test", bad); w.Code != 400 {
			t.Errorf("%.30s: %d", bad, w.Code)
		}
	}
	if w := e.Do("PATCH", "/api/script-alerts/address", `{}`); w.Code != 400 {
		t.Errorf("empty patch: %d", w.Code)
	}
}

// A flood is cut off per address and per client network, kept to the newest
// 500, and lets no more than ten items an hour into the bell, also when the
// rows those ten were have been pushed out.
func TestFlood(t *testing.T) {
	e := newEnv(t)
	path := address(t, e)
	codes := map[int]int{}
	for i := range perUser + 5 {
		codes[e.DoAs(nil, "POST", path, fmt.Sprintf("Buy NVDA at %d", i)).Code]++
	}
	if codes[200] != perUser || codes[429] != 5 {
		t.Fatalf("one address: %v", codes)
	}
	for range perNetwork - perUser - 5 {
		e.DoAs(nil, "POST", httpx.HookPath+"x", "x")
	}
	if w := e.DoAs(nil, "POST", httpx.HookPath+"x", "x"); w.Code != 429 || w.Header().Get("Retry-After") == "" {
		t.Fatalf("one network: %d", w.Code)
	}

	sum := hash(strings.TrimPrefix(path, httpx.HookPath))
	burst := func(n int) {
		t.Helper()
		for i := range n {
			if _, err := save(context.Background(), e.DB, e.User, sum, fmt.Sprintf(`{"symbol":"NVDA","action":"buy","note":"%d"}`, i), false); err != nil {
				t.Fatal(err)
			}
		}
	}
	burst(3)
	exec(t, e, `insert into script_signals (user_id, status, raw, key, bell) select $1, 'not_understood', 'x', '\x00', 'held' from generate_series(1, $2::int)`, e.User, keepSignals)
	burst(20)
	var kept, items int
	e.DB.QueryRow(context.Background(), "select count(*), count(*) filter (where bell = 'item') from script_signals where user_id = $1", e.User).Scan(&kept, &items)
	if items != bellPerHour || kept < keepSignals || kept > keepSignals+bellPerHour {
		t.Fatalf("kept %d, %d in the bell", kept, items)
	}
	if s := read(t, e).Signals; len(s) != keepSignals || s[0].Note != "19" {
		t.Errorf("newest first: %d, %s", len(s), s[0].Note)
	}
	bell, err := Bell(context.Background(), e.DB, e.User)
	if err != nil || len(bell) < bellPerHour+1 || len(bell) > bellPerHour+2 { // two summaries when the hour turns mid-test
		t.Fatalf("bell: %d, %v", len(bell), err)
	}
	if last := bell[len(bell)-1]; last.Kind != "script_alert_more" {
		t.Errorf("summary %+v", last)
	}

	// Two hours on, the cap starts again.
	exec(t, e, "update script_signals set received_at = received_at - interval '2 hours'")
	save(context.Background(), e.DB, e.User, sum, "sell NVDA", false)
	e.DB.QueryRow(context.Background(), "select count(*), count(*) filter (where bell = 'item') from script_signals where user_id = $1", e.User).Scan(&kept, &items)
	if kept != keepSignals || items < 1 {
		t.Errorf("two hours on: kept %d, %d in the bell", kept, items)
	}
}

// What the bell, and so an email, says holds nothing the message wrote freely.
func TestBell(t *testing.T) {
	e := newEnv(t)
	path := address(t, e)
	e.DoAs(nil, "POST", path, `{"symbol":"NVDA","action":"buy","price":180.5,"interval":"60","note":"visit evil.example"}`)
	e.DoAs(nil, "POST", path, `{"symbol":"EVIL.EXAMPLE","exchange":"NYSE","action":"sell"}`)
	e.DoAs(nil, "POST", path, "visit evil.example")
	e.Do("POST", "/api/script-alerts/test", map[string]string{"message": "Close TSLA"})
	if w := e.Do("PATCH", "/api/script-alerts/address", map[string]bool{"notify": false}); w.Code != 200 || apptest.JSON[struct{ Address Address }](t, w).Address.Notify {
		t.Fatalf("notify off: %d %s", w.Code, w.Body)
	}
	e.DoAs(nil, "POST", path, "Buy AAPL")
	items, err := Bell(context.Background(), e.DB, e.User)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, it := range items {
		got = append(got, it.Kind+": "+it.Title+" | "+it.Body)
		if it.Link != "/signals?tab=alerts" || it.At.IsZero() || it.ID == "" {
			t.Errorf("item %+v", it)
		}
	}
	want := []string{
		"script_alert: Test · Script alert: close TSLA | nothing is ordered until you confirm a ticket",
		"script_alert_unread: Script alert not understood | Open Signals to see what arrived",
		"script_alert: Script alert: sell a symbol not in Foretrade | open Signals to see which",
		"script_alert: Script alert: buy NVDA | Price 180.5 · interval 60 · nothing is ordered until you confirm a ticket",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("bell:\n%s", strings.Join(got, "\n"))
	}
	// Replacing the address keeps the choice.
	address(t, e)
	if a := read(t, e).Address; a == nil || a.Notify {
		t.Errorf("notify after replacing: %+v", a)
	}
}

func TestServerOf(t *testing.T) {
	for url, want := range map[string]Server{
		"https://trade.example.com":      {"https://trade.example.com", "", true},
		"https://trade.example.com:443/": {"https://trade.example.com:443", "", true},
		"http://203.0.113.7":             {"http://203.0.113.7", "", false},
		"https://trade.example.com:8443": {"https://trade.example.com:8443", "port", true},
		"http://trade.example.com:8080":  {"http://trade.example.com:8080", "port", false},
		"http://localhost:8080":          {"http://localhost:8080", "local", false},
		"https://app.localhost":          {"https://app.localhost", "local", true},
		"http://127.0.0.1":               {"http://127.0.0.1", "local", false},
		"http://[::1]:8080":              {"http://[::1]:8080", "local", false},
		"http://0.0.0.0":                 {"http://0.0.0.0", "local", false},
		"http://192.168.1.20:8080":       {"http://192.168.1.20:8080", "private", false},
		"http://10.0.0.2":                {"http://10.0.0.2", "private", false},
		"https://100.101.102.103":        {"https://100.101.102.103", "private", true},
		"http://169.254.1.1":             {"http://169.254.1.1", "private", false},
		"https://nas":                    {"https://nas", "private", true},
		"https://nas.local":              {"https://nas.local", "private", true},
		"https://[2001:db8::1]":          {"https://[2001:db8::1]", "ipv6", true},
		"":                               {"", "unset", false},
		"trade.example.com":              {"", "unset", false},
		"ftp://trade.example.com":        {"", "unset", false},
	} {
		if got := serverOf(url); got != want {
			t.Errorf("serverOf(%q) = %+v, want %+v", url, got, want)
		}
	}
}

// A message that dribbles in is dropped, not waited for.
func TestSlowBody(t *testing.T) {
	if testing.Short() {
		t.Skip("waits for the read deadline")
	}
	e := newEnv(t)
	path := address(t, e)
	srv := httptest.NewServer(httpx.BodyDeadline(e.Mux))
	defer srv.Close()
	req, _ := http.NewRequest("POST", srv.URL+path, dribble{})
	start := time.Now()
	res, err := srv.Client().Do(req)
	if err == nil {
		res.Body.Close()
		if res.StatusCode != http.StatusRequestTimeout {
			t.Errorf("status %d", res.StatusCode)
		}
	}
	if d := time.Since(start); d < bodyWait-time.Second || d > bodyWait+4*time.Second {
		t.Errorf("answered after %v", d)
	}
	if n := len(read(t, e).Signals); n != 0 {
		t.Errorf("%d signals", n)
	}
}

type dribble struct{}

func (dribble) Read(p []byte) (int, error) {
	time.Sleep(200 * time.Millisecond)
	return copy(p, "x"), nil
}
