package live

import (
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/vincenttanjaya/Foretrade/api/internal/live/readonly"
	"github.com/vincenttanjaya/Foretrade/api/internal/market"
)

// The answers here have the fields and spellings of the exchanges' own
// documentation and SDK samples; nobody has seen a live one yet.

// position is a row of /fapi/v3/positionRisk.
func position(symbol, side, amount, entry, mark, liquidation string, more ...any) obj {
	o := obj{"symbol": symbol, "positionSide": side, "positionAmt": amount, "entryPrice": entry, "breakEvenPrice": entry, "markPrice": mark, "unRealizedProfit": "12.5", "liquidationPrice": liquidation,
		"isolatedMargin": "0", "notional": "0", "marginAsset": "USDT", "isolatedWallet": "0", "initialMargin": "100", "maintMargin": "10", "positionInitialMargin": "80", "openOrderInitialMargin": "20",
		"adl": 2, "bidNotional": "0", "askNotional": "0", "updateTime": 1720736417660}
	for i := 0; i < len(more); i += 2 {
		o[more[i].(string)] = more[i+1]
	}
	return o
}

func aBinance(x *exchange) *binance {
	return &binance{ask: readonly.New(x), key: readonly.Key{Key: binanceKey.Key, Secret: binanceKey.Secret}}
}

func listNvidia(t testing.TB) {
	t.Helper()
	market.RestoreFutures([]market.FuturesContract{{Contract: "NVDAUSDT", Base: "NVDA", Quote: "USDT", Margin: "USDT", Type: "TRADIFI_PERPETUAL", UnderlyingType: "EQUITY", Status: "TRADING", FundingHours: 8,
		TickSize: 0.01, StepSize: 0.01, MinQty: 0.01, MaxMarketQty: 1000, MinNotional: 5, LiquidationFee: 0.01, Onboard: time.Now().Add(-90 * 24 * time.Hour), AsOf: time.Now()}})
	t.Cleanup(func() { market.RestoreFutures(nil) })
	if len(market.FuturesInstruments()) != 1 {
		t.Fatal("NVDAUSDT is not listed")
	}
}

func TestBinancePositions(t *testing.T) {
	listNvidia(t)
	x := newExchange()
	x.answers[pathPositions] = []obj{
		position("BTCUSDT", "BOTH", "-0.5", "60000", "62000", "80000"),
		position("NVDAUSDT", "BOTH", "10", "180", "190", "150", "isolatedWallet", "400", "isolatedMargin", "412.5"),
		position("ETHUSDT", "LONG", "2", "3000", "3100", "0"),
		position("ETHUSDT", "SHORT", "-1", "3000", "3100", "9000"),
		position("SPXUSDT", "BOTH", "100", "1.2", "1.3", "0.5"), // a coin named SPX, not the index
		position("ETHBTC", "BOTH", "1", "0.05", "0.051", "0.01", "marginAsset", "BTC"),
		position("SOLUSDT", "BOTH", "0", "0", "150", "0"), // only an order
	}
	s := reads(t, aBinance(x))
	if len(s.Positions) != 6 {
		t.Fatalf("%+v", s.Positions)
	}
	btc, nvda, long, short, spx, cross := s.Positions[0], s.Positions[1], s.Positions[2], s.Positions[3], s.Positions[4], s.Positions[5]
	if btc.Symbol != "BTC" || btc.Side != Short || btc.Qty != 0.5 || btc.Hedged || btc.MarginMode != "cross" || *btc.Margin != 80 || *btc.Leverage != 20 || *btc.Liquidation != 80000 || *btc.Unrealized != 12.5 {
		t.Errorf("BTC %+v", btc)
	}
	if nvda.Symbol != "NVDA@BINANCE" || nvda.MarginMode != "isolated" || *nvda.Margin != 400 || *nvda.Leverage != 5 {
		t.Errorf("NVDA %+v", nvda)
	}
	if !long.Hedged || long.Side != Long || short.Side != Short || short.Qty != 1 || long.Liquidation != nil || long.Leverage != nil || long.MarginMode != "" {
		t.Errorf("hedged %+v %+v", long, short)
	}
	if spx.Symbol != "SPXUSDT" || cross.Symbol != "ETHBTC" || cross.Mark != nil || cross.Unrealized != nil {
		t.Errorf("own names %+v %+v", spx, cross)
	}
	if btc.Funding != nil || btc.Fees != nil || btc.OpenedAt != nil || btc.Rate != nil {
		t.Errorf("claims what Binance does not say: %+v", btc)
	}
	if n := x.count("/fapi/v1/symbolConfig"); n != 1 {
		t.Errorf("settings read %d times", n)
	}
	for name, change := range map[string][]any{"no price": {"markPrice", ""}, "NaN": {"positionAmt", "NaN"}, "a new side": {"positionSide", "UP"}, "an array": {"symbol", ""}} {
		x.answers[pathPositions] = []obj{position("BTCUSDT", "BOTH", "1", "1", "1", "0", change...)}
		if _, err := read(t.Context(), aBinance(x)); !isUpstream(err) {
			t.Errorf("%s: believed it, %v", name, err)
		}
	}
}

