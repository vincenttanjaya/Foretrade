package journal

import (
	"cmp"
	"math"
	"slices"
	"time"
)

// The two kinds of account. No statistic ever mixes them.
const (
	Paper = "paper"
	Real  = "real"
)

// Fill is one execution on any venue, in USD.
type Fill struct {
	// ID is stable and unique within the user's account kind, and URL-safe ([A-Za-z0-9._:-], at most 100): where a
	// venue numbers fills per symbol, put the venue and the symbol in it. A round trip is named after the fill that
	// opened it, so the notes on it hang on this.
	ID           string  `json:"id"`
	Account      string  `json:"account"`      // Paper or Real; the Service sets it from the source
	Symbol       string  `json:"symbol"`       // Foretrade's own where it has one, else the venue's (then: no candles)
	Side         string  `json:"side"`         // buy | sell
	PositionSide string  `json:"positionSide"` // hedge mode: long | short, the position this fill belongs to; "" = one-way
	Qty          float64 `json:"qty"`
	Price        float64 `json:"price"`
	Fee          float64 `json:"fee"` // in USD, > 0 = paid, < 0 = a rebate
	// RealizedPnL is the venue's own figure before fees, 0 on a fill that only opens; nil when it gives none. The
	// journal does its own sums: this only tells a fill that closed a position older than the history at hand.
	RealizedPnL *float64  `json:"-"`
	At          time.Time `json:"at"`
	Source      string    `json:"source"` // who placed it: manual, agent, stop_loss, … ; "" = not known
	// Stop, Target and Leverage are the position's right after this fill; nil = none, or not known.
	Stop       *float64 `json:"stop"`
	Target     *float64 `json:"target"`
	Leverage   *float64 `json:"leverage"`
	StopsKnown bool     `json:"-"` // the source sees stops: a nil Stop means there was none
	StopAuto   bool     `json:"-"` // a trailing stop or a break-even rule put Stop there, not the user
	// Book separates positions that never net against each other: the venue or connection of a real account, the reset
	// that ended a paper one ("" = the account in use). Contract does so within one: the venue's own name where two of
	// its contracts are one Symbol here, or one position entered by hand.
	Book     string `json:"-"`
	Contract string `json:"-"`
	Venue    string `json:"-"`    // what the account is called; "" = Book
	Note     string `json:"note"` // the order's own note, e.g. the agent's reason
	// FeeOther is a fee in a coin that isn't a dollar, as text ("0.002 BNB"): it is not converted, so not in Fee.
	FeeOther  string `json:"feeOther"`
	NoFunding bool   `json:"-"` // the source has no funding payments, so the trade's funding is not known
}

// Funding is one funding payment of a perpetual: Amount < 0 = paid. PositionSide is "" in one-way mode, and in hedge mode
// where the source does not say it (Binance, Bitget).
type Funding struct {
	Symbol, PositionSide, Book, Contract string
	At                                   time.Time
	Amount                               float64
}

// Level is a stop and target set, moved or cleared without a fill: the state after the change.
type Level struct {
	Symbol       string    `json:"-"`
	PositionSide string    `json:"-"`
	Book         string    `json:"-"`
	At           time.Time `json:"at"`
	Stop         *float64  `json:"stop"`
	Target       *float64  `json:"target"`
	Auto         bool      `json:"auto"` // moved by a trailing stop or a break-even rule; a run of these is one Level
}

