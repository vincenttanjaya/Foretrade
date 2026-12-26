package calendar

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/vincenttanjaya/Foretrade/api/internal/app"
	"github.com/vincenttanjaya/Foretrade/api/internal/app/apptest"
	"github.com/vincenttanjaya/Foretrade/api/internal/plan"
	"github.com/vincenttanjaya/Foretrade/api/internal/store/storetest"
	"github.com/vincenttanjaya/Foretrade/api/internal/yahoo"
)

type env struct {
	*apptest.Env
	s   *Service
	now time.Time
}

// setup serves the calendar as of 25 December 2026, noon UTC, a Friday.
func setup(t *testing.T, change func(*app.Deps)) *env {
	e := &env{now: instant("2026-12-25T12:00:00Z")}
	e.Env = apptest.New(t, func(mux *http.ServeMux, d *app.Deps) {
		d.EarningsDates = true
		if change != nil {
			change(d)
		}
		e.s = New(d)
		e.s.pace = time.Nanosecond
		e.s.clock = func() time.Time { return e.now }
		e.s.Register(mux)
	}, apptest.Options{})
	return e
}

// chart is a year and a half of closes up to 24 December 2026: 100 every day,
// and jump more (a fraction) from the trading day after each of days on.
func chart(symbol string, jump float64, days ...string) yahoo.Chart {
	c := yahoo.Chart{Meta: yahoo.Meta{Symbol: symbol, Currency: "USD", InstrumentType: "EQUITY", Timezone: "America/New_York"}, Range: "5y", Interval: "1d"}
	price := 100.0
	for d := date("2025-06-02"); !d.After(date("2026-12-24")); d = d.AddDate(0, 0, 1) {
		if d.Weekday() == time.Saturday || d.Weekday() == time.Sunday {
			continue
		}
		for _, x := range days {
			if addDays(x, 1) == d.Format(time.DateOnly) {
				price *= 1 + jump
			}
		}
		c.Bars = append(c.Bars, yahoo.Bar{T: d.Add(15 * time.Hour), O: price, H: price, L: price, C: price})
	}
	return c
}

var nvda = []string{"2025-08-27", "2025-11-19", "2026-02-25", "2026-05-27", "2026-08-26", "2026-11-18"}

// closeOf is 21:05 UTC: after New York's close all year.
func closeOf(days ...string) []time.Time {
	out := make([]time.Time, len(days))
	for i, d := range days {
		out[i] = date(d).Add(21*time.Hour + 5*time.Minute)
	}
	return out
}

func (e *env) get(t *testing.T, path string) Calendar {
	t.Helper()
	res := e.Do("GET", path, nil)
	if res.Code != http.StatusOK {
		t.Fatalf("%s: %d %s", path, res.Code, res.Body)
	}
	var c Calendar
	if err := json.Unmarshal(res.Body.Bytes(), &c); err != nil {
		t.Fatal(err)
	}
	return c
}

func ids(c Calendar) string {
	var out []string
	for _, e := range c.Events {
		out = append(out, e.ID)
	}
	return strings.Join(out, " ")
}

func (e *env) hold(t *testing.T, symbol string) {
	t.Helper()
	if _, err := e.DB.Exec(context.Background(), "insert into positions (user_id, symbol, qty, avg_price) values ($1, $2, 1, 100)", e.User, symbol); err != nil {
		t.Fatal(err)
	}
}

