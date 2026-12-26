package live

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

// due makes every account due now.
func (e *env) due(t testing.TB) {
	t.Helper()
	e.exec(t, "update live_accounts set next_sync_at = now() - interval '1 second' where next_sync_at is not null")
}

func (e *env) sweep(t testing.TB) int {
	t.Helper()
	n, err := e.pass(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	return n
}

func (e *env) only(t testing.TB) Account {
	t.Helper()
	snap, err := e.Snapshot(t.Context(), e.User)
	if err != nil || len(snap.Accounts) != 1 {
		t.Fatalf("snapshot %+v %v", snap, err)
	}
	return snap.Accounts[0]
}

// next is how long until the only account is read again.
func (e *env) next(t testing.TB) time.Duration {
	t.Helper()
	var s float64
	if err := e.Deps.DB.QueryRow(t.Context(), "select extract(epoch from next_sync_at - now())::float8 from live_accounts").Scan(&s); err != nil {
		t.Fatal(err)
	}
	return time.Duration(s * float64(time.Second))
}

func TestHistoryIsReadInPagesAndOnce(t *testing.T) {
	e := newEnv(t)
	now := e.v.now
	e.v.accounts[wallet] = map[string]any{"overview": overviewOf("1000", "0.1"), "positions": []any{positionOf("SAMSUNGUSDT", "Long", "1", "100", "100", "80")}}
	var fills, funding []map[string]any
	for i := range 440 { // over 88 days, in three windows
		at := now.Add(-88*24*time.Hour + time.Duration(i)*280*time.Minute)
		f := fillOf(fmt.Sprintf("f%04d", i), at, "SAMSUNGUSDT", "Buy", "1", "100")
		if i == 5 {
			f["cmdSource"], f["side"], f["execPnl"], f["tradeScope"] = "Liquidation", "Sell", "-12.5", "Maker"
			f["feeDetail"] = []map[string]string{{"feeToken": "USDT", "fee": "-0.01"}}
		}
		fills = append(fills, f)
		funding = append(funding, map[string]any{"symbol": "SAMSUNGUSDT", "positionSide": "Long", "marginMode": "Cross", "createdAt": ms(at), "holdQty": "1", "fundingFee": "-0.02", "fundingRate": "0.0002"})
	}
	e.v.fills[wallet], e.v.funding[wallet] = fills, funding
	a := e.follow(t, wallet)
	if a.History.Complete || e.v.count("trade/fills") != 0 {
		t.Fatalf("adding an account does not wait for its past: %+v", a.History)
	}
	passes := 0
	for ; !e.only(t).History.Complete; passes++ {
		if passes > 10 {
			t.Fatalf("not complete: %+v", e.only(t).History)
		}
		before := e.v.count("trade/fills") + e.v.count("history/funding-rate")
		e.due(t)
		e.sweep(t)
		if n := e.v.count("trade/fills") + e.v.count("history/funding-rate") - before; n > historyPages {
			t.Fatalf("%d pages at once", n)
		}
	}
	if passes < 2 {
		t.Errorf("complete after %d passes: nothing was paged", passes)
	}
	got, err := e.Fills(t.Context(), e.User, time.Time{})
	if err != nil || len(got) != 440 {
		t.Fatalf("%d fills %v", len(got), err)
	}
	if f := got[5]; f.Symbol != "SMSN" || f.VenueSymbol != "SAMSUNGUSDT" || f.Cause != "liquidation" || f.Side != "sell" || *f.RealizedPnl != -12.5 || !*f.Maker || f.Fee != -0.01 || f.FeeAsset != "USDT" || f.OrderID != "9f0005" {
		t.Errorf("fill %+v", f)
	}
	if !slices.IsSortedFunc(got, func(a, b Fill) int { return a.At.Compare(b.At) }) {
		t.Error("not oldest first")
	}
	paid, err := e.Funding(t.Context(), e.User, now.Add(-24*time.Hour-time.Minute))
	if err != nil || len(paid) != 0 && math.Abs(paid[0].Amount+0.02) > 1e-9 {
		t.Fatalf("funding %+v %v", paid, err)
	}
	all, err := e.Funding(t.Context(), e.User, time.Time{})
	if err != nil || len(all) != 440 || all[0].Symbol != "SMSN" || all[0].Rate != 0.0002 {
		t.Fatalf("%d payments %v", len(all), err)
	}

	// Nothing changed: the next read asks for the state alone. A new trade changes the position, so its fill is fetched.
	e.due(t)
	e.sweep(t)
	pages := e.v.count("trade/fills")
	e.due(t)
	e.sweep(t)
	if n := e.v.count("trade/fills"); n != pages {
		t.Errorf("%d pages of fills read for nothing", n-pages)
	}
	e.v.set(func() {
		e.v.now = now.Add(time.Minute)
		e.v.accounts[wallet]["positions"] = []any{positionOf("SAMSUNGUSDT", "Long", "2", "100", "100", "80")}
		e.v.fills[wallet] = append(e.v.fills[wallet], fillOf("new", now.Add(50*time.Second), "SAMSUNGUSDT", "Buy", "1", "100"))
	})
	e.due(t)
	e.sweep(t)
	if a := e.only(t); a.History.Fills != 441 || e.v.count("trade/fills") != pages+1 {
		t.Errorf("%d fills after a trade, %d pages", a.History.Fills, e.v.count("trade/fills")-pages)
	}
}

func TestFailureKeepsTheLastState(t *testing.T) {
	e := newEnv(t)
	logs := quietLog(t)
	e.v.accounts[wallet] = map[string]any{"overview": overviewOf("1000", "0.1"), "positions": []any{positionOf("NVDAUSDT", "Long", "1", "100", "100", "80")}}
	first := e.follow(t, wallet)
	e.v.set(func() {
		e.v.fail = func(_, path string) int {
			if path == "positions" {
				return http.StatusBadGateway
			}
			return 0
		}
	})
	var waits []time.Duration
	for range 6 {
		e.due(t)
		e.sweep(t)
		waits = append(waits, e.next(t).Round(time.Second))
	}
	a := e.only(t)
	if a.Problem != "unreachable" || len(a.Positions) != 1 || !a.SyncedAt.Equal(*first.SyncedAt) {
		t.Fatalf("after failures: %+v", a)
	}
	for i, w := range waits {
		if want := min(watchedEvery<<i, 5*time.Minute); w > want || w < want-2*time.Second {
			t.Errorf("wait %d is %v, want %v", i, w, want)
		}
	}
	// Looking at the page does not hurry a venue that fails.
	e.exec(t, "update live_accounts set seen_at = null, synced_at = now() - interval '1 hour'")
	e.Do("GET", "/api/live", nil)
	if w := e.next(t); w < 4*time.Minute {
		t.Errorf("the page made it ask again in %v", w)
	}
	e.v.set(func() { e.v.fail = nil })
	e.due(t)
	e.sweep(t)
	if a := e.only(t); a.Problem != "" || a.SyncedAt.Equal(*first.SyncedAt) {
		t.Errorf("recovered: %+v", a)
	}
	// An account that disappears keeps what was read, and says so.
	e.v.set(func() { delete(e.v.accounts, wallet) })
	e.due(t)
	e.sweep(t)
	if a := e.only(t); a.Problem != "no_account" || len(a.Positions) != 1 {
		t.Errorf("gone: %+v", a)
	}
	if strings.Contains(strings.ToLower(logs.String()), wallet[2:]) {
		t.Error("the log names the wallet")
	}
}

func TestMalformedAnswerIsAFailure(t *testing.T) {
	for name, account := range map[string]map[string]any{
		"no equity":       {"overview": map[string]any{}},
		"text equity":     {"overview": overviewOf("lots", "0")},
		"infinite equity": {"overview": overviewOf("Inf", "0")},
		"no side":         {"overview": overviewOf("1", "0"), "positions": []any{positionOf("NVDAUSDT", "", "1", "100", "100", "80")}},
		"no price":        {"overview": overviewOf("1", "0"), "positions": []any{positionOf("NVDAUSDT", "Long", "1", "100", "", "80")}},
		"NaN size":        {"overview": overviewOf("1", "0"), "positions": []any{positionOf("NVDAUSDT", "Long", "NaN", "100", "100", "80")}},
		"an object":       {"overview": overviewOf("1", "0"), "positions": map[string]any{"a": 1}},
	} {
		t.Run(name, func(t *testing.T) {
			e := newEnv(t)
			quietLog(t)
			e.v.accounts[wallet] = map[string]any{"overview": overviewOf("1000", "0")}
			e.follow(t, wallet)
			e.v.set(func() { e.v.accounts[wallet] = account })
			e.due(t)
			e.sweep(t)
			if a := e.only(t); a.Problem != "unreachable" || a.Equity == nil || *a.Equity != 1000 {
				t.Errorf("believed it: %+v", a)
			}
		})
	}
}

func TestRateLimitPausesEveryAccount(t *testing.T) {
	e := newEnv(t)
	quietLog(t)
	for _, w := range []string{wallet, wallet2} {
		e.v.accounts[w] = map[string]any{"overview": overviewOf("1000", "0")}
		e.follow(t, w)
	}
	e.v.set(func() { e.v.fail = func(string, string) int { return http.StatusTooManyRequests } })
	e.due(t)
	e.sweep(t)
	before := len(e.v.requests)
	e.v.set(func() { e.v.fail = nil })
	e.due(t)
	e.sweep(t)
	if n := len(e.v.requests) - before; n != 0 {
		t.Errorf("%d requests right after being told to stop", n)
	}
	// Not asking is not the venue's failure.
	snap, err := e.Snapshot(t.Context(), e.User)
	if err != nil {
		t.Fatal(err)
	}
	var failures int
	if err := e.Deps.DB.QueryRow(t.Context(), "select max(failures) from live_accounts").Scan(&failures); err != nil || failures > 1 || len(snap.Accounts) != 2 {
		t.Errorf("failures %d %v", failures, err)
	}
}

func TestOneServerReadsAnAccount(t *testing.T) {
	e := newEnv(t)
	e.v.accounts[wallet] = map[string]any{"overview": overviewOf("1000", "0")}
	e.follow(t, wallet)
	e.due(t)
	var wg sync.WaitGroup
	claimed := make([]int, 8)
	for i := range claimed {
		wg.Go(func() {
			rows, err := e.claim(t.Context(), "", syncBatch)
			if err != nil {
				t.Error(err)
			}
			claimed[i] = len(rows)
		})
	}
	wg.Wait()
	n := 0
	for _, c := range claimed {
		n += c
	}
	if n != 1 {
		t.Fatalf("claimed %d times", n)
	}
	// A server that died keeps nobody waiting for ever.
	e.exec(t, "update live_accounts set claimed_until = now() - interval '1 second'")
	if e.sweep(t) != 1 {
		t.Error("a lapsed claim is not taken over")
	}
	e.due(t)
	e.exec(t, "update users set disabled_at = now()")
	if e.sweep(t) != 0 {
		t.Error("a disabled user's account is read")
	}
}

func TestRemovedWhileReading(t *testing.T) {
	e := newEnv(t)
	logs := quietLog(t)
	e.v.accounts[wallet] = map[string]any{"overview": overviewOf("1000", "0"), "positions": []any{positionOf("NVDAUSDT", "Long", "1", "100", "100", "80")}}
	e.v.fills[wallet] = []map[string]any{fillOf("1", e.v.now.Add(-time.Hour), "NVDAUSDT", "Buy", "1", "100")}
	id := e.follow(t, wallet).ID
	e.v.set(func() {
		e.v.fail = func(_, path string) int {
			if path == "trade/fills" {
				e.exec(t, "delete from live_accounts where id = $1", id)
			}
			return 0
		}
	})
	e.due(t)
	e.sweep(t)
	fills, err := e.Fills(t.Context(), e.User, time.Time{})
	if err != nil || len(fills) != 0 || strings.Contains(logs.String(), "not read") {
		t.Errorf("%d fills %v\n%s", len(fills), err, logs)
	}
}

func TestCadence(t *testing.T) {
	e := newEnv(t)
	flat := map[string]any{"overview": overviewOf("1000", "0")}
	e.v.accounts[wallet] = flat
	e.follow(t, wallet)
	open := map[string]any{"overview": overviewOf("1000", "0"), "positions": []any{positionOf("NVDAUSDT", "Long", "1", "100", "100", "80")}}
	e.due(t)
	e.sweep(t) // its past
	for _, c := range []struct {
		name    string
		seen    string
		account map[string]any
		want    time.Duration
	}{
		{"looking", "0 seconds", flat, watchedEvery},
		{"here lately", "5 minutes", flat, activeEvery},
		{"away and flat", "1 day", flat, idleEvery},
		{"away with a position", "1 day", open, activeEvery},
	} {
		e.v.set(func() { e.v.accounts[wallet] = c.account })
		e.exec(t, "update live_accounts set seen_at = now() - $1::interval", c.seen)
		e.due(t)
		e.sweep(t)
		if got := e.next(t); got > c.want || got < c.want-2*time.Second {
			t.Errorf("%s: read again in %v, want %v", c.name, got, c.want)
		}
	}
	// Opening the page after a while brings the next read forward.
	e.v.set(func() { e.v.accounts[wallet] = flat })
	e.exec(t, "update live_accounts set seen_at = now() - interval '1 day', synced_at = now() - interval '10 minutes', next_sync_at = now() + interval '5 minutes'")
	var snap Snapshot
	if err := json.Unmarshal(e.Do("GET", "/api/live", nil).Body.Bytes(), &snap); err != nil {
		t.Fatal(err)
	}
	if e.next(t) > 0 || e.sweep(t) != 1 {
		t.Error("the page did not bring the read forward")
	}
}

// A shutdown, or the time limit, in the middle of the past keeps what was read and gives the account back.
func TestInterruptedReadKeepsItsProgress(t *testing.T) {
	e := newEnv(t)
	e.v.accounts[wallet] = map[string]any{"overview": overviewOf("1000", "0")}
	e.follow(t, wallet)
	rows, err := e.claim(t.Context(), "", 1)
	if err != nil || len(rows) != 0 {
		t.Fatalf("read twice at once: %d %v", len(rows), err)
	}
	e.due(t)
	if rows, err = e.claim(t.Context(), "", 1); err != nil || len(rows) != 1 {
		t.Fatalf("claimed %d %v", len(rows), err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	e.v.set(func() {
		e.v.fail = func(_, path string) int {
			if path == "history/funding-rate" {
				cancel()
			}
			return 0
		}
	})
	e.sync(ctx, rows[0], true)
	var free bool
	var read time.Time
	if err := e.Deps.DB.QueryRow(t.Context(), "select claimed_until is null, (history->'fills'->>'to')::timestamptz from live_accounts").Scan(&free, &read); err != nil || !free || !read.Equal(e.v.now) {
		t.Errorf("free %v, fills read to %v, want %v: %v", free, read, e.v.now, err)
	}
}

// The position of a new trade is stored before its fill is read: until the fill
// is there the past is not whole, and a read that failed is tried at once
// again, not only when the next one is due.
func TestThePastIsNotWholeWhileAReadIsPending(t *testing.T) {
	e := newEnv(t)
	now := e.v.now
	e.v.accounts[wallet] = map[string]any{"overview": overviewOf("1000", "0")}
	e.follow(t, wallet)
	e.due(t)
	e.sweep(t)
	if !e.only(t).History.Complete {
		t.Fatalf("%+v", e.only(t).History)
	}

	var during []bool
	refuse := func(kind string) func() {
		return func() {
			e.v.fail = func(_, path string) int {
				if path != kind {
					return 0
				}
				during = append(during, e.only(t).History.Complete)
				return http.StatusInternalServerError
			}
		}
	}
	e.v.set(refuse("trade/fills"))
	e.v.set(func() {
		e.v.now = now.Add(time.Minute)
		e.v.accounts[wallet]["positions"] = []any{positionOf("NVDAUSDT", "Long", "2", "100", "100", "80")}
		e.v.fills[wallet] = []map[string]any{fillOf("new", now.Add(50*time.Second), "NVDAUSDT", "Buy", "2", "100")}
	})
	e.due(t)
	e.sweep(t)
	if a := e.only(t); len(a.Positions) != 1 || a.History.Fills != 0 || a.History.Complete || !slices.Equal(during, []bool{false}) {
		t.Errorf("a position whose fill was refused: complete %v, while it was asked for %v", a.History.Complete, during)
	}
	e.v.set(func() { e.v.fail, e.v.now = nil, now.Add(2*time.Minute) })
	e.due(t)
	e.sweep(t)
	if a := e.only(t); a.History.Fills != 1 || !a.History.Complete {
		t.Errorf("after the next read: %+v", a.History)
	}

	// An hour later its funding is due, and refused.
	e.v.set(refuse("history/funding-rate"))
	e.v.set(func() { e.v.now = now.Add(70 * time.Minute) })
	e.due(t)
	e.sweep(t)
	if e.only(t).History.Complete {
		t.Error("complete without the funding that was refused")
	}
}

// What was changed and not read yet outlives a server that stops between the two writes.
func TestAStoredPositionRemembersItsFills(t *testing.T) {
	e := newEnv(t)
	now := e.v.now
	e.v.accounts[wallet] = map[string]any{"overview": overviewOf("1000", "0")}
	e.follow(t, wallet)
	e.due(t)
	e.sweep(t)
	e.v.set(func() {
		e.v.now = now.Add(time.Minute)
		e.v.accounts[wallet]["positions"] = []any{positionOf("NVDAUSDT", "Long", "2", "100", "100", "80")}
		e.v.fills[wallet] = []map[string]any{fillOf("new", now.Add(50*time.Second), "NVDAUSDT", "Buy", "2", "100")}
	})
	e.due(t)
	rows, err := e.claim(t.Context(), "", 1)
	if err != nil || len(rows) != 1 {
		t.Fatalf("claimed %d %v", len(rows), err)
	}
	if err := e.sync(t.Context(), rows[0], false); err != nil { // the state alone
		t.Fatal(err)
	}
	if e.only(t).History.Complete {
		t.Error("complete without the new position's fill")
	}
	e.due(t)
	e.sweep(t)
	if a := e.only(t); a.History.Fills != 1 || !a.History.Complete {
		t.Errorf("%+v", a.History)
	}
}

func TestHistoryLimit(t *testing.T) {
	e := newEnv(t)
	e.v.accounts[wallet] = map[string]any{"overview": overviewOf("1000", "0")}
	id := e.follow(t, wallet).ID
	e.exec(t, `insert into live_fills (account_id, user_id, ext_id, symbol, venue_symbol, side, qty, price, at)
		select $1, $2, 'x' || n, 'NVDA', 'NVDAUSDT', 'buy', 1, 1, now() - interval '1 day' from generate_series(1, $3) n`, id, e.User, maxFills)
	e.due(t)
	e.sweep(t)
	if a := e.only(t); !a.History.Limited || a.History.Complete || e.v.count("trade/fills") != 0 || e.v.count("history/funding-rate") == 0 {
		t.Errorf("%+v", a.History)
	}
}

func TestRunStops(t *testing.T) {
	e := newEnv(t)
	e.v.accounts[wallet] = map[string]any{"overview": overviewOf("1000", "0")}
	e.follow(t, wallet)
	e.due(t)
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() { e.Run(ctx); close(done) }()
	deadline := time.Now().Add(10 * time.Second)
	for e.v.count("trade/fills") == 0 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	cancel()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("still running")
	}
	if e.v.count("trade/fills") == 0 {
		t.Error("never read")
	}
}
