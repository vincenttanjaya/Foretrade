package notify

import (
	"bytes"
	"context"
	"crypto/ecdh"
	"encoding/base64"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/vincenttanjaya/Foretrade/api/internal/notify/notifytest"
)

func unb64(t *testing.T, s string) []byte {
	t.Helper()
	b, err := base64.RawURLEncoding.DecodeString(s)
	if err != nil {
		t.Fatalf("%q: %v", s, err)
	}
	return b
}

// RFC 8291 section 5: the example message, byte for byte, and read back by the receiver.
func TestRFC8291(t *testing.T) {
	const want = "DGv6ra1nlYgDCS1FRnbzlwAAEABBBP4z9KsN6nGRTbVYI_c7VJSPQTBtkgcy27mlmlMoZIIgDll6e3vCYLocInmYWAmS6TlzAC8wEqKK6PBru3jl7A_yl95bQpu6cVPTpK4Mqgkf1CXztLVBSt2Ks3oZwbuwXPXLWyouBWLVWGNWQexSgSxsj_Qulcy4a-fN"
	as, err := ecdh.P256().NewPrivateKey(unb64(t, "yfWPiYE-n46HLnH0KqZOF1fJJU3MYrct3AELtAQ-oRw"))
	if err != nil {
		t.Fatal(err)
	}
	sub, err := ParsePushSubscription("https://web.push.apple.com/JzLQ3raZJfFBR0aqvOMsLrt54w4rJUsV",
		"BCVxsr7N_eNgVRqvHtD0zTZsEc6-VV-JvLexhqUzORcxaOzi6-AYWXvTBHm4bjyPjs7Vd8pZGH6SRpkNtoIAiw4", "BTBZMqHH6r4Tts7J_aSIgg")
	if err != nil {
		t.Fatal(err)
	}
	got, err := encryptPush(sub, as, unb64(t, "DGv6ra1nlYgDCS1FRnbzlw"), []byte("When I grow up, I want to be a watermelon"))
	if err != nil || base64.RawURLEncoding.EncodeToString(got) != want {
		t.Fatalf("got  %s\nwant %s (%v)", base64.RawURLEncoding.EncodeToString(got), want, err)
	}
	ua, err := ecdh.P256().NewPrivateKey(unb64(t, "q1dXpw3UpT5VOmu_cf_v6ih07Aems3njxI-JWgLcM94"))
	if err != nil {
		t.Fatal(err)
	}
	if plain, err := notifytest.Decrypt(ua, sub.Auth, got); err != nil || string(plain) != "When I grow up, I want to be a watermelon" {
		t.Fatalf("read back %q %v", plain, err)
	}
}

// RFC 8188 sections 3.1 (one record, written here) and 3.2 (two padded
// records under a named key: only the receiver, which the fakes rely on, meets those).
func TestRFC8188(t *testing.T) {
	const one = "I1BsxtFttlv3u_Oo94xnmwAAEAAA-NAVub2qFgBEuQKRapoZu-IxkIva3MEB1PD-ly8Thjg"
	ikm := unb64(t, "yqdlZ-tYemfogSmv7Ws5PQ")
	got, err := seal8188(ikm, unb64(t, "I1BsxtFttlv3u_Oo94xnmw"), nil, 4096, []byte("I am the walrus"))
	if err != nil || base64.RawURLEncoding.EncodeToString(got) != one {
		t.Fatalf("3.1: %s %v", base64.RawURLEncoding.EncodeToString(got), err)
	}
	for body, key := range map[string]string{one: "yqdlZ-tYemfogSmv7Ws5PQ",
		"uNCkWiNYzKTnBN9ji3-qWAAAABkCYTHOG8chz_gnvgOqdGYovxyjuqRyJFjEDyoF1Fvkj6hQPdPHI51OEUKEpgz3SsLWIqS_uA": "BO3ZVPxUlnLORbVGMpbT1Q"} {
		if plain, err := notifytest.Open8188(unb64(t, key), unb64(t, body)); err != nil || string(plain) != "I am the walrus" {
			t.Errorf("%s…: %q %v", body[:12], plain, err)
		}
	}
}

