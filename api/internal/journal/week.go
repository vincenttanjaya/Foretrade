package journal

import (
	"context"
	"slices"
	"time"

	"github.com/vincenttanjaya/Foretrade/api/internal/app"
)

// Week is the free, measured review of one week, Monday to Sunday in the user's zone, by closing time.
type Week struct {
	Account  string    `json:"account"`
	Start    string    `json:"start"` // the Monday, YYYY-MM-DD
	Zone     string    `json:"zone"`
	Over     bool      `json:"over"` // false: the week is still running
	Summary  Summary   `json:"summary"`
	Previous Summary   `json:"previous"` // the week before
	All      Summary   `json:"all"`      // everything closed up to the end of this week
	Trades   []Trade   `json:"trades"`   // closed in the week, newest first
	Unrated  int       `json:"unrated"`  // of them, by hand and without a rating of the decision
	Patterns []Pattern `json:"patterns"` // over All
	Reviews  []Review  `json:"reviews"`  // the AI's, of this week, newest first

	missing  []string // what the figures leave out (Stats.Missing)
	unfunded bool     // funding isn't known for all of them
}

// monday is midnight of the Monday of at's week, in zone.
func monday(at time.Time, zone *time.Location) time.Time {
	y, m, d := at.In(zone).Date()
	back := (int(at.In(zone).Weekday()) + 6) % 7
	return time.Date(y, m, d-back, 0, 0, 0, 0, zone)
}

// weekOf reads a week's first day; "" is the week of now. It must be a Monday that has begun.
func weekOf(start string, now time.Time, zone *time.Location) (time.Time, error) {
	this := monday(now, zone)
	if start == "" {
		return this, nil
	}
	at, err := time.ParseInLocation(time.DateOnly, start, zone)
	switch {
	case err != nil:
		return at, &app.BadRequest{Msg: "The week must be a date (YYYY-MM-DD)."}
	case at.Weekday() != time.Monday:
		return at, &app.BadRequest{Msg: "A week starts on a Monday."}
	case at.After(this):
		return at, &app.BadRequest{Msg: "That week has not started yet."}
	}
	return at, nil
}

func (h *history) week(start time.Time) Week {
	next := start.AddDate(0, 0, 7)
	closed := func(from, to time.Time) []Trade { return h.pick(Filter{Status: "closed", From: from, To: to}) }
	sum := func(ts []Trade) Summary {
		ts = slices.Clone(ts)
		slices.Reverse(ts)
		return summarize(ts)
	}
	trades, all := closed(start, next), closed(time.Time{}, next)
	w := Week{Account: h.account, Start: start.Format(time.DateOnly), Zone: start.Location().String(), Over: !time.Now().Before(next),
		Summary: sum(trades), Previous: sum(closed(start.AddDate(0, 0, -7), start)), All: sum(all), Trades: trades, Reviews: []Review{}}
	st := h.stats(Filter{})
	w.missing, w.unfunded = st.Missing(), st.FundingMissing > 0
	picked := map[string]bool{}
	for _, t := range all {
		picked[t.ID] = true
	}
	w.Patterns = patterns(h.trades, picked)
	for i := range trades {
		if t := &trades[i]; byHand(t) && (t.Note == nil || t.Note.Rating == "") {
			w.Unrated++
		}
	}
	return w
}

// Week is the measured review of the week that holds at.
func (s *Service) Week(ctx context.Context, userID, account string, at time.Time, zone *time.Location) (Week, error) {
	h, err := s.load(ctx, userID, Filter{Account: account}.account())
	if err != nil {
		return Week{}, err
	}
	if zone == nil {
		zone = time.UTC
	}
	w := h.week(monday(at, zone))
	w.Reviews, err = s.reviews(ctx, userID, "account = $2 and week_start = $3::date", w.Account, w.Start)
	return w, err
}