func TestEarningsJobAndPage(t *testing.T) {
	e := setup(t, nil)
	ctx := context.Background()
	e.Yahoo.Set(chart("NVDA", 0.07, nvda...))
	e.Yahoo.SetReports("NVDA", closeOf(append(nvda, "2026-12-30")...)...) // Yahoo lists the next one
	e.Yahoo.Set(chart("TSM", 0.05))
	e.Yahoo.SetReports("TSM", closeOf("2025-10-16", "2026-01-15", "2026-04-16", "2026-07-16", "2026-10-15")...)
	e.Yahoo.Set(chart("MSFT", 0.05)) // Yahoo knows it and sends no dates
	index := chart("^GSPC", 0)
	index.Meta.InstrumentType = "INDEX"
	for i := range index.Bars {
		index.Bars[i].C = 5000 * (1 + 0.01*float64(i%2)) // up 1%, down 0.99%, in turn
	}
	e.Yahoo.Set(index)
	if _, err := e.s.refresh(ctx); err != nil {
		t.Fatal(err)
	}

	c := e.get(t, "/api/calendar?from=2026-12-25&to=2027-01-15&symbols=nvda,TSM,MSFT,BTC,NOPE")
	want := "holiday:2026-12-25 earnings:NVDA:2026-12-30 fomcMinutes:2026-12-30 halfDay:2026-12-31 holiday:2026-12-31 holiday:2027-01-01"
	if got := ids(c); !strings.HasPrefix(got, "holiday:2026-12-25 fomcMinutes:2026-12-30 earnings:NVDA:2026-12-30") || !strings.Contains(got, "earnings:TSM:~2026-01-15") {
		t.Errorf("events: %s\nwant about: %s", got, want)
	}
	for _, x := range c.Events {
		switch x.ID {
		case "earnings:NVDA:2026-12-30":
			if x.When != After || !x.At.Equal(instant("2026-12-30T21:00:00Z")) || x.Certainty != Listed {
				t.Errorf("NVDA: %+v", x)
			}
			if m := x.Moves; m == nil || m.N != 6 || m.MedianPct != 7 || m.Over != 1 || m.Of != "NVDA" {
				t.Errorf("NVDA moved %+v", m)
			}
			// Nothing held: what the most leverage PopDEX gives comes to.
			if l := x.Liquidation; l == nil || l.Held != "" || l.Leverage != 20 || l.Pct < 1.5 || l.Pct > 2.5 {
				t.Errorf("liquidation %+v", l)
			}
		case "earnings:TSM:~2026-01-15":
			if x.Certainty != Estimated || x.Day != "2027-01-14" || x.From != "2027-01-11" || x.To != "2027-01-17" || x.When != AllDay {
				t.Errorf("TSM: %+v", x)
			}
		case "fomcMinutes:2026-12-30":
			if x.Moves == nil || x.Moves.Of != "S&P 500" || x.Moves.N != 7 || x.Moves.MedianPct < 0.98 || x.Moves.MedianPct > 1.01 {
				t.Errorf("the index moved %+v", x.Moves)
			}
		}
	}
	states := map[string]Report{}
	for _, r := range c.Reports {
		states[r.Symbol] = r
	}
	if len(states) != 3 || states["NVDA"].State != Listed || states["TSM"].State != Estimated || states["MSFT"].State != Unknown || states["MSFT"].Event != nil {
		t.Errorf("reports %+v", states)
	}
	if why := states["MSFT"].Why; why != "No source Foretrade reads lists the next report." {
		t.Errorf("MSFT: %q", why)
	}
	if len(c.Missing) != 0 {
		t.Errorf("missing %+v", c.Missing)
	}
	// Past the last known meeting the page names what it can't show.
	far := e.get(t, "/api/calendar?from=2028-01-10&to=2028-02-10&symbols=")
	if !slices.ContainsFunc(far.Missing, func(m Gap) bool { return m.Title == "Bank of Korea decision" }) {
		t.Errorf("missing in 2028: %+v", far.Missing)
	}

	// Yahoo drops the date it listed: the calendar falls back to the estimate.
	e.now = e.now.Add(21 * time.Hour)
	e.Yahoo.SetReports("NVDA", closeOf(nvda...)...)
	if _, err := e.s.refresh(ctx); err != nil {
		t.Fatal(err)
	}
	if r, err := e.s.NextEarnings(ctx, "NVDA"); err != nil || r.State != Estimated || r.Event.Day != "2027-02-24" {
		t.Errorf("after the date went: %+v %v", r, err)
	}
	// And sends nothing at all: what is known of the past stays.
	e.now = e.now.Add(4 * 24 * time.Hour)
	e.Yahoo.SetReports("NVDA")
	if _, err := e.s.refresh(ctx); err != nil {
		t.Fatal(err)
	}
	if r, _ := e.s.NextEarnings(ctx, "NVDA"); r.State != Estimated {
		t.Errorf("after an empty answer: %+v", r)
	}
}

