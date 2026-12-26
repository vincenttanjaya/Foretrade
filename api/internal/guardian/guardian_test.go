package guardian

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/vincenttanjaya/Foretrade/api/internal/app"
	"github.com/vincenttanjaya/Foretrade/api/internal/app/apptest"
	"github.com/vincenttanjaya/Foretrade/api/internal/market"
	"github.com/vincenttanjaya/Foretrade/api/internal/paper"
	"github.com/vincenttanjaya/Foretrade/api/internal/store/storetest"
	"github.com/vincenttanjaya/Foretrade/api/internal/yahoo/yahootest"
)

type env struct {
	*apptest.Env
	s   *Service
	now time.Time
	t   *testing.T
}

func setup(t *testing.T) *env {
	e := &env{now: noon, t: t}
	e.Env = apptest.New(t, func(mux *http.ServeMux, d *app.Deps) { Register(mux, d) }, apptest.Options{})
	closes := make([]float64, 80) // a normal day is 1%
	for i := range closes {
		closes[i] = 100 + float64(i%2)
	}
	e.Yahoo.Set(yahootest.Daily("NVDA", "USD", closes...))
	e.restart()
	return e
}

// restart is a new process: everything in memory is gone.
func (e *env) restart() {
	e.s = New(e.Deps)
	e.s.clock = func() time.Time { return e.now }
}

// pass moves the clock and lets the watch look once.
func (e *env) pass(after time.Duration) {
	e.t.Helper()
	e.now = e.now.Add(after)
	if err := e.s.pass(context.Background()); err != nil {
		e.t.Fatal(err)
	}
}

// follow stores what an exchange answered for a real account: one NVDA position, its liquidation at 100.
func (e *env) follow(user, side string, mark float64, synced time.Time) {
	e.t.Helper()
	state := map[string]any{"at": synced, "overview": map[string]any{"equity": 1000}, "stops": []any{}, "positions": []any{}}
	if side != "" {
		state["positions"] = []any{map[string]any{"venueSymbol": "NVDAUSDT", "symbol": "NVDA", "side": side, "qty": 10, "entry": 110, "mark": mark,
			"leverage": 20, "marginMode": "cross", "margin": 55, "liquidation": 100}}
	}
	raw, _ := json.Marshal(state)
	if _, err := e.DB.Exec(context.Background(), `insert into live_accounts (user_id, venue, label, address, synced_at, state) values ($1, 'popdex', 'Main', '0xabc', $2, $3)
		on conflict (user_id, venue, address) where address <> '' do update set synced_at = excluded.synced_at, state = excluded.state`, user, synced, raw); err != nil {
		e.t.Fatal(err)
	}
}

type told struct{ Kind, Title, Urgency, Link string }

func (e *env) bell(user string) []told {
	e.t.Helper()
	rows, _ := e.DB.Query(context.Background(), "select kind, title, urgency, link from bell_items where user_id = $1 order by at, title", user)
	list, err := pgx.CollectRows(rows, pgx.RowToStructByPos[told])
	if err != nil {
		e.t.Fatal(err)
	}
	return list
}

func (e *env) expect(what string, titles ...string) {
	e.t.Helper()
	var got []string
	for _, x := range e.bell(e.User) {
		got = append(got, x.Title)
	}
	if !slices.Equal(got, titles) {
		e.t.Fatalf("%s:\n got %q\nwant %q", what, got, titles)
	}
}

func TestRealPositionAcrossRestarts(t *testing.T) {
	e := setup(t)
	look := func(side string, mark float64, after time.Duration) {
		t.Helper()
		e.follow(e.User, side, mark, e.now.Add(after))
		e.pass(after)
	}
	look("long", 110, 0)
	e.expect("9% away")
	look("long", 104, time.Minute) // 3.8% away
	first := "Real: a 3.8% fall liquidates NVDA long 20×"
	e.expect("the first step", first)
	if got := e.bell(e.User)[0]; got.Kind != "watch_liquidation" || got.Urgency != "urgent" || got.Link != "/live" {
		t.Errorf("%+v", got)
	}
	e.restart()
	look("long", 104.2, time.Minute)
	e.expect("after a restart", first)

	look("long", 100.5, time.Minute) // over two steps at once
	second := "Real: a 0.5% fall liquidates NVDA long 20×"
	e.expect("a jump", first, second)

	// Turned round: it is another position, with a history of its own.
	look("short", 97, time.Minute)
	flipped := "Real: a 3.1% rise liquidates NVDA short 20×"
	e.expect("flipped", first, second, flipped)
	var n int
	if err := e.DB.QueryRow(context.Background(), "select count(*) from guardian_positions where user_id = $1", e.User).Scan(&n); err != nil || n != 1 {
		t.Fatalf("%d rows, %v", n, err)
	}

	bare := "Real: NVDA short 20× has no stop"
	look("short", 97, 11*time.Minute)
	e.expect("no stop for ten minutes", first, second, flipped, bare)

	look("", 0, time.Minute)
	if err := e.DB.QueryRow(context.Background(), "select count(*) from guardian_positions where user_id = $1", e.User).Scan(&n); err != nil || n != 0 {
		t.Fatalf("closed: %d rows, %v", n, err)
	}
	e.expect("closed", first, second, flipped, bare)
}

