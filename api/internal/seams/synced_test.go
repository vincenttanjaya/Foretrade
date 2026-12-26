package seams

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"math"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/vincenttanjaya/Foretrade/api/internal/journal"
	"github.com/vincenttanjaya/Foretrade/api/internal/live"
	"github.com/vincenttanjaya/Foretrade/api/internal/live/readonly"
	"github.com/vincenttanjaya/Foretrade/api/internal/realrules"
	"github.com/vincenttanjaya/Foretrade/api/internal/secretbox"
)

type obj = map[string]any

// exchanges is Binance and Bitget behind the read-only client: an answer by path. Rows with a time are only given in
// the window that is asked for.
type exchanges map[string]any

func (x exchanges) RoundTrip(r *http.Request) (*http.Response, error) {
	status, body := 200, x[r.URL.Path]
	if body == nil {
		status, body = 404, obj{"msg": "not in this test"}
	}
	if rows, ok := body.([]obj); ok {
		q, in := r.URL.Query(), []obj{}
		num := func(name string) int64 { n, _ := strconv.ParseInt(q.Get(name), 10, 64); return n }
		for _, row := range rows {
			at, timed := row["time"].(int64)
			if timed && num("startTime") > 0 && (at < num("startTime") || at > num("endTime")) || q.Get("incomeType") != "" && row["incomeType"] != q.Get("incomeType") ||
				q.Get("symbol") != "" && row["symbol"] != q.Get("symbol") {
				continue
			}
			in = append(in, row)
		}
		body = in
	}
	if status == 200 && r.URL.Host == "api.bitget.com" {
		body = obj{"code": "00000", "msg": "success", "requestTime": time.Now().UnixMilli(), "data": body}
	}
	b, err := json.Marshal(body)
	return &http.Response{StatusCode: status, Header: http.Header{}, Body: io.NopCloser(bytes.NewReader(b)), Request: r}, err
}

