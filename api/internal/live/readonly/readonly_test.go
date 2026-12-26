package readonly

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io"
	"net/http"
	"net/url"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/vincenttanjaya/Foretrade/api/internal/market"
)

// wire is a network that answers from a function and remembers what was sent.
type wire struct {
	mu     sync.Mutex
	sent   []*http.Request
	answer func(*http.Request) (int, string)
	header http.Header
	err    error
}

func (w *wire) RoundTrip(r *http.Request) (*http.Response, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.sent = append(w.sent, r)
	if w.err != nil {
		return nil, w.err
	}
	status, body := 200, "{}"
	if w.answer != nil {
		status, body = w.answer(r)
	}
	h := w.header
	if h == nil {
		h = http.Header{}
	}
	return &http.Response{StatusCode: status, Header: h, Body: io.NopCloser(strings.NewReader(body)), Request: r}, nil
}

var key = Key{Key: "the-api-key", Secret: "the-secret-part", Passphrase: "the-passphrase"}

func ok(r *http.Request) (int, string) {
	if r.URL.Host == bitget {
		return 200, `{"code":"00000","msg":"success","requestTime":1700000000000,"data":{}}`
	}
	return 200, "{}"
}

// The published examples: developers.binance.com, "SIGNED (TRADE and
// USER_DATA) Endpoint Examples", for futures and for spot. Bitget publishes how
// to sign and no worked example, so its value is checked in the next test
// against the recipe alone.
func TestBinanceSignature(t *testing.T) {
	for _, c := range []struct{ secret, query, want string }{
		{"2b5eb11e18796d12d88f13dc27dbbd02c2cc51ff7059765ed9821957d82bb4d9",
			"symbol=BTCUSDT&side=BUY&type=LIMIT&quantity=1&price=9000&timeInForce=GTC&recvWindow=5000&timestamp=1591702613943",
			"3c661234138461fcc7a7d8746c6558c9842d4e10870d2ecbedf7777cad694af9"},
		{"NhqPtmdSJYdKjVHjA7PZj4Mge3R5YNiP1e3UZjInClVN65XAbvqqM6A7H5fATj0j",
			"symbol=LTCBTC&side=BUY&type=LIMIT&timeInForce=GTC&quantity=1&price=0.1&recvWindow=5000&timestamp=1499827319559",
			"c8db56825ae71d6d79447849e617115f4a920fa2acdcab2b053c4b2838bd6b71"},
	} {
		if got := fmt.Sprintf("%x", mac(c.secret, c.query)); got != c.want {
			t.Errorf("signed %s, want %s", got, c.want)
		}
	}
	r, err := sign(t.Context(), BinanceTrades, key, url.Values{"symbol": {"BTCUSDT"}, "limit": {"1000"}}, time.UnixMilli(1591702613943))
	if err != nil {
		t.Fatal(err)
	}
	signed, signature, _ := strings.Cut(r.URL.RawQuery, "&signature=")
	if signed != "limit=1000&recvWindow=5000&symbol=BTCUSDT&timestamp=1591702613943" || signature != fmt.Sprintf("%x", mac(key.Secret, signed)) || r.Header.Get("X-MBX-APIKEY") != key.Key {
		t.Errorf("request %s %v", r.URL, r.Header)
	}
}

func TestBitgetSignature(t *testing.T) {
	r, err := sign(t.Context(), BitgetFills, key, url.Values{"productType": {"USDT-FUTURES"}, "limit": {"100"}, "idLessThan": {"a=b"}}, time.UnixMilli(1684814440729))
	if err != nil {
		t.Fatal(err)
	}
	// printf '1684814440729GET/api/v2/mix/order/fills?idLessThan=a=b&limit=100&productType=USDT-FUTURES' | openssl dgst -sha256 -hmac the-secret-part -binary | base64
	const want = "jvlbRY6CEcqWHpGnAYpMl9zoAa496VyZc6TzuH2VQAM="
	if got := r.Header.Get("ACCESS-SIGN"); got != want {
		t.Errorf("signed %s", got)
	}
	if r.URL.RawQuery != "idLessThan=a%3Db&limit=100&productType=USDT-FUTURES" || r.Header.Get("ACCESS-KEY") != key.Key || r.Header.Get("ACCESS-PASSPHRASE") != key.Passphrase || r.Header.Get("ACCESS-TIMESTAMP") != "1684814440729" {
		t.Errorf("request %s %v", r.URL, r.Header)
	}
	r, err = sign(t.Context(), UnifiedAssets, key, nil, time.UnixMilli(1684814440729))
	if err != nil || r.URL.RawQuery != "" {
		t.Errorf("without parameters: %s %v", r.URL, err)
	}
}

