package calendar

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
	"time"
	_ "time/tzdata" // release clocks must not depend on the host's zoneinfo

	"github.com/vincenttanjaya/Foretrade/api/internal/market"
)

// series is one publisher's scheduled announcements.
type series struct {
	key    string // "fomc"; the id every event and every past move is kept under
	title  string
	about  string // what it is and why it moves prices, for someone who has never traded one
	region string // the publisher's: US, EU, JP, KR, CN
	zone   *time.Location
	clock  string // the publisher's local time, "14:00"; "": no fixed time
	major  bool   // moves the whole market often enough to warn about on a trade page
	source string // where the dates are published
	who    string // the publisher, for "check it at …"
	// days are the published local dates, oldest first. Behind a space: a time
	// of that day's own ("2026-01-22 10:00").
	days []string
	// ruled are dates the publisher has not listed one by one: they follow from
	// a rule it publishes, and are shown as such.
	ruled []string
	// name completes the title for one date ("for December"); nil: the title is enough.
	name func(day time.Time) string
	once bool // one meeting, not a schedule that runs out
}

func zone(name string) *time.Location {
	loc, err := time.LoadLocation(name)
	if err != nil {
		panic(err) // unreachable: time/tzdata is embedded
	}
	return loc
}

var (
	newYork   = zone("America/New_York")
	frankfurt = zone("Europe/Berlin")
	tokyo     = zone("Asia/Tokyo")
	seoul     = zone("Asia/Seoul")
	shanghai  = zone("Asia/Shanghai")
)

const (
	fedSource = "https://www.federalreserve.gov/monetarypolicy/fomccalendars.htm"
	beaSource = "https://www.bea.gov/news/schedule/full"
)