func TestExchangeSilent(t *testing.T) {
	e := setup(t)
	e.follow(e.User, "long", 104, noon)
	e.pass(0)
	first := "Real: a 3.8% fall liquidates NVDA long 20×"
	e.expect("close", first)
	e.pass(6 * time.Minute) // nothing new from the exchange
	if p := e.watched()[0]; p.Status != Unseen || p.AwayPct != nil {
		t.Fatalf("an old price reads as %+v", p)
	}
	e.pass(11 * time.Minute)
	blind := "Real: the watch can't see NVDA long 20×"
	e.expect("silent for long", first, blind)
	e.pass(3 * time.Hour)
	e.expect("silent for hours", first, blind)
	e.now = e.now.Add(time.Minute)
	e.follow(e.User, "long", 102, e.now)
	e.pass(0)
	e.expect("back, and closer", first, blind, "Real: a 2% fall liquidates NVDA long 20×", "Real: NVDA long 20× has no stop")
}

// Two servers, or a pass that starts before the last one is over: every message once.
func TestPassesAtOnce(t *testing.T) {
	e := setup(t)
	for round := range 5 {
		mark := []float64{104, 102, 100.4, 99, 108}[round]
		e.now = e.now.Add(time.Minute)
		e.follow(e.User, "long", mark, e.now)
		var wg sync.WaitGroup
		for i := range 6 {
			s := New(e.Deps)
			at := e.now.Add(time.Duration(i%3) * time.Second)
			s.clock = func() time.Time { return at }
			wg.Go(func() {
				if err := s.pass(context.Background()); err != nil {
					t.Error(err)
				}
			})
		}
		wg.Wait()
	}
	var titles []string
	for _, x := range e.bell(e.User) {
		titles = append(titles, x.Title)
	}
	if want := []string{"Real: a 3.8% fall liquidates NVDA long 20×", "Real: a 2% fall liquidates NVDA long 20×", "Real: a 0.4% fall liquidates NVDA long 20×",
		"Real: NVDA long 20× is past its liquidation price"}; !slices.Equal(titles, want) {
		t.Errorf("%q", titles)
	}
}

func (e *env) watched() []Position {
	e.t.Helper()
	list, err := e.s.Watched(context.Background(), e.User)
	if err != nil {
		e.t.Fatal(err)
	}
	return list
}

func (e *env) price(pair string, p float64) {
	e.t.Helper()
	e.Binance.SetPrice(pair, p)
	if _, err := e.Market.FreshAssets(context.Background()); err != nil {
		e.t.Fatal(err)
	}
}

