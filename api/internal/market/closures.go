package market

import (
	"cmp"
	"slices"
	"time"
)

// Cities are where the exchanges with a verified calendar (session.go) trade, in plain words.
var Cities = map[string]string{NYSE: "New York", KRX: "Seoul", TSE: "Tokyo", HKEX: "Hong Kong", SSE: "Shanghai",
	SGX: "Singapore", SET: "Bangkok", TWSE: "Taipei"}

// Closure is a weekday on which an exchange doesn't trade, or closes early.
type Closure struct {
	Venue string
	Day   string    // the exchange's own date, YYYY-MM-DD
	Close time.Time // UTC; zero: closed all day
}

// Closures are the published closures and early closes of every exchange with a
// verified calendar, on dates from through to (YYYY-MM-DD), by day and venue.
func Closures(from, to string) []Closure {
	var out []Closure
	for venue, c := range calendars {
		for day := range c.holidays {
			if day >= from && day <= to {
				out = append(out, Closure{Venue: venue, Day: day})
			}
		}
		for day, h := range c.short {
			if day >= from && day <= to && h.close > 0 {
				if _, end, ok := SessionDay(venue, day); ok {
					out = append(out, Closure{Venue: venue, Day: day, Close: end})
				}
			}
		}
	}
	slices.SortFunc(out, func(a, b Closure) int { return cmp.Or(cmp.Compare(a.Day, b.Day), cmp.Compare(a.Venue, b.Venue)) })
	return out
}

// SessionDay is when venue's regular session opens and closes, in UTC, on its
// own date day (YYYY-MM-DD). ok is false on a day it doesn't trade and where
// no verified calendar covers day.
func SessionDay(venue, day string) (open, close time.Time, ok bool) {
	c := calendars[venue]
	if c == nil {
		return open, close, false
	}
	d, err := time.ParseInLocation(time.DateOnly, day, c.loc)
	if err != nil || !c.verified(d) {
		return open, close, false
	}
	s := c.sessionsOn(d)
	if len(s) == 0 {
		return open, close, false
	}
	return s[0][0].UTC(), s[len(s)-1][1].UTC(), true
}

// VenueHours is venue's regular trading day as times of its own day; false without a calendar.
func VenueHours(venue string) (open, close time.Duration, ok bool) {
	c := calendars[venue]
	if c == nil {
		return 0, 0, false
	}
	return time.Duration(c.hours.open) * time.Minute, time.Duration(c.hours.close) * time.Minute, true
}

// VenueZone is venue's clock; false without a calendar.
func VenueZone(venue string) (*time.Location, bool) {
	if c := calendars[venue]; c != nil {
		return c.loc, true
	}
	return nil, false
}

// LastVerified is each exchange's last day with a verified calendar (YYYY-MM-DD).
func LastVerified() map[string]string {
	out := make(map[string]string, len(calendars))
	for venue, c := range calendars {
		out[venue] = c.lastVerifiedDay().Format(time.DateOnly)
	}
	return out
}

// SessionCloses are when venue's next n regular sessions that open after t close, in UTC. Fewer than n when its
// verified calendar ends first; ok is false where no calendar covers t's own day.
func SessionCloses(venue string, t time.Time, n int) (closes []time.Time, ok bool) {
	c := calendars[venue]
	if c == nil || !c.verified(t.In(c.loc)) {
		return nil, false
	}
	local := t.In(c.loc)
	for d := 0; len(closes) < n; d++ {
		day := time.Date(local.Year(), local.Month(), local.Day()+d, 0, 0, 0, 0, c.loc)
		if !c.verified(day) {
			break
		}
		if s := c.sessionsOn(day); len(s) > 0 && s[0][0].After(t) {
			closes = append(closes, s[len(s)-1][1].UTC())
		}
	}
	return closes, true
}
