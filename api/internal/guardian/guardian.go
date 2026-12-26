// Package guardian watches the user's open positions, real and paper, and
// speaks up at the right moment (contract "Position watch"): a liquidation
// coming closer, no stop, a stop that can't work, a weekend or a holiday ahead,
// results due, funding that eats the margin, and a price it can't read.
//
// It reads and it tells. It places, moves and closes nothing, calls no model,
// and adds no market read that another part of the server does not make too,
// but for a stock's daily and hourly bars twice a day.
//
//	observe.go   what is open, from internal/live and internal/paper, as plain numbers (Seen)
//	measure.go   a stock's normal day and its past weekends
//	check.go     judge, the state machine: what to speak of now. Pure
//	words.go     the messages. Pure
//	settings.go  thresholds; guardian.go the pass and its rows; view.go what the pages show
//
// Messages go through internal/bell, which applies the user's topics and quiet
// hours. What was said is stored with the position in the same transaction as
// the message: neither happens without the other, a restart repeats nothing,
// and of two passes at once one steps aside.
//
//	New(d *app.Deps) *Service                                  cheap: make one where it is needed
//	(*Service).Run(ctx)                                        the background task
//	(*Service).Watched(ctx, userID) ([]Position, error)        every open position with what is true of it now
//	(*Service).Settings(ctx, userID) (Settings, error)
package guardian

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/vincenttanjaya/Foretrade/api/internal/app"
	"github.com/vincenttanjaya/Foretrade/api/internal/bell"
	"github.com/vincenttanjaya/Foretrade/api/internal/calendar"
	"github.com/vincenttanjaya/Foretrade/api/internal/live"
	"github.com/vincenttanjaya/Foretrade/api/internal/market"
)

const (
	tick      = 30 * time.Second
	perUser   = 30 * time.Second // the longest one user may hold up the others
	unwatched = 3 * time.Minute  // a row checked longer ago than this is not being watched
)

// Service watches positions.
type Service struct {
	d     *app.Deps
	clock func() time.Time // tests

	mu     sync.Mutex // one pass at a time here; the database keeps two servers apart
	days   map[string]measured[float64]
	breaks map[string]measured[swings]
}

func New(d *app.Deps) *Service {
	return &Service{d: d, days: map[string]measured[float64]{}, breaks: map[string]measured[swings]{}}
}

func (s *Service) now() time.Time {
	t := time.Now()
	if s.clock != nil {
		t = s.clock()
	}
	return t.UTC().Truncate(time.Microsecond) // as the database keeps it
}

