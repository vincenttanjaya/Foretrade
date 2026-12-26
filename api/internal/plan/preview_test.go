package plan

import (
	"errors"
	"testing"
)

// A preview says exactly what Save then does, and stores nothing.
func TestPreview(t *testing.T) {
	r := newRig(t, "perp")
	risk := func(value float64) *Rule { return &Rule{Key: RiskPerTrade, Mode: Stop, Value: value, Unit: "pct"} }
	ask := func(next *Rule) Change {
		t.Helper()
		c, err := r.Preview(t.Context(), r.user, RiskPerTrade, next)
		if err != nil {
			t.Fatal(err)
		}
		return c
	}
	if c := ask(risk(1)); c.Now != nil || c.Same || c.From != nil || c.Next == nil || c.Next.Value != 1 {
		t.Fatalf("a first rule counts at once: %+v", c)
	}
	if n := r.count("select count(*) from plan_rules"); n != 0 {
		t.Fatalf("a preview stored %d rows", n)
	}
	r.rules(*risk(1))
	if c := ask(risk(1)); !c.Same || c.From != nil {
		t.Fatalf("no change: %+v", c)
	}
	if c := ask(risk(0.5)); c.Same || c.From != nil {
		t.Fatalf("a tighter rule counts at once: %+v", c)
	}
	for name, next := range map[string]*Rule{"looser": risk(3), "off": nil} {
		c := ask(next)
		saved := r.rules()
		if next != nil {
			saved = r.rules(*next)
		}
		if c.From == nil || len(saved.Pending) != 1 || !saved.Pending[0].At.Equal(*c.From) || c.Now.Value != 1 {
			t.Fatalf("%s waits as Save makes it wait: %+v, %+v", name, c, saved.Pending)
		}
		if again := ask(next); !again.Same {
			t.Fatalf("%s is asked for already: %+v", name, again)
		}
	}
	var refused *BadRequest
	if _, err := r.Preview(t.Context(), r.user, RiskPerTrade, risk(500)); !errors.As(err, &refused) {
		t.Fatalf("a value Save refuses: %v", err)
	}
	if _, err := r.Preview(t.Context(), r.user, "nonsense", nil); !errors.As(err, &refused) {
		t.Fatalf("an unknown rule: %v", err)
	}
}
