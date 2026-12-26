// Package readonly asks Binance and Bitget about an account with the user's
// own API key. It is the only code in Foretrade that signs a request to an
// exchange, and it can only read: there is no function for any method but GET,
// the hosts are constants, and the paths are the ones endpoints.go lists. The
// transport checks all three again on every request that leaves.
//
// A key never appears in an error, a log line or an address: a Binance request
// carries its signature in the address, so the errors of net/http, which quote
// it, are taken apart first.
//
// Written from the exchanges' documentation and their official SDKs
// (binance-sdk-derivatives-trading-usds-futures 19.1.0, binance-sdk-wallet
// 14.2.0, github.com/BitgetLimited/v3-bitget-api-sdk), not seen live: neither
// exchange could be reached from where this was made.
package readonly

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/vincenttanjaya/Foretrade/api/internal/market"
)

const (
	timeout   = 8 * time.Second
	maxAnswer = 8 << 20
	// recvWindow is how old a request may be when Binance gets it, in ms (its default).
	recvWindow = "5000"
)

// Key is what the user made at the exchange. Printing one prints nothing of it.
type Key struct {
	Key, Secret string
	Passphrase  string // Bitget
}

func (Key) String() string       { return "[key]" }
func (Key) GoString() string     { return "[key]" }
func (Key) LogValue() slog.Value { return slog.StringValue("[key]") }

// Kind says why there is no answer.
type Kind string

const (
	Unreachable Kind = "unreachable" // no usable answer
	Restricted  Kind = "restricted"  // it does not serve this server's location
	Busy        Kind = "busy"        // not asked: the request limit is spent, or the exchange said to wait
	BadKey      Kind = "key"         // no such key; Binance says the same of a blocked address or a missing right
	BadSecret   Kind = "secret"
	BadPhrase   Kind = "passphrase"
	BadAddress  Kind = "address" // the key is bound to other IP addresses
	NoRight     Kind = "right"   // the key may not read this
	Unified     Kind = "unified" // Bitget: the account is a unified one, which has other paths
	Invalid     Kind = "invalid" // it did not like the request itself
)

// Error is a request that got no answer to use. Its text names the path and
// the exchange's code, never what was sent.
type Error struct {
	Kind Kind
	Host string
	Path string
	Code string // the exchange's own, or the HTTP status
	err  error
}

func (e *Error) Error() string {
	s := fmt.Sprintf("%s%s: %s", e.Host, e.Path, e.Kind)
	if e.Code != "" {
		s += " (" + e.Code + ")"
	}
	if e.err != nil {
		s += ": " + e.err.Error()
	}
	return s
}

func (e *Error) Unwrap() []error {
	if e.err != nil {
		return []error{market.ErrUpstream, e.err}
	}
	return []error{market.ErrUpstream}
}

// KindOf is why err happened, "" when it is no Error.
func KindOf(err error) Kind {
	if e := (*Error)(nil); errors.As(err, &e) {
		return e.Kind
	}
	return ""
}

// Client sends the requests, for every account of this server: the limits are
// counted by its address.
type Client struct {
	http  *http.Client
	now   func() time.Time
	hosts map[string]*host
}

// host is what is known about one exchange's address.
type host struct {
	mu      sync.Mutex
	limit   int           // weight a minute that is ours
	reserve int           // of it, what reads of the past leave to reads of now
	every   time.Duration // between two requests
	minute  int64
	used    int
	next    time.Time     // when the next request may leave
	offset  time.Duration // its clock minus ours
	until   time.Time     // no request before this
	why     Kind
}

// New sends through rt, nil for the ordinary way. The hosts are fixed either way.
func New(rt http.RoundTripper) *Client {
	if rt == nil {
		rt = http.DefaultTransport
	}
	return &Client{
		http: &http.Client{Transport: gate{rt}, Timeout: timeout,
			// A redirect would carry a signed request somewhere else.
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }},
		now: time.Now,
		hosts: map[string]*host{
			// Binance counts 2,400 a minute by address; Foretrade's public prices take up to half (market.futuresWeight).
			binanceFutures: {limit: 600, reserve: 250},
			binanceWallet:  {limit: 300}, // of 6,000: ten keys tried in a minute, and the hourly checks
			// Bitget counts 10 requests a second by account on the older paths, 20 on the newer ones, and 6,000 a minute by address.
			bitget: {limit: 1200, reserve: 300, every: 125 * time.Millisecond},
		},
	}
}

// Default is shared by everything in this process.
var Default = New(nil)

