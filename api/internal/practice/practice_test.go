package practice

import (
	"context"
	"errors"
	"fmt"
	"math"
	"math/rand/v2"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/vincenttanjaya/Foretrade/api/internal/app"
	"github.com/vincenttanjaya/Foretrade/api/internal/app/apptest"
	"github.com/vincenttanjaya/Foretrade/api/internal/market"
	"github.com/vincenttanjaya/Foretrade/api/internal/market/markettest"
	"github.com/vincenttanjaya/Foretrade/api/internal/yahoo/yahootest"
)

// years is a stock's daily closes, each unlike the others so a leaked one is found.
func years(n int) []float64 {
	r := rand.New(rand.NewPCG(1, 2))
	out, p := make([]float64, n), 200.0
	for i := range out {
		p *= 1 + (r.Float64()-0.49)/25
		out[i] = math.Round(p*1e4) / 1e4
	}
	return out
}

// env serves practice on one market: the US stock at index pick, NVDA.
func env(t *testing.T) (*apptest.Env, *Service) {
	t.Helper()
	var s *Service
	e := apptest.New(t, func(mux *http.ServeMux, d *app.Deps) {
		s = New(d)
		s.register(mux)
	}, apptest.Options{})
	e.Yahoo.Set(yahootest.Daily("NVDA", "USD", years(600)...))
	s.now = func() time.Time { return yahootest.End.AddDate(0, 2, 0) }
	us := markets(US)
	i := slices.IndexFunc(us, func(a market.AssetInfo) bool { return a.Symbol == "NVDA" })
	s.pick = func(n int) int {
		if n == len(us) {
			return i
		}
		return n / 2
	}
	return e, s
}

type answer struct {
	Round *View `json:"round"`
	Stats Stats `json:"stats"`
}

func begin(t *testing.T, e *apptest.Env) *View {
	t.Helper()
	w := e.Do("POST", "/api/practice/rounds", `{"market":"surprise","barSize":"1d","bars":30}`)
	if w.Code != 201 {
		t.Fatalf("start: %d %s", w.Code, w.Body)
	}
	return apptest.JSON[answer](t, w).Round
}

func step(t *testing.T, e *apptest.Env, v *View, body string) *View {
	t.Helper()
	w := e.Do("POST", "/api/practice/rounds/"+v.ID+"/steps", fmt.Sprintf(`{"version":%d,%s}`, v.Version, body))
	if w.Code != 200 {
		t.Fatalf("%s: %d %s", body, w.Code, w.Body)
	}
	return apptest.JSON[answer](t, w).Round
}

// A round from its start to its score: played, reloaded, revealed, counted.
func TestRound(t *testing.T) {
	e, s := env(t)
	ctx := context.Background()
	s.pick = func(p func(int) int) func(int) int {
		return func(n int) int {
			if n == 3 {
				return 0 // the surprise is a US stock
			}
			return p(n)
		}
	}(s.pick)
	if _, err := e.DB.Exec(ctx, "insert into plan_rules (user_id, key, mode, value, effective_at) values ($1, 'riskPerTrade', 'stop', 1, '2020-01-01')", e.User); err != nil {
		t.Fatal(err)
	}
	v := begin(t, e)
	if v.Status != "open" || v.Market != "surprise" || len(v.Candles) != 100 || v.Start != 99 || v.Bar != 0 || v.Bars != 30 || v.Candles[99].C != 100 || v.Candles[99].Day != 0 || v.Candles[0].Day >= -130 ||
		v.Reveal != nil || v.Result != nil || v.RiskRule == nil || *v.RiskRule != 1 || v.Account.Equity != StartUSD || v.Terms.MaxLeverage != 20 {
		t.Fatalf("start: %+v", v)
	}
	// One open round at a time.
	if w := e.Do("POST", "/api/practice/rounds", `{"market":"us","barSize":"1d","bars":30}`); w.Code != 409 {
		t.Fatalf("second round: %d %s", w.Code, w.Body)
	}

	v = step(t, e, v, `"action":"buy","leverage":3,"riskPct":1,"stop":90,"target":140`)
	if v.Position == nil || v.Position.Side != "long" || v.Position.RiskPct != 1 || *v.Position.Stop != 90 || len(v.Fills) != 1 || v.Version != 2 || v.Bar != 0 {
		t.Fatalf("buy: %+v", v)
	}
	v = step(t, e, v, `"action":"next"`)
	if v.First != 100 || len(v.Candles) != 1 || v.Bar != 1 || v.Version != 3 {
		t.Fatalf("next: %+v", v)
	}
	// Another device sees the same.
	again := apptest.JSON[answer](t, e.Do("GET", "/api/practice", nil)).Round
	if again.Version != 3 || len(again.Candles) != 101 || *again.Account != *v.Account || again.Candles[100] != v.Candles[0] {
		t.Fatalf("reload: %+v", again)
	}
	// A step from an old view is refused and changes nothing.
	w := e.Do("POST", "/api/practice/rounds/"+v.ID+"/steps", `{"version":2,"action":"next"}`)
	if w.Code != 409 || apptest.ErrorCode(t, w) != "stale_round" {
		t.Fatalf("old version: %d %s", w.Code, w.Body)
	}
	v = step(t, e, v, `"action":"close"`)
	for v.Status == "open" {
		v = step(t, e, v, `"action":"next"`)
	}
	if v.Bar != 30 || len(v.Candles) != 130 || v.Reveal.Symbol != "NVDA" || v.Reveal.Currency != "USD" || v.Reveal.From == "" || v.Reveal.To <= v.Reveal.From || !v.Reveal.Tradable ||
		len(v.Result.Trades) != 1 || v.Result.Early || !v.Result.Discipline.Held || len(v.Result.Curve) != 31 || v.Account != nil {
		t.Fatalf("end: %+v %+v", v, v.Result)
	}
	if w := e.Do("POST", "/api/practice/rounds/"+v.ID+"/steps", fmt.Sprintf(`{"version":%d,"action":"next"}`, v.Version)); w.Code != 409 {
		t.Fatalf("step after the end: %d", w.Code)
	}
	home := apptest.JSON[answer](t, e.Do("GET", "/api/practice", nil))
	if home.Round != nil || home.Stats.Rounds != 1 || !home.Stats.Early || home.Stats.Average.Value != v.Result.ReturnPct || home.Stats.Disciplined.Held != 1 {
		t.Fatalf("home: %+v", home)
	}
	got := apptest.JSON[answer](t, e.Do("GET", "/api/practice/rounds/"+v.ID, nil)).Round
	if got.Result.ReturnPct != v.Result.ReturnPct || len(got.Candles) != 130 {
		t.Fatalf("read back: %+v", got)
	}
}

