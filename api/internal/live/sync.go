package live

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/vincenttanjaya/Foretrade/api/internal/app"
	"github.com/vincenttanjaya/Foretrade/api/internal/live/readonly"
	"github.com/vincenttanjaya/Foretrade/api/internal/market"
)

const (
	syncTick = 3 * time.Second // how often due accounts are looked for
	// How often one account is read: while its page is open, while it holds a
	// position or its user was here lately, and otherwise.
	watchedEvery = 30 * time.Second
	activeEvery  = time.Minute
	idleEvery    = 15 * time.Minute
	pendingEvery = 10 * time.Second // while its past is being read
	watchedFor   = time.Minute      // the page asks every 15 s
	activeFor    = 10 * time.Minute

	claimFor  = 2 * time.Minute // longer than any one read of an account takes
	readLimit = 45 * time.Second
	syncBatch = 6 // accounts read at once

	historyBack  = 89 * 24 * time.Hour // PopDEX and Bitget serve 90 days, Binance 3 months
	historyPages = 6                   // per account and read, fills and funding together
	overlap      = 2 * time.Minute     // read again: a row can appear a moment after its time
	fillsEvery   = 10 * time.Minute    // when no position changed
)

// history is how far an account's past has been read, per kind.
type history struct {
	Fills   progress `json:"fills"`
	Funding progress `json:"funding"`
	// Limited: the account has maxFills, so no more are read.
	// ponytail: nobody who trades by hand gets there; the wallet of a bot does.
	Limited bool `json:"limited,omitempty"`
	// Moved: a position changed and the fills that did it are not read yet. It
	// is stored with that position, so a read that fails or stops doesn't lose it.
	Moved bool `json:"moved,omitempty"`
}

type progress struct {
	To   time.Time `json:"to"`             // everything before it is stored
	Page *page     `json:"page,omitempty"` // a window begun and not finished
}

type page struct {
	From   time.Time `json:"from"`
	To     time.Time `json:"to"`
	Cursor string    `json:"cursor"`
	Failed int       `json:"failed,omitempty"` // reads in a row
}

// complete reports that the past has been read up to about the last read of the
// account, and that nothing known to be missing is still to come.
func (h history) complete(syncedAt *time.Time) bool {
	return syncedAt != nil && !h.Limited && !h.Moved && h.Fills.Page == nil && h.Funding.Page == nil &&
		syncedAt.Sub(h.Fills.To) < 2*fillsEvery && syncedAt.Sub(h.Funding.To) < 2*time.Hour
}

