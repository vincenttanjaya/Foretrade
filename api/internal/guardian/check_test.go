package guardian

import (
	"math/rand/v2"
	"slices"
	"strings"
	"testing"
	"time"
)

var noon = time.Date(2026, 12, 23, 12, 0, 0, 0, time.UTC) // a Wednesday

// nvda is a healthy real position: 30% away, a stop that works, nothing due.
func nvda() Seen {
	return Seen{Key: "real:a:NVDAUSDT:long", Account: Real, AccountID: "a", Symbol: "NVDA", Contract: "NVDAUSDT", Known: true, Side: "long", Leverage: 20,
		Away: new(30.0), Liquidation: new(126.0), Stops: "set", Stop: new(160.0), Covers: true, Margin: new(500.0), Paid: new(0.0), PerDay: new(0.0)}
}

// run plays views through judge, one every gap, and returns what each made it say.
func run(set Settings, gap time.Duration, views ...Seen) []string {
	var st State
	var out []string
	now := noon
	for _, x := range views {
		var checks []string
		st, checks = judge(set, x, st, false, now)
		out = append(out, strings.Join(checks, "+"))
		now = now.Add(gap)
	}
	return out
}

func at(away float64, day *float64) Seen {
	x := nvda()
	x.Away, x.Day = &away, day
	return x
}

func TestLiquidationSteps(t *testing.T) {
	const l = Liquidation
	for _, c := range []struct {
		name string
		day  *float64
		away []float64
		want []string
	}{
		{"far away", nil, []float64{30, 12, 5.01}, []string{"", "", ""}},
		{"each step once, on the way down", nil, []float64{6, 5, 4.9, 4, 3, 2.9, 1, 0.9}, []string{"", l, "", "", l, "", l, ""}},
		{"a gap over every step says one thing", nil, []float64{30, 0.8, 0.7}, []string{"", l, ""}},
		{"through the liquidation", nil, []float64{0.9, 0, -2, -3}, []string{l, l, "", ""}},
		{"flapping on a step", nil, []float64{5.1, 4.9, 5.1, 4.9, 5.2, 4.8}, []string{"", l, "", "", "", ""}},
		{"flapping on the last step", nil, []float64{1.1, 0.9, 1.4, 0.9, 1.2, 0.99}, []string{l, l, "", "", "", ""}},
		{"up a step and down again within its margin", nil, []float64{2.9, 3.4, 2.9}, []string{l, "", ""}},
		// Away from it, and back within the hour: still the same event. A worse step is news at any time.
		{"back too soon", nil, []float64{4.9, 9, 4.9, 2.5}, []string{l, "", "", l}},
		// 2% is a normal day: three of them reach further than 5%.
		{"in the stock's own days", new(2.0), []float64{6.1, 6, 3.1, 3, 1}, []string{"", l, "", l, l}},
		{"a calm index counts in percent", new(0.4), []float64{5.1, 5}, []string{"", l}},
	} {
		var views []Seen
		for _, a := range c.away {
			views = append(views, at(a, c.day))
		}
		if got := run(Defaults(), time.Minute, views...); !slices.Equal(got, c.want) {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
	// Recovered for good and back a day later, it is a new event.
	if got := run(Defaults(), 2*time.Hour, at(4.9, nil), at(9, nil), at(4.9, nil)); !slices.Equal(got, []string{l, "", l}) {
		t.Errorf("re-armed: %q", got)
	}
	// Back too soon and still there when the hour is over.
	if got := run(Defaults(), 25*time.Minute, at(4.9, nil), at(9, nil), at(4.9, nil), at(4.9, nil), at(4.9, nil)); !slices.Equal(got, []string{l, "", "", l, ""}) {
		t.Errorf("stayed: %q", got)
	}
}

// Whatever the price does, a message is always about something worse than the
// last, or comes after a real recovery and an hour.
func TestLiquidationNeverNags(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 2))
	set := Defaults()
	for range 300 {
		var st State
		away, now := 8.0, noon
		lastLevel, lastAt, best := 0, time.Time{}, 100.0
		for range 500 {
			away += r.NormFloat64() * 0.6
			away = max(away, -1)
			best = max(best, away)
			now = now.Add(30 * time.Second)
			x := at(away, nil)
			var said []string
			st, said = judge(set, x, st, false, now)
			if len(said) == 0 {
				if lv := set.step(away, nil, false); lv > st.Liquidation.Level && now.Sub(*st.Liquidation.Said) >= liquidationAgain {
					t.Fatalf("silent at step %d, %.2f%% away", lv, away)
				}
				continue
			}
			level := set.step(away, nil, false)
			if level <= lastLevel {
				if now.Sub(lastAt) < liquidationAgain {
					t.Fatalf("step %d said again after %s", level, now.Sub(lastAt))
				}
				if limit := set.Liquidation.Steps[min(level, steps)-1].Pct; level <= steps && best <= limit+atLeast {
					t.Fatalf("step %d said again, though it only got to %.2f%%", level, best)
				}
			}
			lastLevel, lastAt, best = level, now, away
		}
	}
}

