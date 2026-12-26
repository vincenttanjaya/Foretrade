package board

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/vincenttanjaya/Foretrade/api/internal/app/apptest"
	"github.com/vincenttanjaya/Foretrade/api/internal/market"
	"github.com/vincenttanjaya/Foretrade/api/internal/store/storetest"
	"github.com/vincenttanjaya/Foretrade/api/internal/yahoo"
	"github.com/vincenttanjaya/Foretrade/api/internal/yahoo/yahootest"
)

// steady is n closes that move pct up and down in turn, ending at last.
func steady(n int, last, pct float64) []float64 {
	out := make([]float64, n)
	for i := range out {
		out[i] = last
		if (n-1-i)%2 == 1 {
			out[i] = last / (1 + pct/100)
		}
	}
	return out
}

func TestNormalDay(t *testing.T) {
	days := func(cs ...float64) (out []session) {
		for _, c := range cs {
			out = append(out, session{"2026-01-01", c * 0.99, c})
		}
		return out
	}
	for _, c := range []struct {
		name string
		days []session
		pct  float64
		n    int
		ok   bool
	}{
		{"none", nil, 0, 0, false},
		{"one day", days(100), 0, 0, false},
		{"too few", days(steady(20, 100, 2)...), 0, 19, false},
		{"just enough", days(steady(21, 100, 2)...), 1.980392, 20, true}, // ten of 2, ten of 1.960784
		{"only the last sixty", append(days(steady(100, 100, 40)...), days(steady(61, 100, 2)...)...), 1.980392, 60, true},
	} {
		pct, n, ok := normalDay(c.days)
		if n != c.n || ok != c.ok || math.Abs(pct-c.pct) > 1e-5 {
			t.Errorf("%s: %v %d %v, want %v %d %v", c.name, pct, n, ok, c.pct, c.n, c.ok)
		}
	}
	falls := []session{{"", 100, 100}, {"", 97, 99}, {"", 94, 98}, {"", 97.5, 98}}
	for pct, want := range map[float64]int{1: 2, 3: 2, 5: 1, 6: 0} {
		if got := reached(falls, pct); got != want {
			t.Errorf("fell %v%%: %d days, want %d", pct, got, want)
		}
	}
}

func TestFinished(t *testing.T) {
	ch := yahootest.Daily("NVDA", "USD", 100, 101, 102) // Thu, Fri, Mon 2026-10-05
	open := time.Date(2026, 10, 5, 19, 0, 0, 0, time.UTC)
	if got := finished(ch, market.NYSE, open); len(got) != 2 || got[1].Day != "2026-10-02" {
		t.Errorf("while trading: %+v", got)
	}
	if got := finished(ch, market.NYSE, open.Add(time.Hour)); len(got) != 3 || got[2] != (session{"2026-10-05", 102 * 0.99, 102}) {
		t.Errorf("after the close: %+v", got)
	}
	ch.Bars = append(ch.Bars, yahoo.Bar{T: ch.Bars[2].T.Add(time.Hour), L: 98, C: 103}, yahoo.Bar{T: open.AddDate(0, 0, 1)})
	if got := finished(ch, market.NYSE, open.AddDate(0, 0, 5)); len(got) != 3 || got[2].C != 103 {
		t.Errorf("a day twice, and one without prices: %+v", got)
	}
	bar := func(day int) market.Candle {
		return market.Candle{T: time.Date(2026, 10, day, 0, 0, 0, 0, time.UTC).UnixMilli(), L: 9, C: 10}
	}
	if got := perpDays([]market.Candle{bar(2), bar(3), bar(4), bar(5), bar(6)}, time.Date(2026, 10, 6, 12, 0, 0, 0, time.UTC)); len(got) != 2 || got[1].Day != "2026-10-05" {
		t.Errorf("a perp's weekdays: %+v", got)
	}
}

