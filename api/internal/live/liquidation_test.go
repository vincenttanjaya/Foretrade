package live

import (
	"strings"
	"testing"
)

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

// What no exchange's steps can change: a long that is worth less than what is behind it is never liquidated by its own
// price. That needs to be one kind of dollar: a second one backs other contracts, and a coin can fall too.
func TestALongSmallerThanItsMoney(t *testing.T) {
	x := newExchange()
	at := func(qty, entry string, assets ...obj) string {
		t.Helper()
		x.answers[pathAccount] = obj{"totalMarginBalance": "1000", "availableBalance": "600", "totalCrossWalletBalance": "1000", "totalCrossUnPnl": "0", "assets": assets}
		x.answers[pathPositions] = []obj{position("BTCUSDT", "BOTH", qty, entry, "100", "0", "unRealizedProfit", "0")}
		a := Account{Venue: VenueBinance}
		a.fromVenue(reads(t, aBinance(x)))
		return a.Positions[0].LiquidationUnknown
	}
	usdt := asset("USDT", "1000", "600", "50")
	if got := at("9", "100", usdt); got != "" {
		t.Errorf("900 on 1,000, with 50 for maintenance: %q", got)
	}
	for what, got := range map[string]string{
		"too large":     at("9.6", "100", usdt),
		"a short":       at("-1", "100", usdt),
		"a second coin": at("9", "100", asset("USDT", "500", "300", "25"), asset("USDC", "500", "300", "0")),
	} {
		if got != UnknownExchange {
			t.Errorf("%s: %q", what, got)
		}
	}
	x.answers["/fapi/v1/accountConfig"] = obj{"multiAssetsMargin": true}
	if got := at("9", "100", usdt); got != UnknownExchange {
		t.Errorf("other coins behind it: %q", got)
	}
}

// Binance and classic Bitget answer 0 without saying why, and their margin steps are not PopDEX's: nothing is made up
// for them. A unified Bitget account documents 0 as "liquidation will not occur".
func TestOtherVenuesWithoutALiquidationPrice(t *testing.T) {
	const never = "By the estimate"
	for name, c := range map[string]struct {
		venue, answer string
		unified       bool
		says          string
	}{
		"binance":                {VenueBinance, "0", false, "Unknown: the exchange gives no liquidation price"},
		"bitget":                 {VenueBitget, "0", false, "Unknown: the exchange gives no liquidation price"},
		"bitget unified":         {VenueBitget, "0", true, never},
		"bitget unified, silent": {VenueBitget, "", true, "Unknown: the exchange gives no liquidation price"},
	} {
		t.Run(name, func(t *testing.T) {
			e, x := newKeyEnv(t)
			k := binanceKey
			// Many times the equity: a liquidation is near, whatever the steps.
			x.answers[pathPositions] = []obj{position("BTCUSDT", "BOTH", "0.2", "60000", "60000", c.answer)}
			x.answers["/api/v2/mix/position/all-position"] = []obj{bitgetRow("BTCUSDT", "long", "one_way_mode", "200", "100", "liquidationPrice", c.answer)}
			x.answers["/api/v3/position/current-position"] = obj{"list": []obj{{"symbol": "BTCUSDT", "holdMode": "one_way_mode", "posSide": "long", "marginMode": "crossed", "total": "200", "leverage": "20", "avgPrice": "100", "markPrice": "100", "liquidationPrice": c.answer}}}
			if c.venue == VenueBitget {
				if k = bitgetKey; c.unified {
					x.fail[pathInfo] = refusal{400, "40085"}
				}
			}
			p := e.addKey(t, c.venue, k).Positions[0]
			if p.LiquidationPrice != nil || p.LiquidationEstimated || (p.LiquidationUnknown == "") != (c.says == never) || !strings.HasPrefix(p.NoLiquidation(), c.says) {
				t.Errorf("%v %v %q %s", show(p.LiquidationPrice), p.LiquidationEstimated, p.LiquidationUnknown, p.NoLiquidation())
			}
		})
	}
}
