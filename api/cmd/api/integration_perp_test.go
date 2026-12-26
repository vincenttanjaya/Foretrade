package main

import (
	"context"
	"strings"
	"testing"
	"time"
)

const (
	perpKeys         = "feeRate marginEquity marginUsed freeMargin maintenanceMargin marginRatioPct funding fundingMissedHours unpriced liquidationPaused"
	perpPositionKeys = "leverage maxLeverage marginUsed maintenanceMargin liquidationPrice funding"
)

// An account on perp exchange rules, end to end: reset into the mode, its
// published terms and estimates, a leveraged bracket order and a limit order,
// what the rules refuse, funding for the hours the server was off, the
// watcher's liquidation with its notice, and the reset back.
func TestIntegrationPerpAccount(t *testing.T) {
	ready := make(chan struct{}) // the paper loops start once the account is set up, as after a restart
	s := boot(t, options{runtime: &runOptions{worker: func(name string, work func()) {
		if name == "paper" {
			<-ready
		}
		work()
	}}})
	released := false
	release := func() {
		if !released {
			released = true
			close(ready)
		}
	}
	defer release()
	c := s.signIn(t)

	shape(t, c.call("GET", "/api/portfolio", nil, 200), "portfolio", portfolioKeys) // standard: nothing about margin
	c.fail("POST", "/api/portfolio/reset", `{"mode":"isolated"}`, 400, "bad_request")
	c.fail("POST", "/api/orders", `{"symbol":"NVDA","side":"buy","notional":100,"leverage":5}`, 400, "bad_request")
	pf := c.call("POST", "/api/portfolio/reset", `{"mode":"perp"}`, 200)
	shape(t, pf, "portfolio", portfolioKeys+" perp")
	shape(t, pf, "portfolio.perp", perpKeys)
	if str(t, pf, "portfolio.mode") != "perp" || !isNull(t, pf, "portfolio.perp.marginRatioPct") || num(t, pf, "portfolio.perp.freeMargin") != 100_000 {
		t.Fatalf("reset: %v", pf)
	}

	rules := c.call("GET", "/api/portfolio/perp-rules", nil, 200)
	shape(t, rules, "", "asOf feeRate slippage symbols estimates")
	shape(t, rules, "symbols.NVDA", "maxLeverage tiers contract asOf since")
	shapeAll(t, rules, "symbols.NVDA.tiers", "upTo maxLeverage maintenanceRate")
	if num(t, rules, "feeRate") != 0.00032 || num(t, rules, "symbols.NVDA.maxLeverage") != 20 || str(t, rules, "symbols.NVDA.contract") != "NVDAUSDT" || str(t, rules, "symbols.PLTR.contract") != "" ||
		len(list(t, rules, "estimates")) == 0 || at(t, rules, "symbols").(map[string]any)["KIA"] != nil {
		t.Fatalf("rules: %v", rules)
	}

	o := c.call("POST", "/api/orders", `{"symbol":"NVDA","side":"buy","notional":700000,"leverage":18,"stopLoss":200,"takeProfit":260}`, 200)
	shape(t, o, "portfolio.positions.0", positionKeys+" perp")
	shape(t, o, "portfolio.positions.0.perp", perpPositionKeys)
	mark := num(t, o, "portfolio.positions.0.markPrice")
	liq := num(t, o, "portfolio.positions.0.perp.liquidationPrice")
	if !near(num(t, o, "trade.fee"), 700_000*0.00032) || num(t, o, "portfolio.positions.0.perp.leverage") != 18 || num(t, o, "portfolio.positions.0.stopLoss") != 200 ||
		!(liq > 0.90*mark && liq < 0.93*mark) || !(num(t, o, "portfolio.perp.marginRatioPct") > 48) {
		t.Fatalf("order at %v: %v", mark, o)
	}
	for body, code := range map[string]string{
		`{"symbol":"NVDA","side":"buy","notional":100,"leverage":21}`:     "bad_request",
		`{"symbol":"KIA","side":"buy","notional":100}`:                    "bad_request",
		`{"symbol":"NVDA","side":"buy","notional":900000,"leverage":20}`:  "insufficient_buying_power",
		`{"symbol":"AAPL","side":"sell","notional":400000,"leverage":10}`: "insufficient_buying_power",
	} {
		c.fail("POST", "/api/orders", body, 400, code)
	}
	limit := c.call("POST", "/api/alerts", map[string]any{"symbol": "TSLA", "op": "below", "price": 1, "action": "buy", "notional": 1000, "leverage": 7}, 201)
	if num(t, limit, "alert.leverage") != 7 {
		t.Fatalf("limit order: %v", limit)
	}

	// Held over the last two hours while the server was off; the loops then start.
	ctx := context.Background()
	hour := time.Now().UTC().Add(-time.Minute).Truncate(time.Hour)
	for _, sql := range []string{"update trades set created_at = $2 where user_id = $1", "update accounts set funded_to = $2 where user_id = $1"} {
		if _, err := s.db.Exec(ctx, sql, c.id, hour.Add(-119*time.Minute)); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.db.Exec(ctx, "update accounts set funded_to = date_trunc('hour', funded_to) where user_id = $1", c.id); err != nil {
		t.Fatal(err)
	}
	s.binance.SetFunding("popdex:NVDAUSDT", func(time.Time) (float64, bool) { return 0.00002, true })
	release()
	eventually(t, 30*time.Second, "the missed hours' funding", func() bool {
		return len(list(t, c.call("GET", "/api/portfolio/funding", nil, 200), "entries")) >= 2
	})
	entries := c.call("GET", "/api/portfolio/funding?limit=2", nil, 200)
	shapeAll(t, entries, "entries", "kind symbol at qty price rate amount")
	c.fail("GET", "/api/portfolio/funding?limit=0", nil, 400, "bad_request")
	if e := at(t, entries, "entries.0"); str(t, e, "kind") != "funding" || !near(num(t, e, "amount"), -num(t, e, "qty")*num(t, e, "price")*0.00002) || num(t, e, "amount") >= 0 {
		t.Fatalf("funding: %v", entries)
	}
	pf = c.call("GET", "/api/portfolio", nil, 200)
	paid := num(t, pf, "portfolio.perp.funding")
	if !(paid < 0) || num(t, pf, "portfolio.positions.0.perp.funding") != paid || num(t, pf, "portfolio.perp.fundingMissedHours") != 0 {
		t.Fatalf("after funding: %v", pf)
	}

	// Through the stop and the liquidation price at once, with the stop taken off: the account is closed at the mark.
	c.call("PATCH", "/api/portfolio/positions/NVDA", `{"stopLoss":null}`, 200)
	s.binance.SetPrice("xyz:NVDA", liq*0.99)
	eventually(t, 45*time.Second, "the liquidation", func() bool {
		return len(list(t, c.call("GET", "/api/portfolio", nil, 200), "portfolio.positions")) == 0
	})
	pf = c.call("GET", "/api/portfolio", nil, 200)
	tr := at(t, c.call("GET", "/api/portfolio/trades?limit=1", nil, 200), "trades.0")
	if str(t, tr, "source") != "liquidation" || !near(num(t, tr, "price"), liq*0.99*0.9998) || !strings.HasPrefix(str(t, tr, "note"), "Liquidated:") ||
		num(t, pf, "portfolio.equity") < 0 || num(t, pf, "portfolio.equity") > 50_000 || !near(num(t, pf, "portfolio.equity"), 100_000+num(t, pf, "portfolio.realizedPnl")) {
		t.Fatalf("liquidated: %v %v", tr, pf)
	}
	notice := at(t, c.call("GET", "/api/notifications", nil, 200), "items.0")
	if str(t, notice, "kind") != "liquidation" || str(t, notice, "title") != "Liquidated · NVDA" {
		t.Fatalf("notice: %v", notice)
	}
	total := 0.0
	for _, src := range list(t, c.call("GET", "/api/portfolio/attribution", nil, 200), "sources") {
		total += num(t, src, "totalPnl")
	}
	if d := total - num(t, pf, "portfolio.totalPnl"); d > 0.05 || d < -0.05 {
		t.Fatalf("attribution %v, account %v", total, num(t, pf, "portfolio.totalPnl"))
	}

	if pf = c.call("POST", "/api/portfolio/reset", nil, 200); str(t, pf, "portfolio.mode") != "perp" || num(t, pf, "portfolio.perp.funding") != 0 {
		t.Fatalf("a bare reset keeps the rules: %v", pf)
	}
	shape(t, c.call("POST", "/api/portfolio/reset", `{"mode":"standard"}`, 200), "portfolio", portfolioKeys)
}
