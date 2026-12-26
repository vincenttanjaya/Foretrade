package stress

import (
	"math"
	"testing"
	"time"

	"github.com/vincenttanjaya/Foretrade/api/internal/live"
	"github.com/vincenttanjaya/Foretrade/api/internal/paper"
)

type at struct {
	symbol   string
	qty      float64 // signed
	leverage float64
}

// account is a real account at a price of 100 for everything, as My trades would estimate it.
func account(venue string, equity float64, held ...at) live.Account {
	a := live.Account{ID: "a", Venue: venue, Equity: &equity, Estimated: venue != live.VenuePopdex}
	holdings := make([]paper.PerpHolding, len(held))
	for i, h := range held {
		holdings[i] = paper.PerpHolding{Symbol: h.symbol + "USDT", Qty: h.qty, Mark: 100, Leverage: h.leverage}
	}
	_, liq := paper.InForce().EstimateMargin(equity, holdings, venue == live.VenuePopdex)
	for i, h := range held {
		p := live.Position{Symbol: h.symbol, VenueSymbol: h.symbol + "USDT", Known: true, Side: live.Long, Qty: math.Abs(h.qty), Mark: new(100.0), Notional: new(math.Abs(h.qty) * 100),
			Leverage: &held[i].leverage, MarginMode: "cross", LiquidationPrice: liq[i]}
		if h.qty < 0 {
			p.Side = live.Short
		}
		if liq[i] != nil {
			p.LiquidationMovePct = new(*liq[i] - 100)
		}
		a.Positions = append(a.Positions, p)
	}
	return a
}

// With one market in the account, how far everything can go against it is how
// far that market is from the liquidation My trades shows.
func TestRoomIsTheLiquidationOfMyTrades(t *testing.T) {
	for name, a := range map[string]live.Account{
		"a long":                     account(live.VenueManual, 2_000, at{"NVDA", 200, 20}),
		"a short":                    account(live.VenueManual, 2_000, at{"NVDA", -200, 20}),
		"more than PopDEX allows":    account(live.VenueManual, 2_000, at{"NVDA", 200, 50}),
		"not a whole leverage":       account(live.VenueManual, 2_000, at{"NVDA", 200, 20.4}),
		"not listed at PopDEX":       account(live.VenueManual, 2_000, at{"NOBODYHASIT", 200, 10}),
		"two entries past a tier":    account(live.VenueManual, 30_000, at{"NVDA", 1_500, 20}, at{"NVDA", 1_500, 20}),
		"a hedge, long on balance":   account(live.VenueManual, 2_000, at{"NVDA", 300, 20}, at{"NVDA", -100, 20}),
		"a hedge, short on balance":  account(live.VenueManual, 2_000, at{"NVDA", 100, 20}, at{"NVDA", -300, 20}),
		"a hedge of two equal sides": account(live.VenueManual, 2_000, at{"NVDA", 200, 20}, at{"NVDA", -200, 20}),
		"at PopDEX":                  account(live.VenuePopdex, 2_000, at{"NVDA", 200, 20}),
	} {
		var want *float64
		for _, p := range a.Positions {
			if m := p.LiquidationMovePct; m != nil && (want == nil || math.Abs(*m) < *want) {
				want = new(math.Abs(*m))
			}
		}
		b := realBook(a)
		got, _, ok := b.h.room()
		if !ok || (got == nil) != (want == nil) || got != nil && math.Abs(*got-*want) > 1e-6 {
			t.Errorf("%s: the risk page says %v, My trades %v", name, show(got), show(want))
		}
	}
}

