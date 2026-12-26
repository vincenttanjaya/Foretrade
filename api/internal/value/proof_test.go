package value

import (
	"math"
	"math/rand/v2"
	"strings"
	"testing"
	"time"
)

func series(from string, c ...float64) closes {
	var out closes
	for i, v := range c {
		out.Days, out.C, out.Adj = append(out.Days, date(from).AddDate(0, 0, i)), append(out.C, v), append(out.Adj, v)
	}
	return out
}

func TestMoveAfterADay(t *testing.T) {
	c := series("2026-01-01", 100, 110, 120, 130, 140, 150) // to 6 January
	paid := series("2026-01-01", 100, 100, 95)
	paid.Adj = []float64{95, 95, 95} // a dividend of 5 on the third
	bare := series("2026-01-01", 100, 100, 95)
	bare.Adj = []float64{0, 0, 0}
	halt := closes{Days: []time.Time{date("2026-01-01"), date("2026-01-20")}, C: []float64{100, 50}, Adj: []float64{100, 50}}
	for _, x := range []struct {
		name     string
		c        closes
		on       string
		days     int
		force    bool
		ok, gone bool
		from, to string
		price    float64
		total    *float64
	}{
		{"from the next close, not the day's own", c, "2026-01-02", 3, false, true, false, "2026-01-03", "2026-01-05", 100.0 / 6, ptr(100.0 / 6)},
		{"not over yet", c, "2026-01-02", 10, false, false, false, "", "", 0, nil},
		{"stopped trading: its last price", c, "2026-01-02", 10, true, true, true, "2026-01-03", "2026-01-06", 25, ptr(25.0)},
		{"never traded again", c, "2026-01-06", 30, true, true, true, "2026-01-06", "2026-01-06", 0, ptr(0.0)},
		{"history starts later", c, "2025-12-01", 10, true, false, false, "", "", 0, nil},
		{"no closes at all", closes{}, "2026-01-01", 10, true, false, false, "", "", 0, nil},
		{"dividends count", paid, "2026-01-01", 2, false, true, false, "2026-01-02", "2026-01-03", -5, ptr(0.0)},
		{"dividends unknown", bare, "2026-01-01", 2, false, true, false, "2026-01-02", "2026-01-03", -5, nil},
		{"halted through the end: nothing to act on in between", halt, "2026-01-01", 10, false, true, false, "2026-01-20", "2026-01-20", 0, ptr(0.0)},
	} {
		m, ok := x.c.after(date(x.on), x.days, x.force)
		if ok != x.ok {
			t.Errorf("%s: ok %v", x.name, ok)
			continue
		}
		if !ok {
			continue
		}
		if dstr(m.From) != x.from || dstr(m.To) != x.to || !about(m.Price, x.price) || m.Gone != x.gone || (m.Total == nil) != (x.total == nil) || m.Total != nil && !about(*m.Total+1, *x.total+1) {
			t.Errorf("%s: %+v", x.name, m)
		}
	}
	if m, _ := c.since(date("2026-01-02"), 3, false); dstr(m.From) != "2026-01-02" {
		t.Errorf("since starts on the day itself: %+v", m)
	}
}

// A list whose average is carried by one winner: the middle company trails the
// average, so a typical pick is set against the middle.
func TestFieldKeepsWhatIsGone(t *testing.T) {
	f := fieldOf([]move{{Price: -10}, {Price: 0}, {Price: 2}, {Price: 108}, {Price: -100, Gone: true}})
	if f.Avg != 0 || f.Mid != 0 || f.N != 5 || f.Gone != 1 {
		t.Fatalf("%+v", f)
	}
	if f := fieldOf(nil); f != (field{}) {
		t.Fatalf("%+v", f)
	}
}

