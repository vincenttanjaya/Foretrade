package paper

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/vincenttanjaya/Foretrade/api/internal/httpx"
	"github.com/vincenttanjaya/Foretrade/api/internal/market"
)

// Exits are what hangs on a position beside its stop and its whole-position
// target (contract "Exits and staged entries"): scale-out targets, the move of
// the stop to break-even after the first one, and a trailing stop. They are
// stored in the position's own row. A target is a share of the position, never
// a quantity, so a position that grows or shrinks resizes them by itself, and
// one that closes takes them along. Whatever moves the stop moves
// position.StopLoss: there is one stop, and every reader sees where it is.
const (
	maxTargets   = 4
	maxTrailPct  = 50.0
	minTrailPct  = 0.1
	maxTrailATR  = 10.0
	minTrailATR  = 0.1
	maxArmPct    = 500.0
	shareSlack   = 0.1 // percent: three targets of 33.3% are the whole position
	trailATRBars = "1d"
	minClose     = 1 // USD, a part closed by hand; a target's share is never refused for its size
)

// ExitPlan is the exits an order or an edit asks for.
type ExitPlan struct {
	Targets   []ExitTarget `json:"targets,omitempty"`   // up to 4; shares add up to 100 at most, what is left stays open
	BreakEven bool         `json:"breakEven,omitempty"` // move the stop to break-even after the first target
	Trail     *TrailPlan   `json:"trail,omitempty"`
}

// ExitTarget takes SharePct of the position off at Price, or at R times the
// distance from the average entry to the stop.
type ExitTarget struct {
	Price    float64 `json:"price,omitempty"`
	R        float64 `json:"r,omitempty"`
	SharePct float64 `json:"sharePct"`
}

// TrailPlan is a trailing stop: Pct percent, or ATR times the 14-bar average
// true range of Interval, from the best price since it armed.
type TrailPlan struct {
	Pct      float64 `json:"pct,omitempty"`
	ATR      float64 `json:"atr,omitempty"`
	Interval string  `json:"interval,omitempty"` // 1h, 4h or 1d (the default)
	ArmPct   float64 `json:"armPct,omitempty"`   // starts once the price is this % past the average entry; 0 = at once
	Distance float64 `json:"distance,omitempty"` // in USD, measured by the server when the plan is set; a client's is ignored
}

func (p *ExitPlan) empty() bool {
	return p == nil || len(p.Targets) == 0 && !p.BreakEven && p.Trail == nil
}

// exits is positions.exits.
type exits struct {
	Targets     []target `json:"targets,omitempty"` // nearest first
	BreakEven   bool     `json:"breakEven,omitempty"`
	BreakEvenAt *float64 `json:"breakEvenAt,omitempty"` // where the stop was moved to
	Trail       *trail   `json:"trail,omitempty"`
}

type target struct {
	Price float64     `json:"price"`
	Share float64     `json:"share"` // percent of the position the ladder was set on
	Fill  *targetFill `json:"fill,omitempty"`
}

type targetFill struct {
	At       time.Time `json:"at"`
	Qty      float64   `json:"qty"`
	Price    float64   `json:"price"`
	Realized float64   `json:"realized"`
}

type trail struct {
	TrailPlan
	Best *float64 `json:"best,omitempty"` // the best mark since it armed; nil = not armed yet
}

// level is the trail's stop under (over, for a short) its best price; ok is false until it arms.
func (t *trail) level(dir float64) (stop float64, ok bool) {
	if t == nil || t.Best == nil {
		return 0, false
	}
	if t.Pct > 0 {
		return *t.Best * (1 - dir*t.Pct/100), true
	}
	return *t.Best - dir*t.Distance, true
}

// armPrice is where the trail starts, on a position from avg.
func (t *trail) armPrice(avg, dir float64) float64 { return avg * (1 + dir*t.ArmPct/100) }

// left is the share of the original position no target has taken yet.
func (x *exits) left() float64 {
	left := 100.0
	for _, t := range x.Targets {
		if t.Fill != nil {
			left -= t.Share
		}
	}
	return left
}

// targetQty is what target i takes off a position of size now; all = everything that is left.
func (x *exits) targetQty(size float64, i int) (qty float64, all bool) {
	left := x.left()
	if share := x.Targets[i].Share; share < left-shareSlack {
		return size * share / left, false
	}
	return size, true
}

