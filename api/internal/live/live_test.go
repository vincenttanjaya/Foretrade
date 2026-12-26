package live

import (
	"bytes"
	"encoding/json"
	"fmt"
	"log/slog"
	"maps"
	"math"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/vincenttanjaya/Foretrade/api/internal/app"
	"github.com/vincenttanjaya/Foretrade/api/internal/app/apptest"
	"github.com/vincenttanjaya/Foretrade/api/internal/store/storetest"
)

// The address PopDEX's own documentation uses as its example, and one of the exchange's own system accounts.
const (
	wallet  = "0x1234567890abcdef1234567890abcdef12345678"
	wallet2 = "0xfffffffffffffffffffffffffffffffffffffffa"
)

// venue is a fake of PopDEX's account API: "data" by wallet and path.
type venue struct {
	*httptest.Server
	mu       sync.Mutex
	now      time.Time // blockTime
	accounts map[string]map[string]any
	fills    map[string][]map[string]any // oldest first
	funding  map[string][]map[string]any
	fail     func(wallet, path string) int // an HTTP status, 0 = answer
	requests []string                      // "wallet path?query"
}

func newVenue(t testing.TB, upstream string) *venue {
	v := &venue{now: time.Now().UTC().Truncate(time.Second), accounts: map[string]map[string]any{}, fills: map[string][]map[string]any{}, funding: map[string][]map[string]any{}}
	u, err := url.Parse(upstream)
	if err != nil {
		t.Fatal(err)
	}
	market := httputil.NewSingleHostReverseProxy(u)
	v.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rest, ok := strings.CutPrefix(r.URL.Path, "/api/v1/account/")
		if !ok {
			market.ServeHTTP(w, r)
			return
		}
		v.serve(w, r, rest)
	}))
	t.Cleanup(v.Close)
	return v
}

func (v *venue) serve(w http.ResponseWriter, r *http.Request, rest string) {
	v.mu.Lock()
	defer v.mu.Unlock()
	who, path, _ := strings.Cut(rest, "/")
	v.requests = append(v.requests, path+"?"+r.URL.RawQuery)
	if v.fail != nil {
		if status := v.fail(who, path); status != 0 {
			w.WriteHeader(status)
			fmt.Fprint(w, `{"code":"50000","msg":"no"}`)
			return
		}
	}
	answer := func(data any, cursor string) {
		json.NewEncoder(w).Encode(map[string]any{"code": "200", "msg": "success", "data": data, "cursor": cursor, "blockTime": ms(v.now)})
	}
	account, ok := v.accounts[who]
	switch {
	case !ok && path == "overview":
		fmt.Fprint(w, `{"code":"11100","msg":"Account does not exist"}`)
		return
	case path == "trade/fills":
		rows, next := v.history(v.fills[who], r.URL.Query())
		answer(rows, next)
		return
	case path == "history/funding-rate":
		rows, next := v.history(v.funding[who], r.URL.Query())
		answer(rows, next)
		return
	}
	data := account[path]
	if data == nil {
		data = []any{}
	}
	answer(data, "")
}

// history pages rows, newest first, as PopDEX does.
func (v *venue) history(all []map[string]any, q url.Values) (rows []map[string]any, next string) {
	from, _ := strconv.ParseInt(q.Get("startTime"), 10, 64)
	to, _ := strconv.ParseInt(q.Get("endTime"), 10, 64)
	limit, _ := strconv.Atoi(q.Get("limit"))
	skip, _ := strconv.Atoi(q.Get("cursor"))
	rows = []map[string]any{}
	for _, row := range slices.Backward(all) {
		at, _ := strconv.ParseInt(row["createdAt"].(string), 10, 64)
		if at < from || at > to {
			continue
		}
		if skip > 0 {
			skip--
			continue
		}
		if len(rows) == limit {
			n, _ := strconv.Atoi(q.Get("cursor"))
			return rows, strconv.Itoa(n + limit)
		}
		rows = append(rows, row)
	}
	return rows, ""
}

