package auth

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"golang.org/x/crypto/bcrypt"

	"github.com/vincenttanjaya/Foretrade/api/internal/store/storetest"
	"github.com/vincenttanjaya/Foretrade/api/internal/usage"
)

func TestValidPassword(t *testing.T) {
	for p, want := range map[string]bool{
		"":                       false,
		"eleven-char":            false,
		"twelve-chars":           true,
		strings.Repeat("x", 72):  true,
		strings.Repeat("x", 73):  false,
		strings.Repeat(" ", 12):  false,
		"éééééé":                 true,  // 12 bytes
		strings.Repeat("é", 37):  false, // 74 bytes
		" padded with spaces   ": true,
	} {
		if got := ValidPassword(p); got != want {
			t.Errorf("ValidPassword(%q) = %t, want %t", p, got, want)
		}
	}
}

// bcrypt reads only 72 bytes, so without the length check a stored 72-byte
// password would match itself plus anything.
func TestMatchesRefusesALongerPassword(t *testing.T) {
	long := strings.Repeat("x", 72)
	hash, err := HashPassword(long)
	if err != nil {
		t.Fatal(err)
	}
	if !matches(hash, long) || matches(hash, long+"y") || matches(hash, "x") {
		t.Fatal("matches must accept the exact password only")
	}
}

const ownPassword = "old-password-123"

// member is an ordinary account (no EnsureUser: the environment does not own
// its password) with ownPassword.
func member(t *testing.T, pool *pgxpool.Pool) (id, email string) {
	t.Helper()
	id = storetest.User(t, pool)
	hash, err := HashPassword(ownPassword)
	if err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(context.Background(), "update users set password_hash = $2 where id = $1 returning email", id, hash).Scan(&email); err != nil {
		t.Fatal(err)
	}
	return id, email
}

func caller(s *Service) func(c *http.Cookie, method, path, body string) *httptest.ResponseRecorder {
	mux := http.NewServeMux()
	s.Register(mux)
	return func(c *http.Cookie, method, path, body string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		if c != nil {
			r.AddCookie(c)
		}
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		return w
	}
}

func change(current, next string) string {
	b, _ := json.Marshal(map[string]string{"currentPassword": current, "newPassword": next})
	return string(b)
}

// Changing the own password keeps this session, ends the others (counting the
// live ones), and only the new password signs in. Another user is untouched,
// and no password reaches the log.
func TestChangePassword(t *testing.T) {
	var logs bytes.Buffer
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug})))
	defer slog.SetDefault(old)

	pool := storetest.Pool(t)
	ctx := context.Background()
	s := NewService(pool, usage.NewMeter(pool, 500), false)
	do := caller(s)
	id, email := member(t, pool)
	stranger, _ := member(t, pool)
	here, there, foreign := session(t, pool, id), session(t, pool, id), session(t, pool, stranger)
	expired := session(t, pool, id)
	hash, _ := TokenHash(&http.Request{Header: http.Header{"Cookie": {expired.String()}}})
	if _, err := pool.Exec(ctx, "update sessions set expires_at = now() - interval '1 minute' where token_hash = $1", hash); err != nil {
		t.Fatal(err)
	}

	const next = "a-brand-new-passphrase"
	w := do(here, "POST", "/api/me/password", change(ownPassword, next))
	if w.Code != 200 || strings.TrimSpace(w.Body.String()) != `{"devices":0,"revoked":1}` {
		t.Fatalf("change: %d %s", w.Code, w.Body)
	}
	if a, b, c := do(here, "GET", "/api/me", "").Code, do(there, "GET", "/api/me", "").Code, do(foreign, "GET", "/api/me", "").Code; a != 200 || b != 401 || c != 200 {
		t.Fatalf("this session %d, the other %d, another user's %d", a, b, c)
	}
	var stored string
	if err := pool.QueryRow(ctx, "select password_hash from users where id = $1", id).Scan(&stored); err != nil || !matches(stored, next) {
		t.Fatalf("stored hash: %v", err)
	}
	signIn := func(password string) int {
		b, _ := json.Marshal(map[string]string{"email": email, "password": password})
		return do(nil, "POST", "/api/auth/login", string(b)).Code
	}
	if a, b := signIn(ownPassword), signIn(next); a != 401 || b != 200 {
		t.Fatalf("sign-in: old %d, new %d", a, b)
	}
	if strings.Contains(logs.String(), ownPassword) || strings.Contains(logs.String(), next) {
		t.Fatalf("a password reached the log: %s", &logs)
	}
}