// clone is a deep enough copy for a snapshot to change: fills and prices are never edited in place.
func (x *exits) clone() *exits {
	if x == nil {
		return nil
	}
	c := *x
	c.Targets = slices.Clone(x.Targets)
	if x.Trail != nil {
		t := *x.Trail
		c.Trail = &t
	}
	return &c
}

// breakEven is the mark at which closing a position from avg nets zero: the
// entry fee, the exit fee and the slippage of the closing fill are paid.
// ponytail: funding is not in it; a position held for days at high leverage pays more than this covers.
func breakEven(avg, dir, feeRate float64) float64 {
	if dir > 0 {
		return avg * (1 + feeRate) / ((1 - Slippage) * (1 - feeRate))
	}
	return avg * (1 - feeRate) / ((1 + Slippage) * (1 + feeRate))
}

// advance applies what a mark does to the stop without a trade: the break-even
// move that is due, and arming and ratcheting the trail. The stop only ever
// tightens; one looser than an armed trail (an order that brought its own) goes
// back to the trail's level even when the price has passed it, so the next check
// closes there. It reports whether anything changed.
func (p *position) advance(mark, feeRate float64) bool {
	if p.Exits == nil || p.Qty == 0 {
		return false
	}
	x, dir, changed := p.Exits.clone(), sign(p.Qty), false
	tighten := func(level float64) {
		if level > 0 && (p.StopLoss == nil || dir*(level-*p.StopLoss) > 0) {
			p.StopLoss, changed = &level, true
		}
	}
	if x.BreakEven && x.BreakEvenAt == nil && x.left() < 100 {
		// A first target below break-even (the average moved since) waits for a price past it.
		if even := breakEven(p.AvgPrice, dir, feeRate); dir*(mark-even) > 0 {
			tighten(even)
			x.BreakEvenAt, changed = &even, true
		}
	}
	if t := x.Trail; t != nil {
		if t.Best == nil && (t.ArmPct <= 0 || dir*(mark-t.armPrice(p.AvgPrice, dir)) >= 0) || t.Best != nil && dir*(mark-*t.Best) > 0 {
			t.Best, changed = &mark, true
		}
		if level, ok := t.level(dir); ok {
			tighten(level)
		}
	}
	if changed {
		p.Exits = x
	}
	return changed
}

// planTarget is the price the position aims at: its target, or the average of
// the open scale-out targets, each by its share; nil without either.
func (p *position) planTarget() *float64 {
	if p.TakeProfit != nil || p.Exits == nil {
		return p.TakeProfit
	}
	sum, share := 0.0, 0.0
	for _, t := range p.Exits.Targets {
		if t.Fill == nil {
			sum, share = sum+t.Price*t.Share, share+t.Share
		}
	}
	if share == 0 {
		return nil
	}
	return new(sum / share)
}

// PlanTarget is planTarget of a position as shown.
func (p Position) PlanTarget() *float64 {
	held := position{TakeProfit: p.TakeProfit}
	if p.Exits != nil {
		held.Exits = &exits{}
		for _, t := range p.Exits.Targets {
			x := target{Price: t.Price, Share: t.SharePct}
			if t.FilledAt != nil {
				x.Fill = &targetFill{}
			}
			held.Exits.Targets = append(held.Exits.Targets, x)
		}
	}
	return held.planTarget()
}

// trailLevel is where an armed trail holds the stop.
func (p *position) trailLevel() (float64, bool) {
	if p.Exits == nil {
		return 0, false
	}
	return p.Exits.Trail.level(sign(p.Qty))
}

// stopKind says what put the stop where it is: trail, break_even or fixed; "" with no stop.
func (p *position) stopKind() string {
	switch x := p.Exits; {
	case p.StopLoss == nil:
		return ""
	case x == nil:
		return "fixed"
	default:
		if level, ok := p.trailLevel(); ok && level == *p.StopLoss {
			return "trail"
		}
		if x.BreakEvenAt != nil && *x.BreakEvenAt == *p.StopLoss {
			return "break_even"
		}
		return "fixed"
	}
}

// The notes of the trades the watcher makes, so a journal can tell them apart. A
// target's is "Target 2 of 3" (TargetNote) with source take_profit.
const (
	NoteStop      = "Stop loss triggered"
	NoteTrail     = "Trailing stop triggered"
	NoteBreakEven = "Break-even stop triggered"
	NoteTarget    = "Take profit triggered" // the one target that closes the whole position
)

