package value

import (
	"slices"
	"time"

	"github.com/vincenttanjaya/Foretrade/api/internal/yahoo"
)

// span is a flow over a period as it was known at some date: reported, or
// worked out from longer and shorter reported ones (Derived).
type span struct {
	Start, End time.Time
	V          float64
	Filed      time.Time // the latest filing it rests on
	Estimated  bool
	Derived    bool
	Form       string
	Accession  string
}

func (s span) days() int { return int(s.End.Sub(s.Start)/day) + 1 }

const (
	slack   = 6 // days two period edges may differ and still be the same edge (52/53-week years)
	minYear = 340
	maxYear = 385
)

func near(a, b time.Time) bool { d := a.Sub(b); return d <= slack*day && d >= -slack*day }

// book answers questions about one company's facts as of a date.
type book struct {
	by     map[string][]Fact
	splits []yahoo.Split
}

func newBook(facts []Fact, splits []yahoo.Split) *book {
	b := &book{by: map[string][]Fact{}, splits: splits}
	for _, f := range facts {
		b.by[f.Concept] = append(b.by[f.Concept], f)
	}
	return b
}

// perShare turns a figure on the share count of basis into today's.
func (b *book) perShare(concept string, v float64, basis time.Time) float64 {
	if concept != cEPS && concept != cShares {
		return v
	}
	for _, s := range b.splits {
		if s.At.After(basis) {
			if concept == cEPS {
				v /= s.Ratio
			} else {
				v *= s.Ratio
			}
		}
	}
	return v
}

// known is each period's value in the newest filing made by asOf: a later
// restatement replaces a figure, but only from the day it was filed.
func (b *book) known(concept string, asOf time.Time) []span {
	var out []span
	for _, f := range b.by[concept] {
		if f.Filed.After(asOf) {
			continue
		}
		s := span{Start: f.Start, End: f.End, V: b.perShare(concept, f.Value, f.Basis), Filed: f.Filed, Estimated: f.Estimated,
			Form: f.Form, Accession: f.Accession}
		i := slices.IndexFunc(out, func(o span) bool { return near(o.Start, s.Start) && near(o.End, s.End) })
		switch {
		case i < 0:
			out = append(out, s)
		case !s.Filed.Before(out[i].Filed):
			out[i] = s
		}
	}
	return out
}

// flows is every period known at asOf and every one that follows from them by
// subtraction: a year less nine months is the fourth quarter most filers never
// report, and a half less a quarter splits cash flows filed as year-to-date.
// Shares are an average, so nothing is subtracted for them.
func (b *book) flows(concept string, asOf time.Time) []span {
	out := b.known(concept, asOf)
	if concept == cShares {
		sortSpans(out)
		return out
	}
	for range 3 { // a year less one, two and three quarters
		var add []span
		for _, long := range out {
			for _, short := range out {
				if long.days() > maxYear || long.days()-short.days() < 60 {
					continue
				}
				d := span{V: long.V - short.V, Filed: later(long.Filed, short.Filed), Estimated: long.Estimated || short.Estimated, Derived: true,
					Form: long.Form, Accession: long.Accession}
				if short.Filed.After(long.Filed) {
					d.Form, d.Accession = short.Form, short.Accession
				}
				switch {
				case near(long.Start, short.Start):
					d.Start, d.End = short.End.AddDate(0, 0, 1), long.End
				case near(long.End, short.End):
					d.Start, d.End = long.Start, short.Start.AddDate(0, 0, -1)
				default:
					continue
				}
				same := func(o span) bool { return near(o.Start, d.Start) && near(o.End, d.End) }
				if !slices.ContainsFunc(out, same) && !slices.ContainsFunc(add, same) {
					add = append(add, d)
				}
			}
		}
		if len(add) == 0 {
			break
		}
		out = append(out, add...)
	}
	sortSpans(out)
	return out
}

func sortSpans(s []span) {
	slices.SortFunc(s, func(a, b span) int {
		if c := a.End.Compare(b.End); c != 0 {
			return c
		}
		return a.Start.Compare(b.Start)
	})
}

func later(a, b time.Time) time.Time {
	if b.After(a) {
		return b
	}
	return a
}

// yearEnding is the twelve months that end near end: a reported year, else the
// fewest shorter periods that tile one without a gap.
func yearEnding(spans []span, end time.Time) (span, bool) {
	var best span
	found, pieces := false, 9
	var walk func(end time.Time, days, n int, sum span)
	walk = func(end time.Time, days, n int, sum span) {
		if days >= minYear && days <= maxYear {
			if n < pieces {
				best, found, pieces = sum, true, n
			}
			return
		}
		if n >= 4 {
			return
		}
		for _, s := range spans {
			if !near(s.End, end) || days+s.days() > maxYear {
				continue
			}
			next := s
			if n > 0 {
				next = span{Start: s.Start, End: sum.End, V: sum.V + s.V, Filed: later(sum.Filed, s.Filed), Estimated: sum.Estimated || s.Estimated, Derived: true,
					Form: sum.Form, Accession: sum.Accession} // the filing of its newest piece
			}
			walk(s.Start.AddDate(0, 0, -1), days+s.days(), n+1, next)
		}
	}
	walk(end, 0, 0, span{})
	return best, found
}

// latestYear is the newest full twelve months.
func latestYear(spans []span) (span, bool) {
	for i := len(spans) - 1; i >= 0; i-- {
		if y, ok := yearEnding(spans, spans[i].End); ok {
			return y, true
		}
	}
	return span{}, false
}

// matching is the span that ends near end and is as long as like.
func matching(spans []span, like span, end time.Time) (span, bool) {
	for _, s := range spans {
		if near(s.End, end) && abs(s.days()-like.days()) <= 2*slack {
			return s, true
		}
	}
	return span{}, false
}

func abs(n int) int {
	if n < 0 {
		return -n
	}
	return n
}

func yearBefore(t time.Time) time.Time { return t.AddDate(-1, 0, 0) }

// interims are the newest n quarters, oldest first; half-years for a company
// that reports only those.
func interims(spans []span, n int) (out []span, half bool) {
	pick := func(lo, hi int) (got []span) {
		for _, s := range spans {
			if d := s.days(); d >= lo && d <= hi {
				got = append(got, s)
			}
		}
		return got
	}
	if out = pick(75, 110); len(out) == 0 {
		out, half = pick(165, 200), true
	}
	return out[max(0, len(out)-n):], half && len(out) > 0
}

// balance is the newest balance known at asOf, not after end when end is set.
func (b *book) balance(concept string, asOf time.Time) (span, bool) {
	all := b.known(concept, asOf)
	if len(all) == 0 {
		return span{}, false
	}
	return slices.MaxFunc(all, func(a, b span) int { return a.End.Compare(b.End) }), true
}
