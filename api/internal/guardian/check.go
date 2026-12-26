package guardian

import (
	"math"
	"time"
)

// The checks, by the name the settings and the API use. A bell item's kind is "watch_" and the check (words.go).
const (
	Liquidation = "liquidation"
	NoStop      = "noStop"
	StopBeyond  = "stopBeyond"
	Break       = "break"
	Results     = "results"
	Paid        = "fundingPaid"
	Dear        = "fundingDear"
	Blind       = "blind"
)

// Seen is one open position as one check saw it: plain numbers, so everything
// after it is a pure function. Nil is unknown, never zero.
type Seen struct {
	Key       string `json:"key"`
	Account   string `json:"account"` // Real or Paper
	AccountID string `json:"accountId"`
	Label     string `json:"label"`   // the real account's name, when the user has more than one
	ByHand    bool   `json:"byHand"`  // entered or imported: Foretrade knows only the stop the user typed in
	EntryID   string `json:"entryId"` // of a position entered by hand

	Symbol     string  `json:"symbol"`
	Contract   string  `json:"contract"` // the venue's name for it
	MarginMode string  `json:"marginMode"`
	Known      bool    `json:"known"` // Foretrade has a page for Symbol
	Side       string  `json:"side"`
	Leverage   float64 `json:"leverage"` // 0: unknown

	Away        *float64 `json:"away"` // how far the price can still go against it, in percent; 0 or less: past the liquidation. nil: unknown, or nothing liquidates it
	Liquidation *float64 `json:"liquidation"`
	Estimated   bool     `json:"estimated"`
	Day         *float64 `json:"day"` // a normal day's move of the stock, in percent

	Blind string `json:"blind"` // why its distance can't be told, "" when it can
	Stale bool   `json:"stale"` // all of it is old, not only the price

	Stops      string   `json:"stops"` // set | none | unknown
	Stop       *float64 `json:"stop"`
	StopBeyond bool     `json:"stopBeyond"`
	Covers     bool     `json:"covers"` // the stop closes all of it before the liquidation

	Margin  *float64 `json:"margin"`
	Most    float64  `json:"most"`    // the most margin it stood on (State.Margin)
	Paid    *float64 `json:"paid"`    // funding since it opened; < 0 = received
	PerDay  *float64 `json:"perDay"`  // funding a day at the current rate; < 0 = received
	NoHours bool     `json:"noHours"` // its exchange's holidays aren't known here

	Break  *Closed `json:"break"`  // the exchange's next long closure, once it is near
	Report *Report `json:"report"` // the company's next results, once they are near
}

// Closed is a time an exchange stays shut for longer than a night, and how the
// perpetual moved over earlier ones.
type Closed struct {
	City    string    `json:"city"`
	Venue   string    `json:"venue"`
	From    time.Time `json:"from"`
	To      time.Time `json:"to"`
	Weekend bool      `json:"weekend"`
	N       int       `json:"n"`       // earlier closures measured; 0: unknown
	Worst   float64   `json:"worst"`   // the furthest one went against this side, in percent
	Reached int       `json:"reached"` // how many went as far as this position's liquidation is now
}

// Report is a company's next results.
type Report struct {
	ID        string    `json:"id"`
	Name      string    `json:"name"`
	Start     time.Time `json:"start"` // the earliest it can happen
	End       time.Time `json:"end"`   // after this it is over
	Day       string    `json:"day"`
	When      string    `json:"when"`
	Certainty string    `json:"certainty"`
	From      string    `json:"from"`
	To        string    `json:"to"`
	City      string    `json:"city"`
	N         int       `json:"n"` // earlier reports measured
	Largest   float64   `json:"largest"`
	Reminded  bool      `json:"reminded"` // the calendar tells this user the day before
}

func (s Seen) leveraged() bool { return s.Leverage != 1 } // 0, unknown, may be

// State is what was said about a position. It is all a restart needs.
type State struct {
	Liquidation Mark `json:"liquidation"`
	NoStop      Mark `json:"noStop"`
	StopBeyond  Mark `json:"stopBeyond"`
	Paid        Mark `json:"paid"`
	Dear        Mark `json:"dear"`
	Blind       Mark `json:"blind"`

	Break  *time.Time `json:"break,omitempty"`  // the closure last said, by its start
	Report string     `json:"report,omitempty"` // the results last said

	Margin  float64 `json:"margin,omitempty"`  // the most it stood on: taking a part off must not make old funding look larger
	Snoozed int     `json:"snoozed,omitempty"` // the liquidation step when the user asked for quiet
}