func TestJobReadsWhatIsDue(t *testing.T) {
	e := setup(t, nil)
	ctx := context.Background()
	e.hold(t, "NVDA")
	e.Yahoo.Set(chart("NVDA", 0.07))
	e.Yahoo.SetErr("TSM", &yahoo.UnavailableError{Symbol: "TSM", Reason: "HTTP 500"})
	n, err := e.s.refresh(ctx)
	if err != nil || n < 50 {
		t.Fatalf("%d companies, %v", n, err)
	}
	var problem string
	if err := e.DB.QueryRow(ctx, "select problem from earnings_reads where symbol = 'TSM' and read_at is null").Scan(&problem); err != nil || problem == "" {
		t.Errorf("TSM: %q %v", problem, err)
	}
	if n, _ := e.s.refresh(ctx); n != 0 {
		t.Errorf("%d read again at once", n)
	}
	e.now = e.now.Add(31 * time.Minute)
	if n, _ := e.s.refresh(ctx); n != 1 { // the one that was never read
		t.Errorf("%d read after half an hour", n)
	}
	if _, err := e.DB.Exec(ctx, "update earnings_reads set read_at = tried_at - interval '1 day' where symbol = 'TSM'"); err != nil {
		t.Fatal(err)
	}
	for wait, want := range map[time.Duration]int{2 * time.Hour: 0, 4 * time.Hour: 1} { // one whose dates are known has time
		from := e.now
		e.now = from.Add(wait)
		if n, _ := e.s.refresh(ctx); n != want {
			t.Errorf("%d read again after %s", n, wait)
		}
		e.now = from
	}
	if _, err := e.DB.Exec(ctx, "update earnings_reads set read_at = null where symbol = 'TSM'"); err != nil {
		t.Fatal(err)
	}
	e.s.forget()
	for off, why := range map[string]string{"NVDA": "No source", "TSM": "could not be read"} {
		if r, err := e.s.NextEarnings(ctx, off); err != nil || r.State != Unknown || !strings.Contains(r.Why, why) {
			t.Errorf("%s: %+v %v", off, r, err)
		}
	}
	for sym, why := range map[string]string{"BTC": "not a company", "QQQ": "a fund"} {
		if r, err := e.s.NextEarnings(ctx, sym); err != nil || r.State != None || !strings.Contains(r.Why, why) {
			t.Errorf("%s: %+v %v", sym, r, err)
		}
	}
	if _, err := e.s.NextEarnings(ctx, "NOPE"); err != app.ErrNotFound {
		t.Errorf("an unknown symbol: %v", err)
	}
}

// A US company's own filings win over Yahoo's dates and say which side of the day.
func TestSECFilings(t *testing.T) {
	form, filed, period, accepted, items := []string{}, []string{}, []string{}, []string{}, []string{}
	for _, q := range [][2]string{{"2025-08-27", "2025-07-27"}, {"2025-11-19", "2025-10-26"}, {"2026-02-25", "2026-01-25"}, {"2026-05-27", "2026-04-26"}, {"2026-08-26", "2026-07-26"}, {"2026-11-18", "2026-10-25"}} {
		form, items = append(form, "10-Q", "8-K"), append(items, "", "2.02,9.01")
		filed, period = append(filed, q[0], q[0]), append(period, q[1], q[0])
		accepted = append(accepted, q[0]+"T16:40:00.000Z", q[0]+"T16:21:00.000Z")
	}
	sec := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/files/company_tickers.json":
			fmt.Fprint(w, `{"0":{"cik_str":1045810,"ticker":"NVDA","title":"NVIDIA CORP"}}`)
		case r.URL.Path == "/submissions/CIK0001045810.json":
			json.NewEncoder(w).Encode(map[string]any{"filings": map[string]any{"recent": map[string]any{"form": form, "filingDate": filed,
				"reportDate": period, "acceptanceDateTime": accepted, "items": items}}})
		default:
			http.NotFound(w, r)
		}
	}))
	defer sec.Close()
	e := setup(t, func(d *app.Deps) { d.SECUserAgent, d.SECBase = "Test desk desk@example.com", sec.URL })
	e.Yahoo.Set(chart("NVDA", 0.07, nvda...))
	e.Yahoo.SetReports("NVDA", date("2026-11-19").Add(5*time.Hour)) // a day off, no hour
	if _, err := e.s.refresh(context.Background()); err != nil {
		t.Fatal(err)
	}
	r, err := e.s.NextEarnings(context.Background(), "NVDA")
	if err != nil || r.State != Estimated || r.Event.Day != "2027-02-24" || !strings.Contains(r.Why, "after the market closes") {
		t.Fatalf("%+v %v", r, err)
	}
	if m := r.Event.Moves; m == nil || m.N != 6 || m.MedianPct != 7 {
		t.Errorf("moves %+v", m)
	}
	c := e.get(t, "/api/calendar?from=2026-11-18&to=2026-11-19&symbols=NVDA")
	if got := ids(c); got != "fomcMinutes:2026-11-18 earnings:NVDA:2026-11-18" {
		t.Errorf("the past: %s", got)
	} else if x := c.Events[1]; x.Certainty != Published || x.When != After {
		t.Errorf("%+v", x)
	}
}

