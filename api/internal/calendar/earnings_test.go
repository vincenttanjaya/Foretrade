package calendar

import (
	"math"
	"testing"
	"time"

	"github.com/vincenttanjaya/Foretrade/api/internal/market"
	"github.com/vincenttanjaya/Foretrade/api/internal/yahoo"
)

func on(session string, days ...string) []dated {
	out := make([]dated, len(days))
	for i, d := range days {
		out[i] = dated{Day: d, Session: session}
	}
	return out
}

func TestEstimate(t *testing.T) {
	// Eight quarters, 52 weeks apart to the day.
	quarters := on(After, "2025-02-26", "2025-05-28", "2025-08-27", "2025-11-19", "2026-02-25", "2026-05-27", "2026-08-26", "2026-11-18")
	for name, c := range map[string]struct {
		days           []dated
		today          string
		day, from, to  string // "" → no estimate
		session        string
		within, paired int
	}{
		"next quarter":        {quarters, "2026-12-25", "2027-02-24", "2027-02-21", "2027-02-27", After, 0, 4},
		"inside the window":   {quarters, "2027-02-26", "2027-02-26", "2027-02-26", "2027-02-27", After, 0, 4},
		"window over":         {quarters, "2027-02-28", "2027-05-26", "2027-05-23", "2027-05-29", After, 0, 4},
		"just reported early": {append(quarters[:len(quarters):len(quarters)], on(After, "2027-02-23")...), "2027-02-24", "2027-05-26", "2027-05-23", "2027-05-29", After, 1, 5},
		"no year to test":     {quarters[4:], "2026-12-25", "2027-02-24", "2027-02-14", "2027-03-06", After, 0, 0},
		"half-yearly":         {on("", "2025-03-20", "2025-08-28", "2026-03-19", "2026-08-27"), "2026-12-25", "2027-03-18", "2027-03-15", "2027-03-21", "", 0, 2},
		"one report":          {quarters[7:], "2026-12-25", "", "", "", "", 0, 0},
		"stopped reporting":   {quarters[:5], "2026-12-25", "", "", "", "", 0, 0},
		"nothing":             {nil, "2026-12-25", "", "", "", "", 0, 0},
	} {
		g, ok := estimate(c.days, c.today)
		if ok != (c.day != "") || g.day != c.day || g.from != c.from || g.to != c.to {
			t.Errorf("%s: %v %+v", name, ok, g)
			continue
		}
		if ok && (g.session != c.session || g.within != c.within || g.pairs != c.paired) {
			t.Errorf("%s: %q, within %d over %d", name, g.session, g.within, g.pairs)
		}
	}
	mixed := append(quarters[:7:7], on(Before, "2026-11-18")...)
	if g, _ := estimate(mixed, "2026-12-25"); g.session != "" {
		t.Errorf("a mixed past says %q", g.session)
	}
}

func TestMergeKeepsTheFiling(t *testing.T) {
	got := merge(on(After, "2026-08-26", "2026-11-18"), on("", "2026-08-27", "2026-05-27", "2027-02-24"))
	if len(got) != 4 || got[0].Day != "2026-05-27" || got[1].Day != "2026-08-26" || got[1].Session != After || got[3].Day != "2027-02-24" {
		t.Errorf("%+v", got)
	}
}

// The acceptance clock may be New York's or UTC: both readings give the same side of the day.
func TestFilingClock(t *testing.T) {
	for at, want := range map[string]dated{
		"2026-02-25T16:21:00Z": {"2026-02-25", After, fromSEC},  // as New York's
		"2026-02-25T21:21:00Z": {"2026-02-25", After, fromSEC},  // as UTC
		"2026-02-26T01:10:00Z": {"2026-02-25", After, fromSEC},  // 20:10 in New York, as UTC
		"2026-01-14T06:45:00Z": {"2026-01-14", Before, fromSEC}, // as New York's
		"2026-01-14T11:45:00Z": {"2026-01-14", Before, fromSEC}, // as UTC
		"2026-01-14T15:30:00Z": {"2026-01-14", "", fromSEC},
	} {
		if got := filing(instant(at)); got != want {
			t.Errorf("%s: %+v", at, got)
		}
	}
}

