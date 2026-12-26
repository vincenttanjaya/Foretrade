package journal

import (
	"slices"
	"time"
)

// Facts about one trade, each checkable on its page. Not verdicts: a quick
// re-entry can be right.
const (
	flagAfterLoss   = "after_loss"   // opened within reentryWindow of a losing close
	flagNoStop      = "no_stop"      // never had a stop, in an account whose stops are recorded
	flagStopFurther = "stop_further" // the stop was moved away from the price
	flagStopRemoved = "stop_removed"
	flagGaveBack    = "gave_back" // lost after being up at least as much as it lost
	flagOversized   = "oversized" // at least twice the median size of the trades before it
	flagLiquidated  = "liquidated"
)

const (
	reentryWindow = 30 * time.Minute
	oversizeOf    = 20 // earlier trades the usual size is read from
	oversizeMin   = 5  // with fewer, there is no usual size yet
)

// previous is the last trade closed when t opened, among trades (in opening order, t at i): the result the user had
// just seen. nil when there is none, or it was in another book (another venue, or before a reset).
func previous(trades []Trade, i int) *Trade {
	t := &trades[i]
	var last *Trade
	for j := range trades[:i] {
		p := &trades[j]
		if p.Status == "closed" && p.book == t.book && !p.ClosedAt.After(t.OpenedAt) && (last == nil || !p.ClosedAt.Before(*last.ClosedAt)) {
			last = p
		}
	}
	return last
}

// byHand reports a trade whose moment the user chose: not one an autopilot, an alert, a copy plan or a basket opened.
func byHand(t *Trade) bool {
	switch sourceGroup(t) {
	case "hand", "ai", "exchange":
		return true
	}
	return false
}

// flag fills the trades' flags; trades is one account kind's whole history as it opened.
func flag(trades []Trade) {
	for i := range trades {
		t := &trades[i]
		add := func(name string, on bool) {
			if on {
				t.Flags = append(t.Flags, name)
			}
		}
		add(flagLiquidated, t.ExitSource == "liquidation")
		if byHand(t) {
			p := previous(trades, i)
			add(flagAfterLoss, p != nil && p.Pnl < 0 && t.OpenedAt.Sub(*p.ClosedAt) <= reentryWindow)
			add(flagOversized, oversized(trades, i))
		}
		add(flagNoStop, noStop(t))
		add(flagStopFurther, t.StopMoves.Further > 0)
		add(flagStopRemoved, t.StopMoves.Removed > 0)
		add(flagGaveBack, gaveBack(t))
	}
}

func noStop(t *Trade) bool { return t.StopsKnown && (t.Stop == nil || t.StopFrom == "plan") }

// gaveBack: a losing trade whose best moment was a gain of at least its loss, costs left out.
func gaveBack(t *Trade) bool {
	x := t.Excursion
	if t.Status != "closed" || t.Pnl >= 0 || x.BestPct == nil || t.Exit == nil {
		return false
	}
	lost := -t.sign() * (*t.Exit - t.Entry) / t.Entry * 100
	return lost > 0 && *x.BestPct >= lost
}

func oversized(trades []Trade, i int) bool {
	var sizes []float64
	for j := i - 1; j >= 0 && len(sizes) < oversizeOf; j-- {
		if byHand(&trades[j]) && !trades[j].Partial {
			sizes = append(sizes, trades[j].Notional)
		}
	}
	return len(sizes) >= oversizeMin && trades[i].Notional >= 2*median(sizes)
}

// median of xs; 0 when empty. xs is left as it was.
func median(xs []float64) float64 {
	if len(xs) == 0 {
		return 0
	}
	s := slices.Sorted(slices.Values(xs))
	if n := len(s); n%2 == 0 {
		return (s[n/2-1] + s[n/2]) / 2
	}
	return s[len(s)/2]
}

// sourceGroup is who chose the trade, from its opening fill's source.
func sourceGroup(t *Trade) string {
	switch t.Source {
	case "manual":
		return "hand"
	case "copilot", "agent":
		return "ai"
	case "autopilot", "alert", "portfolio", "copy":
		return t.Source
	}
	return "exchange" // an order on a real account, or one whose sender is not known
}
