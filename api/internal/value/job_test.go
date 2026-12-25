package value

import (
	"testing"
	"time"

	"github.com/vincenttanjaya/Foretrade/api/internal/yahoo"
)

// A run at boot can fall inside a session: that day's price is not a close.
func TestClosedDropsOnlyAnOpenSession(t *testing.T) {
	open, end := time.Date(2026, 12, 23, 14, 30, 0, 0, time.UTC), time.Date(2026, 12, 23, 21, 0, 0, 0, time.UTC)
	before := yahoo.Bar{T: open.AddDate(0, 0, -1), C: 100}
	today := yahoo.Bar{T: open, C: 90}
	meta := yahoo.Meta{RegularStart: &open, RegularEnd: &end}
	for _, c := range []struct {
		name string
		meta yahoo.Meta
		bars []yahoo.Bar
		now  time.Time
		want int
	}{
		{"trading", meta, []yahoo.Bar{before, today}, open.Add(time.Hour), 1},
		{"closed", meta, []yahoo.Bar{before, today}, end, 2},
		{"before the open, yesterday's bar stays", meta, []yahoo.Bar{before}, open.Add(-time.Hour), 1},
		{"hours not known", yahoo.Meta{}, []yahoo.Bar{before, today}, open.Add(time.Hour), 2},
		{"empty", meta, nil, open, 0},
	} {
		if got := closed(yahoo.Chart{Meta: c.meta, Bars: c.bars}, c.now); len(got.Bars) != c.want {
			t.Errorf("%s: %d bars, want %d", c.name, len(got.Bars), c.want)
		}
	}
}