func TargetNote(n, of int) string { return fmt.Sprintf("Target %d of %d", n, of) }

// exitOrder is the order a mark calls for, the stop first; due is false when it touches nothing.
func (p *position) exitOrder(symbol string, mark float64) (o order, due bool) {
	o = order{symbol: symbol, closeAll: true, source: triggered(p.Qty, mark, p.StopLoss, p.TakeProfit)}
	switch o.source {
	case "stop_loss":
		o.note = map[string]string{"trail": NoteTrail, "break_even": NoteBreakEven, "fixed": NoteStop}[p.stopKind()]
		return o, true
	case "take_profit":
		o.note = NoteTarget
		return o, true
	}
	if p.Exits == nil {
		return o, false
	}
	for i, t := range p.Exits.Targets {
		if t.Fill != nil || sign(p.Qty)*(mark-t.Price) < 0 {
			continue
		}
		o.source, o.note, o.target = "take_profit", TargetNote(i+1, len(p.Exits.Targets)), i+1
		o.closeQty, o.closeAll = p.Exits.targetQty(math.Abs(p.Qty), i)
		return o, true
	}
	return o, false
}

// measure checks a plan's trail and sets its distance: the one thing in a plan that needs a market call.
// ponytail: the ATR is read once, when the plan is set. A trail that widens with volatility would need a read per check.
func (e *Engine) measure(ctx context.Context, symbol string, plan *ExitPlan) error {
	if plan == nil || plan.Trail == nil {
		return nil
	}
	t := *plan.Trail
	plan.Trail, t.Distance = &t, 0
	switch {
	case (t.Pct != 0) == (t.ATR != 0):
		return invalid("Give the trailing stop either pct or atr.")
	case t.Pct != 0 && !(t.Pct >= minTrailPct && t.Pct <= maxTrailPct):
		return invalid("The trailing stop must be %g%% to %g%% from the best price.", minTrailPct, maxTrailPct)
	case t.ATR != 0 && !(t.ATR >= minTrailATR && t.ATR <= maxTrailATR):
		return invalid("The trailing stop must be %g to %g times the ATR.", minTrailATR, maxTrailATR)
	case !(t.ArmPct >= 0 && t.ArmPct <= maxArmPct):
		return invalid("The profit that starts the trailing stop must be 0%% to %g%%.", maxArmPct)
	case t.Pct != 0:
		t.Interval = ""
		return nil
	}
	if t.Interval == "" {
		t.Interval = trailATRBars
	}
	if !slices.Contains([]string{"1h", "4h", "1d"}, t.Interval) {
		return invalid("The ATR's interval must be 1h, 4h or 1d.")
	}
	a, err := e.market.Analyze(ctx, symbol, t.Interval)
	if err != nil {
		return err
	}
	if !(a.Atr14 > 0) || !finite(a.Atr14) {
		return invalid("%s has too little price history to measure its ATR on %s bars. Use a percentage instead.", symbol, t.Interval)
	}
	t.Distance = a.Atr14 * t.ATR
	return nil
}

