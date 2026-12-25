package live

import (
	"encoding/json"
	"math"
	"strings"
	"sync"
	"testing"
	"time"
)

func realized(t testing.TB, m map[string]json.RawMessage) float64 {
	t.Helper()
	var v float64
	if err := json.Unmarshal(m["realizedPnl"], &v); err != nil {
		t.Fatal(err)
	}
	return v
}

func TestManualPosition(t *testing.T) {
	e := newEnv(t)
	e.Binance.SetPrice("xyz:NVDA", 180)
	opened := time.Now().UTC().Add(-72 * time.Hour).Truncate(time.Second)
	body := map[string]any{"symbol": "nvdausdt", "side": "long", "qty": 10, "entry": 200, "leverage": 20, "stop": 170, "target": 260, "fees": 2, "openedAt": opened}
	got := e.call(t, e.Cookie, "POST", "/api/live/positions", body, 201)
	a := account(t, got)
	if a.Venue != VenueManual || a.Label != "By hand" || !a.Estimated || a.SyncedAt != nil || a.Equity != nil || a.EffectiveLeverage != nil || len(a.Positions) != 1 {
		t.Fatalf("account %+v", a)
	}
	p := a.Positions[0]
	if p.Symbol != "NVDA" || p.VenueSymbol != "NVDAUSDT" || !p.Known || p.MarkSource != "Hyperliquid" || p.Stops != "set" || p.MarginMode != "isolated" || !p.OpenedAt.Equal(opened) {
		t.Fatalf("position %+v", p)
	}
	near(t, "mark", p.Mark, 180)
	near(t, "pnl", p.UnrealizedPnl, -200)
	near(t, "margin", p.Margin, 100)
	near(t, "pnl of margin", p.UnrealizedPctMargin, -200)
	near(t, "loss at the stop from here", p.Stop.Change, -100)
	near(t, "result at the stop", &p.Stop.Pnl, -300)
	near(t, "result at the target", &p.Target.Pnl, 600)
	near(t, "fees", p.Fees, 2)
	// 20x at 200 with the price at 180: liquidated already, which the estimate says by a price above the mark.
	if !p.LiquidationEstimated || p.LiquidationPrice == nil || *p.LiquidationPrice < 180 {
		t.Errorf("liquidation %v", show(p.LiquidationPrice))
	}

	// Edited: at 5x, one more at the same price.
	body["leverage"], body["qty"], body["stop"] = 5, 11, nil
	a = account(t, e.call(t, e.Cookie, "PUT", "/api/live/positions/"+p.ID, body, 200))
	p = a.Positions[0]
	if p.Stops != "none" || p.Stop != nil || p.LiquidationPrice == nil || *p.LiquidationPrice >= 180 || *p.LiquidationMovePct >= 0 {
		t.Fatalf("edited %+v, liquidation %v", p, show(p.LiquidationPrice))
	}
	near(t, "leverage", p.Leverage, 5)

	// Closed in two parts, the second by leaving the size out.
	if w := e.Do("POST", "/api/live/positions/"+p.ID+"/close", map[string]any{"price": 210, "qty": 12}); w.Code != 400 {
		t.Errorf("more than it holds: %d", w.Code)
	}
	if w := e.Do("POST", "/api/live/positions/"+p.ID+"/close", map[string]any{"price": 210, "at": opened.Add(-time.Hour)}); w.Code != 400 {
		t.Errorf("before it opened: %d", w.Code)
	}
	got = e.call(t, e.Cookie, "POST", "/api/live/positions/"+p.ID+"/close", map[string]any{"price": 210, "qty": 1, "fee": 0.5}, 200)
	if r := realized(t, got); r != 10 {
		t.Errorf("realized %v", r)
	}
	near(t, "fees paid so far", account(t, got).Positions[0].Fees, 2.5)
	body["qty"], body["entry"] = 10, 190
	if w := e.Do("PUT", "/api/live/positions/"+p.ID, body); w.Code != 409 {
		t.Errorf("a new entry after a part closed = %d %s", w.Code, w.Body)
	}
	body["entry"], body["stop"] = 200, 175
	e.call(t, e.Cookie, "PUT", "/api/live/positions/"+p.ID, body, 200)
	got = e.call(t, e.Cookie, "POST", "/api/live/positions/"+p.ID+"/close", map[string]any{"price": 190}, 200)
	if r := realized(t, got); r != -100 || len(account(t, got).Positions) != 0 {
		t.Errorf("realized %v, left %+v", r, account(t, got).Positions)
	}
	if w := e.Do("POST", "/api/live/positions/"+p.ID+"/close", map[string]any{"price": 190}); w.Code != 409 {
		t.Errorf("closed twice = %d", w.Code)
	}

	fills, err := e.Fills(t.Context(), e.User, opened)
	if err != nil || len(fills) != 3 {
		t.Fatalf("fills %+v %v", fills, err)
	}
	if f := fills[0]; f.Side != "buy" || f.Qty != 11 || f.Price != 200 || f.PositionSide != Long || !f.At.Equal(opened) || f.Fee != 2 {
		t.Errorf("opening fill %+v", f)
	}
	sum := 0.0
	for _, f := range fills {
		sum += *f.RealizedPnl
	}
	if math.Abs(sum+90) > 1e-9 {
		t.Errorf("realized in all %v", sum)
	}
	if later, err := e.Fills(t.Context(), e.User, opened.Add(time.Hour)); err != nil || len(later) != 2 {
		t.Errorf("since an hour later: %d %v", len(later), err)
	}

	// A mistake is deleted with its fills.
	e.call(t, e.Cookie, "DELETE", "/api/live/positions/"+p.ID, nil, 204)
	if fills, err := e.Fills(t.Context(), e.User, time.Time{}); err != nil || len(fills) != 0 {
		t.Errorf("left %+v %v", fills, err)
	}
}

