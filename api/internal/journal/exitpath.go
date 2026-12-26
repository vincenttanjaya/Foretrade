package journal

import (
	"math"
	"time"

	"github.com/vincenttanjaya/Foretrade/api/internal/market"
	"github.com/vincenttanjaya/Foretrade/api/internal/paper"
	"github.com/vincenttanjaya/Foretrade/api/internal/yahoo"
)

// The arithmetic of the exit review (exits.go): a trade's position played
// again over the prices from its entry to the 20th day after its exit, kept
// instead of closed, at another leverage. Pure: bars in, figures out.
//
// "The same position" is what the trade held after its last entry, reached by
// the same fills at the same prices; the exits after that entry are what is
// left out. Its margin is its value at each entry ÷ the leverage, and nothing
// else stands behind it: what a cross account would have added is not known.

// span is one bar with the time it really covers, in unix seconds.
type span struct {
	from, to   int64
	o, h, l, c float64
}

// spansOf are the bars that were complete by now. An exchange's bar covers its
// session, not the hours after the close; a day it has no calendar for is left out.
func spansOf(info market.AssetInfo, bar string, bars []market.Candle, now time.Time) []span {
	size := market.BarSeconds(bar)
	out := make([]span, 0, len(bars))
	for _, b := range bars {
		s := span{b.T, b.T + size, b.O, b.H, b.L, b.C}
		if info.QuoteFeed() {
			zone, ok := market.VenueZone(sessionVenue(info))
			if !ok {
				continue
			}
			date := time.Unix(b.T, 0).In(zone)
			if bar == "1d" { // stamped with the exchange's date at 00:00 UTC
				date = time.Unix(b.T, 0).UTC()
			}
			open, end, ok := market.SessionDay(sessionVenue(info), date.Format(time.DateOnly))
			if !ok {
				continue
			}
			if bar == "1d" {
				s.from, s.to = open.Unix(), end.Unix()
			}
			if s.to = min(s.to, end.Unix()); s.to <= s.from {
				continue
			}
		}
		if s.to <= now.Unix() {
			out = append(out, s)
		}
	}
	return out
}

func sessionVenue(info market.AssetInfo) string {
	if info.Listing == nil {
		return ""
	}
	return info.Listing.SessionVenue
}

// feedGap is the longest an exchange stays shut (Shanghai's spring festival); perpGap is how long a perp's bars may be
// missing. Past it the path has a hole nobody saw the price in.
const (
	feedGap = 12 * 24 * 3600
	perpGap = 6 * 3600
)

func pathGap(info market.AssetInfo, bar string) int64 {
	if info.QuoteFeed() {
		return feedGap
	}
	return max(perpGap, 2*market.BarSeconds(bar))
}

// around are the lowest and highest price known for the moment at: of the bar it lies in, else of the ones just before
// and just after it, as far as they are within gap.
func around(spans []span, at, gap int64) (low, high float64, ok bool) {
	low, high = math.Inf(1), math.Inf(-1)
	take := func(s span) { low, high, ok = min(low, s.l), max(high, s.h), true }
	before := -1
	for i, s := range spans {
		if s.to <= at {
			before = i
			continue
		}
		if s.from <= at {
			return s.l, s.h, true
		}
		if s.from-at <= gap {
			take(s)
		}
		break
	}
	if before >= 0 && at-spans[before].to <= gap {
		take(spans[before])
	}
	return low, high, ok
}

const jumpLimit = 1.15 // from one bar's close to the next one's open: a split may be behind a larger one

