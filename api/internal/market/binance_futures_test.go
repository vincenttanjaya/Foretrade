package market

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/vincenttanjaya/Foretrade/api/internal/market/markettest"
)

func TestFuturesContracts(t *testing.T) {
	b := NewBinanceFutures(markettest.New(t).URL)
	list, err := b.Contracts(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	by := map[string]FuturesContract{}
	for _, c := range list {
		by[c.Contract] = c
	}
	if _, dated := by["BTCUSDT_270326"]; dated || len(by) != 18 {
		t.Errorf("%d perpetuals, dated %v", len(by), dated)
	}
	got := by["SKHYNIXUSDT"]
	got.AsOf = time.Time{}
	if want := (FuturesContract{Contract: "SKHYNIXUSDT", Base: "SKHYNIX", Quote: "USDT", Margin: "USDT", Type: "TRADIFI_PERPETUAL", UnderlyingType: "KR_EQUITY", Status: "TRADING",
		Onboard: time.UnixMilli(1767600000000).UTC(), TickSize: 0.01, StepSize: 0.01, MinQty: 0.01, MaxMarketQty: 2000, MinNotional: 5, LiquidationFee: 0.0125,
		FundingHours: 4, FundingCap: 0.02, FundingFloor: -0.02}); got != want {
		t.Errorf("%+v", got)
	}
	if c := by["NVDAUSDT"]; c.FundingHours != 8 || c.FundingCap != 0 || !c.TradFi() || by["BTCUSDT"].TradFi() {
		t.Errorf("a contract fundingInfo leaves out: %+v", c)
	}
}

// A location Binance does not serve is asked once, then left alone for hours,
// and everything priced elsewhere is untouched.
func TestFuturesRestricted(t *testing.T) {
	m := markettest.New(t)
	c := testMarketClient(m.URL)
	c.Futures = NewBinanceFutures(m.URL)
	clock := time.Now()
	c.Futures.now = func() time.Time { return clock }
	t.Cleanup(func() { setFutures(nil) })
	RestoreFutures([]FuturesContract{{Contract: "KOUSDT", Base: "KO", Quote: "USDT", Margin: "USDT", Type: futuresTradFi, UnderlyingType: "EQUITY", Status: futuresTrading, AsOf: clock}})
	without, err := testMarketClient(m.URL).Assets(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	m.FuturesAnswer(451, "")
	for range 20 {
		_, _, err := c.Futures.Marks(t.Context(), 0)
		if !errors.Is(err, ErrVenueUnavailable) || !errors.Is(err, ErrUpstream) || !strings.Contains(err.Error(), "Binance doesn't serve this server's location.") {
			t.Fatal(err)
		}
		if assets, err := c.FreshAssets(t.Context()); err != nil || len(assets) != len(without) {
			t.Fatalf("%d of %d rows, %v", len(assets), len(without), err)
		}
	}
	if _, _, err := c.RefreshFutures(t.Context()); !errors.Is(err, ErrVenueUnavailable) {
		t.Errorf("refresh: %v", err)
	}
	if n := m.Requests("futures"); n != 1 {
		t.Errorf("%d requests to a venue that answered 451", n)
	}
	if s := c.Futures.Status(); s.State != FuturesRestricted || s.RetryAt == nil || !s.RetryAt.Equal(clock.Add(6*time.Hour).UTC()) || s.Message == "" {
		t.Errorf("%+v", s)
	}
	if _, err := c.Quote(t.Context(), "KO"); !errors.Is(err, ErrUpstream) {
		t.Errorf("a held contract's quote: %v", err)
	}
	// Moved to where it works: the next try after the pause finds out by itself.
	m.FuturesAnswer(0, "")
	clock = clock.Add(6*time.Hour + time.Second)
	if marks, _, err := c.Futures.Marks(t.Context(), 0); err != nil || marks["KOUSDT"].Mark != 71.2 || c.Futures.Status().State != FuturesOK || c.Futures.Status().Message != "" {
		t.Errorf("%v %+v", err, c.Futures.Status())
	}
}

func TestFuturesSlowDown(t *testing.T) {
	for _, tt := range []struct {
		code  int
		after string
		state string
		pause time.Duration
	}{
		{403, "", FuturesRefused, time.Hour},
		{429, "", FuturesLimited, time.Minute},
		{429, "90", FuturesLimited, 90 * time.Second},
		{418, "", FuturesLimited, 10 * time.Minute},
		{418, "7200", FuturesLimited, 2 * time.Hour},
		{418, "99999999", FuturesLimited, 72 * time.Hour},
		{502, "", FuturesDown, 5 * time.Second},
	} {
		m := markettest.New(t)
		b := NewBinanceFutures(m.URL)
		clock := time.Now()
		b.now = func() time.Time { return clock }
		m.FuturesAnswer(tt.code, tt.after)
		for range 5 {
			if _, err := b.OpenInterest(t.Context(), "KOUSDT"); !errors.Is(err, ErrUpstream) {
				t.Fatal(err)
			}
		}
		s := b.Status()
		if n := m.Requests("futures"); n != 1 || s.State != tt.state || s.RetryAt.Sub(clock) != tt.pause {
			t.Errorf("%d %q: %d requests, %s for %v", tt.code, tt.after, n, s.State, s.RetryAt.Sub(clock))
		}
		m.FuturesAnswer(0, "")
		clock = clock.Add(tt.pause)
		if qty, err := b.OpenInterest(t.Context(), "KOUSDT"); err != nil || qty != 4000 || b.Status().State != FuturesOK {
			t.Errorf("%d: after the pause %v %v", tt.code, qty, err)
		}
	}
	// Failures in a row wait longer each time, up to ten minutes.
	m := markettest.New(t)
	b := NewBinanceFutures(m.URL)
	clock := time.Now()
	b.now = func() time.Time { return clock }
	m.Down("binance-futures", true)
	var waits []time.Duration
	for range 9 {
		b.OpenInterest(t.Context(), "KOUSDT")
		wait := b.Status().RetryAt.Sub(clock)
		waits, clock = append(waits, wait), clock.Add(wait)
	}
	if s := fmt.Sprint(waits); s != "[5s 10s 20s 40s 1m20s 2m40s 5m20s 10m0s 10m0s]" {
		t.Error(s)
	}
}

func TestFuturesBudget(t *testing.T) {
	m := markettest.New(t)
	b := NewBinanceFutures(m.URL)
	clock := time.Unix(1_800_000_000, 0)
	b.now = func() time.Time { return clock }
	read := 0
	for ; read < 500; read++ {
		if _, err := b.Candles(t.Context(), "KOUSDT", "1h", 1000, 0); err != nil { // 5 each
			if !errors.Is(err, ErrUpstream) || errors.Is(err, ErrVenueUnavailable) {
				t.Fatal(err)
			}
			break
		}
	}
	if read != (futuresWeight-futuresReserve)/5 {
		t.Errorf("%d reads fitted", read)
	}
	if _, _, err := b.Marks(t.Context(), 0); err != nil {
		t.Errorf("the marks have a reserve: %v", err)
	}
	if b.Status().State != FuturesOK {
		t.Errorf("our own limit is no fault of Binance's: %+v", b.Status())
	}
	clock = clock.Add(time.Minute)
	if _, err := b.Candles(t.Context(), "KOUSDT", "1h", 1000, 0); err != nil {
		t.Errorf("the next minute: %v", err)
	}
	// What other programs on the address spend counts too.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-MBX-USED-WEIGHT-1M", "2399")
		fmt.Fprint(w, `{"symbol":"KOUSDT","openInterest":"1","time":1}`)
	}))
	defer srv.Close()
	b = NewBinanceFutures(srv.URL)
	if _, err := b.OpenInterest(t.Context(), "KOUSDT"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := b.Marks(t.Context(), 0); !errors.Is(err, ErrUpstream) || b.Status().State != FuturesOK {
		t.Errorf("the address is at its limit: %v", err)
	}
	// Funding has a limit of its own.
	b = NewBinanceFutures(m.URL)
	b.now = func() time.Time { return clock }
	n := 0
	for ; n < 1000; n++ {
		if _, err := b.Funding(t.Context(), "KOUSDT", clock, clock); err != nil {
			break
		}
		clock = clock.Add(100 * time.Millisecond)
	}
	if n != futuresFundings {
		t.Errorf("%d funding reads", n)
	}
}

