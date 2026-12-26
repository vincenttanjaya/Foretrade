package main

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/vincenttanjaya/Foretrade/api/internal/llm"
	"github.com/vincenttanjaya/Foretrade/api/internal/market/markettest"
	"github.com/vincenttanjaya/Foretrade/api/internal/store"
	"github.com/vincenttanjaya/Foretrade/api/internal/yahoo/yahootest"
)

const (
	doctorKey = "sk-doctor-SECRET-0123456789"
	doctorPw  = "hunter2-SECRET-password"
)

// doctorEnv is an installation on fakes in which everything works; the tests
// break one thing at a time.
func doctorEnv(t *testing.T) (set func(key, value string), run func(args ...string) (int, string)) {
	t.Helper()
	dsn := os.Getenv("DATABASE_URL_TEST")
	if dsn == "" {
		t.Skip("DATABASE_URL_TEST not set")
	}
	dsn, db := freshSchema(t, dsn)
	if err := store.Migrate(t.Context(), db); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(t.Context(), "insert into users (email, name, password_hash, role) values ('me@example.com', 'Me', 'x', 'admin')"); err != nil {
		t.Fatal(err)
	}
	app := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, "ok") }))
	t.Cleanup(app.Close)
	u, _ := url.Parse(app.URL)
	venue, yh := markettest.New(t), yahootest.New()
	yh.Set(yahootest.Daily("AAPL", "USD", 250, 251))
	for k, v := range map[string]string{
		"PORT": u.Port(), "DATABASE_URL": dsn, "SECRET_KEY": strings.Repeat("ab", 32), "SECRET_KEY_PREVIOUS": "",
		"ADMIN_EMAIL": "me@example.com", "ADMIN_PASSWORD": doctorPw, "DEMO_EMAIL": "", "DEMO_PASSWORD": "",
		"AI_PROVIDER": "", "AI_MODEL": "", "AI_SMALL_MODEL": "", "AI_BASE_URL": "", "AI_API_KEY": "", "AI_EFFORT": "", "AI_DAILY_CREDITS": "",
		"MODEL_KNOWLEDGE_CUTOFF": "", "CODEX_BIN": filepath.Join(t.TempDir(), "codex"), "CODEX_HOME": t.TempDir(),
		"BINANCE_BASE": venue.URL, "HYPERLIQUID_BASE": venue.URL, "POPDEX_BASE": venue.URL, "BINANCE_FUTURES_BASE": venue.URL, "YAHOO_BASE": yh.Serve(t),
		"APP_URL": "http://localhost:8080", "ALLOWED_ORIGINS": "http://localhost:8080,http://localhost:8081", "ADMIN_ORIGINS": "http://localhost:8081",
		"COOKIE_SECURE": "false", "TRUSTED_PROXIES": "",
	} {
		t.Setenv(k, v)
	}
	return func(k, v string) { t.Setenv(k, v) }, func(args ...string) (int, string) {
		t.Helper()
		var out strings.Builder
		code := doctor(args, &out)
		if s := out.String(); strings.Contains(s, "SECRET-") || strings.Contains(s, os.Getenv("SECRET_KEY")) && os.Getenv("SECRET_KEY") != "" {
			t.Errorf("a secret in: %s", s)
		}
		return code, out.String()
	}
}