func (v *venue) count(path string) (n int) {
	v.mu.Lock()
	defer v.mu.Unlock()
	for _, r := range v.requests {
		if strings.HasPrefix(r, path+"?") {
			n++
		}
	}
	return n
}

func (v *venue) set(f func()) { v.mu.Lock(); defer v.mu.Unlock(); f() }

func ms(t time.Time) string { return strconv.FormatInt(t.UnixMilli(), 10) }

// overviewOf is an account with equity and the given cross margin ratio.
func overviewOf(equity, mmr string) map[string]any {
	return map[string]any{"accountEquity": equity, "availableMargin": "400", "mmr": mmr, "imr": "0.1"}
}

func positionOf(contract, side, qty, entry, mark, liquidation string, more ...map[string]any) map[string]any {
	opened := time.Now().Add(-48 * time.Hour)
	p := map[string]any{"category": "Futures", "symbol": contract, "positionSide": side, "positionMode": "Oneway", "marginMode": "Cross", "symbolLeverage": "20",
		"holdQty": qty, "avgOpenPrice": entry, "markPrice": mark, "liquidationPrice": liquidation, "unPnl": "0", "initialMargin": "100",
		"fundingFee": "-1.5", "openFee": "-0.4", "closeFee": "0", "createdAt": ms(opened), "updatedAt": ms(opened)}
	for _, m := range more {
		for k, val := range m {
			p[k] = val
		}
	}
	return p
}

func fillOf(id string, at time.Time, contract, side, qty, price string) map[string]any {
	return map[string]any{"execId": id, "orderId": "9" + id, "symbol": contract, "side": side, "positionSide": "Long", "execPrice": price, "execQty": qty, "execPnl": "0",
		"tradeScope": "Taker", "cmdSource": "User", "createdAt": ms(at), "feeDetail": []map[string]string{{"feeToken": "USDT", "fee": "0.05"}}}
}

type env struct {
	*apptest.Env
	*Service
	v *venue
}

func newEnv(t testing.TB) *env {
	var s *Service
	e := apptest.New(t, func(mux *http.ServeMux, d *app.Deps) { s = New(d); s.Register(mux) }, apptest.Options{})
	v := newVenue(t, e.Binance.URL)
	e.Market.PopdexBase = v.URL
	return &env{e, s, v}
}

// call decodes a successful answer, or fails the test.
func (e *env) call(t testing.TB, c *http.Cookie, method, path string, body any, status int) map[string]json.RawMessage {
	t.Helper()
	w := e.DoAs(c, method, path, body)
	if w.Code != status {
		t.Fatalf("%s %s = %d %s, want %d", method, path, w.Code, w.Body, status)
	}
	out := map[string]json.RawMessage{}
	if w.Body.Len() > 0 {
		if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
			t.Fatal(err)
		}
	}
	return out
}

func account(t testing.TB, m map[string]json.RawMessage) (a Account) {
	t.Helper()
	if err := json.Unmarshal(m["account"], &a); err != nil {
		t.Fatal(err)
	}
	return a
}

func (e *env) follow(t testing.TB, address string) Account {
	t.Helper()
	return account(t, e.call(t, e.Cookie, "POST", "/api/live/accounts", map[string]any{"venue": "popdex", "address": address}, 201))
}

func (e *env) exec(t testing.TB, sql string, args ...any) {
	t.Helper()
	if _, err := e.Deps.DB.Exec(t.Context(), sql, args...); err != nil {
		t.Fatal(err)
	}
}

func near(t testing.TB, what string, got *float64, want float64) {
	t.Helper()
	if got == nil || math.Abs(*got-want) > 1e-6*math.Max(1, math.Abs(want)) {
		t.Errorf("%s = %v, want %v", what, show(got), want)
	}
}

func show(x *float64) any {
	if x == nil {
		return nil
	}
	return *x
}

// quietLog collects what is logged during the test.
func quietLog(t testing.TB) *bytes.Buffer {
	var buf bytes.Buffer
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&lockedWriter{w: &buf}, &slog.HandlerOptions{Level: slog.LevelDebug})))
	t.Cleanup(func() { slog.SetDefault(old) })
	return &buf
}