// Every refusal leaves the password and the sessions alone, and none is a
// 401: the web app would take that for an ended session.
func TestChangePasswordRefusals(t *testing.T) {
	pool := storetest.Pool(t)
	s := NewService(pool, usage.NewMeter(pool, 500), false)
	do := caller(s)
	id, _ := member(t, pool)
	here, there := session(t, pool, id), session(t, pool, id)
	const next = "a-brand-new-passphrase"
	for _, tc := range []struct {
		name, body, code, msg string
	}{
		{"wrong current", change("not-the-password", next), "wrong_password", "The current password is wrong."},
		{"over 72 bytes", change(ownPassword+strings.Repeat("x", 80), next), "wrong_password", "The current password is wrong."},
		{"no current", change("", next), "bad_request", "currentPassword is required."},
		{"too short", change(ownPassword, "short"), "bad_request", "newPassword must be 12..72 bytes and not only spaces."},
		{"too long", change(ownPassword, strings.Repeat("x", 73)), "bad_request", "newPassword must be"},
		{"only spaces", change(ownPassword, strings.Repeat(" ", 20)), "bad_request", "newPassword must be"},
		{"unchanged", change(ownPassword, ownPassword), "bad_request", "must be different"},
		{"wrong type", `{"currentPassword":"` + ownPassword + `","newPassword":5}`, "bad_request", `field "newPassword" has the wrong type`},
		{"not JSON", `[`, "bad_request", "not valid JSON"},
		{"too big", change(ownPassword, strings.Repeat("x", 70_000)), "bad_request", "too large"},
	} {
		w := do(here, "POST", "/api/me/password", tc.body)
		if w.Code != 400 || !strings.Contains(w.Body.String(), `"`+tc.code+`"`) || !strings.Contains(strings.ReplaceAll(w.Body.String(), `\"`, `"`), tc.msg) ||
			strings.Contains(w.Body.String(), ownPassword) || strings.Contains(w.Body.String(), next) {
			t.Errorf("%s: %d %s", tc.name, w.Code, w.Body)
		}
	}
	var stored string
	if err := pool.QueryRow(context.Background(), "select password_hash from users where id = $1", id).Scan(&stored); err != nil || !matches(stored, ownPassword) {
		t.Fatalf("a refused change must keep the password: %v", err)
	}
	if a, b := do(here, "GET", "/api/me", "").Code, do(there, "GET", "/api/me", "").Code; a != 200 || b != 200 {
		t.Fatalf("a refused change must keep the sessions: %d %d", a, b)
	}
	for _, path := range []string{"/api/me/password", "/api/me/sessions/revoke"} {
		if w := do(nil, "POST", path, change(ownPassword, next)); w.Code != 401 {
			t.Errorf("%s signed out: %d", path, w.Code)
		}
	}
}

// Ten tries per user per window, whatever address they come from and however
// many run at once; the eleventh is refused even with the right password.
func TestChangePasswordRateLimit(t *testing.T) {
	pool := storetest.Pool(t)
	s := NewService(pool, usage.NewMeter(pool, 500), false)
	do := caller(s)
	id, _ := member(t, pool)
	other, _ := member(t, pool)
	cookies := []*http.Cookie{session(t, pool, id), session(t, pool, id)}
	const next = "a-brand-new-passphrase"
	codes := make(chan int, 15)
	for i := range cap(codes) {
		go func() {
			codes <- do(cookies[i%2], "POST", "/api/me/password", change("a-wrong-guess", next)).Code
		}()
	}
	got := map[int]int{}
	for range cap(codes) {
		got[<-codes]++
	}
	if got[400] != 10 || got[429] != 5 {
		t.Fatalf("15 parallel guesses: %v, want 10 compared and 5 refused", got)
	}
	w := do(cookies[0], "POST", "/api/me/password", change(ownPassword, next))
	if w.Code != 429 || !strings.Contains(w.Body.String(), `"rate_limited"`) {
		t.Fatalf("past the limit: %d %s", w.Code, w.Body)
	}
	if w := do(cookies[0], "GET", "/api/me", ""); w.Code != 200 {
		t.Fatalf("a limited user stays signed in: %d", w.Code)
	}
	if w := do(session(t, pool, other), "POST", "/api/me/password", change(ownPassword, next)); w.Code != 200 {
		t.Fatalf("another user has their own budget: %d %s", w.Code, w.Body)
	}
}