// resolve is the plan as the exits of pos, checked against the price they are
// set at; prev are the ones it replaces. A trail set again with the same terms
// goes on as it was, with the best price it has seen and its measured distance.
// A new one must have been measured.
func (p *ExitPlan) resolve(pos position, price float64, prev *exits) (*exits, error) {
	if p.empty() {
		return nil, nil
	}
	dir := sign(pos.Qty)
	side, past := "long", "above"
	if dir < 0 {
		side, past = "short", "below"
	}
	x := &exits{BreakEven: p.BreakEven}
	total := 0.0
	for _, t := range p.Targets {
		switch {
		case (t.Price != 0) == (t.R != 0):
			return nil, invalid("Give each target either a price or a multiple of the risk (r).")
		case !(t.SharePct > 0 && t.SharePct <= 100):
			return nil, invalid("Each target's share must be more than 0%% and at most 100%%.")
		case t.R != 0:
			if !(t.R > 0 && t.R <= 100) {
				return nil, invalid("A target's R multiple must be more than 0 and at most 100.")
			}
			if pos.StopLoss == nil || dir*(pos.AvgPrice-*pos.StopLoss) <= 0 {
				return nil, invalid("A target in R needs a stop on the losing side of your entry (%s): R is the distance between them.", Money(pos.AvgPrice))
			}
			t.Price = pos.AvgPrice + t.R*(pos.AvgPrice-*pos.StopLoss)
		}
		if !(t.Price > 0) || !finite(t.Price) {
			return nil, invalid("Each target needs a positive price.")
		}
		if dir*(t.Price-price) <= 0 {
			return nil, invalid("For a %s, every target must be %s the price (%s).", side, past, Money(price))
		}
		total += t.SharePct
		x.Targets = append(x.Targets, target{Price: t.Price, Share: t.SharePct})
	}
	switch {
	case len(x.Targets) > maxTargets:
		return nil, invalid("A position takes at most %d targets.", maxTargets)
	case total > 100+shareSlack:
		return nil, invalid("The targets add up to %.4g%% of the position; they can't pass 100%%.", total)
	case p.BreakEven && len(x.Targets) == 0:
		return nil, invalid("Moving the stop to break-even needs a first target.")
	}
	slices.SortStableFunc(x.Targets, func(a, b target) int { return cmp.Compare(dir*a.Price, dir*b.Price) })
	for i := 1; i < len(x.Targets); i++ {
		if x.Targets[i].Price == x.Targets[i-1].Price {
			return nil, invalid("Two targets are at %s. Give each its own price.", Money(x.Targets[i].Price))
		}
	}
	if p.Trail != nil {
		t := *p.Trail
		if t.Pct <= 0 && !(t.Distance > 0) {
			return nil, invalid("The trailing stop's distance was not measured.")
		}
		if t.ATR > 0 && t.Distance >= price {
			return nil, invalid("%g × ATR is more than the price itself. Use a smaller multiple.", t.ATR)
		}
		x.Trail = &trail{TrailPlan: t}
		if prev != nil && prev.Trail != nil {
			was := prev.Trail.TrailPlan
			if was.Distance = t.Distance; was == t {
				x.Trail = prev.Trail
			}
		}
	}
	return x, nil
}

// checkBreakEven refuses a break-even move that could not happen at the first target.
func (x *exits) checkBreakEven(avg, dir, feeRate float64) error {
	if x == nil || !x.BreakEven {
		return nil
	}
	if even := breakEven(avg, dir, feeRate); dir*(x.Targets[0].Price-even) <= 0 {
		return invalid("Target 1 (%s) is not past your break-even (%s with fees), so the stop can't move there after it.", Money(x.Targets[0].Price), Money(even))
	}
	return nil
}

// PlanEntry checks the exits of an order that is to fill later, at about
// entry, and returns them ready to store: prices in place of R multiples, and
// the trail measured, so the fill makes no market call.
func (e *Engine) PlanEntry(ctx context.Context, userID, symbol, side string, entry float64, stop *float64, plan *ExitPlan) (*ExitPlan, error) {
	if plan.empty() {
		return nil, nil
	}
	mode, err := e.Mode(ctx, userID)
	if err != nil {
		return nil, err
	}
	p, dir := *plan, 1.0
	if side == "sell" {
		dir = -1
	}
	if err := e.measure(ctx, symbol, &p); err != nil {
		return nil, err
	}
	x, err := p.resolve(position{Qty: dir, AvgPrice: entry, StopLoss: stop}, entry, nil)
	if err != nil {
		return nil, err
	}
	if err := x.checkBreakEven(entry, dir, account{Mode: mode}.feeRateOn(symbol)); err != nil {
		return nil, err
	}
	return x.plan(), nil
}

// PositionExits is Position.exits: the ladder with what each step takes off now.
type PositionExits struct {
	Targets   []TargetState   `json:"targets"` // nearest first
	BreakEven *BreakEvenState `json:"breakEven"`
	Trail     *TrailState     `json:"trail"`
	StopKind  string          `json:"stopKind"` // what set stopLoss: "fixed", "trail", "break_even"; "" with none
}

type TargetState struct {
	N         int        `json:"n"`
	Price     float64    `json:"price"` // the target; fillPrice is what a filled one got
	SharePct  float64    `json:"sharePct"`
	Qty       float64    `json:"qty"` // taken off, or that it would take off now
	Pnl       float64    `json:"pnl"` // realized, or estimated at Price; net of the closing fee and slippage
	FilledAt  *time.Time `json:"filledAt"`
	FillPrice *float64   `json:"fillPrice"`
}