// gate is the last check before the network: a request that is not one of the
// listed reads does not leave, whoever built it.
type gate struct{ next http.RoundTripper }

var errNotARead = errors.New("readonly: refused, not a listed read")

func (g gate) RoundTrip(r *http.Request) (*http.Response, error) {
	listed := slices.ContainsFunc(endpoints, func(e Endpoint) bool { return e.host == r.URL.Host && e.path == r.URL.Path })
	if r.Method != http.MethodGet || r.URL.Scheme != "https" || r.Body != nil && r.Body != http.NoBody || r.Host != "" && r.Host != r.URL.Host || !listed {
		return nil, errNotARead
	}
	return g.next.RoundTrip(r)
}

// Get asks e with k's signature and reads the answer into out. at is the
// exchange's clock.
func (c *Client) Get(ctx context.Context, e Endpoint, k Key, q url.Values, out any) (at time.Time, err error) {
	h := c.hosts[e.host]
	if h == nil {
		return at, errNotARead
	}
	at, err = c.ask(ctx, h, e, k, q, out)
	if !errors.Is(err, errClock) {
		return at, err
	}
	// Its clock and ours differ by more than a request may be old: ask for its time, once, and sign by that.
	if err := c.synchronize(ctx, h, e.host); err != nil {
		return at, err
	}
	at, err = c.ask(ctx, h, e, k, q, out)
	return at, err
}

var errClock = errors.New("the clocks differ")

func (c *Client) synchronize(ctx context.Context, h *host, name string) error {
	e := clocks[name]
	before := c.now()
	var its int64
	var err error
	if name == bitget {
		var d struct{ ServerTime string }
		if _, err = c.ask(ctx, h, e, Key{}, nil, &d); err == nil {
			its, err = strconv.ParseInt(d.ServerTime, 10, 64)
		}
	} else {
		var d struct{ ServerTime int64 }
		_, err = c.ask(ctx, h, e, Key{}, nil, &d)
		its = d.ServerTime
	}
	if KindOf(err) != "" || errors.Is(err, context.Canceled) {
		return err
	}
	if err != nil || its <= 0 {
		return &Error{Kind: Unreachable, Host: e.host, Path: e.path, err: errors.New("it did not tell the time")}
	}
	after := c.now()
	h.mu.Lock()
	h.offset = time.UnixMilli(its).Sub(before.Add(after.Sub(before) / 2))
	h.mu.Unlock()
	return nil
}

// admit waits for h's turn and takes weight from this minute's share.
func (c *Client) admit(ctx context.Context, h *host, e Endpoint, weight int) (now time.Time, err error) {
	h.mu.Lock()
	now = c.now()
	if now.Before(h.until) {
		defer h.mu.Unlock()
		return now, &Error{Kind: h.why, Host: e.host, Path: e.path, err: errors.New("asked to wait")}
	}
	if m := now.Unix() / 60; m != h.minute {
		h.minute, h.used = m, 0
	}
	most := h.limit
	if e.past {
		most -= h.reserve
	}
	if h.used+weight > most {
		defer h.mu.Unlock()
		return now, &Error{Kind: Busy, Host: e.host, Path: e.path, err: errors.New("this minute's share is spent")}
	}
	h.used += weight
	wait := h.next.Sub(now)
	h.next = now.Add(max(wait, 0) + h.every)
	offset := h.offset
	h.mu.Unlock()
	if wait > 0 {
		t := time.NewTimer(wait)
		defer t.Stop()
		select {
		case <-ctx.Done():
			return now, ctx.Err()
		case <-t.C:
		}
	}
	return c.now().Add(offset), nil
}

// pause stops every request to h for d.
func (c *Client) pause(h *host, why Kind, d time.Duration) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.until, h.why = c.now().Add(d), why
}