// A read that fails serves the marks of a moment ago, never old ones, and never to a caller that asked for new ones.
func TestFuturesStaleMarks(t *testing.T) {
	m := markettest.New(t)
	b := NewBinanceFutures(m.URL)
	clock := time.Now()
	b.now = func() time.Time { return clock }
	if _, _, err := b.Marks(t.Context(), time.Nanosecond); err != nil {
		t.Fatal(err)
	}
	m.Down("binance-futures", true)
	clock = clock.Add(20 * time.Second)
	marks, at, err := b.Marks(t.Context(), time.Nanosecond)
	if err != nil || marks["KOUSDT"].Mark != 71.2 || clock.Sub(at) != 20*time.Second {
		t.Errorf("%v old, %v", clock.Sub(at), err)
	}
	if _, _, err := b.Marks(t.Context(), 0); !errors.Is(err, ErrUpstream) {
		t.Errorf("fresh: %v", err)
	}
	clock = clock.Add(time.Minute)
	if _, _, err := b.Marks(t.Context(), time.Nanosecond); !errors.Is(err, ErrUpstream) {
		t.Errorf("a minute later: %v", err)
	}
}

func TestFuturesCandles(t *testing.T) {
	m := markettest.New(t)
	b := NewBinanceFutures(m.URL)
	ctx := t.Context()
	bars, err := b.Candles(ctx, "NVDAUSDT", "1h", 2500, 0) // three pages
	if err != nil || len(bars) != 2500 || bars[2499].C != 235.4 || m.Requests("futures:klines") != 3 {
		t.Fatalf("%d bars in %d requests, %v", len(bars), m.Requests("futures:klines"), err)
	}
	for i := 1; i < len(bars); i++ {
		if bars[i].T != bars[i-1].T+3600 {
			t.Fatalf("a gap or an overlap between pages at %d", i)
		}
	}
	if daily, err := b.Candles(ctx, "NVDAUSDT", "1d", 3000, 0); err != nil || len(daily) != 200 { // since it listed
		t.Errorf("%d daily bars, %v", len(daily), err)
	}
	for interval, want := range map[string]int{"1w": 29, "1M": 7} {
		long, err := b.Candles(ctx, "NVDAUSDT", interval, 100, 0)
		if err != nil || len(long) != want {
			t.Fatalf("%s: %d bars, %v", interval, len(long), err)
		}
		for _, x := range long {
			if at := time.Unix(x.T, 0).UTC(); interval == "1w" && at.Weekday() != time.Monday || interval == "1M" && at.Day() != 1 {
				t.Errorf("%s bar opens %v", interval, at)
			}
		}
	}
	end := markettest.End.Add(-30 * time.Hour)
	if before, err := b.Candles(ctx, "NVDAUSDT", "4h", 5, end.UnixMilli()-1); err != nil || len(before) != 5 || before[4].T >= end.Unix() || before[4].T < end.Unix()-14400 {
		t.Errorf("before %v: %+v %v", end, before, err)
	}
	if old, err := b.Candles(ctx, "NVDAUSDT", "1d", 5, markettest.End.AddDate(-2, 0, 0).UnixMilli()); err != nil || len(old) != 0 {
		t.Errorf("before it listed: %+v %v", old, err)
	}
	if _, err := b.Candles(ctx, "NOSUCHUSDT", "1h", 5, 0); !errors.Is(err, ErrUpstream) || b.Status().State != FuturesOK {
		t.Errorf("a contract Binance does not know is no outage: %v %+v", err, b.Status())
	}
	if _, err := b.Candles(ctx, "NVDAUSDT", "3m", 5, 0); err == nil {
		t.Error("an interval no chart here has")
	}
}