// With a balance the positions share it: what one loses, the other's liquidation feels.
func TestManualBalance(t *testing.T) {
	e := newEnv(t)
	e.Binance.SetPrice("xyz:NVDA", 100)
	e.Binance.SetPrice("xyz:TSLA", 100)
	id := account(t, e.call(t, e.Cookie, "POST", "/api/live/accounts", map[string]any{"venue": "manual", "label": "Binance", "balance": 1000}, 201)).ID
	open := func(symbol, side string, qty, entry float64) Account {
		return account(t, e.call(t, e.Cookie, "POST", "/api/live/positions",
			map[string]any{"accountId": id, "symbol": symbol, "side": side, "qty": qty, "entry": entry, "leverage": 10, "openedAt": time.Now().Add(-time.Hour)}, 201))
	}
	a := open("NVDA", "long", 40, 100)
	near(t, "equity", a.Equity, 1000)
	near(t, "effective leverage", a.EffectiveLeverage, 4)
	alone := *a.Positions[0].LiquidationMovePct
	if a.Positions[0].MarginMode != "cross" || alone >= -10 || a.MarginRatioPct == nil || *a.MarginRatioPct <= 0 || *a.MarginRatioPct >= 100 {
		t.Fatalf("alone %+v ratio %v", a.Positions[0], show(a.MarginRatioPct))
	}
	a = open("TSLA", "long", 10, 130) // 300 under water
	near(t, "equity", a.Equity, 700)
	near(t, "effective leverage", a.EffectiveLeverage, 5000.0/700)
	for _, p := range a.Positions {
		if p.Symbol == "NVDA" && math.Abs(*p.LiquidationMovePct) >= math.Abs(alone) {
			t.Errorf("liquidation %v%% away, was %v%%", *p.LiquidationMovePct, alone)
		}
	}
	// Closing realizes the loss: the equity stays, less the fee.
	for _, p := range a.Positions {
		if p.Symbol == "TSLA" {
			a = account(t, e.call(t, e.Cookie, "POST", "/api/live/positions/"+p.ID+"/close", map[string]any{"price": 100, "fee": 1}, 200))
		}
	}
	near(t, "balance", a.Balance, 699)
	near(t, "equity after closing", a.Equity, 699)
	// A new statement of the balance starts from now.
	a = account(t, e.call(t, e.Cookie, "PATCH", "/api/live/accounts/"+id, map[string]any{"balance": 800}, 200))
	near(t, "balance as stated", a.Balance, 800)
	a = account(t, e.call(t, e.Cookie, "PATCH", "/api/live/accounts/"+id, map[string]any{"balance": nil, "label": "Second"}, 200))
	if a.Balance != nil || a.Equity != nil || a.Label != "Second" || a.Positions[0].MarginMode != "isolated" {
		t.Errorf("balance forgotten: %+v", a)
	}
}

func TestManualSymbolWithoutPrice(t *testing.T) {
	e := newEnv(t)
	a := account(t, e.call(t, e.Cookie, "POST", "/api/live/positions", map[string]any{"symbol": "NOSUCHUSDT", "side": "short", "qty": 1, "entry": 10, "leverage": 3, "stop": 12}, 201))
	p := a.Positions[0]
	if p.Known || p.Symbol != "NOSUCHUSDT" || p.Mark != nil || p.UnrealizedPnl != nil || p.LiquidationPrice != nil || a.UnrealizedPnl != nil || p.Stop.MovePct != nil {
		t.Errorf("made up: %+v", p)
	}
	near(t, "the result at the stop needs no price", &p.Stop.Pnl, -2)
}

func TestCloseTwiceAtOnce(t *testing.T) {
	e := newEnv(t)
	p := account(t, e.call(t, e.Cookie, "POST", "/api/live/positions", map[string]any{"symbol": "NVDA", "side": "short", "qty": 2, "entry": 100, "leverage": 3}, 201)).Positions[0]
	codes := make([]int, 6)
	var wg sync.WaitGroup
	for i := range codes {
		wg.Go(func() {
			codes[i] = e.Do("POST", "/api/live/positions/"+p.ID+"/close", map[string]any{"price": 90}).Code
		})
	}
	wg.Wait()
	done := 0
	for _, c := range codes {
		if c == 200 {
			done++
		} else if c != 409 {
			t.Errorf("status %d", c)
		}
	}
	fills, err := e.Fills(t.Context(), e.User, time.Time{})
	if done != 1 || err != nil || len(fills) != 2 {
		t.Errorf("closed %d times, %d fills %v", done, len(fills), err)
	}
}

func TestAccountKindsStayApart(t *testing.T) {
	e := newEnv(t)
	e.v.accounts[wallet] = map[string]any{"overview": overviewOf("1000", "0")}
	read := e.follow(t, wallet).ID
	for _, c := range []struct {
		path string
		body map[string]any
	}{
		{"/api/live/positions", map[string]any{"accountId": read, "symbol": "NVDA", "side": "long", "qty": 1, "entry": 1, "leverage": 1}},
		{"/api/live/import", map[string]any{"accountId": read, "csv": "time,symbol,side,qty,price\n2026-12-01 10:00:00,NVDA,buy,1,100\n"}},
	} {
		if w := e.Do("POST", c.path, c.body); w.Code != 400 {
			t.Errorf("%s into an account that is read = %d %s", c.path, w.Code, w.Body)
		}
	}
	if w := e.Do("PATCH", "/api/live/accounts/"+read, map[string]any{"balance": 5}); w.Code != 400 || !strings.Contains(w.Body.String(), "PopDEX") {
		t.Errorf("a balance for an account that is read = %d %s", w.Code, w.Body)
	}
}