// align checks that spans are prices of what the fills traded, and restates them in the fills' own shares after a
// split. reason is why it can't: "candles" (none for the exit), "mismatch" (another price altogether) or "split" (one
// happened while the trade was open, or could not be ruled out); again says it may be known later. covered is false
// when the bars don't reach back to the entry or have a hole: then only the days after the exit can be read.
// A source may show the past in today's shares (Yahoo) or leave the jump in (most perps); both are met here.
func align(spans []span, fills []Fill, gap int64, splits func() ([]yahoo.Split, error)) (out []span, split, covered bool, reason string, again bool) {
	first, last := fills[0].At.Unix(), fills[len(fills)-1].At.Unix()
	if _, _, ok := around(spans, last, gap); !ok {
		return nil, false, false, "candles", false
	}
	_, _, covered = around(spans, first, gap)
	jumps := []int{}
	for i := 1; i < len(spans); i++ {
		covered = covered && spans[i].from-spans[i-1].to <= gap
		if r := spans[i].o / spans[i-1].c; r > jumpLimit || r < 1/jumpLimit {
			jumps = append(jumps, i)
		}
	}
	fits := func(times float64) bool {
		for _, f := range fills {
			if low, high, ok := around(spans, f.At.Unix(), gap); ok && (f.Price > high*times*(1+priceLeeway) || f.Price < low*times*(1-priceLeeway)) {
				return false
			}
		}
		return true
	}
	if ok := fits(1); ok && (len(jumps) == 0 || splits == nil) {
		return spans, false, covered, "", false
	} else if splits == nil {
		return nil, false, false, "mismatch", false
	}
	list, err := splits()
	if err != nil {
		if fits(1) {
			return nil, false, false, "split", true
		}
		return nil, false, false, "mismatch", true
	}
	out = append([]span{}, spans...)
	for _, i := range jumps {
		for _, x := range list {
			r := spans[i].o / spans[i-1].c * x.Ratio
			if days := math.Abs(float64(x.At.Unix()-spans[i].from)) / 86400; days > 4 || math.Abs(r-1) > jumpLimit-1 {
				continue
			}
			for j := i; j < len(out); j++ {
				out[j] = out[j].times(x.Ratio)
			}
			split = true
			break
		}
	}
	spans = out
	if fits(1) {
		return spans, split, covered, "", false
	}
	since, within := 1.0, false
	for _, x := range list {
		if x.At.Unix() > last {
			since *= x.Ratio
		} else if x.At.Unix() > first-86400 {
			within = true
		}
	}
	if since != 1 && fits(since) {
		for i := range spans {
			spans[i] = spans[i].times(since)
		}
		return spans, true, covered, "", false
	}
	if within {
		return nil, false, false, "split", false
	}
	return nil, false, false, "mismatch", false
}

func (s span) times(x float64) span { return span{s.from, s.to, s.o * x, s.h * x, s.l * x, s.c * x} }

// markAt is the bar whose close stands for the price at the moment due: the one ending closest to it, at most half a
// bar away (an exchange's own close: exactly there). -1 when there is none.
func markAt(spans []span, due time.Time, size int64) int {
	best, off := -1, size/2+1
	for i, s := range spans {
		if d := max(s.to-due.Unix(), due.Unix()-s.to); d < off {
			best, off = i, d
		}
	}
	return best
}

// leg is one fill of the replayed position: qty > 0 adds to it, < 0 takes from it.
type leg struct {
	at              int64
	qty, price, fee float64
}

// position held after a trade's last entry, and how it was left.
type stay struct {
	legs     []leg
	qty      float64 // what it held then
	exit     float64 // the average price it was got out at
	exits    int     // orders that took
	turnover float64 // value × seconds while it was open, for the funding it paid
}

// stayOf splits t's fills at its last entry.
func stayOf(t *Trade, fee float64) (s stay) {
	lastIn := 0
	for i, f := range t.fills {
		if (f.Side == "buy") == (t.Side == "long") {
			lastIn = i
		}
	}
	held, left, outAt := 0.0, 0.0, time.Time{}
	for i, f := range t.fills {
		if i > 0 {
			s.turnover += held * t.fills[i-1].Price * f.At.Sub(t.fills[i-1].At).Seconds()
		}
		x := leg{f.At.Unix(), f.Qty, f.Price, f.Fee}
		if f.FeeOther != "" {
			x.fee = f.Qty * f.Price * fee
		}
		if (f.Side == "buy") != (t.Side == "long") {
			x.qty = -f.Qty
		}
		held = max(held+x.qty, 0)
		if i <= lastIn {
			s.legs = append(s.legs, x)
			continue
		}
		s.qty += f.Qty
		left += f.Qty * f.Price
		if s.exits == 0 || f.At.Sub(outAt) > sliceGap {
			s.exits++
		}
		outAt = f.At
	}
	s.exit = left / s.qty
	return s
}

