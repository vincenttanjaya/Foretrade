package alerts

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/vincenttanjaya/Foretrade/api/internal/app"
	"github.com/vincenttanjaya/Foretrade/api/internal/market"
	"github.com/vincenttanjaya/Foretrade/api/internal/paper"
)

// nextRun is the first instant strictly after `after` at atMinute (minutes
// after 00:00 UTC) every day, Monday to Friday for every "weekdays", or on
// weekday (0 = Sunday) for every "week".
func nextRun(every string, atMinute, weekday int, after time.Time) time.Time {
	after = after.UTC()
	t := time.Date(after.Year(), after.Month(), after.Day(), 0, atMinute, 0, 0, time.UTC)
	step := 1
	if every == "week" {
		step = 7
		t = t.AddDate(0, 0, (weekday-int(t.Weekday())+7)%7)
	}
	if !t.After(after) {
		t = t.AddDate(0, 0, step)
	}
	for every == "weekdays" && (t.Weekday() == time.Saturday || t.Weekday() == time.Sunday) {
		t = t.AddDate(0, 0, 1)
	}
	return t
}

// atMinute reads a validated "HH:MM" as minutes after midnight.
func atMinute(hhmm string) int {
	t, _ := time.Parse("15:04", hhmm)
	return t.Hour()*60 + t.Minute()
}

// FirstRun is a validated schedule's first run: the first matching instant strictly after now.
func FirstRun(in Input) time.Time {
	wd := 0
	if in.Weekday != nil {
		wd = *in.Weekday
	}
	return nextRun(in.Every, atMinute(in.At), wd, time.Now())
}

// ScheduleLabel is a schedule as words: "daily 08:00 UTC", "weekdays 08:00 UTC" or "Mondays 09:00 UTC".
func ScheduleLabel(every, at string, weekday *int) string {
	switch {
	case every == "week" && weekday != nil:
		return fmt.Sprintf("%ss %s UTC", time.Weekday(*weekday), at)
	case every == "weekdays":
		return "weekdays " + at + " UTC"
	}
	return "daily " + at + " UTC"
}

// dollars is an order size: "$100", "$1,000", "$250.50".
func dollars(x float64) string { return strings.TrimSuffix(paper.Money(x), ".00") }

// dueSchedule is a schedule whose slot has come.
type dueSchedule struct {
	id, userID            string
	every, symbol, action string
	at, weekday           int
	slot                  time.Time
}

// runSchedules runs each due schedule of an enabled account once (runSchedule).
// ponytail: runs missed while the API was down are not replayed; a late check runs once, then the next slot.
func runSchedules(ctx context.Context, d *app.Deps) error {
	rows, _ := d.DB.Query(ctx, `select a.id::text, a.user_id::text, a.every, a.symbol, a.action, a.at_minute, coalesce(a.weekday, 0), a.next_run_at
		from alerts a join users u on u.id = a.user_id
		where a.trigger = 'schedule' and a.action<>'research' and a.status = 'active' and a.next_run_at <= now() and u.disabled_at is null`)
	list, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (dueSchedule, error) {
		var s dueSchedule
		return s, r.Scan(&s.id, &s.userID, &s.every, &s.symbol, &s.action, &s.at, &s.weekday, &s.slot)
	})
	if err != nil {
		return err
	}
	for _, s := range list {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err := runSchedule(context.WithoutCancel(ctx), d, s); err != nil {
			slog.Error("schedule run", "id", s.id, "err", err)
		}
	}
	return nil
}

