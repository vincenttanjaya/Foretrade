package llm

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
)

// CodexLimits is how much of the plan behind Codex's sign-in is used, as
// OpenAI told Codex. Known false says why in Reason: never "nothing used".
type CodexLimits struct {
	Known   bool          `json:"known"`
	Reason  string        `json:"reason"`  // why it isn't known, or why it is an older reading; "" else
	Account string        `json:"account"` // the email signed in, "" when Codex doesn't say
	Plan    string        `json:"plan"`    // "plus", "pro", …; "" when Codex doesn't say
	Windows []CodexWindow `json:"windows"`
	At      *time.Time    `json:"at"` // when it was read; null when unknown
}

// CodexWindow is one limit: so much of what a stretch of time allows is used.
type CodexWindow struct {
	Name        string     `json:"name"`    // of a limit of its own (one model's, say); "" is the plan's
	Minutes     int        `json:"minutes"` // how long the window is; 0 when Codex doesn't say
	UsedPercent int        `json:"usedPercent"`
	ResetsAt    *time.Time `json:"resetsAt"` // null when Codex doesn't say
}

// codexRateLimits is the app-server's RateLimitSnapshot.
type codexRateLimits struct {
	LimitID            string `json:"limitId"`
	LimitName          string `json:"limitName"`
	PlanType           string `json:"planType"`
	Primary, Secondary *codexRateWindow
}

type codexRateWindow struct {
	UsedPercent int   `json:"usedPercent"`
	Minutes     int   `json:"windowDurationMins"`
	ResetsAt    int64 `json:"resetsAt"`
}

func (l codexRateLimits) windows() []CodexWindow {
	var out []CodexWindow
	for _, w := range []*codexRateWindow{l.Primary, l.Secondary} {
		if w == nil {
			continue
		}
		cw := CodexWindow{Minutes: w.Minutes, UsedPercent: w.UsedPercent}
		if l.LimitID != "" && l.LimitID != "codex" {
			cw.Name = clip(cmp.Or(l.LimitName, l.LimitID))
		}
		if w.ResetsAt > 0 {
			t := time.Unix(w.ResetsAt, 0).UTC()
			cw.ResetsAt = &t
		}
		out = append(out, cw)
	}
	return out
}

// codexNote is what the calls so far told about one sign-in. It lives in
// memory: a restart asks again.
type codexNote struct {
	mu      sync.Mutex
	refused time.Time // when OpenAI last refused the sign-in, zero when it didn't
	auth    time.Time // the sign-in that was
	pause   time.Time // background calls wait until then: the limit is reached
	seen    []CodexWindow
	seenAt  time.Time
}

var codexNotes sync.Map // by CodexCLI.Home

func (cli CodexCLI) note() *codexNote {
	n, _ := codexNotes.LoadOrStore(cli.Home, &codexNote{})
	return n.(*codexNote)
}

// limits takes in a report that came with a call.
func (n *codexNote) limits(params json.RawMessage) {
	var p struct {
		RateLimits codexRateLimits `json:"rateLimits"`
	}
	if json.Unmarshal(params, &p) != nil {
		return
	}
	if w := p.RateLimits.windows(); len(w) > 0 && w[0].Name == "" {
		n.mu.Lock()
		n.seen, n.seenAt = w, time.Now()
		n.mu.Unlock()
	}
}

// codexProbe is the longest background jobs hold off without trying again: the
// owner may have bought more, or been given an early reset.
const codexProbe = time.Hour

// outcome takes in how a call ended, and adds to a reached limit when it opens
// again, from the report that came with it.
func (n *codexNote) outcome(err error, auth time.Time) {
	n.mu.Lock()
	defer n.mu.Unlock()
	var pe *ProviderError
	switch {
	case err == nil:
		n.refused, n.pause = time.Time{}, time.Time{}
	case !errors.As(err, &pe):
	case pe.Problem == ProblemSignIn:
		n.refused, n.auth = time.Now(), auth
	case pe.Problem == ProblemLimit:
		now := time.Now()
		for _, w := range n.seen {
			if w.UsedPercent >= 100 && w.ResetsAt != nil && w.ResetsAt.After(pe.ResetsAt) && now.Sub(n.seenAt) < time.Minute {
				pe.ResetsAt = *w.ResetsAt
			}
		}
		if pe.ResetsAt.After(now) {
			pe.Msg += " It opens again at " + pe.ResetsAt.Format("2006-01-02 15:04 UTC") + "."
			n.pause = pe.ResetsAt
			if last := now.Add(codexProbe); n.pause.After(last) {
				n.pause = last
			}
		}
	}
}