// Many picks of one day are one piece of luck: they do not narrow the range.
func TestSameDayPicksAreOneDraw(t *testing.T) {
	var one, many []seen
	for i, v := range []float64{5, -3, 8, 1, -6, 4, 2, 7} {
		on := date("2020-01-01").AddDate(0, 7*i, 0)
		one = append(one, seen{on: on, v: v})
		for range 20 {
			many = append(many, seen{on: on, v: v})
		}
	}
	a, n := between(one, 182, average)
	b, m := between(many, 182, average)
	if n != 8 || m != 8 || *a != *b {
		t.Fatalf("%v over %d, %v over %d", *a, n, *b, m)
	}
	// And picks whose months overlap are one stretch, however many days they are on.
	var month []seen
	for i := range 40 {
		month = append(month, seen{on: date("2026-01-01").AddDate(0, 0, i), v: float64(i)})
	}
	if r, n := between(month, 182, average); r != nil || n != 1 {
		t.Fatalf("%v over %d", r, n)
	}
}

// With no skill at all and a market that moves all picks of a stretch
// together, the 90% range must cover zero about nine times in ten, also with
// the fewest stretches a claim is allowed on.
func TestRangeHoldsWithoutSkill(t *testing.T) {
	r := rand.New(rand.NewPCG(7, 7))
	for _, stretches := range []int{minStretch, 10} {
		const tries = 400
		covered := 0
		for range tries {
			var all []seen
			for k := range stretches {
				shock := r.NormFloat64() * 5
				for i := range 8 {
					all = append(all, seen{on: date("2020-01-01").AddDate(0, 0, 182*k+20*i), v: shock + r.NormFloat64()*10})
				}
			}
			if got, _ := between(all, 182, average); got[0] <= 0 && got[1] >= 0 {
				covered++
			}
		}
		if share := float64(covered) / tries; share < 0.85 || share > 0.97 {
			t.Errorf("%d stretches: the range held %.0f%% of the time", stretches, share*100)
		} else {
			t.Logf("%d stretches: %.1f%%", stretches, share*100)
		}
	}
}

func TestClaim(t *testing.T) {
	up, down, both := &[2]float64{0.1, 5}, &[2]float64{-5, -0.1}, &[2]float64{-1, 4}
	for _, x := range []struct {
		name   string
		n, s   int
		ranges []*[2]float64
		want   string
	}{
		{"enough, all above", 30, 5, []*[2]float64{up, up}, better},
		{"enough, all below", 30, 5, []*[2]float64{down, down}, worse},
		{"too few picks", 29, 5, []*[2]float64{up, up}, tooFew},
		{"too few stretches", 300, 4, []*[2]float64{up, up}, tooFew},
		{"no range", 30, 5, []*[2]float64{up, nil}, tooFew},
		{"a range across zero", 30, 5, []*[2]float64{both, both}, unclear},
		{"typical better, average not: a few crashes ate it", 30, 5, []*[2]float64{up, both}, unclear},
		{"they disagree", 30, 5, []*[2]float64{up, down}, unclear},
		{"touching zero is not one side", 30, 5, []*[2]float64{{0, 5}}, unclear},
	} {
		if got := claim(x.n, x.s, x.ranges...); got != x.want {
			t.Errorf("%s: %s", x.name, got)
		}
	}
}

// made is n picks a month, each beating its index by index and the list by list.
func made(months, n int, index, list float64) []outcome {
	var out []outcome
	for m := range months {
		for i := range n {
			own := 10 + float64(i%3) - 1
			out = append(out, outcome{On: date("2020-01-31").AddDate(0, m, 0), Move: move{Price: own, Total: ptr(own + 1)},
				Index: ptr(own - index), List: &field{Avg: own + 1 - list, Mid: own + 1 - list}})
		}
	}
	return out
}