func TestBinanceMargin(t *testing.T) {
	x := newExchange()
	overview := func(multi any, account obj) overview {
		t.Helper()
		x.answers["/fapi/v1/accountConfig"], x.answers[pathAccount] = obj{"multiAssetsMargin": multi}, account
		o, at, err := aBinance(x).Overview(t.Context())
		if err != nil || time.Since(at).Abs() > time.Minute {
			t.Fatal(err, at)
		}
		return o
	}
	held := func(symbol, maintenance, wallet string) obj {
		return obj{"symbol": symbol, "positionSide": "BOTH", "maintMargin": maintenance, "isolatedMargin": wallet, "isolatedWallet": wallet}
	}
	// Each dollar by itself: USDC is closest to being used up. The isolated position's own maintenance is not the cross margin's; BNB is no dollar.
	o := overview(false, obj{"totalMarginBalance": "1000", "assets": []obj{asset("USDT", "1000", "600", "150"), asset("USDC", "200", "100", "60"), asset("BNB", "5", "5", "0")},
		"positions": []obj{held("BTCUSDT", "50", "0"), held("NVDAUSDT", "100", "300"), held("ETHUSDC", "60", "0")}})
	if near(t, "ratio", o.MarginRatio, 0.3); o.Equity != 1200 || *o.FreeMargin != 700 {
		t.Errorf("single %+v", o)
	}
	// A contract with an end day is named after it.
	o = overview(false, obj{"totalMarginBalance": "1000", "assets": []obj{asset("USDT", "1000", "600", "150")}, "positions": []obj{held("BTCUSDT_270326", "100", "300")}})
	near(t, "ratio with a dated contract", o.MarginRatio, 0.05)
	o = overview(true, obj{"totalMarginBalance": "1500", "availableBalance": "900", "totalCrossWalletBalance": "1100", "totalCrossUnPnl": "-100", "assets": []obj{asset("BNB", "5", "5", "0")},
		"positions": []obj{held("BTCUSDT", "50", "0"), held("NVDAUSDT", "100", "300"), held("ETHUSDC", "60", "0")}})
	if near(t, "ratio", o.MarginRatio, 0.11); o.Equity != 1500 || *o.FreeMargin != 900 {
		t.Errorf("multi %+v", o)
	}
	o = overview(false, obj{"totalMarginBalance": "-5", "assets": []obj{asset("USDT", "-5", "0", "50")}, "positions": []obj{held("BTCUSDT", "50", "0")}})
	if *o.MarginRatio < 1 {
		t.Errorf("nothing left looks safe: %v", *o.MarginRatio)
	}
	for name, a := range map[string]obj{"no total": {"assets": []obj{}}, "text": {"totalMarginBalance": "1", "assets": []obj{asset("USDT", "lots", "0", "0")}}} {
		x.answers[pathAccount] = a
		if _, _, err := aBinance(x).Overview(t.Context()); !isUpstream(err) {
			t.Errorf("%s: %v", name, err)
		}
	}
	x.answers["/fapi/v1/accountConfig"], x.answers[pathAccount] = obj{}, newExchange().answers[pathAccount]
	if _, _, err := aBinance(x).Overview(t.Context()); !isUpstream(err) {
		t.Errorf("the kind of margin is not told: %v", err)
	}
}

func order(symbol, kind, side, positionSide, stop, qty string, more ...any) obj {
	o := obj{"symbol": symbol, "type": kind, "origType": kind, "side": side, "positionSide": positionSide, "stopPrice": stop, "price": "0", "origQty": qty, "executedQty": "0", "reduceOnly": true, "closePosition": false,
		"status": "NEW", "orderId": 1917641, "time": 1579276756075}
	for i := 0; i < len(more); i += 2 {
		o[more[i].(string)] = more[i+1]
	}
	return o
}

