package paper

import (
	"math"
	"testing"

	"github.com/vincenttanjaya/Foretrade/api/internal/market"
)

// The exported terms are the engine's own arithmetic, with the fee as a parameter.
func TestPerpMargin(t *testing.T) {
	near := func(what string, got, want float64) {
		t.Helper()
		if math.Abs(got-want) > 1e-6*max(1, math.Abs(want)) {
			t.Errorf("%s = %v, want %v", what, got, want)
		}
	}
	m, listed := PopdexMargin("AAPL")
	if !listed || m.Contract != "AAPLUSDT" || m.MaxLeverage != 20 || m.FeeRate != PerpFeeRate {
		t.Fatalf("AAPL terms: %+v, listed %v", m, listed)
	}
	// $300,000 at 20x: 5% of the first $200,000, 10% of the rest.
	near("initial", m.Initial(300e3, 20), 200e3*0.05+100e3*0.1)
	near("maintenance", m.Maintenance(300e3), 200e3*0.03032+100e3*0.06032)
	near("carries undoes initial", m.Carries(m.Initial(300e3, 20), 20), 300e3)
	near("carries at 5x", m.Carries(1000, 5), 5000)

	// Long 100 at $100 with $500 behind it: 500 + 100(p-100) = 0.03032 × 100p.
	near("long liquidation", *m.LiquidationPrice(500, 100, 100), 95/(1-0.03032))
	near("short liquidation", *m.LiquidationPrice(500, -100, 100), 105/(1+0.03032))
	if p := m.LiquidationPrice(10001, 100, 100); p != nil {
		t.Errorf("a long with more than its value behind it liquidates at %v", *p)
	}
	// Another venue: a 0.05% fee and its own table.
	other := PerpMargin{Venue: "Elsewhere", MaxLeverage: 10, FeeRate: 0.0005, Tiers: []PerpTier{{UpTo: 50e3, MaxLeverage: 10, MaintenanceRate: 0.05}, {UpTo: 1e6, MaxLeverage: 5, MaintenanceRate: 0.1}}}
	near("other venue's fee", other.Maintenance(10e3), 505)
	near("other venue's liquidation", *other.LiquidationPrice(1000, 100, 100), 90/(1-0.0505))
	if other.Tiers[0].MaintenanceRate != 0.05 {
		t.Error("LiquidationPrice changed the venue's table")
	}

	if m, listed := PopdexMargin("PLTR"); listed || m.Contract != "" || m.MaxLeverage != 20 {
		t.Errorf("a symbol PopDEX has no contract for: %+v, listed %v", m, listed)
	}
	if m, _ := PopdexMargin("GME"); m.MaxLeverage != 5 {
		t.Errorf("GME cap %d, want 5", m.MaxLeverage)
	}
}

// The terms handed to other packages give the engine's own margins, on either venue's rules.
func TestMarginOfTheEnginesTerms(t *testing.T) {
	info, _ := market.Lookup("NVDA")
	at := info
	at.Symbol, at.Venue, at.Pair = "NVDA@BINANCE", market.BinanceFuturesVenue, "binance-futures:NVDAUSDT"
	unlisted, _ := market.Lookup("TSM")
	for _, a := range []market.AssetInfo{info, at, unlisted} {
		terms, _ := perpTermsOf(a)
		m := terms.margin()
		for _, value := range []float64{1000, 60_000, 260_000, 3e6} {
			if got, want := m.Maintenance(value), terms.maintenance(value); math.Abs(got-want) > 1e-9*want {
				t.Errorf("%s maintenance of %v = %v, want %v", a.Symbol, value, got, want)
			}
			if got, want := m.Initial(value, 20), terms.initial(value, 20); got != want {
				t.Errorf("%s initial of %v = %v, want %v", a.Symbol, value, got, want)
			}
			equity := value / 10
			got, want := m.LiquidationPrice(equity, value/100, 100), liquidationPrice(equity, terms.maintenance(value), value/100, 100, terms)
			if (got == nil) != (want == nil) || got != nil && math.Abs(*got-*want) > 1e-9 {
				t.Errorf("%s liquidation of %v = %v, want %v", a.Symbol, value, got, want)
			}
		}
	}
	if m, ok := TradedMargin("TSM"); !ok || m.MaxLeverage != 5 {
		t.Errorf("a stock PopDEX doesn't list: %+v", m)
	}
	if m := (PerpHolding{Symbol: "NVDAUSDT", Leverage: 50}).Terms(false); math.Abs(m.Maintenance(10_000)-10_000*(0.6/50+PerpFeeRate)) > 1e-9 {
		t.Errorf("50× elsewhere asks %v", m.Maintenance(10_000))
	}
}
