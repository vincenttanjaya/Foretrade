package calendar

import (
	"cmp"
	"math"
	"slices"
	"time"

	"github.com/vincenttanjaya/Foretrade/api/internal/market"
)

const mostMoves = 8

// closing is one trading day's close.
type closing struct {
	Day string
	C   float64
}

// after is the index of the first close later than day, onOrAfter of the first from it on.
func onOrAfter(c []closing, day string) int {
	i, _ := slices.BinarySearchFunc(c, day, func(x closing, d string) int { return cmp.Compare(x.Day, d) })
	return i
}

// reportMove is the close-to-close move that carried a report: on its day when
// it came before the open, on the next when after the close, and over both days
// when the hour isn't known.
func reportMove(c []closing, d dated) (pct float64, over int, ok bool) {
	i := onOrAfter(c, d.Day) // the report's trading day
	from, to := i-1, i
	if i < len(c) && c[i].Day != d.Day { // a weekend or holiday: the next session is the first to react
		return change(c, from, to, 1)
	}
	switch d.Session {
	case After:
		from, to = i, i+1
	case "":
		return change(c, i-1, i+1, 2)
	}
	return change(c, from, to, 1)
}

func change(c []closing, from, to, over int) (float64, int, bool) {
	if from < 0 || to >= len(c) || c[from].C <= 0 || daysBetween(c[from].Day, c[to].Day) > 14 { // a hole in the prices
		return 0, 0, false
	}
	return (c[to].C/c[from].C - 1) * 100, over, true
}

// releaseMove is the S&P 500's move on the first New York session to close after at.
func releaseMove(c []closing, at time.Time) (float64, bool) {
	local := at.In(newYork)
	day := local.Format(time.DateOnly)
	if _, end, ok := market.SessionDay(market.NYSE, day); ok && !at.Before(end) || !ok && local.Hour() >= 16 {
		day = addDays(day, 1)
	}
	i := onOrAfter(c, day)
	pct, _, ok := change(c, i-1, i, 1)
	return pct, ok
}

// summary is what the last moves come to; nil without any.
func summary(of string, past []Move, over int) *Moves {
	if len(past) == 0 {
		return nil
	}
	past = past[max(0, len(past)-mostMoves):]
	m := &Moves{Of: of, N: len(past), Over: over, Past: make([]Move, len(past))}
	sizes := make([]float64, len(past))
	for i, x := range past {
		m.Past[i] = Move{x.Day, round2(x.Pct)}
		sizes[i] = math.Abs(x.Pct)
		if m.LargestDay == "" || sizes[i] > math.Abs(m.LargestPct) {
			m.LargestPct, m.LargestDay = x.Pct, x.Day
		}
	}
	slices.Sort(sizes)
	n := len(sizes)
	m.MedianPct, m.LargestPct = round2((sizes[(n-1)/2]+sizes[n/2])/2), round2(m.LargestPct)
	return m
}

func round2(x float64) float64 { return math.Round(x*100) / 100 }

// earningsMoves are the moves on a company's last reports before today.
func earningsMoves(symbol string, c []closing, days []dated, today string) *Moves {
	var past []Move
	over := 1
	for _, d := range slices.Backward(days) {
		if d.Day >= today {
			continue
		}
		if pct, n, ok := reportMove(c, d); ok {
			past, over = append(past, Move{d.Day, pct}), max(over, n)
		}
		if len(past) == mostMoves {
			break
		}
	}
	slices.Reverse(past)
	return summary(symbol, past, over)
}

// macroMoves are the S&P 500's moves on each series' last releases before now, by the key they are stored under.
func macroMoves(c []closing, now time.Time) map[string]*Moves {
	out := map[string]*Moves{}
	for i := range macro {
		var past []Move
		for _, r := range macro[i].releases() {
			if at := r.moment(); at.Before(now) {
				if pct, ok := releaseMove(c, at); ok {
					past = append(past, Move{r.day, pct})
				}
			}
		}
		if m := summary("S&P 500", past, 1); m != nil {
			out["macro:"+macro[i].key] = m
		}
	}
	return out
}