func TestPaperPosition(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	if _, err := e.Paper.ResetTo(ctx, e.User, paper.ModePerp); err != nil {
		t.Fatal(err)
	}
	if _, _, err := e.Paper.Order(ctx, e.User, paper.OrderRequest{Symbol: "NVDA", Side: "buy", Notional: new(400_000.0), Leverage: new(10), StopLoss: new(200.0)}); err != nil {
		t.Fatal(err)
	}
	e.pass(0)
	p := e.watched()[0]
	if p.Account != Paper || p.AwayPct == nil || p.NormalDayPct == nil || p.Status != Watching && p.Status != Careful {
		t.Fatalf("%+v", p)
	}
	e.expect("opened far away")
	folio, err := e.Paper.Portfolio(ctx, e.User)
	if err != nil {
		t.Fatal(err)
	}
	liq := *folio.Positions[0].Perp.LiquidationPrice
	e.price("xyz:NVDA", liq*1.02)
	e.pass(time.Minute)
	got := e.bell(e.User)
	if len(got) == 0 || !strings.HasPrefix(got[len(got)-1].Title, "Paper: a 2% fall liquidates NVDA long 10×") && !strings.HasPrefix(got[0].Title, "Paper: a 2% fall liquidates NVDA long 10×") {
		t.Fatalf("close: %+v", got)
	}
	for _, x := range got {
		if x.Link != "/account" || !strings.HasPrefix(x.Title, "Paper: ") {
			t.Errorf("%+v", x)
		}
	}

	// Every price is gone: the position is still there, and it is not called fine.
	e.Binance.Down("", true)
	mkt := market.NewClient(e.Binance.URL) // without the prices kept in memory
	mkt.HyperliquidBase, mkt.PopdexBase = e.Binance.URL, e.Binance.URL
	mkt.Yahoo = e.Yahoo
	dark := *e.Deps
	dark.Market, dark.Paper = mkt, paper.NewEngine(e.DB, mkt)
	e.Deps = &dark
	e.restart()
	e.pass(time.Minute)
	if p := e.watched()[0]; p.Status != Unseen {
		t.Fatalf("without prices: %+v", p)
	}
	before := len(e.bell(e.User))
	e.pass(11 * time.Minute)
	if got := e.bell(e.User); len(got) != before+1 || !strings.Contains(got[before].Title, "can't see NVDA long 10×") {
		t.Fatalf("without prices for long: %+v", got[before:])
	}
}

func TestAPI(t *testing.T) {
	e := setup(t)
	e.now = time.Now()
	e.follow(e.User, "long", 104, e.now)
	e.pass(0)
	type page struct {
		Settings, Defaults Settings
		Positions          []Position
	}
	res := e.Do("GET", "/api/position-watch", nil)
	got := apptest.JSON[page](t, res)
	if res.Code != 200 || len(got.Positions) != 1 || got.Settings.NoStop.Minutes != 10 || !got.Settings.Blind.On {
		t.Fatalf("%d %s", res.Code, res.Body)
	}
	p := got.Positions[0]
	if p.Status != Careful || len(p.Notes) != 2 || p.Notes[0].Check != Liquidation || p.Notes[0].Text != "A 3.8% fall liquidates NVDA long 20×." || p.Notes[1].Check != NoStop {
		t.Fatalf("%+v", p)
	}

	set := got.Settings
	set.NoStop.On = false
	set.Liquidation.Steps = []Step{{10, 0}, {4, 0}, {1, 0}}
	if res := e.Do("PUT", "/api/position-watch/settings", set); res.Code != 200 {
		t.Fatalf("%d %s", res.Code, res.Body)
	}
	if p := e.watched()[0]; p.Status != Danger || len(p.Notes) != 1 { // 4% is the second step now
		t.Errorf("with other settings: %+v", p)
	}
	for name, change := range map[string]func(*Settings){
		"two steps":      func(s *Settings) { s.Liquidation.Steps = s.Liquidation.Steps[:2] },
		"a wider second": func(s *Settings) { s.Liquidation.Steps = []Step{{5, 3}, {6, 1}, {1, 0}} },
		"more days":      func(s *Settings) { s.Liquidation.Steps = []Step{{5, 1}, {4, 2}, {1, 0}} },
		"nothing":        func(s *Settings) { *s = Settings{} },
		"hours":          func(s *Settings) { s.Break.Hours = 100 },
		"days":           func(s *Settings) { s.Results.Days = 0 },
		"funding":        func(s *Settings) { s.Funding.DayPct = -1 },
	} {
		bad := Defaults()
		change(&bad)
		if res := e.Do("PUT", "/api/position-watch/settings", bad); res.Code != 400 {
			t.Errorf("%s: %d %s", name, res.Code, res.Body)
		}
	}

	path := "/api/position-watch/positions/" + p.ID + "/snooze"
	if res := e.Do("PUT", path, `{"hours": 4}`); res.Code != 200 || !strings.Contains(res.Body.String(), `"snoozedUntil":"2`) {
		t.Fatalf("snooze: %d %s", res.Code, res.Body)
	}
	other := e.Session(storetest.User(t, e.DB))
	for _, c := range []struct {
		who        *http.Cookie
		path, body string
		code       int
	}{{other, path, `{"hours": 0}`, 404}, {e.Cookie, "/api/position-watch/positions/x/snooze", `{"hours": 1}`, 404}, {e.Cookie, path, `{}`, 400}, {e.Cookie, path, `{"hours": 169}`, 400}, {nil, path, `{"hours": 1}`, 401}} {
		if res := e.DoAs(c.who, "PUT", c.path, c.body); res.Code != c.code {
			t.Errorf("%s %s: %d %s", c.path, c.body, res.Code, res.Body)
		}
	}
	if res := e.DoAs(other, "GET", "/api/position-watch", nil); strings.Contains(res.Body.String(), "NVDA") {
		t.Errorf("another user sees %s", res.Body)
	}

	// The snooze outlives the next pass, and only something worse than now gets through.
	before := len(e.bell(e.User))
	e.now = e.now.Add(time.Minute)
	e.follow(e.User, "long", 103.9, e.now)
	e.pass(0)
	if p := e.watched()[0]; p.SnoozedUntil == nil || len(e.bell(e.User)) != before+1 { // 3.8%: the second step of the new settings
		t.Errorf("%+v, %+v", p, e.bell(e.User)[before:])
	}
	if res := e.Do("PUT", path, `{"hours": 0}`); res.Code != 200 || !strings.Contains(res.Body.String(), `"snoozedUntil":null`) {
		t.Fatalf("awake: %d %s", res.Code, res.Body)
	}

	// Nobody has looked for a while: what is stored is not today's news.
	e.now = e.now.Add(10 * time.Minute)
	if p := e.watched()[0]; p.Status != Unseen || !strings.Contains(p.Notes[0].Text, "has not looked") {
		t.Errorf("%+v", p)
	}
}

