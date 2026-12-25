package paper

import (
	"errors"
	"math"
	"strings"
	"testing"
)

func TestStagedSplit(t *testing.T) {
	p := StagedPlan{From: 200, To: 170, Steps: 4, Notional: 1000}
	if got := p.prices(200); got[0] != 200 || got[1] != 190 || got[2] != 180 || got[3] != 170 {
		t.Errorf("prices %v", got)
	}
	sum := func(xs []float64) (s float64) {
		for _, x := range xs {
			s += x
		}
		return s
	}
	p.Weighting = "rising"
	if got := p.sizes(); got[0] != 100 || got[1] != 200 || got[2] != 300 || got[3] != 400 {
		t.Errorf("rising %v", got)
	}
	for _, w := range []string{"equal", "rising"} {
		p := StagedPlan{Steps: 7, Notional: 1000.03, Weighting: w}
		if got := p.sizes(); !cents(sum(got), 1000.03) || got[0] <= 0 {
			t.Errorf("%s: %v adds up to %v", w, got, sum(got))
		}
	}
}

// Placing the steps one by one at their prices gives the position, margin and
// liquidation price the preview promised after each, long and short, in both
// modes, on top of what the account already holds; the stop costs what it said.
func TestStagedPreviewIsWhatHappens(t *testing.T) {
	eachMode(t, func(t *testing.T, r *exitRig) {
		ctx := t.Context()
		for _, dir := range []float64{1, -1} {
			if _, err := r.e.Reset(ctx, r.user); err != nil {
				t.Fatal(err)
			}
			r.to(205)
			side, plan := "buy", StagedPlan{Symbol: "NVDA", From: 200, To: 170, Steps: 4, Notional: 100_000, Weighting: "rising", StopLoss: ptr(160)}
			if dir < 0 {
				r.to(195)
				side, plan.To, plan.StopLoss = "sell", 230, ptr(240)
			}
			plan.Side = side
			if r.fee < FeeRate { // a perp account
				plan.Leverage = new(10)
			}
			if _, _, err := r.e.Order(ctx, r.user, OrderRequest{Symbol: "TSLA", Side: "buy", Notional: ptr(5000)}); err != nil {
				t.Fatal(err)
			}
			r.open(side, 10, nil, nil)
			before, err := r.e.Portfolio(ctx, r.user)
			if err != nil {
				t.Fatal(err)
			}
			got, err := r.e.PreviewSteps(ctx, r.user, plan)
			if err != nil {
				t.Fatal(err)
			}
			if again, err := r.e.Portfolio(ctx, r.user); err != nil || again.Revision != before.Revision {
				t.Fatalf("a preview changed the account: %+v %v", again, err)
			}
			if len(got.Steps) != 4 || len(got.Warnings) != 0 || got.StopPnl == nil {
				t.Fatalf("%+v", got)
			}
			for _, s := range got.Steps {
				r.to(s.Price)
				if _, _, err := r.e.Order(ctx, r.user, OrderRequest{Symbol: "NVDA", Side: side, Notional: &s.Notional, Leverage: plan.Leverage, StopLoss: plan.StopLoss}); err != nil {
					t.Fatal(err)
				}
				p := r.pos()
				if s.Status != "ok" || !cents(p.Qty, s.Qty) || !cents(p.AvgPrice, s.AvgPrice) || !cents(math.Abs(p.MarketValue), s.Value) {
					t.Fatalf("step %+v, position %+v", s, p)
				}
				if p.Perp == nil {
					if s.Margin != nil || s.LiquidationPrice != nil || s.MarginRatioPct != nil {
						t.Fatalf("margin under standard rules: %+v", s)
					}
					continue
				}
				if !cents(p.Perp.MarginUsed, *s.Margin) || (p.Perp.LiquidationPrice == nil) != (s.LiquidationPrice == nil) || s.LiquidationPrice != nil && !cents(*p.Perp.LiquidationPrice, *s.LiquidationPrice) {
					t.Fatalf("step %+v, perp %+v", s, p.Perp)
				}
			}
			// Nothing else moved, so the stop's cost is the change in equity since
			// the preview, plus what the shares already held had made by then.
			r.tick(*plan.StopLoss)
			after, err := r.e.Portfolio(ctx, r.user)
			if err != nil || r.pos().Qty != 0 {
				t.Fatalf("the stop left %+v %v", after, err)
			}
			if made := after.Equity - before.Equity + unrealized(before, "NVDA"); !cents(made, *got.StopPnl) || !cents(*got.StopPnlPct, made/before.Equity*100) {
				t.Fatalf("the stop made %v, the preview said %v (%v%%)", made, *got.StopPnl, *got.StopPnlPct)
			}
		}
	})
}