// Mark is one check's memory. Level is how bad it was when last said, 0 when it
// has recovered since: only a worse one is said.
type Mark struct {
	Level int        `json:"level"`
	Said  *time.Time `json:"said,omitempty"`
	Worst int        `json:"worst,omitempty"` // the level said at Said
	Since *time.Time `json:"since,omitempty"` // true without a pause since then
}

// reading is one check's condition now.
type reading struct {
	level int           // how bad it is, 0: not
	keep  int           // the same with wider limits: what has to pass before a level counts as recovered
	after time.Duration // it has to last this long first
	again time.Duration // the same level is not said twice within this, however often it comes back
	mute  int           // snoozed: only a level above it is said; -1: not snoozed
}

// say moves the mark to r and reports whether to say it now.
func (m *Mark) say(r reading, now time.Time) bool {
	if r.level == 0 {
		m.Since = nil
	} else if m.Since == nil {
		m.Since = &now
	}
	m.Level = min(m.Level, max(r.keep, r.level))
	switch {
	case r.level <= m.Level,
		now.Sub(deref(m.Since)) < r.after,
		m.Said != nil && r.level <= m.Worst && now.Sub(*m.Said) < r.again,
		r.level <= r.mute:
		return false
	}
	m.Level, m.Worst, m.Said = r.level, r.level, &now
	return true
}

func deref(t *time.Time) time.Time {
	if t == nil {
		return time.Time{}
	}
	return *t
}

const (
	past    = steps + 1 // the level of a price beyond the liquidation
	widened = 1.25      // a step is left when the distance is this many times the step
	atLeast = 0.5       // and this much more, in percent: a 1% step must not flap on every tick
)

// step is how deep into the steps a distance is: 0, 1 to 3, or past. wide is
// the same for leaving a step again.
func (s Settings) step(away float64, day *float64, wide bool) int {
	if away <= 0 || wide && away <= atLeast {
		return past
	}
	level := 0
	for i, x := range s.Liquidation.Steps {
		limit := reach(x, day)
		if wide {
			limit = max(limit*widened, limit+atLeast)
		}
		if away <= limit {
			level = i + 1
		}
	}
	return level
}

// reach is the distance at which a step is reached, in percent.
func reach(x Step, day *float64) float64 {
	if day == nil {
		return x.Pct
	}
	return max(x.Pct, x.Days**day)
}

const (
	liquidationAgain = time.Hour
	stopAgain        = 6 * time.Hour
	beyondAfter      = 2 * time.Minute // while the user is still moving it
	beyondNear       = 0.005           // of the price: a stop this close to the wrong side is not fixed yet
	blindAfter       = 10 * time.Minute
	blindAgain       = 12 * time.Hour
	dearAfter        = time.Hour // the rate changes every hour, and one odd hour costs little
	fundingAgain     = 24 * time.Hour
	fundingKeep      = 0.8
	dearKeep         = 0.6

	breakFar = 25.0 // percent: with nothing measured, a liquidation further than this isn't one weekend away
	breakBy  = 2.0  // a closure is worth saying when the liquidation is within this many times the worst one measured
)