// Funding pages by the time of the last row, where a dividend's special rate can share the regular one's.
func TestFuturesFunding(t *testing.T) {
	type row struct {
		at   int64
		rate string
		kind string
	}
	start := time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC)
	var rows []row
	for i := range 450 {
		at := start.Add(time.Duration(i) * 8 * time.Hour).UnixMilli()
		rows = append(rows, row{at + int64(i%3), "0.0001", "Regular"})
		if i == 199 || i == 300 { // the first on the last row of a page
			rows = append(rows, row{at + int64(i%3), "-0.004", "Special"})
		}
	}
	asked := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked++
		q := r.URL.Query()
		from, _ := strconv.ParseInt(q.Get("startTime"), 10, 64)
		to, _ := strconv.ParseInt(q.Get("endTime"), 10, 64)
		limit, _ := strconv.Atoi(q.Get("limit"))
		var out []string
		for _, x := range rows {
			if x.at >= from && x.at <= to && len(out) < limit {
				out = append(out, fmt.Sprintf(`{"symbol":"KOUSDT","fundingRate":%q,"fundingTime":%d,"markPrice":"","rateType":%q}`, x.rate, x.at, x.kind))
			}
		}
		fmt.Fprint(w, "["+strings.Join(out, ",")+"]")
	}))
	defer srv.Close()
	b := NewBinanceFutures(srv.URL)
	got, err := b.Funding(t.Context(), "KOUSDT", start, start.AddDate(1, 0, 0))
	if err != nil || len(got) != len(rows) || asked != 3 {
		t.Fatalf("%d of %d rows in %d requests, %v", len(got), len(rows), asked, err)
	}
	special := 0
	for i, f := range got {
		if f.At.UnixMilli() != rows[i].at || f.Special != (rows[i].kind == "Special") {
			t.Fatalf("row %d: %+v, want %+v", i, f, rows[i])
		}
		if f.Special {
			special++
		}
	}
	if special != 2 {
		t.Errorf("%d special rates", special)
	}
	// By the hour, as the paper account books it: both rates of one time add up.
	c := testMarketClient(srv.URL)
	c.Futures = b
	ko := AssetInfo{Symbol: "KO", Pair: "binance-futures:KOUSDT", Venue: BinanceFuturesVenue}
	hours, err := c.FuturesFunding(t.Context(), ko, start.Add(199*8*time.Hour), start.Add(200*8*time.Hour))
	if err != nil || len(hours) != 2 || !near(hours[0].Rate, -0.0039) || !near(hours[1].Rate, 0.0001) || !hours[0].Hour.Equal(start.Add(199*8*time.Hour)) {
		t.Errorf("%+v %v", hours, err)
	}
	// Beside venues that settle hourly, each is spread over its eight hours; none goes before the range asked for.
	even, listed, err := c.futuresFundingHourly(t.Context(), ko, start.Add(199*8*time.Hour), start.Add(200*8*time.Hour+3*time.Hour))
	if err != nil || !listed || len(even) != 9 || !near(even[0].Rate, -0.0039/8) || !near(even[1].Rate, 0.0001/8) || !near(even[8].Rate, 0.0001/8) ||
		!even[0].Hour.Equal(hours[0].Hour) || !even[1].Hour.Equal(hours[0].Hour.Add(time.Hour)) || !even[8].Hour.Equal(hours[1].Hour) {
		t.Errorf("%+v %v %v", even, listed, err)
	}
}

