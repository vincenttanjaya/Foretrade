package main

import "testing"

// The holding planner is mounted, behind the session, and reads the wired feeds.
func TestIntegrationHold(t *testing.T) {
	s := boot(t, options{})
	c := s.signIn(t)
	p := c.call("GET", "/api/hold/plan?symbol=BTC&days=30&money=1000&leverage=20", nil, 200)
	if num(t, p, "setup.effective") != 20 || num(t, p, "all.n") == 0 || str(t, p, "terms.contract") != "BTCUSDT" || len(list(t, p, "options")) != 5 {
		t.Fatalf("plan: %v", p)
	}
	shapeAll(t, p, "all.rungs", "leverage liquidatedPct lowPct highPct wonLaterPct")
	if v := c.call("GET", "/api/hold/survival?symbol=BTC&days=30", nil, 200); num(t, v, "all.n") != num(t, p, "all.n") {
		t.Fatalf("survival: %v", v)
	}
	c.fail("GET", "/api/hold/plan?symbol=BTC&days=0.5", nil, 400, "bad_request")
}
