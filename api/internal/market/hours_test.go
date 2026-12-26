package market

import (
	"testing"
	"time"
)

func TestHoursAt(t *testing.T) {
	at := func(s string) time.Time {
		v, err := time.Parse(time.RFC3339, s)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	for _, tc := range []struct {
		name, venue, at string
		open, off       bool
		next            string
	}{
		{"open", NYSE, "2026-12-23T15:00:00Z", true, false, "2026-12-23T21:00:00Z"},
		{"an early close", NYSE, "2026-12-24T15:00:00Z", true, false, "2026-12-24T18:00:00Z"},
		{"a holiday before a weekend", NYSE, "2026-12-25T15:00:00Z", false, true, "2026-12-28T14:30:00Z"},
		{"before the open", TSE, "2026-12-24T23:00:00Z", false, false, "2026-12-25T00:00:00Z"},
		{"the lunch break", TSE, "2026-12-25T03:00:00Z", false, false, "2026-12-25T03:30:00Z"},
		{"Christmas in Hong Kong", HKEX, "2026-12-25T03:00:00Z", false, true, "2026-12-28T01:30:00Z"},
	} {
		h, known := HoursAt(tc.venue, at(tc.at))
		if !known || h.Venue != tc.venue || h.Open != tc.open || h.DayOff != tc.off || h.ChangesAt == nil || !h.ChangesAt.Equal(at(tc.next)) {
			t.Errorf("%s: %+v known %v, want open %v day off %v until %s", tc.name, h, known, tc.open, tc.off, tc.next)
		}
	}
	for _, venue := range []string{IDX, HOSE, "", "NOWHERE"} {
		if h, known := HoursAt(venue, at("2026-12-23T03:00:00Z")); known {
			t.Errorf("%q has no verified calendar, got %+v", venue, h)
		}
	}
	if h, known := HoursAt(NYSE, at("2035-01-02T15:00:00Z")); known {
		t.Errorf("a year nobody verified is known: %+v", h)
	}
}
