package calendar

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/vincenttanjaya/Foretrade/api/internal/market"
)

func date(s string) time.Time {
	d, err := time.Parse(time.DateOnly, s)
	if err != nil {
		panic(err)
	}
	return d
}

func instant(s string) time.Time {
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		panic(err)
	}
	return t
}

func TestMacroTable(t *testing.T) {
	weekday := map[string]time.Weekday{"fomc": time.Wednesday, "ecb": time.Thursday}
	count := map[string]int{"fomc": 15, "cpi": 24, "jobs": 24, "ppi": 25, "pce": 25, "gdp": 25, "ecb": 16, "boj": 16, "bok": 8, "lpr": 24, "fomcMinutes": 15}
	for i := range macro {
		s := &macro[i]
		rs := s.releases()
		if n := count[s.key]; n != 0 && len(rs) != n {
			t.Errorf("%s has %d dates, want %d", s.key, len(rs), n)
		}
		for j, r := range rs {
			d := date(r.day)
			if j > 0 && r.day <= rs[j-1].day {
				t.Errorf("%s: %s is not after %s", s.key, r.day, rs[j-1].day)
			}
			if want, ok := weekday[s.key]; ok && d.Weekday() != want {
				t.Errorf("%s on %s is a %s", s.key, r.day, d.Weekday())
			}
			// 2026-09-20, a Sunday, was a working day in China, and the rate came out.
			if (d.Weekday() == time.Saturday || d.Weekday() == time.Sunday) && r.day != "2026-09-20" {
				t.Errorf("%s on %s is a weekend", s.key, r.day)
			}
			if got := r.at.In(s.zone).Format(time.DateOnly); got != r.day {
				t.Errorf("%s %s falls on %s there", s.key, r.day, got)
			}
		}
		if !strings.HasPrefix(s.source, "https://") || s.who == "" || s.about == "" {
			t.Errorf("%s lacks a source, a publisher or an explanation", s.key)
		}
	}
	// PCE and GDP come out together.
	for _, k := range []string{"pce", "gdp"} {
		if a, b := find(k).releases(), find("pce").releases(); len(a) != len(b) || a[13].day != b[13].day {
			t.Errorf("%s and pce differ", k)
		}
	}
}

func find(key string) *series {
	return &macro[slices.IndexFunc(macro, func(s series) bool { return s.key == key })]
}

func event(t *testing.T, key, day string) Event {
	t.Helper()
	for _, r := range find(key).releases() {
		if r.day == day {
			return r.event()
		}
	}
	t.Fatalf("no %s on %s", key, day)
	return Event{}
}

// Clocks: New York changes in March and November, Frankfurt a few weeks later or earlier, Asia never.
func TestMacroTimesAreUTC(t *testing.T) {
	for _, c := range []struct{ key, day, want string }{
		{"fomc", "2027-01-27", "2027-01-27T19:00:00Z"},
		{"fomc", "2027-03-17", "2027-03-17T18:00:00Z"}, // US summer time began on 14 March
		{"cpi", "2027-03-10", "2027-03-10T13:30:00Z"},
		{"cpi", "2027-04-13", "2027-04-13T12:30:00Z"},
		{"jobs", "2027-11-05", "2027-11-05T12:30:00Z"}, // it ends on the 7th
		{"pce", "2026-01-22", "2026-01-22T15:00:00Z"},  // that day's own time
		{"ecb", "2027-03-18", "2027-03-18T13:15:00Z"},  // Europe is still on winter time
		{"ecb", "2027-04-29", "2027-04-29T12:15:00Z"},
		{"lpr", "2027-01-20", "2027-01-20T01:00:00Z"},
	} {
		if e := event(t, c.key, c.day); !e.At.Equal(instant(c.want)) || e.When != Exact {
			t.Errorf("%s %s: %s %s, want %s", c.key, c.day, e.At, e.When, c.want)
		}
	}
	if e := event(t, "boj", "2027-01-22"); e.When != AllDay || !e.At.Equal(instant("2027-01-21T15:00:00Z")) {
		t.Errorf("boj: %s %s", e.When, e.At)
	}
}