// paused is the error of a background call while the limit is reached.
func (n *codexNote) paused() error {
	n.mu.Lock()
	defer n.mu.Unlock()
	if !n.pause.After(time.Now()) {
		return nil
	}
	return &ProviderError{Problem: ProblemLimit, Code: "usageLimitExceeded", ResetsAt: n.pause,
		Msg: "the account Codex is signed in with has reached its limit; background jobs wait until " + n.pause.UTC().Format("2006-01-02 15:04 UTC")}
}

// refusal is when OpenAI refused the sign-in that is still there, zero when it
// didn't: `codex login status` only looks at the file.
func (n *codexNote) refusal(auth time.Time) time.Time {
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.refused.IsZero() || !n.auth.Equal(auth) {
		return time.Time{}
	}
	return n.refused
}

// signedInAt is when auth.json was last written: another time, another sign-in.
func (cli CodexCLI) signedInAt() time.Time {
	owner, err := cli.owner()
	if err != nil {
		return time.Time{}
	}
	st, err := os.Stat(filepath.Join(owner, "auth.json"))
	if err != nil {
		return time.Time{}
	}
	return st.ModTime()
}

// Limits asks OpenAI, through Codex, how much of the plan is used. It is no
// model call and costs nothing. When that fails it falls back on what the last
// model call reported.
func (cli CodexCLI) Limits(ctx context.Context) CodexLimits {
	out, err := cli.readLimits(ctx)
	if err == nil && len(out.Windows) > 0 {
		now := time.Now().UTC()
		out.Known, out.At = true, &now
		return out
	}
	if out.Reason == "" {
		out.Reason = "OpenAI didn't say how much of the plan is used."
	}
	n := cli.note()
	n.mu.Lock()
	defer n.mu.Unlock()
	if len(n.seen) > 0 && time.Since(n.seenAt) < 24*time.Hour {
		at := n.seenAt.UTC()
		out.Known, out.Windows, out.At = true, slices.Clone(n.seen), &at
		out.Reason = "OpenAI didn't answer just now, so this is what it said with the last AI call."
	}
	return out
}

func (cli CodexCLI) readLimits(ctx context.Context) (CodexLimits, error) {
	out := CodexLimits{Windows: []CodexWindow{}}
	p, _, err := cli.start(ctx, 0, false)
	if err != nil {
		out.Reason = sentence(err)
		return out, err
	}
	defer p.stop()
	if _, err := p.answer(ctx, "1"); err != nil {
		out.Reason = "Codex didn't start."
		return out, err
	}
	p.send("", "initialized", nil)
	p.send("2", "account/read", obj{})
	var who struct {
		Account struct {
			Type, Email, PlanType string
		} `json:"account"`
	}
	if res, err := p.answer(ctx, "2"); err != nil || json.Unmarshal(res, &who) != nil {
		out.Reason = "This Codex CLI doesn't say which account it uses."
		return out, cmp.Or(err, errors.New("codex: unreadable account"))
	}
	out.Account, out.Plan = clip(who.Account.Email), clip(who.Account.PlanType)
	if strings.EqualFold(who.Account.Type, "apiKey") {
		out.Reason = "Codex is signed in with an API key: calls are billed by use, and there is no plan limit to show."
		return out, errors.New("codex: no plan")
	}
	p.send("3", "account/rateLimits/read", obj{"excludeResetCreditDetails": true})
	res, err := p.answer(ctx, "3")
	if err != nil { // its text may hold OpenAI's whole answer
		return out, err
	}
	var got struct {
		RateLimits codexRateLimits            `json:"rateLimits"`
		ByID       map[string]codexRateLimits `json:"rateLimitsByLimitId"`
	}
	if err := json.Unmarshal(res, &got); err != nil {
		return out, err
	}
	out.Plan = cmp.Or(out.Plan, clip(got.RateLimits.PlanType))
	out.Windows = append(out.Windows, got.RateLimits.windows()...)
	for _, id := range slices.Sorted(maps.Keys(got.ByID)) {
		if id != got.RateLimits.LimitID && len(out.Windows) < 12 {
			out.Windows = append(out.Windows, got.ByID[id].windows()...)
		}
	}
	return out, nil
}
