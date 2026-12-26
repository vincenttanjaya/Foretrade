package live

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/vincenttanjaya/Foretrade/api/internal/alerts"
	"github.com/vincenttanjaya/Foretrade/api/internal/live/readonly"
	"github.com/vincenttanjaya/Foretrade/api/internal/market"
	"github.com/vincenttanjaya/Foretrade/api/internal/secretbox"
	"github.com/vincenttanjaya/Foretrade/api/internal/store/storetest"
)

// The keys of these tests, in the exchanges' shape: 64 letters and digits, and bg_ with a passphrase.
var (
	binanceKey = keyInput{Key: strings.Repeat("bK3y", 15) + "last", Secret: strings.Repeat("s3cR", 16)}
	bitgetKey  = keyInput{Key: "bg_" + strings.Repeat("a1", 14) + "tail", Secret: strings.Repeat("5e", 32), Passphrase: "PassPhrase1"}
	serverKey  = strings.Repeat("ab", 32)
	nextKey    = strings.Repeat("cd", 32)
)

// exchange is a fake of Binance and Bitget behind readonly's transport: an answer by path.
type exchange struct {
	mu       sync.Mutex
	answers  map[string]any // a value, or a func(url.Values) any
	fail     map[string]refusal
	requests []*http.Request
}

type refusal struct {
	status int
	code   string
}

func (x *exchange) RoundTrip(r *http.Request) (*http.Response, error) {
	x.mu.Lock()
	defer x.mu.Unlock()
	x.requests = append(x.requests, r)
	q := r.URL.Query()
	bitget := r.URL.Host == "api.bitget.com"
	status, body := 200, any(nil)
	if f, ok := x.fail[r.URL.Path]; ok {
		if status = f.status; bitget {
			body = map[string]any{"code": f.code, "msg": "no", "data": nil}
		} else {
			n, _ := strconv.Atoi(f.code)
			body = map[string]any{"code": n, "msg": "no"}
		}
	} else {
		switch a := x.answers[r.URL.Path].(type) {
		case nil:
			status, body = 404, map[string]any{"msg": "no such path in this test"}
		case func(url.Values) any:
			body = a(q)
		default:
			body = a
		}
		if bitget && status == 200 {
			body = map[string]any{"code": "00000", "msg": "success", "requestTime": time.Now().UnixMilli(), "data": body}
		}
	}
	b, err := json.Marshal(body)
	if err != nil {
		return nil, err
	}
	return &http.Response{StatusCode: status, Header: http.Header{}, Body: io.NopCloser(bytes.NewReader(b)), Request: r}, nil
}

func (x *exchange) set(f func()) { x.mu.Lock(); defer x.mu.Unlock(); f() }

func (x *exchange) count(path string) (n int) {
	x.mu.Lock()
	defer x.mu.Unlock()
	for _, r := range x.requests {
		if r.URL.Path == path {
			n++
		}
	}
	return n
}

const (
	pathRights    = "/sapi/v1/account/apiRestrictions"
	pathOwner     = "/api/v3/account"
	pathAccount   = "/fapi/v3/account"
	pathPositions = "/fapi/v3/positionRisk"
	pathOrders    = "/fapi/v1/openOrders"
	pathAlgo      = "/fapi/v1/openAlgoOrders"
	pathTrades    = "/fapi/v1/userTrades"
	pathIncome    = "/fapi/v1/income"
	pathInfo      = "/api/v2/spot/account/info"
	pathUnified   = "/api/v3/account/info"
)

type obj = map[string]any

// readOnly is the documented answer about a key with nothing but Enable Reading, with changes.
func readOnly(change ...any) obj {
	o := obj{"ipRestrict": false, "createTime": 1698645219000, "enableReading": true, "enableWithdrawals": false, "enableInternalTransfer": false, "enableMargin": false, "enableFutures": false,
		"permitsUniversalTransfer": false, "enableVanillaOptions": false, "enableFixApiTrade": false, "enableFixReadOnly": false, "enableSpotAndMarginTrading": false, "enablePortfolioMarginTrading": false}
	for i := 0; i < len(change); i += 2 {
		if name := change[i].(string); change[i+1] == nil {
			delete(o, name)
		} else {
			o[name] = change[i+1]
		}
	}
	return o
}

