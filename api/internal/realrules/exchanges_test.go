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
	ctx, stop := context.WithCancel(e.t.Context())
	defer stop()
	go svc.Run(ctx)
	for deadline := time.Now().Add(20 * time.Second); ; time.Sleep(50 * time.Millisecond) {
		snap, err := svc.Snapshot(e.t.Context(), e.User)
		if err != nil {
			e.t.Fatal(err)
		}
		if a := snap.Accounts[0]; a.History.Complete && a.History.Fills > 0 {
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