func TestPaperIsNeverPastItsLiquidation(t *testing.T) {
	x := at(0.5, nil)
	x.Account = Paper
	y := x
	y.Away = new(-1.0)
	if got := run(Defaults(), time.Minute, x, y); !slices.Equal(got, []string{Liquidation, ""}) {
		t.Errorf("%q", got) // the paper account closes it within seconds and says so itself
	}
}

func TestStops(t *testing.T) {
	bare := nvda()
	bare.Stops, bare.Stop, bare.Covers = "none", nil, false
	unknown := bare
	unknown.Stops = "unknown"
	if got := run(Defaults(), 5*time.Minute, bare, bare, bare, bare, unknown, bare); !slices.Equal(got, []string{"", "", NoStop, "", "", ""}) {
		t.Errorf("no stop: %q", got)
	}
	// A stop set in the first minutes, and one moved: nothing to say.
	if got := run(Defaults(), 4*time.Minute, bare, bare, nvda(), bare, bare, nvda()); !slices.Equal(got, make([]string, 6)) {
		t.Errorf("setting one: %q", got)
	}
	// Taken off much later, it is said again.
	if got := run(Defaults(), 4*time.Hour, bare, bare, nvda(), bare, bare); !slices.Equal(got, []string{"", NoStop, "", "", NoStop}) {
		t.Errorf("taken off: %q", got)
	}
	one := bare
	one.Leverage = 1
	if got := run(Defaults(), time.Hour, one, one, one); !slices.Equal(got, make([]string, 3)) {
		t.Errorf("no leverage: %q", got)
	}
	beyond := nvda()
	beyond.Stop, beyond.StopBeyond, beyond.Covers = new(120.0), true, false
	edge := beyond // the liquidation wobbles past the stop and back
	edge.Stop, edge.StopBeyond = new(126.1), false
	if got := run(Defaults(), 3*time.Minute, beyond, beyond, edge, beyond, nvda(), beyond, beyond); !slices.Equal(got, []string{"", StopBeyond, "", "", "", "", ""}) {
		t.Errorf("stop beyond: %q", got)
	}
}

func TestFunding(t *testing.T) {
	paid := func(usd, margin float64) Seen {
		x := nvda()
		x.Paid, x.Margin = &usd, &margin
		return x
	}
	if got := run(Defaults(), time.Hour, paid(49, 500), paid(50, 500), paid(60, 500), paid(100, 500), paid(200, 500), paid(900, 500)); !slices.Equal(got, []string{"", Paid, "", Paid, Paid, ""}) {
		t.Errorf("paid: %q", got)
	}
	// Half of it closed: the same funding on half the margin is not news.
	if got := run(Defaults(), time.Hour, paid(30, 500), paid(30, 250), paid(30, 100)); !slices.Equal(got, make([]string, 3)) {
		t.Errorf("a part closed: %q", got)
	}
	// Received: nothing to say.
	if got := run(Defaults(), time.Hour, paid(-300, 500)); got[0] != "" {
		t.Errorf("received: %q", got)
	}
	rate := func(usd float64) Seen {
		x := nvda()
		x.PerDay = &usd
		return x
	}
	// One dear hour is nothing. A rate that wobbles round the limit is one event.
	if got := run(Defaults(), 30*time.Minute, rate(12), rate(3), rate(12), rate(11), rate(12), rate(9), rate(12), rate(12)); !slices.Equal(got, []string{"", "", "", "", Dear, "", "", ""}) {
		t.Errorf("dear: %q", got)
	}
	x := nvda()
	x.Margin, x.Paid, x.PerDay = nil, nil, nil
	if got := run(Defaults(), time.Hour, x, x); !slices.Equal(got, make([]string, 2)) {
		t.Errorf("unknown: %q", got)
	}
}

func TestBlind(t *testing.T) {
	dark := at(4, nil)
	dark.Blind, dark.Away = noPrice, nil
	// Short gaps pass. A long one is said once, and coming back repeats nothing that was said before it.
	if got := run(Defaults(), 6*time.Minute, at(4, nil), dark, at(4, nil), dark, dark, dark, dark, at(4, nil), dark, dark, dark); !slices.Equal(got,
		[]string{Liquidation, "", "", "", "", Blind, "", "", "", "", ""}) {
		t.Errorf("%q", got)
	}
	// The price comes back much closer.
	if got := run(Defaults(), 6*time.Minute, at(9, nil), dark, dark, dark, at(0.5, nil)); !slices.Equal(got, []string{"", "", "", Blind, Liquidation}) {
		t.Errorf("a gap in the dark: %q", got)
	}
	// Old numbers judge nothing, whatever they say.
	old := at(0.5, nil)
	old.Blind, old.Stale, old.Stops, old.StopBeyond, old.Paid = noAnswer, true, "none", true, new(400.0)
	if got := run(Defaults(), 20*time.Minute, old, old, old); !slices.Equal(got, []string{"", Blind, ""}) {
		t.Errorf("stale: %q", got)
	}
	safe := dark
	safe.Leverage = 1
	if got := run(Defaults(), time.Hour, safe, safe); !slices.Equal(got, make([]string, 2)) {
		t.Errorf("no leverage: %q", got)
	}
}