// entryFee is the rate the trade's entries really paid, 0 when none is recorded.
func entryFee(t *Trade) float64 {
	fees, value := 0.0, 0.0
	for _, f := range t.fills {
		if (f.Side == "buy") == (t.Side == "long") && f.FeeOther == "" {
			fees, value = fees+f.Fee, value+f.Qty*f.Price
		}
	}
	if value == 0 {
		return 0
	}
	return max(fees/value, 0)
}

// path is a position and the prices it is played over.
type path struct {
	legs   []leg
	spans  []span
	dir    float64
	terms  paper.PerpMargin
	fee    float64 // of closing
	closed int64   // when the trade really ended
	// Funding as an hourly share of the value, > 0 = paid: what the trade's own came to while it was open, and what is
	// charged after that.
	during, after float64
}

// fate is what became of the position: gone when its margin was used up, at the end of the bar that did it.
type fate struct {
	gone   bool
	at     int64
	pnl    float64 // after fees and funding
	margin float64 // the most that stood behind it
}

// walk plays the position up to the close of spans[last] at a leverage; 0 = none, so nothing can end it. Within a bar
// that holds one of the fills nobody knows what came first: gently the bar's worst price is taken to be before the
// entry, harshly after it. Where the two disagree the answer is not known (play).
func (p *path) walk(leverage float64, harsh bool, last int) (f fate) {
	var qty, cost, margin, paid, done float64
	equity := func(price float64) float64 { return margin + p.dir*(qty*price-cost) - paid }
	gone := func(price float64) bool {
		return leverage > 0 && qty > 0 && equity(price) <= p.terms.Maintenance(qty*price)
	}
	worse := func(a, b float64) float64 {
		if p.dir > 0 {
			return min(a, b)
		}
		return max(a, b)
	}
	lose := func(s span, from float64) fate { // from: a price it already stood at when the bar began
		avg := cost / qty
		if x := p.terms.LiquidationPrice(equity(avg), p.dir*qty, avg); x != nil {
			from = worse(*x, from)
		}
		left := equity(from) - margin - qty*from*(p.fee+p.terms.LiquidationRate)
		return fate{true, s.to, done + max(left, -margin), f.margin}
	}
	next, clock := 0, p.legs[0].at
	fill := func() {
		x := p.legs[next]
		next++
		if x.qty > 0 {
			value := x.qty * x.price
			qty, cost, paid = qty+x.qty, cost+value, paid+x.fee
			if leverage > 0 {
				margin += value / leverage
				f.margin = max(f.margin, margin)
			}
			return
		}
		share := min(-x.qty/qty, 1)
		done += p.dir*(x.price*qty-cost)*share - x.fee - paid*share
		qty, cost, margin, paid = qty*(1-share), cost*(1-share), margin*(1-share), paid*(1-share)
	}
	for i := range p.spans[:last+1] {
		s := p.spans[i]
		for next < len(p.legs) && p.legs[next].at < s.from { // filled while no bar ran
			fill()
		}
		if hours := float64(s.to-max(clock, p.legs[0].at)) / 3600; hours > 0 && qty > 0 {
			rate := p.after
			if s.from < p.closed {
				rate = p.during
			}
			paid += rate * hours * qty * s.c
		}
		clock = s.to
		worst := s.l
		if p.dir < 0 {
			worst = s.h
		}
		if next == len(p.legs) || p.legs[next].at >= s.to { // nothing filled in it: all of the bar is its own
			if gone(worst) {
				return lose(s, s.o)
			}
			continue
		}
		if harsh && gone(worst) {
			return lose(s, s.o)
		}
		for next < len(p.legs) && p.legs[next].at < s.to {
			at := p.legs[next].price
			if fill(); gone(at) || harsh && gone(worst) {
				return lose(s, at)
			}
		}
		if gone(s.c) {
			return lose(s, s.c)
		}
	}
	price := p.spans[last].c
	f.at = p.spans[last].to
	f.pnl = done + p.dir*(qty*price-cost) - paid - qty*price*p.fee
	return f
}

// play is walk's answer where both readings agree: survived, liquidated, or unclear when the bars are too coarse to tell.
func (p *path) play(leverage float64, last int) (string, fate) {
	f := p.walk(leverage, false, last)
	switch {
	case f.gone:
		return "liquidated", f
	case p.walk(leverage, true, last).gone:
		return "unclear", f
	}
	return "survived", f
}