// PopDEX lowered a cap: an account there is held to the new steps, whatever leverage it was opened at.
func TestRoomAfterTermsChange(t *testing.T) {
	was := paper.InForce()
	t.Cleanup(func() { paper.SetTerms(was) })
	seen := time.Date(2027, 1, 5, 9, 0, 0, 0, time.UTC)
	paper.SetTerms(was.With(map[string]*paper.Entry{"NVDAUSDT": {ContractTerms: paper.ContractTerms{Tiers: []paper.PerpTier{{UpTo: 200e3, MaxLeverage: 5, MaintenanceRate: 0.12}}, FundingCap: 0.02}, AsOf: seen, Since: seen}}, seen))

	a := account(live.VenuePopdex, 3_000, at{"NVDA", 200, 20})
	b := realBook(a)
	got, _, _ := b.h.room()
	if want := -*a.Positions[0].LiquidationMovePct; got == nil || math.Abs(*got-want) > 1e-6 {
		t.Errorf("the risk page says %v, the terms in force %v", show(got), want)
	}
}

// On a past day a market has one price: a long and a short of it aren't both at their worst.
func TestHedgeHasOnePrice(t *testing.T) {
	b := realBook(account(live.VenueManual, 2_000, at{"NVDA", 200, 20}, at{"NVDA", -200, 20}))
	for i := range b.h.legs {
		b.h.legs[i].line = prices(0.08, 100, 100)
	}
	b.h.days = 2
	if h := b.h.replay(); h.Days != 1 || h.Liquidated != 0 || h.Maybe != 0 {
		t.Errorf("a day of 8%% up and down on a full hedge: %+v", h)
	}
}

// Adding to a position at another leverage is margined as that position would be.
func TestWhatIfMargin(t *testing.T) {
	b := realBook(account(live.VenueManual, 5_000, at{"NVDA", 200, 50}))
	after := b.with("NVDA", Trade{Symbol: "NVDA", Side: live.Long, Size: 10_000, Leverage: 10}, Ask{Leverage: 10})
	want := account(live.VenueManual, 5_000, at{"NVDA", 300, 10})
	got, _, _ := after.h.room()
	if w := -*want.Positions[0].LiquidationMovePct; got == nil || math.Abs(*got-w) > 1e-6 {
		t.Errorf("after the trade %v, held like that %v", show(got), w)
	}
	// A sale takes from every entry of the position before it turns it round.
	b = realBook(account(live.VenueManual, 5_000, at{"NVDA", 100, 20}, at{"NVDA", 200, 20}))
	after = b.with("NVDA", Trade{Symbol: "NVDA", Side: live.Short, Size: 15_000, Leverage: 20}, Ask{})
	want = account(live.VenueManual, 5_000, at{"NVDA", 150, 20})
	got, _, _ = after.h.room()
	if w := -*want.Positions[0].LiquidationMovePct; got == nil || math.Abs(*got-w) > 1e-6 {
		t.Errorf("after the sale %v, held like that %v", show(got), w)
	}
}

func show(x *float64) any {
	if x == nil {
		return "none"
	}
	return *x
}

// A position without a price can take the account down unseen: how far it is
// from liquidation, and whether a move or a trade fits, is then unknown.
func TestAPositionWithoutAPriceLeavesTheRoomUnknown(t *testing.T) {
	a := account(live.VenuePopdex, 5_000, at{"NVDA", 200, 20}, at{"AMD", 100, 20})
	a.Positions[1].Mark, a.Positions[1].Notional = nil, nil
	b := realBook(a)
	if room, _, ok := b.h.room(); ok {
		t.Errorf("room %v is called known", room)
	}
	if p := b.shock(map[string]float64{Chips: -1}); p.Fate != Unknown {
		t.Errorf("a fall of 1%% ends %q", p.Fate)
	}
	if p := b.shock(map[string]float64{Chips: -50}); p.Fate != Liquidated {
		t.Errorf("a fall of 50%% ends %q", p.Fate)
	}
	if fits := b.fits(); fits != nil {
		t.Errorf("the free margin is called known: %v", *fits)
	}
	a.Positions[1].MarginMode = "isolated" // it stands on its own: the rest is known, it isn't
	a.Positions[1].Margin, a.Positions[1].UnrealizedPnl = new(500.0), nil
	if b = realBook(a); !b.h.legs[1].isolated {
		t.Fatal("not isolated")
	}
	if _, _, ok := b.h.room(); ok {
		t.Error("an isolated position without a price is left out silently")
	}
}