func TestDue(t *testing.T) {
	at := time.Date(2026, 10, 6, 12, 0, 0, 0, time.UTC) // Tuesday, before New York opens
	monday := time.Date(2026, 10, 5, 20, 0, 0, 0, time.UTC)
	for _, c := range []struct {
		name  string
		h     history
		venue string
		at    time.Time
		want  bool
	}{
		{"never read", history{}, market.NYSE, at, true},
		{"has the last close", history{tried: monday.Add(time.Hour), covers: monday}, market.NYSE, at, false},
		{"right after the next close", history{tried: monday.Add(time.Hour), covers: monday}, market.NYSE, monday.Add(24*time.Hour + time.Minute), false},
		{"a while after it", history{tried: monday.Add(time.Hour), covers: monday}, market.NYSE, monday.Add(25 * time.Hour), true},
		{"failed just now", history{tried: at.Add(-time.Minute), failed: true}, market.NYSE, at, false},
		{"failed an hour ago", history{tried: at.Add(-time.Hour), failed: true}, market.NYSE, at, true},
		{"the day was missing", history{tried: at.Add(-time.Hour), covers: monday, late: true}, market.NYSE, at, true},
		{"unknown hours", history{tried: at.Add(-time.Hour)}, "", at, false},
		{"unknown hours, half a day on", history{tried: at.Add(-13 * time.Hour)}, "", at, true},
	} {
		if got := c.h.due(c.venue, c.at); got != c.want {
			t.Errorf("%s: %v", c.name, got)
		}
	}
}

func setup(t *testing.T) (*apptest.Env, *Service) {
	e := apptest.New(t, Register, apptest.Options{})
	e.Market.Futures = market.NewBinanceFutures(e.Binance.URL)
	if _, _, err := e.Market.RefreshFutures(t.Context()); err != nil {
		t.Fatal(err)
	}
	s := Of(e.Deps)
	s.pace = 0
	clock := yahootest.End.Add(8 * time.Hour) // Monday evening in New York, Tuesday morning in Seoul
	s.now = func() time.Time { return clock }
	return e, s
}

func get[T any](t *testing.T, e *apptest.Env, path string, status int) (out T) {
	t.Helper()
	w := e.Do("GET", path, nil)
	if w.Code != status {
		t.Fatalf("GET %s: %d %s", path, w.Code, w.Body)
	}
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	return out
}

func mustExec(t *testing.T, e *apptest.Env, sql string, args ...any) {
	t.Helper()
	if _, err := e.DB.Exec(t.Context(), sql, args...); err != nil {
		t.Fatal(err)
	}
}

func rowOf(t *testing.T, b Board, symbol string) Row {
	t.Helper()
	i := slices.IndexFunc(b.Rows, func(r Row) bool { return r.Symbol == symbol })
	if i < 0 {
		t.Fatalf("%s is not on the board", symbol)
	}
	return b.Rows[i]
}