// Trade is one round trip: a position from flat to flat. Averages cover every scale-in and scale-out.
type Trade struct {
	ID          string `json:"id"` // "p_<fill>" or "r_<fill>": the account kind and the fill that opened it
	Account     string `json:"account"`
	Venue       string `json:"venue"`       // a real account's name
	BeforeReset bool   `json:"beforeReset"` // paper: in an account that was reset since
	Symbol      string `json:"symbol"`
	Side        string `json:"side"` // long | short
	// Status is open | closed | reset (still open when the paper account was reset: no result) | partial (no longer open,
	// but fills are missing, so its result is not known).
	Status     string     `json:"status"`
	OpenedAt   time.Time  `json:"openedAt"`
	ClosedAt   *time.Time `json:"closedAt"`
	HoldSec    int64      `json:"holdSec"` // to now while open
	Qty        float64    `json:"qty"`     // the most it held
	OpenQty    float64    `json:"openQty"`
	Entry      float64    `json:"entry"`
	Exit       *float64   `json:"exit"`
	Notional   float64    `json:"notional"` // the most it held, at cost
	Gross      float64    `json:"gross"`    // before costs
	Fees       float64    `json:"fees"`
	Funding    float64    `json:"funding"` // < 0 = paid
	Pnl        float64    `json:"pnl"`     // gross − fees + funding; while open, of what has been closed
	PnlPct     float64    `json:"pnlPct"`  // of notional, before leverage
	Fills      int        `json:"fills"`
	Adds       int        `json:"adds"`       // later scale-ins (sliceGap)
	Reduces    int        `json:"reduces"`    // scale-outs before the last
	Leverage   *float64   `json:"leverage"`   // the highest set while open
	Stop       *float64   `json:"stop"`       // the first one
	StopFrom   string     `json:"stopFrom"`   // order (with the opening) | later | plan (the note's, written before the close) | ""
	StopsKnown bool       `json:"stopsKnown"` // false: "no stop" can't be told from "not recorded"
	Target     *float64   `json:"target"`
	RiskUsd    *float64   `json:"riskUsd"` // |entry − first stop| × qty
	R          *float64   `json:"r"`       // pnl / riskUsd, closed trades only
	StopMoves  StopMoves  `json:"stopMoves"`
	Source     string     `json:"source"` // of the opening fill
	ExitSource string     `json:"exitSource"`
	Flags      []string   `json:"flags"` // facts worth a look (flags.go)
	Excursion  Excursion  `json:"excursion"`
	Note       *Note      `json:"note"`
	Sure       *Sure      `json:"sure"`      // the chance the user gave it of working (sure.go); null = not said
	SureUntil  *time.Time `json:"sureUntil"` // until when that can be said, changed or taken back; null = not any more

	Partial        bool `json:"partial"`        // part of the position is older than the fills at hand, or fills are missing: its figures are of the known part
	FeesMissing    bool `json:"feesMissing"`    // some fees were in another coin: not in Fees, nor in Pnl
	FundingMissing bool `json:"fundingMissing"` // the source doesn't say what funding cost

	book, contract string
	noteID         string // the id Note was stored under
	unverified     bool   // no closing fill said what it realized, so an older position could not be noticed
	fills          []Fill
	levels         []Level
}

// StopMoves counts changes to the stop while the trade was open. A trailing
// stop's own steps and a break-even move are not in it: no decision was made.
type StopMoves struct {
	Closer  int `json:"closer"`  // less at risk
	Further int `json:"further"` // more at risk
	Removed int `json:"removed"`
}

// sliceGap: increasing fills closer together than this are slices of one order, not a scale-in.
const sliceGap = time.Minute

// position is a round trip being built.
type position struct {
	Trade
	dir, qty, avg   float64 // qty ≥ 0, avg the cost of what is held
	inQty, inUsd    float64
	outQty, outUsd  float64
	lastIn, lastOut time.Time
	outs            int
	stop            *float64
	placed          bool // the first stop has been seen
	told            bool // a closing fill said what it realized
}

