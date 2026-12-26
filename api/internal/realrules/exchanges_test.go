package realrules

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/vincenttanjaya/Foretrade/api/internal/journal"
	"github.com/vincenttanjaya/Foretrade/api/internal/live"
	"github.com/vincenttanjaya/Foretrade/api/internal/live/readonly"
	"github.com/vincenttanjaya/Foretrade/api/internal/plan"
	"github.com/vincenttanjaya/Foretrade/api/internal/secretbox"
)

type obj = map[string]any

// exchange answers Binance's and Bitget's paths; the shapes are those of their documentation.
type exchange map[string]func(url.Values) any

func (x exchange) RoundTrip(r *http.Request) (*http.Response, error) {
	status, body := 200, any(nil)
	if f := x[r.URL.Path]; f == nil {
		status, body = 404, obj{"msg": r.URL.Path}
	} else if body = f(r.URL.Query()); r.URL.Host == "api.bitget.com" {
		body = obj{"code": "00000", "requestTime": time.Now().UnixMilli(), "data": body}
	}
	b, err := json.Marshal(body)
	return &http.Response{StatusCode: status, Header: http.Header{}, Body: io.NopCloser(bytes.NewReader(b)), Request: r}, err
}

func always(v any) func(url.Values) any { return func(url.Values) any { return v } }

// within are the rows whose time, in milliseconds under name, is in the window asked for.
func within(q url.Values, name string, rows ...obj) []obj {
	from, _ := strconv.ParseInt(q.Get("startTime"), 10, 64)
	to, _ := strconv.ParseInt(q.Get("endTime"), 10, 64)
	out := []obj{}
	for _, r := range rows {
		at, ok := r[name].(int64)
		if !ok {
			at, _ = strconv.ParseInt(r[name].(string), 10, 64)
		}
		if at >= from && at <= to {
			out = append(out, r)
		}
	}
	return out
}

// followed adds an account at x and reads two days of its past.
func (e env) followed(x exchange, body obj) live.Account {
	e.t.Helper()
	was := readonly.Default
	readonly.Default = readonly.New(x)
	e.t.Cleanup(func() { readonly.Default = was })
	e.Deps.Secrets = secretbox.Keys{Current: secretbox.New(strings.Repeat("ab", 32))}
	svc := live.New(e.Deps)
	if _, pattern := e.Mux.Handler(httptest.NewRequest("POST", "/api/live/accounts", nil)); pattern == "" {
		svc.Register(e.Mux)
	}
	w := e.Do("POST", "/api/live/accounts", body)
	if w.Code != 201 {
		e.t.Fatalf("%d %s", w.Code, w.Body)
	}
	e.exec(`update live_accounts set next_sync_at = now(), history = jsonb_build_object('fills', jsonb_build_object('to', now() - interval '2 days'), 'funding', jsonb_build_object('to', now() - interval '2 days'))`)
	return e.synced(svc, 1)
}

// synced has svc read the user's account until it has fills of them.
func (e env) synced(svc *live.Service, fills int) live.Account {
	e.t.Helper()
	ctx, stop := context.WithCancel(e.t.Context())
	defer stop()
	go svc.Run(ctx)
	for deadline := time.Now().Add(20 * time.Second); ; time.Sleep(50 * time.Millisecond) {
		snap, err := svc.Snapshot(e.t.Context(), e.User)
		if err != nil {
			e.t.Fatal(err)
		}
		if a := snap.Accounts[0]; a.History.Complete && a.History.Fills >= fills {
			return a
		}
		if time.Now().After(deadline) {
			e.t.Fatalf("never read whole: %+v", snap.Accounts[0])
		}
	}
}

func (e env) trades(account string) []journal.Trade {
	e.t.Helper()
	got, err := New(e.Deps).book.Trades(e.t.Context(), e.User, journal.Filter{Account: journal.Real})
	if err != nil {
		e.t.Fatal(err)
	}
	for i := range got {
		if !got[i].Holds(account, "") {
			e.t.Errorf("a trade of another account: %+v", got[i])
		}
	}
	return got
}

func close1(got, want float64) bool { return math.Abs(got-want) < 1e-6 }

var futuresKey = obj{"venue": "binance", "key": strings.Repeat("k", 64), "secret": strings.Repeat("s", 64)}