func TestLooseFilings(t *testing.T) {
	filed := []time.Time{instant("2026-01-28T21:05:00Z"), instant("2026-10-21T20:05:00Z")}
	// Deliveries on 2 January are not the report; 27 January, a year on, is.
	got := fromFilings(filed, []time.Time{instant("2027-01-02T14:00:00Z"), instant("2027-01-27T21:05:00Z")})
	if len(got) != 3 || got[2].Day != "2027-01-27" {
		t.Errorf("%+v", got)
	}
}

func TestYahooTimes(t *testing.T) {
	info, _ := market.Lookup("NVDA")
	at := func(s string) yahoo.Report { return yahoo.Report{At: instant(s)} }
	got := fromReports([]yahoo.Report{at("2026-02-25T21:00:00Z"), at("2026-05-27T11:00:00Z"), at("2026-08-26T04:00:00Z"),
		at("2026-08-27T16:00:00Z"), at("2026-11-18T18:00:00Z")}, venueOf(info))
	want := []dated{{"2026-02-25", After, fromYahoo}, {"2026-05-27", Before, fromYahoo},
		{"2026-08-27", "", fromYahoo}, // midnight, then corrected to a time inside the session: a date only
		{"2026-11-18", "", fromYahoo}}
	if len(got) != len(want) {
		t.Fatalf("%+v", got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("%d: %+v, want %+v", i, got[i], want[i])
		}
	}
}

func TestReportMoves(t *testing.T) {
	c := []closing{{"2026-02-23", 100}, {"2026-02-24", 110}, {"2026-02-25", 99}, {"2026-02-26", 108.9}, {"2026-02-27", 100}, {"2026-03-02", 90}}
	for name, x := range map[string]struct {
		d    dated
		want float64
		over int
	}{
		"before the open":  {dated{"2026-02-24", Before, ""}, 10, 1},
		"after the close":  {dated{"2026-02-24", After, ""}, -10, 1},
		"hour unknown":     {dated{"2026-02-25", "", ""}, -1, 2},
		"on a weekend":     {dated{"2026-02-28", After, ""}, -10, 1},
		"not closed yet":   {dated{"2026-03-02", After, ""}, 0, 0},
		"before the chart": {dated{"2026-02-23", Before, ""}, 0, 0},
	} {
		got, over, ok := reportMove(c, x.d)
		if ok != (x.over > 0) || math.Abs(got-x.want) > 1e-9 || over != x.over {
			t.Errorf("%s: %v over %d, %v", name, got, over, ok)
		}
	}
}

func TestSummary(t *testing.T) {
	var past []Move
	for i, x := range []float64{50, 1, -2, 3, -16.418, 5, 6, 7, 8} { // the first is one too many
		past = append(past, Move{addDays("2026-01-01", i), x})
	}
	m := summary("NVDA", past, 1)
	if m.N != 8 || m.MedianPct != 5.5 || m.LargestPct != -16.42 || m.LargestDay != "2026-01-05" || len(m.Past) != 8 {
		t.Errorf("%+v", m)
	}
	if summary("NVDA", nil, 1) != nil {
		t.Error("moves out of nothing")
	}
}

func TestReleaseMove(t *testing.T) {
	c := []closing{{"2026-04-01", 100}, {"2026-04-02", 101}, {"2026-04-06", 99}, {"2026-04-07", 100}}
	for at, want := range map[string]float64{
		"2026-04-03T12:30:00Z": (99.0/101 - 1) * 100,  // Good Friday: the exchange first reacts on Monday
		"2026-04-06T18:00:00Z": (99.0/101 - 1) * 100,  // 14:00 in New York
		"2026-04-06T21:00:00Z": (100.0/99 - 1) * 100,  // after its close
		"2026-04-07T03:00:00Z": (100.0/99 - 1) * 100,  // noon in Tokyo on the 7th is still the 6th, after the close
		"2026-04-02T01:00:00Z": (101.0/100 - 1) * 100, // 09:00 in Beijing on the 2nd
	} {
		if got, ok := releaseMove(c, instant(at)); !ok || math.Abs(got-want) > 1e-9 {
			t.Errorf("%s: %v %v, want %v", at, got, ok, want)
		}
	}
	if _, ok := releaseMove(c, instant("2026-04-08T12:30:00Z")); ok {
		t.Error("a move before there was one")
	}
}
