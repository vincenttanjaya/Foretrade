package strategy

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/vincenttanjaya/Foretrade/api/internal/app"
	"github.com/vincenttanjaya/Foretrade/api/internal/httpx"
	"github.com/vincenttanjaya/Foretrade/api/internal/market"
)

const (
	maxWatches = 20
	watchTick  = 15 * time.Second
	watchLate  = 5 * time.Second // after a bar's close, for the feed to have it
	watchAgain = 2 * time.Minute // no new bar yet: a closed session, a halt or an outage
)

// watchOn is the market a watch is on: the ?symbol= of the request, "" for the
// strategy's own, which is how the row keeps it.
func watchOn(r *http.Request, own string) (string, error) {
	symbol := r.URL.Query().Get("symbol")
	if symbol == "" {
		return "", nil
	}
	info, ok := market.Lookup(symbol)
	if !ok {
		return "", &app.BadRequest{Msg: "Unknown symbol."}
	}
	if info.Symbol == own {
		return "", nil
	}
	return info.Symbol, nil
}

// watch starts telling the user when the strategy's signal changes, on its own
// market or on ?symbol=: PUT /api/strategies/{id}/watch. Any strategy they can
// open; idempotent.
func (h *handler) watch(w http.ResponseWriter, r *http.Request) {
	ctx, uid, id := r.Context(), httpx.UserID(r.Context()), r.PathValue("id")
	s, err := h.openable(ctx, uid, id)
	symbol := ""
	if err == nil {
		symbol, err = watchOn(r, s.Spec.Symbol)
	}
	if err != nil {
		app.WriteError(w, err)
		return
	}
	s.Spec.Symbol = cmp.Or(symbol, s.Spec.Symbol)
	closed, others, err := h.bars(ctx, s.Spec)
	if err != nil {
		app.WriteError(w, err)
		return
	}
	sig := signalOf(s.Spec, closed, others)
	if sig == nil {
		app.WriteError(w, &app.Conflict{Msg: "There is too little price history to read this strategy's signal yet."})
		return
	}
	err = pgx.BeginFunc(ctx, h.d.DB, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, "select from users where id = $1 for update", uid); err != nil { // one at a time, for the count
			return err
		}
		tag, err := tx.Exec(ctx, `insert into strategy_watches (user_id, strategy_id, name, spec, side, as_of, check_at, symbol)
			select $1, $2, $3, $4, $5, $6, $7, $9 where (select count(*) from strategy_watches where user_id = $1 and (strategy_id <> $2 or symbol <> $9)) < $8
			on conflict (user_id, strategy_id, symbol) do update set name = excluded.name`,
			uid, id, clip(s.Name, 80), s.Spec, sig.Side, sig.AsOf, nextCheck(s.Spec, sig.AsOf, time.Now()), maxWatches, symbol)
		if err == nil && tag.RowsAffected() == 0 {
			err = &app.Conflict{Msg: fmt.Sprintf("You are following %d signals. Stop following one first.", maxWatches)}
		}
		return err
	})
	if err != nil {
		app.WriteError(w, err)
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"watching": true, "signal": sig})
}

