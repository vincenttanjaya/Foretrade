package value

import (
	"encoding/json"
	"slices"
	"testing"
	"time"

	"github.com/vincenttanjaya/Foretrade/api/internal/yahoo"
)

func TestReplayDates(t *testing.T) {
	d := replayDates(date("2026-12-26"))
	if len(d) != 59 || dstr(d[0]) != "2021-12-31" || dstr(d[58]) != "2026-10-31" { // a month after November's end is not over
		t.Fatalf("%d dates, %s to %s", len(d), dstr(d[0]), dstr(d[len(d)-1]))
	}
	for _, on := range d {
		if on.AddDate(0, 0, 1).Day() != 1 {
			t.Errorf("%s is not a month's end", dstr(on))
		}
	}
	if again := replayDates(date("2026-12-29")); !slices.Equal(again, d) {
		t.Error("the dates depend on the day the test runs")
	}
}

// fell is ten years of a stock that lost 40% in the seven months to its end.
func fell(end time.Time, symbol string) yahoo.Chart {
	return named(bars(end, 10, "USD", func(x float64) float64 {
		if x > 0.94 {
			return 125 * (1 - 0.4*(x-0.94)/0.06)
		}
		return 100 + 25*x/0.94
	}), symbol)
}

func company5y(t *testing.T, symbol string, end time.Time, acc accounts) timeline {
	h := timeline{info: asset(t, symbol), daily: fell(end, symbol), index: bars(end, 10, "USD", func(x float64) float64 { return 3000 + 3000*x }).Bars}
	if acc.Source == srcSEC {
		h.sec = acc
	} else {
		h.yahoo = acc
	}
	return h
}

