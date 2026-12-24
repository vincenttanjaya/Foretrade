package main

import (
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"
)

// Chart scripts post to a user's private address over the real server: with no
// session, any content type and any origin, on that one route only. A signal is
// kept and put in the bell and orders nothing; a replaced address, a disabled
// account and a flood are refused; the token is in no log and no table, and
// deleting the account takes everything with it.
func TestIntegrationScriptAlerts(t *testing.T) {
	s := boot(t, options{})
	user := s.signIn(t)
	create := func() string {
		t.Helper()
		got := user.call("POST", "/api/script-alerts/address", "{}", 201)
		shape(t, got, "", "url address")
		u, err := url.Parse(str(t, got, "url"))
		if err != nil || !strings.HasPrefix(u.Path, "/api/hooks/alerts/fth_") || len(u.Path) != 65 {
			t.Fatalf("address %v", got)
		}
		return u.Path
	}
	post := func(path, contentType, origin, body string) (int, string) {
		t.Helper()
		req, err := http.NewRequest("POST", s.url+path, strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		if contentType != "" {
			req.Header.Set("Content-Type", contentType)
		}
		if origin != "" {
			req.Header.Set("Origin", origin)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		if len(resp.Cookies()) != 0 || resp.Header.Get("Access-Control-Allow-Origin") != "" {
			t.Errorf("%s: headers %v", path, resp.Header)
		}
		return resp.StatusCode, strings.TrimSpace(string(b))
	}

	first := create()
	for _, m := range []struct{ contentType, origin, body, status string }{
		{"text/plain; charset=utf-8", "", "Buy NVDA", "ok"},
		{"application/json; charset=utf-8", "", `{"symbol":"TSLAUSDT","action":"short","price":"250.1"}`, "ok"},
		{"", "https://evil.example", `{"id":"a1","note":"{\"symbol\":\"SKHYNIX\",\"action\":\"exit long\"}"}`, "ok"},
		{"application/x-www-form-urlencoded", "", "sell NASDAQ:RIVN", "unknown_symbol"},
		{"application/json", "", `{"id":"a2","symbol":"NVDA","note":"look <img src=x>"}`, "not_understood"},
	} {
		if code, b := post(first, m.contentType, m.origin, m.body); code != 200 || b != `{"status":"`+m.status+`"}` {
			t.Fatalf("%s: %d %s", m.body, code, b)
		}
	}
	// The exemption is that route's alone.
	for _, path := range []string{"/api/script-alerts/test", "/api/orders", "/api/hooks/alerts/", "/api/hooks/other", first + "/more"} {
		if code, b := post(path, "text/plain", "", "Buy NVDA"); code != 403 {
			t.Errorf("%s without the CSRF check: %d %s", path, code, b)
		}
	}
	if resp, err := http.Get(s.url + first); err != nil || resp.StatusCode == 200 {
		t.Errorf("GET the address: %v %v", resp.StatusCode, err)
	}

	got := user.call("GET", "/api/script-alerts", nil, 200)
	shape(t, got, "", "address server signals")
	shape(t, got, "address", "createdAt notify")
	shape(t, got, "server", "origin problem https")
	shapeAll(t, got, "signals", "id status symbol ticker action price interval note sentAt reason raw test count receivedAt lastAt")
	var read []string
	for _, x := range list(t, got, "signals") {
		read = append(read, fmt.Sprintf("%v %v", at(t, x, "action"), at(t, x, "symbol")))
	}
	if want := "<nil> <nil>, sell <nil>, close SKHX, sell TSLA, buy NVDA"; strings.Join(read, ", ") != want {
		t.Fatalf("signals %s, want %s", strings.Join(read, ", "), want)
	}
	if raw := str(t, got, "signals.0.raw"); raw != `{"id":"a2","symbol":"NVDA","note":"look <img src=x>"}` {
		t.Errorf("raw %q", raw)
	}
	bell := user.call("GET", "/api/notifications", nil, 200)
	if num(t, bell, "unread") != 5 || str(t, bell, "items.4.title") != "Script alert: buy NVDA" || str(t, bell, "items.0.kind") != "script_alert_unread" {
		t.Errorf("bell %v", bell)
	}
	if n := s.count(t, "select (select count(*) from trades) + (select count(*) from positions) + (select count(*) from ai_usage)"); n != 0 {
		t.Errorf("an alert left %d trades, positions or AI calls", n)
	}

	// Replaced: the old address stops at once and answers like one that never was.
	second := create()
	_, unknown := post("/api/hooks/alerts/fth_"+strings.Repeat("A", 43), "text/plain", "", "Buy NVDA")
	if code, b := post(first, "text/plain", "", "Buy NVDA"); code != 404 || b != unknown {
		t.Errorf("replaced: %d %s, unknown %s", code, b, unknown)
	}
	if code, _ := post(second, "text/plain", "", strings.Repeat("x", 9000)); code != 413 {
		t.Errorf("9,000 bytes: %d", code)
	}

	// An admin disables the account, then enables it again.
	admin := s.signIn(t)
	if _, err := s.db.Exec(t.Context(), "update users set role = 'admin' where id = $1", admin.id); err != nil {
		t.Fatal(err)
	}
	asAdmin := func(method string, body any, want int) {
		t.Helper()
		req := admin.request(method, "/api/admin/users/"+user.id, body)
		req.Header.Set("Origin", adminOrigin)
		if resp, b := admin.send(req); resp.StatusCode != want {
			t.Fatalf("%s user: %d %s", method, resp.StatusCode, b)
		}
	}
	stored := func() int {
		return s.count(t, "select count(*) from script_signals where user_id = $1", user.id)
	}
	before := stored()
	asAdmin("PATCH", map[string]bool{"disabled": true}, 200)
	if code, b := post(second, "text/plain", "", "Buy AAPL"); code != 404 || b != unknown || stored() != before {
		t.Errorf("disabled: %d %s, %d signals", code, b, stored())
	}
	asAdmin("PATCH", map[string]bool{"disabled": false}, 200)

	// A flood: 60 a minute for the user, some spent above, whichever address they came to.
	codes := map[int]int{}
	for range 70 {
		code, _ := post(second, "text/plain", "", "Buy AAPL")
		codes[code]++
	}
	if codes[200] < 50 || codes[429] < 10 || codes[200]+codes[429] != 70 {
		t.Errorf("flood: %v", codes)
	}
	if n := s.count(t, "select count(*) from script_signals where user_id = $1 and symbol = 'AAPL' and count = $2", user.id, codes[200]); n != 1 {
		t.Errorf("the repeats are not one row")
	}

	log := s.logs.String()
	if !strings.Contains(log, "/api/hooks/alerts/[token]") {
		t.Error("the receiving route is missing from the request log")
	}
	for _, path := range []string{first, second} {
		token := strings.TrimPrefix(path, "/api/hooks/alerts/")
		if strings.Contains(log, token) || strings.Contains(log, strings.TrimPrefix(token, "fth_")) {
			t.Error("a token reached the log")
		}
		if n := s.count(t, "select count(*) from script_webhooks w where w::text like '%' || $1 || '%'", token); n != 0 {
			t.Error("a token is stored in the clear")
		}
	}

	// Deleting the account deletes its address and signals.
	asAdmin("DELETE", "{}", 204)
	if n := s.count(t, "select (select count(*) from script_signals) + (select count(*) from script_webhooks)"); n != 0 {
		t.Errorf("%d rows outlive the account", n)
	}
	if code, b := post(second, "text/plain", "", "Buy NVDA"); code != 404 || b != unknown {
		t.Errorf("deleted account: %d %s", code, b)
	}
}