// unwatch is DELETE /api/strategies/{id}/watch, with ?symbol= for that market's; idempotent.
func (h *handler) unwatch(w http.ResponseWriter, r *http.Request) {
	ctx, id := r.Context(), r.PathValue("id")
	if !isUUID(id) {
		app.WriteError(w, app.ErrNotFound)
		return
	}
	symbol, err := watchOn(r, "")
	if err != nil {
		app.WriteError(w, err)
		return
	}
	// The strategy may be gone, and with it which market is its own: the row's rules say it.
	if _, err := h.d.DB.Exec(ctx, "delete from strategy_watches where user_id = $1 and strategy_id = $2 and (symbol = $3 or symbol = '' and spec->>'symbol' = $3)", httpx.UserID(ctx), id, symbol); err != nil {
		app.WriteError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// stands fills in what a full strategy body says about now: where its rules
// stand, and whether the user follows them.
func (h *handler) stands(ctx context.Context, uid string, s *Strategy) {
	s.Signal = h.signal(ctx, s.Spec)
	if err := h.d.DB.QueryRow(ctx, `select coalesce(bool_or(symbol = ''), false), coalesce(array_agg(symbol order by symbol) filter (where symbol <> ''), '{}')
		from strategy_watches where user_id = $1 and strategy_id = $2`, uid, s.ID).Scan(&s.Watching, &s.Follows); err != nil {
		slog.Warn("strategy watch state", "strategy", s.ID, "err", err)
	}
}

// nextCheck is when the bar after the one that closed at asOf should be in.
func nextCheck(s Spec, asOf, now time.Time) time.Time {
	at := asOf.Add(time.Duration(market.BarSeconds(s.Interval))*time.Second + watchLate)
	if at.Before(now) {
		return now.Add(watchAgain)
	}
	return at
}

// RunWatches looks at the followed strategies that have a new bar until ctx ends.
func RunWatches(ctx context.Context, d *app.Deps) {
	t := time.NewTicker(watchTick)
	defer t.Stop()
	for {
		if err := checkWatches(ctx, d, time.Now()); err != nil && ctx.Err() == nil {
			slog.Error("strategy watches", "err", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

type watched struct {
	User, Strategy, Name string
	Symbol               string // "" = the strategy's own market
	Spec                 Spec
	Side                 string
	AsOf                 time.Time
}

// checkWatches reads the signal of every followed strategy that is due and
// records a flip where it changed. One that cannot be read waits its turn
// again and does not hold up the others.
func checkWatches(ctx context.Context, d *app.Deps, now time.Time) error {
	rows, _ := d.DB.Query(ctx, `select w.user_id::text, w.strategy_id::text, w.name, w.symbol, w.spec, w.side, w.as_of from strategy_watches w
		join users u on u.id = w.user_id where u.disabled_at is null and w.check_at <= $1 order by w.check_at limit 200`, now)
	due, err := pgx.CollectRows(rows, pgx.RowToStructByPos[watched])
	if err != nil {
		return err
	}
	h := &handler{d: d}
	var failed error
	for _, w := range due {
		if err := h.checkWatch(ctx, w, now); err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			failed = errors.Join(failed, fmt.Errorf("strategy %s: %w", w.Strategy, err))
		}
	}
	return failed
}

// signalAfter is signalOf for rules last seen on side at asOf. The backtest
// reads a fixed number of bars, so a position older than those drops out of it
// without any rule closing it: then the rules go on from side instead. That
// leaves out a stop or target, whose entry price is out of the window too.
func signalAfter(s Spec, closed []market.Candle, o Others, side string, asOf time.Time) *Signal {
	sig := signalOf(s, closed, o)
	if sig == nil || sig.Side == side || sig.Since != nil && !sig.Since.Before(asOf) {
		return sig
	}
	from := slices.IndexFunc(closed, func(c market.Candle) bool { return c.T+market.BarSeconds(s.Interval) > asOf.Unix() })
	if from >= 0 {
		sig.Side = DecideWith(s, closed, o, side, from)
	}
	return sig
}

func (h *handler) checkWatch(ctx context.Context, w watched, now time.Time) error {
	mctx, cancel := context.WithTimeout(ctx, forwardBudget)
	defer cancel()
	closed, others, err := h.bars(mctx, w.Spec)
	var sig *Signal
	if err == nil {
		sig = signalAfter(w.Spec, closed, others, w.Side, w.AsOf)
	} else {
		slog.Warn("strategy watch", "symbol", w.Spec.Symbol, "interval", w.Spec.Interval, "err", err)
	}
	if sig == nil || !sig.AsOf.After(w.AsOf) { // no news
		_, err := h.d.DB.Exec(ctx, "update strategy_watches set check_at = $3 where user_id = $1 and strategy_id = $2 and symbol = $4", w.User, w.Strategy, now.Add(watchAgain), w.Symbol)
		return err
	}
	return pgx.BeginFunc(ctx, h.d.DB, func(tx pgx.Tx) error {
		// Only the instance that moves as_of on records the flip.
		tag, err := tx.Exec(ctx, `update strategy_watches set side = $3, as_of = $4, check_at = $5
			where user_id = $1 and strategy_id = $2 and as_of = $6 and symbol = $7`, w.User, w.Strategy, sig.Side, sig.AsOf, nextCheck(w.Spec, sig.AsOf, now), w.AsOf, w.Symbol)
		if err != nil || tag.RowsAffected() == 0 || sig.Side == w.Side {
			return err
		}
		if _, err := tx.Exec(ctx, `insert into strategy_flips (user_id, strategy_id, name, symbol, bar, was, side, price) values ($1, $2, $3, $4, $5, $6, $7, $8)`,
			w.User, w.Strategy, w.Name, w.Spec.Symbol, w.Spec.Interval, w.Side, sig.Side, closed[len(closed)-1].C); err != nil {
			return err
		}
		_, err = tx.Exec(ctx, "delete from strategy_flips where user_id = $1 and at < now() - interval '30 days'", w.User) // the bell shows 14
		return err
	})
}

// Flip is one change of a followed strategy's signal, for the notifications bell.
type Flip struct {
	ID, Strategy, Name, Symbol, Interval, Was, Side string
	Price                                           float64
	At                                              time.Time
}

// Flips are the user's of the last 14 days, newest first, at most 50.
func Flips(ctx context.Context, db *pgxpool.Pool, userID string) ([]Flip, error) {
	rows, _ := db.Query(ctx, `select id::text, strategy_id::text, name, symbol, bar, was, side, price, at from strategy_flips
		where user_id = $1 and at > now() - interval '14 days' order by at desc limit 50`, userID)
	return pgx.CollectRows(rows, pgx.RowToStructByPos[Flip])
}