// RFC 8292 section 2.4's token passes the check a push service makes, and so does this server's own.
func TestRFC8292(t *testing.T) {
	const example = "vapid t=eyJ0eXAiOiJKV1QiLCJhbGciOiJFUzI1NiJ9.eyJhdWQiOiJodHRwczovL3B1c2guZXhhbXBsZS5uZXQiLCJleHAiOjE0NTM1MjM3NjgsInN1YiI6Im1haWx0bzpwdXNoQGV4YW1wbGUuY29tIn0.i3CYb7t4xfxCDquptFOepC9GAu_HLGkMlMuCGSK2rpiUfnK9ojFwDXb1JrErtmysazNjjvW2L9OkSSHzvoD1oA, " +
		"k=BA1Hxzyi1RUM1b5wjxsn7nGxAszw2u61m164i3MrAIxHF6YK5h4SDYic-dRuU_RCPCfA5aq9ojSwk5Y2EmClBPs"
	if _, claims, err := notifytest.CheckVAPID(example, "push.example.net", time.Unix(1453523768-3600, 0)); err != nil || claims["sub"] != "mailto:push@example.com" {
		t.Fatalf("the RFC's token: %v %v", claims, err)
	}
	if _, _, err := notifytest.CheckVAPID(strings.Replace(example, "i3CY", "i3CZ", 1), "push.example.net", time.Unix(1453523768-3600, 0)); err == nil {
		t.Fatal("a forged signature passed")
	}
	key, err := NewPushKey()
	if err != nil {
		t.Fatal(err)
	}
	now := time.Unix(1_800_000_000, 0)
	for range 40 { // r and s keep their leading zeros
		header, err := key.vapid("https://fcm.googleapis.com/fcm/send/abc", "https://trade.example.com", now)
		if err != nil {
			t.Fatal(err)
		}
		if k, claims, err := notifytest.CheckVAPID(header, "fcm.googleapis.com", now); err != nil || k != key.Public() || claims["sub"] != "https://trade.example.com" {
			t.Fatalf("own token: %v %v", claims, err)
		}
	}
	raw, err := key.Bytes()
	if err != nil || len(raw) != 32 {
		t.Fatalf("scalar %d %v", len(raw), err)
	}
	if again, err := ParsePushKey(raw); err != nil || again.Public() != key.Public() || len(unb64(t, key.Public())) != 65 {
		t.Fatalf("stored and read: %v", err)
	}
}

// Only the real push services are ever contacted, over https on the default port, and only with keys that work.
func TestParsePushSubscription(t *testing.T) {
	p, a := notifytest.NewBrowser(t, "web.push.apple.com").Keys()
	for endpoint, ok := range map[string]bool{
		"https://fcm.googleapis.com/fcm/send/abc:APA91b":          true,
		"https://updates.push.services.mozilla.com/wpush/v2/gAA":  true,
		"https://web.push.apple.com/QGuQ":                         true,
		"https://wns2-par02p.notify.windows.com/w/?token=BQYAAA":  true,
		"http://fcm.googleapis.com/fcm/send/abc":                  false,
		"https://fcm.googleapis.com.evil.example/x":               false,
		"https://fcm.googleapis.com:8443/x":                       false,
		"https://fcm.googleapis.com@evil.example/x":               false,
		"https://user@fcm.googleapis.com/x":                       false,
		"https://evilnotify.windows.com/x":                        false,
		"https://.notify.windows.com/x":                           false,
		"https://notify.windows.com/x":                            false,
		"https://evil.example/x?.notify.windows.com":              false,
		"https://169.254.169.254/latest/meta-data":                false,
		"https://localhost/x":                                     false,
		"https://fcm.googleapis.com/":                             false,
		"https://fcm.googleapis.com/" + strings.Repeat("a", 2100): false,
		"": false,
	} {
		if _, err := ParsePushSubscription(endpoint, p, a); (err == nil) != ok {
			t.Errorf("%q: %v", endpoint, err)
		}
	}
	good := "https://web.push.apple.com/QGuQ"
	if _, err := ParsePushSubscription(good, p+"=", a+"=="); err != nil {
		t.Errorf("padded: %v", err)
	}
	off := unb64(t, p)
	off[64] ^= 1
	for _, k := range [][2]string{{"", a}, {p, ""}, {p, "AAAA"}, {p[:40], a}, {base64.RawURLEncoding.EncodeToString(off), a}, {"!" + p[1:], a}} {
		if _, err := ParsePushSubscription(good, k[0], k[1]); err == nil {
			t.Errorf("keys %q %q accepted", k[0], k[1])
		}
	}
}

