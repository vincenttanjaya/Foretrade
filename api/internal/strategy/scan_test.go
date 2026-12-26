package strategy

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/vincenttanjaya/Foretrade/api/internal/app"
	"github.com/vincenttanjaya/Foretrade/api/internal/app/apptest"
	"github.com/vincenttanjaya/Foretrade/api/internal/market"
	"github.com/vincenttanjaya/Foretrade/api/internal/store/storetest"
)

type scanBody struct{ Scan *Scan }

// scanEnv serves the routes on a handler the test can reach, with no pacing.
func scanEnv(t *testing.T) (*apptest.Env, *handler) {
	h := &handler{}
	e := apptest.New(t, func(mux *http.ServeMux, d *app.Deps) { h.d = d; register(mux, h) }, apptest.Options{})
	h.scans.init()
	h.scans.pace = newBucket(1e9, 1e9)
	return e, h
}

func finished(t *testing.T, e *apptest.Env, id string) *Scan {
	t.Helper()
	for range 400 {
		w := e.Do("GET", "/api/strategy-scans/"+id, nil)
		if w.Code != 200 {
			t.Fatalf("scan: %d %s", w.Code, w.Body)
		}
		if s := apptest.JSON[scanBody](t, w).Scan; s.Status != "running" {
			return s
		}
		time.Sleep(25 * time.Millisecond)
	}
	t.Fatal("the scan never ended")
	return nil
}

func start(t *testing.T, e *apptest.Env, id, group string) *Scan {
	t.Helper()
	w := e.Do("POST", "/api/strategy-scans", map[string]string{"strategyId": id, "group": group})
	if w.Code != 202 {
		t.Fatalf("scan %s: %d %s", group, w.Code, w.Body)
	}
	return apptest.JSON[scanBody](t, w).Scan
}

func TestScan(t *testing.T) {
	e, h := scanEnv(t)
	id := saved(t, e, e.User, "Trend", 12, 1.2, 400)
	s, err := Find(context.Background(), e.Deps, e.User, id)
	if err != nil {
		t.Fatal(err)
	}
	e.Binance.Down("xyz:TSLA", true)
	first := start(t, e, id, "us")
	if first.Status != "running" || first.Group != "us" || first.StrategyID != id || first.Total < 40 || len(first.Read) != 0 {
		t.Fatalf("started: %+v", first)
	}
	got := finished(t, e, first.ID)
	if got.Status != "done" || len(got.Rows)+len(got.Failed) != got.Total || got.FinishedAt == nil || len(got.Read) != 4 || got.Chance == nil {
		t.Fatalf("finished: %s, %d rows + %d failed of %d, %q", got.Status, len(got.Rows), len(got.Failed), got.Total, got.Read)
	}
	if !slices.Contains(got.Failed, ScanFailed{"TSLA", "Its prices could not be read."}) {
		t.Errorf("the market that is down is not named: %+v", got.Failed)
	}
	sides := ""
	for _, r := range got.Rows {
		sides += r.Side[:1]
		if a, _ := market.Lookup(r.Symbol); a.Listing == nil || a.Listing.Region != "us" || a.QuoteFeed() {
			t.Errorf("%s is no US perpetual", r.Symbol)
		}
	}
	if strings.Contains(sides, "fl") || strings.Contains(sides, "fs") || strings.Contains(sides, "sl") {
		t.Errorf("not long, short, flat: %s", sides)
	}

	// A row is what the strategy's own page would say of that market.
	i := slices.IndexFunc(got.Rows, func(r ScanRow) bool { return r.Symbol == "NVDA" })
	spec := s.Spec
	spec.Symbol = "NVDA"
	closed, err := h.closed(context.Background(), spec)
	if err != nil || i < 0 {
		t.Fatalf("NVDA: row %d, %v", i, err)
	}
	res, err := Backtest(spec, closed)
	if err != nil {
		t.Fatal(err)
	}
	row, sig := got.Rows[i], signalOf(spec, closed, nil)
	if row.Side != sig.Side || !row.AsOf.Equal(sig.AsOf) || (row.Since == nil) != (sig.Since == nil) || row.TotalReturnPct != res.Metrics.TotalReturnPct ||
		row.BuyHoldReturnPct != res.Metrics.BuyHoldReturnPct || row.Trades != res.Metrics.Trades || row.Price != closed[len(closed)-1].C || row.ShortSample != shortSample(res.Metrics) {
		t.Errorf("NVDA: %+v, its own backtest says %+v %+v", row, sig, res.Metrics)
	}

	// The bars are kept until the next one closes: only the failed market is asked again.
	before := e.Binance.Requests("popdex:candles")
	e.Binance.Down("xyz:TSLA", false)
	again := finished(t, e, start(t, e, id, "us").ID)
	if n := e.Binance.Requests("popdex:candles"); n != before {
		t.Errorf("%d more candle reads for the same bars", n-before)
	}
	if len(again.Failed) != 0 || len(again.Rows) != again.Total {
		t.Errorf("second scan: %+v", again.Failed)
	}
	latest := apptest.JSON[scanBody](t, e.Do("GET", "/api/strategy-scans?strategyId="+id, nil)).Scan
	if latest == nil || latest.ID != again.ID {
		t.Errorf("latest: %+v", latest)
	}
}

