package llm

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func cLimits(used int, resets time.Time) string {
	return fmt.Sprintf(`{"method":"account/rateLimits/updated","params":{"rateLimits":{"limitId":"codex","primary":{"usedPercent":%d,"windowDurationMins":300,"resetsAt":%d},"secondary":null}}}`, used, resets.Unix())
}

// A reached limit says when it opens again, background jobs then hold off
// without starting anything, and the first call that works ends that.
func TestCodexLimitReached(t *testing.T) {
	resets := time.Now().Add(3 * time.Hour).Truncate(time.Second).UTC()
	home := codexHome(t, codexScript{Turns: [][]string{
		{cLimits(100, resets), cFailed(`"usageLimitExceeded"`, "You've hit your usage limit.")}, cAnswer("OK"), cAnswer("Brief")}})
	c := codexClient(t, home, "")
	_, err := c.Complete(t.Context(), "", "x", "")
	if p, at := ProblemOf(err); p != ProblemLimit || !at.Equal(resets) || !strings.Contains(err.Error(), "It opens again at "+resets.Format("2006-01-02 15:04")+" UTC.") {
		t.Fatalf("%q %v: %v", p, at, err)
	}
	_, err = c.Complete(Background(t.Context()), "", "x", "")
	if p, at := ProblemOf(err); p != ProblemLimit || at.After(time.Now().Add(codexProbe)) || !errors.Is(err, ErrUpstream) {
		t.Fatalf("background: %q %v: %v", p, at, err)
	}
	if n := len(codexCalls(t, home)); n != 1 {
		t.Errorf("%d children: the background call started one", n)
	}
	if _, err := c.Complete(t.Context(), "", "x", ""); err != nil { // the owner may have bought more
		t.Fatal(err)
	}
	if text, err := c.Complete(Background(t.Context()), "", "x", ""); err != nil || text != "Brief" {
		t.Errorf("after a call that worked: %q %v", text, err)
	}
}

// OpenAI's refusal of the sign-in shows in the status, which else only looks
// at the file, until there is another one.
func TestCodexRefusedSignIn(t *testing.T) {
	home := codexHome(t, codexScript{Login: "Logged in using ChatGPT", Turns: [][]string{{cFailed(`"unauthorized"`, "revoked")}}})
	c := codexClient(t, home, "")
	_, err := c.Complete(t.Context(), "", "x", "")
	if p, _ := ProblemOf(err); p != ProblemSignIn {
		t.Fatalf("%q: %v", p, err)
	}
	cli := c.Settings().Codex
	if st := cli.Status(t.Context()); !st.SignedIn || !strings.HasPrefix(st.Error, "OpenAI refused this sign-in on ") || !strings.Contains(st.Error, "codex login") {
		t.Errorf("status %+v", st)
	}
	at := time.Now().Add(time.Minute)
	if err := os.Chtimes(filepath.Join(home, "auth.json"), at, at); err != nil {
		t.Fatal(err)
	}
	if st := cli.Status(t.Context()); !st.SignedIn || st.Error != "" {
		t.Errorf("signed in again: %+v", st)
	}
}

