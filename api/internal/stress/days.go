package stress

import (
	"math"

	"github.com/vincenttanjaya/Foretrade/api/internal/hold"
)

// One clock for every market. A day here ends at midnight UTC, and each price
// is the one that says what was known then:
//
//   - a coin: its own bar's close, at that midnight;
//   - a stock in New York or Europe: that date's close, a few hours before;
//   - a stock in Asia: the open of its next session, 0 to 2 hours after. Its
//     close of the same date is from before New York opened, so close to close
//     would put New York's fall and Asia's answer to it on two different days,
//     and the day both fell would look like two mild ones.
//
// Over an ordinary weekend the Asian price of Friday night is Monday's open,
// which also holds what the weekend brought. Before a longer closure the last
// close stands until the evening before it opens again.

// line is one instrument on the grid: index 0 is the grid's first day.
type line struct {
	mark      []float64 // at the day's end; NaN where it has no price
	low, high []float64 // furthest price of the day, the mark included
	// gaps is the move between a close and the next open, by the day that
	// opened. One across a weekend is under that weekend's Saturday, so markets
	// that opened again on different days still meet. Coins have weekends only.
	gaps  map[int32]float64
	early bool // hold.Daily.Early
}

// weekday is 0 for Sunday to 6 for Saturday; day 0 was a Thursday.
func weekday(day int32) int32 { return ((day+4)%7 + 7) % 7 }

const saturday = 6

// overWeekend is how many days ahead an Asian open may be and still be the price of tonight.
const overWeekend = 3

// lay puts an instrument's bars on the days first to last.
func lay(d *hold.Daily, first, last int32) line {
	n := int(last - first + 1)
	l := line{mark: make([]float64, n), low: make([]float64, n), high: make([]float64, n), gaps: map[int32]float64{}, early: d.Early}
	bars, j := d.Days, -1
	for k := range n {
		day := first + int32(k)
		for j+1 < len(bars) && bars[j+1].Day <= day {
			j++
		}
		mark := math.NaN()
		switch next := j + 1; {
		case j < 0:
		case !d.Early && next < len(bars), !d.Early && (day == bars[j].Day || day-bars[j].Day <= 2 && d.Shuts && (weekday(day) == saturday || weekday(day) == 0)):
			mark = bars[j].C
		case d.Early && next < len(bars) && bars[next].Day-day <= overWeekend:
			mark = open(bars, next)
		case d.Early && next < len(bars):
			mark = bars[j].C
		}
		l.mark[k], l.low[k], l.high[k] = mark, mark, mark
		if j >= 0 && bars[j].Day == day && !math.IsNaN(mark) {
			l.low[k], l.high[k] = min(mark, bars[j].L), max(mark, bars[j].H)
		}
	}
	for j := 1; j < len(bars); j++ {
		day, before := bars[j].Day, bars[j-1].Day
		if day < first || day > last {
			continue
		}
		weekend := day - (weekday(day)+1)%7 // the Saturday on or before it
		switch {
		case d.Shuts && weekend > before:
			l.gaps[weekend] = open(bars, j)/bars[j-1].C - 1
		case d.Shuts:
			l.gaps[day] = open(bars, j)/bars[j-1].C - 1
		case weekday(day) == 0 && j >= 2 && bars[j-2].Day == day-2: // Friday's midnight to Sunday's
			l.gaps[day-1] = bars[j].C/bars[j-2].C - 1
		}
	}
	return l
}

// open is a session's first price. One a fifth or more away from the close on
// both sides of it is a misprint of the source, not a market: the close before stands in.
func open(bars []hold.Day, j int) float64 {
	o := bars[j].O
	if j == 0 {
		return o
	}
	before, after := o/bars[j-1].C-1, o/bars[j].C-1
	if min(before, after) > 0.2 || max(before, after) < -0.2 {
		return bars[j-1].C
	}
	return o
}

// weekdays are the moves from one weekday's end to the next, a weekend's inside
// Monday's, for the days every line has: what correlation is measured on. Coins
// alone would otherwise move two days in seven and look more independent than they are.
func weekdays(lines []line, first int32, from int) [][]float64 {
	out := make([][]float64, len(lines))
	if len(lines) == 0 {
		return out
	}
	prev := -1
	for k := from; k < len(lines[0].mark); k++ {
		if wd := weekday(first + int32(k)); wd == 0 || wd == saturday {
			continue
		}
		if prev >= 0 {
			row, whole := make([]float64, len(lines)), true
			for i, l := range lines {
				row[i] = l.mark[k]/l.mark[prev] - 1
				whole = whole && !math.IsNaN(row[i])
			}
			if whole {
				for i := range lines {
					out[i] = append(out[i], row[i])
				}
			}
		}
		prev = k
	}
	return out
}
