// Package board answers two questions about the exchanges' stock perpetuals
// before a trade: what an order of a size would cost on the real order book
// (cost.go), and how every one of them compares (board.go). It reads public
// data, stores nothing and places nothing.
package board

import (
	"math"
	"time"

	"github.com/vincenttanjaya/Foretrade/api/internal/market"
)

// Fill is an order walked through one side of a book.
type Fill struct {
	Qty    float64 // what the levels gave
	Usd    float64 // its value at their prices
	Avg    float64 // 0 when nothing filled
	Levels int     // prices it touched
	Full   bool    // the whole size fitted
}

// Walk takes qty from levels, best price first, and moves nothing in them.
func Walk(levels []market.FuturesLevel, qty float64) (f Fill) {
	left := qty
	if !(qty > 0) || math.IsInf(qty, 0) {
		return f
	}
	for _, l := range levels {
		if !(l.Qty > 0) || !(l.Price > 0) {
			continue
		}
		take := min(l.Qty, left)
		f.Qty, f.Usd, f.Levels = f.Qty+take, f.Usd+take*l.Price, f.Levels+1
		if left -= take; left <= qty*1e-9 { // what rounding leaves is no order
			f.Full = true
			break
		}
	}
	if f.Qty > 0 {
		f.Avg = f.Usd / f.Qty
	}
	return f
}

// Cost is GET /api/market/order-cost: a market order on the exchange's own
// order book as it stands. Reason says why a part is unknown (null); nothing
// here is a guess.
type Cost struct {
	Symbol   string  `json:"symbol"`
	Side     string  `json:"side"`
	Notional float64 `json:"notional"`
	Leverage int     `json:"leverage"` // the one Margin is worked out at: the exchange's cap where that is lower
	Venue    string  `json:"venue"`    // for a reader: "PopDEX"
	Contract string  `json:"contract"`
	Reason   string  `json:"reason"` // "" when everything is known
	Book     *Book   `json:"book"`
	Fits     *bool   `json:"fits"`    // the side it takes from holds all of it
	FitsUsd  float64 `json:"fitsUsd"` // how much of it fits, when it doesn't all
	// Truncated: the exchange has more prices than were read, so more may fit.
	Truncated    bool     `json:"truncated"`
	Entry        *Entry   `json:"entry"`
	FeeRatePct   *float64 `json:"feeRatePct"`
	FeeEstimated bool     `json:"feeEstimated"` // the exchange's own steps for this contract aren't known here
	FeeUsd       *float64 `json:"feeUsd"`       // to get in
	RoundTrip    *Round   `json:"roundTrip"`
	SmallestUsd  *float64 `json:"smallestUsd"` // the exchange's smallest order, when this one is below it
}

// Book is the top of the order book and its age.
type Book struct {
	Bid        float64   `json:"bid"`
	Ask        float64   `json:"ask"`
	Mid        float64   `json:"mid"`
	SpreadUsd  float64   `json:"spreadUsd"` // a share
	SpreadPct  float64   `json:"spreadPct"`
	AsOf       time.Time `json:"asOf"`       // the exchange's own time, else when it was read
	AgeSeconds float64   `json:"ageSeconds"` // of AsOf, on this server's clock
}

// Entry is getting in: the average price against the middle of the spread.
type Entry struct {
	Avg         float64 `json:"avg"`
	SlippagePct float64 `json:"slippagePct"`
	SlippageUsd float64 `json:"slippageUsd"`
	Levels      int     `json:"levels"`
}

// Round is getting in and straight out again: both ways' distance from the middle and both fees.
type Round struct {
	Usd          float64  `json:"usd"`
	Pct          float64  `json:"pct"` // of the size
	FeesUsd      float64  `json:"feesUsd"`
	Margin       *float64 `json:"margin"`
	OfMarginPct  *float64 `json:"ofMarginPct"`
	BreakEvenPct float64  `json:"breakEvenPct"` // how far the price must move in the order's favour, the book moving with it
}

// Reasons a cost, or a part of it, is unknown.
const (
	noBuyers  = "Nobody is buying on this order book right now, so the cost is unknown."
	noSellers = "Nobody is selling on this order book right now, so the cost is unknown."
	crossed   = "The order book doesn't add up right now: its best buyer pays more than its best seller asks. The cost is unknown."
	thinIn    = "The order book is too thin for this size, so the cost is unknown."
	thinOut   = "Getting in fits, but the other side of the order book is too thin to get out again at this size."
	noFee     = "The exchange's fee for this contract isn't known here."
)

// fill works c out from the book: c.Side and c.Notional are the order, rate
// the taker fee as a fraction (0: unknown), margin what a position of a
// quantity takes (nil where unknown).
func (c *Cost) fill(b market.OrderBook, rate float64, margin func(qty, price float64) *float64, now time.Time) {
	switch {
	case len(b.Asks) == 0:
		c.Reason = noSellers
		return
	case len(b.Bids) == 0:
		c.Reason = noBuyers
		return
	case b.Bids[0].Price >= b.Asks[0].Price:
		c.Reason = crossed
		return
	}
	bid, ask := b.Bids[0].Price, b.Asks[0].Price
	mid := (bid + ask) / 2
	asOf := b.ReadAt
	if !b.ChangedAt.IsZero() && b.ChangedAt.Before(asOf) {
		asOf = b.ChangedAt
	}
	c.Book = &Book{Bid: bid, Ask: ask, Mid: mid, SpreadUsd: ask - bid, SpreadPct: (ask - bid) / mid * 100, AsOf: asOf, AgeSeconds: max(now.Sub(asOf).Seconds(), 0)}
	in, out := b.Asks, b.Bids
	if c.Side == "sell" {
		in, out = out, in
	}
	if rate > 0 {
		pct := rate * 100
		c.FeeRatePct = &pct
	}
	qty := c.Notional / mid
	entry := Walk(in, qty)
	c.Fits = &entry.Full
	if !entry.Full {
		c.FitsUsd, c.Truncated, c.Reason = entry.Qty*mid, len(in) >= b.Depth, thinIn
		return
	}
	away := math.Abs(entry.Avg - mid)
	c.Entry = &Entry{Avg: entry.Avg, SlippagePct: away / mid * 100, SlippageUsd: away * qty, Levels: entry.Levels}
	if rate <= 0 {
		c.Reason = noFee
		return
	}
	fee := entry.Usd * rate
	c.FeeUsd = &fee
	exit := Walk(out, qty)
	if !exit.Full {
		c.Truncated, c.Reason = len(out) >= b.Depth, thinOut
		return
	}
	fees := fee + exit.Usd*rate
	total := math.Abs(entry.Usd-exit.Usd) + fees
	r := &Round{Usd: total, Pct: total / c.Notional * 100, FeesUsd: fees}
	if c.Side == "sell" { // sold at entry, bought back at an exit that has to be this much lower
		r.BreakEvenPct = (1 - entry.Avg*(1-rate)/(exit.Avg*(1+rate))) * 100
	} else {
		r.BreakEvenPct = (entry.Avg*(1+rate)/(exit.Avg*(1-rate)) - 1) * 100
	}
	if r.Margin = margin(qty, entry.Avg); r.Margin != nil && *r.Margin > 0 {
		share := total / *r.Margin * 100
		r.OfMarginPct = &share
	}
	c.RoundTrip = r
}
