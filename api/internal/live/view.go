package live

import (
	"cmp"
	"context"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/vincenttanjaya/Foretrade/api/internal/market"
	"github.com/vincenttanjaya/Foretrade/api/internal/paper"
)

// state is one whole read of an account at its venue, as stored.
type state struct {
	At        time.Time `json:"at"` // the venue's clock
	Overview  overview  `json:"overview"`
	Positions []held    `json:"positions"`
	Stops     []exit    `json:"stops"`
}

type overview struct {
	Equity     float64  `json:"equity"`
	FreeMargin *float64 `json:"freeMargin"`
	// MarginRatio is maintenance margin / equity of the cross margin, a fraction.
	MarginRatio *float64 `json:"marginRatio"`
	OneDollar   bool     `json:"oneDollar,omitempty"` // a single dollar coin stands behind every position on cross margin
}

// held is one open position as its source states it. Nil is what it does not say.
type held struct {
	ID          string     `json:"id"`
	VenueSymbol string     `json:"venueSymbol"`
	Symbol      string     `json:"symbol"`
	Side        string     `json:"side"`
	Hedged      bool       `json:"hedged"` // the account can hold both sides of a symbol
	Qty         float64    `json:"qty"`
	Entry       float64    `json:"entry"`
	Mark        *float64   `json:"mark"`
	Leverage    *float64   `json:"leverage"`
	MarginMode  string     `json:"marginMode"`
	Margin      *float64   `json:"margin"`
	Unrealized  *float64   `json:"unrealized"`
	Liquidation *float64   `json:"liquidation"`
	Never       bool       `json:"never,omitempty"` // the exchange says that no price liquidates it
	Funding     *float64   `json:"funding"`         // since it opened, < 0 = paid
	Rate        *float64   `json:"rate"`            // hourly, a fraction
	Fees        *float64   `json:"fees"`
	OpenedAt    *time.Time `json:"openedAt"`
	UpdatedAt   *time.Time `json:"updatedAt"`

	stop, target *float64 // entered by hand
	stopsKnown   bool
	partial      bool
}

// exit is a resting stop or target order.
type exit struct {
	VenueSymbol  string  `json:"venueSymbol"`
	Target       bool    `json:"target"`
	OrderSide    string  `json:"orderSide"`    // buy | sell: a sell closes a long
	PositionSide string  `json:"positionSide"` // the position it is for, "" when not stated
	Price        float64 `json:"price"`        // 0 = the venue has an order here that could not be interpreted
	Qty          float64 `json:"qty"`          // 0 = the whole position
}

func (h held) sign() float64 {
	if h.Side == Short {
		return -1
	}
	return 1
}

// closedBy reports whether order x closes h.
func (h held) closedBy(x exit) bool {
	closing := "sell"
	if h.Side == Short {
		closing = "buy"
	}
	return x.VenueSymbol == h.VenueSymbol && x.OrderSide == closing && (!h.Hedged || x.PositionSide == "" || x.PositionSide == h.Side)
}

func finite(x float64) bool { return !math.IsNaN(x) && !math.IsInf(x, 0) }

// pct is part / whole × 100, nil where that says nothing.
func pct(part, whole float64) *float64 {
	if v := part / whole * 100; whole > 0 && finite(v) {
		return &v
	}
	return nil
}

// position is h with everything that follows from it. equity is the account's, nil when unknown.
func (h held) position(accountID string, equity *float64) Position {
	p := Position{ID: h.ID, AccountID: accountID, Symbol: h.Symbol, VenueSymbol: h.VenueSymbol, Side: h.Side, Qty: h.Qty, Entry: h.Entry, Mark: h.Mark,
		Leverage: h.Leverage, MarginMode: h.MarginMode, Margin: h.Margin, UnrealizedPnl: h.Unrealized, LiquidationPrice: h.Liquidation,
		FundingPaid: h.Funding, Fees: h.Fees, OpenedAt: h.OpenedAt, Partial: h.partial}
	_, p.Known = market.Lookup(h.Symbol)
	if h.Rate != nil {
		p.FundingRatePct = new(*h.Rate * 100)
	}
	if h.Mark == nil {
		return p
	}
	mark := *h.Mark
	notional := h.Qty * mark
	p.Notional = &notional
	if p.UnrealizedPnl == nil {
		p.UnrealizedPnl = new((mark - h.Entry) * h.Qty * h.sign())
	}
	if h.Margin != nil {
		p.UnrealizedPctMargin = pct(*p.UnrealizedPnl, *h.Margin)
	}
	if equity != nil {
		p.UnrealizedPctEquity = pct(*p.UnrealizedPnl, *equity)
	}
	if h.Liquidation != nil {
		p.LiquidationMovePct = pct(*h.Liquidation-mark, mark)
	}
	if h.Rate != nil {
		p.FundingPerDay = new(-h.sign() * notional * *h.Rate * 24)
	}
	return p
}