// judge moves a position's memory to what is seen now and names the checks to
// speak of. It is pure: the same state and the same view say the same, so a
// restart, a second server or a repeated tick says nothing again. muted: the
// user asked for quiet about this position; only a worse liquidation step gets through.
func judge(set Settings, x Seen, st State, muted bool, now time.Time) (State, []string) {
	var out []string
	run := func(name string, on bool, m *Mark, r reading) {
		if !on {
			*m = Mark{} // on again, it starts afresh
			return
		}
		if r.mute = -1; muted {
			r.mute = past
			if name == Liquidation {
				r.mute = st.Snoozed
			}
		}
		if m.say(r, now) {
			out = append(out, name)
		}
	}
	// hold keeps a mark as it is: what can't be seen has neither recovered nor become worse.
	hold := func(on bool, m *Mark) {
		if !on {
			*m = Mark{}
		}
	}

	blind := x.Blind != "" && x.leveraged()
	run(Blind, set.Blind.On, &st.Blind, one(blind, blind, blindAfter, blindAgain))

	if x.Blind != "" || x.Stale {
		hold(set.Liquidation.On, &st.Liquidation)
	} else {
		r := reading{again: liquidationAgain}
		if x.Away != nil {
			r.level, r.keep = set.step(*x.Away, x.Day, false), set.step(*x.Away, x.Day, true)
			if x.Account == Paper { // the paper account closes it itself within seconds, and says so
				r.level, r.keep = min(r.level, steps), min(r.keep, steps)
			}
		}
		run(Liquidation, set.Liquidation.On, &st.Liquidation, r)
	}

	if x.Stale {
		hold(set.NoStop.On, &st.NoStop)
		hold(set.StopBeyond.On, &st.StopBeyond)
		hold(set.Funding.On, &st.Paid)
		hold(set.Funding.On, &st.Dear)
	} else {
		none := x.Stops == "none" && x.leveraged()
		run(NoStop, set.NoStop.On, &st.NoStop, one(none, none || x.Stops == "unknown", time.Duration(set.NoStop.Minutes*float64(time.Minute)), stopAgain))
		near := x.Stop != nil && x.Liquidation != nil && math.Abs(*x.Stop / *x.Liquidation - 1) < beyondNear
		run(StopBeyond, set.StopBeyond.On, &st.StopBeyond, one(x.StopBeyond, x.StopBeyond || near, beyondAfter, stopAgain))

		if x.Margin != nil {
			st.Margin = max(st.Margin, *x.Margin)
		}
		if x.Paid == nil || !(st.Margin > 0) {
			hold(set.Funding.On, &st.Paid)
		} else {
			x.Most = st.Margin
			share := x.paidPct()
			run(Paid, set.Funding.On, &st.Paid, reading{level: doublings(share, set.Funding.MarginPct), keep: doublings(share/fundingKeep, set.Funding.MarginPct), again: fundingAgain})
		}
		if x.PerDay == nil || x.Margin == nil || !(*x.Margin > 0) {
			hold(set.Funding.On, &st.Dear)
		} else {
			cost := *x.PerDay / *x.Margin * 100
			run(Dear, set.Funding.On, &st.Dear, one(cost >= set.Funding.DayPct, cost >= set.Funding.DayPct*dearKeep, dearAfter, fundingAgain))
		}
	}

	if b := x.Break; set.Break.On && !muted && b != nil && b.near(set, now) && x.risks(*b) && (st.Break == nil || !st.Break.Equal(b.From)) {
		st.Break = &b.From
		out = append(out, Break)
	}
	if r := x.Report; set.Results.On && !muted && r != nil && r.near(set, now) && st.Report != r.ID {
		st.Report = r.ID
		out = append(out, Results)
	}
	return st, out
}

// one is the reading of a condition that is either true or not.
func one(now, keep bool, after, again time.Duration) reading {
	r := reading{after: after, again: again}
	if now {
		r.level = 1
	}
	if keep {
		r.keep = 1
	}
	return r
}

// doublings is 1 from limit on, 2 from twice that, 3 from four times that.
func doublings(x, limit float64) int {
	level := 0
	for ; level < 3 && x >= limit; limit *= 2 {
		level++
	}
	return level
}

func (b Closed) near(set Settings, now time.Time) bool {
	left := b.From.Sub(now)
	return left > 0 && left.Hours() <= set.Break.Hours
}

// risks: the closure could end this position. An unknown distance could; a
// position nothing liquidates could not.
func (x Seen) risks(b Closed) bool {
	switch {
	case !x.leveraged():
		return false
	case x.Blind != "" || x.Stale:
		return true
	case x.Away == nil:
		return false
	case b.N == 0:
		return *x.Away <= breakFar
	}
	return *x.Away <= b.Worst*breakBy
}

// near: the results are close, not over, and nobody else tells of them.
func (r Report) near(set Settings, now time.Time) bool {
	left := r.Start.Sub(now)
	return left.Hours() <= set.Results.Days*24 && now.Before(r.End) && !(r.Reminded && left <= 24*time.Hour)
}
