package plan

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/vincenttanjaya/Foretrade/api/internal/httpx"
	"github.com/vincenttanjaya/Foretrade/api/internal/market"
	"github.com/vincenttanjaya/Foretrade/api/internal/market/markettest"
	"github.com/vincenttanjaya/Foretrade/api/internal/paper"
	"github.com/vincenttanjaya/Foretrade/api/internal/store/storetest"
)

type rig struct {
	t      *testing.T
	db     *pgxpool.Pool
	bin    *markettest.Binance
	market *market.Client
	paper  *paper.Engine
	*Service
	user string
}

func newRig(t *testing.T, mode string) *rig {
	t.Helper()
	pool, bin := storetest.Schema(t), markettest.New(t)
	m := market.NewClient(bin.URL)
	m.HyperliquidBase, m.PopdexBase = bin.URL, bin.URL
	e := paper.NewEngine(pool, m)
	r := &rig{t, pool, bin, m, e, New(pool, m, e), storetest.User(t, pool)}
	e.Guard = r.Service
	if _, err := e.ResetTo(t.Context(), r.user, mode); err != nil {
		t.Fatal(err)
	}
	return r
}

func (r *rig) price(pair string, x float64) {
	r.t.Helper()
	r.bin.SetPrice(pair, x)
	if _, err := r.market.FreshAssets(r.t.Context()); err != nil {
		r.t.Fatal(err)
	}
}

func (r *rig) rules(rules ...Rule) Settings {
	r.t.Helper()
	out, err := r.Save(r.t.Context(), r.user, "Asia/Jakarta", rules)
	if err != nil {
		r.t.Fatal(err)
	}
	return out
}

// order sends usd of symbol by hand; accept are the ticked reminders.
func (r *rig) order(side, symbol string, usd float64, stop *float64, accept ...string) (paper.Trade, error) {
	t, _, err := r.paper.Order(r.t.Context(), r.user, paper.OrderRequest{Symbol: symbol, Side: side, Notional: &usd, StopLoss: stop, Accept: accept, ByHand: true})
	return t, err
}

func (r *rig) must(side, symbol string, usd float64, stop *float64, accept ...string) paper.Trade {
	r.t.Helper()
	t, err := r.order(side, symbol, usd, stop, accept...)
	if err != nil {
		r.t.Fatal(err)
	}
	return t
}

func (r *rig) refused(err error, remind bool, rules ...string) *paper.RuleError {
	r.t.Helper()
	var no *paper.RuleError
	if !errors.As(err, &no) || no.Remind != remind || !slices.Equal(no.Rules, rules) {
		r.t.Fatalf("err = %#v, want remind=%v %v", err, remind, rules)
	}
	return no
}

func (r *rig) count(sql string) (n int) {
	r.t.Helper()
	if err := r.db.QueryRow(r.t.Context(), sql).Scan(&n); err != nil {
		r.t.Fatal(err)
	}
	return n
}

func (r *rig) age(by string) {
	r.t.Helper()
	if _, err := r.db.Exec(r.t.Context(), "update trades set created_at = created_at - $1::interval", by); err != nil {
		r.t.Fatal(err)
	}
}

func TestGuardBlocksNewRiskOnly(t *testing.T) {
	r := newRig(t, "standard")
	r.must("buy", "BTC", 10_000, nil)
	r.rules(Rule{Key: StopRequired, Mode: Stop}, Rule{Key: Positions, Mode: Stop, Value: 1})

	_, err := r.order("buy", "ETH", 1_000, nil)
	if no := r.refused(err, false, "stopRequired", "positions"); no.Msg != "No stop on ETH. Your rule is that every position has one." {
		t.Errorf("%q", no.Msg)
	}
	var invalid *paper.ValidationError
	if !errors.As(err, &invalid) { // what every automation reports as its reason
		t.Error("a RuleError is not a ValidationError")
	}
	if _, err := r.order("buy", "ETH", 1_000, p(3000), "positions", "stopRequired"); err == nil {
		t.Error("a tick went past a stop-me rule")
	}
	if n := r.count("select count(*) from trades"); n != 1 {
		t.Fatalf("%d trades after refusals", n)
	}
	r.must("sell", "BTC", 4_000, nil) // reducing without a stop
	if _, _, err := r.paper.Close(t.Context(), r.user, "BTC", "manual"); err != nil {
		t.Fatalf("closing: %v", err)
	}
	r.must("buy", "ETH", 1_000, p(3000))
	_, err = r.order("sell", "ETH", 3_000, nil) // a flip is new risk
	r.refused(err, false, "stopRequired")
	if n := r.count("select count(*) from plan_overrides"); n != 0 {
		t.Errorf("%d overrides", n)
	}
}