// level is a part of a position closed at a price.
type level struct{ price, qty float64 }

// exitAt is the stop or target that levels make up, the one the price reaches first in front.
func (p Position) exitAt(levels ...level) *Exit {
	sign, left := 1.0, p.Qty
	if p.Side == Short {
		sign = -1
	}
	x := &Exit{Price: levels[0].price}
	change := 0.0
	for _, l := range levels {
		qty := min(l.qty, left)
		left -= qty
		x.Pnl += (l.price - p.Entry) * qty * sign
		if p.Mark != nil {
			change += (l.price - *p.Mark) * qty * sign
		}
	}
	x.CoversPct = (p.Qty - left) / p.Qty * 100
	if p.Mark != nil {
		x.MovePct, x.Change = pct(x.Price-*p.Mark, *p.Mark), &change
	}
	return x
}

// setStop puts stop on p. One the liquidation comes before never fills:
// below the liquidation price of a long, above that of a short.
func (p *Position) setStop(stop *Exit) {
	if stop == nil {
		return
	}
	p.Stops, p.Stop = "set", stop
	if liq := p.LiquidationPrice; liq != nil {
		stop.PastLiquidation = p.Side == Long && stop.Price <= *liq || p.Side == Short && stop.Price >= *liq
	}
}

// fromVenue fills a from what its venue answered.
func (a *Account) fromVenue(s state) {
	o := s.Overview
	a.Equity, a.FreeMargin = &o.Equity, o.FreeMargin
	cross := false
	estimates := unanswered(o, s.Positions)
	if a.Venue == VenuePopdex {
		estimates = liquidations(o.Equity, s.Positions)
	}
	for i, h := range s.Positions {
		estimated := h.Liquidation == nil && estimates[i].price != nil
		if h.Liquidation == nil {
			h.Liquidation = estimates[i].price
		}
		p := h.position(a.ID, a.Equity)
		if p.LiquidationEstimated = estimated; p.LiquidationMovePct == nil {
			p.LiquidationUnknown = estimates[i].unknown
		}
		p.MarkSource = venueNames[a.Venue]
		p.Stops = "none"
		if slices.ContainsFunc(s.Stops, func(x exit) bool { return x.Price <= 0 && x.VenueSymbol == h.VenueSymbol }) {
			p.Stops = "unknown" // it may be one: never say that there is none
		}
		cross = cross || h.MarginMode != "isolated"
		p.setStop(p.exit(h, s.Stops, false))
		p.Target = p.exit(h, s.Stops, true)
		a.Positions = append(a.Positions, p)
	}
	if o.MarginRatio != nil && cross { // it says nothing about isolated positions
		a.MarginRatioPct = new(*o.MarginRatio * 100)
	}
}

// liquidation is where a position is liquidated by the estimate, or what is missing to tell.
type liquidation struct {
	price   *float64
	unknown string
}

// unanswered says what is known where an exchange other than PopDEX gives no
// liquidation price: its own word, or that a long is worth less than what
// stands behind it, which no margin steps can change. Its steps are not known
// here, and PopDEX's would be another exchange's.
func unanswered(o overview, positions []held) []liquidation {
	out := make([]liquidation, len(positions))
	behind := o.Equity
	for _, h := range positions {
		if h.MarginMode == "isolated" {
			behind -= value(h.Margin) + value(h.Unrealized)
		}
	}
	for i, h := range positions {
		if h.Mark == nil {
			out[i].unknown = UnknownPrice
			continue
		}
		left := math.Inf(-1)
		switch size := h.Qty * *h.Mark; {
		case h.Side != Long:
		case h.MarginMode == "isolated" && h.Margin != nil && h.Unrealized != nil:
			left = *h.Margin + *h.Unrealized - size
		case h.MarginMode == "cross" && o.OneDollar && o.MarginRatio != nil:
			left = behind - size - *o.MarginRatio*behind // what the others need is at most all that is needed now
		}
		if !h.Never && left < 0 {
			out[i].unknown = UnknownExchange
		}
	}
	return out
}