// What the plan has left is what Codex reports, or marked as older or unknown;
// OpenAI's raw answer is never passed on.
func TestCodexLimits(t *testing.T) {
	bin, _ := os.Executable()
	plus := `{"type":"chatgpt","email":"me@example.com","planType":"plus"}`
	usage := `{"rateLimits":{"limitId":"codex","primary":{"usedPercent":42,"windowDurationMins":300,"resetsAt":1900000000},"secondary":{"usedPercent":7,"windowDurationMins":null,"resetsAt":null}},` +
		`"rateLimitsByLimitId":{"codex":{"limitId":"codex","primary":{"usedPercent":42}},"mini":{"limitId":"mini","limitName":"Mini","primary":{"usedPercent":3,"windowDurationMins":300,"resetsAt":1900000000}}}}`
	read := func(sc codexScript) CodexLimits {
		return CodexCLI{Bin: bin, Home: codexHome(t, sc)}.Limits(t.Context())
	}
	got := read(codexScript{Who: plus, Usage: usage})
	if !got.Known || got.At == nil || got.Reason != "" || got.Account != "me@example.com" || got.Plan != "plus" ||
		dump(got.Windows) != `[{"name":"","minutes":300,"usedPercent":42,"resetsAt":"2030-03-17T17:46:40Z"},{"name":"","minutes":0,"usedPercent":7,"resetsAt":null},`+
			`{"name":"Mini","minutes":300,"usedPercent":3,"resetsAt":"2030-03-17T17:46:40Z"}]` {
		t.Errorf("known: %s", dump(got))
	}
	for name, tc := range map[string]struct {
		sc   codexScript
		want string
	}{
		"no answer":   {codexScript{Who: plus}, "didn't say how much"},
		"no windows":  {codexScript{Who: plus, Usage: `{"rateLimits":{}}`}, "didn't say how much"},
		"API key":     {codexScript{Who: `{"type":"apiKey"}`, Usage: usage}, "billed by use"},
		"dies":        {codexScript{Die: "initialize"}, "didn't start"},
		"old program": {codexScript{Refuse: "account/read"}, "doesn't say which account"},
	} {
		if got := read(tc.sc); got.Known || got.At != nil || len(got.Windows) != 0 || !strings.Contains(got.Reason, tc.want) || strings.Contains(dump(got), "SECRET") {
			t.Errorf("%s: %s", name, dump(got))
		}
	}
	if got := (CodexCLI{Bin: bin, Home: t.TempDir()}).Limits(t.Context()); got.Known || !strings.Contains(got.Reason, "isn't signed in") {
		t.Errorf("signed out: %s", dump(got))
	}

	// After an answer, the report that follows it is what there is to fall back on.
	resets := time.Now().Add(time.Hour)
	c := codexClient(t, codexHome(t, codexScript{Who: plus, Turns: [][]string{append(cAnswer("OK"), cLimits(61, resets))}}), "")
	if _, err := c.Complete(t.Context(), "", "x", ""); err != nil {
		t.Fatal(err)
	}
	idleCodex(t)
	if got := c.Settings().Codex.Limits(t.Context()); !got.Known || got.At == nil || len(got.Windows) != 1 || got.Windows[0].UsedPercent != 61 || !strings.Contains(got.Reason, "last AI call") {
		t.Errorf("from the last call: %s", dump(got))
	}
}

// The list is the account's, with what each model takes.
func TestCodexAccountModels(t *testing.T) {
	bin, _ := os.Executable()
	cli := CodexCLI{Bin: bin, Home: codexHome(t, codexScript{List: `{"data":[{"model":"gpt-a","displayName":"GPT A","description":"Capable.","isDefault":true,"supportedReasoningEfforts":[{"reasoningEffort":"low"},{"reasoningEffort":"xhigh"}]},` +
		`{"model":"gpt-hidden","hidden":true},{"model":"gpt-b"}]}`})}
	models, err := ListModels(t.Context(), Settings{Provider: "codex", Codex: cli})
	if err != nil || dump(models) != `[{"id":"gpt-a","label":"GPT A: Capable (Codex's default)","efforts":["low","xhigh"]},{"id":"gpt-b","label":"gpt-b"}]` {
		t.Errorf("%s %v", dump(models), err)
	}
}

// One effort for every call, and a second model for the small routine ones only.
func TestSmallModelAndFixedEffort(t *testing.T) {
	home := codexHome(t, codexScript{Turns: [][]string{cAnswer("1"), cAnswer("2"), cAnswer("3"), cAnswer("4"), {cFailed(`"modelNotFound"`, "no such model")}}})
	bin, _ := os.Executable()
	c, err := NewFromSettings(Settings{Provider: "codex", Model: "big", SmallModel: " tiny ", Effort: "xhigh", Codex: CodexCLI{Bin: bin, Home: home}})
	if err != nil || c.Model() != "big" {
		t.Fatalf("%v %q", err, c.Model())
	}
	for _, ctx := range []context.Context{t.Context(), Background(t.Context()), Small(t.Context())} {
		if _, err := c.Complete(ctx, "", "x", Low); err != nil {
			t.Fatal(err)
		}
	}
	if err := c.Test(t.Context()); err == nil || !strings.Contains(err.Error(), "the model for small jobs (tiny)") {
		t.Errorf("Test: %v", err)
	}
	var got []string
	for _, s := range codexCalls(t, home) {
		got = append(got, fmt.Sprint(s.params(t, "thread/start")["model"], " ", s.params(t, "turn/start")["effort"]))
	}
	if want := `["big xhigh","big xhigh","tiny xhigh","big xhigh","tiny xhigh"]`; dump(got) != want {
		t.Errorf("calls %s, want %s", dump(got), want)
	}
	if _, err := NewFromSettings(Settings{Provider: "codex", Effort: "max"}); err == nil || !strings.Contains(err.Error(), "effort must be") {
		t.Errorf("effort: %v", err)
	}
}
