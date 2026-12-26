package hold

import "math"

// ticket is a way to put a position on, in units of the start day's close (a
// price of 0.9 is 10% below it), so the same one can be tried on every past start.
type ticket struct {
	side  float64
	money float64 // everything behind the position: the most it can lose
	steps []step  // the first is filled at the start
	stop  float64 // 0 = none
}

// step buys (or sells short) usd worth once the price gets to at.
type step struct{ at, usd float64 }

func (t ticket) notional() (sum float64) {
	for _, x := range t.steps {
		sum += x.usd
	}
	return sum
}

type fate int

const (
	held fate = iota
	stopped
	liquidated
)

// result is what a ticket came to on one past start.
type result struct {
	fate   fate
	pnl    float64 // after fees and funding, never below −money
	filled int     // steps
}

// run plays the ticket over the bars after start day i up to end. Within a day
// the price goes from the open to its worst, and what lies on the way fills in
// that order; an open beyond a level fills at the open.
// ponytail: a day's best price is not used, so a stop or a step is judged on the worst first; hourly bars would order them.
func (s *series) run(i, end int, t ticket, drag float64, terms Terms) result {
	entry := s.c[i]
	qty, spent, paid := t.steps[0].usd, t.steps[0].usd, t.steps[0].usd*terms.FeeRate // qty in units worth 1 at the start
	next := 1
	equity := func(p float64) float64 { return t.money + t.side*(qty*p-spent) - paid }
	gone := func(p float64) bool { return equity(p) <= terms.Maintenance(qty*p) }
	worse := func(a, b float64) float64 { // the one further against the position
		if t.side > 0 {
			return min(a, b)
		}
		return max(a, b)
	}
	exit := func(f fate, p float64, extra float64) result {
		pnl := equity(p) - t.money - qty*p*(terms.FeeRate+extra)
		return result{f, max(pnl, -t.money), next}
	}
	liquidate := func(from float64) result { // from: where the price was before it fell on
		if p := terms.LiquidationPrice(equity(1), t.side*qty, 1); p != nil {
			from = worse(*p, from)
		}
		return exit(liquidated, from, terms.LiquidationRate)
	}
	if gone(1) {
		return liquidate(1)
	}
	for j := i + 1; j <= end; j++ {
		paid += drag * 24 * float64(s.day[j]-s.day[j-1]) * qty * s.c[j-1] / entry
		open, worst := s.o[j]/entry, s.worst(j, t.side)/entry
		now := open
		reached := func(level float64) bool { return level > 0 && (worst-level)*t.side <= 0 }
		for {
			stop, more := reached(t.stop), next < len(t.steps) && reached(t.steps[next].at)
			if !stop && !more {
				break
			}
			var at float64
			isStop := stop && (!more || (t.stop-t.steps[next].at)*t.side >= 0)
			if isStop {
				at = worse(t.stop, open)
			} else {
				at = worse(t.steps[next].at, open)
			}
			if gone(at) {
				return liquidate(now)
			}
			if isStop {
				return exit(stopped, at, 0)
			}
			usd := t.steps[next].usd
			qty, spent, paid = qty+usd/at, spent+usd, paid+usd*terms.FeeRate
			next++
			now = at
		}
		if gone(worst) {
			return liquidate(now)
		}
	}
	return exit(held, s.c[end]/entry, 0)
}

// liquidationAt is the price, in units of the start's close, that liquidates
// the ticket with its first n steps filled at their levels and days of funding
// at drag paid; 0 when none does.
func (t ticket) liquidationAt(n int, days, drag float64, terms Terms) float64 {
	qty, spent, paid := 0.0, 0.0, 0.0
	for _, x := range t.steps[:n] {
		qty, spent, paid = qty+x.usd/x.at, spent+x.usd, paid+x.usd*(terms.FeeRate+drag*24*days)
	}
	p := terms.LiquidationPrice(t.money+t.side*(qty-spent)-paid, t.side*qty, 1)
	if p == nil || math.IsNaN(*p) {
		return 0
	}
	return *p
}

// at is what the ticket has made with its first n steps filled and the price
// at p after days of funding at rate (signed: income counts), closing fee included.
func (t ticket) at(p float64, n int, days, rate float64, terms Terms) float64 {
	pnl := 0.0
	for _, x := range t.steps[:n] {
		qty := x.usd / x.at
		pnl += t.side*(qty*p-x.usd) - x.usd*(terms.FeeRate+t.side*rate*24*days) - qty*p*terms.FeeRate
	}
	return max(pnl, -t.money)
}