// An account EnsureUser keeps on the environment's password cannot change it
// here, since the next boot would revert it. It can still sign out elsewhere.
func TestManagedAccountPassword(t *testing.T) {
	pool := storetest.Pool(t)
	ctx := context.Background()
	s := NewService(pool, usage.NewMeter(pool, 500), false)
	do := caller(s)
	email := "managed-" + strings.ToLower(rand.Text()) + "@example.test"
	u, err := s.EnsureUser(ctx, " "+strings.ToUpper(email), "Managed", ownPassword, "user")
	if err != nil || !u.Managed {
		t.Fatalf("ensure: %+v %v", u, err)
	}
	t.Cleanup(func() { pool.Exec(ctx, "delete from users where id = $1", u.ID) })
	here, there := session(t, pool, u.ID), session(t, pool, u.ID)

	w := do(here, "POST", "/api/me/password", change(ownPassword, "a-brand-new-passphrase"))
	if w.Code != 409 || !strings.Contains(w.Body.String(), `"conflict"`) || !strings.Contains(w.Body.String(), "server's environment") {
		t.Fatalf("managed change: %d %s", w.Code, w.Body)
	}
	if w := do(there, "GET", "/api/me", ""); w.Code != 200 || !strings.Contains(w.Body.String(), `"managed":true`) {
		t.Fatalf("managed /api/me: %d %s", w.Code, w.Body)
	}
	if w := do(nil, "POST", "/api/auth/login", `{"email":"`+email+`","password":"`+ownPassword+`"}`); w.Code != 200 || !strings.Contains(w.Body.String(), `"managed":true`) {
		t.Fatalf("managed sign-in: %d %s", w.Code, w.Body)
	}
	if w := do(here, "POST", "/api/me/sessions/revoke", "{}"); w.Code != 200 || strings.TrimSpace(w.Body.String()) != `{"devices":0,"revoked":2}` {
		t.Fatalf("managed revoke: %d %s", w.Code, w.Body)
	}

	id, _ := member(t, pool)
	if w := do(session(t, pool, id), "GET", "/api/me", ""); w.Code != 200 || !strings.Contains(w.Body.String(), `"managed":false`) {
		t.Fatalf("an ordinary account: %d %s", w.Code, w.Body)
	}
}

func TestRevokeOtherSessions(t *testing.T) {
	pool := storetest.Pool(t)
	s := NewService(pool, usage.NewMeter(pool, 500), false)
	do := caller(s)
	id, _ := member(t, pool)
	stranger, _ := member(t, pool)
	here, a, b, foreign := session(t, pool, id), session(t, pool, id), session(t, pool, id), session(t, pool, stranger)
	for _, want := range []string{`{"devices":0,"revoked":2}`, `{"devices":0,"revoked":0}`} {
		if w := do(here, "POST", "/api/me/sessions/revoke", "{}"); w.Code != 200 || strings.TrimSpace(w.Body.String()) != want {
			t.Fatalf("revoke: %d %s, want %s", w.Code, w.Body, want)
		}
	}
	for c, want := range map[*http.Cookie]int{here: 200, a: 401, b: 401, foreign: 200} {
		if w := do(c, "GET", "/api/me", ""); w.Code != want {
			t.Errorf("session: %d, want %d", w.Code, want)
		}
	}
}

// A change that was verified against the old password while an admin's reset
// was in flight must not overwrite the reset.
func TestChangeDuringPasswordReset(t *testing.T) {
	pool := storetest.Pool(t)
	ctx := context.Background()
	s := NewService(pool, usage.NewMeter(pool, 500), false)
	do := caller(s)
	id, _ := member(t, pool)
	if _, err := pool.Exec(ctx, "update users set last_active_at = now() where id = $1", id); err != nil { // Require writes nothing
		t.Fatal(err)
	}
	here := session(t, pool, id)
	reset, err := pool.Begin(ctx) // the admin's reset, not yet committed
	if err != nil {
		t.Fatal(err)
	}
	defer reset.Rollback(ctx)
	hash, err := HashPassword("set-by-the-admin")
	if err != nil {
		t.Fatal(err)
	}
	var pid int
	if err := reset.QueryRow(ctx, "update users set password_hash = $2 where id = $1 returning pg_backend_pid()", id, hash).Scan(&pid); err != nil {
		t.Fatal(err)
	}
	done := make(chan *httptest.ResponseRecorder, 1)
	go func() { done <- do(here, "POST", "/api/me/password", change(ownPassword, "chosen-by-the-user")) }()
	for i, waiting := 0, false; !waiting; i++ {
		if err := pool.QueryRow(ctx, "select exists (select from pg_stat_activity where $1 = any(pg_blocking_pids(pid)))", pid).Scan(&waiting); err != nil {
			t.Fatal(err)
		}
		if i == 500 {
			t.Fatal("the change never waited for the reset")
		}
		time.Sleep(10 * time.Millisecond)
	}
	if err := reset.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	w := <-done
	var stored string
	if err := pool.QueryRow(ctx, "select password_hash from users where id = $1", id).Scan(&stored); err != nil {
		t.Fatal(err)
	}
	if w.Code != 409 || !matches(stored, "set-by-the-admin") {
		t.Fatalf("change after the reset: %d %s; the reset's password kept: %t", w.Code, w.Body, matches(stored, "set-by-the-admin"))
	}
}

