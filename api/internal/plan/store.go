package plan

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/vincenttanjaya/Foretrade/api/internal/paper"
)

// querier is the pool or a transaction.
type querier interface {
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
}

// Settings is what the "My rules" page shows and saves.
type Settings struct {
	TimeZone     string      `json:"timeZone"` // "" until the user picks one: days are UTC then
	NextTimeZone *ZoneChange `json:"nextTimeZone"`
	Rules        []Rule      `json:"rules"`   // in force now
	Pending      []Pending   `json:"pending"` // loosened, from the user's next day on
	Suggested    []Rule      `json:"suggested"`
}

type ZoneChange struct {
	TimeZone string    `json:"timeZone"`
	At       time.Time `json:"at"`
}

// Pending is a rule as it will be from At on; a nil Rule turns it off.
type Pending struct {
	Key  Key       `json:"key"`
	Rule *Rule     `json:"rule"`
	At   time.Time `json:"at"`
}

// zoneOf is the user's time zone in force at now, and the one that waits.
func zoneOf(ctx context.Context, q querier, userID string, now time.Time, lock string) (name string, next *ZoneChange, err error) {
	var nextName *string
	var at *time.Time
	err = q.QueryRow(ctx, "select time_zone, next_time_zone, next_at from plan_settings where user_id = $1"+lock, userID).Scan(&name, &nextName, &at)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil, nil
	}
	if err != nil || nextName == nil {
		return name, nil, err
	}
	if !at.After(now) {
		return *nextName, nil, nil
	}
	return name, &ZoneChange{*nextName, *at}, nil
}

// location is zoneOf's name as a location; UTC for "" and for a name this build no longer knows.
func location(name string) *time.Location {
	if loc, err := zone(name); err == nil {
		return loc
	}
	return time.UTC
}

// rulesAt are the user's rules in force at now, in Keys order.
func rulesAt(ctx context.Context, q querier, userID string, now time.Time) ([]Rule, error) {
	rows, err := q.Query(ctx, `select distinct on (key) key, mode, value, unit, losses from plan_rules
		where user_id = $1 and effective_at <= $2 order by key, effective_at desc, id desc`, userID, now)
	if err != nil {
		return nil, err
	}
	all, err := pgx.CollectRows(rows, pgx.RowToStructByPos[Rule])
	if err != nil {
		return nil, err
	}
	out := []Rule{}
	for _, k := range Keys {
		if r := find(all, k); r != nil && r.Mode != Off {
			out = append(out, *r)
		}
	}
	return out, nil
}

// pendingAt are the changes still waiting at now, in Keys order.
func pendingAt(ctx context.Context, q querier, userID string, now time.Time) ([]Pending, error) {
	rows, err := q.Query(ctx, `select distinct on (key) key, mode, value, unit, losses, effective_at from plan_rules
		where user_id = $1 and effective_at > $2 order by key, effective_at desc, id desc`, userID, now)
	if err != nil {
		return nil, err
	}
	out, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (Pending, error) {
		var p Pending
		var x Rule
		err := r.Scan(&x.Key, &x.Mode, &x.Value, &x.Unit, &x.Losses, &p.At)
		p.Key = x.Key
		if x.Mode != Off {
			p.Rule = &x
		}
		return p, err
	})
	slices.SortFunc(out, func(a, b Pending) int { return slices.Index(Keys, a.Key) - slices.Index(Keys, b.Key) })
	return out, err
}

func settings(ctx context.Context, q querier, userID string, now time.Time) (Settings, error) {
	s := Settings{Suggested: Suggested()}
	var err error
	if s.TimeZone, s.NextTimeZone, err = zoneOf(ctx, q, userID, now, ""); err != nil {
		return s, err
	}
	if s.Rules, err = rulesAt(ctx, q, userID, now); err != nil {
		return s, err
	}
	s.Pending, err = pendingAt(ctx, q, userID, now)
	return s, err
}

func same(a, b *Rule) bool { return a == nil && b == nil || a != nil && b != nil && *a == *b }