func TestScanAccess(t *testing.T) {
	e, _ := scanEnv(t)
	ctx := context.Background()
	id := saved(t, e, e.User, "Trend", 12, 1.2, 400)
	other := e.Session(storetest.User(t, e.DB))
	post := func(cookie *http.Cookie, id, group string) (int, string) {
		w := e.DoAs(cookie, "POST", "/api/strategy-scans", map[string]string{"strategyId": id, "group": group})
		return w.Code, w.Body.String()
	}
	if code, _ := post(nil, id, "us"); code != 401 {
		t.Errorf("without a session: %d", code)
	}
	for _, x := range []string{id, "nope", "00000000-0000-4000-8000-000000000000"} {
		if code, body := post(other, x, "asia"); code != 404 {
			t.Errorf("%s for another user: %d %s", x, code, body)
		}
	}
	if code, body := post(e.Cookie, id, "world"); code != 400 || !strings.Contains(body, "group must be") {
		t.Errorf("group: %d %s", code, body)
	}
	if code, body := post(other, nameID("BTC EMA Trend Rider"), "mine"); code != 400 || !strings.Contains(body, "no symbols yet") {
		t.Errorf("nothing of one's own: %d %s", code, body)
	}

	// One at a time: a second waits, unless the first was interrupted.
	var running string
	if err := e.DB.QueryRow(ctx, `insert into strategy_scans (user_id, strategy_id, name, spec, market_group, total) select $1, id, name, spec, 'us', 9 from strategies where id = $2 returning id`, e.User, id).Scan(&running); err != nil {
		t.Fatal(err)
	}
	if code, body := post(e.Cookie, id, "asia"); code != 409 || !strings.Contains(body, "still running") {
		t.Errorf("a second scan: %d %s", code, body)
	}
	for _, method := range []string{"GET", "DELETE"} {
		if w := e.DoAs(other, method, "/api/strategy-scans/"+running, nil); method == "GET" && w.Code != 404 {
			t.Errorf("another user's scan: %d", w.Code)
		}
	}
	status := func() string {
		return apptest.JSON[scanBody](t, e.Do("GET", "/api/strategy-scans/"+running, nil)).Scan.Status
	}
	if status() != "running" {
		t.Error("another user stopped it")
	}
	if w := e.Do("DELETE", "/api/strategy-scans/"+running, nil); w.Code != 204 || status() != "stopped" {
		t.Errorf("stop: %d %s", w.Code, status())
	}
	e.DB.Exec(ctx, "update strategy_scans set status = 'running', beat_at = now() - interval '3 minutes' where id = $1", running)
	if status() != "stopped" {
		t.Error("an interrupted scan reads as running")
	}
	if got := finished(t, e, start(t, e, id, "asia").ID); got.Status != "done" {
		t.Errorf("after an interrupted one: %+v", got)
	}
	if w := e.Do("GET", "/api/strategy-scans?strategyId=x", nil); w.Code != 400 {
		t.Errorf("latest without a strategy: %d", w.Code)
	}
	if w := e.DoAs(other, "GET", "/api/strategy-scans?strategyId="+id, nil); w.Code != 200 || strings.TrimSpace(w.Body.String()) != `{"scan":null}` {
		t.Errorf("latest of another user's: %d %s", w.Code, w.Body)
	}
}

