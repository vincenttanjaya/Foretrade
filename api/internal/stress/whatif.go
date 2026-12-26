package stress

import (
	"context"
	"fmt"
	"math"
	"slices"

	"github.com/vincenttanjaya/Foretrade/api/internal/app"
	"github.com/vincenttanjaya/Foretrade/api/internal/live"
	"github.com/vincenttanjaya/Foretrade/api/internal/market"
	"github.com/vincenttanjaya/Foretrade/api/internal/paper"
)

// Ask is a question about one account: a move of each group, a trade on top, or both.
type Ask struct {
	Book  string             // Book.ID; "" = the paper account
	Moves map[string]float64 // by group, in percent: chips | stocks | coins | other

	Symbol   string // "" = no trade
	Side     string // long (default) | short
	Size     float64
	Leverage int // 0 = the venue's usual one
}

// Trial is the answer.
type Trial struct {
	Book    string   `json:"book"`
	Account string   `json:"account"`
	Before  Compared `json:"before"`
	After   *After   `json:"after"` // with the trade; nil when none was asked for
}

// Compared is an account's Summary and the moves tried on it.
type Compared struct {
	Summary
	LeftOut []string `json:"leftOut"` // positions no past day could be played for
	Shock   *Past    `json:"shock"`   // nil when no move was asked for
}

// After is the account with the trade in it.
type After struct {
	Compared
	Trade Trade `json:"trade"`
}

type Trade struct {
	Symbol   string  `json:"symbol"`
	Side     string  `json:"side"`
	Size     float64 `json:"size"`
	Leverage int     `json:"leverage"`
	Fee      float64 `json:"fee"`
	// Fits: the account's margin covers it. nil when that can't be told.
	Fits *bool `json:"fits"`
}

// The most a slider or a trade may ask for.
const (
	mostDown, mostUp = -90.0, 100.0
	mostSize         = 100e6
)

// WhatIf tries a on one of the user's accounts. Nothing is ordered or stored.
func (s *Service) WhatIf(ctx context.Context, userID string, a Ask) (Trial, error) {
	bad := func(format string, args ...any) (Trial, error) {
		return Trial{}, &app.BadRequest{Msg: fmt.Sprintf(format, args...)}
	}
	for _, x := range a.Moves {
		if !(x >= mostDown && x <= mostUp) {
			return bad("A move must be from %.0f%% to %.0f%%.", mostDown, mostUp)
		}
	}
	if a.Side == "" {
		a.Side = live.Long
	}
	info, known := market.Lookup(a.Symbol)
	switch {
	case a.Symbol == "":
	case !known:
		return bad("Unknown symbol. Use one from the market list.")
	case a.Side != live.Long && a.Side != live.Short:
		return bad("side must be long or short.")
	case !(a.Size >= 1 && a.Size <= mostSize):
		return bad("size must be from $1 to $100,000,000.")
	case a.Leverage < 0 || a.Leverage > 200:
		return bad("leverage must be a whole number from 1 to 200.")
	}
	books, err := s.accounts(ctx, userID)
	if err != nil {
		return Trial{}, err
	}
	i := slices.IndexFunc(books, func(b Book) bool { return b.ID == a.Book || a.Book == "" && b.Account == Paper })
	if i < 0 {
		return Trial{}, app.ErrNotFound
	}
	b := books[i]
	if b.unread != nil {
		return Trial{}, b.unread
	}
	out := Trial{Book: b.ID, Account: b.Account}
	var with Book
	if a.Symbol != "" {
		trade, err := b.trade(info, a)
		if err != nil {
			return Trial{}, err
		}
		with = b.with(info.Symbol, trade, a)
		out.After = &After{Trade: trade}
	}
	if out.Before, err = s.compared(ctx, &b, a.Moves); err != nil {
		return Trial{}, err
	}
	if out.After != nil {
		if out.After.Compared, err = s.compared(ctx, &with, a.Moves); err != nil {
			return Trial{}, err
		}
		out.After.Trade.Fits = with.fits()
	}
	return out, nil
}

func (s *Service) compared(ctx context.Context, b *Book, moves map[string]float64) (Compared, error) {
	if err := s.measure(ctx, b); err != nil {
		return Compared{}, err
	}
	c := Compared{Summary: b.Summary, LeftOut: []string{}}
	for _, p := range b.Positions {
		if p.LeftOut != "" {
			c.LeftOut = append(c.LeftOut, p.Symbol)
		}
	}
	if len(moves) > 0 && len(b.h.legs) > 0 {
		c.Shock = b.shock(moves)
	}
	return c, nil
}

// shock moves every position by its group's move, at once. It needs no history.
func (b *Book) shock(moves map[string]float64) *Past {
	ratio := make([]float64, len(b.h.legs))
	for i, l := range b.h.legs {
		ratio[i] = max(1+moves[b.Positions[i].Group]/100*multiple(l.Symbol), 0)
	}
	p := Past{Kind: kindShock}
	s := b.h.after(ratio)
	b.h.note(&p, s, s, "")
	b.h.close(&p, ratio, nil)
	p.EquityPct = ofEquity(p.Pnl, b.Equity)
	return &p
}