type BreakEvenState struct {
	Price float64 `json:"price"` // where the stop goes, or went; fees and slippage included
	Done  bool    `json:"done"`
}

type TrailState struct {
	Pct      float64  `json:"pct"`      // 0 for an ATR trail
	ATR      float64  `json:"atr"`      // the multiple; 0 for a percentage
	Interval string   `json:"interval"` // the ATR's bars
	Distance float64  `json:"distance"` // from the best price, in USD
	ArmPct   float64  `json:"armPct"`
	ArmPrice *float64 `json:"armPrice"` // null once it is armed
	Best     *float64 `json:"best"`     // the best price since it armed
	Armed    bool     `json:"armed"`
}

func (p *position) exitsView(feeRate float64) *PositionExits {
	x, dir := p.Exits, sign(p.Qty)
	if x == nil {
		return nil
	}
	v := &PositionExits{Targets: []TargetState{}, StopKind: p.stopKind()}
	for i, t := range x.Targets {
		s := TargetState{N: i + 1, Price: t.Price, SharePct: t.Share}
		if f := t.Fill; f != nil {
			s.Qty, s.Pnl, s.FilledAt, s.FillPrice = f.Qty, f.Realized, &f.At, &f.Price
		} else {
			s.Qty, _ = x.targetQty(math.Abs(p.Qty), i)
			s.Pnl = BookAt(p.Qty, p.AvgPrice, -dir*s.Qty, FillPrice(t.Price, dir < 0), feeRate).Realized
		}
		v.Targets = append(v.Targets, s)
	}
	if x.BreakEven {
		v.BreakEven = &BreakEvenState{Price: breakEven(p.AvgPrice, dir, feeRate)}
		if x.BreakEvenAt != nil {
			v.BreakEven = &BreakEvenState{Price: *x.BreakEvenAt, Done: true}
		}
	}
	if t := x.Trail; t != nil {
		s := TrailState{Pct: t.Pct, ATR: t.ATR, Interval: t.Interval, Distance: t.Distance, ArmPct: t.ArmPct, Best: t.Best, Armed: t.Best != nil}
		from := t.armPrice(p.AvgPrice, dir)
		if t.Best != nil {
			from = *t.Best
		} else {
			s.ArmPrice = &from
		}
		if t.Pct > 0 {
			s.Distance = from * t.Pct / 100
		}
		v.Trail = &s
	}
	return v
}

// LevelAt is a level to set in an ExitRequest; nil clears it. The zero Level keeps the position's own.
func LevelAt(price *float64) Level { return Level{set: true, v: price} }

// ExitRequest replaces the exits of an open position (PUT /api/portfolio/positions/{symbol}/exits).
type ExitRequest struct {
	ExitPlan
	StopLoss   Level      `json:"stopLoss"`   // absent keeps it, null clears it
	TakeProfit Level      `json:"takeProfit"` // the target that closes whatever is left
	ExpectQty  *float64   `json:"expectQty"`  // the signed quantity they were made for: ErrPositionChanged when it is another now
	Expect     *SeenExits `json:"expect"`     // the exits they were to replace: ErrLevelsChanged when the user has set others since
	DryRun     bool       `json:"dryRun"`     // return the portfolio as it would be and store nothing
}

// otherSize reports that a position is not the size (signed) a change was drafted for; nil = not checked.
func otherSize(qty float64, want *float64) bool {
	return want != nil && math.Abs(qty-*want) > 1e-6*math.Abs(qty)
}

// SeenExits is what hung on a position when a change was drafted.
type SeenExits struct {
	levels
	Exits *PositionExits `json:"exits"`
}

// still reports that a position carries the exits seen, but for what moves by
// itself: where a trail or a break-even move has put the stop, the best price,
// and figures that follow the size.
func (seen SeenExits) still(p Position) bool {
	was, now := seen.Exits, p.Exits
	moves := now != nil && (now.StopKind == "trail" || now.StopKind == "break_even")
	if !moves && !sameLevel(seen.StopLoss, p.StopLoss) || !sameLevel(seen.TakeProfit, p.TakeProfit) {
		return false
	}
	if was == nil || now == nil {
		return was == nil && now == nil
	}
	if (was.BreakEven == nil) != (now.BreakEven == nil) || (was.Trail == nil) != (now.Trail == nil) {
		return false
	}
	if a, b := was.Trail, now.Trail; a != nil && (a.Pct != b.Pct || a.ATR != b.ATR || a.Interval != b.Interval || a.ArmPct != b.ArmPct) {
		return false
	}
	return slices.EqualFunc(was.Targets, now.Targets, func(a, b TargetState) bool {
		return a.Price == b.Price && a.SharePct == b.SharePct && (a.FilledAt == nil) == (b.FilledAt == nil)
	})
}