// Until the end no answer, refusals included, holds a bar to come, the market or a date.
func TestNothingOfTheFutureLeaves(t *testing.T) {
	e, _ := env(t)
	w := e.Do("POST", "/api/practice/rounds", `{"market":"us","barSize":"1d","bars":30,"realPrices":true}`)
	v := apptest.JSON[answer](t, w).Round
	var bars []market.Candle
	if err := e.DB.QueryRow(context.Background(), "select bars from practice_rounds").Scan(&bars); err != nil || len(bars) != 130 {
		t.Fatal(len(bars), err)
	}
	check := func(what, body string, seen int) {
		t.Helper()
		for i, c := range bars {
			for _, x := range []float64{c.O, c.H, c.L, c.C} {
				if i > seen && strings.Contains(body, strconv.FormatFloat(x, 'f', -1, 64)) {
					t.Fatalf("%s: bar %d of %d is in %s", what, i, seen, body)
				}
			}
			if strings.Contains(body, strconv.FormatInt(c.T, 10)) || strings.Contains(body, date(c.T)) {
				t.Fatalf("%s: the date of bar %d is in %s", what, i, body)
			}
		}
		for _, word := range []string{"NVDA", "NVIDIA", "Yahoo", "Nasdaq", "\"symbol\"", "\"currency\""} {
			if strings.Contains(strings.ToLower(body), strings.ToLower(word)) {
				t.Fatalf("%s: %q is in %s", what, word, body)
			}
		}
	}
	check("start", w.Body.String(), 99)
	url := "/api/practice/rounds/" + v.ID
	for i, body := range []string{
		`"action":"buy","leverage":2,"marginPct":10,"stop":1000000`, `"action":"sell","leverage":50,"marginPct":10`, `"action":"dance"`, `"action":"close"`,
		`"action":"buy","leverage":2,"marginPct":10`, `"action":"sell","leverage":2,"marginPct":10`, `"action":"levels","stop":-1`, `"action":"next"`, `"action":"levels","target":100000`, `"action":"next"`} {
		w := e.Do("POST", url+"/steps", fmt.Sprintf(`{"version":%d,%s}`, v.Version, body))
		if w.Code == 200 {
			v = apptest.JSON[answer](t, w).Round
		} else if w.Code != 400 {
			t.Fatalf("%d: %d %s", i, w.Code, w.Body)
		}
		check(body, w.Body.String(), 99+v.Bar)
	}
	for _, path := range []string{url, "/api/practice", "/api/practice/rounds", "/api/practice/rounds?before=x"} {
		check(path, e.Do("GET", path, nil).Body.String(), 99+v.Bar)
	}
	check("stale", e.Do("POST", url+"/steps", `{"version":1,"action":"next"}`).Body.String(), 99+v.Bar)
}