func TestScanStops(t *testing.T) {
	e, h := scanEnv(t)
	id := saved(t, e, e.User, "Trend", 12, 1.2, 400)
	s, err := Find(context.Background(), e.Deps, e.User, id)
	if err != nil {
		t.Fatal(err)
	}
	h.scans.pace = newBucket(weight(s.Spec.Bars), .001) // one market of Hyperliquid's, then none for hours
	scan := start(t, e, id, "asia")
	for range 200 {
		if got := apptest.JSON[scanBody](t, e.Do("GET", "/api/strategy-scans/"+scan.ID, nil)).Scan; len(got.Rows) > 0 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if w := e.Do("DELETE", "/api/strategy-scans/"+scan.ID, nil); w.Code != 204 {
		t.Fatalf("stop: %d", w.Code)
	}
	got := finished(t, e, scan.ID)
	if got.Status != "stopped" || len(got.Rows) == 0 || len(got.Rows) >= got.Total || len(got.Read) == 0 {
		t.Fatalf("a stopped scan keeps what it read: %s, %d of %d", got.Status, len(got.Rows), got.Total)
	}
}

// Who gives up waiting owes nothing: the next one waits for reads that happened only.
func TestBucketGivesBackWhatWasNotRead(t *testing.T) {
	b := newBucket(80, .001)
	if err := b.take(context.Background(), 80); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	for range 4 {
		if err := b.take(ctx, 80); err == nil {
			t.Fatal("spent weight that is not there")
		}
	}
	if b.have < -1e-6 || b.have > 1 {
		t.Errorf("after four that gave up the balance is %v, want about 0", b.have)
	}
}

func TestScanMine(t *testing.T) {
	e, h := scanEnv(t)
	ctx := context.Background()
	saved(t, e, e.User, "Trend", 12, 1.2, 400)
	for _, q := range []string{
		"insert into positions (user_id, symbol, qty, avg_price) values ($1, 'NVDA', 1, 100)",
		"insert into alerts (user_id, symbol, op, price) values ($1, 'ETH', 'above', 1), ($1, 'NVDA', 'above', 1), ($1, 'GONE', 'above', 1)",
		"insert into alerts (user_id, symbol, op, price, status) values ($1, 'DOGE', 'above', 1, 'cancelled')",
	} {
		if _, err := e.DB.Exec(ctx, q, e.User); err != nil {
			t.Fatal(err)
		}
	}
	got, err := h.scanSymbols(ctx, e.User, "mine")
	if err != nil || !slices.Equal(got, []string{"NVDA", "ETH", "BTC"}) {
		t.Fatalf("mine: %v %v", got, err)
	}
	for group, want := range map[string]int{"us": 51, "asia": 19, "crypto": len(market.CryptoUniverse)} {
		if got, _ := h.scanSymbols(ctx, e.User, group); len(got) != want {
			t.Errorf("%s: %d markets, want %d", group, len(got), want)
		}
	}
}

// The same rules can be followed on another market: its own row, its own
// flips, and the strategy's own watch is left alone.
func TestWatchOnAnotherMarket(t *testing.T) {
	e, _ := scanEnv(t)
	ctx := context.Background()
	id := saved(t, e, e.User, "Trend", 12, 1.2, 400)
	path := "/api/strategies/" + id
	state := func() Strategy { return apptest.JSON[got](t, e.Do("GET", path, nil)).Strategy }
	do := func(method, query string, want int) {
		t.Helper()
		if w := e.Do(method, path+"/watch"+query, nil); w.Code != want {
			t.Fatalf("%s %s: %d %s", method, query, w.Code, w.Body)
		}
	}
	do("PUT", "?symbol=NOPE", 400)
	do("PUT", "?symbol=nvda", 200)
	do("PUT", "?symbol=NVDA", 200)
	do("PUT", "?symbol=ETH", 200)
	if s := state(); s.Watching || !slices.Equal(s.Follows, []string{"ETH", "NVDA"}) {
		t.Fatalf("follows: %v %v", s.Watching, s.Follows)
	}
	do("PUT", "?symbol="+state().Spec.Symbol, 200) // its own market, named
	if s := state(); !s.Watching || len(s.Follows) != 2 {
		t.Fatalf("its own: %v %v", s.Watching, s.Follows)
	}

	// A flip is that market's: only its row moves.
	if _, err := e.DB.Exec(ctx, `update strategy_watches set check_at = now(), as_of = as_of - interval '40 days',
		side = case side when 'flat' then 'long' else 'flat' end where strategy_id = $1 and symbol = 'NVDA'`, id); err != nil {
		t.Fatal(err)
	}
	if err := checkWatches(ctx, e.Deps, time.Now()); err != nil {
		t.Fatal(err)
	}
	flips, err := Flips(ctx, e.DB, e.User)
	if err != nil || len(flips) != 1 || flips[0].Symbol != "NVDA" {
		t.Fatalf("flips: %+v %v", flips, err)
	}

	got := finished(t, e, start(t, e, id, "mine").ID)
	for _, r := range got.Rows {
		if !r.Watching {
			t.Errorf("%s is followed, and not said to be", r.Symbol)
		}
	}
	if len(got.Rows) != 3 {
		t.Errorf("mine: %+v", got.Rows)
	}

	do("DELETE", "?symbol=NVDA", 204)
	if s := state(); !s.Watching || !slices.Equal(s.Follows, []string{"ETH"}) {
		t.Fatalf("after one: %v %v", s.Watching, s.Follows)
	}
	do("DELETE", "", 204)
	if s := state(); s.Watching || !slices.Equal(s.Follows, []string{"ETH"}) {
		t.Fatalf("after its own: %v %v", s.Watching, s.Follows)
	}
}

func TestBucket(t *testing.T) {
	b := newBucket(100, 600)
	begin := time.Now()
	for range 2 {
		if err := b.take(context.Background(), 50); err != nil {
			t.Fatal(err)
		}
	}
	if d := time.Since(begin); d > 50*time.Millisecond {
		t.Errorf("the burst waited %v", d)
	}
	if err := b.take(context.Background(), 2); err != nil || time.Since(begin) < 150*time.Millisecond {
		t.Errorf("past the burst: %v after %v, want 200 ms", err, time.Since(begin))
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Millisecond)
	defer cancel()
	if err := b.take(ctx, 600); err == nil {
		t.Error("a cancelled wait went on")
	}
}

func TestScanRead(t *testing.T) {
	var s Scan
	rows := `[{"side":"long","trades":12,"totalReturnPct":9,"buyHoldReturnPct":4},{"side":"flat","trades":3,"totalReturnPct":1,"buyHoldReturnPct":4,"shortSample":true},{"side":"flat","trades":0}]`
	if err := json.Unmarshal([]byte(rows), &s.Rows); err != nil {
		t.Fatal(err)
	}
	want := []string{"Of 3 markets, the rules are long on 1, short on 0 and out of 2.",
		"Over their past they beat buying and holding on 1 of the 2 they traded, with a short record on 1.",
		"With 2 markets tried, the best one can look good by luck alone: expect less from it than its past shows."}
	if got := s.read(); !slices.Equal(got, want) {
		t.Errorf("%q", got)
	}
}