func algo(symbol, kind, side, positionSide, trigger, qty string, more ...any) obj {
	o := obj{"algoId": 2148627, "algoType": "CONDITIONAL", "orderType": kind, "symbol": symbol, "side": side, "positionSide": positionSide, "quantity": qty, "algoStatus": "NEW", "triggerPrice": trigger, "price": "0",
		"tpTriggerPrice": "0.000", "slTriggerPrice": "0.000", "closePosition": false, "reduceOnly": true}
	for i := 0; i < len(more); i += 2 {
		o[more[i].(string)] = more[i+1]
	}
	return o
}

func TestBinanceStops(t *testing.T) {
	x := newExchange()
	bySymbol := func(rows ...obj) func(url.Values) any {
		return func(q url.Values) any {
			out := []obj{}
			for _, r := range rows {
				if q.Get("symbol") == "" || r["symbol"] == q.Get("symbol") {
					out = append(out, r)
				}
			}
			return out
		}
	}
	x.answers[pathPositions] = []obj{
		position("BTCUSDT", "BOTH", "2", "100", "110", "50"), position("ETHUSDT", "LONG", "5", "100", "110", "50"), position("ETHUSDT", "SHORT", "-5", "100", "110", "500"),
		position("SOLUSDT", "BOTH", "-3", "100", "110", "500"), position("XRPUSDT", "BOTH", "3", "100", "110", "50"), position("ADAUSDT", "BOTH", "3", "100", "110", "50"),
	}
	x.answers[pathOrders] = bySymbol(
		order("BTCUSDT", "STOP_MARKET", "SELL", "BOTH", "95", "2", "executedQty", "0.5"),
		order("BTCUSDT", "LIMIT", "SELL", "BOTH", "0", "1", "price", "130"),
		order("BTCUSDT", "LIMIT", "SELL", "BOTH", "0", "1", "price", "140", "reduceOnly", false), // may turn the position around: no target
		order("BTCUSDT", "LIMIT", "BUY", "BOTH", "0", "1", "price", "90", "reduceOnly", false),   // adds
		order("DOGEUSDT", "STOP_MARKET", "SELL", "BOTH", "95", "2"),                              // nothing held there
		order("XRPUSDT", "TRAILING_STOP_MARKET", "SELL", "BOTH", "0", "3", "priceRate", "0.3"),
		order("ADAUSDT", "STOP_MARKET", "SELL", "BOTH", "95", "3", "reduceOnly", false),
	)
	x.answers[pathAlgo] = bySymbol(
		algo("BTCUSDT", "TAKE_PROFIT_MARKET", "SELL", "BOTH", "150", "0", "closePosition", true, "reduceOnly", false),
		algo("ETHUSDT", "STOP_MARKET", "SELL", "LONG", "90", "5", "reduceOnly", false), // hedge mode: the side tells
		algo("ETHUSDT", "STOP", "BUY", "SHORT", "120", "2", "reduceOnly", false),
		algo("ETHUSDT", "STOP_MARKET", "BUY", "LONG", "130", "5", "reduceOnly", false), // opens
		algo("SOLUSDT", "STOP_MARKET", "BUY", "BOTH", "120", "3", "algoStatus", "TRIGGERING"),
	)
	want := strings.TrimSpace(`
ADAUSDT   target=false 0 x0
BTCUSDT sell  target=false 95 x1.5
BTCUSDT sell  target=true 130 x1
BTCUSDT sell  target=true 150 x0
ETHUSDT buy short target=false 120 x2
ETHUSDT sell long target=false 90 x5
SOLUSDT   target=false 0 x0
XRPUSDT   target=false 0 x0`)
	if got := symbolsOf(reads(t, aBinance(x)).Stops); got != want {
		t.Errorf("got\n%s\nwant\n%s", got, want)
	}
	if n := x.count(pathOrders); n != 5 {
		t.Errorf("asked %d times for 5 symbols", n)
	}
	// Many symbols: one request for all of them.
	var many []obj
	for i := range binanceOneByOne + 1 {
		many = append(many, position(fmt.Sprintf("C%dUSDT", i), "BOTH", "1", "1", "1", "0"))
	}
	x.answers[pathPositions], x.requests = many, nil
	reads(t, aBinance(x))
	if x.count(pathOrders) != 1 || x.count(pathAlgo) != 1 {
		t.Errorf("%d requests", x.count(pathOrders))
	}
	// Nothing held: nothing to ask.
	x.answers[pathPositions], x.requests = []obj{}, nil
	reads(t, aBinance(x))
	if x.count(pathOrders) != 0 {
		t.Error("asked for orders of nothing")
	}
}