func unrealized(p Portfolio, symbol string) float64 {
	for _, x := range p.Positions {
		if x.Symbol == symbol {
			return x.UnrealizedPnl
		}
	}
	return 0
}

// A step the account would not live to see, one it can't carry, and a stop
// behind the liquidation price are each said before anything is placed.
func TestStagedWarnings(t *testing.T) {
	r := newExitRig(t, ModePerp)
	see := func(p StagedPlan) StagedPreview {
		t.Helper()
		p.Symbol, p.Side = "NVDA", "buy"
		got, err := r.e.PreviewSteps(t.Context(), r.user, p)
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	statuses := func(p StagedPreview) (out []string) {
		for _, s := range p.Steps {
			out = append(out, s.Status)
		}
		return out
	}
	got := see(StagedPlan{Now: true, To: 100, Steps: 3, Notional: 900_000, Leverage: new(20)})
	if s := statuses(got); s[0] != "ok" || s[len(s)-1] != "liquidated" || !strings.Contains(strings.Join(got.Warnings, " "), "would be liquidated at about") {
		t.Fatalf("%v %v", s, got.Warnings)
	}
	liq := got.Steps[0].LiquidationPrice
	for _, s := range got.Steps {
		if s.Status == "liquidated" && (liq == nil || s.Price > *liq) {
			t.Fatalf("step %+v is above the liquidation price %v", s, *liq)
		}
	}
	got = see(StagedPlan{From: 199, To: 195, Steps: 2, Notional: 2_400_000, Leverage: new(20)})
	if s := statuses(got); s[0] != "no_margin" && s[1] != "no_margin" || !strings.Contains(strings.Join(got.Warnings, " "), "would be refused") {
		t.Fatalf("%v %v", s, got.Warnings)
	}
	got = see(StagedPlan{Now: true, To: 196, Steps: 2, Notional: 700_000, Leverage: new(20), StopLoss: ptr(120)})
	if !strings.Contains(strings.Join(got.Warnings, " "), "past the liquidation price") {
		t.Fatalf("%v %+v", got.Warnings, got.Steps)
	}
	got = see(StagedPlan{Now: true, To: 170, Steps: 4, Notional: 10_000, Exits: &ExitPlan{Trail: &TrailPlan{Pct: 3}}})
	if !strings.Contains(strings.Join(got.Warnings, " "), "trailing stop would sit at $194.00") {
		t.Fatalf("%v", got.Warnings)
	}
}

func TestStagedRefusals(t *testing.T) {
	r := newExitRig(t, ModeStandard)
	good := StagedPlan{Symbol: "NVDA", Side: "buy", From: 190, To: 170, Steps: 3, Notional: 3000}
	for want, edit := range map[string]func(*StagedPlan){
		"unknown symbol":               func(p *StagedPlan) { p.Symbol = "NOPE" },
		"side must be":                 func(p *StagedPlan) { p.Side = "hold" },
		"Use 2 to 10 steps":            func(p *StagedPlan) { p.Steps = 11 },
		"weighting must be":            func(p *StagedPlan) { p.Weighting = "double" },
		"first and the last price":     func(p *StagedPlan) { p.To = 0 },
		"total size":                   func(p *StagedPlan) { p.Notional = math.Inf(1) },
		"The first step must be below": func(p *StagedPlan) { p.From = 210 },
		"The last step must be below":  func(p *StagedPlan) { p.To = 195 },
		"Each step must be at least":   func(p *StagedPlan) { p.Notional = 29 },
		"The stop must be below":       func(p *StagedPlan) { p.StopLoss = ptr(171) },
		"the target must be above":     func(p *StagedPlan) { p.TakeProfit = ptr(185) },
		"needs a stop":                 func(p *StagedPlan) { p.Exits = &ExitPlan{Targets: []ExitTarget{{R: 1, SharePct: 50}}} },
		"leverage":                     func(p *StagedPlan) { p.Leverage = new(5) },
	} {
		p := good
		edit(&p)
		var bad *ValidationError
		if _, err := r.e.PreviewSteps(t.Context(), r.user, p); !errors.As(err, &bad) || !strings.Contains(err.Error(), want) {
			t.Errorf("%+v: %v, want %q", p, err, want)
		}
	}
	r.open("sell", 1, nil, nil)
	if _, err := r.e.PreviewSteps(t.Context(), r.user, good); err == nil || !strings.Contains(err.Error(), "the other way") {
		t.Errorf("against a short: %v", err)
	}
}