// runSchedule posts a due schedule's brief, or places its paper order, and logs
// the run in the transaction that moves next_run_at on: concurrent checks run
// the slot once, and a crash or any other error before the commit leaves it due
// for the next check. A refused order, or one the market is down for, is a
// failed run.
func runSchedule(ctx context.Context, d *app.Deps, s dueSchedule) error {
	order := s.action != "notify"
	// The market and the wire are read before the transaction, on a budget of their own.
	read, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	body := ""
	var quotes []market.Asset
	if order {
		var err error
		if quotes, err = orderQuotes(read, d, s.symbol); err != nil {
			slog.Warn("schedule run: no quotes", "id", s.id, "err", err)
		}
		d.Paper.Prepare(read, s.userID, s.symbol)
	} else {
		body = brief(read, d, s.symbol)
	}
	ctx, cancel = context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	after := clock()
	if after.Before(s.slot) { // Postgres's clock is ahead: past this slot, not this slot again
		after = s.slot
	}
	return pgx.BeginFunc(ctx, d.DB, func(tx pgx.Tx) error {
		var userID string
		// The owner, the account, then the alert, as fire locks them.
		err := tx.QueryRow(ctx, `select u.id::text from users u join alerts a on a.user_id = u.id
			where a.id = $1 and a.status = 'active' and u.disabled_at is null for no key update of u`, s.id).Scan(&userID)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		var ledger *paper.Ledger
		if order {
			if ledger, err = d.Paper.LockTx(ctx, tx, userID, quotes); err != nil {
				return err
			}
		}
		a, err := scan(tx.QueryRow(ctx, `update alerts set next_run_at = $3, fired_at = now()
			where id = $1 and next_run_at = $2 and action<>'research' and status = 'active' returning `+columns,
			s.id, s.slot, nextRun(s.every, s.at, s.weekday, after)))
		if errors.Is(err, pgx.ErrNoRows) {
			return nil // run elsewhere or cancelled meanwhile
		}
		if err != nil {
			return err
		}
		status := "ok"
		var tradeID, msg *string
		if order {
			t, err := ledger.Order(ctx, paper.OrderRequest{Symbol: a.Symbol, Side: a.Action, Notional: a.Notional, Leverage: a.Leverage, Source: "alert",
				Note: fmt.Sprintf("Workflow: %s %s %s %s", a.Action, dollars(*a.Notional), a.Symbol, ScheduleLabel(*a.Every, *a.At, a.Weekday)), RefID: &a.ID})
			switch {
			case refused(err) || errors.Is(err, market.ErrUpstream):
				status, msg = "failed", new(orderError(a.ID, err))
			case err != nil:
				return err
			default:
				verb := map[string]string{"buy": "Bought", "sell": "Sold"}[a.Action]
				body, tradeID = fmt.Sprintf("%s %s %s at %s", verb, dollars(*a.Notional), a.Symbol, paper.Money(t.Price)), &t.ID
			}
		}
		_, err = tx.Exec(ctx, `insert into alert_runs (alert_id, user_id, status, body, trade_id, error) values ($1, $2, $3, $4, $5, $6)`,
			a.ID, userID, status, body, tradeID, msg)
		return err
	})
}

// brief is a schedule's deterministic brief, no model call: "BTC $61,240.50
// (+1.2% 24h)", then the stored wire's sentiment (a brief under 48 h old)
// and top headline (48 h) when there are any.
func brief(ctx context.Context, d *app.Deps, symbol string) string {
	body := symbol + " price unavailable right now"
	if assets, err := d.Market.Assets(ctx); err == nil {
		for _, x := range assets {
			if x.Symbol == symbol {
				body = fmt.Sprintf("%s %s (%+.1f%% 24h)", symbol, paper.Money(x.Price), x.Change24hPct)
			}
		}
	}
	if b, err := d.Research.LatestBrief(ctx); err != nil {
		slog.Warn("schedule brief: market brief", "err", err)
	} else if b != nil && time.Since(b.CreatedAt) < 48*time.Hour {
		for _, s := range b.Sentiment {
			if s.Symbol == symbol {
				body += fmt.Sprintf(" · wire sentiment %s: %s", s.Label, clip(s.Reason, 140))
			}
		}
	}
	if h, err := d.Research.Headlines(ctx, symbol, 48*time.Hour, 1); err != nil {
		slog.Warn("schedule brief: headlines", "err", err)
	} else if len(h) > 0 {
		body += " · Top headline: " + clip(h[0].Title, 120)
	}
	return body
}
