package realrules

import (
	"net/http"
	"testing"
	"time"

	"github.com/vincenttanjaya/Foretrade/api/internal/app"
	"github.com/vincenttanjaya/Foretrade/api/internal/app/apptest"
	"github.com/vincenttanjaya/Foretrade/api/internal/market/markettest"
	"github.com/vincenttanjaya/Foretrade/api/internal/plan"
	"github.com/vincenttanjaya/Foretrade/api/internal/store/storetest"
)

type env struct {
	*apptest.Env
	t *testing.T
}

func newEnv(t *testing.T) env {
	e := apptest.New(t, func(mux *http.ServeMux, d *app.Deps) {
		d.Plan = plan.New(d.DB, d.Market, d.Paper)
		Register(mux, d)
	}, apptest.Options{})
	return env{e, t}
}

func (e env) exec(sql string, args ...any) {
	e.t.Helper()
	if _, err := e.DB.Exec(e.t.Context(), sql, args...); err != nil {
		e.t.Fatal(err)
	}
}

// account is a followed one, read just now, with an ETH long of qty and the given state JSON around it.
func (e env) account(user, venue string, qty, price float64) (id string) {
	e.t.Helper()
	if err := e.DB.QueryRow(e.t.Context(), `insert into live_accounts (user_id, venue, label, address, synced_at, history, state)
		values ($1::uuid, $2, 'Main', case when $2 = 'popdex' then '0x' || $1::text else '' end, now(),
			jsonb_build_object('fills', jsonb_build_object('to', now()), 'funding', jsonb_build_object('to', now())),
			jsonb_build_object('at', now(), 'overview', '{"equity":10000}'::jsonb, 'stops', '[]'::jsonb, 'positions', case when $3::float8 = 0 then '[]'::jsonb else jsonb_build_array(jsonb_build_object(
				'venueSymbol', 'ETHUSDT', 'symbol', 'ETH', 'side', 'long', 'qty', $3::float8, 'entry', $4::float8, 'mark', $4::float8, 'leverage', 20)) end)) returning id::text`,
		user, venue, qty, price).Scan(&id); err != nil {
		e.t.Fatal(err)
	}
	return id
}

func (e env) fill(account, id, side string, ago time.Duration, qty, price float64) {
	e.t.Helper()
	e.exec(`insert into live_fills (account_id, user_id, ext_id, symbol, venue_symbol, side, qty, price, fee, fee_asset, realized_pnl, at)
		select id, user_id, $2, 'ETH', 'ETHUSDT', $3, $4, $5, 1, 'USDT', 0, now() - $6::interval from live_accounts where id = $1`, account, id, side, qty, price, ago.String())
}

func (e env) report(cookie *http.Cookie) Report {
	e.t.Helper()
	w := e.DoAs(cookie, "GET", "/api/plan/real", nil)
	if w.Code != 200 {
		e.t.Fatalf("%d %s", w.Code, w.Body)
	}
	return apptest.JSON[Report](e.t, w)
}

func find(t *testing.T, a Account, k plan.Key) plan.Finding {
	t.Helper()
	for _, f := range a.Findings {
		if f.Key == k {
			return f
		}
	}
	t.Fatalf("no %s in %+v", k, a.Findings)
	return plan.Finding{}
}

func TestRealAccountAgainstTheRules(t *testing.T) {
	e := newEnv(t)
	if r := e.report(e.Cookie); r.Accounts == nil || len(r.Accounts) != 0 || r.Rules != 0 {
		t.Errorf("nothing set up: %+v", r)
	}
	if _, err := e.Deps.Plan.Save(t.Context(), e.User, "UTC", []plan.Rule{{Key: plan.DayLoss, Mode: plan.Stop, Value: 50, Unit: "usd"}, {Key: plan.StopRequired, Mode: plan.Stop},
		{Key: plan.PositionLeverage, Mode: plan.Remind, Value: 10}, {Key: plan.Positions, Mode: plan.Remind, Value: 3}}); err != nil {
		t.Fatal(err)
	}
	price := markettest.Price("ETHUSDT")
	id := e.account(e.User, "popdex", 1, price)
	e.fill(id, "1", "buy", time.Second, 1, price+100) // opened now, $100 above where it is
	r := e.report(e.Cookie)
	if r.Rules != 4 || r.TimeZone != "UTC" || len(r.Accounts) != 1 {
		t.Fatalf("%+v", r)
	}
	a := r.Accounts[0]
	if a.Unread != "" || a.Day.Pnl == nil || *a.Day.Pnl != -101 || a.Day.Estimated || a.Week.Pnl == nil || len(a.Findings) != 4 {
		t.Fatalf("%+v", a)
	}
	for k, level := range map[plan.Key]string{plan.DayLoss: plan.Broken, plan.StopRequired: plan.Broken, plan.PositionLeverage: plan.Broken, plan.Positions: plan.Kept} {
		if f := find(t, a, k); f.Level != level {
			t.Errorf("%+v, want %s", f, level)
		}
	}

	// It is judged, never enforced: the paper account answers for itself.
	if today, err := e.Deps.Plan.Today(t.Context(), e.User); err != nil || today.Day.Hit {
		t.Errorf("the paper day %+v %v", today.Day, err)
	}
	var latches int
	if err := e.DB.QueryRow(t.Context(), "select count(*) from plan_latches").Scan(&latches); err != nil || latches != 0 {
		t.Errorf("%d latches of a real loss, %v", latches, err)
	}

	// An order that rests at a price nobody could read may be the stop.
	e.exec(`update live_accounts set state = jsonb_set(state, '{stops}', '[{"venueSymbol":"ETHUSDT","price":0}]') where id = $1`, id)
	if f := find(t, e.report(e.Cookie).Accounts[0], plan.StopRequired); f.Level != plan.Unknown {
		t.Errorf("%+v", f)
	}

	other := e.Session(storetest.User(t, e.DB))
	if r := e.report(other); len(r.Accounts) != 0 || r.Rules != 0 {
		t.Errorf("another user's: %+v", r)
	}
	if w := e.DoAs(nil, "GET", "/api/plan/real", nil); w.Code != 401 {
		t.Errorf("signed out: %d", w.Code)
	}
}

