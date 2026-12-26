package main

import "testing"

// The risk page is mounted, behind the session, on the wired account and feeds.
func TestIntegrationRisk(t *testing.T) {
	s := boot(t, options{})
	c := s.signIn(t)
	c.call("POST", "/api/portfolio/reset", map[string]any{"mode": "perp"}, 200)
	c.call("POST", "/api/orders", map[string]any{"symbol": "BTC", "side": "buy", "notional": 100_000}, 200)
	r := c.call("GET", "/api/risk", nil, 200)
	if len(list(t, r, "books")) != 1 || str(t, r, "books.0.account") != "paper" || num(t, r, "books.0.past.days") < 250 || num(t, r, "books.0.positions.0.riskPct") != 100 {
		t.Fatalf("risk: %v", r)
	}
	w := c.call("GET", "/api/risk/what-if?coins=-10&symbol=ETH&size=50000", nil, 200)
	if num(t, w, "before.shock.pnl") >= 0 || num(t, w, "after.gross") <= num(t, w, "before.gross") || len(list(t, w, "after.past.worstDays")) == 0 {
		t.Fatalf("what-if: %v", w)
	}
	c.fail("GET", "/api/risk/what-if", nil, 400, "bad_request")
}