func TestReminderNeedsATickAndIsKept(t *testing.T) {
	r := newRig(t, "standard")
	r.rules(Rule{Key: StopRequired, Mode: Remind}, Rule{Key: Positions, Mode: Remind, Value: 1})
	r.must("buy", "BTC", 1_000, nil, "stopRequired")
	_, err := r.order("buy", "ETH", 1_000, nil, "stopRequired")
	no := r.refused(err, true, "positions")
	if no.Msg != "This would be open position number 2. Your limit is 1. Tick the reminder to go on." {
		t.Errorf("%q", no.Msg)
	}
	tr := r.must("buy", "ETH", 1_000, nil, "stopRequired", "positions")
	r.price("ETHUSDT", 3000)
	if _, _, err := r.paper.Close(t.Context(), r.user, "ETH", "manual"); err != nil {
		t.Fatal(err)
	}

	since := time.Now().Add(-time.Hour)
	got, err := r.Overrides(t.Context(), r.user, since)
	if err != nil || len(got) != 3 {
		t.Fatalf("%+v %v", got, err)
	}
	for _, o := range got {
		if !o.Ticked || (o.TradeID == tr.ID) != (o.Pnl != nil) || o.Pnl != nil && !(*o.Pnl < -240 && *o.Pnl > -260) {
			t.Errorf("%+v", o)
		}
	}
	if _, worst, err := r.broken(t.Context(), r.user, since); err != nil || worst != (Worst{Trades: 1, Broke: 1}) {
		t.Errorf("%+v %v", worst, err)
	}
	if later, _ := r.Overrides(t.Context(), r.user, time.Now().Add(time.Hour)); len(later) != 0 {
		t.Errorf("since is ignored: %+v", later)
	}
	if other, err := r.Overrides(t.Context(), storetest.User(t, r.db), since); err != nil || len(other) != 0 {
		t.Errorf("someone else's: %+v %v", other, err)
	}
	if _, err := r.paper.Reset(t.Context(), r.user); err != nil {
		t.Fatal(err)
	}
	if n := r.count("select count(*) from plan_overrides"); n != 0 {
		t.Errorf("%d overrides after a reset", n)
	}
	if rules, _ := r.Rules(t.Context(), r.user); len(rules) != 2 {
		t.Errorf("a reset must keep the rules: %+v", rules)
	}
}

// An order nobody is there to answer for: a reminder is noted, a stop-me rule
// refuses; autopilots and copy plans answer to the daily limit alone.
func TestGuardByWhoPlacesIt(t *testing.T) {
	r := newRig(t, "standard")
	place := func(source string) error {
		_, _, err := r.paper.Order(t.Context(), r.user, paper.OrderRequest{Symbol: "BTC", Side: "buy", Notional: p(1_000), Source: source})
		return err
	}
	r.rules(Rule{Key: StopRequired, Mode: Remind}, Rule{Key: PositionLeverage, Mode: Stop, Value: 1})
	if err := place("alert"); err != nil {
		t.Fatal(err)
	}
	if got, _ := r.Overrides(t.Context(), r.user, time.Now().Add(-time.Hour)); len(got) != 1 || got[0].Ticked || got[0].Key != StopRequired {
		t.Errorf("%+v", got)
	}
	r.rules(Rule{Key: StopRequired, Mode: Stop})
	r.refused(place("alert"), false, "stopRequired")
	for _, source := range []string{"autopilot", "copy"} {
		if err := place(source); err != nil {
			t.Errorf("%s: %v", source, err)
		}
	}
	r.rules(Rule{Key: StopRequired, Mode: Stop}, Rule{Key: DayLoss, Mode: Stop, Value: 1, Unit: "usd"})
	r.price("BTCUSDT", 90_000)
	for _, source := range []string{"autopilot", "copy", "alert"} {
		r.refused(place(source), false, map[bool][]string{true: {"dayLoss", "stopRequired"}, false: {"dayLoss"}}[source == "alert"]...)
	}
	r.rules(Rule{Key: DayLoss, Mode: Remind, Value: 1, Unit: "usd"}) // looser: waits until tomorrow
	r.refused(place("autopilot"), false, "dayLoss")
}