// trade is a on the account's own terms.
func (b *Book) trade(info market.AssetInfo, a Ask) (Trade, error) {
	t := Trade{Symbol: info.Symbol, Side: a.Side, Size: a.Size}
	if !b.Liquidates {
		t.Fee = a.Size * paper.FeeRate
		return t, nil
	}
	terms, ok := paper.TradedMargin(info.Symbol)
	if !ok {
		return t, &app.BadRequest{Msg: info.Symbol + " has no perpetual here, so this account can't hold it."}
	}
	if t.Leverage = a.Leverage; a.Leverage == 0 {
		t.Leverage = min(20, terms.MaxLeverage)
	}
	if b.Account == Paper && t.Leverage > terms.MaxLeverage {
		return t, &app.BadRequest{Msg: fmt.Sprintf("leverage for %s must be a whole number from 1 to %d.", info.Symbol, terms.MaxLeverage)}
	}
	t.Fee = a.Size * terms.FeeRate
	return t, nil
}

// with is the account after the trade, not measured yet.
func (b Book) with(symbol string, t Trade, a Ask) Book {
	value := t.Size
	if t.Side == live.Short {
		value = -value
	}
	out := b
	out.Notes = nil
	out.h.legs, out.Positions = slices.Clone(b.h.legs), slices.Clone(b.Positions)
	paid := func(x *float64) *float64 {
		if x == nil {
			return nil
		}
		return new(*x - t.Fee)
	}
	out.Equity, out.h.equity = paid(b.Equity), paid(b.h.equity)

	own := func(l leg) bool { return l.Symbol == symbol && !l.isolated }
	if i := slices.IndexFunc(out.h.legs, func(l leg) bool { return own(l) && l.value*value > 0 }); i >= 0 {
		l := &out.h.legs[i]
		if l.value += value; a.Leverage > 0 || l.lev == 0 {
			for k := range out.h.legs { // an exchange has one setting for the position, however often it was entered
				if x := &out.h.legs[k]; own(*x) && x.value*value > 0 {
					x.lev = float64(t.Leverage)
				}
			}
		}
		out.resize(i)
		return out.margined()
	}
	// Against what is held it closes that first, entry by entry; what is left of it turns the last one round.
	for i := 0; i < len(out.h.legs) && value != 0; i++ {
		l := &out.h.legs[i]
		if !own(*l) {
			continue
		}
		last := !slices.ContainsFunc(out.h.legs[i+1:], own)
		took := value
		if !last && math.Abs(value) > math.Abs(l.value) {
			took = -l.value
		}
		l.value, value = l.value+took, value-took
		if l.lev == 0 {
			l.lev = float64(t.Leverage)
		}
		if math.Abs(l.value) < 0.01 {
			out.h.legs, out.Positions = slices.Delete(out.h.legs, i, i+1), slices.Delete(out.Positions, i, i+1)
			i--
		} else {
			out.resize(i)
		}
		if last {
			value = 0
		}
	}
	if value == 0 {
		return out.margined()
	}
	l := leg{Symbol: symbol, value: value, lev: float64(t.Leverage)}
	switch {
	case !b.Liquidates:
	case b.Account == Paper:
		l.terms, _ = paper.TradedMargin(symbol)
	default:
		l.terms = paper.PerpHolding{Symbol: symbol, Leverage: l.lev}.Terms(!b.Estimated)
		if b.h.equity == nil { // nothing is known to stand behind it but its own margin
			own := l.terms.Initial(t.Size, t.Leverage)
			if l.terms.MaxLeverage < t.Leverage {
				own = t.Size / float64(t.Leverage)
			}
			l.isolated, l.own = true, &own
		}
	}
	out.add(l, true)
	return out.margined()
}

// resize puts leg i's size and side into its position.
func (b *Book) resize(i int) {
	x := &b.Positions[i]
	x.Value, x.Side = new(math.Abs(b.h.legs[i].value)), live.Long
	if b.h.legs[i].value < 0 {
		x.Side = live.Short
	}
}

// margined is b with its margin terms worked out anew; a paper account's go by the symbol alone.
func (b Book) margined() Book {
	if b.Account == Real {
		b.margins()
	}
	return b
}

// fits reports whether the shared margin covers what every position asks for when it is opened.
func (b *Book) fits() *bool {
	if !b.Liquidates || b.h.equity == nil || slices.ContainsFunc(b.h.legs, func(l leg) bool { return !l.isolated && l.value == 0 }) {
		return nil
	}
	asked := 0.0
	ratio := slices.Repeat([]float64{1}, len(b.h.legs))
	for _, x := range b.h.sides(ratio) {
		switch {
		case x.lev == 0:
			return nil
		case float64(x.terms.MaxLeverage) < x.lev && x.terms.Contract == "": // another exchange's: its table isn't known
			asked += x.value / x.lev
		default:
			asked += x.terms.Initial(x.value, int(math.Round(x.lev)))
		}
	}
	return new(asked <= *b.h.equity)
}