func TestMacroSaysWhatItIs(t *testing.T) {
	for _, c := range []struct{ key, day, title, certainty string }{
		{"cpi", "2027-01-13", "US inflation (CPI) for December", Published},
		{"cpi", "2026-02-13", "US inflation (CPI)", Published}, // delayed by a lapse: no month claimed
		{"gdp", "2027-01-28", "US GDP first estimate for Q4", Published},
		{"gdp", "2027-05-27", "US GDP second estimate for Q1", Published},
		{"fomc", "2027-03-17", "Fed rate decision with new forecasts", Published},
		{"fomc", "2027-11-17", "Fed rate decision with new forecasts", Published},
		{"fomc", "2027-01-27", "Fed rate decision", Published},
		{"fomcMinutes", "2027-02-17", "Fed meeting minutes", Ruled},
		{"lpr", "2027-02-22", "China loan prime rate (LPR)", Ruled},
	} {
		if e := event(t, c.key, c.day); e.Title != c.title || e.Certainty != c.certainty {
			t.Errorf("%s %s: %q %s", c.key, c.day, e.Title, e.Certainty)
		}
	}
	// The October 2027 meeting decides nothing, so it must not read as a decision.
	for _, r := range find("fomc").releases() {
		if strings.HasPrefix(r.day, "2027-10") {
			t.Error("a rate decision in October 2027")
		}
	}
}

func TestHorizons(t *testing.T) {
	keys := func(h []Horizon) string {
		var out []string
		for _, x := range h {
			out = append(out, x.Key)
		}
		return strings.Join(out, " ")
	}
	if got := keys(Horizons(date("2026-12-25"))); got != "bok" {
		t.Errorf("end of 2026: %q", got)
	}
	// The one strategy meeting is no schedule; everything else is due by the end of 2027.
	if got := Horizons(date("2027-12-01")); len(got) != len(macro)-1 {
		t.Errorf("end of 2027: %q", keys(got))
	}
}

func TestOptionsExpiry(t *testing.T) {
	by := map[string]Event{}
	for _, e := range optionsExpiry("2026-01-01", "2028-12-31") {
		by[e.Day] = e
	}
	if len(by) != 36 {
		t.Errorf("%d expiries in three years", len(by))
	}
	for day, triple := range map[string]bool{
		"2027-01-15": false, "2027-03-19": true, "2027-09-17": true, "2027-12-17": true,
		"2026-06-18": true, "2027-06-17": true, // the third Friday was Juneteenth
	} {
		e, ok := by[day]
		if !ok || strings.HasPrefix(e.Title, "Triple") != triple {
			t.Errorf("%s: %v %q", day, ok, e.Title)
		}
	}
	if e := by["2027-03-19"]; !e.At.Equal(instant("2027-03-19T20:00:00Z")) {
		t.Errorf("at %s", e.At)
	}
	if got := optionsExpiry("2029-01-01", "2029-12-31"); len(got) != 0 {
		t.Errorf("expiries past the verified calendar: %v", got)
	}
}

func TestClosuresAreOneEventADay(t *testing.T) {
	got := closures("2026-12-24", "2027-01-01")
	var days []string
	for _, e := range got {
		days = append(days, e.ID)
	}
	want := []string{"halfDay:2026-12-24", "holiday:2026-12-25", "holiday:2026-12-31", "halfDay:2026-12-31", "holiday:2027-01-01"}
	slices.Sort(days)
	slices.Sort(want)
	if !slices.Equal(days, want) {
		t.Fatalf("%v", days)
	}
	if e := got[0]; e.Title != "Early close: Hong Kong 12:00, New York 13:00, Singapore 12:00" {
		t.Errorf("%q", e.Title)
	}
	if e := got[len(got)-1]; len(e.Venues) != 8 { // every exchange we have a calendar for
		t.Errorf("New Year's Day closes %d", len(e.Venues))
	}
}

func TestSessionDay(t *testing.T) {
	open, end, ok := market.SessionDay(market.NYSE, "2026-11-27")
	if !ok || !open.Equal(instant("2026-11-27T14:30:00Z")) || !end.Equal(instant("2026-11-27T18:00:00Z")) {
		t.Errorf("half day: %s %s %v", open, end, ok)
	}
	for _, day := range []string{"2026-11-26", "2026-11-28", "2031-01-02", "soon"} {
		if _, _, ok := market.SessionDay(market.NYSE, day); ok {
			t.Errorf("%s is a session", day)
		}
	}
	if _, end, _ := market.SessionDay(market.TSE, "2027-01-04"); !end.Equal(instant("2027-01-04T06:30:00Z")) {
		t.Errorf("Tokyo closes %s", end)
	}
}