// One-way mode: a long of 2 is sold by one order of 3, whose slices share a millisecond, and the short is bought back.
func TestBinanceFillsBecomeTradesAndResults(t *testing.T) {
	e := newEnv(t)
	now := time.Now().Truncate(time.Millisecond)
	ago := func(d time.Duration) int64 { return now.Add(-d).UnixMilli() }
	trade := func(id int, side, qty, price, realized, fee, asset string, at time.Duration) obj {
		return obj{"symbol": "ETHUSDT", "id": id, "orderId": 1, "side": side, "positionSide": "BOTH", "price": price, "qty": qty, "realizedPnl": realized, "commission": fee, "commissionAsset": asset, "marginAsset": "USDT", "time": ago(at), "maker": false}
	}
	trades := []obj{
		trade(8, "BUY", "2", "3000", "0", "1", "USDT", 50*time.Second),
		trade(9, "SELL", "1.5", "3100", "150", "1", "USDT", 30*time.Second),
		trade(10, "SELL", "1", "3100", "50", "1", "USDT", 30*time.Second), // the slice that turns it around
		trade(11, "SELL", "0.5", "3100", "0", "1", "USDT", 30*time.Second),
		trade(12, "BUY", "1", "3050", "50", "0.001", "BNB", 10*time.Second),
	}
	income := func(kind string, id int, amount string, at time.Duration) obj {
		return obj{"symbol": "ETHUSDT", "incomeType": kind, "income": amount, "asset": "USDT", "time": ago(at), "tranId": id}
	}
	incomes := []obj{income("FUNDING_FEE", 1, "-0.6", 40*time.Second), income("SPECIAL_FUNDING_FEE", 1, "0.1", 20*time.Second), income("COMMISSION", 2, "-1", 50*time.Second)}
	x := exchange{
		"/sapi/v1/account/apiRestrictions": always(obj{"ipRestrict": true, "createTime": 1, "enableReading": true, "enableWithdrawals": false, "enableInternalTransfer": false, "enableMargin": false, "enableFutures": false,
			"permitsUniversalTransfer": false, "enableVanillaOptions": false, "enableSpotAndMarginTrading": false}),
		"/api/v3/account":         always(obj{"uid": 354937868}),
		"/fapi/v1/accountConfig":  always(obj{"multiAssetsMargin": false}),
		"/fapi/v3/account":        always(obj{"totalMarginBalance": "10000", "assets": []obj{{"asset": "USDT", "marginBalance": "10000", "availableBalance": "10000", "crossWalletBalance": "10000", "crossUnPnl": "0", "maintMargin": "0"}}}),
		"/fapi/v3/positionRisk":   always([]obj{}),
		"/fapi/v1/openOrders":     always([]obj{}),
		"/fapi/v1/openAlgoOrders": always([]obj{}),
		"/fapi/v1/userTrades":     func(q url.Values) any { return within(q, "time", trades...) },
		"/fapi/v1/income": func(q url.Values) any {
			out := []obj{}
			for _, r := range within(q, "time", incomes...) {
				if k := q.Get("incomeType"); k == "" || k == r["incomeType"] {
					out = append(out, r)
				}
			}
			return out
		},
	}
	if _, err := e.Deps.Plan.Save(t.Context(), e.User, "UTC", []plan.Rule{{Key: plan.WeekLoss, Mode: plan.Stop, Value: 50, Unit: "usd"}}); err != nil {
		t.Fatal(err)
	}
	a := e.followed(x, futuresKey)
	got := e.trades(a.ID)
	if len(got) != 2 {
		t.Fatalf("%+v", got)
	}
	short, long := got[0], got[1]
	if long.Side != "long" || long.Status != "closed" || long.Partial || long.Qty != 2 || *long.Exit != 3100 || !close1(long.Gross, 200) || !close1(long.Fees, 2.5) || !close1(long.Funding, -0.6) || long.FundingMissing || long.ID != "r_binance:ETHUSDT:8" {
		t.Errorf("long %+v", long)
	}
	if short.Side != "short" || short.Status != "closed" || short.Partial || short.Qty != 1 || !close1(short.Gross, 50) || !close1(short.Fees, 1.5) || !close1(short.Funding, 0.1) || short.FundingMissing || !short.FeesMissing {
		t.Errorf("short %+v", short)
	}
	r := e.report(e.Cookie).Accounts[0]
	if r.Unread != "" || r.Venue != "binance" || r.Week.Pnl == nil || !close1(*r.Week.Pnl, 250-4-0.5) || !r.Week.Estimated || !strings.Contains(r.Week.Note, "another coin") || find(t, r, plan.WeekLoss).Level != plan.Kept {
		t.Errorf("%+v", r)
	}
}

