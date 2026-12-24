package forecast

import (
	"context"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/vincenttanjaya/Foretrade/api/internal/app/apptest"
	"github.com/vincenttanjaya/Foretrade/api/internal/market/markettest"
)

// Settling a forecast locks the owner's account before the forecast and its
// positions, as a stake and a paper reset do. In the opposite order the two
// wait for each other until Postgres aborts one of them.
func TestSettlementDoesNotDeadlock(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	slug := "largest-company-end-of-december-2026"
	gamma := func(t *testing.T) string {
		return gammaEvents(t, slug, func() []map[string]any {
			return []map[string]any{gammaMarket(nvdaQ, "2027-01-01T00:00:00Z", 0.84, 1.3e6)}
		})
	}
	auto := nvdaDraft
	auto.Shape, auto.Question, auto.Outcomes = "binary", "Will BTC close above $1?", yesNo
	auto.PriceRule = &PriceRule{Symbol: "BTC", Op: "above", Threshold: 1, Mode: "by_date"}
	manual := func(e *apptest.Env, id string) error {
		return (&handler{e.Deps}).resolve(ctx, e.User, id, ptr("Nvidia"))
	}
	resolver := func(e *apptest.Env, _ string) error {
		_, err := (&handler{e.Deps}).resolveDue(ctx, markettest.End.Add(time.Hour))
		return err
	}
	for _, c := range []struct {
		name   string
		draft  Draft
		settle func(*apptest.Env, string) error
		reset  bool // against a reset of the account, else against a stake
	}{
		{"a resolve and a stake", nvdaDraft, manual, false},
		{"the price-rule resolver and a stake", auto, resolver, false},
		{"a resolve and a reset", nvdaDraft, manual, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			e := apptest.New(t, Register, apptest.Options{})
			e.PolymarketBase = gamma(t)
			id := stored(t, e, e.User, c.draft, nvdaResult(), "")
			if _, err := e.DB.Exec(ctx, "update forecasts set created_at = $2 where id = $1", id, markettest.End.AddDate(0, 0, -3)); err != nil { // days the resolver has closes for
				t.Fatal(err)
			}
			stake := func() error {
				w := e.Do("POST", "/api/forecasts/"+id+"/market-position", map[string]any{"side": "yes", "stake": 100})
				if w.Code != 201 {
					t.Errorf("stake: %d %s", w.Code, w.Body)
				}
				return nil
			}
			stake()
			stake()

			// The test's own locks, on their own pool: the account, then the newest position.
			locks, err := pgxpool.NewWithConfig(ctx, e.DB.Config())
			if err != nil {
				t.Fatal(err)
			}
			defer locks.Close()
			lock := func(sql string) (tx pgx.Tx, pid int) {
				tx, err := locks.Begin(ctx)
				if err != nil {
					t.Fatal(err)
				}
				if _, err := tx.Exec(ctx, sql, e.User); err != nil {
					t.Fatal(err)
				}
				if err := tx.QueryRow(ctx, "select pg_backend_pid()").Scan(&pid); err != nil {
					t.Fatal(err)
				}
				return tx, pid
			}
			account, accountPID := lock("select 1 from accounts where user_id = $1 for update")
			defer account.Rollback(context.Background())
			newest, newestPID := lock("select 1 from market_positions where user_id = $1 order by created_at desc limit 1 for update")
			defer newest.Rollback(context.Background())
			run := func(f func() error) chan error {
				done := make(chan error, 1)
				go func() { done <- f() }()
				return done
			}
			// waiting counts the backends waiting for one of pids, directly or behind one that does.
			waiting := func(pids ...int) (n int) {
				if err := locks.QueryRow(ctx, `with recursive w(pid) as (select unnest($1::int[])
					union select a.pid from pg_stat_activity a join w on w.pid = any(pg_blocking_pids(a.pid)))
					select count(*) - cardinality($1::int[]) from w`, pids).Scan(&n); err != nil {
					t.Fatal(err)
				}
				return n
			}
			until := func(what string, ok func() bool) {
				t.Helper()
				for deadline := time.Now().Add(10 * time.Second); !ok(); time.Sleep(2 * time.Millisecond) {
					if time.Now().After(deadline) {
						t.Fatal("never happened: " + what)
					}
				}
			}

			// The stake (or reset) is first in line for the account; the settlement starts behind it.
			first := stake
			if c.reset {
				first = func() error { _, err := e.Paper.Reset(ctx, e.User); return err }
			}
			other := run(first)
			until("the other side waits for the account", func() bool { return waiting(accountPID) == 1 })
			settle := run(func() error { return c.settle(e, id) })
			until("the settlement waits", func() bool { return waiting(accountPID, newestPID) == 2 })
			if err := account.Rollback(ctx); err != nil {
				t.Fatal(err)
			}
			until("the other side is past the account", func() bool { return waiting(accountPID) == 0 })
			time.Sleep(50 * time.Millisecond) // it now waits for the settlement, or has finished
			if err := newest.Rollback(ctx); err != nil {
				t.Fatal(err)
			}
			if err := <-other; err != nil {
				t.Errorf("the other side: %v", err)
			}
			if err := <-settle; err != nil {
				t.Errorf("the settlement: %v", err)
			}
			var open int
			if err := e.DB.QueryRow(ctx, "select count(*) from market_positions where user_id = $1 and status = 'open'", e.User).Scan(&open); err != nil || open != 0 {
				t.Errorf("%d positions still open, %v", open, err)
			}
		})
	}
}