// withExchanges is the app with both answering as their documentation says, for an account each.
func withExchanges(t *testing.T) *env {
	now := time.Now()
	at := func(n int) int64 { return now.Add(time.Duration(n-60) * time.Second).UnixMilli() }
	none := []obj{}
	held := func(symbol, amount, entry, mark, pnl, liquidation, margin string) obj {
		return obj{"symbol": symbol, "positionSide": "BOTH", "positionAmt": amount, "entryPrice": entry, "markPrice": mark, "unRealizedProfit": pnl, "liquidationPrice": liquidation,
			"isolatedMargin": "0", "isolatedWallet": "0", "notional": "0", "marginAsset": "USDT", "initialMargin": margin, "positionInitialMargin": margin, "maintMargin": "10", "updateTime": at(0)}
	}
	traded := func(id int, symbol, side, price, qty, fee, realized string) obj {
		return obj{"symbol": symbol, "id": id, "orderId": id, "side": side, "price": price, "qty": qty, "realizedPnl": realized, "commission": fee, "commissionAsset": "USDT", "time": at(id), "positionSide": "BOTH", "maker": false}
	}
	income := func(id int, symbol, kind, amount string) obj {
		return obj{"symbol": symbol, "incomeType": kind, "income": amount, "asset": "USDT", "time": at(id), "tranId": id}
	}
	fill := func(id, side, qty, price, fee, profit string) obj {
		return obj{"tradeId": id, "symbol": "TSLAUSDT", "orderId": id, "price": price, "baseVolume": qty, "side": side, "profit": profit, "tradeSide": side + "_single", "posMode": "one_way_mode", "tradeScope": "taker",
			"cTime": strconv.FormatInt(at(len(id)), 10), "feeDetail": []obj{{"deduction": "no", "feeCoin": "USDT", "totalDeductionFee": "0", "totalFee": fee}}}
	}
	x := exchanges{
		"/sapi/v1/account/apiRestrictions": obj{"ipRestrict": false, "createTime": 1698645219000, "enableReading": true, "enableWithdrawals": false, "enableInternalTransfer": false, "enableMargin": false, "enableFutures": false,
			"permitsUniversalTransfer": false, "enableVanillaOptions": false, "enableFixApiTrade": false, "enableFixReadOnly": false, "enableSpotAndMarginTrading": false, "enablePortfolioMarginTrading": false},
		"/api/v3/account":        obj{"uid": 354937868, "canTrade": true, "accountType": "SPOT", "balances": none},
		"/fapi/v1/accountConfig": obj{"canTrade": true, "multiAssetsMargin": false, "dualSidePosition": false},
		"/fapi/v3/account": obj{"totalMarginBalance": "4000", "availableBalance": "600", "positions": none,
			"assets": []obj{{"asset": "USDT", "marginBalance": "4000", "availableBalance": "600", "crossWalletBalance": "4000", "crossUnPnl": "0", "maintMargin": "400"}}},
		"/fapi/v3/positionRisk": []obj{held("BTCUSDT", "-0.5", "60000", "62000", "-1000", "65100", "3100"), held("ETHUSDT", "2", "3000", "3100", "200", "2800", "620")},
		"/fapi/v1/symbolConfig": []obj{{"symbol": "BTCUSDT", "marginType": "CROSSED", "leverage": 10}, {"symbol": "ETHUSDT", "marginType": "CROSSED", "leverage": 10}},
		"/fapi/v1/openOrders":   none, "/fapi/v1/openAlgoOrders": none,
		"/fapi/v1/userTrades": []obj{traded(1, "SOLUSDT", "BUY", "100", "10", "0.5", "0"), traded(2, "SOLUSDT", "SELL", "108", "10", "0.54", "80"),
			traded(3, "BTCUSDT", "SELL", "60000", "0.5", "15", "0"), traded(4, "ETHUSDT", "BUY", "3000", "2", "3", "0")},
		"/fapi/v1/income": []obj{income(1, "SOLUSDT", "COMMISSION", "-0.5"), income(2, "SOLUSDT", "FUNDING_FEE", "-0.2"), income(3, "BTCUSDT", "COMMISSION", "-15"), income(4, "ETHUSDT", "COMMISSION", "-3")},

		"/api/v2/spot/account/info":    obj{"userId": "1234567", "ips": "", "authorities": []string{"coor", "cpor"}},
		"/api/v2/mix/account/accounts": []obj{{"marginCoin": "USDT", "accountEquity": "2000", "crossedMaxAvailable": "1500", "crossedRiskRate": "0.04", "assetMode": "single"}},
		"/api/v2/mix/position/all-position": []obj{{"marginCoin": "USDT", "symbol": "TSLAUSDT", "holdSide": "long", "marginSize": "1000", "available": "100", "locked": "0", "total": "100", "leverage": "10", "openPriceAvg": "99",
			"marginMode": "crossed", "posMode": "one_way_mode", "unrealizedPL": "100", "liquidationPrice": "93", "keepMarginRate": "0.004", "markPrice": "100", "marginRatio": "0.01", "cTime": strconv.FormatInt(at(5), 10), "uTime": strconv.FormatInt(at(5), 10)}},
		"/api/v2/mix/order/orders-plan-pending": obj{"entrustedList": nil, "endId": nil},
		"/api/v2/mix/order/fills":               obj{"fillList": []obj{fill("1", "sell", "2", "110", "-0.11", "0"), fill("22", "buy", "2", "104", "-0.104", "12"), fill("333", "buy", "100", "99", "-4.95", "0")}, "endId": ""},
		"/api/v2/mix/account/bill":              obj{"bills": []obj{{"billId": "7", "symbol": "TSLAUSDT", "amount": "0.3", "fee": "0", "businessType": "contract_settle_fee", "coin": "USDT", "cTime": strconv.FormatInt(at(1)+500, 10)}}, "endId": ""},
	}
	was := readonly.Default
	t.Cleanup(func() { readonly.Default = was })
	readonly.Default = readonly.New(x)
	e := setup(t)
	e.Deps.Secrets = secretbox.Keys{Current: secretbox.New(strings.Repeat("ab", 32))}
	for _, key := range []obj{{"venue": "binance", "key": strings.Repeat("bK3y", 16), "secret": strings.Repeat("s3cR", 16)}, {"venue": "bitget", "key": "bg_" + strings.Repeat("a1", 16), "secret": strings.Repeat("5e", 32), "passphrase": "PassPhrase1"}} {
		read[any](e, "POST", "/api/live/accounts", key)
	}
	for i := 0; ; i++ { // their past is read in the background, a few pages at a time
		snap, err := e.live.Snapshot(t.Context(), e.User)
		if err != nil {
			t.Fatal(err)
		}
		if len(snap.Accounts) == 2 && snap.Accounts[0].History.Complete && snap.Accounts[1].History.Complete {
			return e
		}
		if i == 60 {
			t.Fatalf("never read to the end: %+v, %+v", snap.Accounts[0].History, snap.Accounts[1].History)
		}
		if _, err := e.DB.Exec(t.Context(), "update live_accounts set next_sync_at = now() - interval '1 second' where next_sync_at > now()"); err != nil {
			t.Fatal(err)
		}
		readonly.Default = readonly.New(x) // a minute's limit is not what this is about
		e.readDue(live.New(e.Deps))
	}
}

