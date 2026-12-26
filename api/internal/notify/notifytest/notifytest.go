// Package notifytest fakes the outside world of internal/notify: a push
// service that checks each request as a real one does, a browser that decrypts
// what reaches it, and Telegram's Bot API. Their clients carry requests for
// the real hosts to them, and fail the test for any other.
package notifytest

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdh"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

var b64 = base64.RawURLEncoding

// carrier sends requests for hosts to srv, whatever their scheme, and fails t on any other host.
type carrier struct {
	t     testing.TB
	srv   string
	hosts func(string) bool
}

func (c carrier) RoundTrip(r *http.Request) (*http.Response, error) {
	if !c.hosts(r.URL.Host) || r.URL.Scheme != "https" {
		c.t.Errorf("request to %s://%s", r.URL.Scheme, r.URL.Host)
		return nil, errors.New("unexpected host")
	}
	r = r.Clone(r.Context())
	r.Host = r.URL.Host
	r.URL.Scheme, r.URL.Host = "http", c.srv
	return http.DefaultTransport.RoundTrip(r)
}

// Browser is one subscribed browser.
type Browser struct {
	Endpoint string
	key      *ecdh.PrivateKey
	auth     []byte
}

// NewBrowser subscribes a browser at a push service's host.
func NewBrowser(t testing.TB, host string) *Browser {
	t.Helper()
	key, err := ecdh.P256().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	b := &Browser{key: key, auth: make([]byte, 16)}
	rand.Read(b.auth)
	b.Endpoint = "https://" + host + "/wpush/" + rand.Text()
	return b
}

// Keys are what the browser's PushSubscription.toJSON() names p256dh and auth.
func (b *Browser) Keys() (p256dh, auth string) {
	return b64.EncodeToString(b.key.PublicKey().Bytes()), b64.EncodeToString(b.auth)
}

// Open decrypts a message to the browser, as RFC 8291 has it do.
func (b *Browser) Open(body []byte) ([]byte, error) { return Decrypt(b.key, b.auth, body) }

// Decrypt is RFC 8291's receiving side.
func Decrypt(key *ecdh.PrivateKey, auth, body []byte) ([]byte, error) {
	if len(body) < 21 || len(body) < 21+int(body[20]) {
		return nil, errors.New("short message")
	}
	sender, err := ecdh.P256().NewPublicKey(body[21 : 21+int(body[20])])
	if err != nil {
		return nil, err
	}
	shared, err := key.ECDH(sender)
	if err != nil {
		return nil, err
	}
	ikm, err := hkdf.Key(sha256.New, shared, auth, "WebPush: info\x00"+string(key.PublicKey().Bytes())+string(sender.Bytes()), 32)
	if err != nil {
		return nil, err
	}
	return Open8188(ikm, body)
}

// Open8188 decodes RFC 8188's aes128gcm content coding, any number of records.
func Open8188(ikm, body []byte) ([]byte, error) {
	if len(body) < 21 || len(body) < 21+int(body[20]) {
		return nil, errors.New("short message")
	}
	salt, size, rest := body[:16], int(binary.BigEndian.Uint32(body[16:20])), body[21+int(body[20]):]
	if size < 18 {
		return nil, errors.New("record size")
	}
	prk, err := hkdf.Extract(sha256.New, ikm, salt)
	if err != nil {
		return nil, err
	}
	cek, _ := hkdf.Expand(sha256.New, prk, "Content-Encoding: aes128gcm\x00", 16)
	base, _ := hkdf.Expand(sha256.New, prk, "Content-Encoding: nonce\x00", 12)
	block, err := aes.NewCipher(cek)
	if err != nil {
		return nil, err
	}
	aead, _ := cipher.NewGCM(block)
	var out []byte
	for seq := uint64(0); len(rest) > 0; seq++ {
		record := rest[:min(size, len(rest))]
		rest = rest[len(record):]
		nonce := bytes.Clone(base)
		binary.BigEndian.PutUint64(nonce[4:], binary.BigEndian.Uint64(nonce[4:])^seq)
		plain, err := aead.Open(nil, nonce, record, nil)
		if err != nil {
			return nil, err
		}
		plain = bytes.TrimRight(plain, "\x00")
		want := byte(1)
		if len(rest) == 0 {
			want = 2 // the last record
		}
		if len(plain) == 0 || plain[len(plain)-1] != want {
			return nil, errors.New("record delimiter")
		}
		out = append(out, plain[:len(plain)-1]...)
	}
	return out, nil
}