// Of two devices taking the same step at once one wins; the round moves on by one bar.
func TestOneStepIsTakenOnce(t *testing.T) {
	e, _ := env(t)
	e.Yahoo.Set(yahootest.Daily("NVDA", "USD", years(400)...))
	w := e.Do("POST", "/api/practice/rounds", `{"market":"us","barSize":"1d","bars":30}`)
	v := apptest.JSON[answer](t, w).Round
	codes := make([]int, 6)
	var wg sync.WaitGroup
	for i := range codes {
		wg.Go(func() {
			codes[i] = e.Do("POST", "/api/practice/rounds/"+v.ID+"/steps", `{"version":1,"action":"next"}`).Code
		})
	}
	wg.Wait()
	slices.Sort(codes)
	if !slices.Equal(codes, []int{200, 409, 409, 409, 409, 409}) {
		t.Fatalf("codes %v", codes)
	}
	if got := apptest.JSON[answer](t, e.Do("GET", "/api/practice", nil)).Round; got.Bar != 1 || got.Version != 2 {
		t.Fatalf("bar %d version %d", got.Bar, got.Version)
	}
}

func TestOnlyTheOwner(t *testing.T) {
	e, _ := env(t)
	v := apptest.JSON[answer](t, e.Do("POST", "/api/practice/rounds", `{"market":"us","barSize":"1d","bars":30}`)).Round
	var other string
	if err := e.DB.QueryRow(context.Background(), "insert into users (email, name, password_hash) values ('o@example.test', 'O', 'x') returning id").Scan(&other); err != nil {
		t.Fatal(err)
	}
	c, url := e.Session(other), "/api/practice/rounds/"+v.ID
	if w := e.DoAs(c, "GET", url, nil); w.Code != 404 {
		t.Errorf("read: %d", w.Code)
	}
	if w := e.DoAs(c, "POST", url+"/steps", `{"version":1,"action":"next"}`); w.Code != 404 {
		t.Errorf("step: %d", w.Code)
	}
	if got := apptest.JSON[answer](t, e.DoAs(c, "GET", "/api/practice", nil)); got.Round != nil || got.Stats.Rounds != 0 {
		t.Errorf("home: %+v", got)
	}
	if w := e.DoAs(nil, "GET", url, nil); w.Code != 401 {
		t.Errorf("signed out: %d", w.Code)
	}
}

// Practice leaves every other table as it was: the account, its trades, the journal, the rules.
func TestNothingElseIsWritten(t *testing.T) {
	e, _ := env(t)
	ctx := context.Background()
	count := func() string { // all tables but the sign-in's: a request notes when its user was last here
		var out string
		if err := e.DB.QueryRow(ctx, `select string_agg(t.table_name || ' ' || (xpath('/row/n/text()', query_to_xml(format('select md5(coalesce(string_agg(x::text, '','' order by x::text), '''')) n from %I x', t.table_name), false, true, '')))[1]::text, ';' order by t.table_name)
			from information_schema.tables t where t.table_schema = current_schema() and t.table_name not in ('practice_rounds', 'sessions', 'users')`).Scan(&out); err != nil {
			t.Fatal(err)
		}
		return out
	}
	before := count()
	v := apptest.JSON[answer](t, e.Do("POST", "/api/practice/rounds", `{"market":"us","barSize":"1d","bars":30}`)).Round
	v = step(t, e, v, `"action":"buy","leverage":5,"marginPct":50,"stop":50`)
	v = step(t, e, v, `"action":"next"`)
	v = step(t, e, v, `"action":"finish"`)
	if len(v.Result.Trades) != 1 || v.Result.Trades[0].End != "end" || !v.Result.Early {
		t.Fatalf("%+v", v.Result)
	}
	if after := count(); after != before {
		t.Errorf("before %s\nafter  %s", before, after)
	}
}