// readDue lets s read every account that is due once.
func (e *env) readDue(s *live.Service) {
	e.t.Helper()
	ctx, stop := context.WithCancel(e.t.Context())
	done := make(chan struct{})
	go func() { s.Run(ctx); close(done) }()
	defer func() { stop(); <-done }()
	for range 600 {
		var due int
		if err := e.DB.QueryRow(e.t.Context(), "select count(*) from live_accounts where claimed_until is not null or next_sync_at <= now()").Scan(&due); err != nil {
			e.t.Fatal(err)
		}
		if due == 0 {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	e.t.Fatal("the accounts are not read")
}

// Accounts read with a key at Binance and Bitget: everyone has the exchange's own numbers, and the trades of both.
func TestOneAnswerForSyncedAccounts(t *testing.T) {
	e := withExchanges(t)
	e.everywhere()

	snap, err := e.live.Snapshot(t.Context(), e.User)
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range snap.Accounts {
		for _, p := range a.Positions {
			if p.LiquidationEstimated || p.LiquidationPrice == nil {
				t.Errorf("%s %s: the exchange's own liquidation is not taken: %+v", a.Label, p.Symbol, p)
			}
		}
	}
	sol, tsla := 80-0.5-0.54-0.2, 12-0.11-0.104+0.3
	closed := sol + tsla
	st := apptestRead[journal.Stats](e, "/api/journal/stats?account=real")
	e.same("the journal's page", st.Pnl, &closed, 1e-6)
	if gone := st.Missing(); st.Trades != 2 || len(gone) != 0 {
		t.Errorf("%d closed trades, missing %q", st.Trades, gone)
	}
	e.same("the journal over MCP", e.tool("journal", map[string]any{"account": "real"})["record"].(map[string]any)["pnl"], &closed, 1e-6)
	e.same("the journal in the chat", e.ask("get_journal", map[string]any{"view": "stats", "account": "real"})["summary"].(map[string]any)["pnl"], &closed, 0.0051)

	// What is open counts in the rules' day, with the fees it paid.
	now := time.Now().UTC()
	if now.Add(-2*time.Minute).Day() != now.Day() {
		t.Skip("the trades were yesterday's")
	}
	for _, a := range apptestRead[realrules.Report](e, "/api/plan/real").Accounts {
		want := sol - 1000 + 200 - 15 - 3
		if a.Venue == live.VenueBitget {
			want = tsla + 100 - 4.95
		}
		if a.Day.Pnl == nil || math.Abs(*a.Day.Pnl-want) > 0.01 {
			t.Errorf("%s: the rules have %s today, it is %v (%s)", a.Name, show(a.Day.Pnl), want, a.Day.Note)
		}
	}
}
