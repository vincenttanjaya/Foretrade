package board

import (
	"math"
	"testing"
	"time"

	"github.com/vincenttanjaya/Foretrade/api/internal/market"
)

func near(t *testing.T, what string, got, want float64) {
	t.Helper()
	if math.Abs(got-want) > 1e-6*max(math.Abs(want), 1) {
		t.Errorf("%s = %v, want %v", what, got, want)
	}
}

func TestWalk(t *testing.T) {
	asks := []market.FuturesLevel{{Price: 100, Qty: 2}, {Price: 101, Qty: 3}, {Price: 105, Qty: 5}}
	for _, c := range []struct {
		name   string
		levels []market.FuturesLevel
		qty    float64
		want   Fill
	}{
		{"inside the first level", asks, 1, Fill{1, 100, 100, 1, true}},
		{"the first level exactly", asks, 2, Fill{2, 200, 100, 1, true}},
		{"part of the second", asks, 4, Fill{4, 402, 100.5, 2, true}},
		{"all there is", asks, 10, Fill{10, 1028, 102.8, 3, true}},
		{"more than there is", asks, 11, Fill{10, 1028, 102.8, 3, false}},
		{"dust", asks, 1e-9, Fill{1e-9, 1e-7, 100, 1, true}},
		{"rounding leaves no order", []market.FuturesLevel{{Price: 10, Qty: 0.1}, {Price: 10, Qty: 0.2}}, 0.30000000000000004, Fill{0.30000000000000004, 3, 10, 2, true}},
		{"an empty level is skipped", []market.FuturesLevel{{Price: 99, Qty: 0}, {Price: 100, Qty: 1}}, 1, Fill{1, 100, 100, 1, true}},
		{"an empty side", nil, 1, Fill{}},
		{"no size", asks, 0, Fill{}},
		{"a negative size", asks, -1, Fill{}},
		{"not a number", asks, math.NaN(), Fill{}},
		{"without end", asks, math.Inf(1), Fill{}},
	} {
		got := Walk(c.levels, c.qty)
		if got.Levels != c.want.Levels || got.Full != c.want.Full {
			t.Errorf("%s: %+v, want %+v", c.name, got, c.want)
		}
		near(t, c.name+": qty", got.Qty, c.want.Qty)
		near(t, c.name+": usd", got.Usd, c.want.Usd)
		near(t, c.name+": average", got.Avg, c.want.Avg)
	}
}

var now = time.Date(2026, 10, 6, 15, 0, 0, 0, time.UTC)

// cost is an order on a book of 5 shares at each of 99.9, 99.8 and 100.1, 100.2, at a tenth of its value as margin.
func cost(side string, notional, rate float64, change func(*market.OrderBook)) Cost {
	b := market.OrderBook{Bids: []market.FuturesLevel{{Price: 99.9, Qty: 5}, {Price: 99.8, Qty: 5}},
		Asks: []market.FuturesLevel{{Price: 100.1, Qty: 5}, {Price: 100.2, Qty: 5}}, ReadAt: now.Add(-2 * time.Second), Depth: 100}
	if change != nil {
		change(&b)
	}
	c := Cost{Side: side, Notional: notional}
	c.fill(b, rate, func(qty, price float64) *float64 { m := qty * price / 10; return &m }, now)
	return c
}

func TestCost(t *testing.T) {
	c := cost("buy", 1000, 0.0005, nil) // 10 shares: 5 at 100.1, 5 at 100.2; out at 99.9 and 99.8
	if c.Reason != "" || !*c.Fits || c.Entry.Levels != 2 {
		t.Fatalf("%+v", c)
	}
	near(t, "mid", c.Book.Mid, 100)
	near(t, "spread", c.Book.SpreadPct, 0.2)
	near(t, "age", c.Book.AgeSeconds, 2)
	near(t, "average", c.Entry.Avg, 100.15)
	near(t, "slippage", c.Entry.SlippagePct, 0.15)
	near(t, "slippage $", c.Entry.SlippageUsd, 1.5)
	near(t, "fee", *c.FeeUsd, 0.50075)
	near(t, "fees", c.RoundTrip.FeesUsd, 1.0)
	near(t, "round trip", c.RoundTrip.Usd, 4)
	near(t, "round trip %", c.RoundTrip.Pct, 0.4)
	near(t, "of the margin", *c.RoundTrip.OfMarginPct, 4/100.15*100)
	// Moving the whole book by the break-even brings back exactly what went in.
	up := 1 + c.RoundTrip.BreakEvenPct/100
	near(t, "bought back", 998.5*up*(1-0.0005), 1001.5*(1+0.0005))

	s := cost("sell", 1000, 0.0005, nil)
	near(t, "short average", s.Entry.Avg, 99.85)
	near(t, "short round trip", s.RoundTrip.Usd, 4)
	down := 1 - s.RoundTrip.BreakEvenPct/100
	near(t, "short bought back", 1001.5*down*(1+0.0005), 998.5*(1-0.0005))

	if old := cost("buy", 1000, 0.0005, func(b *market.OrderBook) { b.ChangedAt = now.Add(-90 * time.Second) }); old.Book.AgeSeconds != 90 {
		t.Errorf("age by the exchange's time: %+v", old.Book)
	}
	if ahead := cost("buy", 1000, 0.0005, func(b *market.OrderBook) { b.ChangedAt = now.Add(time.Hour) }); ahead.Book.AgeSeconds != 2 {
		t.Errorf("an exchange clock ahead of ours: %+v", ahead.Book)
	}
}

func TestCostUnknown(t *testing.T) {
	for _, c := range []struct {
		name, side string
		notional   float64
		rate       float64
		change     func(*market.OrderBook)
		reason     string
		book       bool
		entry      bool
	}{
		{"nobody sells", "buy", 100, 0.0005, func(b *market.OrderBook) { b.Asks = nil }, noSellers, false, false},
		{"nobody buys", "buy", 100, 0.0005, func(b *market.OrderBook) { b.Bids = nil }, noBuyers, false, false},
		{"crossed", "buy", 100, 0.0005, func(b *market.OrderBook) { b.Bids[0].Price = 100.15 }, crossed, false, false},
		{"locked", "buy", 100, 0.0005, func(b *market.OrderBook) { b.Bids[0].Price = 100.1 }, crossed, false, false},
		{"too big", "buy", 5000, 0.0005, nil, thinIn, true, false},
		{"no way out", "buy", 1000, 0.0005, func(b *market.OrderBook) { b.Bids = b.Bids[:1] }, thinOut, true, true},
		{"no fee", "sell", 100, 0, nil, noFee, true, true},
	} {
		got := cost(c.side, c.notional, c.rate, c.change)
		if got.Reason != c.reason || (got.Book != nil) != c.book || (got.Entry != nil) != c.entry || got.RoundTrip != nil {
			t.Errorf("%s: %+v", c.name, got)
		}
	}
	big := cost("buy", 5000, 0.0005, nil)
	near(t, "what fits of $5,000", big.FitsUsd, 1000)
	if *big.Fits || big.Truncated {
		t.Errorf("a book read to its end: %+v", big)
	}
	if cut := cost("buy", 5000, 0.0005, func(b *market.OrderBook) { b.Depth = 2 }); !cut.Truncated {
		t.Errorf("a book that goes on: %+v", cut)
	}
}