func TestDailyLimitFromYesterdaysClose(t *testing.T) {
	r := newRig(t, "standard")
	r.must("buy", "BTC", 50_000, nil)
	r.age("48 hours")
	r.price("BTCUSDT", 95_000) // the candles still say 100,000: about 2,500 down today
	set := r.rules(Rule{Key: DayLoss, Mode: Stop, Value: 2, Unit: "pct"}, Rule{Key: WeekLoss, Mode: Remind, Value: 50, Unit: "pct"})
	if len(set.Rules) != 2 || len(set.Pending) != 0 {
		t.Fatalf("%+v", set)
	}
	_, err := r.order("buy", "ETH", 1_000, p(3000))
	if no := r.refused(err, false, "dayLoss"); !strings.HasPrefix(no.Msg, "You are down $2,4") && !strings.HasPrefix(no.Msg, "You are down $2,5") {
		t.Errorf("%q", no.Msg)
	}
	st, err := r.State(t.Context(), r.user)
	if err != nil || st.Day == nil || !(st.Day.Change < -2_400 && st.Day.Change > -2_600) || !(st.Day.From < 100_000 && st.Day.From > 99_900) {
		t.Fatalf("%+v %+v %v", st, st.Day, err)
	}
	if n := r.count("select count(*) from plan_baselines"); n < 1 {
		t.Errorf("%d baselines", n)
	}
	today, err := r.Today(t.Context(), r.user)
	if err != nil || !today.Day.Hit || today.Day.Mode != Stop || today.Day.LimitUsd == nil || today.TimeZone != "Asia/Jakarta" || !slices.Equal(today.Unstopped, []string{"BTC"}) {
		t.Errorf("%+v %v", today, err)
	}
	if _, _, err := r.paper.Close(t.Context(), r.user, "BTC", "manual"); err != nil {
		t.Fatalf("a hit limit holds up a close: %v", err)
	}
	// A new account starts from its own balance, not from the old one's yesterday.
	if _, err := r.paper.Reset(t.Context(), r.user); err != nil {
		t.Fatal(err)
	}
	r.must("buy", "ETH", 1_000, p(3000))
	if st, err = r.State(t.Context(), r.user); err != nil || st.Day.From != paper.StartingBalance {
		t.Errorf("%+v %v", st.Day, err)
	}
}

// A candle that can't be read makes the limit unknown, says so, and lets the order through.
func TestUnknownDayDoesNotBlock(t *testing.T) {
	r := newRig(t, "standard")
	r.must("buy", "NVDA", 50_000, nil)
	r.age("480 hours") // the week began with it too
	r.rules(Rule{Key: DayLoss, Mode: Stop, Value: 0.1, Unit: "pct"})
	r.price("xyz:NVDA", 200)
	r.bin.SetCandleRows("xyz:NVDA", []map[string]any{})
	got, err := r.CheckOrder(t.Context(), r.user, OrderCheck{Symbol: "ETH", Side: "buy", Notional: p(1_000)})
	if err != nil {
		t.Fatal(err)
	}
	if l := line(t, got.Verdict, DayLoss); l.Level != Unknown || got.Level != OK {
		t.Fatalf("%+v", got)
	}
	if _, err := r.order("buy", "ETH", 1_000, nil); err != nil {
		t.Fatal(err)
	}
	if n := r.count("select count(*) from plan_baselines"); n != 0 {
		t.Errorf("%d baselines from no data", n)
	}
}

