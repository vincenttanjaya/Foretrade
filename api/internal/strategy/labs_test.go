package strategy

import (
	"net/http"
	"slices"
	"testing"
	"time"

	"github.com/vincenttanjaya/Foretrade/api/internal/app/apptest"
	"github.com/vincenttanjaya/Foretrade/api/internal/market"
)

// A built-in added after the launch must not claim bars its author could see
// as live results: every one carries a date, and it is not the launch's unless
// it is one of the eight that launched.
func TestAddedLabsCarryTheirOwnDate(t *testing.T) {
	launched := []string{"BTC EMA Trend Rider", "ETH RSI Dip Buyer", "SOL Bollinger Breakout", "LINK MACD Momentum",
		"BTC Donchian Turtle", "ETH Golden Cross", "DOGE Volume Breakout", "AVAX Long/Short Trend"}
	for _, l := range labs {
		since := labsSince(l.spec.Name)
		if old := slices.Contains(launched, l.spec.Name); old != since.Equal(labsCreated) || since.Truncate(24*time.Hour) != since {
			t.Errorf("%s: since %v", l.spec.Name, since)
		}
	}
	for name := range labsAdded {
		if !slices.ContainsFunc(labs, func(l labsStrategy) bool { return l.spec.Name == name }) {
			t.Errorf("no built-in is called %q", name)
		}
	}
}

// Between its commit and its date a built-in's backtest ends with the last
// closed bar, never the open one, and it has no forward yet.
func TestLabsBeforeTheirDate(t *testing.T) {
	defer func(added map[string]time.Time) { labsAdded = added }(labsAdded)
	tomorrow := time.Now().UTC().Truncate(24 * time.Hour).Add(24 * time.Hour)
	labsAdded = map[string]time.Time{"NVDA SuperTrend": tomorrow, "TSLA ATR Trailing Stop": tomorrow}
	e := apptest.New(t, Register, apptest.Options{})
	s := apptest.JSON[got](t, e.Do("GET", "/api/strategies/"+nameID("NVDA SuperTrend"), nil)).Strategy
	sec := market.BarSeconds(s.Spec.Interval)
	if s.Metrics.Trades == 0 || s.Metrics.EndT+sec > time.Now().Unix() || !s.CreatedAt.Equal(tomorrow) {
		t.Fatalf("backtest of %d trades ends %d, created %v", s.Metrics.Trades, s.Metrics.EndT, s.CreatedAt)
	}
	if s.Forward == nil || s.Forward.Metrics != nil || s.Forward.Reason == nil || *s.Forward.Reason != "too_new" {
		t.Fatalf("forward: %+v", s.Forward)
	}
}

// The stock built-ins read another source than the crypto ones: its outage
// leaves them out of the board instead of taking the board down.
func TestLabsOutlastOneMarketsOutage(t *testing.T) {
	e := apptest.New(t, Register, apptest.Options{})
	top := func() int {
		w := e.Do("GET", "/api/strategies?scope=top", nil)
		if w.Code != http.StatusOK {
			t.Fatalf("top: %d %s", w.Code, w.Body)
		}
		return len(apptest.JSON[struct{ Strategies []Summary }](t, w).Strategies)
	}
	e.Binance.Down("xyz:NVDA", true)
	if n := top(); n != len(labs)-1 {
		t.Fatalf("NVDA down: %d built-ins", n)
	}
	if w := e.Do("GET", "/api/strategies/"+nameID("NVDA SuperTrend"), nil); w.Code != http.StatusBadGateway {
		t.Fatalf("NVDA detail: %d %s", w.Code, w.Body)
	}
	if w := e.Do("GET", "/api/strategies/"+nameID("BTC EMA Trend Rider"), nil); w.Code != http.StatusOK {
		t.Fatalf("BTC detail: %d %s", w.Code, w.Body)
	}
	e.Binance.Down("xyz:NVDA", false)
	if n := top(); n != len(labs) {
		t.Fatalf("back up: %d built-ins", n)
	}
}
