package hold

import (
	"cmp"
	"math"
	"slices"

	"github.com/vincenttanjaya/Foretrade/api/internal/paper"
)

// Terms are the venue's: leverage tiers, maintenance rates, fee and base
// funding. paper.PopdexMargin makes PopDEX's; another venue is another value.
type Terms = paper.PerpMargin

// need is the money that had to stand behind a position, as a fraction of its
// value at the start, for it to outlast the bars after start day i up to end:
// the largest, over the days, of
//
//	fee + funding so far + the loss at the day's worst price + the maintenance margin there.
//
// At effective leverage λ the position was liquidated when need ≥ 1/λ, so one
// number per start answers for every leverage. A day's worst price is its low
// (a short's: its high), or the close before where that is worse, pushed
// night further. won is whether it ended in profit after costs had it survived.
func (s *series) need(i, end int, side, value, drag float64, t Terms) (need float64, won bool) {
	entry, paid := s.c[i], t.FeeRate
	at := func(p float64) float64 { return paid + side*(1-p) + t.Maintenance(value*p)/value }
	need = at(1)
	for j := i + 1; j <= end; j++ {
		paid += drag * 24 * float64(s.day[j]-s.day[j-1]) * s.c[j-1] / entry
		need = max(need, at(s.worst(j, side)/entry))
	}
	gain := side * (s.c[end]/entry - 1)
	return need, gain-paid-t.FeeRate*s.c[end]/entry > 0
}

// worst is the price of day j that hurt side most.
func (s *series) worst(j int, side float64) float64 {
	if side > 0 {
		return min(s.l[j], s.c[j-1]) * (1 - s.night[j])
	}
	return max(s.h[j], s.c[j-1]) * (1 + s.night[j])
}

// start is one past start: what it needed, and how it would have ended.
type start struct {
	at   int
	need float64
	won  bool
}

// starts is every past start day whose holding time the history covers.
func (s *series) starts(days int, side, value, drag float64, t Terms) []start {
	ends := s.ends(days)
	out := make([]start, 0, len(ends))
	for i, end := range ends {
		if end > i {
			need, won := s.need(i, end, side, value, drag, t)
			out = append(out, start{i, need, won})
		}
	}
	return out
}

// down keeps the starts at least pct below the 52-week high.
func (s *series) down(all []start, pct float64) []start {
	var out []start
	for _, x := range all {
		if s.c[x.at] <= s.high[x.at]*(1-pct/100) {
			out = append(out, x)
		}
	}
	return out
}

// separate is how many of the starts lie at least days apart: what the
// overlapping sample is really worth, since neighbouring starts share almost
// all of their days.
func (s *series) separate(starts []start, days int) int {
	n, next := 0, int32(math.MinInt32)
	for _, x := range starts {
		if s.day[x.at] >= next {
			n, next = n+1, s.day[x.at]+int32(days)
		}
	}
	return n
}

// Rung is one effective leverage: the share of past starts liquidated at it.
type Rung struct {
	Leverage      float64 `json:"leverage"`
	LiquidatedPct float64 `json:"liquidatedPct"`
	// LowPct..HighPct is the 95% range for a sample of Group.Separate holds.
	LowPct  float64 `json:"lowPct"`
	HighPct float64 `json:"highPct"`
	// WonLaterPct is the share of the liquidated starts that would have ended
	// in profit, after costs, had they survived; nil when none was liquidated.
	WonLaterPct *float64 `json:"wonLaterPct"`
}

// Need is the money that outlasted SurvivedPct of the starts.
type Need struct {
	SurvivedPct   float64 `json:"survivedPct"`   // 90, 95, 99 or 100 (the worst start)
	CollateralPct float64 `json:"collateralPct"` // of the position's value
	Leverage      float64 `json:"leverage"`      // the same as an effective leverage, rounded down
}

// Group is a set of past starts and what became of them.
type Group struct {
	N        int    `json:"n"`
	Separate int    `json:"separate"` // starts that do not overlap: read n as this many
	Thin     bool   `json:"thin"`     // fewer than thinSample of those
	Rungs    []Rung `json:"rungs"`
	Needs    []Need `json:"needs"`
	Worst    string `json:"worst"` // start date of the hold that needed most
}

const thinSample = 10

func (s *series) group(starts []start, days int, leverages []float64) Group {
	g := Group{N: len(starts), Separate: s.separate(starts, days), Rungs: []Rung{}, Needs: []Need{}}
	g.Thin = g.Separate < thinSample
	if g.N == 0 {
		return g
	}
	for _, l := range leverages {
		g.Rungs = append(g.Rungs, rung(starts, g.Separate, l))
	}
	sorted := slices.Clone(starts)
	slices.SortFunc(sorted, func(a, b start) int {
		return cmp.Or(cmp.Compare(a.need, b.need), a.at-b.at)
	})
	for _, q := range []float64{90, 95, 99, 100} {
		need := sorted[int(math.Ceil(q/100*float64(g.N)))-1].need
		g.Needs = append(g.Needs, Need{SurvivedPct: q, CollateralPct: need * 100, Leverage: floorTenth(1 / need)})
	}
	g.Worst = date(s.day[sorted[g.N-1].at])
	return g
}

func rung(starts []start, separate int, leverage float64) Rung {
	r := Rung{Leverage: leverage}
	lost, won := 0, 0
	for _, x := range starts {
		if x.need >= 1/leverage {
			lost++
			if x.won {
				won++
			}
		}
	}
	r.LiquidatedPct = 100 * float64(lost) / float64(len(starts))
	r.LowPct, r.HighPct = wilson(r.LiquidatedPct, separate)
	if lost > 0 {
		pct := 100 * float64(won) / float64(lost)
		r.WonLaterPct = &pct
	}
	return r
}

// wilson is the 95% score interval of a share seen in n independent trials, in percent.
func wilson(pct float64, n int) (lo, hi float64) {
	const z = 1.959964
	p, m := pct/100, float64(max(n, 1))
	mid := (p + z*z/(2*m)) / (1 + z*z/m)
	half := z / (1 + z*z/m) * math.Sqrt(p*(1-p)/m+z*z/(4*m*m))
	return 100 * max(mid-half, 0), 100 * min(mid+half, 1)
}

// floorTenth is the largest tenth below x: a leverage that still survived.
func floorTenth(x float64) float64 {
	if x <= 0.1 {
		return x * 0.999
	}
	return (math.Ceil(x*10) - 1) / 10
}