type lockedWriter struct {
	mu sync.Mutex
	w  *bytes.Buffer
}

func (l *lockedWriter) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.w.Write(p)
}

func TestFollowPopdex(t *testing.T) {
	e := newEnv(t)
	e.v.accounts[wallet] = map[string]any{
		"overview": overviewOf("1000", "0.25"),
		"positions": []any{
			positionOf("SAMSUNGUSDT", "Long", "20", "110", "100", "95", map[string]any{"unPnl": "-200", "initialMargin": "110"}),
			positionOf("NEWCOUSDT", "Short", "10", "50", "50", "0"),
			positionOf("NVDAUSDT", "Short", "5", "200", "200", "206"),
		},
		"plan-orders": []any{
			map[string]any{"category": "Futures", "symbol": "SAMSUNGUSDT", "side": "Sell", "positionSide": "Long", "orderType": "Tpsl", "status": "WaitToTrigger", "qty": "10",
				"tpsl": map[string]any{"stopLossPrice": "97", "takeProfitPrice": "130"}},
			map[string]any{"category": "Futures", "symbol": "NVDAUSDT", "side": "Buy", "positionSide": "Short", "orderType": "Plan", "isReduceOnly": true, "qty": "5",
				"plan": map[string]any{"triggerPrice": "210", "triggerCondition": "GreaterEqual"}},
			map[string]any{"category": "Futures", "symbol": "NVDAUSDT", "side": "Buy", "positionSide": "Short", "orderType": "Plan", "isReduceOnly": false, "qty": "5",
				"plan": map[string]any{"triggerPrice": "204", "triggerCondition": "GreaterEqual"}},
		},
		"subaccounts": []string{wallet2, "nonsense"},
	}
	got := e.call(t, e.Cookie, "POST", "/api/live/accounts", map[string]any{"venue": "popdex", "address": " 0x" + strings.ToUpper(wallet[2:]) + "\n", "label": "  My   main "}, 201)
	a := account(t, got)
	if string(got["subaccounts"]) != `["`+wallet2+`"]` {
		t.Errorf("subaccounts %s", got["subaccounts"])
	}
	if a.Address != wallet || a.Label != "My main" || a.SyncedAt == nil || a.Problem != "" || a.Estimated {
		t.Fatalf("account %+v", a)
	}
	near(t, "equity", a.Equity, 1000)
	near(t, "margin ratio", a.MarginRatioPct, 25)
	near(t, "notional", &a.Notional, 2000+500+1000)
	near(t, "effective leverage", a.EffectiveLeverage, 3.5)
	near(t, "unrealized", a.UnrealizedPnl, -200)

	var order []string
	for _, p := range a.Positions {
		order = append(order, p.VenueSymbol)
	}
	if !slices.Equal(order, []string{"NVDAUSDT", "SAMSUNGUSDT", "NEWCOUSDT"}) { // 3% away, 5% away, far
		t.Fatalf("order %v", order)
	}
	nvda, smsn, newco := a.Positions[0], a.Positions[1], a.Positions[2]
	if smsn.Symbol != "SMSN" || !smsn.Known || newco.Symbol != "NEWCOUSDT" || newco.Known {
		t.Errorf("symbols %q %v, %q %v", smsn.Symbol, smsn.Known, newco.Symbol, newco.Known)
	}
	near(t, "move to liquidation of the long", smsn.LiquidationMovePct, -5)
	near(t, "move to liquidation of the short", nvda.LiquidationMovePct, 3)
	near(t, "pnl of margin", smsn.UnrealizedPctMargin, -200.0/110*100)
	near(t, "pnl of equity", smsn.UnrealizedPctEquity, -20)
	near(t, "funding", smsn.FundingPaid, -1.5)
	near(t, "fees", smsn.Fees, 0.4)
	if smsn.Stops != "set" || smsn.Stop == nil || smsn.Target == nil || newco.Stops != "none" || newco.LiquidationPrice == nil || !newco.LiquidationEstimated || smsn.LiquidationEstimated {
		t.Fatalf("stops %+v %+v", smsn, newco)
	}
	near(t, "stop", &smsn.Stop.Price, 97)
	near(t, "move to stop", smsn.Stop.MovePct, -3)
	near(t, "loss from here", smsn.Stop.Change, -30) // it closes 10 of the 20
	near(t, "result at stop", &smsn.Stop.Pnl, -130)
	near(t, "covers", &smsn.Stop.CoversPct, 50)
	near(t, "target", &smsn.Target.Price, 130)
	if smsn.Stop.PastLiquidation {
		t.Error("a stop at 97 comes before the liquidation at 95")
	}
	if nvda.Stop == nil || nvda.Stop.Price != 210 || !nvda.Stop.PastLiquidation {
		t.Errorf("a stop at 210 is past the liquidation at 206: %+v", nvda.Stop)
	}

	// The same address again, and the list.
	if w := e.Do("POST", "/api/live/accounts", map[string]any{"venue": "popdex", "address": wallet}); w.Code != 409 || !strings.Contains(w.Body.String(), "My main") {
		t.Errorf("twice: %d %s", w.Code, w.Body)
	}
	if w := e.Do("POST", "/api/live/accounts", map[string]any{"venue": "popdex", "address": wallet2}); w.Code != 400 || !strings.Contains(w.Body.String(), "no account at this address") {
		t.Errorf("unknown address: %d %s", w.Code, w.Body)
	}
	var snap Snapshot
	if err := json.Unmarshal(e.Do("GET", "/api/live", nil).Body.Bytes(), &snap); err != nil || len(snap.Accounts) != 1 || len(snap.Accounts[0].Positions) != 3 {
		t.Fatalf("snapshot %+v %v", snap, err)
	}
}