func TestBoard(t *testing.T) {
	e, s := setup(t)
	ctx := t.Context()
	first := get[Board](t, e, "/api/board", 200)
	if first.Reading != len(first.Rows) || len(first.Rows) < 40 {
		t.Errorf("%d rows, %d still to be read", len(first.Rows), first.Reading)
	}
	if r := rowOf(t, first, "NVDA"); r.NormalDayPct != nil || !strings.Contains(r.Why["normalDayPct"], "being read") || r.BasisPct != nil || r.Why["basisPct"] == "" || r.Price == nil {
		t.Errorf("before the first read: %+v", r)
	}

	nvda := *rowOf(t, first, "NVDA").Price
	e.Yahoo.Set(yahootest.Daily("NVDA", "USD", steady(80, nvda/1.01, 2)...))
	samsung := rowOf(t, first, "SMSN")
	e.Yahoo.Set(yahootest.Daily("005930.KS", "KRW", steady(80, *samsung.Price*1400, 3)...))
	e.Yahoo.SetFX("KRW", 1.0/1400)
	e.Yahoo.Set(yahootest.Daily("AAPL", "USD", steady(80, 1, 1)...)) // on another scale
	e.Yahoo.SetErr("TSLA", errors.New("down"))
	s.readDays(ctx)
	s.readInterest(ctx)

	mustExec(t, e, `insert into positions (user_id, symbol, qty, avg_price) values ($1, 'NVDA@BINANCE', 1, 200), ($1, 'AAPL', 0, 0)`, e.User)
	mustExec(t, e, `with a as (insert into live_accounts (user_id, venue, label) values ($1, 'manual', 'x') returning id)
		insert into live_manual (account_id, user_id, symbol, venue_symbol, side, qty, entry, leverage, opened_at) select id, $1, 'TSLA', 'TSLAUSDT', 'long', 1, 300, 5, now() from a`, e.User)
	mustExec(t, e, `with l as (insert into watchlists (user_id, name, place) values ($1, 'x', 0) returning id) insert into watchlist_items (list_id, symbol, place) select id, 'NVDA', 0 from l`, e.User)

	b := get[Board](t, e, "/api/board", 200)
	if b.Reading != 0 {
		t.Errorf("%d still to be read after a pass", b.Reading)
	}
	r := rowOf(t, b, "NVDA")
	if r.Venue != market.PopdexVenue || r.NormalDayPct == nil || r.LiquidationPct == nil || r.BasisPct == nil || r.SessionsPast == nil || r.OpenInterestUsd == nil {
		t.Fatalf("%+v", r)
	}
	near(t, "a normal day", *r.NormalDayPct, (2+(1-1/1.02)*100)/2)
	near(t, "basis", *r.BasisPct, 1)
	near(t, "funding for a year", *r.FundingYearPct, *r.FundingDayPct*365)
	if r.BasisDay != "2026-10-05" || r.NormalDayOf != "stock" || r.Sessions != 60 || r.Session != "closed" || r.ChangesAt == nil || len(r.Why) != 0 {
		t.Errorf("%+v", r)
	}
	if !(*r.LiquidationPct > 0) || *r.LiquidationPct >= 100/float64(*r.MaxLeverage) {
		t.Errorf("a long at %d× liquidated %v%% away: not inside its margin", *r.MaxLeverage, *r.LiquidationPct)
	}
	if r.Paper || r.Real || !r.Watched {
		t.Errorf("NVDA on PopDEX: the paper position is Binance's row's %+v", r)
	}
	if r := rowOf(t, b, "NVDA@BINANCE"); !r.Paper || r.Real || !r.Watched || r.OpenInterestUsd == nil || r.BasisPct == nil || *r.NormalDayPct != *rowOf(t, b, "NVDA").NormalDayPct {
		t.Errorf("NVDA on Binance: %+v", r)
	}
	if r := rowOf(t, b, "TSLA"); r.Paper || !r.Real || r.NormalDayPct != nil || r.Why["normalDayPct"] != "Its past days can't be read right now." {
		t.Errorf("TSLA: %+v", r)
	}
	if r := rowOf(t, b, "AAPL"); r.Paper || r.BasisPct != nil || !strings.Contains(r.Why["basisPct"], "30% apart") || r.NormalDayPct == nil {
		t.Errorf("AAPL: %+v", r)
	}
	if r := rowOf(t, b, "SMSN"); r.Region != "asia" || r.BasisPct == nil || math.Abs(*r.BasisPct) > 0.5 || r.Session != "closed" && r.Session != "open" {
		t.Errorf("Samsung: %+v", r)
	}
	if r := rowOf(t, b, "JP225"); r.Kind != "index" || r.NormalDayOf != "perp" || r.NormalDayPct == nil || r.BasisPct != nil || r.Why["basisPct"] == "" {
		t.Errorf("an index with no stock behind it: %+v", r)
	}
	if r := rowOf(t, b, "LYTE"); r.Confirmed || r.NormalDayOf != "perp" {
		t.Errorf("an unconfirmed contract: %+v", r)
	}
	if w := e.Do("GET", "/api/board", nil); strings.Contains(w.Body.String(), "NaN") {
		t.Error("not a number in the answer")
	}

	// Another user sees the same market and none of this one's marks.
	w := e.DoAs(e.Session(storetest.User(t, e.DB)), "GET", "/api/board", nil)
	var theirs Board
	if err := json.Unmarshal(w.Body.Bytes(), &theirs); err != nil || len(theirs.Rows) != len(b.Rows) {
		t.Fatalf("%d rows for another user, %v", len(theirs.Rows), err)
	}
	if slices.ContainsFunc(theirs.Rows, func(r Row) bool { return r.Paper || r.Real || r.Watched }) {
		t.Error("another user's positions are marked")
	}
}

