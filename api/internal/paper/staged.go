package paper

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"math"
	"strconv"

	"github.com/jackc/pgx/v5"

	"github.com/vincenttanjaya/Foretrade/api/internal/market"
)

const (
	minSteps = 2
	maxSteps = 10
)

// StagedPlan builds one position in several orders at better and better prices:
// a long from From down to To, a short up to it.
type StagedPlan struct {
	Symbol     string    `json:"symbol"`
	Side       string    `json:"side"`      // buy builds a long, sell a short
	From       float64   `json:"from"`      // the first step; with Now it fills at market instead and From is ignored
	To         float64   `json:"to"`        // the last one
	Steps      int       `json:"steps"`     // 2..10, evenly spaced
	Notional   float64   `json:"notional"`  // USD, all steps together
	Weighting  string    `json:"weighting"` // "equal" (default), or "rising": 1, 2, 3 … parts, so the better prices buy more
	Now        bool      `json:"now"`       // the first step is a market order placed at once
	Leverage   *int      `json:"leverage"`
	StopLoss   *float64  `json:"stopLoss"` // of the whole position, beyond the last step
	TakeProfit *float64  `json:"takeProfit"`
	Exits      *ExitPlan `json:"exits"` // targets in R count from the average entry after the last step
}

// StagedStep is one order and the position after it.
type StagedStep struct {
	N        int     `json:"n"`
	Price    float64 `json:"price"`
	Notional float64 `json:"notional"`
	Now      bool    `json:"now"`
	// ok | no_margin (it would be refused) | liquidated (the account is gone before this price). The figures below are
	// the position's after the step, any part of it already held included; after a refused step they don't change, and
	// they are 0 once liquidated.
	Status           string   `json:"status"`
	Qty              float64  `json:"qty"` // signed
	AvgPrice         float64  `json:"avgPrice"`
	Value            float64  `json:"value"`            // |qty| × the step's price
	Margin           *float64 `json:"margin"`           // the position's initial margin; null under standard rules
	MarginRatioPct   *float64 `json:"marginRatioPct"`   // the account's; liquidated at 100
	LiquidationPrice *float64 `json:"liquidationPrice"` // null: no price of this symbol alone, or standard rules
}

// StagedPreview is what a StagedPlan would do to the account. Nothing is placed.
type StagedPreview struct {
	Symbol  string       `json:"symbol"`
	Side    string       `json:"side"`
	Mark    float64      `json:"mark"`
	Steps   []StagedStep `json:"steps"`
	StopPnl *float64     `json:"stopPnl"` // what the whole position would make at StopLoss after the last step that fills, fees of the steps included
	// StopPnlPct is StopPnl in percent of the account's equity now.
	StopPnlPct *float64 `json:"stopPnlPct"`
	Warnings   []string `json:"warnings"` // plain sentences for the user
	// Exits are the plan's, resolved: what each step carries.
	Exits *ExitPlan `json:"exits"`
}

// prices are the steps' prices: evenly spaced, six significant digits, the ends as given.
func (p StagedPlan) prices(first float64) []float64 {
	out := make([]float64, p.Steps)
	for i := range out {
		x := first + (p.To-first)*float64(i)/float64(p.Steps-1)
		out[i], _ = strconv.ParseFloat(strconv.FormatFloat(x, 'g', 6, 64), 64)
	}
	out[0], out[p.Steps-1] = first, p.To
	return out
}

// sizes are the steps' notionals in whole cents, adding up to Notional.
func (p StagedPlan) sizes() []float64 {
	out, left := make([]float64, p.Steps), math.Round(p.Notional*100)
	parts := p.Steps
	if p.Weighting == "rising" {
		parts = p.Steps * (p.Steps + 1) / 2
	}
	for i := range out {
		part := 1
		if p.Weighting == "rising" {
			part = i + 1
		}
		cents := left
		if i < p.Steps-1 {
			cents = math.Floor(math.Round(p.Notional*100) * float64(part) / float64(parts))
		}
		out[i], left = cents/100, left-cents
	}
	return out
}

