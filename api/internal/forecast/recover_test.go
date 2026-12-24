package forecast

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/vincenttanjaya/Foretrade/api/internal/app"
	"github.com/vincenttanjaya/Foretrade/api/internal/market/markettest"
	"github.com/vincenttanjaya/Foretrade/api/internal/store/storetest"
	"github.com/vincenttanjaya/Foretrade/api/internal/usage"
)

// A run the process never finished is a failed run: the sweep gives its whole
// charge back to the UTC day it was spent on, once, whoever fails it first.
func TestRecoverRefundsAnOrphanedRun(t *testing.T) {
	pool := storetest.Pool(t)
	ctx := context.Background()
	d := &app.Deps{DB: pool, Usage: usage.NewMeter(pool, 50), Market: testMarketClient(markettest.New(t).URL)}
	h := &handler{d}
	alice := storetest.User(t, pool)
	draft := Draft{Shape: "binary", Question: "Will the event happen by the end of 2029?", Outcomes: []string{"Yes", "No"},
		ResolutionCriteria: "c", ResolutionDate: "2030-01-01", Category: "macro"}

	started := time.Now().UTC().AddDate(0, 0, -1) // it ran just before a UTC midnight, the process came back after it
	day := started.Truncate(24 * time.Hour)
	credits := func(on time.Time) (n int) {
		t.Helper()
		if err := pool.QueryRow(ctx, `select coalesce((select credits from ai_usage where user_id = $1 and day = $2), 0)`, alice, on).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	spend := func(on time.Time, n int) {
		t.Helper()
		if _, err := pool.Exec(ctx, `insert into ai_usage (user_id, day, credits) values ($1, $2, $3)
			on conflict (user_id, day) do update set credits = excluded.credits`, alice, on, n); err != nil {
			t.Fatal(err)
		}
	}
	mats := []Material{{ID: "D1", Status: "read", ReusedFrom: "x"}, {ID: "D2", Status: "pending"}, {ID: "D3", Status: "pending"}}
	run, err := h.insert(ctx, alice, draft, nil, mats) // 5 + 2 new files; the kept one was free
	if err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `update forecasts set created_at = $2 where id = $1`, run.ID, started); err != nil {
		t.Fatal(err)
	}
	spend(day, 9)
	spend(day.AddDate(0, 0, 1), 3) // today's spending is not the lost run's

	Recover(ctx, d)
	if got, err := h.get(ctx, alice, run.ID); err != nil || got.Status != "failed" {
		t.Fatalf("orphan: %+v, %v", got, err)
	}
	if got := credits(day); got != 2 {
		t.Errorf("credits on the run's day = %d, want 2 (9 less the 7 the lost run cost)", got)
	}
	if got := credits(day.AddDate(0, 0, 1)); got != 3 {
		t.Errorf("today's credits = %d, want 3", got)
	}

	// The next sweep, and a worker that wakes up late (a suspended machine), refund nothing more.
	Recover(ctx, d)
	h.finish(ctx, run.ID, alice, Result{}, errors.New("late"), nil)
	if got := credits(day); got != 2 {
		t.Errorf("credits on the run's day after a late failure = %d, want 2", got)
	}
	if got := credits(day.AddDate(0, 0, 1)); got != 3 {
		t.Errorf("today's credits after a late failure = %d, want 3", got)
	}
}