// CheckVAPID verifies an RFC 8292 Authorization header for a push to host at
// now, as a push service does, and returns the key and claims it carries.
func CheckVAPID(header, host string, now time.Time) (publicKey string, claims map[string]any, err error) {
	params, ok := strings.CutPrefix(header, "vapid ")
	if !ok {
		return "", nil, errors.New("not vapid")
	}
	var token string
	for part := range strings.SplitSeq(params, ",") {
		k, v, _ := strings.Cut(strings.TrimSpace(part), "=")
		switch k {
		case "t":
			token = v
		case "k":
			publicKey = v
		}
	}
	raw, err := b64.DecodeString(publicKey)
	if err != nil {
		return "", nil, err
	}
	pub, err := ecdsa.ParseUncompressedPublicKey(elliptic.P256(), raw)
	if err != nil {
		return "", nil, err
	}
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return "", nil, errors.New("not a JWT")
	}
	sig, err := b64.DecodeString(parts[2])
	if err != nil || len(sig) != 64 {
		return "", nil, fmt.Errorf("signature of %d bytes", len(sig))
	}
	sum := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
	if !ecdsa.Verify(pub, sum[:], new(big.Int).SetBytes(sig[:32]), new(big.Int).SetBytes(sig[32:])) {
		return "", nil, errors.New("BadJwtToken")
	}
	var head map[string]string
	h, _ := b64.DecodeString(parts[0])
	c, _ := b64.DecodeString(parts[1])
	if json.Unmarshal(h, &head) != nil || json.Unmarshal(c, &claims) != nil || head["alg"] != "ES256" {
		return "", nil, errors.New("unreadable JWT")
	}
	exp, _ := claims["exp"].(float64)
	if left := time.Unix(int64(exp), 0).Sub(now); claims["aud"] != "https://"+host || left <= 0 || left > 24*time.Hour {
		return "", nil, fmt.Errorf("claims %v", claims)
	}
	return publicKey, claims, nil
}

// Push is one message a fake push service took.
type Push struct {
	Endpoint, Urgency, Key string
	TTL                    int               // seconds
	Payload                map[string]string // decrypted; web/public/sw.js reads it
}

// PushService stands in for every browser's push service.
type PushService struct {
	Client *http.Client

	mu       sync.Mutex
	browsers map[string]*Browser
	status   map[string]int // endpoint → what it answers instead of 201
	after    map[string]int // endpoint → its Retry-After, seconds
	got      []Push
}

// NewPushService serves the browsers given; an endpoint it does not know is a 410.
func NewPushService(t testing.TB, browsers ...*Browser) *PushService {
	s := &PushService{browsers: map[string]*Browser{}, status: map[string]int{}, after: map[string]int{}}
	s.Add(browsers...)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		endpoint := "https://" + r.Host + r.URL.RequestURI()
		s.mu.Lock()
		defer s.mu.Unlock()
		b := s.browsers[endpoint]
		if code := s.status[endpoint]; code != 0 {
			w.Header().Set("Location", "http://169.254.169.254/latest/") // followed only by a client that follows redirects
			if n := s.after[endpoint]; n > 0 {
				w.Header().Set("Retry-After", strconv.Itoa(n))
			}
			w.WriteHeader(code)
			io.WriteString(w, `{"reason":"TestRefusal"}`)
			return
		}
		if b == nil {
			w.WriteHeader(http.StatusGone)
			return
		}
		key, _, err := CheckVAPID(r.Header.Get("Authorization"), r.Host, time.Now())
		if err != nil {
			t.Errorf("push to %s: %v", r.Host, err)
			w.WriteHeader(http.StatusForbidden)
			return
		}
		body, _ := io.ReadAll(r.Body)
		plain, err := b.Open(body)
		p := Push{Endpoint: endpoint, Urgency: r.Header.Get("Urgency"), Key: key}
		p.TTL, _ = strconv.Atoi(r.Header.Get("TTL"))
		if err != nil || json.Unmarshal(plain, &p.Payload) != nil || r.Method != http.MethodPost || r.Header.Get("Content-Encoding") != "aes128gcm" ||
			r.Header.Get("TTL") == "" || len(body) > 4096 {
			t.Errorf("push to %s: %v, %d bytes, %v", r.Host, err, len(body), r.Header)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		s.got = append(s.got, p)
		w.WriteHeader(http.StatusCreated)
	}))
	t.Cleanup(srv.Close)
	s.Client = &http.Client{Transport: carrier{t, strings.TrimPrefix(srv.URL, "http://"), func(h string) bool {
		return h == "fcm.googleapis.com" || h == "updates.push.services.mozilla.com" || h == "web.push.apple.com" || strings.HasSuffix(h, ".notify.windows.com")
	}}, Timeout: 5 * time.Second}
	return s
}