// The shape of a stop order is known from the documentation only. One that reads differently must not become "no stop set".
func TestUnreadableOrderMakesTheStopUnknown(t *testing.T) {
	stop := map[string]any{"category": "Futures", "symbol": "NVDAUSDT", "side": "Sell", "positionSide": "Long", "orderType": "Tpsl", "status": "WaitToTrigger", "qty": "5",
		"tpsl": map[string]any{"stopLossPrice": "190"}}
	plan := map[string]any{"category": "Futures", "symbol": "NVDAUSDT", "side": "Sell", "positionSide": "Long", "orderType": "Plan", "isReduceOnly": true, "qty": "5",
		"plan": map[string]any{"triggerPrice": "190", "triggerCondition": "LessEqual"}}
	with := func(order map[string]any, change map[string]any) map[string]any {
		out := maps.Clone(order)
		maps.Copy(out, change)
		return out
	}
	for name, c := range map[string]struct {
		orders []any
		want   string
	}{
		"no order":                 {nil, "none"},
		"a stop":                   {[]any{stop}, "set"},
		"a trigger order":          {[]any{plan}, "set"},
		"only a target":            {[]any{with(stop, map[string]any{"tpsl": map[string]any{"takeProfitPrice": "250"}})}, "none"},
		"an order that adds":       {[]any{with(plan, map[string]any{"isReduceOnly": false})}, "none"},
		"another symbol":           {[]any{with(stop, map[string]any{"symbol": "TSLAUSDT", "tpsl": nil})}, "none"},
		"another category":         {[]any{with(stop, map[string]any{"category": "Spot", "tpsl": nil})}, "none"},
		"no price":                 {[]any{with(stop, map[string]any{"tpsl": map[string]any{"sl": "190"}})}, "unknown"},
		"another status":           {[]any{with(stop, map[string]any{"status": "Resting"})}, "unknown"},
		"another side":             {[]any{with(stop, map[string]any{"side": "Close"})}, "unknown"},
		"another condition":        {[]any{with(plan, map[string]any{"plan": map[string]any{"triggerPrice": "190", "triggerCondition": "Below"}})}, "unknown"},
		"a stop and an unreadable": {[]any{with(stop, map[string]any{"tpsl": nil}), stop}, "set"},
	} {
		t.Run(name, func(t *testing.T) {
			e := newEnv(t)
			e.v.accounts[wallet] = map[string]any{"overview": overviewOf("1000", "0"), "positions": []any{positionOf("NVDAUSDT", "Long", "5", "200", "200", "180")}, "plan-orders": c.orders}
			p := e.follow(t, wallet).Positions[0]
			if p.Stops != c.want || (p.Stop != nil) != (c.want == "set") {
				t.Errorf("stops %q %+v, want %q", p.Stops, p.Stop, c.want)
			}
		})
	}
}