func TestFuturesBookAndSchedule(t *testing.T) {
	m := markettest.New(t)
	b := NewBinanceFutures(m.URL)
	for limit, want := range map[int]int{0: 1, 1: 1, 7: 7, 20: 20, 60: 60, 5000: 1000} {
		book, err := b.Book(t.Context(), "KOUSDT", limit)
		if err != nil || len(book.Bids) != want || len(book.Asks) != want || !(book.Bids[0].Price < 71.2 && 71.2 < book.Asks[0].Price) || book.Asks[0].Qty != 2.5 || time.Since(book.At) > time.Minute {
			t.Errorf("%d levels: %d and %d, %v", limit, len(book.Bids), len(book.Asks), err)
		}
	}
	all, err := b.Schedule(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	day := time.Now().UTC().Truncate(24 * time.Hour)
	for hour, want := range map[int]string{3: "OVERNIGHT", 9: "PRE_MARKET", 15: "REGULAR", 22: "AFTER_MARKET", 30: ""} {
		if got := SessionAt(all["EQUITY"], day.Add(time.Duration(hour)*time.Hour)); got != want {
			t.Errorf("%d:00 is %q", hour, got)
		}
	}
	if SessionAt(all["KR_EQUITY"], day.Add(6*time.Hour)) != "NO_TRADING" || SessionAt(all["FX"], day) != "" {
		t.Errorf("%+v", all)
	}
}

// Answers no price, bar, rate or book may be taken from.
func TestFuturesMalformed(t *testing.T) {
	answer := ""
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, answer) }))
	defer srv.Close()
	ctx := context.Background()
	read := func(f func(*BinanceFutures) error) {
		t.Helper()
		if err := f(NewBinanceFutures(srv.URL)); !errors.Is(err, ErrUpstream) {
			t.Errorf("%s: %v", answer, err)
		}
	}
	for _, answer = range []string{
		`[[1789200000000,"1","1","1","1"]]`,                                         // no volume
		`[["1789200000000","1","1","1","1","1"]]`,                                   // a time in quotes
		`[[1789200000000,1,1,1,1,1]]`,                                               // prices that are numbers
		`[[1789200000000,"1","1","1","NaN","1"]]`,                                   // no number
		`[[1789200000000,"1","1","1","0","1"]]`,                                     // no price
		`[[1789200000000,"1","2","1.5","1.2","1"]]`,                                 // a low above the open
		`[[1789200001000,"1","1","1","1","1"]]`,                                     // off the hour
		`[[1789203600000,"1","1","1","1","1"],[1789200000000,"1","1","1","1","1"]]`, // newest first
		`[[1789200000000,"1","1","1","1","1"],[1789200000000,"1","1","1","1","1"]]`, // the same hour twice
		`<html>Not available</html>`, `{"code":0}`, `[]`, `null`, ``,
	} {
		read(func(b *BinanceFutures) error { _, err := b.Candles(ctx, "KOUSDT", "1h", 10, 0); return err })
	}
	for _, answer = range []string{`{"T":1,"bids":[["2","1"],["3","1"]],"asks":[]}`, `{"T":1,"bids":[["2","1"]],"asks":[["2","1"]]}`, `{"T":1,"bids":[["2","-1"]],"asks":[]}`, `{"T":1,"bids":[["x","1"]]}`} {
		read(func(b *BinanceFutures) error { _, err := b.Book(ctx, "KOUSDT", 5); return err })
	}
	for _, answer = range []string{`[{"symbol":"KOUSDT","fundingRate":"x","fundingTime":5}]`, `[{"symbol":"KOUSDT","fundingRate":"7","fundingTime":5}]`, `[{"symbol":"NVDAUSDT","fundingRate":"0","fundingTime":5}]`} {
		read(func(b *BinanceFutures) error {
			_, err := b.Funding(ctx, "KOUSDT", time.UnixMilli(1), time.UnixMilli(9))
			return err
		})
	}
	for _, answer = range []string{`{"symbols":[]}`, `{}`, `[]`, `{"symbols":[{"symbol":"","contractType":"PERPETUAL","baseAsset":"X"}]}`} {
		read(func(b *BinanceFutures) error { _, err := b.Contracts(ctx); return err })
	}
	for _, answer = range []string{`[]`, `[{"symbol":"KOUSDT","markPrice":""}]`, `{"symbol":"KOUSDT"}`} {
		read(func(b *BinanceFutures) error { _, _, err := b.Marks(ctx, 0); return err })
	}
	for _, answer = range []string{`{"symbol":"KOUSDT","openInterest":"-1"}`, `{"symbol":"NVDAUSDT","openInterest":"1"}`} {
		read(func(b *BinanceFutures) error { _, err := b.OpenInterest(ctx, "KOUSDT"); return err })
	}
	answer = `{"marketSchedules":{"EQUITY":{"sessions":[{"startTime":5,"endTime":5,"type":"REGULAR"}]}}}`
	read(func(b *BinanceFutures) error { _, err := b.Schedule(ctx); return err })
}