func TestBinanceHistory(t *testing.T) {
	x := newExchange()
	to := time.Now().Truncate(time.Millisecond)
	from := to.Add(-binanceSpan)
	at := func(i int) int64 { return from.Add(time.Duration(i) * time.Minute).UnixMilli() }
	var trades, income []obj
	for i := range 2300 { // more than two pages of one contract
		trades = append(trades, obj{"symbol": "BTCUSDT", "id": 1000 + i, "orderId": 25851813, "side": "SELL", "price": "7819.01", "qty": "0.002", "realizedPnl": "-0.91539999", "quoteQty": "15.63802",
			"commission": "-0.07819010", "commissionAsset": "USDT", "time": at(i), "positionSide": "SHORT", "buyer": false, "maker": i%2 == 0})
		income = append(income, obj{"symbol": "BTCUSDT", "incomeType": "COMMISSION", "income": "-0.07", "asset": "USDT", "time": at(i), "tranId": 5000 + i, "tradeId": "1"})
	}
	trades = append(trades, obj{"symbol": "ETHUSDT", "id": 1000, "orderId": 1, "side": "BUY", "price": "10", "qty": "1", "realizedPnl": "0", "commission": "0.01", "commissionAsset": "BNB", "time": at(5), "positionSide": "BOTH", "maker": false})
	income = append(income, obj{"symbol": "ETHUSDT", "incomeType": "REALIZED_PNL", "income": "1", "asset": "USDT", "time": at(2300), "tranId": 1},
		obj{"symbol": "", "incomeType": "TRANSFER", "income": "1", "asset": "USDT", "time": at(2301), "tranId": 2})
	funding := func(i int, kind, asset string) obj {
		return obj{"symbol": "BTCUSDT", "incomeType": kind, "income": "-0.37500000", "asset": asset, "info": kind, "time": at(i), "tranId": 9689322392 + i, "tradeId": ""}
	}
	for i := range 1500 {
		income = append(income, funding(i, "FUNDING_FEE", "USDT"))
	}
	income = append(income, funding(7, "SPECIAL_FUNDING_FEE", "USDT"), funding(8, "FUNDING_FEE", "BTC"))
	page := func(rows []obj, q url.Values, keep func(obj) bool) []obj {
		n := func(name string) int64 { v, _ := strconv.ParseInt(q.Get(name), 10, 64); return v }
		if n("limit") > 1000 || q.Get("startTime") != "" && n("endTime")-n("startTime") > (7*24*time.Hour).Milliseconds() || q.Get("fromId") != "" && q.Get("startTime") != "" {
			t.Errorf("Binance refuses %v", q)
		}
		out := []obj{}
		for i := int64(0); i <= 2400 && len(out) < 1000; i++ { // by time
			for _, r := range rows {
				if r["time"] == at(int(i)) && keep(r) && (q.Get("startTime") == "" || r["time"].(int64) >= n("startTime") && r["time"].(int64) <= n("endTime")) && len(out) < 1000 {
					out = append(out, r)
				}
			}
		}
		return out
	}
	x.answers[pathIncome] = func(q url.Values) any {
		return page(income, q, func(r obj) bool { return q.Get("incomeType") == "" || q.Get("incomeType") == r["incomeType"] })
	}
	x.answers[pathTrades] = func(q url.Values) any {
		if q.Get("symbol") == "" {
			t.Error("userTrades without a symbol")
		}
		first, _ := strconv.Atoi(q.Get("fromId"))
		return page(trades, q, func(r obj) bool { return r["symbol"] == q.Get("symbol") && r["id"].(int) >= first })
	}
	b := aBinance(x)
	fills := past(t, b.Fills, from, to)
	ids := map[string]Fill{}
	for _, f := range fills {
		ids[f.ExtID] = f
	}
	if len(ids) != 2301 || len(fills) != 2301 {
		t.Fatalf("%d fills, %d different", len(fills), len(ids))
	}
	if f := ids["BTCUSDT:1000"]; f.Symbol != "BTC" || f.Side != "sell" || f.PositionSide != Short || f.Qty != 0.002 || f.Price != 7819.01 || *f.RealizedPnl != -0.91539999 || !*f.Maker || f.Fee != -0.0781901 || f.OrderID != "25851813" || f.At.UnixMilli() != at(0) {
		t.Errorf("%+v", f)
	}
	if f := ids["ETHUSDT:1000"]; f.PositionSide != "" || f.FeeAsset != "BNB" || *f.Maker {
		t.Errorf("%+v", f)
	}
	paid := past(t, b.Funding, from, to)
	seen := map[string]bool{}
	for _, f := range paid {
		if seen[f.ExtID] = true; f.Amount != -0.375 || f.Symbol != "BTC" {
			t.Fatalf("%+v", f)
		}
	}
	if len(seen) != 1501 { // the one in bitcoin can't be counted in dollars
		t.Errorf("%d payments", len(seen))
	}
	// A contract that is held is asked for though its income says nothing.
	x.answers[pathIncome], x.answers[pathPositions] = []obj{}, []obj{position("ETHUSDT", "BOTH", "1", "10", "10", "0")}
	reads(t, b)
	if fills := past(t, b.Fills, from, to); len(fills) != 1 {
		t.Errorf("%d fills of what is held", len(fills))
	}
}

