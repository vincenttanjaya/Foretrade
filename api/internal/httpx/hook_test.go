package httpx

import (
	"bytes"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// A script alert's token never reaches a log line: not the request's, not a
// failure's, a panic's or a refused origin's, nor when the address is wrong.
func TestLogHidesHookToken(t *testing.T) {
	var out bytes.Buffer
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&out, &slog.HandlerOptions{Level: slog.LevelDebug})))
	defer slog.SetDefault(old)

	const token = HookTokenPrefix + "Zz-9_secretsecretsecretsecretsecretsecretsecr"
	h := Log(Recover(CSRF([]string{"https://trade.test"}, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/panic"):
			panic("boom")
		case strings.HasSuffix(r.URL.Path, "/fail"):
			ServerError(w, r, errors.New("failed"))
		}
	}))))
	for _, path := range []string{HookPath + token, HookPath + token + "/", HookPath + token + "/panic", HookPath + token + "/fail",
		"/api/hooks/alert/" + token, "/" + token, "//api/hooks/alerts/" + token, HookPath + "%20" + token, "/API/HOOKS/ALERTS/" + token, HookPath + "secretwithoutaprefix"} {
		for _, origin := range []string{"", "https://evil.test", "https://trade.test"} {
			r := httptest.NewRequest("POST", "http://x"+path, nil)
			r.Header.Set("Content-Type", "application/json")
			if origin != "" {
				r.Header.Set("Origin", origin)
			}
			h.ServeHTTP(httptest.NewRecorder(), r)
		}
	}
	logs := out.String()
	if strings.Contains(strings.ToLower(logs), "secret") || strings.Contains(logs, "Zz-9") {
		t.Errorf("token in the logs:\n%s", logs)
	}
	for _, want := range []string{"path=/api/hooks/alerts/[token]", "panic: boom", "err=failed", "cross-site request rejected"} {
		if !strings.Contains(logs, want) {
			t.Errorf("no %q in the logs:\n%s", want, logs)
		}
	}
	out.Reset()
	h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("GET", "http://x/api/signals", nil))
	if !strings.Contains(out.String(), "path=/api/signals ") {
		t.Errorf("other paths changed: %s", out.String())
	}
}