func TestDisabledUsersAreLeftAlone(t *testing.T) {
	e := setup(t)
	e.follow(e.User, "long", 100.5, noon)
	if _, err := e.DB.Exec(context.Background(), "update users set disabled_at = now() where id = $1", e.User); err != nil {
		t.Fatal(err)
	}
	e.pass(0)
	e.expect("disabled")
}

func TestWeekendAhead(t *testing.T) {
	e := setup(t)
	e.now = utc("2026-12-24 05:00") // New York closes early, at 18:00 UTC, until Monday
	e.follow(e.User, "long", 107, e.now)
	e.pass(0)
	e.expect("13 hours before")
	e.follow(e.User, "long", 107, e.now.Add(2*time.Hour))
	e.pass(2 * time.Hour)
	const weekend = "Real: a weekend is coming with NVDA long 20×"
	e.expect("11 hours before", "Real: NVDA long 20× has no stop", weekend)
	var body string
	if err := e.DB.QueryRow(context.Background(), "select body from bell_items where kind = 'watch_break'").Scan(&body); err != nil {
		t.Fatal(err)
	}
	// The fake exchange has 3000 hourly bars to 1 October: 18 weekends from 29 May on, holidays beside them included.
	if !strings.Contains(body, "New York closes in about 11 hours and opens again in about 4 days.") || !strings.Contains(body, "a 6.5% fall liquidates it; ") || !strings.Contains(body, " of its last 18 closures went that far") {
		t.Errorf("%s", body)
	}
	e.restart()
	e.follow(e.User, "long", 107, e.now.Add(time.Hour))
	e.pass(time.Hour)
	e.expect("an hour later", "Real: NVDA long 20× has no stop", weekend)
}

func TestResultsOnce(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	e.now = time.Now()
	day := e.now.AddDate(0, 0, 2)
	if _, err := e.DB.Exec(ctx, "insert into earnings_dates (symbol, source, day) values ('NVDA', 'yahoo', $1)", day); err != nil {
		t.Fatal(err)
	}
	if _, err := e.DB.Exec(ctx, "insert into positions (user_id, symbol, qty, avg_price) values ($1, 'NVDA', 1, 100)", e.User); err != nil {
		t.Fatal(err)
	}
	e.follow(e.User, "long", 140, e.now)
	results := func() (titles []string) {
		for _, x := range e.bell(e.User) {
			if x.Kind == "watch_results" {
				titles = append(titles, x.Title)
			}
		}
		return titles
	}
	e.pass(0)
	if got := results(); len(got) != 1 || !strings.HasPrefix(got[0], "Real and paper: Nvidia (NVDA) reports results ") {
		t.Fatalf("%q", got)
	}
	// Sold and bought back: the same report is not news.
	if _, err := e.DB.Exec(ctx, "delete from positions where user_id = $1", e.User); err != nil {
		t.Fatal(err)
	}
	e.follow(e.User, "", 0, e.now)
	e.pass(time.Second)
	e.follow(e.User, "short", 60, e.now)
	e.pass(time.Second)
	if got := results(); len(got) != 1 {
		t.Errorf("%q", got)
	}
}
