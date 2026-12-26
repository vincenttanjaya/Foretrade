package strategy

import (
	"github.com/vincenttanjaya/Foretrade/api/internal/market"
	"github.com/vincenttanjaya/Foretrade/api/internal/paper"
)

// The rules of one bar, shared by the backtester and by practice on past
// charts (internal/practice): a position ends the same way in both.

// AdverseExit is what bar c does to a position of side (+1 long, -1 short)
// before anything good can happen to it. A bar's order of prices is unknown,
// so the worst is assumed: its stop or its liquidation (0 = none) is reached
// before a target. A price the bar opened beyond fills at the open. ok is
// false when neither was reached.
func AdverseExit(side int, c market.Candle, stop, liquidation float64) (px float64, liquidated, ok bool) {
	d, worst := float64(side), c.L
	if side < 0 {
		worst = c.H
	}
	beyond := func(level float64) float64 { // the fill at level
		if d*(c.O-level) < 0 {
			return c.O
		}
		return level
	}
	if q := liquidation; q > 0 && d*(worst-q) <= 0 && (stop == 0 || d*(q-stop) >= 0 || d*(c.O-q) <= 0) {
		// Reached before the stop, or the bar opened beyond both.
		return beyond(q), true, true
	}
	if stop > 0 && d*(worst-stop) <= 0 {
		return beyond(stop), false, true
	}
	return 0, false, false
}

// TargetExit is the fill of a target (0 = none) in bar c, at the open when it
// opened beyond it. Only for a position that AdverseExit left open.
func TargetExit(side int, c market.Candle, target float64) (px float64, ok bool) {
	switch {
	case target > 0 && side > 0 && c.H >= target:
		return max(c.O, target), true
	case target > 0 && side < 0 && c.L <= target:
		return min(c.O, target), true
	}
	return 0, false
}

// OrderValue is the largest order that posts margin more at a leverage
// setting on top of a position worth held, on an account of equity. The fee
// and the slippage come out of the same equity, so an order that posts all of
// it is a little smaller. The venue takes no position past its last tier.
func OrderValue(t paper.PerpMargin, leverage int, equity, held, margin, slip float64) float64 {
	value := min(t.Carries(t.Initial(held, leverage)+margin, leverage), t.Tiers[len(t.Tiers)-1].UpTo) - held
	fits := func(v float64) bool { return t.Initial(held+v, leverage)+v*(t.FeeRate+slip) <= equity }
	if fits(value) {
		return max(value, 0)
	}
	lo, hi := 0.0, value
	for range 50 {
		if mid := (lo + hi) / 2; fits(mid) {
			lo = mid
		} else {
			hi = mid
		}
	}
	return lo
}