// ETHBTC is priced in bitcoin: its results are not dollars, and nothing here says what they are worth.
func TestBinanceTradesInBitcoinAreNotCountedAsDollars(t *testing.T) {
	x := newExchange()
	to := time.Now().Truncate(time.Millisecond)
	trade := func(symbol, asset string) obj {
		o := obj{"symbol": symbol, "id": 1, "orderId": 1, "side": "BUY", "price": "0.05", "qty": "1", "realizedPnl": "0.01", "commission": "0.0001", "commissionAsset": "USDT", "time": to.Add(-time.Hour).UnixMilli(), "positionSide": "BOTH"}
		if asset != "" {
			o["marginAsset"] = asset
		}
		return o
	}
	for _, c := range []struct {
		symbol, asset string
		kept          int
	}{{"ETHBTC", "BTC", 0}, {"ETHBTC", "", 0}, {"BTCUSDC", "USDC", 1}, {"BTCUSDT_270326", "", 1}} {
		x.answers[pathIncome] = []obj{{"symbol": c.symbol, "incomeType": "COMMISSION", "income": "-1", "asset": "USDT", "time": to.Add(-time.Hour).UnixMilli(), "tranId": 1}}
		x.answers[pathTrades] = []obj{trade(c.symbol, c.asset)}
		if fills := past(t, aBinance(x).Fills, to.Add(-24*time.Hour), to); len(fills) != c.kept {
			t.Errorf("%+v: %+v", c, fills)
		}
	}
}

func aBitget(x *exchange) *bitget {
	return &bitget{ask: readonly.New(x), key: readonly.Key{Key: bitgetKey.Key, Secret: bitgetKey.Secret, Passphrase: bitgetKey.Passphrase}}
}

func bitgetRow(symbol, side, mode, total, mark string, more ...any) obj {
	o := obj{"marginCoin": "USDT", "symbol": symbol, "holdSide": side, "openDelegateSize": "0", "marginSize": "8", "available": total, "locked": "0", "total": total, "leverage": "20", "achievedProfits": "0",
		"openPriceAvg": "100", "marginMode": "crossed", "posMode": mode, "unrealizedPL": "3", "liquidationPrice": "80", "keepMarginRate": "0.004", "markPrice": mark, "totalFee": "", "marginRatio": "0.01", "cTime": "1700000000000", "uTime": "1700000001000"}
	for i := 0; i < len(more); i += 2 {
		o[more[i].(string)] = more[i+1]
	}
	return o
}