// save makes want the user's rules and name their time zone. Tightening counts
// at once. Loosening a rule they committed to (waits), and moving their day
// while such a rule is on, count from their next day; until then the old rule
// stands. Asking again for what already waits changes nothing.
func save(ctx context.Context, tx pgx.Tx, userID, name string, want []Rule, now time.Time) error {
	if _, err := tx.Exec(ctx, "insert into plan_settings (user_id, time_zone) values ($1, $2) on conflict do nothing", userID, name); err != nil {
		return err
	}
	current, next, err := zoneOf(ctx, tx, userID, now, " for update")
	if err != nil {
		return err
	}
	inForce, err := rulesAt(ctx, tx, userID, now)
	if err != nil {
		return err
	}
	waiting, err := pendingAt(ctx, tx, userID, now)
	if err != nil {
		return err
	}
	tomorrow := nextDay(now, location(current))
	committed := slices.ContainsFunc(inForce, func(r Rule) bool { return waits(&r, nil) })
	switch {
	case next != nil && next.TimeZone == name:
	case name != current && committed:
		_, err = tx.Exec(ctx, "update plan_settings set time_zone = $2, next_time_zone = $3, next_at = $4 where user_id = $1", userID, current, name, tomorrow)
	default:
		_, err = tx.Exec(ctx, "update plan_settings set time_zone = $2, next_time_zone = null, next_at = null where user_id = $1", userID, name)
	}
	if err != nil {
		return err
	}
	for _, k := range Keys {
		cur, next := find(inForce, k), find(want, k)
		wish := cur
		if i := slices.IndexFunc(waiting, func(p Pending) bool { return p.Key == k }); i >= 0 {
			wish = waiting[i].Rule
		}
		if same(wish, next) {
			continue
		}
		if _, err := tx.Exec(ctx, "delete from plan_rules where user_id = $1 and key = $2 and effective_at > $3", userID, k, now); err != nil {
			return err
		}
		if same(cur, next) {
			continue // back to what is in force: the change that waited is gone
		}
		at := now
		if waits(cur, next) {
			at = tomorrow
		}
		r := Rule{Key: k, Mode: Off, Unit: "pct"}
		if next != nil {
			r = *next
		}
		if _, err := tx.Exec(ctx, `insert into plan_rules (user_id, key, mode, value, unit, losses, effective_at) values ($1, $2, $3, $4, $5, $6, $7)`,
			userID, r.Key, r.Mode, r.Value, r.Unit, r.Losses, at); err != nil {
			return err
		}
	}
	return nil
}

// ledger reads userID's trades, oldest first, with what Rounds needs of them.
// ponytail: the whole history on every check with a cool-down on; read from the last flat moment when accounts reach many thousand trades.
func ledger(ctx context.Context, q querier, userID string) ([]paper.Trade, error) {
	rows, err := q.Query(ctx, `select id::text, symbol, side, qty, price, realized_pnl, source, created_at from trades
		where user_id = $1 order by created_at, seq`, userID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (paper.Trade, error) {
		var t paper.Trade
		return t, r.Scan(&t.ID, &t.Symbol, &t.Side, &t.Qty, &t.Price, &t.RealizedPnl, &t.Source, &t.CreatedAt)
	})
}

// firstBefore is the id of the account's oldest trade or prediction stake
// before at, "" when it had none: then its equity at that time was the
// starting balance. A reset deletes them, so the id also names the history.
func firstBefore(ctx context.Context, q querier, userID string, at time.Time) (string, error) {
	var id string
	err := q.QueryRow(ctx, `select id::text from (
			(select id, created_at from trades where user_id = $1 and created_at < $2 order by created_at, seq limit 1)
			union all
			(select id, created_at from market_positions where user_id = $1 and created_at < $2 order by created_at, id limit 1)) x
		order by created_at limit 1`, userID, at).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		err = nil
	}
	return id, err
}

// baseline is the stored equity at a past time, nil when it isn't worked out yet.
func baseline(ctx context.Context, q querier, userID string, at time.Time, starting float64) (*float64, error) {
	first, err := firstBefore(ctx, q, userID, at)
	if err != nil {
		return nil, err
	}
	if first == "" {
		return &starting, nil
	}
	var equity float64
	err = q.QueryRow(ctx, "select equity from plan_baselines where user_id = $1 and at = $2 and first_id = $3", userID, at, first).Scan(&equity)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	return &equity, err
}