// liquidations estimates them for positions at PopDEX, which answers 0 where it
// has none to give. What is on isolated margin takes no part in the rest.
func liquidations(equity float64, positions []held) []liquidation {
	out := make([]liquidation, len(positions))
	var shared []paper.PerpHolding
	var of []int
	missing := false
	for i, h := range positions {
		if h.Mark == nil {
			out[i].unknown, missing = UnknownPrice, true
			continue
		}
		x := paper.PerpHolding{Symbol: h.VenueSymbol, Qty: h.Qty * h.sign(), Mark: *h.Mark, Leverage: value(h.Leverage)}
		if h.MarginMode != "isolated" {
			shared, of = append(shared, x), append(of, i)
			continue
		}
		margin := value(h.Margin)
		if margin <= 0 && x.Leverage > 0 {
			margin = h.Qty * h.Entry / x.Leverage
		}
		if margin <= 0 {
			out[i].unknown, missing = UnknownLeverage, true
			continue
		}
		own := margin + (*h.Mark-h.Entry)*x.Qty
		equity -= own
		_, price := paper.InForce().EstimateMargin(own, []paper.PerpHolding{x}, true)
		out[i].price = price[0]
	}
	_, prices := paper.InForce().EstimateMargin(equity, shared, true)
	for k, i := range of {
		if out[i].price = prices[k]; missing {
			out[i] = liquidation{unknown: UnknownOthers}
		}
	}
	return out
}

// exit is the stop (or target) the resting orders make up for the position, nil when there is none.
func (p Position) exit(h held, orders []exit, target bool) *Exit {
	var levels []level
	for _, x := range orders {
		if x.Price <= 0 || x.Target != target || !h.closedBy(x) {
			continue
		}
		if x.Qty <= 0 {
			x.Qty = h.Qty
		}
		levels = append(levels, level{x.Price, x.Qty})
	}
	if len(levels) == 0 {
		return nil
	}
	falling := (h.Side == Long) != target // the price reaches a long's stops from above, its targets from below
	slices.SortStableFunc(levels, func(a, b level) int {
		if falling {
			a, b = b, a
		}
		return cmp.Compare(a.price, b.price)
	})
	return p.exitAt(levels...)
}

// sum adds up the positions, sorts them by danger and derives the account's effective leverage.
func (a *Account) sum() {
	pnl, funding, priced, rated := 0.0, 0.0, true, len(a.Positions) > 0
	for _, p := range a.Positions {
		if p.Notional != nil {
			a.Notional += *p.Notional
		}
		if p.UnrealizedPnl != nil {
			pnl += *p.UnrealizedPnl
		} else {
			priced = false
		}
		if p.FundingPerDay != nil {
			funding += *p.FundingPerDay
		} else {
			rated = false
		}
	}
	if priced {
		a.UnrealizedPnl = &pnl
	}
	if rated {
		a.FundingPerDay = &funding
	}
	if a.Equity != nil && *a.Equity > 0 && priced {
		if x := a.Notional / *a.Equity; finite(x) {
			a.EffectiveLeverage = &x
		}
	}
	slices.SortStableFunc(a.Positions, func(x, y Position) int {
		return cmp.Or(compareDanger(x.LiquidationMovePct, y.LiquidationMovePct), cmp.Compare(value(y.Notional), value(x.Notional)))
	})
}

func value(x *float64) float64 {
	if x == nil {
		return 0
	}
	return *x
}

// Against is a signed move of the price, in percent, as how far it can still go
// against a position: 0 or less where it is there already. nil where that says nothing.
func Against(move float64, side string) *float64 {
	if !finite(move) {
		return nil
	}
	if side == Long {
		move = -move
	}
	return &move
}

// compareDanger sorts by the size of the move to liquidation, the smallest first and an unknown one last.
func compareDanger(a, b *float64) int {
	size := func(x *float64) float64 {
		if x == nil {
			return math.Inf(1)
		}
		return math.Abs(*x)
	}
	return cmp.Compare(size(a), size(b))
}

func (a Account) nearest() *float64 {
	if len(a.Positions) == 0 {
		return nil
	}
	return a.Positions[0].LiquidationMovePct
}