// Rebuild turns fills into round trips, in the order they opened. It is pure: the same input gives the same trades.
// skipped counts fills that closed something opened before the first fill at hand; they start no trade. A trade that
// turns out to be only the known part of an older position is marked partial.
// ponytail: only the venue's own realized figure gives an older position away. Where a source has none, a close of more
// than is known here reads as a flip.
func Rebuild(fills []Fill, funding []Funding, levels []Level) (trades []Trade, skipped int) {
	type event struct {
		at      time.Time
		kind    int // what comes first at one instant: funding, then fills, then moved levels
		funding *Funding
		fill    *Fill
		level   *Level
	}
	events := make([]event, 0, len(fills)+len(funding)+len(levels))
	for i := range funding {
		events = append(events, event{at: funding[i].At, funding: &funding[i]})
	}
	for i := range fills {
		events = append(events, event{at: fills[i].At, kind: 1, fill: &fills[i]})
	}
	for i := range levels {
		events = append(events, event{at: levels[i].At, kind: 2, level: &levels[i]})
	}
	slices.SortStableFunc(events, func(a, b event) int { return cmp.Or(a.at.Compare(b.at), cmp.Compare(a.kind, b.kind)) })

	type key struct{ book, contract, side string }
	// The exchange's own name where there is one: what Foretrade calls the contract can change while it is held.
	keyOf := func(book, contract, symbol, side string) key { return key{book, cmp.Or(contract, symbol), side} }
	open := map[key]*position{}
	var all []*position
	for _, e := range events {
		switch {
		case e.funding != nil:
			f := e.funding
			k := keyOf(f.Book, f.Contract, f.Symbol, f.PositionSide)
			p := open[k]
			if p == nil && f.PositionSide == "" { // hedge mode, and an exchange that doesn't say which side it was for
				long, short := open[key{k.book, k.contract, "long"}], open[key{k.book, k.contract, "short"}]
				if long != nil && short != nil { // one sum for both, or one of them: nobody knows whose
					long.FundingMissing, short.FundingMissing = true, true
					continue
				}
				p = cmp.Or(long, short)
			}
			if p != nil {
				p.Funding += f.Amount
			}
		case e.level != nil:
			l := e.level
			if p := open[keyOf(l.Book, "", l.Symbol, l.PositionSide)]; p != nil {
				p.setLevels(l.Stop, l.Target, l.At, l.Auto)
				p.levels = append(p.levels, *l)
			}
		default:
			f := *e.fill
			if !(f.Qty > 0) || !(f.Price > 0) || f.Side != "buy" && f.Side != "sell" {
				continue
			}
			k := keyOf(f.Book, f.Contract, f.Symbol, f.PositionSide)
			dir := 1.0
			if f.Side == "sell" {
				dir = -1
			}
			p, rest := open[k], f.Qty
			if p != nil && p.dir != dir { // it reduces: the part that fits closes, the rest flips
				part := min(rest, p.qty)
				rest -= part
				told := f.RealizedPnL != nil && *f.RealizedPnL != 0
				older := p.older(f, part) || f.PositionSide != "" && rest > dust(f.Qty) && !told
				p.reduce(f, part)
				p.Partial = p.Partial || older
				if p.qty == 0 {
					delete(open, k)
				}
				switch {
				case rest <= dust(f.Qty):
					continue
				case older: // the rest closed what was there before, too
					skipped++
					continue
				case f.PositionSide != "":
					// It realized what part did and no more, so the rest is new: a one-way account that names the side it was on.
					k.side = map[string]string{"long": "short", "short": "long"}[k.side]
				}
				p = nil
			}
			if p == nil {
				hedged := k.side == "long" && dir < 0 || k.side == "short" && dir > 0
				if hedged || rest == f.Qty && f.RealizedPnL != nil && *f.RealizedPnL != 0 {
					skipped++
					continue
				}
				p = &position{dir: dir, Trade: Trade{ID: tradeID(f), Account: f.Account, Symbol: f.Symbol, Side: "long",
					Status: "open", OpenedAt: f.At, Source: f.Source, StopsKnown: f.StopsKnown, book: f.Book, contract: f.Contract}}
				if dir < 0 {
					p.Side = "short"
				}
				open[k] = p
				all = append(all, p)
			}
			p.increase(f, rest)
		}
	}
	trades = make([]Trade, len(all))
	for i, p := range all {
		trades[i] = p.finish()
	}
	return trades, skipped
}

func tradeID(f Fill) string {
	if f.Account == Real {
		return "r_" + f.ID
	}
	return "p_" + f.ID
}

// dust is a remainder that only rounding left behind; the paper account calls less than 1e-9 units flat too.
func dust(qty float64) float64 { return 1e-9 * max(qty, 1) }

// older reports that f closed qty from another entry than the fills at hand give: some of the position was there before
// them. The venue's own figure is rounded, and it may average a little differently.
func (p *position) older(f Fill, qty float64) bool {
	if f.RealizedPnL == nil {
		return false
	}
	p.told = true
	off := math.Abs(*f.RealizedPnL - p.dir*(f.Price-p.avg)*qty)
	return *f.RealizedPnL != 0 && off > .005*p.avg*qty+.01
}