// Everything this package can send is a read: these paths and no others.
func TestOnlyReadsCanBeSent(t *testing.T) {
	want := []string{
		"api.binance.com/api/v3/account",
		"api.binance.com/api/v3/time",
		"api.binance.com/sapi/v1/account/apiRestrictions",
		"api.bitget.com/api/v2/mix/account/accounts",
		"api.bitget.com/api/v2/mix/account/bill",
		"api.bitget.com/api/v2/mix/order/fills",
		"api.bitget.com/api/v2/mix/order/orders-plan-pending",
		"api.bitget.com/api/v2/mix/position/all-position",
		"api.bitget.com/api/v2/public/time",
		"api.bitget.com/api/v2/spot/account/info",
		"api.bitget.com/api/v3/account/assets",
		"api.bitget.com/api/v3/account/financial-records",
		"api.bitget.com/api/v3/account/info",
		"api.bitget.com/api/v3/position/current-position",
		"api.bitget.com/api/v3/trade/fills",
		"api.bitget.com/api/v3/trade/unfilled-strategy-orders",
		"fapi.binance.com/fapi/v1/accountConfig",
		"fapi.binance.com/fapi/v1/income",
		"fapi.binance.com/fapi/v1/openAlgoOrders",
		"fapi.binance.com/fapi/v1/openOrders",
		"fapi.binance.com/fapi/v1/symbolConfig",
		"fapi.binance.com/fapi/v1/time",
		"fapi.binance.com/fapi/v1/userTrades",
		"fapi.binance.com/fapi/v3/account",
		"fapi.binance.com/fapi/v3/positionRisk",
	}
	synctest.Test(t, func(t *testing.T) {
		w := &wire{answer: ok}
		c := New(w)
		for _, e := range endpoints {
			var out any
			if _, err := c.Get(t.Context(), e, key, nil, &out); err != nil {
				t.Errorf("%s: %v", e.path, err)
			}
		}
		var got []string
		for _, r := range w.sent {
			if r.Method != "GET" || r.URL.Scheme != "https" || r.Body != nil {
				t.Errorf("sent %s %s", r.Method, r.URL)
			}
			got = append(got, r.URL.Host+r.URL.Path)
		}
		slices.Sort(got)
		if !slices.Equal(got, want) {
			t.Errorf("sent to\n%s", strings.Join(got, "\n"))
		}
		if _, err := c.Get(t.Context(), Endpoint{}, key, nil, new(any)); err == nil || len(w.sent) != len(want) {
			t.Error("an endpoint of nobody's was asked")
		}
	})
}

// The gate stands even if this package is changed to build something else.
func TestGateRefusesEverythingElse(t *testing.T) {
	w := &wire{}
	c := New(w)
	for _, x := range []struct{ method, url, body string }{
		{"POST", "https://fapi.binance.com/fapi/v1/openOrders", ""},
		{"DELETE", "https://fapi.binance.com/fapi/v1/openOrders", ""},
		{"PUT", "https://api.bitget.com/api/v3/account/info", ""},
		{"HEAD", "https://api.bitget.com/api/v3/account/info", ""},
		{"GET", "https://api.bitget.com/api/v3/account/info", "a body"},
		{"GET", "http://fapi.binance.com/fapi/v1/openOrders", ""},
		{"GET", "https://fapi.binance.com/fapi/v1/order", ""},
		{"GET", "https://fapi.binance.com/fapi/v1/openOrders/", ""},
		{"GET", "https://fapi.binance.com:444/fapi/v1/openOrders", ""},
		{"GET", "https://api.binance.com/fapi/v1/openOrders", ""},
		{"GET", "https://api.binance.com/sapi/v1/capital/withdraw/apply", ""},
		{"GET", "https://example.com/fapi/v1/openOrders", ""},
	} {
		var body io.Reader
		if x.body != "" {
			body = strings.NewReader(x.body)
		}
		r, err := http.NewRequest(x.method, x.url, body)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := c.http.Do(r); !errors.Is(err, errNotARead) {
			t.Errorf("%s %s: %v", x.method, x.url, err)
		}
	}
	if len(w.sent) != 0 {
		t.Errorf("%d requests left", len(w.sent))
	}
}

