package calendar

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/vincenttanjaya/Foretrade/api/internal/bell"
	"github.com/vincenttanjaya/Foretrade/api/internal/market"
	"github.com/vincenttanjaya/Foretrade/api/internal/plan"
)

const remindTick = time.Minute

// RunReminders posts the reminders that are due until ctx ends.
func (s *Service) RunReminders(ctx context.Context) {
	t := time.NewTicker(remindTick)
	defer t.Stop()
	for {
		if err := s.remind(ctx); err != nil && ctx.Err() == nil {
			slog.Error("calendar: reminders", "err", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// remind tells everyone who asked for it about the results of what they hold,
// and about the big US releases while they hold anything: once in the last day
// before, once in the last hour. The bell drops what it has already posted.
func (s *Service) remind(ctx context.Context) error {
	rows, err := s.d.DB.Query(ctx, "select r.user_id::text from calendar_reminders r join users u on u.id = r.user_id where u.disabled_at is null")
	if err != nil {
		return err
	}
	users, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil || len(users) == 0 {
		return err
	}
	k, err := s.known(ctx)
	if err != nil {
		return err
	}
	for _, user := range users {
		if err := s.remindUser(ctx, k, user); err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			slog.Error("calendar: reminders", "user", user, "err", err)
		}
	}
	return nil
}

func (s *Service) remindUser(ctx context.Context, k *known, user string) error {
	held, err := s.symbols(ctx, heldSQL, user)
	if err != nil || len(held) == 0 {
		return err
	}
	own, err := s.own(ctx, user)
	if err != nil {
		return err
	}
	now := s.now()
	var liq map[string]Liquidation
	// A day around, for the clocks of the exchanges.
	for _, e := range s.events(k, held, own, now.AddDate(0, 0, -1).Format(time.DateOnly), now.AddDate(0, 0, 2).Format(time.DateOnly)) {
		kind, ok := due(e, now)
		if !ok {
			continue
		}
		if e.Kind == Earnings && liq == nil {
			liq = s.liquidations(ctx, user)
		}
		title, body := words(e, now, held, liq[e.Symbol])
		if _, err := bell.Post(ctx, s.d.DB, bell.Item{UserID: user, Kind: kind, Key: e.ID, Title: title, Body: body, Symbol: e.Symbol,
			Link: "/calendar", Topic: bell.Positions, Urgency: bell.Normal}); err != nil {
			return err
		}
	}
	return nil
}

// Bell kinds of the two reminders.
const (
	dayBefore  = "event_day"
	hourBefore = "event_hour"
)

// due is which reminder of e belongs to now.
func due(e Event, now time.Time) (kind string, ok bool) {
	if e.Kind != Earnings && !(e.Kind == Macro && e.Major) {
		return "", false
	}
	left := e.start().Sub(now)
	switch {
	case e.Certainty == Estimated: // once, when its window opens or is open already
		return dayBefore, left <= 24*time.Hour
	case left <= 0:
		return "", false
	case left <= time.Hour && e.When != AllDay:
		return hourBefore, true
	}
	return dayBefore, left <= 24*time.Hour
}

func words(e Event, now time.Time, held []string, l Liquidation) (title, body string) {
	left := e.start().Sub(now)
	in := "in about an hour"
	if h := int(left.Round(time.Hour) / time.Hour); h > 1 {
		in = fmt.Sprintf("in about %d hours", h)
	} else if m := int(left.Round(time.Minute) / time.Minute); m < 50 {
		in = fmt.Sprintf("in about %d minutes", max(m, 1))
	}
	var say []string
	if e.Kind == Macro {
		title = e.Title + " " + in
		say = append(say, "You hold "+strings.Join(held[:min(len(held), 6)], ", ")+".")
		if e.Moves != nil {
			say = append(say, fmt.Sprintf("The S&P 500 moved %.1f%% on the median of the last %d; single stocks can move far more.", e.Moves.MedianPct, e.Moves.N))
		}
		return title, strings.Join(say, " ")
	}
	name := e.Name
	if !strings.Contains(name, "(") {
		name += " (" + e.Symbol + ")"
	}
	info, _ := market.Lookup(e.Symbol)
	city := venueOf(info).city
	switch {
	case e.Certainty == Estimated:
		title = name + " may report any day now"
		say = append(say, fmt.Sprintf("Nobody Foretrade reads lists the date. Going by last year it falls between %s and %s: check the company's own page.", short(e.From), short(e.To)))
	case e.When == AllDay:
		title = name + " reports on " + short(e.Day)
		say = append(say, "The hour isn't known.")
	case e.When == Before:
		title = name + " reports " + in
		say = append(say, fmt.Sprintf("Before the %s open on %s.", city, short(e.Day)))
	default:
		title = name + " reports " + in
		say = append(say, fmt.Sprintf("After the %s close on %s.", city, short(e.Day)))
	}
	if e.Certainty == Listed {
		say = append(say, "The date is Yahoo Finance's; the company can move it.")
	}
	if e.Moves != nil {
		say = append(say, fmt.Sprintf("It moved %.1f%% on the median of its last %d reports, %.1f%% at most.", e.Moves.MedianPct, e.Moves.N, max(e.Moves.LargestPct, -e.Moves.LargestPct)))
	}
	if l.Pct > 0 {
		say = append(say, fmt.Sprintf("Your %s %s is liquidated %.1f%% away.", l.Held, l.Side, l.Pct))
	}
	say = append(say, "A jump can pass a stop, so check your size too.")
	return title, strings.Join(say, " ")
}

func short(day string) string {
	d, _ := time.Parse(time.DateOnly, day)
	return d.Format("Mon Jan 2")
}

// Rule is the calendar as the trading rules ask it (plan.Events).
type Rule struct{ *Service }

var _ plan.Events = Rule{}

// surely is how far off an estimate's window must be before it proves there is
// no report soon: past the longest "before earnings" rule, 14 days, and a day.
const surely = 15 * 24 * time.Hour

// NextEarnings answers nil, unknown, for a date nobody lists unless even a
// generous reading of the estimate leaves the coming days clear: a rule must
// not wave an order through on a guess, nor state one as a fact.
func (r Rule) NextEarnings(ctx context.Context, symbol string, now time.Time) (*plan.Earnings, error) {
	rep, err := r.Service.NextEarnings(ctx, symbol)
	if err != nil {
		return nil, err
	}
	switch rep.State {
	case None:
		return &plan.Earnings{}, nil
	case Listed:
		d, err := time.Parse(time.DateOnly, rep.Event.Day)
		if rep.Event.When == Before {
			return &plan.Earnings{At: rep.Event.At}, nil
		}
		// After the close the report is still to come, so the whole day counts.
		return &plan.Earnings{At: d, DayOnly: true}, err
	case Estimated:
		if d := rep.Event.start(); d.Sub(now) > surely {
			return &plan.Earnings{At: d, DayOnly: true}, nil
		}
	}
	return nil, nil
}
