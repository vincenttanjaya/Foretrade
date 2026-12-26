package market

import (
	"testing"
	"time"
)

func TestSessionClosesCountWholeSessionsAfterT(t *testing.T) {
	at := func(s string) time.Time {
		x, err := time.Parse(time.RFC3339, s)
		if err != nil {
			t.Fatal(err)
		}
		return x
	}
	for name, c := range map[string]struct {
		venue, from string
		want        []string
	}{
		"during a session: the next one counts first": {NYSE, "2026-11-24T18:00:00Z", []string{"2026-11-25T21:00:00Z", "2026-11-27T18:00:00Z", "2026-11-30T21:00:00Z"}}, // Thanksgiving, then a short Friday
		"before the bell: today counts":               {NYSE, "2026-11-23T10:00:00Z", []string{"2026-11-23T21:00:00Z"}},
		"on a weekend":                                {NYSE, "2026-11-21T10:00:00Z", []string{"2026-11-23T21:00:00Z"}},
		"summer time ends":                            {NYSE, "2026-10-30T15:00:00Z", []string{"2026-11-02T21:00:00Z"}},
		"another exchange's own clock":                {KRX, "2026-11-23T01:00:00Z", []string{"2026-11-24T06:30:00Z"}},
		"into the next year":                          {NYSE, "2026-12-30T22:00:00Z", []string{"2026-12-31T21:00:00Z", "2027-01-04T21:00:00Z"}},
	} {
		got, ok := SessionCloses(c.venue, at(c.from), len(c.want))
		if !ok || len(got) != len(c.want) {
			t.Fatalf("%s: %v %v", name, got, ok)
		}
		for i, w := range c.want {
			if !got[i].Equal(at(w)) {
				t.Errorf("%s: session %d closes %v, want %s", name, i+1, got[i], w)
			}
		}
	}
	if got, ok := SessionCloses(NYSE, at("2025-11-24T18:00:00Z"), 1); ok {
		t.Errorf("before the verified calendar: %v", got)
	}
	if _, ok := SessionCloses("MOON", at("2026-11-24T18:00:00Z"), 1); ok {
		t.Error("an exchange without a calendar")
	}
	last := calendars[KRX].lastVerifiedDay()
	if got, ok := SessionCloses(KRX, last.AddDate(0, 0, -5), 20); !ok || len(got) >= 20 {
		t.Errorf("past the calendar's end: %d %v", len(got), ok)
	}
}
