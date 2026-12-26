package live

import (
	"math"
	"testing"
	"time"
)

func TestExits(t *testing.T) {
	order := func(target bool, side, of string, price, qty float64) exit {
		return exit{VenueSymbol: "NVDAUSDT", Target: target, OrderSide: side, PositionSide: of, Price: price, Qty: qty}
	}
	long := held{VenueSymbol: "NVDAUSDT", Side: Long, Qty: 10, Entry: 100, Mark: new(110.0), Liquidation: new(90.0)}
	short := held{VenueSymbol: "NVDAUSDT", Side: Short, Qty: 10, Entry: 100, Mark: new(110.0), Liquidation: new(125.0)}
	hedged := long
	hedged.Hedged = true
	for _, c := range []struct {
		name                    string
		h                       held
		orders                  []exit
		target                  bool
		price, change, pnl, pct float64 // price 0 = none
		past                    bool
	}{
		{name: "none", h: long},
		{name: "another contract", h: long, orders: []exit{{VenueSymbol: "TSLAUSDT", OrderSide: "sell", Price: 95}}},
		{name: "opens more", h: long, orders: []exit{order(false, "buy", "", 95, 0)}},
		{name: "whole", h: long, orders: []exit{order(false, "sell", "", 95, 0)}, price: 95, change: -150, pnl: -50, pct: 100},
		{name: "the other side's in hedge mode", h: hedged, orders: []exit{order(false, "sell", Short, 95, 0)}},
		{name: "one way ignores the side", h: long, orders: []exit{order(false, "sell", Short, 95, 0)}, price: 95, change: -150, pnl: -50, pct: 100},
		// 4 go at 105, the next 6 of the 8 at 95.
		{name: "a ladder", h: long, orders: []exit{order(false, "sell", "", 95, 8), order(false, "sell", "", 105, 4)}, price: 105, change: -4*5 - 6*15, pnl: 4*5 - 6*5, pct: 100},
		{name: "part", h: long, orders: []exit{order(false, "sell", "", 105, 4)}, price: 105, change: -20, pnl: 20, pct: 40},
		{name: "past the liquidation", h: long, orders: []exit{order(false, "sell", "", 90, 0)}, price: 90, change: -200, pnl: -100, pct: 100, past: true},
		{name: "targets", h: long, orders: []exit{order(true, "sell", "", 130, 5), order(true, "sell", "", 120, 5)}, target: true, price: 120, change: 5*10 + 5*20, pnl: 5*20 + 5*30, pct: 100},
		{name: "a short's stops", h: short, orders: []exit{order(false, "buy", "", 120, 5), order(false, "buy", "", 115, 5)}, price: 115, change: -5*5 - 5*10, pnl: -5*15 - 5*20, pct: 100},
		{name: "a short's stop past the liquidation", h: short, orders: []exit{order(false, "buy", "", 126, 0)}, price: 126, change: -160, pnl: -260, pct: 100, past: true},
		{name: "a short's target", h: short, orders: []exit{order(true, "buy", "", 80, 0), order(true, "buy", "", 90, 5)}, target: true, price: 90, change: 5*20 + 5*30, pnl: 5*10 + 5*20, pct: 100},
	} {
		t.Run(c.name, func(t *testing.T) {
			a := Account{Venue: VenuePopdex}
			a.fromVenue(state{Overview: overview{Equity: 1000}, Positions: []held{c.h}, Stops: c.orders})
			p := a.Positions[0]
			x := p.Stop
			if c.target {
				x = p.Target
			}
			if c.price == 0 {
				if x != nil || p.Stops != "none" {
					t.Fatalf("got %+v", x)
				}
				return
			}
			if x == nil {
				t.Fatal("not found")
			}
			near(t, "price", &x.Price, c.price)
			near(t, "change", x.Change, c.change)
			near(t, "pnl", &x.Pnl, c.pnl)
			near(t, "covers", &x.CoversPct, c.pct)
			if x.PastLiquidation != c.past {
				t.Errorf("past liquidation %v", x.PastLiquidation)
			}
		})
	}
}

func TestPositionSigns(t *testing.T) {
	long := held{Side: Long, Qty: 2, Entry: 100, Mark: new(110.0), Margin: new(10.0), Rate: new(0.0001)}.position("a", new(500.0))
	near(t, "long pnl", long.UnrealizedPnl, 20)
	near(t, "long pnl of margin", long.UnrealizedPctMargin, 200)
	near(t, "long pnl of equity", long.UnrealizedPctEquity, 4)
	near(t, "a long pays a positive rate", long.FundingPerDay, -220*0.0001*24)
	near(t, "hourly rate", long.FundingRatePct, 0.01)
	short := held{Side: Short, Qty: 2, Entry: 100, Mark: new(110.0), Rate: new(0.0001), Liquidation: new(121.0)}.position("a", nil)
	near(t, "short pnl", short.UnrealizedPnl, -20)
	near(t, "a short receives it", short.FundingPerDay, 220*0.0001*24)
	near(t, "a short is liquidated above", short.LiquidationMovePct, 10)
	if short.UnrealizedPctEquity != nil || short.UnrealizedPctMargin != nil {
		t.Error("what is unknown is not a number")
	}
	// Equity that is gone makes no percentage and no leverage.
	a := Account{Venue: VenuePopdex}
	a.fromVenue(state{Overview: overview{Equity: -5}, Positions: []held{{Side: Long, Qty: 1, Entry: 1, Mark: new(1.0)}}})
	a.sum()
	if a.EffectiveLeverage != nil || a.Positions[0].UnrealizedPctEquity != nil {
		t.Errorf("leverage on no equity: %v", show(a.EffectiveLeverage))
	}
	// One position without a price makes the sums unknown, not smaller.
	b := Account{Equity: new(100.0), Positions: []Position{long, {Qty: 1}}}
	b.sum()
	if b.UnrealizedPnl != nil || b.EffectiveLeverage != nil || b.FundingPerDay != nil {
		t.Errorf("sums over an unknown: %v %v", show(b.UnrealizedPnl), show(b.EffectiveLeverage))
	}
}