func TestFuturesCallerGone(t *testing.T) {
	b := NewBinanceFutures(markettest.New(t).URL)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := b.get(ctx, "/fapi/v1/openInterest", url.Values{"symbol": {"KOUSDT"}}, 1, false, &struct{}{}); !errors.Is(err, context.Canceled) || b.Status().State != FuturesUnread {
		t.Errorf("%v %+v", err, b.Status())
	}
}

func TestFuturesConcurrent(t *testing.T) {
	m := markettest.New(t)
	b := NewBinanceFutures(m.URL)
	var wg sync.WaitGroup
	for i := range 40 {
		wg.Go(func() {
			switch i % 4 {
			case 0:
				b.Marks(t.Context(), time.Minute)
			case 1:
				b.OpenInterest(t.Context(), "KOUSDT")
			case 2:
				b.Contracts(t.Context())
			default:
				if i == 3 {
					m.FuturesAnswer(429, "")
				}
				b.Status()
			}
		})
	}
	wg.Wait()
	if n := m.Requests("futures:premiumIndex"); n > 1 && b.Status().State == FuturesOK {
		t.Errorf("%d reads of one set of marks", n)
	}
}

func futuresFixture(t *testing.T) (*markettest.Binance, *Client) {
	t.Helper()
	m := markettest.New(t)
	c := testMarketClient(m.URL)
	c.Futures = NewBinanceFutures(m.URL)
	setFutures(nil)
	t.Cleanup(func() { futuresInForce.Store(nil) })
	return m, c
}