// PreviewSteps works a staged entry out on userID's account as it stands: the
// position, margin and liquidation price after every step, by the arithmetic
// the fills themselves use. It holds every other position at its mark now and
// leaves out funding, other resting orders, and exits that fire on the way.
func (e *Engine) PreviewSteps(ctx context.Context, userID string, p StagedPlan) (StagedPreview, error) {
	info, ok := market.Lookup(p.Symbol)
	dir, better := 1.0, "below"
	if p.Side == "sell" {
		dir, better = -1, "above"
	}
	switch {
	case !ok:
		return StagedPreview{}, invalid("unknown symbol %q", p.Symbol)
	case p.Side != "buy" && p.Side != "sell":
		return StagedPreview{}, invalid("side must be buy or sell")
	case p.Steps < minSteps || p.Steps > maxSteps:
		return StagedPreview{}, invalid("Use %d to %d steps.", minSteps, maxSteps)
	case p.Weighting != "" && p.Weighting != "equal" && p.Weighting != "rising":
		return StagedPreview{}, invalid("weighting must be equal or rising.")
	case !(p.To > 0) || !finite(p.To) || !p.Now && (!(p.From > 0) || !finite(p.From)):
		return StagedPreview{}, invalid("Give the first and the last price.")
	case !finite(p.Notional) || !(p.Notional > 0):
		return StagedPreview{}, invalid("Give the total size in USD.")
	}
	marks, _, err := e.marks(ctx, info.Symbol)
	if err != nil {
		return StagedPreview{}, err
	}
	mark, quoted := marks[info.Symbol]
	if !quoted {
		return StagedPreview{}, fmt.Errorf("%w: no live price for %s", market.ErrUpstream, info.Symbol)
	}
	first := p.From
	if p.Now {
		first = mark
	} else if dir*(mark-first) <= 0 {
		return StagedPreview{}, invalid("The first step must be %s the price (%s). To start now, place the first step at market.", better, Money(mark))
	}
	if dir*(first-p.To) <= 0 {
		return StagedPreview{}, invalid("The last step must be %s the first (%s).", better, Money(first))
	}
	sizes := p.sizes()
	if sizes[0] < 10 {
		return StagedPreview{}, invalid("Each step must be at least $10. Use fewer steps or a larger size.")
	}
	if p.StopLoss != nil && !(*p.StopLoss > 0 && dir*(p.To-*p.StopLoss) > 0) {
		return StagedPreview{}, invalid("The stop must be %s the last step (%s), or it would close the position before the steps are done.", better, Money(p.To))
	}
	if err := CheckProtection(dir, first, nil, p.TakeProfit); err != nil {
		return StagedPreview{}, err
	}

	var acct account
	var positions map[string]position
	if err := pgx.BeginTxFunc(ctx, e.db, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) (err error) {
		acct, positions, err = loadAccount(ctx, tx, userID, "")
		return err
	}); err != nil {
		return StagedPreview{}, err
	}
	if q := positions[info.Symbol].Qty; q*dir < 0 {
		return StagedPreview{}, invalid("You hold %s the other way. These steps would close it instead of building a position; close it first.", info.Symbol)
	}
	out := StagedPreview{Symbol: info.Symbol, Side: p.Side, Mark: mark, Steps: []StagedStep{}, Warnings: []string{}}
	warn := func(format string, args ...any) { out.Warnings = append(out.Warnings, fmt.Sprintf(format, args...)) }
	perp, before := acct.Mode == ModePerp, buildPortfolio(acct, positions, marks, nil).Equity
	at := maps.Clone(marks)
	entryFees, lastLiq, gone, refused := 0.0, (*float64)(nil), false, 0
	prices := p.prices(first)
	for i, price := range prices {
		s := StagedStep{N: i + 1, Price: price, Notional: sizes[i], Now: p.Now && i == 0, Status: "ok"}
		at[info.Symbol] = price
		if !gone && breached(acct, positions, at, nil) {
			gone = true
			level := price
			if lastLiq != nil {
				level = *lastLiq
			}
			warn("Your account would be liquidated at about %s, before step %d at %s. Use less leverage, a smaller size or a stop.", Money(level), s.N, Money(price))
		}
		if gone {
			s.Status = "liquidated"
			out.Steps = append(out.Steps, s)
			continue
		}
		l, err := decide(order{symbol: info.Symbol, side: p.Side, notional: sizes[i], leverage: p.Leverage}, acct, positions, at, nil)
		switch {
		case errors.Is(err, ErrInsufficient):
			s.Status = "no_margin"
			refused++
		case err != nil:
			return StagedPreview{}, err
		default:
			l.apply(&acct, positions)
			entryFees += l.fill.Fee
		}
		pos := positions[info.Symbol]
		s.Qty, s.AvgPrice, s.Value = pos.Qty, pos.AvgPrice, math.Abs(pos.Qty)*price
		if perp {
			for _, x := range buildPortfolio(acct, positions, at, nil).Positions {
				if x.Symbol == info.Symbol {
					s.Margin, s.LiquidationPrice = &x.Perp.MarginUsed, x.Perp.LiquidationPrice
				}
			}
			if equity, _, maintenance := margin(acct.Cash, positions, at); equity > 0 {
				s.MarginRatioPct = new(maintenance / equity * 100)
			}
			lastLiq = s.LiquidationPrice
		}
		out.Steps = append(out.Steps, s)
	}
	if refused > 0 {
		warn("%d of %d steps would be refused: the account can't carry them%s.", refused, p.Steps, map[bool]string{true: " on its margin", false: " within 2× its equity"}[perp])
	}
	pos := positions[info.Symbol]
	if stop := p.StopLoss; stop != nil && pos.Qty != 0 && !gone {
		pnl := BookAt(pos.Qty, pos.AvgPrice, -pos.Qty, FillPrice(*stop, dir < 0), acct.feeRateOn(info.Symbol)).Realized - entryFees
		out.StopPnl = &pnl
		if before > 0 {
			out.StopPnlPct = new(pnl / before * 100)
		}
		if lastLiq != nil && dir*(*lastLiq-*stop) >= 0 {
			warn("The stop at %s is past the liquidation price of the full position (about %s), so the account is liquidated first.", Money(*stop), Money(*lastLiq))
		}
	}
	if p.Exits.empty() || pos.Qty == 0 {
		return out, nil
	}
	plan := *p.Exits
	if err := e.measure(ctx, info.Symbol, &plan); err != nil {
		return StagedPreview{}, err
	}
	x, err := plan.resolve(position{Qty: dir, AvgPrice: pos.AvgPrice, StopLoss: p.StopLoss}, first, nil)
	if err != nil {
		return StagedPreview{}, err
	}
	if err := x.checkBreakEven(pos.AvgPrice, dir, acct.feeRateOn(info.Symbol)); err != nil {
		return StagedPreview{}, err
	}
	if t := x.Trail; t != nil && t.ArmPct <= 0 {
		t.Best = &prices[0]
		if level, _ := t.level(dir); dir*(level-prices[1]) >= 0 {
			warn("The trailing stop would sit at %s after the first step and close the position before step 2 at %s. Start it after a profit, or make it wider.", Money(level), Money(prices[1]))
		}
	}
	out.Exits = x.plan()
	return out, nil
}

// plan is x as a request again: prices in place of R multiples, and the trail measured.
func (x *exits) plan() *ExitPlan {
	if x == nil {
		return nil
	}
	p := &ExitPlan{BreakEven: x.BreakEven}
	for _, t := range x.Targets {
		p.Targets = append(p.Targets, ExitTarget{Price: t.Price, SharePct: t.Share})
	}
	if x.Trail != nil {
		p.Trail = new(x.Trail.TrailPlan)
	}
	return p
}