func TestDoctor(t *testing.T) {
	set, run := doctorEnv(t)
	check := func(wantCode int, args []string, want ...string) {
		t.Helper()
		code, out := run(args...)
		if code != wantCode {
			t.Errorf("exit %d, want %d: %s", code, wantCode, out)
		}
		for _, w := range want {
			if !strings.Contains(out, w) {
				t.Errorf("no %q in: %s", w, out)
			}
		}
	}
	check(0, nil, "ok    App: running.", "ok    SECRET_KEY: set.", "ok    Database: reachable and up to date.", "ok    Account:", "warn  AI: none chosen",
		"ok    Binance: answers", "ok    Hyperliquid: answers", "ok    PopDEX: answers", "ok    Yahoo Finance: answers", "ok    Binance futures: answers",
		"ok    Address: http://localhost:8080, on this machine only", "Nothing failed, 1 to look at.")

	// Codex: missing, signed out, then ready.
	set("AI_PROVIDER", "codex")
	check(1, nil, "FAIL  AI: Codex CLI", "set by AI_PROVIDER", "CODEX_BIN")
	bin := os.Getenv("CODEX_BIN")
	if err := os.WriteFile(bin, []byte("#!/bin/sh\ncase \"$*\" in --version) echo codex-cli 0.180.0;; 'login status') ;; *) exit 9;; esac\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	check(1, nil, "ok    Codex: found, version 0.180.0.", "FAIL  AI: ", "login")
	if err := os.WriteFile(filepath.Join(os.Getenv("CODEX_HOME"), "auth.json"), []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	check(0, nil, "ok    AI: Codex CLI", "Not tried; add --ai", "Everything works.")
	check(1, []string{"--ai"}, "did not answer: ", "warn  Codex plan: how much is used is unknown.")

	// A key of its own, asked for real.
	refuse := false
	ai := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if refuse {
			http.Error(w, `{"error":{"message":"bad key"}}`, http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{\"content\":\"OK\"},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n")
	}))
	defer ai.Close()
	set("AI_PROVIDER", "custom")
	set("AI_BASE_URL", ai.URL+"/v1")
	set("AI_MODEL", "m1")
	set("AI_API_KEY", doctorKey)
	check(0, []string{"--ai"}, "model m1, answered in ")
	refuse = true
	check(1, []string{"--ai"}, "did not answer: ")
	set("AI_PROVIDER", "")

	// One broken thing each.
	for _, tc := range []struct{ key, value, want string }{
		{"PORT", "1", "warn  App: nothing answers on port 1"},
		{"SECRET_KEY", "", "warn  SECRET_KEY: not set"},
		{"AI_DAILY_CREDITS", "0", "warn  AI credits: AI_DAILY_CREDITS is 0"},
		{"BINANCE_FUTURES_BASE", "http://127.0.0.1:1", "warn  Binance futures: "},
		{"APP_URL", "http://192.168.1.5:8080", "plain http"},
	} {
		old := os.Getenv(tc.key)
		set(tc.key, tc.value)
		if tc.key == "APP_URL" {
			set("ALLOWED_ORIGINS", tc.value)
		}
		check(0, nil, tc.want)
		set(tc.key, old)
	}
	set("ALLOWED_ORIGINS", "http://localhost:8080,http://localhost:8081")
	for _, tc := range []struct{ key, value, want string }{
		{"SECRET_KEY", "SECRET-nothex", "FAIL  SECRET_KEY: set, but not 64 hex"},
		{"AI_EFFORT", "max", "FAIL  Settings: AI_EFFORT must be"},
		{"DATABASE_URL", "postgres://trade:" + doctorPw + "@127.0.0.1:1/trade", "FAIL  Database: nothing answers at 127.0.0.1:1."},
		{"DATABASE_URL", "postgres://trade:" + doctorPw + "@127.0.0.1:x/trade", "FAIL  Database: DATABASE_URL is missing or not a Postgres address."},
		{"YAHOO_BASE", "http://127.0.0.1:1", "FAIL  Yahoo Finance: it can't be reached."},
		{"HYPERLIQUID_BASE", "http://127.0.0.1:1", "FAIL  Hyperliquid: it can't be reached. Missing until it answers: perpetuals"},
		{"APP_URL", "https://desk.example.ts.net", "FAIL  Address: ALLOWED_ORIGINS doesn't list https://desk.example.ts.net"},
		{"APP_URL", "desk", "FAIL  Address: APP_URL must be"},
		{"COOKIE_SECURE", "true", "FAIL  Address: COOKIE_SECURE is true but"},
	} {
		old := os.Getenv(tc.key)
		set(tc.key, tc.value)
		check(1, nil, tc.want)
		set(tc.key, old)
	}
	set("APP_URL", "https://desk.example.ts.net")
	set("ALLOWED_ORIGINS", "https://desk.example.ts.net,http://localhost:8081")
	check(0, nil, "warn  Address: COOKIE_SECURE is false though")
	set("COOKIE_SECURE", "true")
	check(0, nil, "ok    Address: https://desk.example.ts.net, ready for a phone.")

	// The database's own state.
	db, err := store.Open(t.Context(), os.Getenv("DATABASE_URL"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	exec := func(sql string) {
		t.Helper()
		if _, err := db.Exec(context.Background(), sql); err != nil {
			t.Fatal(err)
		}
	}
	exec("update users set disabled_at = now()")
	check(1, nil, "FAIL  Account: no admin can sign in.")
	exec("insert into schema_migrations (version) values ('9999_later')")
	check(1, nil, "used by a newer version of Foretrade (9999_later)")
	exec("delete from schema_migrations where version = '0065_ai_small_model'")
	check(1, nil, "1 of this version's updates aren't applied yet (first 0065_ai_small_model)")
	exec("drop table schema_migrations")
	check(1, nil, "aren't applied yet (first 0001_init)")

	check(2, []string{"--fix"}, "Unknown option", "Usage: api doctor")
	check(0, []string{"--help"}, "Usage: api doctor")
}

func TestDoctorPlan(t *testing.T) {
	at := time.Date(2026, 12, 26, 15, 0, 0, 0, time.UTC)
	for want, l := range map[string]llm.CodexLimits{
		"ok    Codex plan: 42% used of 5 hours, resets at 2026-12-26 15:00 UTC; Mini 3% used of 7 days.\n": {Known: true,
			Windows: []llm.CodexWindow{{Minutes: 300, UsedPercent: 42, ResetsAt: &at}, {Name: "Mini", Minutes: 10080, UsedPercent: 3}}},
		"warn  Codex plan: 100% used of 90 minutes.\n":               {Known: true, Windows: []llm.CodexWindow{{Minutes: 90, UsedPercent: 100}}},
		"warn  Codex plan: how much is used is unknown. Not said.\n": {Reason: "Not said."},
	} {
		var out strings.Builder
		(&checkup{out: &out}).plan(l)
		if out.String() != want {
			t.Errorf("%q, want %q", out.String(), want)
		}
	}
}
