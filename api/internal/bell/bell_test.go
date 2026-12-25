package bell_test

import (
	"context"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/vincenttanjaya/Foretrade/api/internal/bell"
	"github.com/vincenttanjaya/Foretrade/api/internal/store/storetest"
)

// Post keeps an item once per user, kind and key, with the kind's defaults
// unless told otherwise; it refuses what the bell can't show.
func TestPost(t *testing.T) {
	ctx, db := context.Background(), storetest.Schema(t)
	ann, bob := storetest.User(t, db), storetest.User(t, db)
	it := bell.Item{UserID: ann, Kind: "earnings_tomorrow", Key: "NVDA:2026-Q4", Title: "  NVDA reports\ntomorrow ", Body: "After the close",
		Symbol: "NVDA", Link: "/trade/NVDA", Topic: bell.Positions, Urgency: bell.Urgent}
	for i, want := range []bool{true, false} {
		if ok, err := bell.Post(ctx, db, it); err != nil || ok != want {
			t.Fatalf("post %d: %v %v", i, ok, err)
		}
	}
	other := it
	other.UserID = bob
	if ok, err := bell.Post(ctx, db, other); err != nil || !ok {
		t.Fatalf("another user's: %v %v", ok, err)
	}
	for range 2 { // no key: every post counts
		if ok, err := bell.Post(ctx, db, bell.Item{UserID: ann, Kind: "note", Title: strings.Repeat("流", 300), Link: "/"}); err != nil || !ok {
			t.Fatalf("no key: %v %v", ok, err)
		}
	}
	// In a transaction that fails, the item goes with it.
	tx, err := db.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if ok, err := bell.Post(ctx, tx, bell.Item{UserID: ann, Kind: "note", Title: "never", Link: "/"}); err != nil || !ok {
		t.Fatal(ok, err)
	}
	tx.Rollback(ctx)

	list, err := bell.List(ctx, db, ann)
	if err != nil || len(list) != 3 {
		t.Fatalf("%d items, %v", len(list), err)
	}
	if n := list[0]; n.Urgency != bell.Normal || n.Topic != "" || n.Symbol != nil || len([]rune(n.Title)) != 140 {
		t.Errorf("defaults %+v", n)
	}
	if n := list[2]; n.Title != "NVDA reports tomorrow" || n.Urgency != bell.Urgent || n.Topic != bell.Positions || *n.Symbol != "NVDA" || n.At.IsZero() {
		t.Errorf("posted %+v", n)
	}

	for name, bad := range map[string]bell.Item{
		"kind":    {Kind: "Earnings!", Title: "x", Link: "/"},
		"title":   {Kind: "note", Title: " ", Link: "/"},
		"link":    {Kind: "note", Title: "x", Link: "https://evil.example"},
		"host":    {Kind: "note", Title: "x", Link: "//evil.example"},
		"urgency": {Kind: "note", Title: "x", Link: "/", Urgency: "now"},
		"topic":   {Kind: "note", Title: "x", Link: "/", Topic: bell.Everything},
	} {
		bad.UserID = ann
		if ok, err := bell.Post(ctx, db, bad); err == nil || ok {
			t.Errorf("%s accepted", name)
		}
	}
	if _, err := db.Exec(ctx, "update bell_items set at = now() - interval '91 days' where kind = 'earnings_tomorrow'"); err != nil {
		t.Fatal(err)
	}
	if err := bell.Prune(ctx, db); err != nil {
		t.Fatal(err)
	}
	rows, _ := db.Query(ctx, "select kind from bell_items")
	if left, err := pgx.CollectRows(rows, pgx.RowTo[string]); err != nil || len(left) != 2 {
		t.Fatalf("after pruning %v %v", left, err)
	}
}

func TestDefaults(t *testing.T) {
	for kind, want := range map[string][2]string{"liquidation": {bell.Positions, bell.Urgent}, "stop_loss": {bell.Positions, bell.Urgent},
		"take_profit": {bell.Positions, bell.Normal}, "alert": {bell.Alerts, bell.Normal}, "strategy_signal": {bell.Signals, bell.Normal},
		"workflow": {bell.Reviews, bell.Low}, "never_heard_of": {"", bell.Normal}} {
		if topic, urgency := bell.Defaults(kind); topic != want[0] || urgency != want[1] {
			t.Errorf("%s: %s %s", kind, topic, urgency)
		}
	}
	if !bell.Paper("liquidation") || bell.Paper("alert") || bell.Paper("never_heard_of") {
		t.Error("paper kinds")
	}
}