func TestOwnDate(t *testing.T) {
	e := setup(t, nil)
	other := e.Session(storetest.User(t, e.DB))
	e.hold(t, "NVDA")
	set := func(path, body string) int {
		return e.Do("PUT", "/api/calendar/earnings/"+path, json.RawMessage(body)).Code
	}
	for body, want := range map[string]int{
		`{"day":"2027-01-06","session":"after"}`:  200,
		`{"day":"2026-12-24","session":""}`:       400, // past
		`{"day":"2028-06-01"}`:                    400,
		`{"day":"soon"}`:                          400,
		`{"day":"2027-01-06","session":"midday"}`: 400,
		`[]`: 400,
	} {
		if got := set("nvda", body); got != want {
			t.Errorf("%s: %d", body, got)
		}
	}
	if set("BTC", `{"day":"2027-01-06"}`) != 404 || set("NOPE", `{"day":"2027-01-06"}`) != 404 {
		t.Error("a date for something that never reports")
	}
	if got := set("NVDA", `{"day":"2027-01-06","session":"after"}`); got != 200 {
		t.Fatal(got)
	}
	c := e.get(t, "/api/calendar?mine=true")
	if len(c.Reports) != 1 || c.Reports[0].State != Yours || !strings.Contains(ids(c), "earnings:NVDA:2027-01-06") || len(c.Holding) != 1 {
		t.Errorf("mine: %+v %s", c.Reports, ids(c))
	}
	for _, x := range c.Events {
		if x.Kind == Earnings && !x.Mine {
			t.Errorf("not marked as mine: %+v", x)
		}
	}
	// Nobody else sees it, and it doesn't speak for the trading rules.
	req := httptest.NewRequest("GET", "/api/calendar?symbols=NVDA", nil)
	req.AddCookie(other)
	rec := httptest.NewRecorder()
	e.Mux.ServeHTTP(rec, req)
	if rec.Code != 200 || strings.Contains(rec.Body.String(), "2027-01-06") || strings.Contains(rec.Body.String(), `"holding":["NVDA"]`) {
		t.Errorf("another user sees %d %s", rec.Code, rec.Body)
	}
	if e.Do("DELETE", "/api/calendar/earnings/NVDA", nil).Code != 200 || e.get(t, "/api/calendar?symbols=NVDA").Reports[0].State != Unknown {
		t.Error("the date outlived its deletion")
	}
}

func TestBadQueriesAndSignedOut(t *testing.T) {
	e := setup(t, nil)
	for _, q := range []string{"from=2027", "to=x", "from=2027-01-10&to=2027-01-09", "from=2027-01-01&to=2027-06-01", "mine=maybe",
		"symbols=" + strings.Repeat("A,", 61)} {
		if res := e.Do("GET", "/api/calendar?"+q, nil); res.Code != 400 {
			t.Errorf("%s: %d", q, res.Code)
		}
	}
	if res := e.Do("PUT", "/api/calendar/reminders", json.RawMessage(`{}`)); res.Code != 400 {
		t.Errorf("a switch without a position: %d", res.Code)
	}
	for _, r := range [][2]string{{"GET", "/api/calendar"}, {"PUT", "/api/calendar/reminders"}, {"PUT", "/api/calendar/earnings/NVDA"}, {"DELETE", "/api/calendar/earnings/NVDA"}} {
		rec := httptest.NewRecorder()
		e.Mux.ServeHTTP(rec, httptest.NewRequest(r[0], r[1], strings.NewReader("{}")))
		if rec.Code != 401 {
			t.Errorf("%v signed out: %d", r, rec.Code)
		}
	}
	// No symbols asked for: the days without anyone's earnings.
	if got := ids(e.get(t, "/api/calendar?symbols=&from=2027-01-04&to=2027-01-08")); got != "jobs:2027-01-08" {
		t.Errorf("a quiet week: %s", got)
	}
}