func TestIsolatedPositionsHaveNoSharedMarginRatio(t *testing.T) {
	e := newEnv(t)
	e.v.accounts[wallet] = map[string]any{"overview": overviewOf("1000", "0"),
		"positions": []any{positionOf("NVDAUSDT", "Long", "5", "200", "200", "180", map[string]any{"marginMode": "Isolated"})}}
	if a := e.follow(t, wallet); a.MarginRatioPct != nil || a.Positions[0].MarginMode != "isolated" {
		t.Errorf("margin ratio %v of %q", show(a.MarginRatioPct), a.Positions[0].MarginMode)
	}
}

func TestSecretsAreRefused(t *testing.T) {
	e := newEnv(t)
	logs := quietLog(t)
	e.v.accounts[wallet] = map[string]any{"overview": overviewOf("1000", "0")}
	key := strings.Repeat("4c0883a6", 8)
	phrase := "test test test test test test test test test test test junk" // the example phrase of every Ethereum test node
	manual := func(k, v string) map[string]any {
		m := map[string]any{"symbol": "NVDA", "side": "long", "qty": 1, "entry": 100, "leverage": 5}
		m[k] = v
		return m
	}
	for _, secret := range []string{key, "0x" + key, " 0X" + strings.ToUpper(key) + " ", key[:60], phrase, strings.ReplaceAll(phrase, " ", ", "), strings.ToUpper(phrase),
		"5K" + strings.Repeat("jQ7", 17), "的 一 是 在 不 了 有 和 人 这 中 大"} {
		for _, c := range []struct {
			method, path string
			body         any
		}{
			{"POST", "/api/live/accounts", map[string]any{"venue": "popdex", "address": secret}},
			{"POST", "/api/live/accounts", map[string]any{"venue": "popdex", "address": wallet, "label": secret}},
			{"POST", "/api/live/accounts", map[string]any{"venue": "manual", "label": secret}},
			{"POST", "/api/live/accounts", map[string]any{"venue": "manual", "address": secret}},
			{"POST", "/api/live/positions", manual("symbol", secret)},
			{"POST", "/api/live/positions", manual("label", secret)},
			{"POST", "/api/live/import", map[string]any{"csv": secret + "\n"}},
			{"POST", "/api/live/import/preview", map[string]any{"csv": "time,symbol,side,qty,price\n2026-12-01 10:00:00," + strings.ReplaceAll(secret, ",", "") + ",buy,1,1\n"}},
		} {
			w := e.Do(c.method, c.path, c.body)
			if w.Code != 400 && c.path != "/api/live/import/preview" {
				t.Errorf("%s %s with a secret = %d %s", c.method, c.path, w.Code, w.Body)
			}
			if strings.Contains(strings.ToLower(w.Body.String()), strings.ToLower(strings.TrimSpace(secret))) {
				t.Errorf("%s sends the secret back: %s", c.path, w.Body)
			}
			if _, isMap := c.body.(map[string]any)["csv"]; !isMap && !strings.Contains(w.Body.String(), "treat it as exposed") {
				t.Errorf("%s does not warn: %s", c.path, w.Body)
			}
		}
	}
	var stored int
	if err := e.Deps.DB.QueryRow(t.Context(), "select (select count(*) from live_accounts) + (select count(*) from live_fills) + (select count(*) from live_manual)").Scan(&stored); err != nil || stored != 0 {
		t.Errorf("%d rows stored %v", stored, err)
	}
	if n := e.v.count("overview"); n != 0 {
		t.Errorf("the venue was asked %d times", n)
	}
	for _, part := range []string{key[:20], "junk"} {
		if strings.Contains(strings.ToLower(logs.String()), part) {
			t.Errorf("the log holds a secret")
		}
	}
	for _, fine := range []string{"Main", "My PopDEX account for the Asian stocks", "Binance, 20x, long only", "币安 主账户", wallet} {
		if secretLike(fine) {
			t.Errorf("%q is no secret", fine)
		}
	}
}