func (c *Client) ask(ctx context.Context, h *host, e Endpoint, k Key, q url.Values, out any) (at time.Time, err error) {
	weight := e.weight
	if e.whole > 0 && q.Get("symbol") == "" {
		weight = e.whole
	}
	at, err = c.admit(ctx, h, e, weight)
	if err != nil {
		return at, err
	}
	fail := func(kind Kind, code string, cause error) error {
		return &Error{Kind: kind, Host: e.host, Path: e.path, Code: code, err: cause}
	}
	req, err := sign(ctx, e, k, q, at)
	if err != nil {
		return at, fail(Invalid, "", nil) // its text would quote the address
	}
	resp, err := c.http.Do(req)
	if err != nil {
		if ctx.Err() != nil && errors.Is(ctx.Err(), context.Canceled) {
			return at, ctx.Err()
		}
		if u := (*url.Error)(nil); errors.As(err, &u) {
			err = u.Err // u quotes the address, and the signature in it
		}
		return at, fail(Unreachable, "", err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxAnswer+1))
	if err != nil || len(body) > maxAnswer {
		return at, fail(Unreachable, strconv.Itoa(resp.StatusCode), errors.New("the answer broke off"))
	}
	data, code := body, ""
	if e.host == bitget {
		var envelope struct {
			Code        string
			RequestTime int64
			Data        json.RawMessage
		}
		if json.Unmarshal(body, &envelope) == nil {
			code, data = envelope.Code, envelope.Data
			if envelope.RequestTime > 0 {
				at = time.UnixMilli(envelope.RequestTime)
			}
		}
		if code == "00000" && resp.StatusCode == http.StatusOK {
			code = ""
		} else if code == "" {
			code = strconv.Itoa(resp.StatusCode)
		}
	} else if resp.StatusCode != http.StatusOK {
		var refusal struct{ Code int }
		if code = strconv.Itoa(resp.StatusCode); json.Unmarshal(body, &refusal) == nil && refusal.Code != 0 {
			code = strconv.Itoa(refusal.Code)
		}
	}
	if code == "" {
		if err := json.Unmarshal(data, out); err != nil || len(bytes.TrimSpace(data)) == 0 {
			return at, fail(Unreachable, "", errors.New("the answer has another form than documented"))
		}
		return at.UTC(), nil
	}
	kind, known := codes[code]
	switch status := resp.StatusCode; {
	case status == http.StatusUnavailableForLegalReasons || kind == Restricted:
		kind = Restricted
		c.pause(h, kind, 15*time.Minute)
	case status == http.StatusTooManyRequests || status == http.StatusTeapot || kind == Busy:
		kind = Busy
		wait := 10 * time.Second
		if e.host != bitget {
			wait = time.Minute
		}
		if status == http.StatusTeapot { // banned for not heeding a 429
			wait = 10 * time.Minute
		}
		if s, e := strconv.Atoi(resp.Header.Get("Retry-After")); e == nil && s > 0 {
			wait = max(wait, min(time.Duration(s)*time.Second, 72*time.Hour))
		}
		c.pause(h, kind, wait)
	case known:
	case status >= 400 && status < 500 && status != http.StatusForbidden && code != strconv.Itoa(status):
		kind = Invalid
	default: // a firewall, a gateway, a redirect, or a code nobody documented
		kind = Unreachable
	}
	if kind == clock {
		return at, fail(Unreachable, code, errClock)
	}
	return at, fail(kind, code, nil)
}

// sign builds the request. A public endpoint gets no key.
//
// Binance: the hex HMAC-SHA256 of the query, as a parameter beside it. Bitget:
// the base64 HMAC-SHA256 of time, method, path and query, as a header; its SDK
// signs the parameters sorted and as they are, not percent-encoded.
func sign(ctx context.Context, e Endpoint, k Key, q url.Values, now time.Time) (*http.Request, error) {
	at := strconv.FormatInt(now.UnixMilli(), 10)
	query := q.Encode()
	if e.host != bitget && !e.public {
		signed := url.Values{"timestamp": {at}, "recvWindow": {recvWindow}}
		for name, v := range q {
			signed[name] = v
		}
		query = signed.Encode()
		query += "&signature=" + hex.EncodeToString(mac(k.Secret, query))
	}
	address := "https://" + e.host + e.path
	if query != "" {
		address += "?" + query
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil || e.public {
		return req, err
	}
	if e.host != bitget {
		req.Header.Set("X-MBX-APIKEY", k.Key)
		return req, nil
	}
	plain := ""
	names := make([]string, 0, len(q))
	for name := range q {
		names = append(names, name)
	}
	slices.Sort(names)
	for i, name := range names {
		names[i] = name + "=" + q.Get(name)
	}
	if len(names) > 0 {
		plain = "?" + strings.Join(names, "&")
	}
	for name, v := range map[string]string{
		"ACCESS-KEY": k.Key, "ACCESS-PASSPHRASE": k.Passphrase, "ACCESS-TIMESTAMP": at,
		"ACCESS-SIGN":  base64.StdEncoding.EncodeToString(mac(k.Secret, at+http.MethodGet+e.path+plain)),
		"Content-Type": "application/json", "locale": "en-US",
	} {
		req.Header.Set(name, v)
	}
	return req, nil
}

func mac(secret, text string) []byte {
	h := hmac.New(sha256.New, []byte(secret))
	h.Write([]byte(text))
	return h.Sum(nil)
}
