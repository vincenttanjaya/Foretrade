package plan

import (
	"context"
	"errors"
	"log/slog"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"
)

// watchEvery is how often the accounts with a loss limit are looked at, as often as the engine looks at stops.
const watchEvery = 15 * time.Second

// Run watches the loss limits of every user until ctx ends, so that one reached while nobody is looking counts too.
// ponytail: it looks at the last price only, every 15 s: a loss that comes and goes in between isn't seen.
func (s *Service) Run(ctx context.Context) {
	t := time.NewTicker(watchEvery)
	defer t.Stop()
	for {
		s.watch(ctx)
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// watch looks once at every paper account that holds something and has a loss limit.
func (s *Service) watch(ctx context.Context) {
	rows, err := s.db.Query(ctx, `select user_id::text from (
			select distinct on (user_id, key) user_id, mode from plan_rules
			where key in ('dayLoss', 'weekLoss') and effective_at <= $1 order by user_id, key, effective_at desc, id desc) r
		where mode <> 'off' and exists (select from positions p where p.user_id = r.user_id) group by 1`, s.now())
	var users []string
	if err == nil {
		users, err = pgx.CollectRows(rows, pgx.RowTo[string])
	}
	for _, u := range users {
		if ctx.Err() != nil {
			return
		}
		now := s.now()
		rules, e := rulesAt(ctx, s.db, u, now)
		if e == nil {
			e = s.losses(ctx, u, rules, now)
		}
		if e != nil {
			err = e
		}
	}
	if err != nil && ctx.Err() == nil {
		slog.Warn("plan: watching loss limits", "err", err)
	}
}

// losses holds userID's paper account against its loss limits, and writes down one that is reached.
func (s *Service) losses(ctx context.Context, userID string, rules []Rule, now time.Time) error {
	rules = slices.DeleteFunc(slices.Clone(rules), func(r Rule) bool { return r.Key != DayLoss && r.Key != WeekLoss })
	if len(rules) == 0 {
		return nil
	}
	name, _, err := zoneOf(ctx, s.db, userID, now, "")
	if err != nil {
		return err
	}
	loc, times := location(name), []time.Time{}
	if find(rules, DayLoss) != nil {
		times = append(times, dayStart(now, loc))
	}
	if find(rules, WeekLoss) != nil {
		times = append(times, weekStart(now, loc))
	}
	s.baselines(ctx, userID, times...)
	p, err := s.paper.Portfolio(ctx, userID)
	if err != nil {
		return err
	}
	st, err := s.state(ctx, s.db, userID, p, loc, now, rules)
	if err != nil {
		return err
	}
	return s.latch(ctx, userID, &st, rules, p.Revision)
}

// latch writes down the loss limits of rules that st is past, and shows them in st. revision is the paper account's that st was read
// from: when a reset came in between, the loss is not the new account's.
func (s *Service) latch(ctx context.Context, userID string, st *AccountState, rules []Rule, revision int64) (err error) {
	for _, x := range []struct {
		key       Key
		pnl       *Pnl
		reached   **Reached
		at, until time.Time
	}{{DayLoss, st.Day, &st.DayReached, dayStart(st.At, st.Zone), nextDay(st.At, st.Zone)},
		{WeekLoss, st.Week, &st.WeekReached, weekStart(st.At, st.Zone), weekStart(st.At, st.Zone).AddDate(0, 0, 7)}} {
		r := find(rules, x.key)
		if r == nil || x.pnl == nil {
			continue
		}
		limit, _ := lossLimit(*r, x.pnl.From)
		if down := -x.pnl.Change; down < limit || *x.reached != nil && down <= (*x.reached).Loss || !s.priced(ctx, st.Positions) {
			continue
		}
		if _, err := s.db.Exec(ctx, `with account as materialized (select user_id from accounts where user_id = $1 and revision = $2 for share)
			insert into plan_latches as l (user_id, key, at, until, reached_at, loss, limit_usd) select user_id, $3, $4, $5, $6, $7, $8 from account
			on conflict (user_id, key, at) do update set loss = greatest(l.loss, excluded.loss)`,
			userID, revision, x.key, x.at, x.until, st.At, -x.pnl.Change, limit); err != nil {
			return err
		}
		if *x.reached, err = reachedAt(ctx, s.db, userID, x.key, st.At); err != nil {
			return err
		}
		if _, err := s.db.Exec(ctx, "delete from plan_latches where user_id = $1 and until < $2", userID, st.At.AddDate(0, 0, -30)); err != nil {
			return err
		}
	}
	return nil
}

// priced is whether every position has a price now. One without is carried at its entry, which can look like a loss
// that never was: good enough to show, not to shut the account for the day.
func (s *Service) priced(ctx context.Context, positions []Position) bool {
	quotes, err := s.market.Assets(ctx)
	if err != nil {
		return false
	}
	have := map[string]bool{}
	for _, a := range quotes {
		have[a.Symbol] = a.Price > 0
	}
	return !slices.ContainsFunc(positions, func(p Position) bool { return !have[p.Symbol] })
}

// reachedAt is the limit of key that was reached in the day or week of now, nil when none was.
func reachedAt(ctx context.Context, q querier, userID string, key Key, now time.Time) (*Reached, error) {
	var r Reached
	err := q.QueryRow(ctx, `select min(reached_at), max(loss), max(limit_usd) from plan_latches
		where user_id = $1 and key = $2 and at <= $3 and until > $3 having count(*) > 0`, userID, key, now).Scan(&r.At, &r.Loss, &r.Limit)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &r, nil
}

// Reach is the latch of a real account, accountID of userID: it writes down the loss limits st is past, and fills in the ones
// reached since the day or week of f began, so that winning it back doesn't open them again. sure is asked before a
// loss is written down: false when it may only be a fill that hasn't been read yet.
func (s *Service) Reach(ctx context.Context, userID, accountID string, f Frame, st *RealState, sure func() bool) error {
	for _, x := range []struct {
		key       Key
		pnl       *RealPnl
		at, until time.Time
	}{{DayLoss, &st.Day, f.Day, nextDay(f.Now, f.Zone)}, {WeekLoss, &st.Week, f.Week, f.Week.In(f.Zone).AddDate(0, 0, 7)}} {
		r := find(f.Rules, x.key)
		if r == nil {
			continue
		}
		reached := func() error {
			var got Reached
			err := s.db.QueryRow(ctx, `select min(reached_at), max(loss), max(limit_usd), (array_agg(estimated order by loss desc))[1] from live_latches
				where account_id = $1 and user_id = $2 and key = $3 and at <= $4 and until > $4 having count(*) > 0`, accountID, userID, x.key, f.Now).
				Scan(&got.At, &got.Loss, &got.Limit, &got.Estimated)
			if errors.Is(err, pgx.ErrNoRows) {
				return nil
			}
			if err == nil {
				x.pnl.Reached = &got
			}
			return err
		}
		if err := reached(); err != nil {
			return err
		}
		limit := realLimit(*r, st.Equity, *x.pnl)
		if limit == nil || x.pnl.Change == nil || -*x.pnl.Change < *limit || x.pnl.Reached != nil && -*x.pnl.Change <= x.pnl.Reached.Loss || !sure() {
			continue
		}
		if _, err := s.db.Exec(ctx, `insert into live_latches as l (account_id, user_id, key, at, until, reached_at, loss, limit_usd, estimated)
			select id, user_id, $3, $4, $5, $6, $7, $8, $9 from live_accounts where id = $1 and user_id = $2
			on conflict (account_id, key, at) do update set loss = excluded.loss, estimated = excluded.estimated where excluded.loss > l.loss`,
			accountID, userID, x.key, x.at, x.until, f.Now, -*x.pnl.Change, *limit, x.pnl.Estimated); err != nil {
			return err
		}
		if err := reached(); err != nil {
			return err
		}
		if _, err := s.db.Exec(ctx, "delete from live_latches where account_id = $1 and user_id = $2 and until < $3", accountID, userID, f.Now.AddDate(0, 0, -30)); err != nil {
			return err
		}
	}
	return nil
}