func TestOwnership(t *testing.T) {
	e := newEnv(t)
	e.v.accounts[wallet] = map[string]any{"overview": overviewOf("1000", "0"), "positions": []any{positionOf("NVDAUSDT", "Long", "5", "200", "200", "180")}}
	a := e.follow(t, wallet)
	open := e.call(t, e.Cookie, "POST", "/api/live/positions", map[string]any{"symbol": "NVDA", "side": "long", "qty": 1, "entry": 100, "leverage": 5}, 201)
	manualAccount := account(t, open)
	position := manualAccount.Positions[0].ID
	imported := account(t, e.call(t, e.Cookie, "POST", "/api/live/import", map[string]any{"csv": "time,symbol,side,qty,price\n2026-12-01 10:00:00,NVDA,buy,1,100\n"}, 200))

	other := e.Session(storetest.User(t, e.Deps.DB))
	edit := map[string]any{"symbol": "NVDA", "side": "long", "qty": 1, "entry": 100, "leverage": 5}
	for _, c := range []struct {
		method, path string
		body         any
	}{
		{"PATCH", "/api/live/accounts/" + a.ID, map[string]any{"label": "Mine now"}},
		{"DELETE", "/api/live/accounts/" + a.ID, nil},
		{"POST", "/api/live/positions", map[string]any{"accountId": manualAccount.ID, "symbol": "NVDA", "side": "long", "qty": 1, "entry": 100, "leverage": 5}},
		{"PUT", "/api/live/positions/" + position, edit},
		{"POST", "/api/live/positions/" + position + "/close", map[string]any{"price": 90}},
		{"DELETE", "/api/live/positions/" + position, nil},
		{"POST", "/api/live/import", map[string]any{"accountId": imported.ID, "csv": "time,symbol,side,qty,price\n2026-12-02 10:00:00,NVDA,sell,1,100\n"}},
		{"PATCH", "/api/live/accounts/not-an-id", map[string]any{"label": "x"}},
	} {
		if w := e.DoAs(other, c.method, c.path, c.body); w.Code != 404 {
			t.Errorf("another user's %s %s = %d %s", c.method, c.path, w.Code, w.Body)
		}
	}
	for _, path := range []string{"/api/live", "/api/live/fills", "/api/live/fills?account=" + manualAccount.ID} {
		if w := e.DoAs(other, "GET", path, nil); w.Code != 200 || strings.Contains(w.Body.String(), "NVDA") {
			t.Errorf("another user's %s = %d %s", path, w.Code, w.Body)
		}
	}
	if p := e.call(t, other, "POST", "/api/live/import/preview", map[string]any{"accountId": imported.ID, "csv": "time,symbol,side,qty,price\n2026-12-01 10:00:00,NVDA,buy,1,100\n"}, 200); string(p["known"]) != "0" {
		t.Errorf("the preview tells what another account holds: %s", p["known"])
	}
	for _, c := range [][2]string{{"GET", "/api/live"}, {"GET", "/api/live/fills"}, {"POST", "/api/live/accounts"}, {"PATCH", "/api/live/accounts/x"}, {"DELETE", "/api/live/accounts/x"},
		{"POST", "/api/live/positions"}, {"PUT", "/api/live/positions/x"}, {"POST", "/api/live/positions/x/close"}, {"DELETE", "/api/live/positions/x"},
		{"POST", "/api/live/import"}, {"POST", "/api/live/import/preview"}} {
		if w := e.DoAs(nil, c[0], c[1], map[string]any{}); w.Code != 401 {
			t.Errorf("signed out %s %s = %d", c[0], c[1], w.Code)
		}
	}
	// Everything is still the owner's.
	if snap, err := e.Snapshot(t.Context(), e.User); err != nil || len(snap.Accounts) != 3 {
		t.Errorf("owner has %+v %v", snap, err)
	}
	// Removing an account removes its data.
	e.call(t, e.Cookie, "DELETE", "/api/live/accounts/"+manualAccount.ID, nil, 204)
	var left int
	if err := e.Deps.DB.QueryRow(t.Context(), "select (select count(*) from live_fills where account_id = $1) + (select count(*) from live_manual where account_id = $1)", manualAccount.ID).Scan(&left); err != nil || left != 0 {
		t.Errorf("%d rows left %v", left, err)
	}
}