func TestWhatIsNotKnownIsNotFine(t *testing.T) {
	e := newEnv(t)
	if _, err := e.Deps.Plan.Save(t.Context(), e.User, "UTC", []plan.Rule{{Key: plan.DayLoss, Mode: plan.Stop, Value: 50, Unit: "usd"}, {Key: plan.Positions, Mode: plan.Remind, Value: 3}}); err != nil {
		t.Fatal(err)
	}
	price := markettest.Price("ETHUSDT")
	id := e.account(e.User, "popdex", 1, price)
	first := func() Account { t.Helper(); return e.report(e.Cookie).Accounts[0] }

	// Held since before today: worked back from the candles, and called an estimate.
	if a := first(); a.Day.Pnl == nil || !a.Day.Estimated {
		t.Errorf("held since yesterday: %+v", a.Day)
	}
	for name, sql := range map[string]string{
		"the candles are of something else": `state = jsonb_set(state, '{positions,0,mark}', '1')`,
		"a symbol without candles":          `state = jsonb_set(state, '{positions,0,symbol}', '"NOSUCH"')`,
		"the past is still being read":      `history = '{}'`,
	} {
		t.Run(name, func(t *testing.T) {
			e.exec("update live_accounts set "+sql+" where id = $1", id)
			if a := first(); a.Day.Pnl != nil || a.Day.Note == "" || a.Unread != "" || find(t, a, plan.DayLoss).Level != plan.Unknown || find(t, a, plan.Positions).Level != plan.Kept {
				t.Errorf("%+v", a)
			}
			e.exec("delete from live_accounts")
			id = e.account(e.User, "popdex", 1, price)
		})
	}
	for name, sql := range map[string]string{
		"not read for a while": "synced_at = now() - interval '10 minutes'", "never read": "synced_at = null", "gone": "problem = 'no_account'", "a file": "venue = 'import'",
	} {
		e.exec("update live_accounts set synced_at = now(), problem = '', venue = 'popdex' where id = $1", id)
		e.exec("update live_accounts set "+sql+" where id = $1", id)
		if a := first(); a.Unread == "" || a.Day.Pnl != nil || a.Findings == nil || len(a.Findings) != 0 {
			t.Errorf("%s: %+v", name, a)
		}
	}
}

func TestWeekIsWorkedBackFromTheFills(t *testing.T) {
	e := newEnv(t)
	price := markettest.Price("ETHUSDT")
	id := e.account(e.User, "popdex", 0, price)
	e.exec(`insert into live_funding (account_id, user_id, ext_id, symbol, venue_symbol, amount, at) select id, user_id, 'f', 'ETH', 'ETHUSDT', -3, now() from live_accounts where id = $1`, id)
	e.fill(id, "1", "buy", 2*time.Second, 2, price)
	e.fill(id, "2", "sell", time.Second, 2, price+10)
	a := e.report(e.Cookie).Accounts[0]
	if a.Week.Pnl == nil || *a.Week.Pnl < 14.999 || *a.Week.Pnl > 15.001 || a.Week.Estimated || len(a.Findings) != 0 {
		t.Errorf("%+v", a)
	}
	e.exec("update live_fills set fee_asset = 'BNB'")
	if a := e.report(e.Cookie).Accounts[0]; !a.Week.Estimated || a.Week.Note == "" {
		t.Errorf("fees in another coin: %+v", a.Week)
	}
}