// One exported way to send, and no other method anywhere in the source.
func TestNoOtherMethodInTheSource(t *testing.T) {
	typ := reflect.TypeFor[*Client]()
	if typ.NumMethod() != 1 || typ.Method(0).Name != "Get" {
		t.Errorf("Client has %d methods", typ.NumMethod())
	}
	for _, file := range []string{"readonly.go", "endpoints.go"} {
		f, err := parser.ParseFile(token.NewFileSet(), file, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		ast.Inspect(f, func(n ast.Node) bool {
			switch n := n.(type) {
			case *ast.SelectorExpr:
				if x, ok := n.X.(*ast.Ident); ok && x.Name == "http" && strings.HasPrefix(n.Sel.Name, "Method") && n.Sel.Name != "MethodGet" || slices.Contains([]string{"Post", "PostForm", "Head"}, n.Sel.Name) {
					t.Errorf("%s uses %s", file, n.Sel.Name)
				}
			case *ast.BasicLit:
				if slices.Contains([]string{`"POST"`, `"PUT"`, `"PATCH"`, `"DELETE"`}, n.Value) {
					t.Errorf("%s has %s", file, n.Value)
				}
			}
			return true
		})
	}
}

func TestRedirectIsNotFollowed(t *testing.T) {
	w := &wire{header: http.Header{"Location": {"https://fapi.binance.com/fapi/v1/time"}}, answer: func(*http.Request) (int, string) { return 302, "" }}
	_, err := New(w).Get(t.Context(), BinanceAccount, key, nil, new(any))
	if KindOf(err) != Unreachable || len(w.sent) != 1 {
		t.Errorf("%v after %d requests", err, len(w.sent))
	}
}

func TestNothingOfTheKeyInAnError(t *testing.T) {
	secrets := func(t *testing.T, what, text string) {
		t.Helper()
		for _, s := range []string{key.Key, key.Secret, key.Passphrase, "signature", "ACCESS"} {
			if strings.Contains(text, s) {
				t.Errorf("%s: %s", what, text)
			}
		}
	}
	for name, w := range map[string]*wire{
		"no network": {err: errors.New("dial tcp: no route")},
		"echo": {answer: func(r *http.Request) (int, string) {
			return 400, `{"code":-1100,"msg":"` + r.URL.String() + key.Key + `"}`
		}},
		"html":    {answer: func(r *http.Request) (int, string) { return 502, r.URL.String() }},
		"garbage": {answer: func(r *http.Request) (int, string) { return 200, r.URL.String() }},
	} {
		for _, e := range []Endpoint{BinanceAccount, BitgetRights} {
			_, err := New(w).Get(t.Context(), e, key, url.Values{"symbol": {"X"}}, new(map[string]any))
			if err == nil || !errors.Is(err, market.ErrUpstream) {
				t.Errorf("%s: %v", name, err)
			}
			secrets(t, name, fmt.Sprint(err))
		}
	}
	for _, verb := range []string{"%v", "%+v", "%#v", "%s"} {
		secrets(t, verb, fmt.Sprintf(verb, key))
	}
}

func TestKinds(t *testing.T) {
	for _, c := range []struct {
		e      Endpoint
		status int
		body   string
		want   Kind
	}{
		{BinanceAccount, 451, `{"code":0,"msg":"Service unavailable from a restricted location"}`, Restricted},
		{BinanceAccount, 401, `{"code":-2015,"msg":"Invalid API-key, IP, or permissions for action"}`, BadKey},
		{BinanceAccount, 400, `{"code":-1022,"msg":"Signature for this request is not valid."}`, BadSecret},
		{BinanceAccount, 400, `{"code":-1121,"msg":"Invalid symbol."}`, Invalid},
		{BinanceAccount, 403, `<html>`, Unreachable},
		{BinanceAccount, 503, ``, Unreachable},
		{BinanceAccount, 429, `{"code":-1003}`, Busy},
		{BinanceAccount, 418, ``, Busy},
		{BinanceAccount, 200, `[1]`, Unreachable},
		{BitgetRights, 400, `{"code":"40085","msg":"","data":null}`, Unified},
		{BitgetRights, 400, `{"code":"40012","msg":"","data":null}`, BadPhrase},
		{BitgetRights, 400, `{"code":"40018","msg":"","data":null}`, BadAddress},
		{BitgetRights, 200, `{"code":"40014","msg":"","data":null}`, NoRight},
		{BitgetRights, 400, `{"code":"40037","msg":"","data":null}`, BadKey},
		{BitgetRights, 429, `{"code":"429","msg":""}`, Busy},
		{BitgetRights, 200, `{"msg":"no code"}`, Unreachable},
		{BitgetRights, 200, `{"code":"00000","msg":"no data"}`, Unreachable},
	} {
		_, err := New(&wire{answer: func(*http.Request) (int, string) { return c.status, c.body }}).Get(t.Context(), c.e, key, nil, new(struct{ X int }))
		if KindOf(err) != c.want {
			t.Errorf("%d %s: %v, want %s", c.status, c.body, err, c.want)
		}
	}
}

func TestClockIsSetOnceAndKept(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		for _, x := range []struct {
			e           Endpoint
			late, clock string
		}{
			{BinanceAccount, `{"code":-1021,"msg":"Timestamp for this request is outside of the recvWindow."}`, `{"serverTime":%d}`},
			{BitgetRights, `{"code":"40008","msg":"Request timestamp expired"}`, `{"code":"00000","requestTime":%d,"data":{"serverTime":"%[1]d"}}`},
		} {
			ahead := 90 * time.Second
			w := &wire{}
			w.answer = func(r *http.Request) (int, string) {
				its := time.Now().Add(ahead)
				if strings.HasSuffix(r.URL.Path, "/time") {
					if r.URL.RawQuery != "" || r.Header.Get("X-MBX-APIKEY") != "" || r.Header.Get("ACCESS-KEY") != "" {
						t.Error("the time was asked with the key")
					}
					return 200, fmt.Sprintf(x.clock, its.UnixMilli())
				}
				sent := r.URL.Query().Get("timestamp") + r.Header.Get("ACCESS-TIMESTAMP")
				var ms int64
				fmt.Sscan(sent, &ms)
				if d := its.Sub(time.UnixMilli(ms)).Abs(); d > 5*time.Second {
					return 400, x.late
				}
				return ok(r)
			}
			c := New(w)
			for range 2 {
				if _, err := c.Get(t.Context(), x.e, key, nil, new(any)); err != nil {
					t.Fatal(err)
				}
			}
			if len(w.sent) != 4 { // refused, the time, again; then right at once
				t.Errorf("%d requests", len(w.sent))
			}
			// A clock that no time helps is a failure, not a loop.
			ahead = 0
			w.sent, w.answer = nil, func(r *http.Request) (int, string) {
				if strings.HasSuffix(r.URL.Path, "/time") {
					return 200, fmt.Sprintf(x.clock, time.Now().UnixMilli())
				}
				return 400, x.late
			}
			if _, err := c.Get(t.Context(), x.e, key, nil, new(any)); KindOf(err) != Unreachable || len(w.sent) != 3 {
				t.Errorf("%v after %d requests", err, len(w.sent))
			}
		}
	})
}