// Hedge mode: a long and a short at once. The bills name no side.
func TestBitgetFillsBecomeTradesAndResults(t *testing.T) {
	e := newEnv(t)
	now := time.Now().Truncate(time.Millisecond)
	ago := func(d time.Duration) string { return strconv.FormatInt(now.Add(-d).UnixMilli(), 10) }
	fill := func(id, side, does, qty, price, profit string, at time.Duration) obj {
		return obj{"tradeId": id, "symbol": "ETHUSDT", "orderId": "1", "side": side, "tradeSide": does, "posMode": "hedge_mode", "price": price, "baseVolume": qty, "profit": profit, "tradeScope": "taker", "cTime": ago(at),
			"feeDetail": []obj{{"feeCoin": "USDT", "totalFee": "-1"}}}
	}
	fills := []obj{ // the newest first, as Bitget sends them
		fill("1111468664328269806", "sell", "close", "1", "3200", "-190", 10*time.Second),
		fill("1111468664328269805", "buy", "close", "0.6", "3100", "60", 20*time.Second),
		fill("1111468664328269804", "buy", "close", "0.4", "3100", "40", 20*time.Second),
		fill("1111468664328269803", "sell", "open", "1", "3010", "0", 40*time.Second),
		fill("1111468664328269802", "buy", "open", "1", "3000", "0", 50*time.Second),
	}
	bill := func(id, amount string, at time.Duration) obj {
		return obj{"billId": id, "symbol": "ETHUSDT", "amount": amount, "businessType": "contract_settle_fee", "coin": "USDT", "cTime": ago(at)}
	}
	bills := []obj{bill("4", "0.7", 15*time.Second), bill("2", "-0.3", 45*time.Second)}
	x := exchange{
		"/api/v2/spot/account/info":             always(obj{"userId": "1234567", "ips": "", "authorities": []string{"coor", "cpor"}}),
		"/api/v2/mix/account/accounts":          always([]obj{{"marginCoin": "USDT", "accountEquity": "2000", "crossedMaxAvailable": "1500", "crossedRiskRate": "0", "assetMode": "single"}}),
		"/api/v2/mix/position/all-position":     always([]obj{}),
		"/api/v2/mix/order/orders-plan-pending": always(obj{"entrustedList": nil}),
		"/api/v2/mix/order/fills":               func(q url.Values) any { return obj{"fillList": within(q, "cTime", fills...), "endId": "1"} },
		"/api/v2/mix/account/bill":              func(q url.Values) any { return obj{"bills": within(q, "cTime", bills...), "endId": "1"} },
	}
	if _, err := e.Deps.Plan.Save(t.Context(), e.User, "UTC", []plan.Rule{{Key: plan.WeekLoss, Mode: plan.Stop, Value: 50, Unit: "usd"}}); err != nil {
		t.Fatal(err)
	}
	key := obj{"venue": "bitget", "key": "bg_" + strings.Repeat("a", 32), "secret": strings.Repeat("5e", 32), "passphrase": "PassPhrase1"}
	a := e.followed(x, key)
	got := e.trades(a.ID)
	if len(got) != 2 {
		t.Fatalf("%+v", got)
	}
	short, long := got[0], got[1]
	if long.Side != "long" || long.Status != "closed" || long.Partial || !close1(long.Gross, 100) || !close1(long.Fees, 3) || !close1(long.Funding, -0.3) || long.FundingMissing || long.ID != "r_bitget:1111468664328269802" {
		t.Errorf("long %+v", long)
	}
	if short.Side != "short" || short.Status != "closed" || !close1(short.Gross, -190) || !close1(short.Funding, 0.7) || short.FundingMissing {
		t.Errorf("short %+v", short)
	}
	r := e.report(e.Cookie).Accounts[0]
	if r.Week.Pnl == nil || !close1(*r.Week.Pnl, -90-5+0.4) || r.Week.Estimated || find(t, r, plan.WeekLoss).Level != plan.Broken {
		t.Errorf("%+v", r)
	}

	// Won back: a limit that was reached stays reached.
	fills = append([]obj{fill("1111468664328269808", "buy", "close", "1", "3300", "300", 2*time.Second), fill("1111468664328269807", "buy", "open", "1", "3000", "0", 4*time.Second)}, fills...)
	e.exec("update live_accounts set next_sync_at = now(), history = jsonb_set(history, '{fills,to}', to_jsonb(now() - interval '11 minutes'))")
	e.synced(live.New(e.Deps), 7)
	r = e.report(e.Cookie).Accounts[0]
	if f := find(t, r, plan.WeekLoss); r.Week.Pnl == nil || !close1(*r.Week.Pnl, -94.6+298) || f.Level != plan.Broken || !strings.Contains(f.Text, "earlier this week") {
		t.Errorf("won back: %+v", r)
	}

	// Removed and added back: the same names, so the notes on them stay.
	if w := e.Do("DELETE", "/api/live/accounts/"+a.ID, nil); w.Code != 204 {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	b := e.followed(x, key)
	if again := e.trades(b.ID); b.ID == a.ID || len(again) != 3 || again[1].ID != short.ID || again[2].ID != long.ID {
		t.Errorf("added back: %+v", again)
	}
}