// A limit reached with real money stays reached for the day, as the paper account's does, whoever was looking.
func TestARealLossLimitStaysReached(t *testing.T) {
	e := newEnv(t)
	week := plan.Rule{Key: plan.WeekLoss, Mode: plan.Remind, Value: 50, Unit: "usd"}
	if _, err := e.Deps.Plan.Save(t.Context(), e.User, "UTC", []plan.Rule{{Key: plan.DayLoss, Mode: plan.Stop, Value: 50, Unit: "usd"}, week}); err != nil {
		t.Fatal(err)
	}
	price := markettest.Price("ETHUSDT")
	id := e.account(e.User, "popdex", 1, price)
	mark := func(x float64) {
		e.exec("update live_accounts set state = jsonb_set(state, '{positions,0,mark}', to_jsonb($2::float8)) where id = $1", id, x)
	}
	latches := func() (n int) {
		t.Helper()
		if err := e.DB.QueryRow(t.Context(), "select count(*) from live_latches").Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	watch := func() {
		t.Helper()
		if err := New(e.Deps).watch(t.Context()); err != nil {
			t.Fatal(err)
		}
	}

	// The position is there before the fill that made it, so it seems held since yesterday: the loss it shows isn't one yet.
	mark(price * .98)
	if a := e.report(e.Cookie).Accounts[0]; a.Day.Pnl == nil || *a.Day.Pnl > -20 || latches() != 0 {
		t.Errorf("a fill not read yet: %+v, %d latches", a.Day, latches())
	}

	mark(price)
	e.fill(id, "1", "buy", time.Second, 1, price+100)
	watch() // nobody is looking
	if n := latches(); n != 2 {
		t.Fatalf("%d latches", n)
	}
	mark(price + 150)
	e.Deps.Plan = plan.New(e.DB, e.Deps.Market, e.Deps.Paper) // a restart
	if _, err := e.Deps.Paper.Reset(t.Context(), e.User); err != nil {
		t.Fatal(err)
	}
	a := e.report(e.Cookie).Accounts[0]
	if f := find(t, a, plan.DayLoss); *a.Day.Pnl <= 0 || f.Level != plan.Broken || f.Text != "You were down $101 earlier today, past your limit of $50.00. A limit stays reached until tomorrow." {
		t.Errorf("won back: %+v %+v", a.Day, f)
	}
	if f := find(t, a, plan.WeekLoss); f.Level != plan.Broken {
		t.Errorf("%+v", f)
	}

	// Raising the limit past the loss opens it again once the raise counts. A new time zone doesn't, and another account
	// has a day of its own.
	week.Value = 200
	if _, err := e.Deps.Plan.Save(t.Context(), e.User, "Asia/Jakarta", []plan.Rule{{Key: plan.DayLoss, Mode: plan.Stop, Value: 50, Unit: "usd"}, week}); err != nil {
		t.Fatal(err)
	}
	e.exec("update plan_rules set effective_at = now() where effective_at > now()")
	e.exec("update plan_settings set next_at = now()")
	r := e.report(e.Cookie)
	a = r.Accounts[0]
	if day, week := find(t, a, plan.DayLoss), find(t, a, plan.WeekLoss); day.Level != plan.Broken || week.Level != plan.Kept || r.TimeZone != "Asia/Jakarta" {
		t.Errorf("%+v %+v", day, week)
	}
	e.exec("update live_accounts set address = '0x1'")
	second := e.account(e.User, "popdex", 0, price)
	for _, a := range e.report(e.Cookie).Accounts {
		if f := find(t, a, plan.DayLoss); (f.Level == plan.Broken) != (a.ID == id) {
			t.Errorf("%s: %+v", a.ID, f)
		}
	}
	e.exec("delete from live_accounts where id = $1", second)

	e.exec("update live_latches set at = at - interval '1 day', until = until - interval '1 day' where key = 'dayLoss'") // tomorrow
	if f := find(t, e.report(e.Cookie).Accounts[0], plan.DayLoss); f.Level != plan.Kept {
		t.Errorf("the next day: %+v", f)
	}
	e.exec("delete from live_accounts where id = $1", id)
	if n := latches(); n != 0 {
		t.Errorf("%d latches of a removed account", n)
	}
}

// What was typed in can be a mistake, so it is judged as it stands now.
func TestAnEnteredLossDoesNotLatch(t *testing.T) {
	e := newEnv(t)
	if _, err := e.Deps.Plan.Save(t.Context(), e.User, "UTC", []plan.Rule{{Key: plan.DayLoss, Mode: plan.Stop, Value: 50, Unit: "usd"}}); err != nil {
		t.Fatal(err)
	}
	id := e.account(e.User, "manual", 0, 0)
	e.fill(id, "1", "buy", 2*time.Second, 1, 3000)
	e.fill(id, "2", "sell", time.Second, 1, 2900)
	if f := find(t, e.report(e.Cookie).Accounts[0], plan.DayLoss); f.Level != plan.Broken {
		t.Fatalf("%+v", f)
	}
	e.exec("update live_fills set price = 3000")
	if f := find(t, e.report(e.Cookie).Accounts[0], plan.DayLoss); f.Level != plan.Kept {
		t.Errorf("corrected: %+v", f)
	}
}