// With both exchanges away every row stays, without a number and with the reason.
func TestBoardOutage(t *testing.T) {
	e, _ := setup(t)
	e.Binance.Down("popdex", true)
	e.Binance.FuturesAnswer(451, "")
	e.Deps.Market = market.NewClient(e.Binance.URL) // one that has kept nothing
	e.Deps.Market.PopdexBase, e.Deps.Market.Futures = e.Binance.URL, market.NewBinanceFutures(e.Binance.URL)
	b := get[Board](t, e, "/api/board", 200)
	if len(b.Venues) != 2 || b.Venues[0].OK || b.Venues[1].OK || b.Venues[0].Message == "" || b.Venues[1].Message == "" {
		t.Errorf("%+v", b.Venues)
	}
	for _, symbol := range []string{"NVDA", "NVDA@BINANCE"} {
		r := rowOf(t, b, symbol)
		for _, field := range []string{"price", "changePct", "volumeUsd", "openInterestUsd", "funding", "basisPct", "normalDayPct"} {
			if r.Why[field] == "" {
				t.Errorf("%s: no reason for %s", symbol, field)
			}
		}
		if r.Price != nil || r.FundingDayPct != nil || r.OpenInterestUsd != nil || r.VolumeUsd != nil {
			t.Errorf("%s: a number in an outage: %+v", symbol, r)
		}
	}
}

func TestOrderCost(t *testing.T) {
	e, _ := setup(t)
	e.Binance.SetDepth("popdex:NVDAUSDT", [][2]string{{"199.9", "10"}}, [][2]string{{"200.1", "4"}, {"200.3", "6"}})
	c := get[Cost](t, e, "/api/market/order-cost?symbol=nvda&side=buy&notional=1600&leverage=10", 200)
	if c.Reason != "" || c.Venue != "PopDEX" || c.Contract != "NVDAUSDT" || c.RoundTrip == nil || c.RoundTrip.Margin == nil || c.SmallestUsd != nil {
		t.Fatalf("%+v", c)
	}
	near(t, "average", c.Entry.Avg, 200.2)
	near(t, "fee rate", *c.FeeRatePct, 0.032)
	near(t, "margin", *c.RoundTrip.Margin, 160.16)

	c = get[Cost](t, e, "/api/market/order-cost?symbol=NVDA&side=sell&notional=5000&leverage=10", 200)
	if *c.Fits || c.RoundTrip != nil || math.Abs(c.FitsUsd-2000) > 1e-6 || c.Reason == "" {
		t.Errorf("too much for the book: %+v", c)
	}
	c = get[Cost](t, e, "/api/market/order-cost?symbol=NVDA@BINANCE&side=buy&notional=1&leverage=5", 200)
	if c.Venue != "Binance" || c.SmallestUsd == nil || *c.SmallestUsd != 5 || c.RoundTrip == nil {
		t.Errorf("below Binance's smallest order: %+v", c)
	}
	e.Binance.Down("popdex:AAPLUSDT", true)
	for symbol, reason := range map[string]string{"UNI": "Neither PopDEX nor Binance", "AAPL": "PopDEX's order book can't be read"} {
		if c := get[Cost](t, e, "/api/market/order-cost?symbol="+symbol+"&side=buy&notional=100&leverage=5", 200); !strings.Contains(c.Reason, reason) || c.Book != nil || c.Entry != nil || c.FeeUsd != nil {
			t.Errorf("%s: %+v", symbol, c)
		}
	}
	e.Binance.FuturesAnswer(451, "")
	if c := get[Cost](t, e, "/api/market/order-cost?symbol=KO&side=buy&notional=100&leverage=5", 200); c.Reason == "" || c.Book != nil {
		t.Errorf("Binance away: %+v", c)
	}
	for _, q := range []string{"symbol=NOPE&side=buy&notional=1&leverage=1", "symbol=NVDA&side=long&notional=1&leverage=1", "symbol=NVDA&side=buy&notional=0&leverage=1",
		"symbol=NVDA&side=buy&notional=NaN&leverage=1", "symbol=NVDA&side=buy&notional=1e12&leverage=1", "symbol=NVDA&side=buy&notional=1&leverage=0", "symbol=NVDA&side=buy&notional=1"} {
		if w := e.Do("GET", "/api/market/order-cost?"+q, nil); w.Code != http.StatusBadRequest {
			t.Errorf("%s: %d", q, w.Code)
		}
	}
}

// The worker stops with its context, whatever it is waiting for.
func TestRunStops(t *testing.T) {
	_, s := setup(t)
	s.pace = time.Hour
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() { s.Run(ctx); close(done) }()
	cancel()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("still running")
	}
}
