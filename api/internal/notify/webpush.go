package notify

import (
	"bytes"
	"cmp"
	"context"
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
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// Web Push from the standard library: a message is encrypted to one browser's
// keys (RFC 8291, over RFC 8188's aes128gcm coding) and handed to that
// browser's push service with a VAPID token (RFC 8292) proving it comes from
// the server the browser subscribed to.

// pushHosts are the push services of Chrome, Edge on Android and Samsung
// (Google), Firefox (Mozilla) and Safari (Apple); Edge on Windows uses a
// numbered host under pushSuffix. A subscription's endpoint comes from the
// client, so nothing else is ever contacted.
var pushHosts = map[string]bool{"fcm.googleapis.com": true, "updates.push.services.mozilla.com": true, "web.push.apple.com": true}

const pushSuffix = ".notify.windows.com"

// PushSubscription is one browser's address at its push service and the keys messages to it are encrypted with.
type PushSubscription struct {
	Endpoint string // never log: whoever has it can reach the device
	P256DH   []byte // the browser's public key, an uncompressed P-256 point
	Auth     []byte // 16 bytes it shares with this server
}

// ParsePushSubscription checks what a browser's PushSubscription.toJSON() gave.
func ParsePushSubscription(endpoint, p256dh, auth string) (PushSubscription, error) {
	s := PushSubscription{Endpoint: endpoint}
	u, err := url.Parse(endpoint)
	if err != nil || len(endpoint) > 2048 || u.Scheme != "https" || u.User != nil || u.Fragment != "" || len(u.Path) < 2 ||
		!(pushHosts[u.Host] || strings.HasSuffix(u.Host, pushSuffix) && len(u.Host) > len(pushSuffix)) {
		return s, errors.New("not the address of a browser's push service")
	}
	if s.P256DH, err = b64(p256dh); err == nil {
		_, err = ecdh.P256().NewPublicKey(s.P256DH) // on the curve
	}
	if err != nil {
		return s, errors.New("the subscription's p256dh key is not valid")
	}
	if s.Auth, err = b64(auth); err != nil || len(s.Auth) != 16 {
		return s, errors.New("the subscription's auth secret is not valid")
	}
	return s, nil
}

func b64(s string) ([]byte, error) {
	return base64.RawURLEncoding.DecodeString(strings.TrimRight(s, "="))
}

// PushKey is the server's VAPID key pair (P-256).
type PushKey struct{ private *ecdsa.PrivateKey }

func NewPushKey() (PushKey, error) {
	k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	return PushKey{k}, err
}

// ParsePushKey reads Bytes' 32-byte scalar.
func ParsePushKey(raw []byte) (PushKey, error) {
	k, err := ecdsa.ParseRawPrivateKey(elliptic.P256(), raw)
	return PushKey{k}, err
}

// Bytes is the private scalar: seal it before storing.
func (k PushKey) Bytes() ([]byte, error) { return k.private.Bytes() }

// Public is the key browsers subscribe with (applicationServerKey), base64url.
func (k PushKey) Public() string {
	pub, _ := k.private.PublicKey.Bytes() // a key on P-256 always encodes
	return base64.RawURLEncoding.EncodeToString(pub)
}

// vapid is the Authorization header of a push to endpoint: an ES256 JWT for
// the push service's origin, good for 12 hours (24 at most, RFC 8292).
func (k PushKey) vapid(endpoint, contact string, now time.Time) (string, error) {
	u, err := url.Parse(endpoint)
	if err != nil {
		return "", errors.New("unreadable endpoint")
	}
	enc := base64.RawURLEncoding.EncodeToString
	claims, _ := json.Marshal(map[string]any{"aud": u.Scheme + "://" + u.Host, "exp": now.Add(12 * time.Hour).Unix(), "sub": contact})
	token := enc([]byte(`{"typ":"JWT","alg":"ES256"}`)) + "." + enc(claims)
	sum := sha256.Sum256([]byte(token))
	r, s, err := ecdsa.Sign(rand.Reader, k.private, sum[:])
	if err != nil {
		return "", err
	}
	sig := make([]byte, 64) // JWS wants r‖s, not ASN.1
	r.FillBytes(sig[:32])
	s.FillBytes(sig[32:])
	return "vapid t=" + token + "." + enc(sig) + ", k=" + k.Public(), nil
}

const (
	pushRecord = 4096                              // the record size, and the most a push service must take
	pushMax    = pushRecord - 16 - 4 - 1 - 65 - 17 // less the header, the padding byte and the tag
)

// encryptPush is RFC 8291: plain for sub's browser, from the one-time key as and salt.
func encryptPush(sub PushSubscription, as *ecdh.PrivateKey, salt, plain []byte) ([]byte, error) {
	if len(plain) > pushMax {
		return nil, fmt.Errorf("a push message is at most %d bytes, got %d", pushMax, len(plain))
	}
	ua, err := ecdh.P256().NewPublicKey(sub.P256DH)
	if err != nil {
		return nil, err
	}
	shared, err := as.ECDH(ua)
	if err != nil {
		return nil, err
	}
	public := as.PublicKey().Bytes()
	ikm, err := hkdf.Key(sha256.New, shared, sub.Auth, "WebPush: info\x00"+string(sub.P256DH)+string(public), 32)
	if err != nil {
		return nil, err
	}
	return seal8188(ikm, salt, public, pushRecord, plain)
}

// seal8188 is RFC 8188's aes128gcm coding of plain as one record.
func seal8188(ikm, salt, keyID []byte, recordSize uint32, plain []byte) ([]byte, error) {
	aead, nonce, err := keys8188(ikm, salt)
	if err != nil {
		return nil, err
	}
	out := append([]byte{}, salt...)
	out = binary.BigEndian.AppendUint32(out, recordSize)
	out = append(append(out, byte(len(keyID))), keyID...)
	return aead.Seal(out, nonce, append(bytes.Clone(plain), 2), nil), nil // 2 marks the last record
}

// keys8188 derives a message's content key and its first record's nonce.
func keys8188(ikm, salt []byte) (cipher.AEAD, []byte, error) {
	prk, err := hkdf.Extract(sha256.New, ikm, salt)
	if err != nil {
		return nil, nil, err
	}
	key, err := hkdf.Expand(sha256.New, prk, "Content-Encoding: aes128gcm\x00", 16)
	if err != nil {
		return nil, nil, err
	}
	nonce, err := hkdf.Expand(sha256.New, prk, "Content-Encoding: nonce\x00", 12)
	if err != nil {
		return nil, nil, err
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, nil, err
	}
	aead, err := cipher.NewGCM(block)
	return aead, nonce, err
}

// ErrPushGone is a subscription the push service has dropped (404 or 410): the user turned it off, or uninstalled.
var ErrPushGone = errors.New("This browser no longer takes notifications.")

// WebPush sends to browsers. Client nil uses a 10 s client; Now nil uses time.Now.
type WebPush struct {
	Client *http.Client
	Now    func() time.Time
}

// pushTTL is how long the push service keeps a message for a phone that is off, when the message does not say.
const pushTTL = 24 * time.Hour

// Send encrypts m for sub and hands it to its push service. contact is where
// the service's operator can reach this server's, a mailto: or https: URL.
func (p *WebPush) Send(ctx context.Context, key PushKey, contact string, sub PushSubscription, m Message) error {
	sub, err := ParsePushSubscription(sub.Endpoint, base64.RawURLEncoding.EncodeToString(sub.P256DH), base64.RawURLEncoding.EncodeToString(sub.Auth))
	if err != nil {
		return err
	}
	now := time.Now
	if p.Now != nil {
		now = p.Now
	}
	var plain bytes.Buffer
	enc := json.NewEncoder(&plain)
	enc.SetEscapeHTML(false) // three bytes in six is room lost
	// Read by web/public/sw.js. "sent" and "at" (Unix milliseconds) let a phone that was off say how old the news is.
	fields := map[string]string{"title": clipText(m.Title, 160), "body": clipText(m.Body, 700), "url": m.Path, "tag": m.Tag, "urgency": m.Urgency,
		"sent": strconv.FormatInt(now().UnixMilli(), 10)}
	if !m.At.IsZero() {
		fields["at"] = strconv.FormatInt(m.At.UnixMilli(), 10)
	}
	if err := enc.Encode(fields); err != nil {
		return err
	}
	as, err := ecdh.P256().GenerateKey(rand.Reader)
	if err != nil {
		return err
	}
	salt := make([]byte, 16)
	rand.Read(salt)
	body, err := encryptPush(sub, as, salt, plain.Bytes())
	if err != nil {
		return err
	}
	auth, err := key.vapid(sub.Endpoint, contact, now())
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, sub.Endpoint, bytes.NewReader(body))
	if err != nil {
		return errors.New("push: unreadable endpoint")
	}
	req.Header.Set("Authorization", auth)
	req.Header.Set("Content-Type", "application/octet-stream")
	req.Header.Set("Content-Encoding", "aes128gcm")
	req.Header.Set("TTL", strconv.Itoa(int(cmp.Or(m.Keep, pushTTL).Seconds())))
	req.Header.Set("Urgency", map[string]string{"low": "low", "urgent": "high"}[m.Urgency])
	if req.Header.Get("Urgency") == "" {
		req.Header.Set("Urgency", "normal")
	}
	resp, err := pinned(p.Client).Do(req)
	if err != nil {
		err = withoutURL(err)
		return &linkError{req.URL.Host + ": " + err.Error(), err}
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<10))
	switch {
	case resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusGone:
		return ErrPushGone
	case resp.StatusCode < 200 || resp.StatusCode > 299:
		// The service's own words help the operator ("BadJwtToken"); they never quote the endpoint.
		return &StatusError{Service: req.URL.Host, Code: resp.StatusCode, After: retryAfter(resp.Header, now()),
			Detail: clipText(strings.Join(strings.Fields(strings.ToValidUTF8(string(raw), "")), " "), 160)}
	}
	return nil
}

// pinned is c (nil: a 10 s client) following no redirect, so a request stays with the host it was checked for.
func pinned(c *http.Client) *http.Client {
	out := http.Client{Timeout: 10 * time.Second}
	if c != nil {
		out = *c
	}
	out.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return &out
}

// withoutURL is a client error without the address it failed on: a webhook,
// an endpoint and a bot's URL each hold the secret that lets anyone post there.
func withoutURL(err error) error {
	var u *url.Error
	if errors.As(err, &u) {
		return u.Err
	}
	return err
}

func clipText(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n-1]) + "…"
	}
	return s
}