// quote is what Foretrade's own market data says about a symbol.
type quote struct {
	mark   *float64
	source string
	old    bool     // it has stopped moving
	rate   *float64 // hourly funding, a fraction
}

// pricer reads each symbol once per snapshot.
type pricer struct {
	market *market.Client
	by     map[string]quote
}

// quote prices a position Foretrade holds no venue connection for: the
// symbol's own mark here, else PopDEX's contract of that name.
func (p *pricer) quote(ctx context.Context, symbol, venueSymbol string) quote {
	if q, ok := p.by[symbol]; ok {
		return q
	}
	var q quote
	if info, ok := market.Lookup(symbol); ok {
		if a, err := p.market.Quote(ctx, info.Symbol); err == nil && a.Price > 0 {
			q.mark, q.source, q.old = &a.Price, info.VenueName(), a.Halted
		}
		if d, err := p.market.Derivatives(ctx, info.Symbol); err == nil && d != nil {
			q.rate = new(d.FundingRatePct / 100)
		}
	} else if mark, rate, ok, err := p.market.PopdexContract(ctx, strings.TrimSuffix(venueSymbol, "USDT")+"USDT"); err == nil && ok {
		q = quote{mark: &mark, source: "PopDEX", rate: &rate}
	}
	p.by[symbol] = q
	return q
}

// estimate fills a from positions the user entered or imported: prices from
// Foretrade's market data, margin and liquidation from PopDEX's published
// tables. With a balance the positions share it (cross margin); without one
// each stands on the margin its leverage implies.
func (a *Account) estimate(ctx context.Context, r row, positions []held, realized float64, prices *pricer) {
	a.Estimated = true
	pnl, priced := 0.0, true
	holdings := make([]paper.PerpHolding, len(positions))
	for i := range positions {
		h := &positions[i]
		q := prices.quote(ctx, h.Symbol, h.VenueSymbol)
		h.Mark, h.Rate = q.mark, q.rate
		if h.Leverage != nil {
			h.Margin = new(h.Qty * h.Entry / *h.Leverage)
		}
		if h.Mark == nil {
			priced = false
			continue
		}
		pnl += (*h.Mark - h.Entry) * h.Qty * h.sign()
		holdings[i] = paper.PerpHolding{Symbol: h.VenueSymbol, Qty: h.Qty * h.sign(), Mark: *h.Mark, Leverage: value(h.Leverage)}
	}
	shared := r.Balance != nil
	if r.Balance != nil {
		a.Balance, a.BalanceAt = new(*r.Balance+realized), r.BalanceAt
		if priced {
			a.Equity = new(*a.Balance + pnl)
		}
	}
	if a.Equity != nil && len(positions) > 0 {
		maintenance, liquidation := paper.EstimateMargin(*a.Equity, holdings)
		if a.MarginRatioPct = pct(maintenance, *a.Equity); a.MarginRatioPct == nil {
			a.MarginRatioPct = new(1000.0) // the equity is gone
		}
		for i := range positions {
			positions[i].Liquidation = liquidation[i]
		}
	}
	for i, h := range positions {
		unknown := ""
		switch {
		case h.Mark == nil:
			unknown = UnknownPrice
		case shared && !priced:
			unknown = UnknownOthers
		case !shared && h.Margin == nil:
			unknown = UnknownLeverage
		}
		if shared {
			h.MarginMode = "cross"
		} else if unknown == "" {
			own := *h.Margin + (*h.Mark-h.Entry)*h.Qty*h.sign()
			_, price := paper.EstimateMargin(own, holdings[i:i+1])
			h.Liquidation, h.MarginMode = price[0], "isolated"
		}
		p := h.position(a.ID, a.Equity)
		p.MarkSource, p.LiquidationEstimated = prices.by[h.Symbol].source, p.LiquidationPrice != nil
		p.LiquidationUnknown, p.Stopped = unknown, prices.by[h.Symbol].old
		p.Stops = "unknown"
		if h.stopsKnown {
			p.Stops = "none"
		}
		if h.stop != nil {
			p.setStop(p.exitAt(level{*h.stop, h.Qty}))
		}
		if h.target != nil {
			p.Target = p.exitAt(level{*h.target, h.Qty})
		}
		a.Positions = append(a.Positions, p)
	}
}
