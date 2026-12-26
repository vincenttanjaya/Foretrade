package strategy

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/vincenttanjaya/Foretrade/api/internal/app/apptest"
	"github.com/vincenttanjaya/Foretrade/api/internal/market"
	"github.com/vincenttanjaya/Foretrade/api/internal/store/storetest"
)

// A followed strategy's change of side is recorded once, on a new bar only;
// an outage or a quiet market changes nothing and looks again later.
func TestWatchRecordsEachFlipOnce(t *testing.T) {
	e := apptest.New(t, Register, apptest.Options{})
	ctx := context.Background()
	id := saved(t, e, e.User, "Trend", 12, 1.2, 400)
	path := "/api/strategies/" + id
	watching := func() bool { return apptest.JSON[got](t, e.Do("GET", path, nil)).Strategy.Watching }
	flips := func() []Flip {
		t.Helper()
		l, err := Flips(ctx, e.DB, e.User)
		if err != nil {
			t.Fatal(err)
		}
		return l
	}
	check := func(at time.Time) {
		t.Helper()
		if err := checkWatches(ctx, e.Deps, at); err != nil {
			t.Fatal(err)
		}
	}

	if watching() {
		t.Fatal("followed before asking")
	}
	w := e.Do("PUT", path+"/watch", nil)
	res := apptest.JSON[struct {
		Watching bool
		Signal   Signal
	}](t, w)
	if w.Code != 200 || !res.Watching || res.Signal.Side == "" || !watching() {
		t.Fatalf("watch: %d %s", w.Code, w.Body)
	}
	now := time.Now()
	check(now.Add(48 * time.Hour)) // due, but the feed has no later bar
	if l := flips(); len(l) != 0 {
		t.Fatalf("no new bar: %+v", l)
	}

	// As if it was last read some bars ago, on another side.
	was := map[string]string{"long": "short", "short": "flat", "flat": "long"}[res.Signal.Side]
	if res.Signal.Since == nil {
		t.Fatal("the saved strategy never traded")
	}
	age := func() {
		t.Helper()
		if _, err := e.DB.Exec(ctx, "update strategy_watches set side = $1, as_of = $3, check_at = $2", was, now, res.Signal.Since.Add(-time.Hour)); err != nil {
			t.Fatal(err)
		}
	}
	age()
	e.Market = testMarketClient(e.Binance.URL) // no cached candles
	e.Binance.Down("", true)
	check(now)
	e.Binance.Down("", false)
	if l := flips(); len(l) != 0 {
		t.Fatalf("during an outage: %+v", l)
	}
	check(now.Add(watchAgain + time.Second))
	check(now.Add(watchAgain + 2*time.Second))
	l := flips()
	if len(l) != 1 || l[0].Was != was || l[0].Side != res.Signal.Side || l[0].Strategy != id || l[0].Name != "Trend" || l[0].Symbol != "BTC" ||
		l[0].Interval != "4h" || !(l[0].Price > 0) {
		t.Fatalf("flips: %+v, signal %+v, was %s", l, res.Signal, was)
	}

	// Not for a disabled account.
	age()
	e.DB.Exec(ctx, "update users set disabled_at = now() where id = $1", e.User)
	check(now.Add(time.Hour))
	e.DB.Exec(ctx, "update users set disabled_at = null where id = $1", e.User)
	if l := flips(); len(l) != 1 {
		t.Fatalf("disabled account: %+v", l)
	}

	for range 2 {
		if w := e.Do("DELETE", path+"/watch", nil); w.Code != 204 {
			t.Fatalf("unwatch: %d %s", w.Code, w.Body)
		}
	}
	if watching() {
		t.Fatal("still followed")
	}
}