func TestBreakAndResults(t *testing.T) {
	set := Defaults()
	ahead := func(hours float64, away float64, n int, worst float64) Seen {
		x := at(away, nil)
		x.Break = &Closed{City: "New York", Venue: "NYSE", From: noon.Add(time.Duration(hours * float64(time.Hour))), To: noon.Add(80 * time.Hour), N: n, Worst: worst}
		return x
	}
	for _, c := range []struct {
		name string
		x    Seen
		want bool
	}{
		{"too early", ahead(13, 6, 10, 5), false},
		{"in reach of the worst", ahead(11, 9, 10, 5), true},
		{"further than twice the worst", ahead(11, 11, 10, 5), false},
		{"nothing measured", ahead(11, 11, 0, 0), true},
		{"nothing measured, and far", ahead(11, 40, 0, 0), false},
		{"already shut", ahead(-1, 6, 10, 5), false},
	} {
		if got := run(set, time.Minute, c.x, c.x)[0] == Break; got != c.want {
			t.Errorf("%s: %v", c.name, got)
		}
	}
	x := ahead(11, 6, 10, 5)
	if got := run(set, time.Minute, x, x, x); !slices.Equal(got, []string{Break, "", ""}) {
		t.Errorf("once: %q", got)
	}
	x = nvda()
	x.Away = nil // nothing liquidates it
	x.Break = ahead(11, 6, 10, 5).Break
	if got := run(set, time.Minute, x); got[0] != "" {
		t.Errorf("no liquidation: %q", got)
	}
	x.Blind = noPrice
	if got := run(set, time.Minute, x); got[0] != Break {
		t.Errorf("unknown must not read as safe: %q", got)
	}

	due := func(hours float64, id string, reminded bool) Seen {
		x := nvda()
		x.Leverage, x.Away = 1, nil // results matter without leverage too
		start := noon.Add(time.Duration(hours * float64(time.Hour)))
		x.Report = &Report{ID: id, Name: "NVIDIA", Start: start, End: start.Add(6 * time.Hour), Reminded: reminded}
		return x
	}
	if got := run(set, time.Minute, due(73, "q4", false), due(71, "q4", false), due(70, "q4", false), due(90, "q4", false), due(60, "moved", false)); !slices.Equal(got, []string{"", Results, "", "", Results}) {
		t.Errorf("results: %q", got)
	}
	if got := run(set, time.Minute, due(20, "q4", true), due(30, "q4", true)); !slices.Equal(got, []string{"", Results}) {
		t.Errorf("the calendar's own reminder covers the last day: %q", got)
	}
}

func TestSnoozeAndSwitches(t *testing.T) {
	set, now := Defaults(), noon
	bare := at(4, nil)
	bare.Stops, bare.Stop, bare.Covers = "none", nil, false
	st, _ := judge(set, bare, State{}, false, now)
	st.Snoozed = st.Liquidation.Level // what the snooze button stores
	step := func(x Seen, muted bool, after time.Duration) []string {
		now = now.Add(after)
		var said []string
		st, said = judge(set, x, st, muted, now)
		return said
	}
	if got := step(bare, true, time.Hour); len(got) != 0 {
		t.Errorf("snoozed: %q", got)
	}
	far := bare
	far.Away = new(9.0)
	step(far, true, time.Hour)
	if got := step(bare, true, 2*time.Hour); len(got) != 0 {
		t.Errorf("no closer than when it was snoozed: %q", got)
	}
	near := bare
	near.Away = new(2.5)
	if got := step(near, true, time.Minute); !slices.Equal(got, []string{Liquidation}) {
		t.Errorf("closer than when it was snoozed: %q", got)
	}
	if got := step(near, false, time.Hour); !slices.Equal(got, []string{NoStop}) {
		t.Errorf("after the snooze what is still true is said: %q", got)
	}

	set.Liquidation.On, set.NoStop.On = false, false
	if got := step(at(0.2, nil), false, time.Hour); len(got) != 0 || st.Liquidation != (Mark{}) {
		t.Errorf("off: %q %+v", got, st)
	}
	set.Liquidation.On = true
	if got := step(at(0.2, nil), false, time.Minute); !slices.Equal(got, []string{Liquidation}) {
		t.Errorf("on again: %q", got)
	}
}