func TestReplay(t *testing.T) {
	at := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	fill := func(minute int, side string, qty, price float64, realized ...float64) Fill {
		f := Fill{Symbol: "NVDA", VenueSymbol: "NVDAUSDT", Side: side, Qty: qty, Price: price, Fee: 1, FeeAsset: "USDT", At: at.Add(time.Duration(minute) * time.Minute)}
		if len(realized) > 0 {
			f.RealizedPnl = &realized[0]
		}
		return f
	}
	of := func(side string, f Fill) Fill { f.PositionSide = side; return f }
	for _, c := range []struct {
		name  string
		fills []Fill
		want  []held // Side, Qty, Entry, Fees, OpenedAt, partial
	}{
		{"nothing", nil, nil},
		{"average entry", []Fill{fill(0, "buy", 1, 100), fill(1, "buy", 3, 120)}, []held{{Side: Long, Qty: 4, Entry: 115, Fees: new(2.0), OpenedAt: new(at)}}},
		{"part closed keeps the entry", []Fill{fill(0, "buy", 4, 100), fill(1, "sell", 1, 120, 20)}, []held{{Side: Long, Qty: 3, Entry: 100, Fees: new(2.0), OpenedAt: new(at)}}},
		{"closed", []Fill{fill(0, "buy", 0.3, 100), fill(1, "sell", 0.1, 120), fill(2, "sell", 0.2, 120)}, nil},
		{"out of order", []Fill{fill(1, "sell", 4, 120, 80), fill(0, "buy", 4, 100, 0)}, nil},
		{"in one second", []Fill{fill(0, "sell", 4, 120, 80), fill(0, "buy", 5, 100, 0)}, []held{{Side: Long, Qty: 1, Entry: 100, Fees: new(2.0), OpenedAt: new(at)}}},
		{"turned over", []Fill{fill(0, "buy", 1, 100), fill(1, "sell", 3, 90, -10)}, []held{{Side: Short, Qty: 2, Entry: 90, Fees: new(1.0), OpenedAt: new(at.Add(time.Minute))}}},
		{"both sides at once", []Fill{of(Long, fill(0, "buy", 1, 100)), of(Short, fill(0, "sell", 2, 100))},
			[]held{{Side: Long, Qty: 1, Entry: 100, Fees: new(1.0), OpenedAt: new(at)}, {Side: Short, Qty: 2, Entry: 100, Fees: new(1.0), OpenedAt: new(at)}}},
		// The file begins after the position was opened: the first sale realized a profit on something it does not show.
		{"begins in the middle", []Fill{fill(0, "sell", 1, 120, 20), fill(1, "buy", 2, 110, 0)}, []held{{Side: Long, Qty: 2, Entry: 110, Fees: new(1.0), OpenedAt: new(at.Add(time.Minute)), partial: true}}},
		{"the exchange's entry wins", []Fill{fill(0, "buy", 2, 100, 0), fill(1, "sell", 1, 120, 30)}, []held{{Side: Long, Qty: 1, Entry: 90, Fees: new(2.0), OpenedAt: new(at), partial: true}}},
		{"and clears the doubt when it agrees", []Fill{fill(0, "sell", 1, 120, 20), fill(1, "buy", 2, 100, 0), fill(2, "sell", 1, 120, 20)},
			[]held{{Side: Long, Qty: 1, Entry: 100, Fees: new(2.0), OpenedAt: new(at.Add(time.Minute))}}},
	} {
		t.Run(c.name, func(t *testing.T) {
			got, _ := replay(c.fills, nil)
			if len(got) != len(c.want) {
				t.Fatalf("got %+v", got)
			}
			for i, w := range c.want {
				g := got[i]
				if g.Side != w.Side || math.Abs(g.Qty-w.Qty) > 1e-9 || g.partial != w.partial || g.OpenedAt == nil || !g.OpenedAt.Equal(*w.OpenedAt) {
					t.Errorf("got %+v opened %v, want %+v", g, g.OpenedAt, w)
				}
				near(t, "entry", &g.Entry, w.Entry)
				near(t, "fees", g.Fees, *w.Fees)
			}
		})
	}
	odd := fill(0, "buy", 1, 100)
	odd.FeeAsset = "BNB"
	if got, _ := replay([]Fill{odd}, nil); got[0].Fees != nil {
		t.Errorf("a fee in BNB is no dollar: %v", *got[0].Fees)
	}
}