// SetExits replaces everything that hangs on userID's position in symbol, or
// with DryRun only shows what that would give. An empty plan clears it. The
// stop then stands where the plan puts it: an armed trail never leaves it
// looser than its own level.
func (e *Engine) SetExits(ctx context.Context, userID, symbol string, req ExitRequest) (Portfolio, error) {
	info, ok := market.Lookup(symbol)
	if !ok {
		return Portfolio{}, invalid("unknown symbol %q", symbol)
	}
	plan := req.ExitPlan
	if err := e.measure(ctx, info.Symbol, &plan); err != nil {
		return Portfolio{}, err
	}
	return e.editPosition(ctx, userID, info.Symbol, !req.DryRun, func(pos *position, mark float64, halted bool, acct account) error {
		if otherSize(pos.Qty, req.ExpectQty) {
			return ErrPositionChanged
		}
		if seen := req.Expect; seen != nil && !seen.still(Position{StopLoss: pos.StopLoss, TakeProfit: pos.TakeProfit, Exits: pos.exitsView(acct.feeRateOn(symbol))}) {
			return ErrLevelsChanged
		}
		if err := CheckProtection(pos.Qty, mark, req.StopLoss.v, req.TakeProfit.v); err != nil {
			return err
		}
		if req.StopLoss.set {
			pos.StopLoss = req.StopLoss.v
		}
		if req.TakeProfit.set {
			pos.TakeProfit = req.TakeProfit.v
		}
		x, err := plan.resolve(*pos, mark, pos.Exits)
		if err != nil {
			return err
		}
		if err := x.checkBreakEven(pos.AvgPrice, sign(pos.Qty), acct.feeRateOn(symbol)); err != nil {
			return err
		}
		if pos.Exits = x; !halted {
			pos.advance(mark, acct.feeRateOn(symbol))
		}
		return nil
	})
}