// The new hash and the revoked sessions are one transaction: when the sessions
// cannot be deleted, the password stays the old one.
func TestChangePasswordIsAtomic(t *testing.T) {
	pool := storetest.Schema(t)
	ctx := context.Background()
	s := NewService(pool, usage.NewMeter(pool, 500), false)
	do := caller(s)
	id, _ := member(t, pool)
	here := session(t, pool, id)
	session(t, pool, id)
	if _, err := pool.Exec(ctx, `create function refuse() returns trigger language plpgsql as $$ begin raise exception 'no deletes'; end $$;
		create trigger refuse before delete on sessions for each row execute function refuse()`); err != nil {
		t.Fatal(err)
	}
	w := do(here, "POST", "/api/me/password", change(ownPassword, "a-brand-new-passphrase"))
	var stored string
	if err := pool.QueryRow(ctx, "select password_hash from users where id = $1", id).Scan(&stored); err != nil {
		t.Fatal(err)
	}
	if w.Code != 500 || strings.Contains(w.Body.String(), "deletes") || bcrypt.CompareHashAndPassword([]byte(stored), []byte(ownPassword)) != nil {
		t.Fatalf("half a change: %d %s", w.Code, w.Body)
	}
	if w := do(here, "POST", "/api/me/sessions/revoke", "{}"); w.Code != 500 {
		t.Fatalf("revoke with the table refusing: %d", w.Code)
	}
}

// Whoever is signed out stops getting the account's notifications too: a new
// password and "sign out other sessions" drop every other device, a password
// changed in the server's environment all of them. Another user's stay.
func TestSignOutDropsDevices(t *testing.T) {
	pool := storetest.Schema(t)
	ctx := context.Background()
	s := NewService(pool, usage.NewMeter(pool, 500), false)
	do := caller(s)
	id, email := member(t, pool)
	stranger, _ := member(t, pool)
	here := session(t, pool, id)
	var key int
	if err := pool.QueryRow(ctx, "insert into push_keys (public_key, private_key) values ('k', 'x') returning id").Scan(&key); err != nil {
		t.Fatal(err)
	}
	device := func(user string) (id string) {
		t.Helper()
		if err := pool.QueryRow(ctx, `insert into push_subscriptions (user_id, key_id, endpoint, p256dh, auth, name) values ($1, $2, $3, 'x', 'x', 'iPhone') returning id::text`,
			user, key, "https://push.example/"+rand.Text()).Scan(&id); err != nil {
			t.Fatal(err)
		}
		return id
	}
	left := func(user string) (ids string) {
		t.Helper()
		if err := pool.QueryRow(ctx, "select coalesce(string_agg(id::text, ',' order by created_at), '') from push_subscriptions where user_id = $1", user).Scan(&ids); err != nil {
			t.Fatal(err)
		}
		return ids
	}
	mine, foreign := device(id), device(stranger)
	device(id)
	device(id)
	body, _ := json.Marshal(map[string]string{"currentPassword": ownPassword, "newPassword": "a-brand-new-passphrase", "keepDevice": mine})
	if w := do(here, "POST", "/api/me/password", string(body)); w.Code != 200 || strings.TrimSpace(w.Body.String()) != `{"devices":2,"revoked":0}` || left(id) != mine {
		t.Fatalf("password: %d %s, left %s", w.Code, w.Body, left(id))
	}
	device(id)
	if w := do(here, "POST", "/api/me/sessions/revoke", `{"keepDevice":"`+mine+`"}`); w.Code != 200 || strings.TrimSpace(w.Body.String()) != `{"devices":1,"revoked":0}` || left(id) != mine {
		t.Fatalf("revoke: %d %s, left %s", w.Code, w.Body, left(id))
	}
	if w := do(here, "POST", "/api/me/sessions/revoke", `{"keepDevice":"`+foreign+`"}`); w.Code != 200 || left(id) != "" || left(stranger) != foreign {
		t.Fatalf("keeping another's: %d %s", w.Code, w.Body)
	}
	device(id)
	if _, err := s.EnsureUser(ctx, email, "Now managed", "a-password-from-the-env", "user"); err != nil || left(id) != "" || left(stranger) != foreign {
		t.Fatalf("environment: %v, left %q", err, left(id))
	}
}