// A position held longer than the bars the backtest reads is not reported
// closed when its entry drops out of them, only when a rule closes it.
func TestWatchKeepsAPositionOlderThanItsBars(t *testing.T) {
	const window = 10
	s := Spec{Symbol: "BTC", Interval: "1h", Bars: 200, PositionPct: 100,
		LongEntry: all(when(price, "crosses_above", ind("sma", 5))), LongExit: all(when(price, "<", k(100)))}
	var c []market.Candle
	for i := range 60 {
		px := 100 + float64(i) // up from bar 8 on, so nothing crosses again
		switch {
		case i < 8:
			px = 100
		case i >= 50:
			px = 90
		}
		c = append(c, market.Candle{T: int64(i) * 3600, O: px, H: px, L: px, C: px, V: 1})
	}
	at := func(i int) time.Time { return time.Unix(c[i].T+3600, 0).UTC() }
	side, asOf, turns, lost := "flat", at(window-1).Add(-3*time.Hour), []string{}, false
	for i := window - 1; i < len(c); i++ {
		if i == 48 { // the server was away over the exit
			i = 52
		}
		closed := c[i+1-window : i+1]
		sig := signalAfter(s, closed, nil, side, asOf)
		lost = lost || side == "long" && signalOf(s, closed, nil).Side == "flat" && i < 48
		if sig.Side != side {
			turns = append(turns, fmt.Sprintf("%s at bar %d", sig.Side, i))
		}
		side, asOf = sig.Side, sig.AsOf
	}
	if !lost {
		t.Fatal("the entry never left the window: the test proves nothing")
	}
	if got := strings.Join(turns, ", "); got != "long at bar 9, flat at bar 52" {
		t.Fatalf("turns: %s", got)
	}
}

// Who can follow what: built-ins, own and published strategies, at most 20,
// and only while the strategy's page can be opened.
func TestWatchAccess(t *testing.T) {
	e := apptest.New(t, Register, apptest.Options{})
	ctx := context.Background()
	b := storetest.User(t, e.DB)
	bc := e.Session(b)
	id := saved(t, e, e.User, "Trend", 12, 1.2, 400)
	path := "/api/strategies/" + id
	count := func() (n int) {
		e.DB.QueryRow(ctx, "select count(*) from strategy_watches where strategy_id = $1", id).Scan(&n)
		return n
	}
	for _, p := range []string{path, "/api/strategies/nope", "/api/strategies/00000000-0000-4000-8000-000000000000"} {
		if w := e.DoAs(bc, "PUT", p+"/watch", nil); w.Code != 404 {
			t.Errorf("%s for another user: %d", p, w.Code)
		}
	}
	if w := e.DoAs(bc, "PUT", "/api/strategies/"+nameID("BTC EMA Trend Rider")+"/watch", nil); w.Code != 200 {
		t.Fatalf("built-in: %d %s", w.Code, w.Body)
	}

	publish := func(on bool) {
		t.Helper()
		if w := e.Do("POST", path+"/publish", map[string]bool{"published": on}); w.Code != 200 {
			t.Fatalf("publish %v: %d %s", on, w.Code, w.Body)
		}
	}
	both := func() {
		t.Helper()
		publish(true)
		if a, b := e.Do("PUT", path+"/watch", nil), e.DoAs(bc, "PUT", path+"/watch", nil); a.Code != 200 || b.Code != 200 || count() != 2 {
			t.Fatalf("both: %d %d, %d rows", a.Code, b.Code, count())
		}
	}
	both()
	if publish(false); count() != 1 { // the owner's
		t.Fatalf("after unpublishing: %d", count())
	}
	both()
	if w := e.Do("DELETE", path, nil); w.Code != 204 || count() != 0 {
		t.Fatalf("after deleting: %d, %d rows", w.Code, count())
	}

	var last string
	for i := range maxWatches + 1 {
		last = "/api/strategies/" + saved(t, e, e.User, fmt.Sprintf("S%d", i), 12, 1, 400) + "/watch"
		want := 200
		if i == maxWatches {
			want = 409
		}
		if w := e.Do("PUT", last, nil); w.Code != want {
			t.Fatalf("watch %d: %d %s", i, w.Code, w.Body)
		}
	}
}