// editPosition changes the levels of an open position under the account lock,
// against the live mark, and stores them unless it is a dry run.
func (e *Engine) editPosition(ctx context.Context, userID, symbol string, store bool,
	edit func(pos *position, mark float64, halted bool, acct account) error) (Portfolio, error) {
	marks, halted, err := e.marks(ctx)
	if err != nil {
		return Portfolio{}, err
	}
	tx, err := e.db.Begin(ctx)
	if err != nil {
		return Portfolio{}, err
	}
	defer tx.Rollback(ctx)
	acct, positions, err := load(ctx, tx, userID, true)
	if err != nil {
		return Portfolio{}, err
	}
	pos, ok := positions[symbol]
	if !ok {
		return Portfolio{}, ErrNoPosition
	}
	mark, quoted := marks[symbol]
	if !quoted { // Binance stopped quoting the pair: levels can't be checked against 0
		return Portfolio{}, fmt.Errorf("%w: no live price for %s", market.ErrUpstream, symbol)
	}
	was := pos
	if err := edit(&pos, mark, halted[symbol], acct); err != nil {
		return Portfolio{}, err
	}
	if store && e.Guard != nil && widens(was, pos.StopLoss) { // however the stop is moved: by hand, or by an edit of the exits
		if _, err := e.Guard.Check(ctx, tx, Growth{UserID: userID, Before: buildPortfolio(acct, positions, marks, halted), Symbol: symbol,
			Source: "manual", StopMove: true, Price: mark, StopLoss: pos.StopLoss}); err != nil {
			return Portfolio{}, err
		}
	}
	positions[symbol] = pos
	if !store {
		return buildPortfolio(acct, positions, marks, halted), nil
	}
	if err := storeLevels(ctx, tx, userID, symbol, was, pos, false, &acct); err != nil {
		return Portfolio{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return Portfolio{}, err
	}
	return buildPortfolio(acct, positions, marks, halted), nil
}

// storeLevels saves a position's stop, target and exits, and counts the change. auto = the watcher moved the stop.
func storeLevels(ctx context.Context, tx pgx.Tx, userID, symbol string, was, pos position, auto bool, acct *account) error {
	if _, err := tx.Exec(ctx, `update positions set stop_loss = $3, take_profit = $4, exits = $5, updated_at = now()
		where user_id = $1 and symbol = $2`, userID, symbol, pos.StopLoss, pos.TakeProfit, pos.Exits); err != nil {
		return err
	}
	if err := recordLevels(ctx, tx, userID, symbol, was, pos, auto); err != nil {
		return err
	}
	acct.Revision++
	_, err := tx.Exec(ctx, "update accounts set revision = revision + 1, updated_at = now() where user_id = $1", userID)
	return err
}

// recordLevels notes a stop or target moved without a fill, so the trading
// journal can tell a moved stop from the one the trade began with. A trail
// tightens on many checks in a row: such a run since the last fill or the last
// move by hand is one row, holding where it got to.
func recordLevels(ctx context.Context, tx pgx.Tx, userID, symbol string, was, pos position, auto bool) error {
	target := pos.planTarget()
	if sameLevel(was.StopLoss, pos.StopLoss) && sameLevel(was.planTarget(), target) {
		return nil
	}
	if auto {
		tag, err := tx.Exec(ctx, `update position_levels l set stop_loss = $3, take_profit = $4, at = clock_timestamp()
			where l.auto and l.id = (select id from position_levels where user_id = $1 and symbol = $2 order by at desc, id desc limit 1)
				and l.at > (select created_at from trades where user_id = $1 and symbol = $2 order by created_at desc limit 1)`,
			userID, symbol, pos.StopLoss, target)
		if err != nil || tag.RowsAffected() > 0 {
			return err
		}
	}
	_, err := tx.Exec(ctx, "insert into position_levels (user_id, symbol, stop_loss, take_profit, auto) values ($1, $2, $3, $4, $5)",
		userID, symbol, pos.StopLoss, target, auto)
	return err
}

// Exits is userID's open position in symbol with everything that hangs on it (ErrNoPosition when there is none).
func (e *Engine) Exits(ctx context.Context, userID, symbol string) (Position, error) {
	info, ok := market.Lookup(symbol)
	if !ok {
		return Position{}, invalid("unknown symbol %q", symbol)
	}
	p, err := e.Portfolio(ctx, userID)
	if err != nil {
		return Position{}, err
	}
	for _, pos := range p.Positions {
		if pos.Symbol == info.Symbol {
			return pos, nil
		}
	}
	return Position{}, ErrNoPosition
}

// checkStops does what the marks call for on every position with something
// hanging on it: closes at the stop, takes the targets off, moves the stop.
func (e *Engine) checkStops(ctx context.Context) error {
	type armed struct {
		userID, symbol, mode string
		position
	}
	rows, err := e.db.Query(ctx, `select p.user_id::text, p.symbol, coalesce(a.mode, $1), p.qty, p.avg_price, p.stop_loss, p.take_profit, p.exits
		from positions p left join accounts a on a.user_id = p.user_id
		where p.stop_loss is not null or p.take_profit is not null or p.exits is not null`, ModeStandard)
	if err != nil {
		return err
	}
	list, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (armed, error) {
		var a armed
		return a, r.Scan(&a.userID, &a.symbol, &a.mode, &a.Qty, &a.AvgPrice, &a.StopLoss, &a.TakeProfit, &a.Exits)
	})
	if err != nil || len(list) == 0 {
		return err // nothing armed: no market call
	}
	marks, halted, err := e.marks(ctx)
	if err != nil {
		return err
	}
	for _, a := range list {
		mark, ok := marks[a.symbol]
		if !ok { // no quote: a missing mark is not a price of 0
			continue
		}
		if _, due := a.exitOrder(a.symbol, mark); !due && (halted[a.symbol] || !a.advance(mark, account{Mode: a.mode}.feeRateOn(a.symbol))) {
			continue
		}
		var paused *HaltedError // a stale quote feed fills nothing: the exits wait for a fresh quote
		if err := e.workExits(ctx, a.userID, a.symbol); err != nil && !errors.As(err, &paused) {
			slog.Error("paper watcher", "user", a.userID, "symbol", a.symbol, "err", err)
		}
	}
	return nil
}