// Add subscribes more browsers.
func (s *PushService) Add(browsers ...*Browser) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, b := range browsers {
		s.browsers[b.Endpoint] = b
	}
}

// Answer makes pushes to b fail with status; 0 takes them again.
func (s *PushService) Answer(b *Browser, status int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.status[b.Endpoint], s.after[b.Endpoint] = status, 0
}

// Busy makes pushes to b fail as too many, with a Retry-After of so many seconds.
func (s *PushService) Busy(b *Browser, seconds int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.status[b.Endpoint], s.after[b.Endpoint] = http.StatusTooManyRequests, seconds
}

// Take is what arrived since the last Take.
func (s *PushService) Take() []Push {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := s.got
	s.got = nil
	return out
}

// Token is the fake Telegram's one valid bot token, of @foretrade_test_bot.
const Token = "1234567890:AAtesttesttesttesttesttesttestwxyz"

// Telegram is a fake Bot API.
type Telegram struct {
	Client *http.Client

	mu      sync.Mutex
	updates []any
	refuse  string // sendMessage's refusal
	code    int    // its status
	after   int    // its retry_after, seconds
	got     []map[string]any
}

func NewTelegram(t testing.TB) *Telegram {
	f := &Telegram{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		answer := func(code int, description string, result any) {
			w.WriteHeader(code)
			json.NewEncoder(w).Encode(map[string]any{"ok": code == 200, "error_code": code, "description": description, "result": result,
				"parameters": map[string]any{"retry_after": f.after}})
		}
		method, ok := strings.CutPrefix(r.URL.Path, "/bot"+Token+"/")
		if !ok {
			answer(401, "Unauthorized", nil)
			return
		}
		var in map[string]any
		json.NewDecoder(r.Body).Decode(&in)
		switch method {
		case "getMe":
			answer(200, "", map[string]any{"id": 1234567890, "is_bot": true, "first_name": "Foretrade", "username": "foretrade_test_bot"})
		case "getUpdates":
			answer(200, "", append([]any{}, f.updates...))
		case "sendMessage":
			if f.refuse != "" {
				answer(f.code, f.refuse, nil)
				return
			}
			f.got = append(f.got, in)
			answer(200, "", map[string]any{"message_id": len(f.got), "chat": map[string]any{"id": json.Number(fmt.Sprint(in["chat_id"])), "type": "private", "first_name": "Sam"}})
		default:
			t.Errorf("telegram method %s", method)
			answer(404, "Not Found", nil)
		}
	}))
	t.Cleanup(srv.Close)
	f.Client = &http.Client{Transport: carrier{t, strings.TrimPrefix(srv.URL, "http://"), func(h string) bool { return h == "api.telegram.org" }}, Timeout: 5 * time.Second}
	return f
}

// Write has a chat send the bot text.
func (f *Telegram) Write(chat int64, name, text string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.updates = append(f.updates, map[string]any{"update_id": len(f.updates) + 1,
		"message": map[string]any{"message_id": len(f.updates) + 1, "text": text, "chat": map[string]any{"id": chat, "type": "private", "first_name": name}}})
}

// Refuse makes sendMessage fail with Telegram's description; "" takes messages again.
func (f *Telegram) Refuse(description string) { f.Fail(http.StatusForbidden, description, 0) }

// Fail makes sendMessage fail with code and, when it is not 0, a retry_after in seconds.
func (f *Telegram) Fail(code int, description string, after int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.code, f.refuse, f.after = code, description, after
}

// Take is the messages sent since the last Take, as sendMessage's parameters.
func (f *Telegram) Take() []map[string]any {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := f.got
	f.got = nil
	return out
}