func TestCoolDown(t *testing.T) {
	r := newRig(t, "standard")
	lose := func(symbol, pair string, source string) {
		t.Helper()
		before := markettest.Price(pair)
		r.price(pair, before)
		if _, _, err := r.paper.Order(t.Context(), r.user, paper.OrderRequest{Symbol: symbol, Side: "buy", Notional: p(1_000), Source: source}); err != nil {
			t.Fatal(err)
		}
		r.price(pair, before*0.9)
		if _, _, err := r.paper.Close(t.Context(), r.user, symbol, source); err != nil {
			t.Fatal(err)
		}
	}
	r.rules(Rule{Key: CoolDown, Mode: Stop, Value: 60, Losses: 2})
	lose("BTC", "BTCUSDT", "manual")
	lose("ETH", "ETHUSDT", "autopilot") // not the person's
	if _, err := r.order("buy", "SOL", 1_000, nil); err != nil {
		t.Fatal(err)
	}
	r.price("SOLUSDT", 150)
	if _, _, err := r.paper.Close(t.Context(), r.user, "SOL", "manual"); err != nil {
		t.Fatal(err)
	}
	_, err := r.order("buy", "SOL", 1_000, nil)
	if no := r.refused(err, false, "coolDown"); no.Msg != "2 losing trades in a row. Your cool-down ends in 60 minutes." {
		t.Errorf("%q", no.Msg)
	}
	if today, err := r.Today(t.Context(), r.user); err != nil || today.CoolDownUntil == nil || today.LosingStreak != 2 {
		t.Errorf("%+v %v", today, err)
	}
	r.age("61 minutes")
	r.must("buy", "SOL", 1_000, nil)
}

func TestMovingAStopAway(t *testing.T) {
	r := newRig(t, "perp")
	r.rules(Rule{Key: StopRequired, Mode: Stop}, Rule{Key: RiskPerTrade, Mode: Stop, Value: 1}, Rule{Key: OpenRisk, Mode: Remind, Value: 0.1})
	r.must("buy", "BTC", 10_000, p(95_000), "openRisk")
	mux := http.NewServeMux()
	r.paper.Register(mux, r.signedIn)
	patch := func(body string) *httptest.ResponseRecorder {
		q := httptest.NewRequest("PATCH", "/api/portfolio/positions/BTC", strings.NewReader(body))
		q.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, q)
		return w
	}
	for body, want := range map[string]string{
		`{"stopLoss":null}`:  "No stop on BTC. Your rule is that every position has one.",
		`{"stopLoss":80000}`: "This position loses $2,0",
	} {
		if w := patch(body); w.Code != 409 || !strings.Contains(w.Body.String(), "rule_blocked") || !strings.Contains(w.Body.String(), want) {
			t.Errorf("%s: %d %s", body, w.Code, w.Body)
		}
	}
	for _, body := range []string{`{"stopLoss":97000}`, `{"stopLoss":94000}`, `{"takeProfit":120000}`} { // closer; away but within 1%; the target
		if w := patch(body); w.Code != 200 {
			t.Errorf("%s: %d %s", body, w.Code, w.Body)
		}
	}
}

func (r *rig) signedIn(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) {
		next.ServeHTTP(w, q.WithContext(httpx.WithUser(q.Context(), r.user)))
	})
}

