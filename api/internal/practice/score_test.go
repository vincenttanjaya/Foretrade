package practice

import (
	"strings"
	"testing"
)

func TestScore(t *testing.T) {
	// Up 10% in two bars; a 5x long takes half of it with a target.
	s := round(start, [4]float64{100, 105, 99, 105}, [4]float64{105, 111, 104, 110}, [4]float64{110, 112, 108, 109}, [4]float64{109, 110, 100, 101})
	g := newGame(s)
	a := []Action{must(t, g, Order{Kind: Buy, Leverage: 5, MarginPct: 100, Stop: 98, Target: 105})}
	g.next()
	g.next()
	r := score(g, a, new(1.0))
	if len(r.Trades) != 1 || r.Trades[0].End != "target" || !r.Early || len(r.Curve) != 3 || len(r.HoldCurve) != 3 {
		t.Fatalf("%+v", r)
	}
	if r.ReturnPct < 24 || r.ReturnPct > 25 || r.OnePct < 4.8 || r.OnePct > 5 || r.HoldPct < 9.8 || r.HoldPct > 10 {
		t.Errorf("result %v, at 1x %v, hold %v", r.ReturnPct, r.OnePct, r.HoldPct)
	}
	d := r.Discipline
	if d == nil || d.Held || !*d.Checks[0].OK || !*d.Checks[1].OK || *d.Checks[2].OK || !strings.Contains(d.Checks[2].Text, "Your rule allows 1%") {
		t.Errorf("discipline %+v", d)
	}

	// Without a trade there is nothing to judge.
	r = score(newGame(s), nil, nil)
	if r.ReturnPct != 0 || r.Discipline != nil || r.Trades == nil || r.Fills == nil {
		t.Errorf("no trade: %+v", r)
	}
}

// At 1x the same trades go on where the leverage ended them, until the next one starts.
func TestAtOneOutlivesALiquidation(t *testing.T) {
	s := round(start, [4]float64{100, 100, 90, 100}, [4]float64{100, 111, 100, 110}, [4]float64{110, 111, 109, 110}, start)
	g := newGame(s)
	a := []Action{must(t, g, Order{Kind: Buy, Leverage: 20, MarginPct: 100})}
	g.next()
	if g.liquidations != 1 {
		t.Fatal("not liquidated")
	}
	g.next()
	a = append(a, must(t, g, Order{Kind: Sell, Leverage: 2, MarginPct: 50, Stop: 120}))
	g.next()
	one := playAtOne(s, a, 3)
	if one.liquidations != 0 || len(one.trades) != 2 || one.trades[0].Pnl < 900 || one.trades[0].Side != "long" || one.trades[1].Leverage != 1 {
		t.Errorf("at 1x: %+v", one.trades)
	}
}

func TestDiscipline(t *testing.T) {
	good := Trade{StopFirst: true, RiskPct: 1}
	for name, c := range map[string]struct {
		trades []Trade
		rule   *float64
		held   bool
		texts  []string
	}{
		"held":              {[]Trade{good, good}, new(1.0), true, []string{"Every trade had its stop", "No stop was moved", "Your rule allows 1%"}},
		"no rule":           {[]Trade{good}, nil, true, []string{"The trade had its stop", "No stop was moved", "no rule"}},
		"no stop":           {[]Trade{good, {RiskPct: 1}}, new(1.0), false, []string{"1 of 2 trades started without", "No stop", "allows"}},
		"one without":       {[]Trade{{RiskPct: 1}}, new(1.0), false, []string{"The trade started without a stop"}},
		"moved":             {[]Trade{{StopFirst: true, Further: 2, RiskPct: 1}}, new(1.0), false, []string{"", "taken off twice"}},
		"over the risk":     {[]Trade{{StopFirst: true, RiskPct: 1.2}}, new(1.0), false, []string{"", "", "1.2% of the account"}},
		"a hair over is ok": {[]Trade{{StopFirst: true, RiskPct: 1 + 1e-12}}, new(1.0), true, nil},
	} {
		d := discipline(c.trades, c.rule)
		if d.Held != c.held {
			t.Errorf("%s: held %v", name, d.Held)
		}
		for i, want := range c.texts {
			if !strings.Contains(d.Checks[i].Text, want) {
				t.Errorf("%s: %q lacks %q", name, d.Checks[i].Text, want)
			}
		}
	}
	if discipline(nil, nil) != nil {
		t.Error("judged no trades")
	}
}

func TestStats(t *testing.T) {
	if s := statsOf(nil); s.Won != nil || s.Average != nil || s.Rounds != 0 || s.Notes == nil {
		t.Errorf("empty: %+v", s)
	}
	yes, no := true, false
	s := statsOf([]line{
		{ret: 10, hold: 4, one: 5, worst: 3, trades: 1, disciplined: &yes},
		{ret: -30, hold: 2, one: -3, worst: 35, trades: 2, liquidations: 1, disciplined: &no, early: true},
		{hold: 50, early: true}, // looked, did not trade
	})
	if s.Rounds != 3 || s.Traded != 2 || s.StoppedEarly != 2 || s.Liquidated != 1 || !s.Early || s.Won.Value != 50 || s.Average.Value != -10 || s.AgainstHold.Value != -13 || *s.WorstPct != 35 {
		t.Errorf("%+v", s)
	}
	if s.Average.Low != nil {
		t.Error("two rounds have no range")
	}
	if s.Disciplined.Held != 1 || s.Disciplined.AvgNot.Value != -30 || !strings.Contains(s.Notes[0], "too few to tell skill from luck") {
		t.Errorf("%+v %v", s.Disciplined, s.Notes)
	}
	many := func(a, b float64) (out []line) {
		for i := range 40 {
			out = append(out, line{ret: a + b*float64(i%2), trades: 1, disciplined: &yes})
		}
		return out
	}
	if s := statsOf(many(-5, 10)); s.Early || !strings.Contains(s.Notes[0], "still holds zero") {
		t.Errorf("around zero: %v", s.Notes)
	}
	if s := statsOf(many(5, 1)); !strings.Contains(s.Notes[0], "one side of zero") {
		t.Errorf("above zero: %v", s.Notes)
	}
}
