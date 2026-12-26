package value

import (
	"fmt"
	"math"
	"math/rand/v2"
	"slices"
	"time"
)

// "Has this worked?": the maths. What a listing did after a day, how that
// compares with an index and with the rest of the list, how sure one can be,
// and when the page may claim anything. Everything here is a pure function.

// rulesVersion names the rules a pick was made by. Change it with any
// threshold or check in judge.go: the record keeps it with every pick, and the
// test on past dates runs again.
const rulesVersion = "2026-12"

// horizon is how long after a pick its result is taken, in calendar days.
type horizon struct{ Months, Days int }

// Fixed before there was a single result, the headline's six months included:
// long enough for a passing problem to pass, short enough for separate
// stretches of time to add up.
var horizons = []horizon{{1, 30}, {3, 91}, {6, 182}, {12, 365}}

const mainMonths = 6

const (
	pickAgain  = 365 // days before the same stock counts as a new pick, so no stock's year is counted twice
	minPicks   = 30  // under this, and under minStretch, no range is a finding
	minStretch = 5   // separate stretches as long as the period measured
	draws      = 1000
)

// closes are a listing's daily closes in its own currency, oldest first. C has
// splits worked in, Adj dividends too; an Adj of 0 means the source sent none.
type closes struct {
	Days   []time.Time
	C, Adj []float64
}

// move is what a listing did between two closes, in percent.
type move struct {
	From  time.Time `json:"from"`
	To    time.Time `json:"to"`
	Price float64   `json:"price"`
	Total *float64  `json:"total"` // with dividends; nil when the source has none to work with
	Gone  bool      `json:"gone"`  // it stopped trading before the end: this is up to its last price
}

// with is the move with dividends where they are known, else the price alone.
func (m move) with() float64 {
	if m.Total != nil {
		return *m.Total
	}
	return m.Price
}

// after is the move over the days after on: from the first close after that
// day, the first anyone who saw the page could act on, to the last close at or
// before its end.
func (c closes) after(on time.Time, days int, force bool) (move, bool) {
	return c.move(c.next(on), on, days, force)
}

// since is the same from the close on the day itself, or the last before it.
func (c closes) since(on time.Time, days int, force bool) (move, bool) {
	return c.move(c.next(on)-1, on, days, force)
}

// move runs from close i. A listing whose closes stop before the end is not
// finished (false) unless force says to stop waiting: then it counts at its
// last price. It is also false when the closes do not reach back to on.
func (c closes) move(i int, on time.Time, days int, force bool) (move, bool) {
	n := len(c.Days)
	if n == 0 || c.Days[0].After(on) {
		return move{}, false
	}
	end := on.AddDate(0, 0, days)
	reached := !c.Days[n-1].Before(end)
	if !reached && !force {
		return move{}, false
	}
	i = min(i, n-1) // no close at all after that day
	j := max(c.next(end)-1, i)
	m := move{From: c.Days[i], To: c.Days[j], Price: (c.C[j]/c.C[i] - 1) * 100, Gone: !reached}
	if c.Adj[i] > 0 && c.Adj[j] > 0 {
		m.Total = ptr((c.Adj[j]/c.Adj[i] - 1) * 100)
	}
	return m, true
}

// next is the index of the first close after a day.
func (c closes) next(day time.Time) int {
	i, _ := slices.BinarySearchFunc(c.Days, day, func(d, t time.Time) int {
		if d.After(t) {
			return 1
		}
		return -1
	})
	return i
}

// field is what every company the rules could judge on a day did next.
type field struct {
	Avg, Mid float64
	N        int
	Gone     int
}

func fieldOf(moves []move) (f field) {
	var v []float64
	for _, m := range moves {
		v = append(v, m.with())
		f.Avg += m.with()
		if m.Gone {
			f.Gone++
		}
	}
	if f.N = len(v); f.N == 0 {
		return field{}
	}
	f.Avg /= float64(f.N)
	slices.Sort(v)
	f.Mid = median(v)
	return f
}