func TestBitgetClassic(t *testing.T) {
	x := newExchange()
	x.answers["/api/v2/mix/position/all-position"] = []obj{
		bitgetRow("TSLAUSDT", "long", "hedge_mode", "10", "110"),
		bitgetRow("TSLAUSDT", "short", "hedge_mode", "4", "110", "liquidationPrice", "-20"),
		bitgetRow("BTCUSDT", "short", "one_way_mode", "0.5", "110", "marginMode", "isolated"),
		bitgetRow("ZZZUSDT", "long", "one_way_mode", "1", "110"),
		bitgetRow("ETHUSDT", "long", "one_way_mode", "0", "110"),
	}
	plan := func(kind, symbol, posSide, trigger, size string, more ...any) obj {
		o := obj{"planType": kind, "symbol": symbol, "posSide": posSide, "triggerPrice": trigger, "size": size, "planStatus": "live", "side": "buy", "tradeSide": "close", "orderId": "1", "price": "", "executePrice": "0"}
		for i := 0; i < len(more); i += 2 {
			o[more[i].(string)] = more[i+1]
		}
		return o
	}
	x.answers["/api/v2/mix/order/orders-plan-pending"] = func(q url.Values) any {
		rows := map[string][]obj{
			"profit_loss": {plan("loss_plan", "TSLAUSDT", "long", "95", "6"), plan("pos_profit", "TSLAUSDT", "long", "130", ""), plan("pos_loss", "TSLAUSDT", "short", "125", ""),
				plan("profit_plan", "BTCUSDT", "net", "90", "0.5"), plan("loss_plan", "ETHUSDT", "long", "95", "6")},
			"normal_plan": {plan("normal_plan", "TSLAUSDT", "long", "90", "2"), plan("normal_plan", "TSLAUSDT", "long", "105", "2", "tradeSide", "open"),
				plan("normal_plan", "BTCUSDT", "net", "90", "2", "side", "sell"), plan("normal_plan", "ZZZUSDT", "net", "90", "2", "side", "sell")},
			"track_plan": {plan("track_plan", "BTCUSDT", "net", "", "0.5", "callbackRatio", "1")},
		}[q.Get("planType")]
		return obj{"entrustedList": rows, "endId": "1"}
	}
	s := reads(t, aBitget(x))
	if s.Overview.Equity != 2000 || *s.Overview.FreeMargin != 1500 || *s.Overview.MarginRatio != 0.04 || len(s.Positions) != 4 {
		t.Fatalf("%+v", s)
	}
	long, short, btc := s.Positions[0], s.Positions[1], s.Positions[2]
	if long.Symbol != "TSLA" || !long.Hedged || long.MarginMode != "cross" || *long.Margin != 8 || *long.Liquidation != 80 || long.OpenedAt.UnixMilli() != 1700000000000 || short.Liquidation != nil || btc.Symbol != "BTC" || btc.MarginMode != "isolated" || btc.Hedged || s.Positions[3].Symbol != "ZZZUSDT" {
		t.Errorf("%+v", s.Positions)
	}
	if long.Funding != nil || long.Fees != nil {
		t.Error("claims a funding or fee no document explains")
	}
	want := strings.TrimSpace(`
BTCUSDT   target=false 0 x0
BTCUSDT buy short target=true 90 x0.5
TSLAUSDT buy short target=false 125 x0
TSLAUSDT sell long target=false 90 x2
TSLAUSDT sell long target=false 95 x6
TSLAUSDT sell long target=true 130 x0
ZZZUSDT   target=false 0 x0`)
	if got := symbolsOf(s.Stops); got != want {
		t.Errorf("got\n%s\nwant\n%s", got, want)
	}

	fill := func(id, side, tradeSide, mode string) obj {
		return obj{"tradeId": id, "symbol": "TSLAUSDT", "orderId": "9", "price": "100", "baseVolume": "2", "side": side, "quoteVolume": "200", "profit": "1.5", "tradeSide": tradeSide, "posMode": mode, "tradeScope": "taker", "cTime": "1700000000000",
			"feeDetail": []obj{{"deduction": "no", "feeCoin": "USDT", "totalDeductionFee": "0", "totalFee": "-0.12"}}}
	}
	x.answers["/api/v2/mix/order/fills"] = obj{"endId": "8", "fillList": []obj{
		fill("1", "buy", "open", "hedge_mode"), fill("2", "buy", "close", "hedge_mode"), fill("3", "sell", "open", "hedge_mode"), fill("4", "sell", "close", "hedge_mode"),
		fill("5", "sell", "burst_close_long", "hedge_mode"), fill("6", "sell", "sell_single", "one_way_mode"), fill("7", "buy", "dte_sys_adl_buy_single", "one_way_mode")}}
	var got []string
	for _, f := range past(t, aBitget(x).Fills, time.Now().Add(-time.Hour), time.Now()) {
		if f.Fee != 0.12 || f.FeeAsset != "USDT" || *f.RealizedPnl != 1.5 || *f.Maker || f.Symbol != "TSLA" {
			t.Errorf("%+v", f)
		}
		got = append(got, strings.Join([]string{f.ExtID, f.Side, f.PositionSide, f.Cause}, " "))
	}
	if s := strings.Join(got, ","); s != "1 buy long ,2 sell long ,3 sell short ,4 buy short ,5 sell long liquidation,6 sell  ,7 buy  adl" {
		t.Error(s)
	}
	x.answers["/api/v2/mix/account/bill"] = func(q url.Values) any {
		if q.Get("businessType") != "contract_settle_fee" {
			t.Error("asked for every bill")
		}
		return obj{"endId": "1", "bills": []obj{{"billId": "1111499428100472833", "symbol": "BTCUSDT", "amount": "-0.004992", "fee": "0", "businessType": "contract_settle_fee", "coin": "USDT", "cTime": "1700728034996"}}}
	}
	if f := past(t, aBitget(x).Funding, time.Now().Add(-time.Hour), time.Now()); len(f) != 1 || f[0].Amount != -0.004992 || f[0].Symbol != "BTC" {
		t.Errorf("%+v", f)
	}
}

