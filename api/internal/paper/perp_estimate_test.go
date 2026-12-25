package paper

import (
	"math"
	"testing"
)

func TestEstimateMargin(t *testing.T) {
	near := func(name string, got *float64, want float64) {
		t.Helper()
		if got == nil || math.Abs(*got-want) > 0.005 {
			t.Fatalf("%s: liquidation %v, want %.2f", name, got, want)
		}
	}
	// 10 NVDA from 200 at 20x, isolated: margin 100. It is gone at p when
	// 100 + 10(p − 200) = 10p × (3% + fee), so p = 1900 / (10 × 0.96968).
	m, liq := EstimateMargin(100, []PerpHolding{{"NVDA", 10, 200, 20}})
	near("long", liq[0], 1900/(10*(1-0.03-PerpFeeRate)))
	if want := 2000 * (0.03 + PerpFeeRate); math.Abs(m-want) > 1e-9 {
		t.Fatalf("maintenance %v, want %v", m, want)
	}
	_, liq = EstimateMargin(100, []PerpHolding{{"NVDA", -10, 200, 20}})
	near("short", liq[0], 2100/(10*(1+0.03+PerpFeeRate)))

	// The same position with $1,900 behind it at no leverage: nothing above 0 liquidates $2,000 of equity.
	if _, liq = EstimateMargin(2000, []PerpHolding{{"NVDA", 10, 200, 1}}); liq[0] != nil {
		t.Fatalf("fully paid long: %v", *liq[0])
	}

	// GME is 5x at PopDEX with 12% maintenance. At 20x elsewhere that table would call it liquidated on the day it
	// opened; the flat 60% of the initial margin applies instead.
	_, liq = EstimateMargin(100, []PerpHolding{{"GME", 100, 20, 20}})
	near("above the table's cap", liq[0], 1900/(100*(1-0.03-PerpFeeRate)))
	// A contract PopDEX lists and Foretrade does not, by its name; and one nobody here knows.
	m, _ = EstimateMargin(100, []PerpHolding{{"KIOXIAUSDT", 1, 100, 5}})
	if want := 100 * (0.12 + PerpFeeRate); math.Abs(m-want) > 1e-9 {
		t.Fatalf("KIOXIA maintenance %v, want %v", m, want)
	}
	m, _ = EstimateMargin(100, []PerpHolding{{"NOSUCHUSDT", 1, 100, 0}})
	if want := 100 * (0.03 + PerpFeeRate); math.Abs(m-want) > 1e-9 {
		t.Fatalf("unknown maintenance %v, want %v", m, want)
	}

	// Two positions on one equity: each one's price leaves the other's margin in place.
	hs := []PerpHolding{{"NVDA", 10, 200, 20}, {"TSLA", -5, 400, 20}}
	_, liq = EstimateMargin(500, hs)
	for i, h := range hs {
		equity := 500 + h.Qty*(*liq[i]-h.Mark)
		moved := []PerpHolding{hs[0], hs[1]}
		moved[i].Mark = *liq[i]
		need, _ := EstimateMargin(equity, moved)
		if math.Abs(equity-need) > 1e-6 {
			t.Fatalf("%s at %v: equity %v, maintenance %v", h.Symbol, *liq[i], equity, need)
		}
	}
}
