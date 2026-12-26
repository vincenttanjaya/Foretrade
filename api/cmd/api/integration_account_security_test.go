package main

import (
	"strings"
	"testing"
)

// A user changes their own password over the real server: the CSRF rules and
// the body cap hold, a wrong guess keeps them signed in, the change ends their
// other sessions but not this one, only the new password signs in afterwards,
// and neither password reaches the log or the audit log. The demo account,
// whose password the environment sets, is refused.
func TestIntegrationAccountSecurity(t *testing.T) {
	s := boot(t, options{demo: true})
	const next = "integration-pass-2"
	body := map[string]string{"currentPassword": testPassword, "newPassword": next}

	laptop := s.signIn(t)
	device := func(password string, want int) *client {
		c := s.client(t)
		c.call("POST", "/api/auth/login", map[string]string{"email": laptop.email, "password": password}, want)
		return c
	}
	phone, tablet := device(testPassword, 200), device(testPassword, 200)
	if me := laptop.call("GET", "/api/me", nil, 200); at(t, me, "user.managed") != false {
		t.Fatalf("an ordinary account: %v", me)
	}

	for _, path := range []string{"/api/me/password", "/api/me/sessions/revoke"} {
		req := laptop.request("POST", path, body)
		req.Header.Set("Content-Type", "text/plain")
		if resp, b := laptop.send(req); resp.StatusCode != 403 {
			t.Fatalf("%s as a form: %d %s", path, resp.StatusCode, b)
		}
		req = laptop.request("POST", path, body)
		req.Header.Set("Origin", "https://evil.example")
		if resp, b := laptop.send(req); resp.StatusCode != 403 {
			t.Fatalf("%s from another site: %d %s", path, resp.StatusCode, b)
		}
	}
	laptop.fail("POST", "/api/me/password", `{"currentPassword":"`+testPassword+`","newPassword":"`+next+`"}`+strings.Repeat(" ", 70_000), 400, "bad_request")
	laptop.fail("POST", "/api/me/password", map[string]string{"currentPassword": "a-wrong-guess", "newPassword": next}, 400, "wrong_password")
	for _, c := range []*client{laptop, phone, tablet} { // nothing refused so far changed anything
		c.call("GET", "/api/me", nil, 200)
	}

	if got := phone.call("POST", "/api/me/sessions/revoke", "{}", 200); num(t, got, "revoked") != 2 {
		t.Fatalf("signing out the others: %v", got)
	}
	laptop.fail("GET", "/api/me", nil, 401, "unauthorized")
	tablet.fail("GET", "/api/me", nil, 401, "unauthorized")

	tablet = device(testPassword, 200)
	got := phone.call("POST", "/api/me/password", body, 200)
	shape(t, got, "", "revoked devices")
	if num(t, got, "revoked") != 1 {
		t.Fatalf("change: %v", got)
	}
	phone.call("GET", "/api/me", nil, 200)
	tablet.fail("GET", "/api/me", nil, 401, "unauthorized")
	device(testPassword, 401)
	device(next, 200)

	demo := s.client(t)
	login := demo.call("POST", "/api/auth/login", map[string]string{"email": "demo@example.test", "password": demoPassword}, 200)
	if at(t, login, "user.managed") != true {
		t.Fatalf("the demo account: %v", login)
	}
	demo.fail("POST", "/api/me/password", map[string]string{"currentPassword": demoPassword, "newPassword": next}, 409, "conflict")
	demo.call("GET", "/api/me", nil, 200)

	if n := s.count(t, "select count(*) from admin_audit"); n != 0 {
		t.Fatalf("%d audit rows for a user's own change", n)
	}
	if log := s.logs.String(); !strings.Contains(log, "/api/me/password") || strings.Contains(log, testPassword) || strings.Contains(log, next) || strings.Contains(log, demoPassword) {
		t.Fatal("the request log must name the route and never a password")
	}
}