func TestLine(t *testing.T) {
	l := lineOf(made(40, 2, 4, -3), horizons[2])
	if l.Months != 6 || l.N != 80 || l.Index.Status != better || *l.Index.Median != 4 || l.Index.Beat != 80 {
		t.Fatalf("%+v", l.Index)
	}
	if l.List.Status != worse || *l.List.Average != -3 || l.List.Beat != 0 || !strings.Contains(l.List.Text, "worse than the rest of the list") {
		t.Fatalf("%+v", l.List)
	}
	if status, text := headline([]Line{l}); status != worse || text != l.List.Text {
		t.Fatalf("the headline is the six months against the list: %s %q", status, text)
	}
	few := lineOf(made(3, 1, 4, 4), horizons[2])
	if few.List.Status != tooFew || !strings.Contains(few.List.Text, "3 results from 1 separate 6-month stretch.") {
		t.Fatalf("%+v", few.List)
	}
	o := made(1, 1, 1, 1)
	o[0].Index, o[0].List, o[0].Move.Total, o[0].Move.Gone = nil, nil, nil, true
	if l := lineOf(o, horizons[0]); l.NoHome != 1 || l.Index.N != 0 || l.List.N != 0 || l.Bare != 1 || l.Gone != 1 || l.N != 1 {
		t.Fatalf("what is missing is counted: %+v", l)
	}
	if l := lineOf(nil, horizons[0]); l.N != 0 || l.Median != nil || l.Index.Median != nil || l.Index.Text != "Not enough to say: no 1-month result yet." {
		t.Fatalf("%+v", l)
	}
}

func TestRecovered(t *testing.T) {
	for _, x := range []struct {
		fall, change float64
		want         bool
	}{
		{-50, 50, true}, // 100 → 50 → 75: half of the way back
		{-50, 49.9, false},
		{-20, 12.5, true},
		{-20, 12.4, false},
		{-20, -30, false},
	} {
		if got := recovered(x.fall, x.change); got != x.want {
			t.Errorf("fell %v, moved %v: %v", x.fall, x.change, got)
		}
	}
}

// Saying "temporary" every time in a market that recovers proves nothing: the
// score is how much more often it came back than "lasting" did.
func TestVerdictsAreScoredAgainstEachOther(t *testing.T) {
	mk := func(months int, temp, last float64) []seen {
		var out []seen
		for i := range months {
			on := date("2020-01-15").AddDate(0, i, 0)
			out = append(out, seen{on: on, v: temp, group: true}, seen{on: on, v: last})
		}
		return out
	}
	if l := verdictLine(mk(48, 1, 0), horizons[2]); l.Status != better || *l.Difference != 100 || l.Temporary != (Tally{48, 48}) || l.Lasting != (Tally{48, 0}) {
		t.Fatalf("%+v", l)
	}
	if l := verdictLine(mk(48, 1, 1), horizons[2]); l.Status != unclear || *l.Difference != 0 {
		t.Fatalf("everything came back: %+v", l)
	}
	if l := verdictLine(mk(4, 1, 0), horizons[2]); l.Status != tooFew || !strings.Contains(l.Text, "8 scored verdicts") {
		t.Fatalf("%+v", l)
	}
	if l := verdictLine(nil, horizons[2]); l.Status != tooFew || l.Difference != nil || l.Range != nil {
		t.Fatalf("%+v", l)
	}
}

// The thresholds a pick was made by are named by rulesVersion. When this test
// fails, change rulesVersion with the thresholds and put both in here.
func TestRulesAreVersioned(t *testing.T) {
	sum := 0.0
	for i, v := range []float64{cashShare, goodROIC, goodBankROE, marginSlip, steepFall, sinceSlip, quarterSlip, belowOwn, lowThird, fairPE, goodFCFYield,
		fallYear, fall3y, lagIndex, lagPeers, lowRSI, longPressure, heavyDebt, thinCover, moreShares, peakEarnings, peakMargin, oneOffShare, staleDays, minPeers} {
		sum += v * float64(i+1)
	}
	if rulesVersion != "2026-12" || math.Abs(sum-11254.3) > 1e-6 {
		t.Fatalf("%s, thresholds sum to %v", rulesVersion, sum)
	}
}