func TestAccountCap(t *testing.T) {
	e := newEnv(t)
	var wg sync.WaitGroup
	codes := make([]int, 12)
	for i := range codes {
		wg.Go(func() {
			codes[i] = e.Do("POST", "/api/live/accounts", map[string]any{"venue": "manual", "label": fmt.Sprint("A ", i)}).Code
		})
	}
	wg.Wait()
	made := 0
	for _, c := range codes {
		if c == 201 {
			made++
		} else if c != 409 {
			t.Errorf("status %d", c)
		}
	}
	if made != maxAccounts {
		t.Errorf("%d accounts made at once, want %d", made, maxAccounts)
	}
}

func TestBadInput(t *testing.T) {
	e := newEnv(t)
	ok := func(change map[string]any) map[string]any {
		m := map[string]any{"symbol": "NVDA", "side": "long", "qty": 1, "entry": 100, "leverage": 5}
		for k, v := range change {
			m[k] = v
		}
		return m
	}
	for _, body := range []any{
		"{", ok(map[string]any{"side": "up"}), ok(map[string]any{"qty": 0}), ok(map[string]any{"qty": -1}), ok(map[string]any{"entry": 0}), ok(map[string]any{"leverage": 0.5}),
		ok(map[string]any{"leverage": 1000}), ok(map[string]any{"stop": -3}), ok(map[string]any{"stop": 120, "target": 90}), ok(map[string]any{"side": "short", "stop": 90, "target": 120}),
		ok(map[string]any{"symbol": ""}), ok(map[string]any{"symbol": "<b>"}), ok(map[string]any{"fees": -1}), ok(map[string]any{"openedAt": "2999-01-01T00:00:00Z"}),
		ok(map[string]any{"qty": 1e9, "entry": 1e9}), `{"symbol":"NVDA","side":"long","qty":1e999,"entry":1,"leverage":1}`,
	} {
		if w := e.Do("POST", "/api/live/positions", body); w.Code != 400 {
			t.Errorf("position %v = %d %s", body, w.Code, w.Body)
		}
	}
	for _, body := range []any{"[]", map[string]any{"venue": "binance"}, map[string]any{"venue": "popdex"}, map[string]any{"venue": "popdex", "address": "0x12"},
		map[string]any{"venue": "manual", "balance": -5}, map[string]any{"venue": "manual", "label": strings.Repeat("x", 41)}} {
		if w := e.Do("POST", "/api/live/accounts", body); w.Code != 400 {
			t.Errorf("account %v = %d %s", body, w.Code, w.Body)
		}
	}
	for _, q := range []string{"0", "201", "x"} {
		if w := e.Do("GET", "/api/live/fills?limit="+q, nil); w.Code != 400 {
			t.Errorf("limit %s = %d", q, w.Code)
		}
	}
	// What failed left nothing behind.
	if snap, err := e.Snapshot(t.Context(), e.User); err != nil || len(snap.Accounts) != 0 {
		t.Errorf("accounts %+v %v", snap.Accounts, err)
	}
}
