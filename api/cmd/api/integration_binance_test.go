package main

import (
	"net/http"
	"testing"
	"time"
)

// Binance's stock perps from boot to a paper trade: the contracts turn up in
// the catalogue and the venue list, are priced, charted and traded, and once
// Binance refuses the server that is said in one place while NVDA goes on.
func TestIntegrationBinanceStocks(t *testing.T) {
	s := boot(t, options{futures: true})
	c := s.signIn(t)
	var venue any
	eventually(t, 20*time.Second, "Binance's contracts", func() bool {
		venue = list(t, c.call("GET", "/api/market/venues", nil, 200), "venues")[0]
		return str(t, venue, "state") == "ok" && num(t, venue, "only") > 0
	})
	shape(t, venue, "", "venue name state message since retryAt only also")
	shapeAll(t, venue, "also", "of symbol contract")
	if str(t, venue, "venue") != "binance-futures" || str(t, venue, "message") != "" || !isNull(t, venue, "retryAt") {
		t.Fatalf("%v", venue)
	}
	row := func(symbol string) any {
		t.Helper()
		for _, a := range list(t, c.call("GET", "/api/market/assets?scope=named&with=KO,NVDA@BINANCE", nil, 200), "assets") {
			if str(t, a, "symbol") == symbol {
				return a
			}
		}
		t.Fatalf("no row for %s", symbol)
		return nil
	}
	if ko := row("KO"); str(t, ko, "venue") != "binance-futures" || num(t, ko, "price") <= 0 {
		t.Fatalf("%v", ko)
	}
	found := false
	for _, i := range list(t, c.call("GET", "/api/market/instruments", nil, 200), "instruments") {
		found = found || str(t, i, "symbol") == "KO"
	}
	if !found {
		t.Fatal("KO is not in the catalogue")
	}
	if n := len(list(t, c.call("GET", "/api/market/candles?symbol=NVDA@BINANCE&interval=1d&limit=50", nil, 200), "candles")); n != 50 {
		t.Fatalf("%d candles", n)
	}
	d := c.call("GET", "/api/market/derivatives?symbol=KO", nil, 200)
	if str(t, d, "derivatives.venue") != "Binance" || num(t, d, "derivatives.fundingIntervalHours") != 8 {
		t.Fatalf("%v", d)
	}
	if n := s.count(t, "select count(*) from futures_contracts"); n < 5 {
		t.Fatalf("%d contracts stored", n)
	}

	c.call("POST", "/api/portfolio/reset", map[string]any{"mode": "perp"}, 200)
	p := c.call("POST", "/api/orders", map[string]any{"symbol": "KO", "side": "buy", "notional": 4000, "leverage": 20}, 200)
	if num(t, p, "trade.fee") != 2 { // 0.05%
		t.Fatalf("%v", p)
	}
	c.fail("POST", "/api/orders", map[string]any{"symbol": "KO", "side": "buy", "notional": 10, "leverage": 25}, 400, "bad_request")
	if terms := c.call("GET", "/api/portfolio/perp-rules", nil, 200); str(t, at(t, terms, "symbols").(map[string]any)["KO"], "venue") != "Binance" {
		t.Fatalf("%v", terms)
	}

	s.binance.FuturesAnswer(http.StatusUnavailableForLegalReasons, "")
	eventually(t, 30*time.Second, "the refusal", func() bool {
		venue = list(t, c.call("GET", "/api/market/venues", nil, 200), "venues")[0]
		return str(t, venue, "state") == "restricted"
	})
	if str(t, venue, "message") != "Binance doesn't serve this server's location." {
		t.Fatalf("%v", venue)
	}
	if num(t, row("NVDA"), "price") <= 0 {
		t.Fatal("NVDA has no price")
	}
	s.client(t).fail("GET", "/api/market/venues", nil, 401, "unauthorized")
}