// workExits applies one mark to one position in one transaction, from the row
// it finds under the account lock, so two servers, a manual close or a crash
// in between can't take a target twice. A price that jumped over several
// targets fills each of them. A halted pair trades its exits at its last price,
// as any reducing order does, but that price moves no stop.
func (e *Engine) workExits(ctx context.Context, userID, symbol string) error {
	marks, halted, err := e.marks(ctx, symbol)
	if err != nil {
		return err
	}
	mark, quoted := marks[symbol]
	if !quoted {
		return nil
	}
	return pgx.BeginFunc(ctx, e.db, func(tx pgx.Tx) error {
		acct, positions, err := load(ctx, tx, userID, true)
		if err != nil {
			return err
		}
		for {
			pos, held := positions[symbol]
			if !held {
				return nil
			}
			o, due := pos.exitOrder(symbol, mark)
			if !due {
				was := pos
				if halted[symbol] || !pos.advance(mark, acct.feeRateOn(symbol)) {
					return nil
				}
				return storeLevels(ctx, tx, userID, symbol, was, pos, true, &acct)
			}
			if _, err := fillOrder(ctx, tx, userID, o, &acct, positions, marks, halted); err != nil {
				return err
			}
		}
	})
}

// cancelSteps cancels what is left of a staged entry (alerts.group_kind) once
// the position it was building ended, in the transaction that ended it: a step
// that filled later would open a position nobody is watching. One none of whose
// steps has filled yet stays. symbol "" is every symbol.
func cancelSteps(ctx context.Context, tx pgx.Tx, userID, symbol string) error {
	_, err := tx.Exec(ctx, `update alerts a set status = 'cancelled', error = 'The position these steps were building was closed.'
		where a.user_id = $1 and ($2 = '' or a.symbol = $2) and a.status = 'active' and a.group_kind = 'staged'
			and (exists (select 1 from alerts f where f.group_id = a.group_id and f.status = 'fired')
				or not exists (select 1 from alerts f where f.group_id = a.group_id and f.group_step = 1))`, userID, symbol)
	return err
}

// CloseRequest takes a position off at market: Pct of it, or Qty of it, or all of it with neither.
type CloseRequest struct {
	Symbol     string   `json:"symbol"`
	Pct        *float64 `json:"pct"`
	Qty        *float64 `json:"qty"`        // reduce-only: more than the position holds closes it, and never opens the other side
	ProposalID *string  `json:"proposalId"` // a client's own id: the same one sent again is ErrProposalFilled
	ExpectQty  *float64 `json:"expectQty"`  // the signed quantity it was drafted for: ErrPositionChanged when it is another now
}

// ClosePart closes part of a position, or all of it. The size is taken from the
// position under the account lock.
func (e *Engine) ClosePart(ctx context.Context, userID string, req CloseRequest) (Trade, Portfolio, error) {
	info, ok := market.Lookup(req.Symbol)
	o := order{symbol: info.Symbol, source: "manual", proposalID: req.ProposalID, expectQty: req.ExpectQty}
	switch {
	case !ok:
		return Trade{}, Portfolio{}, invalid("unknown symbol %q", req.Symbol)
	case req.Pct != nil && req.Qty != nil:
		return Trade{}, Portfolio{}, invalid("Give pct or qty, not both.")
	case req.Pct != nil && !(*req.Pct > 0 && *req.Pct <= 100):
		return Trade{}, Portfolio{}, invalid("pct must be more than 0 and at most 100.")
	case req.Qty != nil && !(*req.Qty > 0):
		return Trade{}, Portfolio{}, invalid("qty must be positive")
	case req.Qty != nil:
		o.closeQty, o.note = *req.Qty, "Partial close"
	case req.Pct != nil && *req.Pct < 100:
		o.closePct, o.note = *req.Pct, strings.TrimSpace(fmt.Sprintf("Closed %.4g%%", *req.Pct))
	default:
		o.closeAll = true
	}
	if err := checkProposal(req.ProposalID); err != nil {
		return Trade{}, Portfolio{}, err
	}
	trades, p, err := e.execute(ctx, userID, o)
	if err != nil {
		return Trade{}, Portfolio{}, err
	}
	return trades[0], p, nil
}

// handleExits is PUT /api/portfolio/positions/{symbol}/exits.
func (e *Engine) handleExits(w http.ResponseWriter, r *http.Request) {
	var req ExitRequest
	if err := httpx.Decode(w, r, &req); err != nil {
		httpx.Error(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	p, err := e.SetExits(r.Context(), httpx.UserID(r.Context()), r.PathValue("symbol"), req)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"portfolio": p})
}
