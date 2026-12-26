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

	i := slices.IndexFunc(out.h.legs, func(l leg) bool { return l.Symbol == symbol && !l.isolated })
	if i >= 0 {
		l := &out.h.legs[i]
		grows := l.value*value > 0
		l.value += value
		if grows && a.Leverage > 0 || l.lev == 0 {
			l.lev = t.Leverage
		}
		if math.Abs(l.value) < 0.01 {
			out.h.legs, out.Positions = slices.Delete(out.h.legs, i, i+1), slices.Delete(out.Positions, i, i+1)
			return out
		}
		out.Positions[i].Value, out.Positions[i].Side = new(math.Abs(l.value)), live.Long
		if l.value < 0 {
			out.Positions[i].Side = live.Short
		}
		return out
	}
	l := leg{Symbol: symbol, value: value, lev: t.Leverage}
	switch {
	case !b.Liquidates:
	case b.Account == Paper:
		l.terms, _ = paper.TradedMargin(symbol)
	default:
		l.terms = paper.PerpHolding{Symbol: symbol, Leverage: float64(t.Leverage)}.Terms()
		if b.h.equity == nil { // nothing is known to stand behind it but its own margin
			own := l.terms.Initial(t.Size, t.Leverage)
			if l.terms.MaxLeverage < t.Leverage {
				own = t.Size / float64(t.Leverage)
			}
			l.isolated, l.own = true, &own
		}
	}
	out.add(l, true)
	return out
}

// fits reports whether the shared margin covers what every position asks for when it is opened.
func (b *Book) fits() *bool {
	if !b.Liquidates || b.h.equity == nil {
		return nil
	}
	asked := 0.0
	for _, l := range b.h.legs {
		switch {
		case l.isolated:
		case l.lev == 0:
			return nil
		case l.terms.MaxLeverage < l.lev: // another exchange's: its table isn't known
			asked += math.Abs(l.value) / float64(l.lev)
		default:
			asked += l.terms.Initial(math.Abs(l.value), l.lev)
		}
	}
	return new(asked <= *b.h.equity)
}
