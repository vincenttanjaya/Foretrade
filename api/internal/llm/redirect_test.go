package llm_test

import (
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/vincenttanjaya/Foretrade/api/internal/llm"
)

// A redirect never carries the key or the conversation to another server, and
// never turns the POST into a GET; one that keeps both on the same server
// still works.
func TestRedirects(t *testing.T) {
	var reached atomic.Int32
	other := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		reached.Add(1)
		body, _ := io.ReadAll(r.Body)
		t.Errorf("the other server got key %q and %d bytes", r.Header.Get("x-api-key"), len(body))
	}))
	t.Cleanup(other.Close)
	var status atomic.Int32
	var target atomic.Value
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/moved") {
			if r.Method != http.MethodPost || r.Header.Get("x-api-key") != "sk-secret-key" {
				t.Errorf("after the redirect: %s with key %q", r.Method, r.Header.Get("x-api-key"))
			}
			for _, e := range anthText("end_turn", "moved").events {
				io.WriteString(w, e)
			}
			return
		}
		http.Redirect(w, r, target.Load().(string)+r.URL.Path, int(status.Load()))
	}))
	t.Cleanup(srv.Close)
	c, err := llm.NewFromSettings(llm.Settings{Provider: "anthropic", APIKey: "sk-secret-key", BaseURL: srv.URL})
	if err != nil {
		t.Fatal(err)
	}
	for _, code := range []int{301, 302, 303, 307, 308} {
		status.Store(int32(code))
		target.Store(strings.Replace(other.URL, "127.0.0.1", "localhost", 1)) // another host
		_, err := c.Complete(t.Context(), "", "secret prompt", "")
		var pe *llm.ProviderError
		if !errors.As(err, &pe) || pe.Status != code {
			t.Errorf("%d to another host: %v", code, err)
		}
	}
	target.Store("/moved")
	if text, err := c.Complete(t.Context(), "", "x", ""); err != nil || text != "moved" {
		t.Errorf("308 on the same host: %q %v", text, err)
	}
	status.Store(301)
	var pe *llm.ProviderError
	if _, err := c.Complete(t.Context(), "", "x", ""); !errors.As(err, &pe) || pe.Status != 301 || !strings.Contains(err.Error(), "base URL") {
		t.Errorf("301 of a POST: %v", err)
	}
}