// macro holds the announcements that move whole markets, as their publishers
// list them. Every date was read on 2026-12-25 from the publisher's own pages
// as search extracts (this project's build machines cannot open the pages
// themselves), so a yearly check against the source of each row is due.
//
// Fed: the 2026 and 2027 meeting calendars (fomccalendars.htm), the 2027 one
// as revised on 2026-11-12 (pressreleases/monetary20261112a.htm): the
// 7–8 December meeting became 16–17 November, and the 26–27 October one is
// about strategy, with no statement. Dates here are each meeting's second day,
// when the decision comes out. The Fed calls its calendar tentative until the
// meeting before. Minutes "three weeks after the date of the policy decision":
// listed for 2026, by that rule for 2027.
//
// BLS (CPI, PPI, jobs) and BEA (PCE, GDP): their release schedules for 2026,
// with the dates the 2025 and 2026 funding lapses moved, and 2027.
//
// ECB: the Governing Council's calendars; the decision has come out at 14:15
// in Frankfurt since July 2022 (from memory, not from an extract).
// BOJ: the meeting schedules; it gives no time (it has come around noon).
// BOK: the 2026 schedule. 2027 as the press reported it on 2026-10-29 (Seoul
// Economic Daily, Edaily and others agree); the bank's own page was not read.
// PBoC: the loan prime rate comes out at 09:00 on the 20th, or the next working
// day. 2026 as published; 2027 by that rule on the State Council's 2027
// holiday and make-up working days.
var macro = []series{
	{key: "fomc", title: "Fed rate decision", region: "US", zone: newYork, clock: "14:00", major: true, who: "the Federal Reserve", source: fedSource,
		about: "The US central bank sets interest rates. The chair takes questions half an hour later, and prices often turn again then.",
		days: []string{"2026-01-28", "2026-03-18", "2026-04-29", "2026-06-17", "2026-07-29", "2026-09-16", "2026-10-28", "2026-12-09",
			"2027-01-27", "2027-03-17", "2027-04-28", "2027-06-09", "2027-07-28", "2027-09-15", "2027-11-17"},
		name: func(d time.Time) string {
			if m := d.Month(); m == time.March || m == time.June || m == time.September || d.Year() == 2026 && m == time.December || d.Year() == 2027 && m == time.November {
				return "with new forecasts"
			}
			return ""
		}},
	{key: "fomcStrategy", title: "Fed strategy meeting, no rate decision", region: "US", zone: newYork, who: "the Federal Reserve", source: fedSource, once: true,
		about: "The Fed said this meeting is about its long-term strategy: no statement and no change of rates.",
		days:  []string{"2027-10-27"}},
	{key: "fomcMinutes", title: "Fed meeting minutes", region: "US", zone: newYork, clock: "14:00", who: "the Federal Reserve", source: fedSource,
		about: "What was said at the last rate decision, three weeks later.",
		days:  []string{"2026-02-18", "2026-04-08", "2026-05-20", "2026-07-08", "2026-08-19", "2026-10-07", "2026-11-18", "2026-12-30"},
		ruled: []string{"2027-02-17", "2027-04-07", "2027-05-19", "2027-06-30", "2027-08-18", "2027-10-06", "2027-12-08"}},
	{key: "cpi", title: "US inflation (CPI)", region: "US", zone: newYork, clock: "08:30", major: true, who: "the US Bureau of Labor Statistics",
		source: "https://www.bls.gov/schedule/news_release/cpi.htm",
		about:  "Consumer prices. A surprise changes what traders expect from the Fed, and stocks move at once.",
		days: []string{"2026-01-13", "2026-02-13", "2026-03-11", "2026-04-10", "2026-05-12", "2026-06-10", "2026-07-14", "2026-08-12",
			"2026-09-11", "2026-10-14", "2026-11-10", "2026-12-10",
			"2027-01-13", "2027-02-11", "2027-03-10", "2027-04-13", "2027-05-12", "2027-06-10", "2027-07-14", "2027-08-11",
			"2027-09-14", "2027-10-14", "2027-11-10", "2027-12-10"},
		name: monthBefore},
	{key: "jobs", title: "US jobs report", region: "US", zone: newYork, clock: "08:30", major: true, who: "the US Bureau of Labor Statistics",
		source: "https://www.bls.gov/schedule/news_release/empsit.htm",
		about:  "Jobs added, unemployment and pay. Like inflation, a surprise changes what traders expect from the Fed.",
		days: []string{"2026-01-09", "2026-02-11", "2026-03-06", "2026-04-03", "2026-05-08", "2026-06-05", "2026-07-02", "2026-08-07",
			"2026-09-04", "2026-10-02", "2026-11-06", "2026-12-04",
			"2027-01-08", "2027-02-05", "2027-03-05", "2027-04-02", "2027-05-07", "2027-06-04", "2027-07-02", "2027-08-06",
			"2027-09-03", "2027-10-08", "2027-11-05", "2027-12-03"},
		name: monthBefore},
	{key: "ppi", title: "US producer prices (PPI)", region: "US", zone: newYork, clock: "08:30", who: "the US Bureau of Labor Statistics",
		source: "https://www.bls.gov/schedule/news_release/ppi.htm",
		about:  "What companies are paid for their goods: an early hint of consumer prices.",
		days: []string{"2026-01-14", "2026-01-30", "2026-02-27", "2026-03-18", "2026-04-14", "2026-05-13", "2026-06-11", "2026-07-15",
			"2026-08-13", "2026-09-10", "2026-10-15", "2026-11-13", "2026-12-15",
			"2027-01-14", "2027-02-12", "2027-03-12", "2027-04-14", "2027-05-13", "2027-06-11", "2027-07-15", "2027-08-10",
			"2027-09-10", "2027-10-15", "2027-11-12", "2027-12-15"},
		name: monthBefore},
	{key: "pce", title: "US spending and PCE prices", region: "US", zone: newYork, clock: "08:30", who: "the US Bureau of Economic Analysis", source: beaSource,
		about: "The measure of prices the Fed aims at. Most of it is known from CPI by then, so it moves prices less.",
		days: []string{"2026-01-22 10:00", "2026-02-20", "2026-03-13", "2026-04-09", "2026-04-30", "2026-05-28", "2026-06-25", "2026-07-30",
			"2026-08-26", "2026-09-30", "2026-10-29", "2026-11-25", "2026-12-23",
			"2027-01-28", "2027-02-25", "2027-03-31", "2027-04-29", "2027-05-27", "2027-06-25", "2027-07-29", "2027-08-25",
			"2027-09-30", "2027-10-28", "2027-11-24", "2027-12-22"},
		name: monthBefore},
	{key: "gdp", title: "US GDP", region: "US", zone: newYork, clock: "08:30", who: "the US Bureau of Economic Analysis", source: beaSource,
		about: "How fast the US economy grew. The first estimate of a quarter moves prices more than the two that follow.",
		days: []string{"2026-01-22", "2026-02-20", "2026-03-13", "2026-04-09", "2026-04-30", "2026-05-28", "2026-06-25", "2026-07-30",
			"2026-08-26", "2026-09-30", "2026-10-29", "2026-11-25", "2026-12-23",
			"2027-01-28", "2027-02-25", "2027-03-31", "2027-04-29", "2027-05-27", "2027-06-25", "2027-07-29", "2027-08-25",
			"2027-09-30", "2027-10-28", "2027-11-24", "2027-12-22"},
		name: func(d time.Time) string {
			if d.Before(regular) {
				return ""
			}
			nth := [3]string{"first", "second", "third"}[(int(d.Month())-1)%3]
			return fmt.Sprintf("%s estimate for Q%d", nth, ((int(d.Month())-1)/3+3)%4+1)
		}},
	{key: "ecb", title: "European Central Bank decision", region: "EU", zone: frankfurt, clock: "14:15", who: "the European Central Bank",
		source: "https://www.ecb.europa.eu/press/calendars/mgcgc/html/index.en.html",
		about:  "Interest rates for the euro area, with a press conference half an hour later.",
		days: []string{"2026-02-05", "2026-03-19", "2026-04-30", "2026-06-11", "2026-07-23", "2026-09-10", "2026-10-29", "2026-12-17",
			"2027-02-04", "2027-03-18", "2027-04-29", "2027-06-10", "2027-07-22", "2027-09-09", "2027-10-28", "2027-12-16"}},
	{key: "boj", title: "Bank of Japan decision", region: "JP", zone: tokyo, who: "the Bank of Japan",
		source: "https://www.boj.or.jp/en/mopo/mpmsche_minu/index.htm",
		about:  "Interest rates for the yen. There is no fixed time; it has usually come around noon in Tokyo. A surprise can move the yen and stocks everywhere.",
		days: []string{"2026-01-23", "2026-03-19", "2026-04-28", "2026-06-16", "2026-07-31", "2026-09-18", "2026-10-30", "2026-12-18",
			"2027-01-22", "2027-03-18", "2027-04-28", "2027-06-11", "2027-07-22", "2027-09-22", "2027-10-29", "2027-12-17"}},
	{key: "bok", title: "Bank of Korea decision", region: "KR", zone: seoul, who: "the Bank of Korea",
		source: "https://www.bok.or.kr/portal/singl/crncyPolicyDrcMtg/listYear.do?menuNo=200755",
		about:  "Interest rates for the won, in the morning in Seoul.",
		days: []string{"2026-01-15", "2026-02-26", "2026-04-10", "2026-05-28", "2026-07-16", "2026-08-27", "2026-10-22", "2026-11-26",
			"2027-01-14", "2027-02-25", "2027-04-09", "2027-05-27", "2027-07-15", "2027-08-26", "2027-10-15", "2027-11-25"}},
	{key: "lpr", title: "China loan prime rate (LPR)", region: "CN", zone: shanghai, clock: "09:00", who: "China's interbank market",
		source: "https://www.chinamoney.com.cn/english/bmklpr/",
		about:  "The rate Chinese banks price loans from. It seldom changes; a cut lifts property and bank shares.",
		days: []string{"2026-01-20", "2026-02-24", "2026-03-20", "2026-04-20", "2026-05-20", "2026-06-22", "2026-07-20", "2026-08-20",
			"2026-09-20", "2026-10-20", "2026-11-20", "2026-12-21"},
		ruled: []string{"2027-01-20", "2027-02-22", "2027-03-22", "2027-04-20", "2027-05-20", "2027-06-21", "2027-07-20", "2027-08-20",
			"2027-09-20", "2027-10-20", "2027-11-22", "2027-12-20"}},
}