func newExchange() *exchange {
	none := []any{}
	return &exchange{fail: map[string]refusal{}, answers: map[string]any{
		pathRights:                               readOnly(),
		pathOwner:                                obj{"uid": 354937868, "canTrade": true, "accountType": "SPOT", "balances": none},
		"/fapi/v1/accountConfig":                 obj{"canTrade": true, "multiAssetsMargin": false, "dualSidePosition": false},
		pathAccount:                              obj{"totalMarginBalance": "1000", "availableBalance": "600", "totalCrossWalletBalance": "1000", "totalCrossUnPnl": "0", "assets": []obj{asset("USDT", "1000", "600", "50")}, "positions": none},
		pathPositions:                            none,
		"/fapi/v1/symbolConfig":                  []obj{{"symbol": "BTCUSDT", "marginType": "CROSSED", "leverage": 20}, {"symbol": "NVDAUSDT", "marginType": "ISOLATED", "leverage": 5}},
		pathOrders:                               none,
		pathAlgo:                                 none,
		pathTrades:                               none,
		pathIncome:                               none,
		pathInfo:                                 obj{"userId": "1234567", "ips": "", "authorities": []string{"coor", "cpor"}},
		"/api/v2/mix/account/accounts":           []obj{{"marginCoin": "USDT", "accountEquity": "2000", "crossedMaxAvailable": "1500", "crossedRiskRate": "0.04", "assetMode": "single"}},
		"/api/v2/mix/position/all-position":      none,
		"/api/v2/mix/order/orders-plan-pending":  obj{"entrustedList": nil, "endId": nil},
		"/api/v2/mix/order/fills":                obj{"fillList": nil, "endId": nil},
		"/api/v2/mix/account/bill":               obj{"bills": none, "endId": ""},
		pathUnified:                              obj{"userId": "1234567", "ips": "1.2.3.4", "permType": "read-only", "permissions": []string{"uta_mgt", "uta_trade"}},
		"/api/v3/account/assets":                 obj{"accountEquity": "3000", "effEquity": "2900", "imr": "0", "mmr": "0", "mgnRatio": "0.02"},
		"/api/v3/position/current-position":      obj{"list": nil},
		"/api/v3/trade/unfilled-strategy-orders": none,
		"/api/v3/trade/fills":                    obj{"list": nil, "cursor": nil},
		"/api/v3/account/financial-records":      obj{"list": none, "cursor": ""},
	}}
}

func asset(name, equity, free, maintenance string) obj {
	return obj{"asset": name, "marginBalance": equity, "availableBalance": free, "crossWalletBalance": equity, "crossUnPnl": "0", "maintMargin": maintenance}
}

func newKeyEnv(t testing.TB) (*env, *exchange) {
	e, x := newEnv(t), newExchange()
	e.exchange = readonly.New(x)
	e.Deps.Secrets = secretbox.Keys{Current: secretbox.New(serverKey)}
	return e, x
}

func keyBody(venue string, k keyInput) obj {
	return obj{"venue": venue, "key": k.Key, "secret": k.Secret, "passphrase": k.Passphrase}
}

func (e *env) addKey(t testing.TB, venue string, k keyInput) Account {
	t.Helper()
	return account(t, e.call(t, e.Cookie, "POST", "/api/live/accounts", keyBody(venue, k), 201))
}

func (e *env) refused(t testing.TB, method, path string, body any, status int, says ...string) {
	t.Helper()
	w := e.Do(method, path, body)
	if w.Code != status {
		t.Errorf("%s %s = %d %s, want %d", method, path, w.Code, w.Body, status)
	}
	for _, s := range says {
		if !strings.Contains(strings.ReplaceAll(w.Body.String(), `\u0026`, "&"), s) {
			t.Errorf("%s does not say %q", w.Body, s)
		}
	}
	noSecret(t, w.Body.String())
}

// noSecret fails when text has any part of a key that must stay on the server.
func noSecret(t testing.TB, text string) {
	t.Helper()
	for _, k := range []keyInput{binanceKey, bitgetKey} {
		for _, s := range []string{k.Key, k.Key[:12], k.Secret, k.Secret[:12], "PassPhrase1"} {
			if strings.Contains(text, s) {
				t.Errorf("a key shows in: %.300s", text)
			}
		}
	}
}