func TestBitgetPages(t *testing.T) {
	x := newExchange()
	x.answers["/api/v2/mix/account/bill"] = func(q url.Values) any {
		first := 250
		if v := q.Get("idLessThan"); v != "" {
			first, _ = strconv.Atoi(v)
			first--
		}
		rows := []obj{}
		for id := first; id > 0 && len(rows) < bitgetPage; id-- {
			rows = append(rows, obj{"billId": strconv.Itoa(id), "symbol": "BTCUSDT", "amount": "1", "businessType": "contract_settle_fee", "coin": "USDT", "cTime": "1700728034996"})
		}
		last := ""
		if len(rows) > 0 {
			last = rows[len(rows)-1]["billId"].(string)
		}
		return obj{"bills": rows, "endId": last}
	}
	if f := past(t, aBitget(x).Funding, time.Now().Add(-time.Hour), time.Now()); len(f) != 250 || x.count("/api/v2/mix/account/bill") != 3 {
		t.Errorf("%d payments in %d pages", len(f), x.count("/api/v2/mix/account/bill"))
	}
}

func TestBitgetUnionMargin(t *testing.T) {
	x := newExchange()
	row := obj{"marginCoin": "USDT", "accountEquity": "10", "assetMode": "union", "unionTotalMagin": "5000", "unionAvailable": "4000", "unionMm": "250"}
	x.answers["/api/v2/mix/account/accounts"] = []obj{row}
	o, _, err := aBitget(x).Overview(t.Context())
	if err != nil || o.Equity != 5000 || *o.FreeMargin != 4000 || *o.MarginRatio != 0.05 {
		t.Errorf("%+v %v", o, err)
	}
	delete(row, "unionTotalMagin")
	if _, _, err := aBitget(x).Overview(t.Context()); !isUpstream(err) {
		t.Errorf("showed the USDT alone as the account: %v", err)
	}
}

func TestBitgetUnified(t *testing.T) {
	x := newExchange()
	x.answers["/api/v3/position/current-position"] = obj{"list": []obj{
		{"category": "USDT-FUTURES", "symbol": "NVDAUSDT", "marginCoin": "USDT", "holdMode": "one_way_mode", "posSide": "long", "marginMode": "isolated", "positionBalance": "50", "available": "2", "frozen": "0", "total": "2", "leverage": "10",
			"curRealisedPnl": "0", "avgPrice": "180", "unrealisedPnl": "4", "liquidationPrice": "0", "mmr": "0.004", "markPrice": "182", "totalFunding": "-0.3", "openFeeTotal": "-0.06", "closeFeeTotal": "0", "createdTime": "1700000000000", "updatedTime": "1700000000000"},
		{"symbol": "BTCUSDT", "holdMode": "hedge_mode", "posSide": "short", "marginMode": "crossed", "total": "1", "avgPrice": "100", "markPrice": "90", "leverage": "5", "unrealisedPnl": "10", "liquidationPrice": "150"},
	}}
	x.answers["/api/v3/trade/unfilled-strategy-orders"] = []obj{
		{"orderId": "1", "symbol": "NVDAUSDT", "qty": "2", "posSide": nil, "type": "tpsl", "takeProfit": "200", "stopLoss": "170"},
		{"orderId": "2", "symbol": "BTCUSDT", "qty": "", "posSide": "short", "type": "tpsl", "takeProfit": "", "stopLoss": "120"},
		{"orderId": "3", "symbol": "BTCUSDT", "qty": "1", "posSide": "short", "type": "trailing_stop"},
		{"orderId": "4", "symbol": "BTCUSDT", "qty": "1", "posSide": "long", "type": "tpsl", "stopLoss": "80"},
	}
	b := &unified{*aBitget(x)}
	s := reads(t, b)
	nvda, btc := s.Positions[0], s.Positions[1]
	if s.Overview.Equity != 3000 || *s.Overview.MarginRatio != 0.02 || s.Overview.FreeMargin != nil || nvda.Symbol != "NVDA" || *nvda.Margin != 50 || *nvda.Funding != -0.3 || *nvda.Fees != 0.06 || nvda.Liquidation != nil || !btc.Hedged || btc.Margin != nil {
		t.Errorf("%+v", s)
	}
	want := strings.TrimSpace(`
BTCUSDT   target=false 0 x0
BTCUSDT buy short target=false 120 x0
NVDAUSDT sell long target=false 170 x2
NVDAUSDT sell long target=true 200 x2`)
	if got := symbolsOf(s.Stops); got != want {
		t.Errorf("got\n%s\nwant\n%s", got, want)
	}
	fill := func(id, side, tradeSide string) obj {
		return obj{"execId": id, "orderId": "9", "symbol": "BTCUSDT", "side": side, "execPrice": "100", "execQty": "1", "execPnl": "0", "tradeSide": tradeSide, "tradeScope": "maker", "createdTime": "1700000000000", "feeDetail": []obj{{"feeCoin": "USDT", "fee": "0.02"}}}
	}
	x.answers["/api/v3/trade/fills"] = obj{"cursor": "4", "list": []obj{fill("1", "buy", "open"), fill("2", "sell", "close"), fill("3", "buy", "close"), fill("4", "buy", "buy_single")}}
	var got []string
	for _, f := range past(t, b.Fills, time.Now().Add(-time.Hour), time.Now()) {
		if got = append(got, f.ExtID+" "+f.Side+" "+f.PositionSide); f.Fee != 0.02 || !*f.Maker {
			t.Errorf("%+v", f)
		}
	}
	if s := strings.Join(got, ","); s != "1 buy long,2 sell long,3 buy short,4 buy " {
		t.Error(s)
	}
	record := func(id, kind, amount string) obj {
		return obj{"category": "USDT-FUTURES", "id": id, "symbol": "BTCUSDT", "coin": "USDT", "type": kind, "amount": amount, "fee": "0", "balance": "1", "ts": "1745853486185"}
	}
	x.answers["/api/v3/account/financial-records"] = obj{"cursor": "9", "list": []obj{record("1", "CONTRACT_MAIN_SETTLE_FEE_USER_OUT", "0.5"), record("2", "CONTRACT_MAIN_SETTLE_FEE_USER_OUT", "-0.5"),
		record("3", "RWA_CONTRACT_MAIN_SETTLE_FEE_USER_IN", "0.5"), record("4", "ORDER_DEALT_IN", "7")}}
	total := 0.0
	paid := past(t, b.Funding, time.Now().Add(-time.Hour), time.Now())
	for _, f := range paid {
		total += f.Amount
	}
	if len(paid) != 3 || total != -0.5 {
		t.Errorf("%+v", paid)
	}
}