// Run checks every open position until ctx ends.
func (s *Service) Run(ctx context.Context) {
	t := time.NewTicker(tick)
	defer t.Stop()
	for {
		if err := s.pass(ctx); err != nil && ctx.Err() == nil {
			slog.Error("position watch", "err", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// pass checks every user who holds something, or did at the last check.
func (s *Service) pass(ctx context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	rows, err := s.d.DB.Query(ctx, `select h.user_id::text from (
			select user_id from positions where qty <> 0
			union select user_id from live_manual where closed_at is null
			union select user_id from live_accounts where jsonb_typeof(state->'positions') = 'array' and jsonb_array_length(state->'positions') > 0
			union select user_id from live_fills where account_id in (select id from live_accounts where venue = 'import')
			union select user_id from guardian_positions) h
		join users u on u.id = h.user_id where u.disabled_at is null order by h.user_id`)
	if err != nil {
		return err
	}
	users, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil || len(users) == 0 {
		return err // nobody holds anything: no market call
	}
	p, left := s.prices(ctx), readsPerPass
	for _, user := range users {
		uctx, cancel := context.WithTimeout(ctx, perUser)
		err := s.check(uctx, user, p, &left)
		cancel()
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err != nil {
			slog.Error("position watch", "user", user, "err", err)
		}
	}
	return nil
}

// row is a stored position.
type row struct {
	ID      string
	Seen    Seen
	State   State
	Snoozed *time.Time
	At      time.Time
}

const rowColumns = "id::text, seen, state, snoozed_until, checked_at"

func scanRow(r pgx.CollectableRow) (x row, err error) {
	var seen, state []byte
	if err = r.Scan(&x.ID, &seen, &state, &x.Snoozed, &x.At); err != nil {
		return x, err
	}
	return x, errors.Join(json.Unmarshal(seen, &x.Seen), json.Unmarshal(state, &x.State))
}

// check looks at one user's positions, tells what has to be told and stores both.
func (s *Service) check(ctx context.Context, userID string, p *prices, left *int) error {
	now := s.now()
	set, err := s.Settings(ctx, userID)
	if err != nil {
		return err
	}
	snap, err := live.New(s.d).Snapshot(ctx, userID)
	if err != nil {
		return err // the database: nothing is known, so nothing is changed
	}
	list := realPositions(snap, p.halted, now)
	folio, unread := s.d.Paper.Portfolio(ctx, userID)
	switch {
	case unread == nil:
		list = append(list, paperPositions(folio, p.halted, p.perDay(ctx))...)
	case !errors.Is(unread, market.ErrUpstream):
		return unread
	}
	if err := s.look(ctx, userID, set, list, left, now); err != nil {
		return err
	}

	return pgx.BeginFunc(ctx, s.d.DB, func(tx pgx.Tx) error {
		var mine bool
		if err := tx.QueryRow(ctx, "select pg_try_advisory_xact_lock("+lockKey+")", userID).Scan(&mine); err != nil || !mine {
			return err // another pass has this user
		}
		stored, err := tx.Query(ctx, "select "+rowColumns+" from guardian_positions where user_id = $1", userID)
		if err != nil {
			return err
		}
		rows, err := pgx.CollectRows(stored, scanRow)
		if err != nil {
			return err
		}
		before := map[string]row{}
		for _, r := range rows {
			if !r.At.Before(now) {
				return nil // another pass has seen more than this one
			}
			before[r.Seen.Key] = r
			if unread != nil && r.Seen.Account == Paper { // still open as far as anyone knows, and out of sight
				x := r.Seen
				x.Blind, x.Stale = noPrices, true
				list = append(list, x)
			}
		}
		spoken, after := decide(set, list, before, now)
		for _, m := range about(set, spoken, now) {
			key := fmt.Sprintf("%s:%d", m.key, now.Unix())
			if m.check == Results {
				key = m.key // once for a report, whatever is sold and bought until then
			}
			if _, err := bell.Post(ctx, tx, m.item(userID, key)); err != nil {
				return err
			}
		}
		return store(ctx, tx, userID, after, now)
	})
}

const lockKey = "hashtextextended('guardian:' || $1, 0)"

// decide judges every position against what was said of it before.
func decide(set Settings, list []Seen, before map[string]row, now time.Time) (spoken map[string][]Seen, after []row) {
	told := map[string]bool{} // reports the user knows of from another position in the stock
	for _, r := range before {
		told[r.State.Report] = true
	}
	spoken = map[string][]Seen{}
	for _, x := range list {
		r := before[x.Key]
		if x.Report != nil && told[x.Report.ID] {
			r.State.Report = x.Report.ID
		}
		var checks []string
		r.State, checks = judge(set, x, r.State, r.Snoozed != nil && r.Snoozed.After(now), now)
		x.Most = r.State.Margin
		for _, c := range checks {
			spoken[c] = append(spoken[c], x)
		}
		r.Seen = x
		after = append(after, r)
	}
	return spoken, after
}

// store keeps the open positions and forgets the ones that are gone. The
// snooze is the user's (view.go) and stays as it is.
func store(ctx context.Context, tx pgx.Tx, userID string, list []row, now time.Time) error {
	keys, batch := []string{}, &pgx.Batch{}
	for _, r := range list {
		seen, err := json.Marshal(r.Seen)
		if err != nil {
			return err
		}
		state, err := json.Marshal(r.State)
		if err != nil {
			return err
		}
		keys = append(keys, r.Seen.Key)
		batch.Queue(`insert into guardian_positions (user_id, key, account, seen, state, checked_at) values ($1, $2, $3, $4, $5, $6)
			on conflict (user_id, key) do update set seen = excluded.seen, state = excluded.state, checked_at = excluded.checked_at`,
			userID, r.Seen.Key, r.Seen.Account, seen, state, now)
	}
	batch.Queue("delete from guardian_positions where user_id = $1 and key <> all($2)", userID, keys)
	return tx.SendBatch(ctx, batch).Close()
}

// look adds what takes a wider view than the position itself: the stock's normal
// day, its exchange's next long closure and the company's next results.
func (s *Service) look(ctx context.Context, userID string, set Settings, list []Seen, left *int, now time.Time) error {
	var symbols []string
	for i := range list {
		x := &list[i]
		info, ok := market.Lookup(x.Symbol)
		if !ok {
			x.NoHours = x.leveraged()
			continue
		}
		symbols = append(symbols, info.Symbol)
		if !x.leveraged() {
			continue
		}
		x.Day = recall(ctx, s, s.days, info.Symbol, left, now, func(ctx context.Context) (*float64, error) { return s.normalDay(ctx, info) })
		if info.Listing != nil { // a coin's market never closes
			x.Break, x.NoHours = s.closed(ctx, *x, info, set.Break.Hours, left, now)
		}
	}
	if !set.Results.On || len(symbols) == 0 {
		return nil
	}
	reports, reminded, err := calendar.Of(s.d).Reports(ctx, userID, symbols)
	if err != nil {
		return err
	}
	for i := range list {
		info, _ := market.Lookup(list[i].Symbol)
		if e := reports[info.Symbol].Event; e != nil {
			if r := reportOf(e, info, reminded); r.Start.Sub(now).Hours() <= set.Results.Days*24 && now.Before(r.End) {
				list[i].Report = r
			}
		}
	}
	return nil
}

// resultsLate is how long after the close a report may still come.
const resultsLate = 6 * time.Hour

func reportOf(e *calendar.Event, info market.AssetInfo, reminded bool) *Report {
	r := &Report{ID: e.ID, Name: info.Name, Start: e.Start(), Day: e.Day, When: e.When, Certainty: e.Certainty, From: e.From, To: e.To, Reminded: reminded}
	if info.Listing != nil {
		r.City = market.Cities[info.Listing.SessionVenue]
	}
	switch {
	case e.Certainty == calendar.Estimated:
		to, _ := time.Parse(time.DateOnly, e.To)
		r.End = to.Add(24 * time.Hour)
	case e.When == calendar.AllDay:
		r.End = e.At.Add(24 * time.Hour)
	case e.When == calendar.After:
		r.End = e.At.Add(resultsLate)
	default:
		r.End = e.At
	}
	if m := e.Moves; m != nil {
		r.N, r.Largest = m.N, max(m.LargestPct, -m.LargestPct)
	}
	return r
}