// regular is when the releases the 2025 and 2026 funding lapses delayed were
// back on their usual month: before it, a date's month doesn't say what it reports.
var regular = time.Date(2026, 5, 1, 0, 0, 0, 0, time.UTC)

func monthBefore(day time.Time) string {
	if day.Before(regular) {
		return ""
	}
	return "for " + day.AddDate(0, 0, -day.Day()).Month().String()
}

// release is one dated announcement of a series.
type release struct {
	s     *series
	day   string
	at    time.Time // UTC; without a clock, the start of the day there
	clock bool
	ruled bool
}

func (s *series) releases() []release {
	out := make([]release, 0, len(s.days)+len(s.ruled))
	for i, d := range slices.Concat(s.days, s.ruled) {
		day, own, _ := strings.Cut(d, " ")
		clock := cmp.Or(own, s.clock)
		at, err := time.ParseInLocation("2006-01-02 15:04", day+" "+cmp.Or(clock, "00:00"), s.zone)
		if err != nil {
			panic("calendar: " + s.key + " has an unreadable date " + d) // a typo in the table: every test fails on it
		}
		out = append(out, release{s: s, day: day, at: at.UTC(), clock: clock != "", ruled: i >= len(s.days)})
	}
	return out
}

func (r release) event() Event {
	e := Event{ID: r.s.key + ":" + r.day, Kind: Macro, Key: r.s.key, Title: r.s.title, About: r.s.about, Day: r.day, At: r.at,
		When: Exact, Certainty: Published, Major: r.s.major, Region: r.s.region, Source: r.s.who, SourceURL: r.s.source}
	if d, err := time.Parse(time.DateOnly, r.day); err == nil && r.s.name != nil {
		if more := r.s.name(d); more != "" {
			e.Title += " " + more
		}
	}
	if !r.clock {
		e.When = AllDay
	}
	if r.ruled {
		e.Certainty = Ruled
	}
	return e
}