func TestHistoryPages(t *testing.T) {
	e, s := env(t)
	base := s.now()
	for i := range 3 {
		s.now = func() time.Time { return base.Add(time.Duration(i) * time.Minute) }
		v := apptest.JSON[answer](t, e.Do("POST", "/api/practice/rounds", `{"market":"us","barSize":"1d","bars":30}`)).Round
		step(t, e, v, `"action":"finish"`)
	}
	type page struct {
		Rounds     []Done `json:"rounds"`
		NextCursor string `json:"nextCursor"`
	}
	p := apptest.JSON[page](t, e.Do("GET", "/api/practice/rounds?limit=2", nil))
	if len(p.Rounds) != 2 || p.NextCursor == "" || p.Rounds[0].Symbol != "NVDA" || p.Rounds[0].From == "" || p.Rounds[0].Disciplined != nil {
		t.Fatalf("first page %+v", p)
	}
	q := apptest.JSON[page](t, e.Do("GET", "/api/practice/rounds?limit=2&before="+p.NextCursor, nil))
	if len(q.Rounds) != 1 || q.NextCursor != "" || q.Rounds[0].ID == p.Rounds[1].ID {
		t.Fatalf("second page %+v", q)
	}
	for _, bad := range []string{"limit=0", "limit=101", "limit=x", "before=zz"} {
		if w := e.Do("GET", "/api/practice/rounds?"+bad, nil); w.Code != 400 {
			t.Errorf("%s: %d", bad, w.Code)
		}
	}
	// A round whose bars were dropped still opens, without its chart.
	if _, err := e.DB.Exec(context.Background(), "update practice_rounds set bars = '[]'"); err != nil {
		t.Fatal(err)
	}
	old := apptest.JSON[answer](t, e.Do("GET", "/api/practice/rounds/"+p.Rounds[0].ID, nil)).Round
	if len(old.Candles) != 0 || old.Reveal.Symbol != "NVDA" || old.Reveal.From != "" {
		t.Errorf("old round %+v", old)
	}
	if p := apptest.JSON[page](t, e.Do("GET", "/api/practice/rounds", nil)); len(p.Rounds) != 3 || p.Rounds[0].From != "" {
		t.Errorf("old list %+v", p)
	}
}

func TestStartRefusals(t *testing.T) {
	e, s := env(t)
	for _, body := range []string{`{"market":"moon","barSize":"1d","bars":30}`, `{"market":"us","barSize":"15m","bars":30}`, `{"market":"us","barSize":"1d","bars":31}`, `{"market":"us"`, `{"nope":1}`} {
		if w := e.Do("POST", "/api/practice/rounds", body); w.Code != 400 {
			t.Errorf("%s: %d %s", body, w.Code, w.Body)
		}
	}
	// Nothing can be read: an honest failure, and no round.
	e.Yahoo.SetErr("NVDA", errors.New("NVDA is down"))
	if w := e.Do("POST", "/api/practice/rounds", `{"market":"us","barSize":"1d","bars":30}`); w.Code != 502 || strings.Contains(w.Body.String(), "NVDA") {
		t.Errorf("no history: %d %s", w.Code, w.Body)
	}
	if _, err := e.DB.Exec(context.Background(), `insert into practice_rounds (user_id, status, market, bar_size, scaled, symbol, name, source, currency, factor, bars, start_bar, bars_total, terms, result, finished_at, created_at)
		select $1, 'finished', 'us', '1d', true, 'X', 'X', 'x', 'USD', 1, '[]', 99, 30, '{}', '{}', now(), $2 from generate_series(1, $3)`, e.User, s.now(), perHour); err != nil {
		t.Fatal(err)
	}
	if w := e.Do("POST", "/api/practice/rounds", `{"market":"us","barSize":"1d","bars":30}`); w.Code != 409 || !strings.Contains(w.Body.String(), "within an hour") {
		t.Errorf("too many: %d %s", w.Code, w.Body)
	}
}

// Coins come from the exchange's own past, by the day and by the hour.
func TestCoinRounds(t *testing.T) {
	e, s := env(t)
	s.now = func() time.Time { return markettest.End.AddDate(0, 2, 0) }
	btc := slices.IndexFunc(market.CryptoUniverse, func(a market.AssetInfo) bool { return a.Symbol == "BTC" })
	s.pick = func(n int) int {
		if n == len(market.CryptoUniverse) {
			return btc
		}
		return n - 1 // the newest: the fake's hours go back half a year
	}
	for _, size := range []string{"1d", "4h", "1h"} {
		w := e.Do("POST", "/api/practice/rounds", `{"market":"coin","barSize":"`+size+`","bars":60}`)
		if w.Code != 201 {
			t.Fatalf("%s: %d %s", size, w.Code, w.Body)
		}
		v := apptest.JSON[answer](t, w).Round
		if len(v.Candles) != 100 || v.Bars != 60 || v.Terms.MaxLeverage != 20 {
			t.Fatalf("%s: %+v", size, v)
		}
		if v = step(t, e, v, `"action":"finish"`); v.Reveal.Symbol != "BTC" || v.Reveal.OwnLeverage <= 20 || !strings.Contains(v.Reveal.Source, "Binance") {
			t.Errorf("%s: %+v", size, v.Reveal)
		}
	}
}
