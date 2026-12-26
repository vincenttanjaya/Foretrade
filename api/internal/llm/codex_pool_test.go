package llm

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Background jobs leave a slot free, wait behind everyone else, and a caller
// that gives up takes no slot with it.
func TestCodexQueue(t *testing.T) {
	var q codexQueue
	waits := func(background bool) (got chan error, stop context.CancelFunc) {
		ctx, stop := context.WithCancel(t.Context())
		got = make(chan error, 1)
		q.mu.Lock()
		before := len(q.waiting[0]) + len(q.waiting[1])
		q.mu.Unlock()
		go func() { got <- q.acquire(ctx, background) }()
		for { // until it is in line, or through
			q.mu.Lock()
			n := len(q.waiting[0]) + len(q.waiting[1])
			q.mu.Unlock()
			if n > before || len(got) > 0 {
				return got, stop
			}
			time.Sleep(time.Millisecond)
		}
	}
	state := func(busy, background int) {
		t.Helper()
		q.mu.Lock()
		defer q.mu.Unlock()
		if q.busy != busy || q.background != background {
			t.Fatalf("busy %d, background %d; want %d, %d", q.busy, q.background, busy, background)
		}
	}
	for range codexBackground {
		if err := q.acquire(t.Context(), true); err != nil {
			t.Fatal(err)
		}
	}
	job, _ := waits(true)
	state(3, 3) // the last slot is not for a job
	if err := q.acquire(t.Context(), false); err != nil {
		t.Fatal(err)
	}
	chat, _ := waits(false)
	left, leave := waits(false)
	leave()
	if err := <-left; !errors.Is(err, context.Canceled) || !strings.Contains(err.Error(), "every Codex slot was busy") {
		t.Errorf("gave up: %v", err)
	}
	q.release(true)
	if err := <-chat; err != nil { // though the job came first
		t.Fatal(err)
	}
	state(4, 2)
	if len(job) != 0 {
		t.Fatal("the job went before the chat")
	}
	q.release(false)
	if err := <-job; err != nil {
		t.Fatal(err)
	}
	state(4, 3)
	for _, background := range []bool{true, true, true, false} {
		q.release(background)
	}
	state(0, 0)
}

// A tool loop finds its next child started and greeted: each still serves one
// call. A new sign-in, or a spare that ended, means a fresh one.
func TestCodexSpare(t *testing.T) {
	home := codexHome(t, codexScript{Turns: [][]string{
		{cCall("c1", "quote", `{}`), cDone}, cAnswer("One."), cAnswer("Two."), cAnswer("Three."), cAnswer("Four."), cAnswer("Five."), cAnswer("Six.")}})
	c := codexClient(t, home, "")
	cli := c.Settings().Codex
	ready := func() *codexChild {
		t.Helper()
		for end := time.Now().Add(10 * time.Second); time.Now().Before(end); time.Sleep(time.Millisecond) {
			spare.mu.Lock()
			p := spare.p
			spare.mu.Unlock()
			if p != nil {
				return p
			}
		}
		t.Fatal("no spare")
		return nil
	}
	quote := Tool{Name: "quote", Description: "q", Schema: map[string]any{"type": "object"},
		Run: func(context.Context, json.RawMessage) (string, error) { ready(); return "1", nil }}
	if text, err := c.Agent(t.Context(), AgentRequest{Tools: []Tool{quote}, Messages: []Message{{Role: "user", Text: "x"}}}, nil); err != nil || text != "One." {
		t.Fatalf("%q %v", text, err)
	}
	ask := func() {
		t.Helper()
		if text, err := c.Complete(t.Context(), "", "x", ""); err != nil || !strings.HasSuffix(text, ".") {
			t.Fatalf("%q %v", text, err)
		}
	}
	kept := ready()
	auth := filepath.Join(home, "auth.json")
	at := time.Now().Add(time.Hour)
	if err := os.Chtimes(auth, at, at); err != nil {
		t.Fatal(err)
	}
	ask()
	<-kept.gone // it had read the old sign-in: dropped, not used

	cli.warm()
	kept = ready()
	killGroup(kept.cmd)
	<-kept.gone
	ask() // a dead one is not used either

	cli.warm()
	kept = ready()
	kept.end() // ends just after it was taken for alive
	ask()

	codexKeep = 10 * time.Millisecond
	defer func() { codexKeep = time.Minute }()
	cli.warm()
	kept = ready()
	<-kept.gone // unused for long enough

	for i, s := range codexCalls(t, home) {
		n := 0
		for _, m := range s.Got {
			if m.Method == "thread/start" {
				n++
			}
		}
		if n != 1 {
			t.Errorf("child %d served %d calls", i, n)
		}
	}
}