// moment is the instant a day's move is measured from: a release without a
// fixed time counts from noon there.
func (r release) moment() time.Time {
	if r.clock {
		return r.at
	}
	return r.at.Add(12 * time.Hour)
}

// last is the series' final known date.
func (s *series) last() string {
	all := slices.Concat(s.days, s.ruled)
	return slices.Max(all)[:len(time.DateOnly)]
}

// Horizon is a schedule and the last day it is known for.
type Horizon struct{ Key, Title, Who, Source, Last string }

// Horizons lists, earliest first, every macro schedule that ends fewer than
// market.CalendarWarnDays days after now, or already has: the publisher's next
// dates are due in macro.go. The boot log warns of them and the calendar page
// says which are missing.
func Horizons(now time.Time) []Horizon {
	return endingBy(now.UTC().AddDate(0, 0, market.CalendarWarnDays).Format(time.DateOnly))
}

// endingBy are the schedules with no date after day.
func endingBy(day string) []Horizon {
	var out []Horizon
	for i := range macro {
		if s := &macro[i]; !s.once && s.last() < day {
			out = append(out, Horizon{Key: s.key, Title: s.title, Who: s.who, Source: s.source, Last: s.last()})
		}
	}
	slices.SortFunc(out, func(a, b Horizon) int { return cmp.Or(cmp.Compare(a.Last, b.Last), cmp.Compare(a.Key, b.Key)) })
	return out
}

// optionsExpiry are the US monthly stock options expiries from through to
// (YYYY-MM-DD): the third Friday, or the trading day before when New York is
// closed. Only days on New York's verified calendar are given.
func optionsExpiry(from, to string) []Event {
	start, err := time.Parse(time.DateOnly, from)
	if err != nil {
		return nil
	}
	var out []Event
	for m := time.Date(start.Year(), start.Month(), 1, 0, 0, 0, 0, time.UTC); m.Format(time.DateOnly) <= to; m = m.AddDate(0, 1, 0) {
		day := m.AddDate(0, 0, (int(time.Friday)-int(m.Weekday())+7)%7+14)
		_, end, ok := market.SessionDay(market.NYSE, day.Format(time.DateOnly))
		if !ok {
			day = day.AddDate(0, 0, -1)
			if _, end, ok = market.SessionDay(market.NYSE, day.Format(time.DateOnly)); !ok {
				continue // past the verified calendar
			}
		}
		key := day.Format(time.DateOnly)
		if key < from || key > to {
			continue
		}
		e := Event{ID: "opex:" + key, Kind: Expiry, Key: "opex", Title: "US stock options expire", Day: key, At: end, When: Exact, Certainty: Ruled,
			Region: "US", About: "The monthly expiry. Trading is heavier than usual, and a stock can stick to a price many options were written at."}
		if m.Month()%3 == 0 {
			e.Title = "Triple witching: US options and futures expire"
			e.About = "Stock options, index options and index futures expire on the same day, four times a year. Expect the heaviest trading in the last hour."
		}
		out = append(out, e)
	}
	return out
}

// closures are the exchange holidays and early closes from through to, one event a day and kind.
func closures(from, to string) []Event {
	var out []Event
	by := map[string]int{}
	for _, c := range market.Closures(from, to) {
		kind := Holiday
		if !c.Close.IsZero() {
			kind = HalfDay
		}
		id := kind + ":" + c.Day
		i, ok := by[id]
		if !ok {
			i = len(out)
			by[id] = i
			d, _ := time.Parse(time.DateOnly, c.Day)
			out = append(out, Event{ID: id, Kind: kind, Key: kind, Day: c.Day, At: d, When: AllDay, Certainty: Published, Source: "the exchanges"})
		}
		loc, _ := market.VenueZone(c.Venue)
		out[i].Venues = append(out[i].Venues, Venue{Code: c.Venue, City: market.Cities[c.Venue], Closes: closesAt(c.Close, loc)})
	}
	for i := range out {
		names := make([]string, len(out[i].Venues))
		for j, v := range out[i].Venues {
			names[j] = v.City
			if v.Closes != "" {
				names[j] += " " + v.Closes
			}
		}
		if out[i].Kind == HalfDay {
			out[i].Title = "Early close: " + strings.Join(names, ", ")
			out[i].About = "These exchanges stop earlier than usual (times are their own). Perpetuals trade on, with thinner books."
		} else {
			out[i].Title = "Closed: " + strings.Join(names, ", ")
			out[i].About = "No share trading there today. Perpetuals on those shares trade on, with thinner books and no share price to follow."
		}
	}
	return out
}

func closesAt(t time.Time, loc *time.Location) string {
	if t.IsZero() || loc == nil {
		return ""
	}
	return t.In(loc).Format("15:04")
}