// One message to a browser at each push service: it arrives readable, with its
// urgency. A dropped subscription says so; a refusal keeps the service's
// words; a redirect is not followed; and no error quotes the endpoint.
func TestWebPushSend(t *testing.T) {
	key, err := NewPushKey()
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	var browsers []*notifytest.Browser
	for _, host := range []string{"fcm.googleapis.com", "updates.push.services.mozilla.com", "web.push.apple.com", "wns2-par02p.notify.windows.com"} {
		browsers = append(browsers, notifytest.NewBrowser(t, host))
	}
	svc := notifytest.NewPushService(t, browsers...)
	push := &WebPush{Client: svc.Client}
	m := Message{Title: "Paper · Liquidated · NVDA", Body: "Sold 3 NVDA at $171.20 · realized −$84.10 <&>", Path: "/account", Tag: "liquidation:1", Urgency: "urgent"}
	sub := func(b *notifytest.Browser) PushSubscription {
		p, a := b.Keys()
		s, err := ParsePushSubscription(b.Endpoint, p, a)
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	for _, b := range browsers {
		if err := push.Send(ctx, key, "https://trade.example.com", sub(b), m); err != nil {
			t.Fatal(err)
		}
		got := svc.Take()
		if len(got) != 1 || got[0].Endpoint != b.Endpoint || got[0].Urgency != "high" || got[0].Key != key.Public() || got[0].Payload["title"] != m.Title ||
			got[0].Payload["body"] != m.Body || got[0].Payload["url"] != "/account" || got[0].Payload["tag"] != "liquidation:1" || got[0].Payload["urgency"] != "urgent" {
			t.Fatalf("%s: %+v", b.Endpoint, got)
		}
	}
	// The longest message in the widest letters still fits.
	long := Message{Title: strings.Repeat("流", 500), Body: strings.Repeat("動", 5000), Path: "/trade/2330.TW", Tag: "alert:" + strings.Repeat("x", 36)}
	if err := push.Send(ctx, key, "https://trade.example.com", sub(browsers[0]), long); err != nil || svc.Take()[0].Urgency != "normal" {
		t.Fatalf("long: %v", err)
	}

	secret := browsers[0].Endpoint[strings.LastIndex(browsers[0].Endpoint, "/")+1:]
	for status, want := range map[int]string{404: ErrPushGone.Error(), 410: ErrPushGone.Error(), 403: "HTTP 403 {\"reason\":\"TestRefusal\"}", 307: "HTTP 307", 301: "HTTP 301", 500: "HTTP 500"} {
		svc.Answer(browsers[0], status)
		err := push.Send(ctx, key, "https://trade.example.com", sub(browsers[0]), m)
		if err == nil || !strings.Contains(err.Error(), want) || errors.Is(err, ErrPushGone) != (status == 404 || status == 410) || strings.Contains(err.Error(), secret) {
			t.Errorf("%d: %v", status, err)
		}
	}
	down := &WebPush{Client: &http.Client{Transport: roundTrip(func(*http.Request) (*http.Response, error) { return nil, errors.New("connection refused") })}}
	if err := down.Send(ctx, key, "", sub(browsers[0]), m); err == nil || strings.Contains(err.Error(), secret) || !strings.Contains(err.Error(), "connection refused") {
		t.Errorf("down: %v", err)
	}
	bad := sub(browsers[0])
	bad.Endpoint = "https://169.254.169.254/latest"
	if err := push.Send(ctx, key, "", bad, m); err == nil {
		t.Error("a stored endpoint is checked again before it is used")
	}
	if len(svc.Take()) != 0 {
		t.Error("a refused message counts as taken")
	}
	if _, err := encryptPush(sub(browsers[0]), nil, nil, bytes.Repeat([]byte("x"), pushMax+1)); err == nil {
		t.Error("an oversized message")
	}
}
