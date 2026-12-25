package market

import "time"

// Hours is an exchange's regular session at one moment (contract "Today").
type Hours struct {
	Venue     string     `json:"venue"`
	Open      bool       `json:"open"`
	DayOff    bool       `json:"dayOff"`    // a weekend or a holiday there: no session on its day at all
	ChangesAt *time.Time `json:"changesAt"` // when it next closes (open) or opens (closed); nil past the verified calendar
}

// HoursAt is venue's regular session at t. It is false for a venue without a
// calendar verified for that day: its hours are unknown, not closed.
func HoursAt(venue string, t time.Time) (Hours, bool) {
	c := calendars[venue]
	open, next, known := c.session(t)
	if !known {
		return Hours{}, false
	}
	h := Hours{Venue: venue, Open: open, DayOff: len(c.sessionsOn(t.In(c.loc))) == 0}
	if !next.IsZero() {
		h.ChangesAt = &next
	}
	return h, true
}
