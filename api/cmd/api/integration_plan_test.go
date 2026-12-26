package main

import "testing"

// The user's own rules, end to end: nothing on at first, a stop-me rule refuses
// an order sent by hand, a reminder asks for a tick and is remembered, the check
// says the same beforehand, closing is never held up, and loosening waits.
func TestIntegrationPlan(t *testing.T) {
	s := boot(t, options{})
	c, other := s.signIn(t), s.signIn(t)

	set := c.call("GET", "/api/plan/rules", nil, 200)
	shape(t, set, "", "timeZone nextTimeZone rules pending suggested")
	shapeAll(t, set, "suggested", "key mode value unit losses")
	if len(list(t, set, "rules")) != 0 || len(list(t, set, "suggested")) != 12 || str(t, set, "timeZone") != "" {
		t.Fatalf("before any rule: %v", set)
	}
	c.call("POST", "/api/orders", `{"symbol":"ETH","side":"buy","notional":1000}`, 200)

	set = c.call("PUT", "/api/plan/rules", `{"timeZone":"Asia/Jakarta","rules":[{"key":"stopRequired","mode":"stop","value":0},{"key":"riskPerTrade","mode":"remind","value":1}]}`, 200)
	if len(list(t, set, "rules")) != 2 || str(t, set, "timeZone") != "Asia/Jakarta" {
		t.Fatalf("saved: %v", set)
	}
	c.fail("PUT", "/api/plan/rules", `{"timeZone":"Asia/Jakarta"}`, 400, "bad_request")
	c.fail("PUT", "/api/plan/rules", `{"timeZone":"Asia/Jakarta","rules":[{"key":"riskPerTrade","mode":"stop","value":-1}]}`, 400, "bad_request")

	c.fail("POST", "/api/orders", `{"symbol":"BTC","side":"buy","notional":50000}`, 409, "rule_blocked")
	const risky = `{"symbol":"BTC","side":"buy","notional":50000,"stopLoss":95000`
	c.fail("POST", "/api/orders", risky+`}`, 409, "rule_reminder")
	check := c.call("POST", "/api/plan/check", risky+`}`, 200)
	shape(t, check, "", "level lines rules fits price")
	shapeAll(t, check, "lines", "key level tick text")
	if str(t, check, "level") != "careful" {
		t.Fatalf("check: %v", check)
	}
	c.call("POST", "/api/orders", risky+`,"accept":["riskPerTrade"]}`, 200)
	c.fail("PATCH", "/api/portfolio/positions/BTC", `{"stopLoss":null}`, 409, "rule_blocked")

	size := c.call("POST", "/api/plan/size", `{"symbol":"BTC","side":"buy","riskPct":1,"stopLoss":95000}`, 200)
	shape(t, size, "", "equity entry size range stops")
	shape(t, size, "size", "qty notional riskUsd costs stopPct leverage margin fits liquidated liquidation warning")
	shapeAll(t, size, "stops", "ranges price pct")

	c.call("POST", "/api/portfolio/close", `{"symbol":"ETH"}`, 200)
	past := c.call("GET", "/api/plan/overrides", nil, 200)
	shape(t, past, "", "days overrides worst")
	shapeAll(t, past, "overrides", "tradeId symbol side key text ticked at pnl")
	if len(list(t, past, "overrides")) != 1 || str(t, past, "overrides.0.key") != "riskPerTrade" || !isNull(t, past, "overrides.0.pnl") {
		t.Fatalf("overrides: %v", past)
	}
	today := c.call("GET", "/api/plan/today", nil, 200)
	shape(t, today, "", "timeZone rules equity day week openRiskUsd openRiskPct unstopped leverage positions losingStreak coolDownUntil")
	shape(t, today, "day", "endsAt pnl pnlPct limitUsd mode hit reachedAt")

	// The same rules on a real account, and the trade in the journal: neither stops nor counts with paper.
	added := c.call("POST", "/api/live/accounts", `{"venue":"manual","label":"Main"}`, 201)
	pos := c.call("POST", "/api/live/positions", `{"accountId":"`+str(t, added, "account.id")+`","symbol":"ETH","side":"long","qty":1,"entry":4000,"leverage":5}`, 201)
	real := c.call("GET", "/api/plan/real", nil, 200)
	shape(t, real, "", "timeZone rules accounts")
	shapeAll(t, real, "accounts", "id name venue syncedAt unread day week findings")
	shape(t, real, "accounts.0.day", "pnl estimated note")
	shapeAll(t, real, "accounts.0.findings", "key mode level text")
	if str(t, real, "accounts.0.findings.0.key") != "riskPerTrade" && str(t, real, "accounts.0.findings.0.key") != "stopRequired" || len(list(t, real, "accounts.0.findings")) != 2 {
		t.Fatalf("real account: %v", real)
	}
	c.call("POST", "/api/live/positions/"+str(t, pos, "positionId")+"/close", `{"price":3900}`, 200)
	book := c.call("GET", "/api/journal/trades?account=real", nil, 200)
	if len(list(t, book, "trades")) != 1 || str(t, book, "trades.0.status") != "closed" || str(t, book, "trades.0.account") != "real" {
		t.Fatalf("real journal: %v", book)
	}
	stats := c.call("GET", "/api/journal/stats?account=paper", nil, 200)
	if num(t, stats, "trades") != 1 || len(list(t, stats, "accounts")) != 0 {
		t.Fatalf("paper figures: %v", stats)
	}
	if theirs := other.call("GET", "/api/plan/real", nil, 200); len(list(t, theirs, "accounts")) != 0 {
		t.Fatalf("someone else's accounts: %v", theirs)
	}

	set = c.call("PUT", "/api/plan/rules", `{"timeZone":"Asia/Jakarta","rules":[]}`, 200) // the reminder goes now, the stop-me rule tomorrow
	if len(list(t, set, "rules")) != 1 || len(list(t, set, "pending")) != 1 || !isNull(t, set, "pending.0.rule") {
		t.Fatalf("turned off: %v", set)
	}
	c.fail("POST", "/api/orders", `{"symbol":"SOL","side":"buy","notional":1000}`, 409, "rule_blocked")

	if theirs := other.call("GET", "/api/plan/rules", nil, 200); len(list(t, theirs, "rules")) != 0 {
		t.Fatalf("someone else's rules: %v", theirs)
	}
	other.call("POST", "/api/orders", `{"symbol":"SOL","side":"buy","notional":1000}`, 200)
}