func futuresSymbols(rows []FuturesInstrument) (out []string) {
	for _, f := range rows {
		out = append(out, f.Symbol)
	}
	return out
}

func TestRefreshFutures(t *testing.T) {
	_, c := futuresFixture(t)
	universe, instruments := SymbolList(), len(Instruments())
	if _, ok := Lookup("KO"); ok {
		t.Fatal("KO before Binance served it")
	}
	offered, waiting, err := c.RefreshFutures(t.Context())
	if err != nil || waiting != 0 || len(offered) != 9 {
		t.Fatalf("%d offered, %d waiting, %v", len(offered), waiting, err)
	}
	// Left out: coins, the USDC twin, gold, a company not listed yet, the H share under the A share's name, the
	// contract in Hong Kong dollars, Taipei's TSMC, and SAMSUNG, whose mark here is another share's.
	if got := futuresSymbols(FuturesInstruments()); !slices.Equal(got, strings.Fields("AAPL@BINANCE AVGO@BINANCE KLAC KO LYTE NVDA@BINANCE SKHX@BINANCE SPY STXX")) {
		t.Fatal(got)
	}
	if SymbolList() != universe || len(Instruments()) != instruments+4 { // KLAC is not trading
		t.Errorf("the named universe grew, or %d new instruments", len(Instruments())-instruments)
	}
	for symbol, want := range map[string]AssetInfo{
		"nvda@binance": {"NVDA@BINANCE", "binance-futures:NVDAUSDT", "Nvidia", Stock, BinanceFuturesVenue, &Listing{"us", NYSE, "Nasdaq: NVDA common share", "USD", "NVDA"}},
		"SKHX@BINANCE": {"SKHX@BINANCE", "binance-futures:SKHYNIXUSDT", "SK hynix", Stock, BinanceFuturesVenue, &Listing{"asia", KRX, "KRX 000660 common share, KRW→USD", "KRW", "000660.KS"}},
		"KO":           {"KO", "binance-futures:KOUSDT", "Coca-Cola", Stock, BinanceFuturesVenue, &Listing{"us", NYSE, "US-listed share KO", "USD", "KO"}},
		"SPY":          {"SPY", "binance-futures:SPYUSDT", "SPDR S&P 500 ETF", Stock, BinanceFuturesVenue, &Listing{"us", NYSE, "US-listed fund SPY", "USD", "SPY"}},
		"STXX":         {"STXX", "binance-futures:STXXUSDT", "Seagate Technology", Stock, BinanceFuturesVenue, &Listing{"us", NYSE, "US-listed share STX", "USD", "STX"}},
		"LYTE":         {"LYTE", "binance-futures:LYTEUSDT", "LYTE (unconfirmed)", Stock, BinanceFuturesVenue, &Listing{"us", NYSE, "Binance LYTEUSDT: Foretrade has not confirmed which share or fund it tracks", "USD", ""}},
	} {
		got, ok := Lookup(symbol)
		if !ok || *got.Listing != *want.Listing {
			t.Errorf("%s: %+v %+v", symbol, got, got.Listing)
			continue
		}
		got.Listing, want.Listing = nil, nil
		if got != want || !got.Perp() || got.IsListed() || got.QuoteFeed() || !got.VenueRow() {
			t.Errorf("%s: %+v", symbol, got)
		}
	}
	for _, s := range []string{"SPX", "XAU", "OPENAI", "HK0700", "SMSN@BINANCE", "GIGADEV@BINANCE", "TSMC@BINANCE", "BTC@BINANCE", "NVDA@", "@BINANCE", "KO@BINANCE", "NVDA@POPDEX"} {
		if a, ok := Lookup(s); ok {
			t.Errorf("%s is %+v", s, a)
		}
	}
	if a, _ := Lookup("STX"); a.Class != Crypto {
		t.Errorf("STX is the coin: %+v", a)
	}
	if a, ok := ByYahoo("ko"); !ok || a.Symbol != "KO" {
		t.Errorf("by its listing: %+v", a)
	}
	if a, ok := ByYahoo("NVDA"); !ok || a.Symbol != "NVDA" {
		t.Errorf("another venue's row must not take the listing: %+v", a)
	}

	assets, err := c.Assets(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	by := map[string]Asset{}
	for _, a := range assets {
		by[a.Symbol] = a
	}
	a := by["NVDA@BINANCE"]
	if a.Price != 235.4 || a.Venue != BinanceFuturesVenue || a.Volume24hUsd != 2_100_000 || a.Range24hSource != "ticker" || a.Low24h != 235.4*0.97 || a.Change24hPct != 2.041 ||
		a.Session == nil || *a.Underlying != "Nasdaq: NVDA common share" || !a.IsListed() || a.Halted {
		t.Errorf("%+v", a)
	}
	if by["NVDA"].Price != 235 || by["NVDA"].IsListed() {
		t.Errorf("the price here is untouched: %+v", by["NVDA"])
	}
	if !by["KLAC"].Halted || by["KO"].Halted {
		t.Error("a contract that is settling takes no new position")
	}
	if bars, err := c.Candles(t.Context(), "KO", "1h", 50); err != nil || len(bars) != 50 || bars[49].C != 71.2 {
		t.Errorf("%d bars %v", len(bars), err)
	}
	if weeks, err := c.candlesInCurrency(t.Context(), "KO", "1w", 100, false); err != nil || len(weeks) != 29 {
		t.Errorf("%d weeks %v", len(weeks), err)
	}
	d, err := c.Derivatives(t.Context(), "SKHX@BINANCE")
	if err != nil || d == nil || d.Venue != "Binance" || d.MarkPrice != 1327 || !near(d.FundingRatePct, 0.003) || !near(d.FundingAnnualizedPct, 0.003*24*365) || d.FundingIntervalHours != 4 ||
		d.NextFundingAt == nil || d.OpenInterestUsd != 4000*1327 || d.PremiumPct < 0.0999 || d.PremiumPct > 0.1001 {
		t.Errorf("%+v %v", d, err)
	}
	day := time.Now().UTC().Truncate(24*time.Hour).AddDate(0, 0, -2)
	if got, listed, err := c.FundingHistory(t.Context(), "KO", day.Add(time.Hour), day.Add(17*time.Hour)); err != nil || !listed || len(got) != 16 || !got[0].Hour.Equal(day.Add(time.Hour)) || !near(got[15].Rate, 0.0001/8) {
		t.Errorf("%+v %v %v", got, listed, err)
	}
}

// A contract in force stays findable when Binance drops it or the price here moves away, but it opens nothing new.
func TestFuturesDelisted(t *testing.T) {
	m, c := futuresFixture(t)
	if _, _, err := c.RefreshFutures(t.Context()); err != nil {
		t.Fatal(err)
	}
	m.Delist("binance-futures:KOUSDT", true)
	m.SetPrice("binance-futures:NVDAUSDT", 300) // a split on one venue first, or a gap: held positions keep their row
	m.Down("xyz", true)
	c = testMarketClient(m.URL)
	c.Futures = NewBinanceFutures(m.URL)
	offered, waiting, err := c.RefreshFutures(t.Context())
	if err != nil || waiting != 1 { // SAMSUNG has no price here to be compared with
		t.Fatalf("%d waiting, %v", waiting, err)
	}
	if f, ok := FuturesOf("KO"); !ok || f.Contract.Status != "DELISTED" {
		t.Errorf("%+v %v", f, ok)
	}
	if _, ok := FuturesOf("NVDA@BINANCE"); !ok || len(offered) != 9 {
		t.Errorf("%d offered", len(offered))
	}
	if _, ok := ByYahoo("KO"); ok || slices.ContainsFunc(Instruments(), func(a AssetInfo) bool { return a.Symbol == "KO" }) {
		t.Error("a dropped contract is no longer on offer")
	}
	if _, err := c.Quote(t.Context(), "KO"); !errors.Is(err, ErrUpstream) {
		t.Errorf("its price: %v", err)
	}

	// The stored copy brings the same rows back, and one not seen for a week is not on offer.
	setFutures(nil)
	for i := range offered {
		if offered[i].Base == "SPY" {
			offered[i].AsOf = offered[i].AsOf.Add(-8 * 24 * time.Hour)
		}
	}
	RestoreFutures(offered)
	if got := FuturesInstruments(); len(got) != 9 {
		t.Errorf("%v", futuresSymbols(got))
	}
	if _, ok := Lookup("SPY"); !ok {
		t.Error("SPY must still be found")
	}
	if _, ok := ByYahoo("SPY"); ok {
		t.Error("SPY has not been listed for a week, as far as is known")
	}
}

// The identity tables name instruments that exist, and nothing twice.
func TestFuturesTables(t *testing.T) {
	setFutures(nil)
	for base, also := range futuresAlso {
		if _, ok := Lookup(also[1]); !ok {
			t.Errorf("%s: %s is no instrument here", base, also[1])
		}
		if futuresMarkets[also[0]].SessionVenue == "" || futuresOwn[base].name != "" || futuresNotThese[base] != "" {
			t.Errorf("%s: %v", base, also)
		}
	}
	yahoo := map[string]string{}
	for base, own := range futuresOwn {
		c := FuturesContract{Contract: base + "USDT", Base: base, Quote: "USDT", Margin: "USDT", Type: futuresTradFi, UnderlyingType: own.kind, Status: futuresTrading}
		f, why := futuresInstrument(c)
		if why != "" || !f.Confirmed || f.Name == "" || f.Listing.Yahoo == "" || len(f.Listing.Underlying) > 120 {
			t.Errorf("%s: %q %+v", base, why, f)
			continue
		}
		if a, taken := ByYahoo(f.Listing.Yahoo); taken || yahoo[f.Listing.Yahoo] != "" {
			t.Errorf("%s: its listing is already %s%s", base, a.Symbol, yahoo[f.Listing.Yahoo])
		}
		yahoo[f.Listing.Yahoo] = base
		// Binance calling it something else means it is not what the table says.
		c.UnderlyingType = map[bool]string{true: "HK_EQUITY", false: "EQUITY"}[own.kind == "EQUITY"]
		if f, why := futuresInstrument(c); why == "" && (f.Confirmed || f.Listing.Yahoo != "") {
			t.Errorf("%s as %s: %+v", base, c.UnderlyingType, f)
		}
	}
	for _, base := range []string{"1000BONK", "NVDA2", "A/B", "", "TOOLONGFORATICKER"} {
		c := FuturesContract{Contract: base + "USDT", Base: base, Quote: "USDT", Margin: "USDT", Type: futuresTradFi, UnderlyingType: "EQUITY"}
		if f, why := futuresInstrument(c); why == "" && f.Confirmed || base != "NVDA2" && why == "" {
			t.Errorf("%q: %q %+v", base, why, f)
		}
	}
}

func TestFuturesAssetScopes(t *testing.T) {
	_, c := futuresFixture(t)
	if _, _, err := c.RefreshFutures(t.Context()); err != nil {
		t.Fatal(err)
	}
	read := func(query string) string {
		w := httptest.NewRecorder()
		c.handleAssets(w, httptest.NewRequest("GET", "/api/market/assets"+query, nil))
		return w.Body.String()
	}
	for _, query := range []string{"", "?scope=named"} {
		if body := read(query); strings.Contains(body, "@") || strings.Contains(body, `"KO"`) {
			t.Errorf("%q lists a venue row", query)
		}
	}
	if body := read("?scope=listed"); !strings.Contains(body, `"symbol":"KO"`) || strings.Contains(body, "@") || strings.Contains(body, `"KLAC"`) {
		t.Error("scope=listed is what is priced nowhere else, once")
	}
	if body := read("?scope=named&with=NVDA@BINANCE,KO,KLAC"); strings.Count(body, "@BINANCE") != 1 || !strings.Contains(body, `"symbol":"KO"`) || strings.Contains(body, `"KLAC"`) {
		t.Error("with= adds the ones on screen")
	}
	w := httptest.NewRecorder()
	c.handleInstruments(w, httptest.NewRequest("GET", "/api/market/instruments", nil))
	if body := w.Body.String(); !strings.Contains(body, `"symbol":"KO"`) || strings.Contains(body, "@") || w.Header().Get("Cache-Control") != "private, max-age=300" {
		t.Errorf("catalogue: %v", w.Header())
	}
	for query, want := range map[string]string{"symbol=KO": `"venue":"Binance"`, "symbol=NVDA@BINANCE&venue=popdex": `"derivatives":null`, "symbol=KO&venue=popdex": `"derivatives":null`} {
		w := httptest.NewRecorder()
		c.handleDerivatives(w, httptest.NewRequest("GET", "/api/market/derivatives?"+query, nil))
		if !strings.Contains(w.Body.String(), want) {
			t.Errorf("%s: %s", query, w.Body)
		}
	}
}