// Run reads the accounts that are due until ctx ends.
func (s *Service) Run(ctx context.Context) {
	t := time.NewTicker(syncTick)
	defer t.Stop()
	for {
		n, err := s.pass(ctx)
		if err != nil && ctx.Err() == nil {
			slog.Error("live accounts", "err", err)
		}
		if n == syncBatch && err == nil && ctx.Err() == nil {
			continue // more may be due
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// pass claims the accounts that are due, the longest overdue first, and reads them.
func (s *Service) pass(ctx context.Context) (int, error) {
	due, err := s.claim(ctx, "", syncBatch)
	if err != nil {
		return 0, err
	}
	var wg sync.WaitGroup
	for _, a := range due {
		wg.Go(func() {
			if err := s.sync(ctx, a, true); err != nil && ctx.Err() == nil {
				slog.Warn("live account not read", "venue", a.Venue, "account", a.ID, "err", err)
			}
		})
	}
	wg.Wait()
	return len(due), nil
}

// claim takes up to n due accounts, or account id whether it is due or not,
// for claimFor: no other server or request reads them meanwhile.
func (s *Service) claim(ctx context.Context, id string, n int) ([]row, error) {
	rows, err := s.d.DB.Query(ctx, `update live_accounts set claimed_until = now() + make_interval(secs => $1) where id in (
			select a.id from live_accounts a join users u on u.id = a.user_id
			where a.next_sync_at is not null and (a.claimed_until is null or a.claimed_until < now()) and u.disabled_at is null
				and case when $2 = '' then a.next_sync_at <= now() else a.id::text = $2 end
			order by a.next_sync_at limit $3 for update of a skip locked)
		returning `+rowColumns, claimFor.Seconds(), id, n)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, scanRow)
}

// sync reads a claimed account and stores it: its state first, then, when
// past is set, a few pages of its history. A failure keeps the last state,
// says why, and waits longer each time.
func (s *Service) sync(ctx context.Context, a row, past bool) error {
	ctx, cancel := context.WithTimeout(ctx, readLimit)
	defer cancel()
	open, ok := s.readers[a.Venue]
	if !ok {
		return errors.New("no reader for venue " + a.Venue) // the claim runs out
	}
	var err error
	if withKey(a.Venue) {
		a.key, err = s.keyFor(ctx, a)
	}
	var r reader
	var now state
	if err == nil {
		r = open(a)
		now, err = read(ctx, r)
	}
	if err != nil {
		if notAsked(err) || errors.Is(err, context.Canceled) { // nothing was asked: not the venue's fault
			dbErr := s.keep(ctx, "update live_accounts set claimed_until = null, next_sync_at = now() + interval '20 seconds' where id = $1", a.ID)
			return dbErr
		}
		problem, wait, stop := problemOf(err, a.Failures)
		// A key entered meanwhile is not stopped for the one before it.
		dbErr := s.keep(ctx, `update live_accounts set failures = failures + 1, problem = $2, claimed_until = null,
			next_sync_at = case when not $4 or exists (select from live_keys where account_id = live_accounts.id and sealed is not null)
				then now() + make_interval(secs => $3) end where id = $1`, a.ID, problem, wait.Seconds(), stop)
		if readonly.KindOf(err) == readonly.Unified { // Bitget moved the account: asking for its rights again tells where it is now
			dbErr = errors.Join(dbErr, s.keep(ctx, "update live_keys set checked_at = checked_at - make_interval(secs => $2) where account_id = $1", a.ID, rightsEvery.Seconds()))
		}
		return errors.Join(err, dbErr)
	}
	a.History.Moved = a.History.Moved || changed(a.State, now)
	stored, err := json.Marshal(now)
	if err != nil {
		return err
	}
	before, err := json.Marshal(a.History)
	if err != nil {
		return err
	}
	// The claim stays while history is read.
	if err := s.keep(ctx, "update live_accounts set state = $2, history = $3, synced_at = now(), failures = 0, problem = '' where id = $1", a.ID, stored, before); err != nil {
		return err
	}
	soon := time.Second // the past of an account just added
	var historyErr error
	if past {
		pending, err := s.readHistory(ctx, r, &a, now)
		if historyErr, soon = err, 0; pending {
			soon = pendingEvery
		}
	}
	hist, err := json.Marshal(a.History)
	if err != nil {
		return err
	}
	err = s.keep(ctx, `update live_accounts set history = $2, claimed_until = null, next_sync_at = now() + make_interval(secs => case
			when $3 > 0 then $3
			when seen_at > now() - make_interval(secs => $4) then $5
			when $6 or seen_at > now() - make_interval(secs => $7) then $8
			else $9 end) where id = $1`,
		a.ID, hist, soon.Seconds(), watchedFor.Seconds(), watchedEvery.Seconds(), len(now.Positions) > 0, activeFor.Seconds(), activeEvery.Seconds(), idleEvery.Seconds())
	return errors.Join(historyErr, err)
}

// notAsked reports that a venue's request limit kept the question here.
func notAsked(err error) bool {
	return errors.Is(err, market.ErrPopdexBusy) || readonly.KindOf(err) == readonly.Busy
}

// keep writes what was read, also when ctx has ended: at shutdown, or after a slow venue.
func (s *Service) keep(ctx context.Context, sql string, args ...any) error {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	_, err := s.d.DB.Exec(ctx, sql, args...)
	return err
}

// read is the account's whole state now.
func read(ctx context.Context, r reader) (s state, err error) {
	if s.Overview, s.At, err = r.Overview(ctx); err != nil {
		return s, err
	}
	if s.Positions, err = r.Positions(ctx); err != nil {
		return s, err
	}
	s.Stops, err = r.Stops(ctx)
	return s, err
}

// changed reports whether a position was opened, closed or resized since was.
func changed(was *state, now state) bool {
	if was == nil || len(was.Positions) != len(now.Positions) {
		return true
	}
	type sized struct {
		symbol, side, mode string
		qty, entry         float64
	}
	of := func(h held) sized { return sized{h.VenueSymbol, h.Side, h.MarginMode, h.Qty, h.Entry} }
	before := map[sized]bool{}
	for _, h := range was.Positions {
		before[of(h)] = true
	}
	for _, h := range now.Positions {
		if !before[of(h)] {
			return true
		}
	}
	return false
}

// readHistory goes on with the account's fills and funding, at most
// historyPages pages. pending reports that more is waiting. Funding is
// settled on the hour, so one read an hour is enough.
func (s *Service) readHistory(ctx context.Context, r reader, a *row, now state) (pending bool, err error) {
	pages := historyPages
	start := now.At.Add(-historyBack)
	h := &a.History
	fillsDue := h.Moved || now.At.Sub(h.Fills.To) >= fillsEvery
	fundingDue := now.At.Add(-time.Minute).Truncate(time.Hour).After(h.Funding.To.Truncate(time.Hour))
	if fillsDue || h.Fills.Page != nil {
		if err := s.d.DB.QueryRow(ctx, "select count(*) >= $2 from (select from live_fills where account_id = $1 limit $2) f", a.ID, maxFills).Scan(&h.Limited); err != nil {
			return false, err
		}
	}
	if !h.Limited {
		err = follow(ctx, &h.Fills, fillsDue, start, now.At, r.span(), &pages, r.Fills, func(rows []Fill) error {
			return kept(insertFills(ctx, s.d.DB, *a, rows, "on conflict do nothing"))
		})
	}
	if h.Limited || h.Fills.Page == nil && !h.Fills.To.Before(now.At) {
		h.Moved = false
	}
	if err == nil {
		err = follow(ctx, &h.Funding, fundingDue, start, now.At, r.span(), &pages, r.Funding, func(rows []Funding) error {
			return kept(insertFunding(ctx, s.d.DB, *a, rows))
		})
	}
	pending = err == nil && (!h.Limited && h.Fills.behind(now.At) || h.Funding.behind(now.At))
	if notAsked(err) {
		err = nil // the next read goes on
	}
	return pending, err
}

// kept forgives what an account removed in the meantime makes impossible.
func kept(err error) error {
	if errors.Is(removed(err), app.ErrNotFound) {
		return nil
	}
	return err
}

// behind reports that p stopped in the middle, not that it is merely a few minutes old.
func (p progress) behind(now time.Time) bool { return p.Page != nil || now.Sub(p.To) > 2*time.Hour }

// follow reads p's kind of history on from where it stopped, page by page,
// saving each: a window interrupted by the page limit or an error goes on with
// its next page. Rows are keyed, so reading one twice stores it once.
func follow[T any](ctx context.Context, p *progress, due bool, start, now time.Time, span time.Duration, pages *int,
	fetch func(context.Context, time.Time, time.Time, string) ([]T, string, error), save func([]T) error) error {
	if p.Page != nil && p.Page.From.Before(start.Add(-12*time.Hour)) { // put down for days: the venue no longer goes back that far
		p.Page, due = nil, true
	}
	for due || p.Page != nil {
		if p.Page == nil {
			from := p.To.Add(-overlap)
			if from.Before(start) {
				from = start
			}
			to := from.Add(span)
			if to.After(now) {
				to = now
			}
			if !to.After(from) {
				return nil
			}
			p.Page = &page{From: from, To: to}
		}
		if *pages == 0 {
			return nil
		}
		*pages--
		rows, next, err := fetch(ctx, p.Page.From, p.Page.To, p.Page.Cursor)
		if err != nil {
			if !notAsked(err) {
				if p.Page.Failed++; p.Page.Failed%3 == 0 {
					p.Page.Cursor = "" // it may be the cursor that the venue refuses
				}
			}
			return err
		}
		p.Page.Failed = 0
		if err := save(rows); err != nil {
			return err
		}
		if next != "" {
			p.Page.Cursor = next
			continue
		}
		p.To, p.Page = p.Page.To, nil
		due = p.To.Before(now)
	}
	return nil
}

type execer interface {
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
}

// insertFills stores fills of a; onConflict says what happens to one it has already.
func insertFills(ctx context.Context, q execer, a row, fills []Fill, onConflict string) error {
	return insertRows(ctx, q, a, fills, `insert into live_fills (account_id, user_id, ext_id, symbol, venue_symbol, side, position_side, qty, price, fee, fee_asset,
			realized_pnl, order_id, maker, cause, at)
		select $1, $2, "id", symbol, "venueSymbol", side, "positionSide", qty, price, fee, "feeAsset", "realizedPnl", "orderId", maker, cause, at
		from jsonb_to_recordset($3) x("id" text, symbol text, "venueSymbol" text, side text, "positionSide" text, qty float8, price float8, fee float8,
			"feeAsset" text, "realizedPnl" float8, "orderId" text, maker bool, cause text, at timestamptz)
		`+onConflict)
}

func insertFunding(ctx context.Context, q execer, a row, payments []Funding) error {
	return insertRows(ctx, q, a, payments, `insert into live_funding (account_id, user_id, ext_id, symbol, venue_symbol, position_side, qty, rate, amount, at)
		select $1, $2, "id", symbol, "venueSymbol", "positionSide", qty, rate, amount, at
		from jsonb_to_recordset($3) x("id" text, symbol text, "venueSymbol" text, "positionSide" text, qty float8, rate float8, amount float8, at timestamptz)
		on conflict do nothing`)
}

func insertRows[T any](ctx context.Context, q execer, a row, rows []T, sql string) error {
	if len(rows) == 0 {
		return nil
	}
	list, err := json.Marshal(rows)
	if err == nil {
		_, err = q.Exec(ctx, sql, a.ID, a.UserID, list)
	}
	return err
}

// touch notes that the user is looking, and brings the next read of an account forward when its last is old by now.
func (s *Service) touch(ctx context.Context, userID string) error {
	_, err := s.d.DB.Exec(ctx, `update live_accounts set seen_at = now(),
			next_sync_at = case when failures = 0 and synced_at < now() - make_interval(secs => $2) then least(next_sync_at, now()) else next_sync_at end
		where user_id = $1 and next_sync_at is not null and (seen_at is null or seen_at < now() - interval '10 seconds')`, userID, watchedEvery.Seconds())
	return err
}
