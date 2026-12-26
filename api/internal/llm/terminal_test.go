package llm_test

import (
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/vincenttanjaya/Foretrade/api/internal/llm"
)

// An answer is finished at its terminal event. A server that then holds the
// connection open, or breaks it, changes nothing.
func TestFinishedAnswerSurvivesTheConnection(t *testing.T) {
	for _, tc := range []struct {
		provider string
		events   []string
	}{
		{"custom", chatText("Hello").events},
		{"anthropic", anthText("end_turn", "Hello").events},
		{"openai", respText("Hello").events},
	} {
		for _, end := range []string{"held open", "broken"} {
			t.Run(tc.provider+" "+end, func(t *testing.T) {
				done := make(chan struct{})
				srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					for _, e := range tc.events {
						io.WriteString(w, e)
					}
					http.NewResponseController(w).Flush()
					if end == "broken" {
						panic(http.ErrAbortHandler)
					}
					select {
					case <-r.Context().Done():
					case <-done:
					}
				}))
				defer srv.Close()
				defer close(done)
				c, err := llm.NewFromSettings(llm.Settings{Provider: tc.provider, Model: "m", APIKey: "k", BaseURL: srv.URL})
				if err != nil {
					t.Fatal(err)
				}
				type result struct {
					text string
					err  error
				}
				got := make(chan result, 1)
				go func() {
					text, err := c.Complete(t.Context(), "", "x", "")
					got <- result{text, err}
				}()
				select {
				case r := <-got:
					if r.err != nil || r.text != "Hello" {
						t.Fatalf("%q %v", r.text, r.err)
					}
				case <-time.After(3 * time.Second):
					t.Fatal("still waiting after the terminal event")
				}
			})
		}
	}
}