func js(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// tomorrow is h with a future nobody could have known: every close, index
// level and exchange rate after on times ten, every later filing's figures
// upside down, and a restatement of all that was known, filed the day after.
func tomorrow(h timeline, on time.Time) timeline {
	wreck := func(in []yahoo.Bar) []yahoo.Bar {
		out := slices.Clone(in)
		for i, b := range out {
			if parse(b.T.Format(time.DateOnly)).After(on) {
				out[i] = yahoo.Bar{T: b.T, O: b.O * 10, H: b.H * 10, L: b.L * 10, C: b.C * 10, Adj: b.Adj * 10, V: b.V}
			}
		}
		return out
	}
	h.daily.Bars, h.index = wreck(h.daily.Bars), wreck(h.index)
	h.fx = slices.Clone(h.fx)
	for i := range h.fx {
		if h.fx[i].T.After(on) {
			h.fx[i].V *= 10
		}
	}
	for _, a := range []*accounts{&h.yahoo, &h.sec} {
		var facts []Fact
		for _, f := range a.Facts {
			if f.Filed.After(on) {
				f.Value *= -7
			} else {
				again := f
				again.Filed, again.Value, again.Accession = on.AddDate(0, 0, 1), f.Value*-3, "restated"
				facts = append(facts, again)
			}
			facts = append(facts, f)
		}
		a.Facts = facts
	}
	return h
}

// The test that matters: whatever is filed, corrected or traded after a day
// changes nothing the rules see on that day.
func TestThePastDoesNotSeeTheFuture(t *testing.T) {
	end := date("2026-12-23")
	mu, ccy := yahooFacts(t, "MU", today)
	foreign := company5y(t, "MU", end, accounts{Source: srcYahoo, Currency: "TWD", Facts: mu})
	for d := date("2016-12-01"); !d.After(end); d = d.AddDate(0, 0, 1) {
		foreign.fx = append(foreign.fx, yahoo.Point{T: d, V: 1.0 / 32})
	}
	split := company5y(t, "NVDA", end, recorded(t, "nvda"))
	split.splits = []yahoo.Split{{At: date("2024-06-10"), Ratio: 10}}
	for name, h := range map[string]timeline{
		"made up":               company5y(t, "PFE", end, accounts{Source: srcSEC, Currency: "USD", Facts: steady(date("2026-09-30"), 0.1)}),
		"SEC":                   company5y(t, "AAPL", end, recorded(t, "aapl")),
		"SEC, split":            split,
		"Yahoo":                 company5y(t, "MU", end, accounts{Source: srcYahoo, Currency: ccy, Facts: mu}),
		"Yahoo, other currency": foreign,
	} {
		seen := 0
		for _, on := range replayDates(today) {
			real, ok := measure(h.asOf(on))
			future, ok2 := measure(tomorrow(h, on).asOf(on))
			if ok != ok2 || js(t, real) != js(t, future) {
				t.Fatalf("%s on %s: the future shows\n%s\n%s", name, dstr(on), js(t, real), js(t, future))
			}
			if real.EPS != nil {
				seen++
				if f := parse(real.EPS.Filed); f.After(on) {
					t.Fatalf("%s on %s uses earnings filed %s", name, dstr(on), real.EPS.Filed)
				}
			}
			if real.PriceDate > dstr(on) {
				t.Fatalf("%s on %s is priced on %s", name, dstr(on), real.PriceDate)
			}
		}
		if seen < 12 {
			t.Errorf("%s: only %d dates had earnings, so little was tested", name, seen)
		}
	}
	// The check itself can fail: the next month end does see that future.
	h := company5y(t, "PFE", end, accounts{Source: srcSEC, Currency: "USD", Facts: steady(date("2026-09-30"), 0.1)})
	on, next := date("2025-06-30"), date("2025-07-31")
	a, _ := measure(h.asOf(next))
	b, _ := measure(tomorrow(h, on).asOf(next))
	if js(t, a) == js(t, b) {
		t.Fatal("the future was never changed")
	}
}

// A past day seen now is what the job would have measured on that day.
func TestThePastIsWhatTheJobWouldHaveSeen(t *testing.T) {
	end, on := date("2026-12-23"), date("2025-08-31")
	h := company5y(t, "PFE", end, accounts{Source: srcSEC, Currency: "USD", Facts: steady(date("2026-09-30"), 0.1)})
	var then timeline = h
	then.daily.Bars = slices.DeleteFunc(slices.Clone(h.daily.Bars), func(b yahoo.Bar) bool { return b.T.After(on.Add(23*time.Hour)) || b.T.Before(on.AddDate(-5, 0, 0)) })
	live := inputs{info: h.info, acc: h.sec, daily: then.daily, index: h.index[:len(then.daily.Bars)], now: slotOn(on)}
	live.index = slices.DeleteFunc(slices.Clone(h.index), func(b yahoo.Bar) bool { return b.T.After(on.Add(23 * time.Hour)) })
	want, _ := measure(live)
	got, _ := measure(h.asOf(on))
	if js(t, got) != js(t, want) {
		t.Fatalf("got  %s\nwant %s", js(t, got), js(t, want))
	}
}

// What is stored for the test judges the same as the full measurement.
func TestSlimRecordsJudgeTheSame(t *testing.T) {
	r, in := sold(t)
	a, b := assess(r, in.info, peers{}, today, today), assess(slim(r), in.info, peers{}, today, today)
	if a.Fit != b.Fit || js(t, a.Trap) != js(t, b.Trap) || js(t, a.Business) != js(t, b.Business) || js(t, a.Cheap) != js(t, b.Cheap) || js(t, a.Pressure) != js(t, b.Pressure) {
		t.Fatalf("%s and %s\n%s\n%s", a.Fit, b.Fit, js(t, a.Trap), js(t, b.Trap))
	}
	if len(js(t, slim(r))) > 6000 {
		t.Errorf("%d bytes a company a month", len(js(t, slim(r))))
	}
}

// Picks of the whole test, from two companies: the one that fell is picked
// once a year, the other is only what it is compared with, and a result filed
// later changes neither the day nor the number of picks before it.
func TestPastTest(t *testing.T) {
	end := date("2026-12-23")
	dates := replayDates(today)
	good := accounts{Source: srcSEC, Currency: "USD", Facts: steady(date("2026-09-30"), 0.1)}
	run := func(hs ...timeline) *pastTest {
		p := newPastTest(map[string]closes{"^GSPC": closesOf(yahoo.Chart{Meta: yahoo.Meta{Timezone: "America/New_York"}, Bars: hs[0].index})}, today)
		for _, on := range dates {
			var rows []pastRow
			for _, h := range hs {
				rows = append(rows, h.rows([]time.Time{on}, today)...)
			}
			p.day(on, rows)
		}
		return p
	}
	sick, dull := company5y(t, "PFE", end, good), company5y(t, "LLY", end, good)
	dull.daily = named(bars(end, 10, "USD", func(x float64) float64 { return 100 + 100*x }), "LLY")
	p := run(sick, dull)
	r := p.result()
	on, ok := p.last["PFE"]
	if !ok || r.Picks != 1 || len(p.last) != 1 || r.Companies != 2 || r.Judged <= r.Dates || r.Dated != r.Judged || r.Thin == 0 {
		t.Fatalf("%v %+v", p.last, r)
	}
	one := p.by[30]
	if len(one) != 1 || one[0].On != on || one[0].Move.Price >= 0 || one[0].Index == nil || *one[0].Index <= 0 || one[0].List.N != 2 {
		t.Fatalf("%+v", one)
	}
	if n := len(p.by[182]); n != 0 {
		t.Fatalf("%d results over six months that are not over", n)
	}
	later := tomorrow(sick, on)
	if q := run(later, dull); q.last["PFE"] != on || q.r.Picks < 1 {
		t.Fatalf("a later filing moved the pick from %s to %s", dstr(on), dstr(q.last["PFE"]))
	}
	// The same filing a month earlier would have stopped it.
	if q := run(tomorrow(sick, on.AddDate(0, -2, 0)), dull); q.last["PFE"] == on {
		t.Fatal("the filing makes no difference at all, so the test above proves nothing")
	}
}
