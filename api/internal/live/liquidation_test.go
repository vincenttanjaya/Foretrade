package live

import "testing"

// PopDEX answers 0 for a liquidation price it can't estimate. That is not "nothing liquidates it".
func TestVenueWithoutALiquidationPrice(t *testing.T) {
	e := newEnv(t)
	at := func(equity string, positions ...any) Account {
		t.Helper()
		e.exec(t, "delete from live_accounts")
		e.v.accounts[wallet] = map[string]any{"overview": overviewOf(equity, "0.2"), "positions": positions}
		return e.follow(t, wallet)
	}
	p := at("1000", positionOf("NVDAUSDT", "Long", "50", "200", "200", "0")).Positions[0]
	if p.LiquidationPrice == nil || !p.LiquidationEstimated || p.LiquidationUnknown != "" {
		t.Fatalf("a long of 10,000 on 1,000: liquidation %v, estimated %v", show(p.LiquidationPrice), p.LiquidationEstimated)
	}
	// 1000 - 50(200-x) = 50x × (3% + the closing fee's 0.032%)
	near(t, "liquidation", p.LiquidationPrice, 180/(1-0.03032))
	near(t, "move", p.LiquidationMovePct, (180/(1-0.03032)/200-1)*100)

	if p = at("20000", positionOf("NVDAUSDT", "Long", "50", "200", "200", "0")).Positions[0]; p.LiquidationPrice != nil || p.LiquidationUnknown != "" {
		t.Errorf("a long of half the equity: %v, %q", show(p.LiquidationPrice), p.LiquidationUnknown)
	}
	if p = at("1000", positionOf("NVDAUSDT", "Long", "50", "200", "200", "185")).Positions[0]; *p.LiquidationPrice != 185 || p.LiquidationEstimated {
		t.Errorf("the exchange's own price: %v, estimated %v", *p.LiquidationPrice, p.LiquidationEstimated)
	}

	// An isolated position stands on its own margin, and the shared margin is the rest.
	isolated := map[string]any{"marginMode": "Isolated", "initialMargin": "1000", "unPnl": "-200"}
	a := at("2000", positionOf("NVDAUSDT", "Long", "50", "200", "200", "0"), positionOf("TSLAUSDT", "Long", "100", "102", "100", "0", isolated))
	for _, p := range a.Positions {
		want := (100 - 8.0) / (1 - 0.03032) // 800 left of the margin, on 100 shares
		if p.Symbol == "NVDA" {
			want = (200 - 24.0) / (1 - 0.03032) // 1,200 shared, on 50
		}
		near(t, p.Symbol, p.LiquidationPrice, want)
	}
}

// Positions on one stated balance are as safe as all of them together: with one that has no price, how safe isn't known.
func TestSharedBalanceWithoutAPrice(t *testing.T) {
	e := newEnv(t)
	e.Binance.SetPrice("xyz:NVDA", 100)
	id := account(t, e.call(t, e.Cookie, "POST", "/api/live/accounts", map[string]any{"venue": "manual", "label": "Other", "balance": 1000}, 201)).ID
	open := func(symbol string) Account {
		return account(t, e.call(t, e.Cookie, "POST", "/api/live/positions", map[string]any{"accountId": id, "symbol": symbol, "side": "long", "qty": 40, "entry": 100, "leverage": 10}, 201))
	}
	if p := open("NVDA").Positions[0]; p.LiquidationPrice == nil || p.LiquidationUnknown != "" {
		t.Fatalf("alone: %+v", p)
	}
	for _, p := range open("NOSUCHUSDT").Positions {
		want := map[string]string{"NVDA": UnknownOthers, "NOSUCHUSDT": UnknownPrice}[p.Symbol]
		if p.LiquidationPrice != nil || p.LiquidationUnknown != want || p.MarginMode != "cross" {
			t.Errorf("%s: %v %q, want %q, margin %q", p.Symbol, show(p.LiquidationPrice), p.LiquidationUnknown, want, p.MarginMode)
		}
	}
}