func (p *position) increase(f Fill, qty float64) {
	p.avg = (p.qty*p.avg + qty*f.Price) / (p.qty + qty)
	p.qty += qty
	p.inQty += qty
	p.inUsd += qty * f.Price
	p.Qty = max(p.Qty, p.qty)
	p.Notional = max(p.Notional, p.qty*p.avg)
	if p.Fills > 0 && f.At.Sub(p.lastIn) > sliceGap {
		p.Adds++
	}
	p.lastIn = f.At
	p.charge(f, qty)
	if f.StopsKnown || f.Stop != nil {
		p.setLevels(f.Stop, f.Target, f.At, f.StopAuto)
	}
}

func (p *position) reduce(f Fill, qty float64) {
	p.Gross += p.dir * (f.Price - p.avg) * qty
	p.outQty += qty
	p.outUsd += qty * f.Price
	if p.qty -= qty; p.qty <= dust(p.Qty) {
		p.qty = 0
	}
	if p.outs == 0 || f.At.Sub(p.lastOut) > sliceGap {
		p.outs++
	}
	p.lastOut = f.At
	p.ExitSource = f.Source
	p.charge(f, qty)
	if p.qty == 0 {
		p.Status, p.ClosedAt = "closed", new(f.At)
	} else if f.StopsKnown || f.Stop != nil {
		p.setLevels(f.Stop, f.Target, f.At, f.StopAuto)
	}
}

// charge books f's costs, only the share of qty when f flips a position.
func (p *position) charge(f Fill, qty float64) {
	p.Fees += f.Fee * qty / f.Qty
	p.FeesMissing = p.FeesMissing || f.FeeOther != ""
	p.FundingMissing = p.FundingMissing || f.NoFunding
	p.Fills++
	f.Fee, f.Qty = f.Fee*qty/f.Qty, qty
	p.fills = append(p.fills, f)
	if f.Leverage != nil && (p.Leverage == nil || *f.Leverage > *p.Leverage) {
		p.Leverage = f.Leverage
	}
}

func (p *position) setLevels(stop, target *float64, at time.Time, auto bool) {
	switch {
	case stop != nil && !p.placed:
		p.placed, p.Stop, p.StopFrom = true, stop, "order"
		if at.Sub(p.OpenedAt) > sliceGap {
			p.StopFrom = "later"
		}
	case stop == nil && p.stop != nil:
		p.StopMoves.Removed++
	case stop != nil && p.stop != nil && *stop != *p.stop:
		switch {
		case p.dir*(*stop-*p.stop) < 0:
			p.StopMoves.Further++
		case !auto:
			p.StopMoves.Closer++
		}
	}
	p.stop = stop
	if p.Target == nil {
		p.Target = target
	}
}

func (p *position) finish() Trade {
	t := p.Trade
	t.OpenQty = p.qty
	t.Entry = p.inUsd / p.inQty
	if p.outQty > 0 {
		t.Exit = new(p.outUsd / p.outQty)
	}
	t.Reduces = p.outs
	if t.Status == "closed" {
		t.Reduces--
		t.HoldSec = int64(t.ClosedAt.Sub(t.OpenedAt) / time.Second)
	}
	t.unverified = !p.told
	if t.Partial && t.Status == "closed" {
		t.Status = "partial"
	}
	t.Pnl = t.Gross - t.Fees + t.Funding
	if t.Notional > 0 {
		t.PnlPct = t.Pnl / t.Notional * 100
	}
	t.Flags = []string{}
	t.setRisk(t.Stop)
	return t
}

// setRisk works out the first risk and R from stop, when it sits on the losing side of the entry.
func (t *Trade) setRisk(stop *float64) {
	t.RiskUsd, t.R = nil, nil
	if stop == nil || t.sign()*(t.Entry-*stop) <= 0 {
		return
	}
	risk := math.Abs(t.Entry-*stop) * t.Qty
	t.RiskUsd = &risk
	if t.Status == "closed" && risk > 0 {
		t.R = new(t.Pnl / risk)
	}
}

func (t *Trade) sign() float64 {
	if t.Side == "short" {
		return -1
	}
	return 1
}