func (e *env) stored(t testing.TB, sql string) (n int) {
	t.Helper()
	if err := e.Deps.DB.QueryRow(t.Context(), sql).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestAKeyIsStoredSealedAndNeverShown(t *testing.T) {
	for _, c := range []struct {
		venue, name, hint string
		key               keyInput
	}{{VenueBinance, "Binance", "last", binanceKey}, {VenueBitget, "Bitget", "tail", bitgetKey}} {
		t.Run(c.venue, func(t *testing.T) {
			e, _ := newKeyEnv(t)
			logs := quietLog(t)
			w := e.Do("POST", "/api/live/accounts", keyBody(c.venue, c.key))
			if w.Code != 201 {
				t.Fatalf("%d %s", w.Code, w.Body)
			}
			noSecret(t, w.Body.String())
			a := e.only(t)
			if a.Venue != c.venue || a.Label != c.name || a.Equity == nil || a.Estimated || a.Problem != "" || a.Key == nil || a.Key.Hint != c.hint || a.Key.IPBound == nil || *a.Key.IPBound || a.SyncedAt == nil {
				t.Errorf("account %+v", a)
			}
			e.due(t)
			e.sweep(t)
			noSecret(t, e.Do("GET", "/api/live", nil).Body.String())
			noSecret(t, logs.String())
			var sealed []byte
			var row string
			if err := e.Deps.DB.QueryRow(t.Context(), "select sealed, (select row_to_json(k)::text || row_to_json(a)::text from live_accounts a where a.id = k.account_id) from live_keys k").Scan(&sealed, &row); err != nil {
				t.Fatal(err)
			}
			noSecret(t, string(sealed))
			noSecret(t, row)
			if _, _, err := e.Deps.Secrets.Open(sealed, sealedFor("another account")); err == nil {
				t.Error("the sealed key is not bound to its account")
			}
			e.refused(t, "POST", "/api/live/accounts", keyBody(c.venue, c.key), 409, "You already read this account")
			e.call(t, e.Cookie, "DELETE", "/api/live/accounts/"+a.ID, nil, 204)
			if n := e.stored(t, "select count(*) from live_keys"); n != 0 {
				t.Error("the key outlived its account")
			}
		})
	}
}

// Whatever is not plainly a read-only key is refused, with what to change, and nothing is stored.
func TestKeysThatCanDoMoreAreRefused(t *testing.T) {
	info := func(codes ...string) obj { return obj{"userId": 1234567, "ips": "", "authorities": codes} }
	uta := func(kind string, permissions ...string) obj {
		return obj{"userId": 1234567, "ips": []string{}, "permType": kind, "permissions": permissions}
	}
	for name, c := range map[string]struct {
		venue  string
		answer any
		says   []string
	}{
		"futures":               {VenueBinance, readOnly("enableFutures", true), []string{"untick: Enable Futures.", "Leave only Enable Reading ticked"}},
		"several":               {VenueBinance, readOnly("enableWithdrawals", true, "enableSpotAndMarginTrading", true), []string{"untick: Enable Spot & Margin Trading, Enable Withdrawals."}},
		"transfer":              {VenueBinance, readOnly("permitsUniversalTransfer", true), []string{"Permits Universal Transfer"}},
		"internal transfer":     {VenueBinance, readOnly("enableInternalTransfer", true), []string{"Enable Internal Transfer"}},
		"margin":                {VenueBinance, readOnly("enableMargin", true), []string{"Enable Margin"}},
		"options":               {VenueBinance, readOnly("enableVanillaOptions", true), []string{"Enable European Options"}},
		"portfolio margin":      {VenueBinance, readOnly("enablePortfolioMarginTrading", true), []string{"Enable Portfolio Margin Trading"}},
		"fix":                   {VenueBinance, readOnly("enableFixApiTrade", true), []string{"FIX API trading"}},
		"a new right":           {VenueBinance, readOnly("enableRobots", true), []string{"not understood", "enableRobots"}},
		"a new kind of right":   {VenueBinance, readOnly("scopes", []string{"trade"}), []string{"not understood", "scopes"}},
		"a missing right":       {VenueBinance, readOnly("enableFutures", nil), []string{"not understood", "enableFutures"}},
		"a right as a text":     {VenueBinance, readOnly("enableFutures", "false"), []string{"not understood"}},
		"no reading":            {VenueBinance, readOnly("enableReading", false), []string{"tick Enable Reading and nothing else"}},
		"empty":                 {VenueBinance, obj{}, []string{"not understood"}},
		"odd field name":        {VenueBinance, readOnly("<b>x</b>", true), []string{"not understood, and"}},
		"bitget orders":         {VenueBitget, info("coor", "cpor", "coow"), []string{"choose Read-only", "untick: futures orders."}},
		"bitget withdrawals":    {VenueBitget, info("coor", "cpor", "wwow", "wtow"), []string{"withdrawals, transfers"}},
		"bitget new code":       {VenueBitget, info("coor", "cpor", "zzzr"), []string{"not understood", "zzzr"}},
		"bitget no codes":       {VenueBitget, info(), []string{"not understood"}},
		"bitget no futures":     {VenueBitget, info("stor"), []string{"can't read futures"}},
		"bitget no user":        {VenueBitget, obj{"authorities": []string{"coor", "cpor"}}, []string{"not understood"}},
		"unified write":         {VenueBitget, uta("read-and-write", "uta_mgt", "uta_trade"), []string{"choose Read-only instead of Read and write"}},
		"unified odd kind":      {VenueBitget, uta("maybe", "uta_mgt", "uta_trade"), []string{"not understood"}},
		"unified no kind":       {VenueBitget, uta("", "uta_mgt", "uta_trade"), []string{"not understood"}},
		"unified withdraw":      {VenueBitget, uta("read-only", "uta_mgt", "uta_trade", "withdraw"), []string{"withdrawals"}},
		"unified new right":     {VenueBitget, uta("read-only", "uta_mgt", "uta_trade", "launchpad"), []string{"not understood", "launchpad"}},
		"unified without trade": {VenueBitget, uta("read-only", "uta_mgt"), []string{"tick both"}},
	} {
		t.Run(name, func(t *testing.T) {
			e, x := newKeyEnv(t)
			logs := quietLog(t)
			k := binanceKey
			switch {
			case c.venue == VenueBinance:
				x.answers[pathRights] = c.answer
			case strings.HasPrefix(name, "unified"):
				k, x.fail[pathInfo], x.answers[pathUnified] = bitgetKey, refusal{400, "40085"}, c.answer
			default:
				k, x.answers[pathInfo] = bitgetKey, c.answer
			}
			e.refused(t, "POST", "/api/live/accounts", keyBody(c.venue, k), 400, append(c.says, "did not keep")...)
			if n := e.stored(t, "select (select count(*) from live_keys) + (select count(*) from live_accounts)"); n != 0 {
				t.Error("something was stored")
			}
			if n := x.count(pathAccount) + x.count(pathPositions); n != 0 {
				t.Error("the key was used further")
			}
			noSecret(t, logs.String())
		})
	}
}

func TestReadOnlyKeysAreTaken(t *testing.T) {
	for name, c := range map[string]struct {
		venue  string
		change func(*exchange)
		bound  any
	}{
		"binance": {VenueBinance, func(x *exchange) { x.answers[pathRights] = readOnly("ipRestrict", true, "enableFixReadOnly", true) }, true},
		"binance, older answer": {VenueBinance, func(x *exchange) {
			x.answers[pathRights] = readOnly("tradingAuthorityExpirationTime", 1628985600000, "enableFixApiTrade", nil, "enablePortfolioMarginTrading", nil)
		}, false},
		"binance, new and off": {VenueBinance, func(x *exchange) { x.answers[pathRights] = readOnly("enableRobots", false) }, false},
		"bitget": {VenueBitget, func(x *exchange) {
			x.answers[pathInfo] = obj{"userId": "77", "authorities": []string{"coor", "cpor", "stor", "wtor"}}
		}, nil},
		"bitget unified": {VenueBitget, func(x *exchange) { x.fail[pathInfo] = refusal{400, "40085"} }, true},
		"unified, other words": {VenueBitget, func(x *exchange) {
			x.fail[pathInfo], x.answers[pathUnified] = refusal{400, "40085"}, obj{"userId": 77, "permType": "read_only", "ips": []string{}, "permissions": []string{"uta_trade", "uta_mgt", "copy_futures_order"}}
		}, false},
	} {
		t.Run(name, func(t *testing.T) {
			e, x := newKeyEnv(t)
			c.change(x)
			k := binanceKey
			if c.venue == VenueBitget {
				k = bitgetKey
			}
			if a := e.addKey(t, c.venue, k); a.Problem != "" || a.Equity == nil || show2(a.Key.IPBound) != c.bound {
				t.Errorf("%+v %v", a, show2(a.Key.IPBound))
			}
		})
	}
}

func show2(b *bool) any {
	if b == nil {
		return nil
	}
	return *b
}

func TestKeysTypedWrong(t *testing.T) {
	e, x := newKeyEnv(t)
	with := func(k keyInput, f func(*keyInput)) keyInput { f(&k); return k }
	for name, c := range map[string]struct {
		venue string
		key   keyInput
		says  string
	}{
		"no secret":       {VenueBinance, keyInput{Key: binanceKey.Key}, "Enter both"},
		"spaces":          {VenueBinance, with(binanceKey, func(k *keyInput) { k.Secret = "two words" }), "without spaces"},
		"a line break":    {VenueBitget, with(bitgetKey, func(k *keyInput) { k.Passphrase = "a\r\nX-Evil: 1" }), "passphrase you chose"},
		"no passphrase":   {VenueBitget, with(bitgetKey, func(k *keyInput) { k.Passphrase = "" }), "passphrase you chose"},
		"a key file":      {VenueBinance, with(binanceKey, func(k *keyInput) { k.Secret = "-----BEGIN PRIVATE KEY-----\nabc" }), "system-generated"},
		"a wallet's key":  {VenueBinance, with(binanceKey, func(k *keyInput) { k.Secret = "0x" + strings.Repeat("ab", 32) }), "wallet's private key"},
		"a seed phrase":   {VenueBitget, with(bitgetKey, func(k *keyInput) { k.Passphrase = strings.Repeat("abandon ", 11) + "about" }), "seed phrase"},
		"the other venue": {VenueBinance, bitgetKey, "no passphrase"},
	} {
		w := e.Do("POST", "/api/live/accounts", keyBody(c.venue, c.key))
		if w.Code != 400 || !strings.Contains(w.Body.String(), c.says) {
			t.Errorf("%s: %d %s", name, w.Code, w.Body)
		}
		noSecret(t, w.Body.String())
	}
	e.refused(t, "POST", "/api/live/accounts", obj{"venue": "popdex", "address": wallet, "key": binanceKey.Key, "secret": binanceKey.Secret}, 400, "refused it and did not keep it")
	e.refused(t, "POST", "/api/live/accounts", obj{"venue": "manual", "secret": binanceKey.Secret}, 400, "did not keep it")
	e.refused(t, "POST", "/api/live/accounts", obj{"venue": "binance", "address": wallet}, 400, "nothing else")
	e.refused(t, "POST", "/api/live/accounts", obj{"venue": "binance", "label": binanceKey.Key}, 400, "did not keep it")
	if len(x.requests) != 0 {
		t.Errorf("%d requests for keys that can't be right", len(x.requests))
	}
	e.Deps.Secrets = secretbox.Keys{}
	e.refused(t, "POST", "/api/live/accounts", keyBody(VenueBinance, binanceKey), 409, "SECRET_KEY is not set")
	if len(x.requests) != 0 {
		t.Error("asked with a key that can't be stored")
	}
}

func TestWhyAKeyWasNotTaken(t *testing.T) {
	for name, c := range map[string]struct {
		venue, path string
		refusal     refusal
		status      int
		says        string
	}{
		"location":          {VenueBinance, pathRights, refusal{451, "0"}, 409, "doesn't serve this server's location"},
		"down":              {VenueBinance, pathRights, refusal{502, "0"}, 409, "not answering right now"},
		"unknown key":       {VenueBinance, pathRights, refusal{401, "-2015"}, 400, "does not accept this key"},
		"secret":            {VenueBinance, pathRights, refusal{400, "-1022"}, 400, "secret key does not belong"},
		"futures hidden":    {VenueBinance, pathAccount, refusal{401, "-2015"}, 400, "Do not tick Enable Futures"},
		"bitget passphrase": {VenueBitget, pathInfo, refusal{400, "40012"}, 400, "passphrase is wrong"},
		"bitget address":    {VenueBitget, pathInfo, refusal{400, "40018"}, 400, "other IP addresses only"},
		"bitget right":      {VenueBitget, "/api/v2/mix/account/accounts", refusal{400, "40014"}, 400, "does not let this key read futures"},
		"bitget limit":      {VenueBitget, pathInfo, refusal{429, "429"}, 409, "not answering right now"},
	} {
		t.Run(name, func(t *testing.T) {
			e, x := newKeyEnv(t)
			x.fail[c.path] = c.refusal
			k := binanceKey
			if c.venue == VenueBitget {
				k = bitgetKey
			}
			e.refused(t, "POST", "/api/live/accounts", keyBody(c.venue, k), c.status, c.says, "not ke")
			if e.stored(t, "select count(*) from live_keys") != 0 {
				t.Error("stored")
			}
		})
	}
}

// later makes the key's last check d older.
func (e *env) later(t testing.TB, d time.Duration) {
	t.Helper()
	e.exec(t, "update live_keys set checked_at = checked_at - make_interval(secs => $1)", d.Seconds())
}

func TestAKeyThatGainsRightsIsDeleted(t *testing.T) {
	for _, venue := range []string{VenueBinance, VenueBitget} {
		t.Run(venue, func(t *testing.T) {
			e, x := newKeyEnv(t)
			logs := quietLog(t)
			k, path, more, states := binanceKey, pathRights, any(readOnly("enableFutures", true)), pathAccount
			if venue == VenueBitget {
				k, path, more, states = bitgetKey, pathInfo, obj{"userId": "1234567", "authorities": []string{"coor", "cpor", "coow"}}, "/api/v2/mix/account/accounts"
			}
			e.addKey(t, venue, k)
			x.set(func() { x.answers[path] = more })
			asked := x.count(path)
			e.due(t)
			e.sweep(t)
			if x.count(path) != asked || e.only(t).Problem != "" {
				t.Error("asked for the rights again within the hour")
			}
			e.later(t, rightsEvery)
			e.due(t)
			read := x.count(states)
			e.sweep(t)
			a := e.only(t)
			if a.Problem != problemRights || a.Key != nil || a.Equity == nil || x.count(states) != read {
				t.Errorf("after gaining rights: %+v, %d reads", a, x.count(states)-read)
			}
			if e.stored(t, "select count(*) from live_keys where sealed is not null") != 0 || e.stored(t, "select count(*) from live_accounts where next_sync_at is not null") != 0 {
				t.Error("the key is still there, or still to be used")
			}
			var title, body, urgency, topic string
			if err := e.Deps.DB.QueryRow(t.Context(), "select title, body, urgency, topic from bell_items").Scan(&title, &body, &urgency, &topic); err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(title, "can now do more than read") || !strings.Contains(body, "untick") || !strings.Contains(body, "deleted its copy") || urgency != "urgent" || topic != "positions" {
				t.Errorf("bell: %s | %s | %s %s", title, body, urgency, topic)
			}
			noSecret(t, title+body+logs.String())
			// Its place can be taken by a key that only reads; the history stays.
			e.refused(t, "PUT", "/api/live/accounts/"+a.ID+"/key", keyBody(venue, k), 400, "do more than read")
			x.set(func() { x.answers[pathRights], x.answers[pathInfo] = readOnly(), newExchange().answers[pathInfo] })
			got := account(t, e.call(t, e.Cookie, "PUT", "/api/live/accounts/"+a.ID+"/key", obj{"key": k.Key, "secret": k.Secret, "passphrase": k.Passphrase}, 200))
			if got.Problem != "" || got.Key == nil || got.ID != a.ID {
				t.Errorf("after a new key: %+v", got)
			}
			e.due(t)
			if e.sweep(t) != 1 {
				t.Error("not read any more")
			}
		})
	}
}

func TestRightsThatCanNotBeAsked(t *testing.T) {
	e, x := newKeyEnv(t)
	quietLog(t)
	e.addKey(t, VenueBinance, binanceKey)
	step := func(what, problem string, asks bool) {
		t.Helper()
		e.due(t)
		before := x.count(pathAccount)
		e.sweep(t)
		if a := e.only(t); a.Problem != problem || (x.count(pathAccount) > before) != asks {
			t.Errorf("%s: problem %q, read %v", what, a.Problem, x.count(pathAccount) > before)
		}
	}
	// The check fails: the last good one counts for a day.
	x.set(func() { x.fail[pathRights] = refusal{503, "0"} })
	e.later(t, 2*time.Hour)
	step("check down", "", true)
	e.later(t, 23*time.Hour)
	step("check down for a day", "unreachable", false)
	x.set(func() { delete(x.fail, pathRights) })
	step("back", "", true)
	// An answer that isn't understood stops the reading at once, and keeps the key.
	x.set(func() { x.answers[pathRights] = readOnly("enableRobots", true) })
	e.later(t, 2*time.Hour)
	step("unclear", problemUnclear, false)
	step("still unclear", problemUnclear, false)
	if n := e.stored(t, "select count(*) from bell_items where kind = 'exchange_key' and urgency = 'normal'"); n != 1 {
		t.Errorf("%d bell items", n)
	}
	x.set(func() { x.answers[pathRights] = readOnly() })
	step("clear again", "", true)
	x.set(func() { x.fail[pathAccount] = refusal{401, "-2015"} })
	step("deleted at Binance", problemRefused, true)
	x.set(func() { x.fail[pathAccount] = refusal{451, "0"} })
	step("restricted", problemRestricted, true)
}

func TestUnifiedFlipIsFollowed(t *testing.T) {
	e, x := newKeyEnv(t)
	quietLog(t)
	e.addKey(t, VenueBitget, bitgetKey)
	x.set(func() {
		for path := range x.answers {
			if strings.HasPrefix(path, "/api/v2/") {
				x.fail[path] = refusal{400, "40085"}
			}
		}
	})
	e.due(t)
	e.sweep(t) // told that the account has moved
	e.due(t)
	e.sweep(t)
	if a := e.only(t); a.Problem != "" || *a.Equity != 3000 {
		t.Errorf("%+v", a)
	}
}

// SECRET_KEY changes: with the old one beside it nothing is lost, without it the account says what to do.
func TestSecretKeyRotation(t *testing.T) {
	e, _ := newKeyEnv(t)
	quietLog(t)
	id := e.addKey(t, VenueBitget, bitgetKey).ID
	e.Deps.Secrets = secretbox.Keys{Current: secretbox.New(nextKey), Previous: secretbox.New(serverKey)}
	if err := alerts.Reseal(t.Context(), e.Deps); err != nil {
		t.Fatal(err)
	}
	e.Deps.Secrets = secretbox.Keys{Current: secretbox.New(nextKey)}
	k, err := e.openKey(t.Context(), row{ID: id, UserID: e.User})
	if err != nil || k.Key.Key != bitgetKey.Key || k.Secret != bitgetKey.Secret || k.Passphrase != bitgetKey.Passphrase {
		t.Fatalf("after the rotation: %v", err)
	}
	e.Deps.Secrets = secretbox.Keys{Current: secretbox.New(serverKey)}
	e.due(t)
	e.sweep(t)
	if a := e.only(t); a.Problem != problemUnreadable || !strings.Contains(a.ProblemText(), "Enter the key again") {
		t.Errorf("%q %q", a.Problem, a.ProblemText())
	}
}

func TestKeysBelongToTheirUser(t *testing.T) {
	e, _ := newKeyEnv(t)
	id := e.addKey(t, VenueBinance, binanceKey).ID
	other := e.Session(storetest.User(t, e.Deps.DB))
	if w := e.DoAs(other, "PUT", "/api/live/accounts/"+id+"/key", keyBody(VenueBinance, binanceKey)); w.Code != 404 {
		t.Errorf("another user: %d %s", w.Code, w.Body)
	}
	e.refused(t, "PUT", "/api/live/accounts/00000000-0000-0000-0000-000000000000/key", keyBody(VenueBinance, binanceKey), 404)
	hand := account(t, e.call(t, e.Cookie, "POST", "/api/live/accounts", obj{"venue": "manual"}, 201))
	e.refused(t, "PUT", "/api/live/accounts/"+hand.ID+"/key", keyBody(VenueBinance, binanceKey), 400, "without a key")
	// Two users may read the same exchange account.
	e.call(t, other, "POST", "/api/live/accounts", keyBody(VenueBinance, binanceKey), 201)
}

// Two histories in one account, or one account twice, would count wrong whatever each trade says.
func TestAnAccountIsReadOnceAndNeverMixed(t *testing.T) {
	for venue, k := range map[string]keyInput{VenueBinance: binanceKey, VenueBitget: bitgetKey} {
		t.Run(venue, func(t *testing.T) {
			e, x := newKeyEnv(t)
			quietLog(t)
			id := e.addKey(t, venue, k).ID
			next := k
			next.Key = k.Key[:len(k.Key)-4] + "next"
			e.refused(t, "POST", "/api/live/accounts", keyBody(venue, next), 409, "You already read this account")
			e.call(t, e.Cookie, "PUT", "/api/live/accounts/"+id+"/key", keyBody(venue, next), 200)
			x.set(func() {
				x.answers[pathInfo] = obj{"userId": "999", "authorities": []string{"coor", "cpor"}}
				x.answers[pathOwner] = obj{"uid": 999}
			})
			e.refused(t, "PUT", "/api/live/accounts/"+id+"/key", keyBody(venue, k), 400, "another "+venueNames[venue]+" account")
			// Added by itself it is fine, and its key can't take the first one's place.
			second := e.addKey(t, venue, k).ID
			x.set(func() {
				x.answers[pathInfo], x.answers[pathOwner] = newExchange().answers[pathInfo], newExchange().answers[pathOwner]
			})
			e.refused(t, "PUT", "/api/live/accounts/"+second+"/key", keyBody(venue, next), 400, "another "+venueNames[venue]+" account")
		})
	}
}

// Binance need not say whose key it is: then the key itself is the name, as good as can be had.
func TestBinanceWithoutAnOwner(t *testing.T) {
	e, x := newKeyEnv(t)
	quietLog(t)
	x.fail[pathOwner] = refusal{503, "0"}
	e.refused(t, "POST", "/api/live/accounts", keyBody(VenueBinance, binanceKey), 409, "not answering right now")
	x.set(func() { x.fail[pathOwner] = refusal{401, "-2015"} })
	id := e.addKey(t, VenueBinance, binanceKey).ID
	e.refused(t, "POST", "/api/live/accounts", keyBody(VenueBinance, binanceKey), 409, "You already read this account")
	x.set(func() { delete(x.fail, pathOwner) })
	e.call(t, e.Cookie, "PUT", "/api/live/accounts/"+id+"/key", keyBody(VenueBinance, binanceKey), 200)
	if n := e.stored(t, "select count(*) from live_keys where ref = 'uid:354937868'"); n != 1 {
		t.Error("its owner is not known now")
	}
}

// A check that was under way when a key was replaced says nothing about the new one.
func TestALateCheckIsNotTheNewKeys(t *testing.T) {
	e, x := newKeyEnv(t)
	quietLog(t)
	id := e.addKey(t, VenueBitget, bitgetKey).ID
	e.later(t, 2*time.Hour)
	x.set(func() {
		answer := x.answers[pathInfo]
		x.answers[pathInfo] = func(url.Values) any { // the new key is stored while the exchange answers for the old one
			if _, err := e.Deps.DB.Exec(context.Background(), "update live_keys set hint = 'next', unified = true, checked_at = now() - interval '3 hours'"); err != nil {
				t.Error(err)
			}
			return answer
		}
	})
	e.due(t)
	e.sweep(t)
	if n := e.stored(t, "select count(*) from live_keys where account_id = '"+id+"' and unified and checked_at < now() - interval '2 hours'"); n != 1 {
		t.Error("the answer about the old key was written to the new one")
	}
}

// Every problem has a sentence of its own, and it names the exchange.
func TestProblemTexts(t *testing.T) {
	seen := map[string]bool{}
	for _, p := range []string{"unreachable", "no_account", problemRestricted, problemRefused, problemRights, problemUnclear, problemUnreadable} {
		text := Account{Venue: VenueBinance, Problem: p}.ProblemText()
		if text == "" || seen[text] {
			t.Errorf("%s: %q", p, text)
		}
		seen[text] = true
	}
	if (Account{Venue: VenueBinance}).ProblemText() != "" {
		t.Error("a problem without one")
	}
}

// reads runs what a reader does in one read of an account.
func reads(t testing.TB, r reader) state {
	t.Helper()
	s, err := read(t.Context(), r)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// past follows every page of a window.
func past[T any](t testing.TB, fetch func(context.Context, time.Time, time.Time, string) ([]T, string, error), from, to time.Time) (all []T) {
	t.Helper()
	cursor := ""
	for range 50 {
		page, next, err := fetch(t.Context(), from, to, cursor)
		if err != nil {
			t.Fatal(err)
		}
		if all = append(all, page...); next == "" {
			return all
		}
		if next == cursor {
			t.Fatalf("the cursor stays %q", next)
		}
		cursor = next
	}
	t.Fatal("no end")
	return nil
}

func isUpstream(err error) bool { return errors.Is(err, market.ErrUpstream) }

func symbolsOf(xs []exit) string {
	out := []string{}
	for _, x := range xs {
		out = append(out, fmt.Sprintf("%s %s %s target=%v %g x%g", x.VenueSymbol, x.OrderSide, x.PositionSide, x.Target, x.Price, x.Qty))
	}
	slices.Sort(out)
	return strings.Join(out, "\n")
}

// The income can be behind the trades: what was held a read ago and is gone was traded, whatever it says.
func TestAPositionJustClosedIsAskedFor(t *testing.T) {
	e, x := newKeyEnv(t)
	quietLog(t)
	x.answers[pathPositions] = []obj{position("BTCUSDT", "BOTH", "1", "60000", "62000", "50000")}
	id := e.addKey(t, VenueBinance, binanceKey).ID
	e.exec(t, `update live_accounts set history = jsonb_build_object('fills', jsonb_build_object('to', now()), 'funding', jsonb_build_object('to', now())) where id = $1`, id)
	x.set(func() {
		x.answers[pathPositions] = []obj{}
		x.answers[pathTrades] = []obj{{"symbol": "BTCUSDT", "id": 7, "orderId": 1, "side": "SELL", "price": "62000", "qty": "1", "realizedPnl": "2000", "commission": "31", "commissionAsset": "USDT", "marginAsset": "USDT", "time": time.Now().UnixMilli(), "positionSide": "BOTH"}}
	})
	e.due(t)
	e.sweep(t)
	if n := e.stored(t, "select count(*) from live_fills"); n != 1 {
		t.Errorf("%d fills", n)
	}
}