func TestReminders(t *testing.T) {
	e := setup(t, nil)
	ctx := context.Background()
	e.hold(t, "NVDA")
	e.hold(t, "TSM")
	e.Yahoo.Set(chart("NVDA", 0.07, nvda...))
	e.Yahoo.SetReports("NVDA", closeOf(append(nvda, "2027-01-13")...)...)
	e.Yahoo.Set(chart("TSM", 0.05))
	e.Yahoo.SetReports("TSM", closeOf("2025-10-16", "2026-01-15", "2026-04-16", "2026-07-16", "2026-10-15")...) // window from 11 January
	if _, err := e.s.refresh(ctx); err != nil {
		t.Fatal(err)
	}
	at := func(s string) []string {
		t.Helper()
		e.now = instant(s)
		if err := e.s.remind(ctx); err != nil {
			t.Fatal(err)
		}
		rows, err := e.DB.Query(ctx, "select kind || ' ' || key || ' | ' || title from bell_items where user_id = $1 order by at, key", e.User)
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for rows.Next() {
			var x string
			rows.Scan(&x)
			out = append(out, x)
		}
		return out
	}
	if got := at("2027-01-13T12:35:00Z"); len(got) != 0 {
		t.Fatalf("reminded without being asked: %v", got)
	}
	if res := e.Do("PUT", "/api/calendar/reminders", json.RawMessage(`{"on":true}`)); res.Code != 200 || !e.get(t, "/api/calendar").Reminders {
		t.Fatalf("switch: %d", res.Code)
	}
	if got := at("2027-01-09T12:00:00Z"); len(got) != 0 {
		t.Fatalf("two days early: %v", got)
	}
	// 12:35 UTC on the 13th: CPI in an hour (55 minutes), Nvidia in 8 hours, TSMC any day.
	got := at("2027-01-13T12:35:00Z")
	want := []string{"event_hour cpi:2027-01-13 | US inflation (CPI) for December in about an hour",
		"event_day earnings:NVDA:2027-01-13 | Nvidia (NVDA) reports in about 8 hours",
		"event_day earnings:TSM:~2026-01-15 | "}
	if len(got) != 3 {
		t.Fatalf("%q", got)
	}
	for _, w := range want {
		if !strings.Contains(strings.Join(got, "\n"), w) {
			t.Errorf("no %q in %q", w, got)
		}
	}
	if got := at("2027-01-13T12:36:00Z"); len(got) != 3 {
		t.Errorf("posted twice: %q", got)
	}
	if got := at("2027-01-13T20:10:00Z"); len(got) != 4 || !strings.Contains(strings.Join(got, "\n"), "event_hour earnings:NVDA:2027-01-13 | Nvidia (NVDA) reports in about an hour") {
		t.Errorf("the last hour: %q", got)
	}
	var body string
	if err := e.DB.QueryRow(ctx, "select body from bell_items where kind = 'event_day' and symbol = 'NVDA'").Scan(&body); err != nil {
		t.Fatal(err)
	}
	for _, w := range []string{"After the New York close on Wed Jan 13.", "Yahoo Finance's; the company can move it.", "7.0% on the median of its last 6 reports"} {
		if !strings.Contains(body, w) {
			t.Errorf("no %q in %q", w, body)
		}
	}
	e.Do("PUT", "/api/calendar/reminders", json.RawMessage(`{"on":false}`))
	if got := at("2027-01-27T18:30:00Z"); len(got) != 4 {
		t.Errorf("after switching off: %q", got)
	}
}

func TestTradingRuleNeverHearsAGuess(t *testing.T) {
	e := setup(t, nil)
	ctx := context.Background()
	for sym, days := range map[string][]string{"NVDA": append(nvda, "2026-12-30"), "TSM": {"2025-10-16", "2026-01-15", "2026-04-16", "2026-07-16", "2026-10-15"}} {
		e.Yahoo.Set(chart(sym, 0))
		e.Yahoo.SetReports(sym, closeOf(days...)...)
	}
	e.Yahoo.Set(chart("JPM", 0))
	e.Yahoo.SetReports("JPM", date("2026-12-29").Add(12*time.Hour)) // before the open
	if _, err := e.s.refresh(ctx); err != nil {
		t.Fatal(err)
	}
	ask := func(symbol string) *plan.Earnings {
		t.Helper()
		got, err := Rule{e.s}.NextEarnings(ctx, symbol, e.now)
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	if g := ask("NVDA"); g == nil || !g.DayOnly || !g.At.Equal(date("2026-12-30")) {
		t.Errorf("after the close: %+v", g)
	}
	if g := ask("JPM"); g == nil || g.DayOnly || !g.At.Equal(instant("2026-12-29T14:30:00Z")) {
		t.Errorf("before the open: %+v", g)
	}
	// TSMC's window opens on 11 January: 17 days off is clear, 10 days off is not.
	if g := ask("TSM"); g == nil || !g.At.Equal(date("2027-01-11")) {
		t.Errorf("a far estimate: %+v", g)
	}
	e.now = instant("2027-01-01T12:00:00Z")
	if g := ask("TSM"); g != nil {
		t.Errorf("a near estimate is stated as %+v", g)
	}
	if g := ask("MSFT"); g != nil {
		t.Errorf("unknown is stated as %+v", g)
	}
	if g := ask("QQQ"); g == nil || !g.At.IsZero() {
		t.Errorf("a fund: %+v", g)
	}
}
