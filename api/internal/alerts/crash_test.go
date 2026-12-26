package alerts

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/vincenttanjaya/Foretrade/api/internal/app"
	"github.com/vincenttanjaya/Foretrade/api/internal/app/apptest"
	"github.com/vincenttanjaya/Foretrade/api/internal/paper"
)

// process is another API process on the env's database: its own pool and paper
// engine. kill ends it as a crash does: its open transactions are lost and
// nothing it still tries to write reaches Postgres.
func process(t *testing.T, e *apptest.Env, name string) (d *app.Deps, kill func()) {
	t.Helper()
	cfg := e.DB.Config()
	cfg.ConnConfig.RuntimeParams["application_name"] = name
	var dead atomic.Bool
	cfg.BeforeConnect = func(context.Context, *pgx.ConnConfig) error {
		if dead.Load() {
			return errors.New("the process is dead")
		}
		return nil
	}
	cfg.PrepareConn = func(context.Context, *pgx.Conn) (bool, error) { return !dead.Load(), nil }
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	deps := *e.Deps
	deps.DB, deps.Paper = pool, paper.NewEngine(pool, e.Market)
	return &deps, func() {
		dead.Store(true)
		if _, err := e.DB.Exec(ctx, "select pg_terminate_backend(pid) from pg_stat_activity where application_name = $1", name); err != nil {
			t.Error(err)
		}
	}
}

// crashOnAccount runs check in a process that dies while its paper order
// waits for the account row, which is after a claim made in a transaction of
// its own has committed.
func crashOnAccount(t *testing.T, e *apptest.Env, check func(context.Context, *app.Deps) error) {
	t.Helper()
	tx, err := e.DB.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(ctx)
	var pid int
	if err := tx.QueryRow(ctx, `with a as (insert into accounts (user_id) values ($1) on conflict (user_id) do update set cash = accounts.cash returning 1)
		select pg_backend_pid() from a`, e.User).Scan(&pid); err != nil {
		t.Fatal(err)
	}
	d, kill := process(t, e, "crash "+e.User)
	done := make(chan struct{})
	go func() { check(ctx, d); close(done) }()
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(5 * time.Millisecond) {
		var waiting bool
		if err := e.DB.QueryRow(ctx, "select exists(select 1 from pg_stat_activity where $1 = any(pg_blocking_pids(pid)))", pid).Scan(&waiting); err != nil {
			t.Fatal(err)
		}
		if waiting {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the order never reached the account lock")
		}
	}
	kill()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("the dead process is still running")
	}
}

// failWrites makes every write matching the trigger clause (and a condition on
// its row, when given) fail until the returned func runs: the crash between a
// fill and its bookkeeping.
func failWrites(t *testing.T, e *apptest.Env, clause string, when ...string) (restore func()) {
	t.Helper()
	if _, err := e.DB.Exec(ctx, `create function crash_now() returns trigger language plpgsql as $$ begin raise exception 'crash'; end $$;
		create trigger crash_now before `+clause+` for each row `+strings.Join(when, "")+` execute function crash_now()`); err != nil {
		t.Fatal(err)
	}
	return func() {
		if _, err := e.DB.Exec(ctx, "drop function crash_now() cascade"); err != nil {
			t.Fatal(err)
		}
	}
}

func tradeIDs(t *testing.T, e *apptest.Env) []string {
	t.Helper()
	rows, _ := e.DB.Query(ctx, "select id::text from trades where user_id = $1", e.User)
	ids, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		t.Fatal(err)
	}
	return ids
}

// A limit order survives a crash at either boundary: the next process fills
// it once and records the trade. It is never left fired without its trade.
func TestFiredOrderSurvivesACrash(t *testing.T) {
	const order = `{"symbol":"SOL","op":"below","price":190,"action":"buy","notional":1000}`
	restart := func(t *testing.T, e *apptest.Env, id string) {
		t.Helper()
		if a := load(t, e, id); a.Status != "active" || a.TradeID != nil || len(tradeIDs(t, e)) != 0 {
			t.Fatalf("after the crash: status %s, trade %s, %d trades", a.Status, deref(a.TradeID), len(tradeIDs(t, e)))
		}
		for range 2 {
			if err := Check(ctx, e.Deps); err != nil {
				t.Fatal(err)
			}
		}
		a, trades := load(t, e, id), tradeIDs(t, e)
		if a.Status != "fired" || a.TradeID == nil || len(trades) != 1 || trades[0] != *a.TradeID {
			t.Fatalf("after the restart: %+v, trades %v", a, trades)
		}
	}
	t.Run("before the fill", func(t *testing.T) {
		e := apptest.New(t, Register, apptest.Options{})
		a := create(t, e, order)
		price(e, "SOLUSDT", 189)
		crashOnAccount(t, e, Check)
		restart(t, e, a.ID)
	})
	t.Run("between the fill and its record", func(t *testing.T) {
		e := apptest.New(t, Register, apptest.Options{})
		a := create(t, e, order)
		price(e, "SOLUSDT", 189)
		restore := failWrites(t, e, "update of trade_id on alerts")
		if err := checkPrices(ctx, e.Deps); err != nil {
			t.Fatal(err)
		}
		restore()
		restart(t, e, a.ID)
	})
}