func TestLimits(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := &wire{answer: ok}
		c := New(w)
		time.Sleep(time.Until(time.Now().Truncate(time.Minute).Add(time.Minute)))
		get := func(e Endpoint, q url.Values) error {
			_, err := c.Get(t.Context(), e, key, q, new(any))
			return err
		}
		n := 0
		for get(BinanceIncome, nil) == nil { // the past stops early
			n++
		}
		if n != 11 {
			t.Errorf("%d reads of the past in a minute", n)
		}
		n = 0
		for get(BinanceOrders, nil) == nil {
			n++
		}
		if n != 6 || get(BinanceOrders, url.Values{"symbol": {"BTCUSDT"}}) != nil {
			t.Errorf("%d reads of all orders", n)
		}
		time.Sleep(time.Minute)
		if err := get(BinanceIncome, nil); err != nil {
			t.Errorf("a minute later: %v", err)
		}
		// Bitget is asked 8 times a second at most.
		start := time.Now()
		for range 9 {
			if err := get(BitgetPositions, nil); err != nil {
				t.Fatal(err)
			}
		}
		if d := time.Since(start); d != time.Second {
			t.Errorf("9 requests in %v", d)
		}
		ctx, cancel := context.WithTimeout(t.Context(), time.Millisecond)
		defer cancel()
		if _, err := c.Get(ctx, BitgetPositions, key, nil, new(any)); !errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("waited past the deadline: %v", err)
		}
		// Told to stop, it stops for that host alone.
		w.header = http.Header{"Retry-After": {"120"}}
		w.answer = func(*http.Request) (int, string) { return 429, "" }
		get(BinanceAccount, nil)
		w.answer = ok
		sent := len(w.sent)
		time.Sleep(119 * time.Second)
		if err := get(BinanceAccount, nil); KindOf(err) != Busy || len(w.sent) != sent {
			t.Errorf("asked while told to wait: %v", err)
		}
		if err := get(BinanceRights, nil); err != nil {
			t.Error(err)
		}
		time.Sleep(time.Second)
		if err := get(BinanceAccount, nil); err != nil {
			t.Error(err)
		}
	})
}

func TestAnswerIsTheExchangesOwnTime(t *testing.T) {
	var out struct{ X int }
	at, err := New(&wire{answer: func(*http.Request) (int, string) {
		return 200, `{"code":"00000","requestTime":1700000000000,"data":{"x":3}}`
	}}).Get(t.Context(), BitgetRights, key, nil, &out)
	if err != nil || out.X != 3 || !at.Equal(time.UnixMilli(1700000000000)) {
		t.Errorf("%v %v %v", out, at, err)
	}
	b, err := json.Marshal(at)
	if err != nil || !strings.HasSuffix(string(b), `Z"`) {
		t.Errorf("%s", b)
	}
}
