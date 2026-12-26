package market

import (
	"math"
	"testing"
	"time"

	"github.com/vincenttanjaya/Foretrade/api/internal/market/markettest"
)

func TestPerpMarkets(t *testing.T) {
	m := markettest.New(t)
	c := testMarketClient(m.URL)
	c.Futures = NewBinanceFutures(m.URL)
	t.Cleanup(func() { setFutures(nil) })
	if _, _, err := c.RefreshFutures(t.Context()); err != nil {
		t.Fatal(err)
	}
	read := func() (map[string]PerpMarket, map[string]error) {
		rows, failed := c.PerpMarkets(t.Context())
		by := map[string]PerpMarket{}
		for _, r := range rows {
			if r.Class == Crypto || by[r.On+r.Symbol].Contract != "" {
				t.Errorf("%s %s: a coin, or twice", r.On, r.Symbol)
			}
			by[r.On+":"+r.Symbol] = r
		}
		return by, failed
	}
	by, failed := read()
	if len(failed) != 0 {
		t.Fatal(failed)
	}
	p := by["popdex:NVDA"] // Hyperliquid prices it here; the board shows PopDEX's own numbers
	if p.Contract != "NVDAUSDT" || p.Price == nil || p.OpenInterestUsd == nil || *p.OpenInterestUsd <= *p.Price || p.FundingHours != 1 || p.Change24hPct == nil || p.Volume24hUsd == nil {
		t.Errorf("%+v", p)
	}
	b := by["binance-futures:NVDA@BINANCE"]
	if b.Price == nil || math.Abs(*b.Price-235.4) > 1 || b.OpenInterestUsd != nil || b.FundingHours != 8 || b.NextFundingAt == nil {
		t.Errorf("%+v", b)
	}
	if _, ok := by["binance-futures:KO"]; !ok {
		t.Error("a stock only Binance lists is missing")
	}
	if _, ok := by["binance-futures:KLAC"]; ok {
		t.Error("a contract being settled is listed")
	}
	for name, kind := range map[string]string{"popdex:NVDA": "stock", "popdex:JP225": "index", "binance-futures:SPY": "etf"} {
		if got := by[name].Kind(); got != kind {
			t.Errorf("%s is %q, want %q", name, got, kind)
		}
	}

	m.Down("popdex", true)
	c = testMarketClient(m.URL) // nothing kept
	c.Futures = NewBinanceFutures(m.URL)
	m.FuturesAnswer(451, "")
	down, failed := read()
	if failed[PopdexVenue] == nil || failed[BinanceFuturesVenue] == nil {
		t.Fatalf("failed: %v", failed)
	}
	if r := down["popdex:NVDA"]; r.Contract == "" || r.Price != nil || r.FundingRate != nil || r.OpenInterestUsd != nil {
		t.Errorf("a number in an outage: %+v", r)
	}
	if r := down["binance-futures:KO"]; r.Contract == "" || r.Price != nil || r.Volume24hUsd != nil {
		t.Errorf("a number in an outage: %+v", r)
	}
}

func TestGiven(t *testing.T) {
	for in, want := range map[string]float64{"0": 0, "0.00": 0, "-0.5": -0.5, "0E-8": 0, "12": 12} {
		if got := given(in); got == nil || *got != want {
			t.Errorf("%q = %v", in, got)
		}
	}
	for _, in := range []string{"", "x", "null", "NaN"} {
		if got := given(in); got != nil {
			t.Errorf("%q = %v", in, *got)
		}
	}
}

func TestLastClose(t *testing.T) {
	at := func(s string) time.Time { x, _ := time.Parse(time.RFC3339, s); return x }
	for _, c := range []struct{ venue, now, want string }{
		{NYSE, "2026-10-06T19:59:00Z", "2026-10-05T20:00:00Z"}, // Tuesday, still open
		{NYSE, "2026-10-06T20:00:00Z", "2026-10-06T20:00:00Z"},
		{NYSE, "2026-10-04T12:00:00Z", "2026-10-02T20:00:00Z"}, // Sunday
		{HKEX, "2026-10-06T04:30:00Z", "2026-10-05T08:00:00Z"}, // the lunch break is no close
	} {
		if got, ok := LastClose(c.venue, at(c.now)); !ok || !got.Equal(at(c.want)) {
			t.Errorf("%s at %s: %v %v, want %s", c.venue, c.now, got, ok, c.want)
		}
	}
	if _, ok := LastClose("NOWHERE", time.Now()); ok {
		t.Error("a venue without a calendar")
	}
}