// outcome is one pick's result over one horizon, beside what it is measured against.
type outcome struct {
	On    time.Time // the day it was picked
	Move  move
	Index *float64 // its home index's price over the same time
	List  *field
}

// seen is one number and the day it belongs to. Group sorts verdicts.
type seen struct {
	on    time.Time
	v     float64
	group bool
}

// stretch numbers the separate periods of days that the numbers fall in.
func stretch(first, on time.Time, days int) int { return int(on.Sub(first)/day) / days }

// between is the 90% range of a statistic, and over how many separate
// stretches of time it was drawn. Picks of the same day, and picks whose
// months overlap, went through the same market: they are one piece of luck,
// not many. So whole stretches as long as the period measured are redrawn, not
// single picks. The range is then widened for how few stretches there are, by
// Student's t, since a plain percentile range of few clusters is too narrow.
//
// Seeded, so that the page shows the same range twice. nil under two stretches.
func between(all []seen, days int, stat func([]seen) (float64, bool)) (*[2]float64, int) {
	if len(all) == 0 {
		return nil, 0
	}
	first := slices.MinFunc(all, func(a, b seen) int { return a.on.Compare(b.on) }).on
	by := map[int][]seen{}
	for _, s := range all {
		k := stretch(first, s.on, days)
		by[k] = append(by[k], s)
	}
	keys := make([]int, 0, len(by))
	for k := range by {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	mid, ok := stat(all)
	if len(keys) < 2 || !ok {
		return nil, len(keys)
	}
	r := rand.New(rand.NewPCG(1, 1))
	got := make([]float64, 0, draws)
	sample := make([]seen, 0, 2*len(all))
	for range draws {
		sample = sample[:0]
		for range keys {
			sample = append(sample, by[keys[r.IntN(len(keys))]]...)
		}
		if v, ok := stat(sample); ok {
			got = append(got, v)
		}
	}
	if len(got) < draws*9/10 {
		return nil, len(keys)
	}
	slices.Sort(got)
	w := widen(len(keys))
	return &[2]float64{mid + (got[len(got)/20]-mid)*w, mid + (got[len(got)-1-len(got)/20]-mid)*w}, len(keys)
}

// widen is how much wider a 90% range of k clusters is than its percentiles.
func widen(k int) float64 {
	const z = 1.6449
	n := float64(k - 1)
	t := z + (z*z*z+z)/(4*n) + (5*math.Pow(z, 5)+16*z*z*z+3*z)/(96*n*n) // Student's t from the normal, Cornish-Fisher
	return t / z * math.Sqrt(float64(k)/n)
}

func middle(s []seen) (float64, bool) {
	v := make([]float64, len(s))
	for i, x := range s {
		v[i] = x.v
	}
	if len(v) == 0 {
		return 0, false
	}
	slices.Sort(v)
	return median(v), true
}

func average(s []seen) (float64, bool) {
	sum := 0.0
	for _, x := range s {
		sum += x.v
	}
	return sum / float64(len(s)), len(s) > 0
}

// Statuses of a comparison. Better and worse need the same proof.
const (
	tooFew  = "too_few" // too few picks, or too few separate stretches of time
	unclear = "unclear" // enough of them, and the range still has both sides in it
	better  = "better"
	worse   = "worse"
)

// Score is how picks did against one thing. Beat and Median set each pick
// against the index, or against the list's middle company; Average sets their
// average against the index, or against the list's average. A few big winners
// carry an average, so the middle company nearly always trails it: setting a
// typical pick against an average would fail any rules at all.
type Score struct {
	N            int         `json:"n"`
	Beat         int         `json:"beat"`
	Median       *float64    `json:"medianPct"`
	MedianRange  *[2]float64 `json:"medianRange"` // 90%
	Average      *float64    `json:"averagePct"`
	AverageRange *[2]float64 `json:"averageRange"`
	Stretches    int         `json:"stretches"`
	Status       string      `json:"status"`
	Text         string      `json:"text"`
}

func scored(mid, avg []seen, h horizon, against string) Score {
	s := Score{N: len(mid)}
	for _, x := range mid {
		if x.v > 0 {
			s.Beat++
		}
	}
	if v, ok := middle(mid); ok {
		s.Median = ptr(tenth(v))
	}
	if v, ok := average(avg); ok {
		s.Average = ptr(tenth(v))
	}
	s.MedianRange, s.Stretches = between(mid, h.Days, middle)
	s.AverageRange, _ = between(avg, h.Days, average)
	s.Status = claim(s.N, s.Stretches, s.MedianRange, s.AverageRange)
	for _, r := range []*[2]float64{s.MedianRange, s.AverageRange} {
		if r != nil {
			r[0], r[1] = tenth(r[0]), tenth(r[1])
		}
	}
	s.Text = said(s.Status, s.N, s.Stretches, h, against)
	return s
}

func tenth(v float64) float64 { return math.Round(v*10)/10 + 0 } // + 0: no −0

// claim is what may be said: nothing until there are enough picks from enough
// separate stretches, and every range lies wholly on one side.
func claim(n, stretches int, ranges ...*[2]float64) string {
	if n < minPicks || stretches < minStretch || slices.Contains(ranges, nil) {
		return tooFew
	}
	up, down := true, true
	for _, r := range ranges {
		up, down = up && r[0] > 0, down && r[1] < 0
	}
	switch {
	case up:
		return better
	case down:
		return worse
	}
	return unclear
}

// claimRule says claim in words, for the page.
var claimRule = fmt.Sprintf("Nothing is claimed until there are %d picks from %d separate stretches of time, each as long as the period measured, and the whole 90%% range of both the typical and the average pick lies on one side of zero. The periods, the %d-month headline and this rule were set before there was any result.",
	minPicks, minStretch, mainMonths)

func said(status string, n, stretches int, h horizon, against string) string {
	switch status {
	case better:
		return "Did better than " + against + ", by more than luck usually explains."
	case worse:
		return "Did worse than " + against + ", by more than luck usually explains."
	case unclear:
		return "Not enough to say. Against " + against + ", the range has both better and worse in it, so this can be luck."
	}
	if n == 0 {
		return fmt.Sprintf("Not enough to say: no %d-month result yet.", h.Months)
	}
	return fmt.Sprintf("Not enough to say: %s from %s. It takes %d from %d.", count(n, "result"), count(stretches, fmt.Sprintf("separate %d-month stretch", h.Months)), minPicks, minStretch)
}

func count(n int, what string) string {
	switch {
	case n == 1:
		return "1 " + what
	case what[len(what)-2:] == "ch":
		return fmt.Sprintf("%d %ses", n, what)
	}
	return fmt.Sprintf("%d %ss", n, what)
}

// Line is every pick's result over one horizon.
type Line struct {
	Months int      `json:"months"`
	N      int      `json:"n"`
	Gone   int      `json:"gone"`       // of N, stopped trading and counted at the last price
	Median *float64 `json:"medianPct"`  // the typical pick itself, with dividends
	Index  Score    `json:"index"`      // price against price: an index's dividends are not known here
	List   Score    `json:"list"`       // with dividends on both sides
	Bare   int      `json:"noDividend"` // of N, without dividends in the source
	NoHome int      `json:"noIndex"`    // of N, from a market we have no index for
}

func lineOf(all []outcome, h horizon) Line {
	l := Line{Months: h.Months, N: len(all)}
	var own, index, mid, avg []seen
	for _, o := range all {
		own = append(own, seen{on: o.On, v: o.Move.with()})
		if o.Move.Gone {
			l.Gone++
		}
		if o.Move.Total == nil {
			l.Bare++
		}
		if o.Index != nil {
			index = append(index, seen{on: o.On, v: o.Move.Price - *o.Index})
		} else {
			l.NoHome++
		}
		if o.List != nil {
			mid = append(mid, seen{on: o.On, v: o.Move.with() - o.List.Mid})
			avg = append(avg, seen{on: o.On, v: o.Move.with() - o.List.Avg})
		}
	}
	if v, ok := middle(own); ok {
		l.Median = ptr(tenth(v))
	}
	l.Index = scored(index, index, h, "their home indexes")
	l.List = scored(mid, avg, h, "the rest of the list")
	return l
}

// headline is the one sentence on top: the main horizon against the list,
// which is the fairer of the two comparisons.
func headline(lines []Line) (status, text string) {
	for _, l := range lines {
		if l.Months == mainMonths {
			return l.List.Status, l.List.Text
		}
	}
	return tooFew, said(tooFew, 0, 0, horizon{Months: mainMonths}, "")
}

// The rule for "Why is it down?", written down before any verdict was old
// enough to test. A stock needs to be this far below its high for the question
// to mean anything, and to win back this share of the fall for the trouble to
// have been temporary.
const (
	verdictFall = -10.0
	verdictBack = 0.5
)

var verdictHorizons = []horizon{{6, 182}, {12, 365}}

var verdictRule = fmt.Sprintf("A fall counts as temporary if, 6 or 12 months later, the stock had won back at least half of what it had lost from its 52-week high when the verdict was given. Otherwise it was lasting. Only stocks at least %.0f%% below their high are counted, one verdict a year for each, the first. A recovery can come from the whole market too, so what matters is whether \"temporary\" came back more often than \"lasting\" did.", -verdictFall)

// recovered: a stock fall percent below its high (negative) that then moved by
// change percent won back at least half of the way to that high.
func recovered(fall, change float64) bool {
	return change >= verdictBack*(1/(1+fall/100)-1)*100
}

// Tally is one kind of verdict: how many stocks came back.
type Tally struct {
	N    int `json:"n"`
	Back int `json:"recovered"`
}

// VerdictLine is the verdicts after one horizon.
type VerdictLine struct {
	Months     int         `json:"months"`
	Temporary  Tally       `json:"temporary"`
	Lasting    Tally       `json:"lasting"`
	Difference *float64    `json:"differencePct"` // points more often back after "temporary"
	Range      *[2]float64 `json:"range"`
	Stretches  int         `json:"stretches"`
	Status     string      `json:"status"`
	Text       string      `json:"text"`
}

const minVerdicts = 10 // of each kind

// verdictLine scores verdicts: group is "temporary", v is 1 when the stock came back.
func verdictLine(all []seen, h horizon) VerdictLine {
	l := VerdictLine{Months: h.Months}
	for _, s := range all {
		t := &l.Lasting
		if s.group {
			t = &l.Temporary
		}
		t.N++
		t.Back += int(s.v)
	}
	diff := func(s []seen) (float64, bool) {
		var n, back [2]float64
		for _, x := range s {
			i := 0
			if x.group {
				i = 1
			}
			n[i]++
			back[i] += x.v
		}
		if n[0] == 0 || n[1] == 0 {
			return 0, false
		}
		return (back[1]/n[1] - back[0]/n[0]) * 100, true
	}
	if v, ok := diff(all); ok {
		l.Difference = ptr(tenth(v))
	}
	l.Range, l.Stretches = between(all, h.Days, diff)
	l.Status = tooFew
	if l.Temporary.N >= minVerdicts && l.Lasting.N >= minVerdicts {
		l.Status = claim(len(all), l.Stretches, l.Range)
	}
	if l.Range != nil {
		l.Range[0], l.Range[1] = tenth(l.Range[0]), tenth(l.Range[1])
	}
	switch l.Status {
	case better:
		l.Text = "The verdicts told the two apart: \"temporary\" came back more often, by more than luck usually explains."
	case worse:
		l.Text = "The verdicts were wrong more often than right: \"temporary\" came back less often than \"lasting\"."
	case unclear:
		l.Text = "Not enough to say. The range has both right and wrong in it, so this can be luck."
	default:
		l.Text = fmt.Sprintf("Not enough to say: %s so far. It takes %d, at least %d of each kind, from %d separate %d-month stretches.",
			count(len(all), "scored verdict"), minPicks, minVerdicts, minStretch, h.Months)
	}
	return l
}