// The whole way: the past is stored in the background, and a snapshot tells whose numbers they are.
func TestBinanceAccountEndToEnd(t *testing.T) {
	e, x := newKeyEnv(t)
	now := time.Now()
	x.answers[pathPositions] = []obj{position("BTCUSDT", "BOTH", "0.01", "60000", "62000", "50000")}
	x.answers[pathAlgo] = []obj{algo("BTCUSDT", "STOP_MARKET", "SELL", "BOTH", "58000", "0", "closePosition", true)}
	inside := func(q url.Values, row obj) any {
		from, _ := strconv.ParseInt(q.Get("startTime"), 10, 64)
		to, _ := strconv.ParseInt(q.Get("endTime"), 10, 64)
		if at := row["time"].(int64); at < from || at > to {
			return []obj{}
		}
		return []obj{row}
	}
	x.answers[pathTrades] = func(q url.Values) any {
		return inside(q, obj{"symbol": "BTCUSDT", "id": 698759, "orderId": 25851813, "side": "BUY", "price": "60000", "qty": "0.01", "realizedPnl": "0", "commission": "0.3", "commissionAsset": "USDT", "time": now.Add(-40 * 24 * time.Hour).UnixMilli(), "positionSide": "BOTH", "maker": false})
	}
	x.answers[pathIncome] = func(q url.Values) any {
		if q.Get("incomeType") != "FUNDING_FEE" {
			return []obj{}
		}
		return inside(q, obj{"symbol": "BTCUSDT", "incomeType": "FUNDING_FEE", "income": "-0.4", "asset": "USDT", "time": now.Add(-3 * 24 * time.Hour).UnixMilli(), "tranId": 7})
	}
	a := e.addKey(t, VenueBinance, binanceKey)
	p := a.Positions[0]
	if p.MarkSource != "Binance" || p.Stops != "set" || p.Stop.Price != 58000 || p.LiquidationEstimated || *p.LiquidationPrice != 50000 || !p.Known {
		t.Errorf("%+v", p)
	}
	for i := 0; !e.only(t).History.Complete; i++ {
		if i > 30 {
			t.Fatalf("never complete: %+v", e.only(t).History)
		}
		e.exchange = readonly.New(x) // a minute's limit is not what this test is about
		e.due(t)
		e.sweep(t)
	}
	fills, err := e.Fills(t.Context(), e.User, time.Time{})
	if err != nil || len(fills) != 1 || fills[0].AccountID != a.ID || fills[0].Symbol != "BTC" {
		t.Errorf("%+v %v", fills, err)
	}
	funding, err := e.Funding(t.Context(), e.User, time.Time{})
	if err != nil || len(funding) != 1 || funding[0].Amount != -0.4 {
		t.Errorf("%+v %v", funding, err)
	}
}