func TestLooseningWaitsForTomorrow(t *testing.T) {
	r := newRig(t, "standard")
	now := time.Date(2026, 12, 23, 10, 0, 0, 0, time.UTC) // 17:00 in Jakarta
	r.now = func() time.Time { return now }
	tomorrow := time.Date(2026, 12, 23, 17, 0, 0, 0, time.UTC)
	risk := func(mode string, x float64) Rule { return Rule{Key: RiskPerTrade, Mode: mode, Value: x, Unit: "pct"} }
	inForce := func(want float64) {
		t.Helper()
		got, err := r.Rules(t.Context(), r.user)
		if err != nil || want == 0 && len(got) != 0 || want != 0 && (len(got) != 1 || got[0].Value != want) {
			t.Fatalf("in force: %+v %v, want %g", got, err, want)
		}
	}
	r.rules(risk(Stop, 1))
	inForce(1)
	s := r.rules(risk(Stop, 3))
	if len(s.Pending) != 1 || s.Pending[0].Rule == nil || s.Pending[0].Rule.Value != 3 || !s.Pending[0].At.Equal(tomorrow) || s.Rules[0].Value != 1 {
		t.Fatalf("%+v", s)
	}
	now = now.Add(time.Hour)
	if s = r.rules(risk(Stop, 3)); len(s.Pending) != 1 || r.count("select count(*) from plan_rules") != 2 {
		t.Errorf("asked again: %+v", s)
	}
	s = r.rules() // off, which waits as well
	if len(s.Pending) != 1 || s.Pending[0].Rule != nil {
		t.Errorf("%+v", s)
	}
	inForce(1)
	if s = r.rules(risk(Stop, 1)); len(s.Pending) != 0 { // back as it was: nothing waits
		t.Errorf("%+v", s)
	}
	r.rules(risk(Stop, 3))
	if s = r.rules(risk(Stop, 0.5)); len(s.Pending) != 0 { // tighter counts now, and drops what waited
		t.Errorf("%+v", s)
	}
	inForce(0.5)
	r.rules(risk(Stop, 3))
	now = tomorrow
	inForce(3)
	now = now.Add(time.Minute)
	r.rules(risk(Remind, 3)) // Stop me → remind me waits too
	now = now.Add(24 * time.Hour)
	r.rules() // a reminder goes at once
	inForce(0)
}