// Two API processes checking at once fill every triggered order exactly once.
func TestTwoProcessesFillEachOrderOnce(t *testing.T) {
	e := apptest.New(t, Register, apptest.Options{})
	want := map[string]string{}
	for i := range 6 {
		a := create(t, e, fmt.Sprintf(`{"symbol":"SOL","op":"below","price":%d,"action":"buy","notional":100}`, 190-i))
		want[a.ID] = ""
	}
	price(e, "SOLUSDT", 180)
	one, _ := process(t, e, "one "+e.User)
	two, _ := process(t, e, "two "+e.User)
	var wg sync.WaitGroup
	for _, d := range []*app.Deps{one, two, one, two} {
		wg.Go(func() {
			if err := Check(ctx, d); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	if n := len(tradeIDs(t, e)); n != len(want) {
		t.Fatalf("%d trades for %d alerts", n, len(want))
	}
	for id := range want {
		var fills int
		if err := e.DB.QueryRow(ctx, "select count(*) from trades t join alerts a on a.id = t.ref_id and a.trade_id = t.id where a.id = $1 and a.status = 'fired'", id).Scan(&fills); err != nil || fills != 1 {
			t.Fatalf("alert %s: %d recorded fills, %v", id, fills, err)
		}
	}
}

// A recurring buy survives a crash the same way: its slot is neither lost nor
// bought twice, and the run is logged with its trade.
func TestScheduledOrderSurvivesACrash(t *testing.T) {
	setup := func(t *testing.T) (*apptest.Env, string) {
		e := apptest.New(t, Register, apptest.Options{})
		a := create(t, e, `{"symbol":"BTC","trigger":"schedule","every":"day","at":"08:00","action":"buy","notional":100}`)
		if _, err := e.DB.Exec(ctx, "update alerts set next_run_at = now() - interval '1 minute' where id = $1", a.ID); err != nil {
			t.Fatal(err)
		}
		return e, a.ID
	}
	restart := func(t *testing.T, e *apptest.Env, id string) {
		t.Helper()
		if n := len(tradeIDs(t, e)); n != 0 {
			t.Fatalf("%d trades survived the crash without their run", n)
		}
		for range 2 {
			if err := Check(ctx, e.Deps); err != nil {
				t.Fatal(err)
			}
		}
		var runs, filled int
		if err := e.DB.QueryRow(ctx, "select count(*), count(t.id) filter (where r.status = 'ok') from alert_runs r left join trades t on t.id = r.trade_id where r.alert_id = $1", id).
			Scan(&runs, &filled); err != nil {
			t.Fatal(err)
		}
		if trades := tradeIDs(t, e); runs != 1 || filled != 1 || len(trades) != 1 {
			t.Fatalf("after the restart: %d runs, %d filled, %d trades", runs, filled, len(trades))
		}
		if a := load(t, e, id); a.Status != "active" || !a.NextRunAt.Equal(nextRun("day", 8*60, 0, time.Now())) {
			t.Fatalf("after the restart: %+v next %v", a, a.NextRunAt)
		}
	}
	t.Run("before the fill", func(t *testing.T) {
		e, id := setup(t)
		crashOnAccount(t, e, runSchedules)
		restart(t, e, id)
	})
	t.Run("between the fill and its run", func(t *testing.T) {
		e, id := setup(t)
		restore := failWrites(t, e, "insert on alert_runs")
		if err := runSchedules(ctx, e.Deps); err != nil {
			t.Fatal(err)
		}
		restore()
		restart(t, e, id)
	})
}

// Postgres decides that a slot is due, this process when the next one is: with
// its clock a moment behind the database's, the same slot must not come due again.
func TestScheduleRunsASlotOnceWithALaggingClock(t *testing.T) {
	e := apptest.New(t, Register, apptest.Options{})
	slot := time.Now().UTC().Truncate(time.Minute)
	a := create(t, e, `{"symbol":"BTC","trigger":"schedule","every":"day","at":"`+slot.Format("15:04")+`","action":"buy","notional":100}`)
	if _, err := e.DB.Exec(ctx, "update alerts set next_run_at = $2 where id = $1", a.ID, slot); err != nil {
		t.Fatal(err)
	}
	clock = func() time.Time { return slot.Add(-time.Millisecond) }
	defer func() { clock = time.Now }()
	for range 2 {
		if err := runSchedules(ctx, e.Deps); err != nil {
			t.Fatal(err)
		}
	}
	if n, next := len(tradeIDs(t, e)), load(t, e, a.ID).NextRunAt; n != 1 || !next.Equal(slot.AddDate(0, 0, 1)) {
		t.Fatalf("%d buys for one slot, next run %v, want one and %v", n, next, slot.AddDate(0, 0, 1))
	}
}