func TestTheDayCannotBeMovedToEscape(t *testing.T) {
	r := newRig(t, "standard")
	now := time.Date(2026, 12, 23, 10, 0, 0, 0, time.UTC)
	r.now = func() time.Time { return now }
	limit := Rule{Key: DayLoss, Mode: Stop, Value: 3, Unit: "pct"}
	save := func(zone string, rules ...Rule) Settings {
		t.Helper()
		s, err := r.Save(t.Context(), r.user, zone, rules)
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	if s, err := r.Settings(t.Context(), r.user); err != nil || s.TimeZone != "" || len(s.Rules) != 0 || len(s.Suggested) != len(Keys) {
		t.Fatalf("nothing is on by default: %+v %v", s, err)
	}
	if s := save("Asia/Jakarta"); s.TimeZone != "Asia/Jakarta" {
		t.Fatalf("%+v", s)
	}
	if s := save("Asia/Tokyo", limit); s.TimeZone != "Asia/Tokyo" || s.NextTimeZone != nil { // no limit was on yet
		t.Fatalf("%+v", s)
	}
	s := save("Pacific/Kiritimati", limit) // where it is tomorrow already
	if s.TimeZone != "Asia/Tokyo" || s.NextTimeZone == nil || s.NextTimeZone.TimeZone != "Pacific/Kiritimati" || !s.NextTimeZone.At.Equal(time.Date(2026, 12, 23, 15, 0, 0, 0, time.UTC)) {
		t.Fatalf("%+v %+v", s, s.NextTimeZone)
	}
	if s := save("Pacific/Kiritimati", limit); s.NextTimeZone == nil {
		t.Errorf("asked again: %+v", s)
	}
	if s := save("Asia/Tokyo", limit); s.NextTimeZone != nil {
		t.Errorf("taken back: %+v", s)
	}
	save("Pacific/Kiritimati", limit)
	now = now.Add(24 * time.Hour)
	if s, _ := r.Settings(t.Context(), r.user); s.TimeZone != "Pacific/Kiritimati" || s.NextTimeZone != nil {
		t.Errorf("%+v", s)
	}
}

// Two orders at the same moment can't both take the last allowed position, and
// two saves can't leave half of each.
func TestRaces(t *testing.T) {
	r := newRig(t, "standard")
	r.rules(Rule{Key: Positions, Mode: Stop, Value: 1})
	var wg sync.WaitGroup
	for _, sym := range []string{"BTC", "ETH", "SOL", "BNB"} {
		wg.Go(func() { r.order("buy", sym, 1_000, nil) })
	}
	wg.Wait()
	if n := r.count("select count(*) from positions"); n != 1 {
		t.Errorf("%d positions", n)
	}
	for i := range 8 {
		wg.Go(func() {
			x := float64(i%2 + 1)
			if _, err := r.Save(context.Background(), r.user, "UTC", []Rule{{Key: RiskPerTrade, Mode: Remind, Value: x}, {Key: OpenRisk, Mode: Remind, Value: x}}); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	s, err := r.Settings(t.Context(), r.user)
	risk, open := find(s.Rules, RiskPerTrade), find(s.Rules, OpenRisk)
	if err != nil || risk == nil || open == nil || risk.Value != open.Value {
		t.Errorf("%+v %v", s, err)
	}
}

type calendar map[string]*Earnings

func (c calendar) NextEarnings(_ context.Context, symbol string, _ time.Time) (*Earnings, error) {
	e, ok := c[symbol]
	if !ok {
		return nil, errors.New("no such company")
	}
	return e, nil
}

func TestEarningsAndCorrelation(t *testing.T) {
	r := newRig(t, "standard")
	r.must("buy", "BTC", 1_000, nil)
	r.rules(Rule{Key: EarningsGap, Mode: Stop, Value: 24}, Rule{Key: Correlated, Mode: Stop, Value: 1})
	check := func(symbol string) Answer {
		t.Helper()
		got, err := r.CheckOrder(t.Context(), r.user, OrderCheck{Symbol: symbol, Side: "buy", Notional: p(1_000)})
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	if l := line(t, check("NVDA").Verdict, EarningsGap); l.Level != Unknown { // no calendar
		t.Errorf("%+v", l)
	}
	r.Events = calendar{"NVDA": {At: time.Now().Add(5 * time.Hour)}, "AAPL": {}}
	for symbol, want := range map[string]string{"NVDA": Blocked, "AAPL": OK, "TSLA": Unknown} {
		if l := line(t, check(symbol).Verdict, EarningsGap); l.Level != want {
			t.Errorf("%s: %+v, want %s", symbol, l, want)
		}
	}
	if v := check("ETH"); len(v.Lines) != 1 || v.Level != Blocked || v.Lines[0].Key != Correlated { // the fake's coins move as one; coins don't report
		t.Errorf("%+v", v)
	}
	r.bin.Down("SOLUSDT", true)
	r.bin.Down("xyz:TSLA", true)
	_, err := r.order("buy", "ETH", 1_000, nil)
	if no := r.refused(err, false, "correlated"); !strings.HasPrefix(no.Msg, "ETH moves with BTC. Together they would be 2%") {
		t.Errorf("%q", no.Msg)
	}
}

func TestEndpoints(t *testing.T) {
	r := newRig(t, "perp")
	mux := http.NewServeMux()
	r.Register(mux, r.signedIn)
	call := func(method, path, body string, status int) (out map[string]any) {
		t.Helper()
		q := httptest.NewRequest(method, path, strings.NewReader(body))
		q.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, q)
		if w.Code != status {
			t.Fatalf("%s %s %s: %d %s", method, path, body, w.Code, w.Body)
		}
		if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
			t.Fatal(err)
		}
		return out
	}
	for _, body := range []string{``, `{}`, `{"timeZone":"Asia/Jakarta"}`, `{"timeZone":"Nowhere/At-all","rules":[]}`, `{"timeZone":"","rules":[]}`,
		`{"timeZone":"UTC","rules":[{"key":"luck","mode":"stop","value":1}]}`, `{"timeZone":"UTC","rules":[{"key":"dayLoss","mode":"stop","value":0}]}`} {
		call("PUT", "/api/plan/rules", body, 400)
	}
	call("PUT", "/api/plan/rules", `{"timeZone":"UTC","rules":[{"key":"dayLoss","mode":"stop","value":500,"unit":"usd"},{"key":"riskPerTrade","mode":"remind","value":1}]}`, 200)
	if got := call("GET", "/api/plan/rules", "", 200); len(got["rules"].([]any)) != 2 || len(got["pending"].([]any)) != 0 || got["nextTimeZone"] != nil {
		t.Errorf("%v", got)
	}
	for _, body := range []string{`{}`, `{"symbol":"NOPE","side":"buy","notional":100}`, `{"symbol":"BTC","side":"up","notional":100}`, `{"symbol":"BTC","side":"buy"}`,
		`{"symbol":"BTC","side":"buy","notional":100,"qty":1}`, `{"symbol":"BTC","side":"buy","notional":-1}`, `{"symbol":"BTC","side":"buy","notional":100,"stopLoss":0}`, `{"symbol":"BTC","side":"buy","notional":100,"leverage":1000}`} {
		call("POST", "/api/plan/check", body, 400)
	}
	got := call("POST", "/api/plan/check", `{"symbol":"BTC","side":"buy","notional":50000,"stopLoss":95000,"leverage":20}`, 200)
	if got["level"] != Careful || got["rules"] != 2.0 || got["fits"] != true || len(got["lines"].([]any)) < 2 {
		t.Errorf("%v", got)
	}
	if n := r.count("select count(*) from trades"); n != 0 {
		t.Errorf("a check placed %d trades", n)
	}
	for _, body := range []string{`{"symbol":"NOPE","side":"buy","riskPct":1}`, `{"symbol":"BTC","side":"?","riskPct":1}`, `{"symbol":"BTC","side":"buy","riskPct":0,"stopLoss":90000}`,
		`{"symbol":"BTC","side":"buy","riskPct":1,"stopLoss":110000}`, `{"symbol":"BTC","side":"buy","riskPct":1,"stopLoss":90000,"equity":-5}`} {
		call("POST", "/api/plan/size", body, 400)
	}
	if got = call("POST", "/api/plan/size", `{"symbol":"BTC","side":"buy","riskPct":1,"leverage":20}`, 200); got["size"] != nil || len(got["stops"].([]any)) != 3 || got["range"] == nil {
		t.Errorf("%v", got)
	}
	// The sized order fills, and loses 1% of the equity when its stop is hit.
	size := call("POST", "/api/plan/size", `{"symbol":"BTC","side":"buy","riskPct":1,"stopLoss":95000,"leverage":20}`, 200)["size"].(map[string]any)
	if size["fits"] != true || size["liquidated"] != false || !near(size["riskUsd"].(float64), 1000) {
		t.Errorf("%v", size)
	}
	r.must("buy", "BTC", size["notional"].(float64), p(95_000))
	r.price("BTCUSDT", 95_000)
	if _, pf, err := r.paper.Close(t.Context(), r.user, "BTC", "manual"); err != nil || pf.Equity < 98_999 || pf.Equity > 99_001 {
		t.Errorf("equity after the stop: %v %v", pf.Equity, err)
	}
	// Someone's own account elsewhere, isolated.
	own := call("POST", "/api/plan/size", `{"symbol":"NVDA","side":"buy","riskPct":1,"entry":200,"stopLoss":188,"leverage":20,"equity":2500,"feePct":0,"margin":"isolated"}`, 200)
	if own["equity"] != 2500.0 || own["size"].(map[string]any)["liquidated"] != true {
		t.Errorf("%v", own)
	}
	call("GET", "/api/plan/overrides?days=0", "", 400)
	call("GET", "/api/plan/overrides?days=abc", "", 400)
	if got = call("GET", "/api/plan/overrides", "", 200); got["days"] != 90.0 || got["worst"].(map[string]any)["trades"] != 1.0 {
		t.Errorf("%v", got)
	}
	call("GET", "/api/plan/today", "", 200)

	r.bin.Down("", true)
	other := market.NewClient(r.bin.URL) // nothing cached
	other.HyperliquidBase, other.PopdexBase = r.bin.URL, r.bin.URL
	dead := New(r.db, other, paper.NewEngine(r.db, other))
	mux = http.NewServeMux()
	dead.Register(mux, r.signedIn)
	if got = call("POST", "/api/plan/size", `{"symbol":"BTC","side":"buy","riskPct":1}`, 502); got["error"].(map[string]any)["code"] != "upstream" {
		t.Errorf("%v", got)
	}
	call("GET", "/api/plan/rules", "", 200) // the rules don't need the market
}
