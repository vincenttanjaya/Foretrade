package alerts

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/vincenttanjaya/Foretrade/api/internal/app/apptest"
	"github.com/vincenttanjaya/Foretrade/api/internal/bell"
	"github.com/vincenttanjaya/Foretrade/api/internal/httpx"
	"github.com/vincenttanjaya/Foretrade/api/internal/notify"
	"github.com/vincenttanjaya/Foretrade/api/internal/notify/notifytest"
	"github.com/vincenttanjaya/Foretrade/api/internal/secretbox"
	"github.com/vincenttanjaya/Foretrade/api/internal/store/storetest"
)

const (
	secretA = "000102030405060708090a0b0c0d0e0f101112131415161718191a1b1c1d1e1f"
	secretB = "ff0102030405060708090a0b0c0d0e0f101112131415161718191a1b1c1d1e1f"
)

type channelsReply struct {
	ID       string
	Channels Channels
	Chats    []notify.TelegramChat
}

// phoneEnv is an app whose push services and Telegram are the fakes.
func phoneEnv(t *testing.T, browsers ...*notifytest.Browser) (*apptest.Env, *notifytest.PushService, *notifytest.Telegram) {
	e := apptest.New(t, Register, apptest.Options{})
	svc, tg := notifytest.NewPushService(t, browsers...), notifytest.NewTelegram(t)
	e.Push, e.Telegram = &notify.WebPush{Client: svc.Client}, &notify.Telegram{Client: tg.Client}
	e.Secrets, e.AppURL = secretbox.Keys{Current: secretbox.New(secretA)}, "https://trade.test"
	return e, svc, tg
}

func getChannels(t *testing.T, e *apptest.Env) Channels {
	t.Helper()
	w := e.Do("GET", "/api/notifications/channels", nil)
	if w.Code != 200 {
		t.Fatalf("channels: %d %s", w.Code, w.Body)
	}
	return apptest.JSON[channelsReply](t, w).Channels
}

func subscription(t *testing.T, e *apptest.Env, b *notifytest.Browser, name string) map[string]any {
	p, a := b.Keys()
	return map[string]any{"endpoint": b.Endpoint, "p256dh": p, "auth": a, "name": name, "publicKey": *getChannels(t, e).Push.PublicKey}
}

func subscribe(t *testing.T, e *apptest.Env, b *notifytest.Browser, name string) string {
	t.Helper()
	w := e.Do("POST", "/api/notifications/channels/push", subscription(t, e, b, name))
	if w.Code != 200 {
		t.Fatalf("subscribe: %d %s", w.Code, w.Body)
	}
	return apptest.JSON[channelsReply](t, w).ID
}

func post(t *testing.T, e *apptest.Env, urgency, topic, title string) {
	t.Helper()
	if ok, err := bell.Post(ctx, e.DB, bell.Item{UserID: e.User, Kind: "test_item", Title: title, Body: "Body of " + title, Link: "/trade/NVDA", Urgency: urgency, Topic: topic}); err != nil || !ok {
		t.Fatal(ok, err)
	}
}

func deliver(t *testing.T, e *apptest.Env) {
	t.Helper()
	if err := Deliver(ctx, e.Deps); err != nil {
		t.Fatal(err)
	}
}

func titles(got []notifytest.Push) string {
	var out []string
	for _, p := range got {
		out = append(out, p.Payload["title"])
	}
	return strings.Join(out, "|")
}

// A phone and a laptop: each gets every item from after it subscribed, once,
// encrypted to it; a dropped one is forgotten; a refusal is shown on the
// device; the test goes to the one asked for.
func TestPushDevices(t *testing.T) {
	phone, laptop := notifytest.NewBrowser(t, "web.push.apple.com"), notifytest.NewBrowser(t, "fcm.googleapis.com")
	e, svc, _ := phoneEnv(t, phone, laptop)
	if c := getChannels(t, e); !c.Push.Available || c.Push.PublicKey == nil || len(c.Push.Devices) != 0 || !c.Prefs["push"].Digest || !c.Prefs["telegram"].Digest || c.Prefs["push"].Topics[0] != "everything" || c.Prefs["email"].Digest || c.Prefs["lark"].Digest {
		t.Fatalf("defaults %+v", c)
	}
	post(t, e, "", "", "before any device")
	phoneID := subscribe(t, e, phone, " iPhone,\n Safari ")
	deliver(t, e)
	if got := svc.Take(); len(got) != 0 {
		t.Fatalf("history replayed: %v", got)
	}
	e.DB.Exec(ctx, `insert into trades (user_id, symbol, side, qty, price, notional, fee, realized_pnl, source, note, created_at)
		values ($1, 'NVDA', 'sell', 3, 171.2, 513.6, 0.5, -84.1, 'liquidation', '', clock_timestamp())`, e.User)
	deliver(t, e)
	got := svc.Take()
	if len(got) != 1 || got[0].Endpoint != phone.Endpoint || got[0].Urgency != "high" || got[0].Payload["title"] != "Paper · Liquidated · NVDA" ||
		got[0].Payload["body"] != "Sold 3 NVDA at $171.20 · realized −$84.10" || got[0].Payload["url"] != "/account" || !strings.HasPrefix(got[0].Payload["tag"], "liquidation:") {
		t.Fatalf("liquidation %+v", got)
	}

	laptopID := subscribe(t, e, laptop, "Mac, Chrome")
	if again := subscribe(t, e, laptop, "Mac, Chrome"); again != laptopID {
		t.Fatal("the same browser twice is one device")
	}
	deliver(t, e)
	if got := svc.Take(); len(got) != 0 {
		t.Fatalf("sent again: %v", got)
	}
	post(t, e, "", "", "to both")
	deliver(t, e)
	if got := svc.Take(); len(got) != 2 || got[0].Endpoint == got[1].Endpoint || got[0].Key != got[1].Key {
		t.Fatalf("to both: %+v", got)
	}

	svc.Answer(laptop, 403)
	post(t, e, "", "", "laptop refuses")
	deliver(t, e)
	list := getChannels(t, e).Push.Devices
	if len(list) != 2 || list[0].ID != phoneID || list[0].Name != "iPhone, Safari" || list[0].Error != nil || list[0].SentAt == nil || list[1].Error == nil || !strings.Contains(*list[1].Error, "403") {
		t.Fatalf("devices %+v", list)
	}
	svc.Answer(laptop, 410)
	svc.Take()
	w := e.Do("POST", "/api/notifications/channels/test", map[string]any{"device": laptopID})
	if out := apptest.JSON[map[string]string](t, w); w.Code != 200 || out["push"] != notify.ErrPushGone.Error() || out["email"] != "off" || out["telegram"] != "off" {
		t.Fatalf("test of a dropped device: %d %s", w.Code, w.Body)
	}
	if list := getChannels(t, e).Push.Devices; len(list) != 1 || list[0].ID != phoneID {
		t.Fatalf("a dropped device stays: %+v", list)
	}
	if got := svc.Take(); len(got) != 0 {
		t.Fatalf("the test went to another device: %v", got)
	}

	// A renewed address keeps the device; a device removed elsewhere is not brought back by one.
	renewed := notifytest.NewBrowser(t, "web.push.apple.com")
	svc.Add(renewed)
	body := subscription(t, e, renewed, "iPhone, Safari")
	body["replaces"] = phone.Endpoint
	delete(body, "name") // a service worker doesn't know it
	for range 2 {        // the service worker and the open page may both report it
		if w := e.Do("POST", "/api/notifications/channels/push", body); w.Code != 200 || apptest.JSON[channelsReply](t, w).ID != phoneID {
			t.Fatalf("renew: %d %s", w.Code, w.Body)
		}
	}
	if list := getChannels(t, e).Push.Devices; len(list) != 1 || list[0].Name != "iPhone, Safari" {
		t.Fatalf("renewed device %+v", list)
	}
	post(t, e, "", "", "renewed")
	deliver(t, e)
	if got := svc.Take(); len(got) != 1 || got[0].Endpoint != renewed.Endpoint {
		t.Fatalf("renewed: %+v", got)
	}
	if w := e.Do("DELETE", "/api/notifications/channels/push/"+phoneID, nil); w.Code != 200 || len(apptest.JSON[channelsReply](t, w).Channels.Push.Devices) != 0 {
		t.Fatalf("remove: %d %s", w.Code, w.Body)
	}
	if w := e.Do("POST", "/api/notifications/channels/push", body); w.Code != 404 {
		t.Fatalf("a removed device came back: %d %s", w.Code, w.Body)
	}
	post(t, e, "", "", "nobody left")
	deliver(t, e)
	if got := svc.Take(); len(got) != 0 {
		t.Fatalf("after removal: %v", got)
	}
}

// One user never sees, tests or removes another's device; a browser that
// changes hands moves with its new user; what can't be a subscription is refused.
func TestPushOwnership(t *testing.T) {
	phone := notifytest.NewBrowser(t, "web.push.apple.com")
	e, svc, _ := phoneEnv(t, phone)
	id := subscribe(t, e, phone, "iPhone, Safari")
	other := storetest.User(t, e.DB)
	cookie := e.Session(other)

	if w := e.DoAs(cookie, "DELETE", "/api/notifications/channels/push/"+id, nil); w.Code != 404 {
		t.Errorf("removed another's: %d", w.Code)
	}
	w := e.DoAs(cookie, "POST", "/api/notifications/channels/test", map[string]any{"device": id})
	if out := apptest.JSON[map[string]string](t, w); out["push"] != "off" || len(svc.Take()) != 0 {
		t.Errorf("tested another's: %s", w.Body)
	}
	if w := e.DoAs(cookie, "GET", "/api/notifications/channels", nil); strings.Contains(w.Body.String(), "iPhone") || strings.Contains(w.Body.String(), phone.Endpoint) {
		t.Errorf("another's device listed: %s", w.Body)
	}
	if w := e.Do("GET", "/api/notifications/channels", nil); strings.Contains(w.Body.String(), phone.Endpoint) {
		t.Error("the endpoint is not shown")
	}
	body := subscription(t, e, phone, "iPhone, Safari")
	if w := e.DoAs(cookie, "POST", "/api/notifications/channels/push", body); w.Code != 200 {
		t.Fatalf("the phone's next user: %d %s", w.Code, w.Body)
	}
	if n := len(getChannels(t, e).Push.Devices); n != 0 {
		t.Errorf("the first user keeps %d devices", n)
	}
	post(t, e, "", "", "for the first user")
	deliver(t, e)
	if got := svc.Take(); len(got) != 0 {
		t.Fatalf("the next user reads the first one's: %v", got)
	}

	p, a := phone.Keys()
	for name, edit := range map[string]map[string]any{"metadata": {"endpoint": "https://169.254.169.254/x"}, "http": {"endpoint": "http://fcm.googleapis.com/x"},
		"own host": {"endpoint": "https://trade.test/api/me"}, "key": {"p256dh": a}, "auth": {"auth": p}} {
		body := subscription(t, e, phone, "x")
		for k, v := range edit {
			body[k] = v
		}
		if w := e.Do("POST", "/api/notifications/channels/push", body); w.Code != 400 {
			t.Errorf("%s: %d %s", name, w.Code, w.Body)
		}
	}
	body = subscription(t, e, phone, "x")
	body["publicKey"] = p
	if w := e.Do("POST", "/api/notifications/channels/push", body); w.Code != 409 {
		t.Errorf("subscribed under another key: %d %s", w.Code, w.Body)
	}
	for i := range maxDevices {
		subscribe(t, e, notifytest.NewBrowser(t, "fcm.googleapis.com"), fmt.Sprint("Device ", i))
	}
	if w := e.Do("POST", "/api/notifications/channels/push", subscription(t, e, notifytest.NewBrowser(t, "fcm.googleapis.com"), "x")); w.Code != 409 {
		t.Errorf("an eleventh device: %d", w.Code)
	}
}

// A session that ended while its request was under way adds no device.
func TestNoDeviceAfterSignOut(t *testing.T) {
	phone := notifytest.NewBrowser(t, "web.push.apple.com")
	e, _, _ := phoneEnv(t, phone)
	body, err := json.Marshal(subscription(t, e, phone, "iPhone, Safari"))
	if err != nil {
		t.Fatal(err)
	}
	r := httptest.NewRequest("POST", "/api/notifications/channels/push", bytes.NewReader(body))
	r.AddCookie(e.Cookie)
	if _, err := e.DB.Exec(ctx, "delete from sessions where user_id = $1", e.User); err != nil {
		t.Fatal(err)
	}
	w := httptest.NewRecorder()
	(&handler{d: e.Deps}).addDevice(w, r.WithContext(httpx.WithUser(ctx, e.User))) // past Require already
	var n int
	e.DB.QueryRow(ctx, "select count(*) from push_subscriptions where user_id = $1", e.User).Scan(&n)
	if w.Code != 401 || n != 0 {
		t.Fatalf("%d %s, %d devices", w.Code, w.Body, n)
	}
}

// The key pair is made once however many ask at the same time, sealed; it
// survives a SECRET_KEY rotation, and a lost SECRET_KEY means a new pair and
// devices that say what to do.
func TestPushKeyRotation(t *testing.T) {
	phone, laptop := notifytest.NewBrowser(t, "web.push.apple.com"), notifytest.NewBrowser(t, "fcm.googleapis.com")
	e, svc, tg := phoneEnv(t, phone, laptop)
	var wg sync.WaitGroup
	keys := make([]string, 6)
	for i := range keys {
		wg.Go(func() { keys[i] = *getChannels(t, e).Push.PublicKey })
	}
	wg.Wait()
	for _, k := range keys {
		if k != keys[0] {
			t.Fatalf("two key pairs: %v", keys)
		}
	}
	subscribe(t, e, phone, "iPhone, Safari")
	tg.Write(42, "Sam", "hi")
	if w := e.Do("PUT", "/api/notifications/channels/telegram", map[string]any{"token": notifytest.Token, "chatId": "42"}); w.Code != 200 {
		t.Fatalf("telegram: %d %s", w.Code, w.Body)
	}
	tg.Take()

	e.Secrets = secretbox.Keys{Current: secretbox.New(secretB), Previous: secretbox.New(secretA)}
	for range 2 {
		if err := Reseal(ctx, e.Deps); err != nil {
			t.Fatal(err)
		}
	}
	e.Secrets = secretbox.Keys{Current: secretbox.New(secretB)} // SECRET_KEY_PREVIOUS removed
	if k := *getChannels(t, e).Push.PublicKey; k != keys[0] {
		t.Fatal("the rotation changed the push key")
	}
	post(t, e, "", "", "after the rotation")
	deliver(t, e)
	if got := svc.Take(); len(got) != 1 || got[0].Key != keys[0] || len(tg.Take()) != 1 {
		t.Fatalf("after the rotation: %v", got)
	}

	e.Secrets = secretbox.Keys{Current: secretbox.New(secretA)} // lost
	c := getChannels(t, e)
	if *c.Push.PublicKey == keys[0] || len(c.Push.Devices) != 1 || c.Push.Devices[0].Error == nil || !strings.Contains(*c.Push.Devices[0].Error, "Turn notifications on again") ||
		c.Telegram.Error == nil || !strings.Contains(*c.Telegram.Error, "Paste it again") {
		t.Fatalf("lost key: %+v", c)
	}
	subscribe(t, e, laptop, "Mac, Chrome")
	post(t, e, "", "", "lost key")
	deliver(t, e)
	if got := svc.Take(); len(got) != 1 || got[0].Endpoint != laptop.Endpoint || len(tg.Take()) != 0 {
		t.Fatalf("lost key: %v", got)
	}

	e.Secrets = secretbox.Keys{} // no SECRET_KEY at all
	if c := getChannels(t, e); c.Push.Available || c.Push.PublicKey != nil || c.Telegram.Available {
		t.Fatalf("no key: %+v", c.Push)
	}
	if w := e.Do("PUT", "/api/notifications/channels/telegram", map[string]any{"token": notifytest.Token}); w.Code != 400 || !strings.Contains(w.Body.String(), "SECRET_KEY") {
		t.Fatalf("no key: %d %s", w.Code, w.Body)
	}
}

// Topics, a digest for many at once, a pause after a few messages, urgent
// items past both, and quiet hours that hold the rest until they end.
func TestTopicsDigestQuiet(t *testing.T) {
	phone := notifytest.NewBrowser(t, "web.push.apple.com")
	e, svc, _ := phoneEnv(t, phone)
	subscribe(t, e, phone, "iPhone, Safari")
	put := func(body string, code int) {
		t.Helper()
		if w := e.Do("PUT", "/api/notifications/channels", body); w.Code != code {
			t.Fatalf("%s: %d %s", body, w.Code, w.Body)
		}
	}
	for _, body := range []string{`{"prefs":{"push":{"topics":[]}}}`, `{"prefs":{"push":{"topics":["gossip"]}}}`, `{"prefs":{"fax":{"digest":true}}}`,
		`{"quiet":{"from":"7:00"}}`, `{"quiet":{"from":"07:00","to":"07:00"}}`, `{"quiet":{"timeZone":"Mars/Olympus"}}`, `{"quiet":{"timeZone":""}}`,
		`{"quiet":{"timeZone":"../etc/passwd"}}`, `{"quiet":[]}`, `{"telegram":true}`} {
		put(body, 400)
	}
	put(`{"prefs":{"push":{"topics":["alerts","positions","alerts"]},"email":{"digest":true}}}`, 200)
	if c := getChannels(t, e); strings.Join(c.Prefs["push"].Topics, ",") != "positions,alerts" || !c.Prefs["push"].Digest || !c.Prefs["email"].Digest || c.Prefs["email"].Topics[0] != "everything" {
		t.Fatalf("saved %+v", c.Prefs)
	}
	post(t, e, "", bell.Positions, "position")
	post(t, e, "", bell.Signals, "signal")
	post(t, e, "", "", "no topic")
	deliver(t, e)
	if got := titles(svc.Take()); got != "position" {
		t.Fatalf("topics: %s", got)
	}
	// Adding a topic starts it from now.
	put(`{"prefs":{"push":{"topics":["everything","signals"]}}}`, 200)
	deliver(t, e)
	if got := titles(svc.Take()); got != "" {
		t.Fatalf("a topic's past: %s", got)
	}

	// 1 message so far; 12 at once become one digest, urgent ones stay on their own.
	for i := range 11 {
		post(t, e, bell.Low, bell.Signals, fmt.Sprint("signal ", i))
	}
	post(t, e, bell.Normal, bell.Signals, "signal 11")
	post(t, e, bell.Urgent, bell.Positions, "stop hit")
	deliver(t, e)
	got := svc.Take()
	if titles(got) != "stop hit|12 updates" || got[1].Urgency != "normal" || got[1].Payload["url"] != "/trade/NVDA" ||
		!strings.HasPrefix(got[1].Payload["body"], "signal 0\nsignal 1\n") || !strings.HasSuffix(got[1].Payload["body"], "signal 7\nand 4 more") {
		t.Fatalf("digest %+v", got)
	}
	// One more is the third message in five minutes; what follows waits, except what is urgent.
	post(t, e, "", "", "third")
	deliver(t, e)
	post(t, e, "", "", "fourth")
	post(t, e, bell.Urgent, "", "liquidated")
	deliver(t, e)
	if got := titles(svc.Take()); got != "third|liquidated" {
		t.Fatalf("pause: %s", got)
	}
	e.DB.Exec(ctx, "update notification_deliveries set sent_at = sent_at - interval '6 minutes'")
	deliver(t, e)
	if got := titles(svc.Take()); got != "fourth" {
		t.Fatalf("after the pause: %s", got)
	}
	e.DB.Exec(ctx, "update notification_deliveries set sent_at = sent_at - interval '6 minutes'")

	// Quiet from an hour ago to an hour from now, in Jakarta's time.
	zone, _ := time.LoadLocation("Asia/Jakarta")
	now := time.Now().In(zone)
	put(fmt.Sprintf(`{"quiet":{"enabled":true,"from":%q,"to":%q,"timeZone":"Asia/Jakarta"}}`, now.Add(-time.Hour).Format("15:04"), now.Add(time.Hour).Format("15:04")), 200)
	if q := getChannels(t, e).Quiet; !q.Enabled || !q.UrgentThrough || q.TimeZone != "Asia/Jakarta" {
		t.Fatalf("quiet %+v", q)
	}
	post(t, e, "", "", "sleeping")
	post(t, e, bell.Urgent, "", "wake up")
	deliver(t, e)
	if got := titles(svc.Take()); got != "wake up" {
		t.Fatalf("quiet hours: %s", got)
	}
	put(`{"quiet":{"urgentThrough":false}}`, 200)
	post(t, e, bell.Urgent, "", "not even this")
	deliver(t, e)
	if got := titles(svc.Take()); got != "" {
		t.Fatalf("full quiet: %s", got)
	}
	// They end: what waited arrives, with the time it happened.
	old := clock
	clock = func() time.Time { return time.Now().Add(2 * time.Hour) }
	defer func() { clock = old }()
	deliver(t, e)
	got = svc.Take()
	if titles(got) != "not even this|sleeping" || got[1].Payload["body"] != now.Format("15:04")+" · Body of sleeping" && got[1].Payload["body"] != now.Add(time.Minute).Format("15:04")+" · Body of sleeping" {
		t.Fatalf("morning %+v", got)
	}
	deliver(t, e)
	if got := titles(svc.Take()); got != "" {
		t.Fatalf("twice: %s", got)
	}
}

func TestQuietAt(t *testing.T) {
	at := func(s string) time.Time {
		v, err := time.Parse(time.RFC3339, s)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	night := Quiet{Enabled: true, From: "22:30", To: "07:00", TimeZone: "Asia/Jakarta"} // UTC+7
	day := Quiet{Enabled: true, From: "09:00", To: "17:00", TimeZone: "America/New_York"}
	for _, tc := range []struct {
		q    Quiet
		now  string
		want bool
	}{
		{night, "2026-12-25T15:29:59Z", false}, {night, "2026-12-25T15:30:00Z", true}, {night, "2026-12-25T18:00:00Z", true},
		{night, "2026-12-25T23:59:59Z", true}, {night, "2026-12-26T00:00:00Z", false},
		{day, "2026-07-01T13:00:00Z", true}, {day, "2026-12-01T13:30:00Z", false}, {day, "2026-12-01T14:00:00Z", true}, // summer and winter time
		{day, "2026-12-01T22:00:00Z", false},
		{Quiet{From: "00:00", To: "23:59", TimeZone: "UTC"}, "2026-12-25T12:00:00Z", false}, // off
	} {
		if got := tc.q.at(at(tc.now)); got != tc.want {
			t.Errorf("%s in %s–%s %s: %v", tc.now, tc.q.From, tc.q.To, tc.q.TimeZone, got)
		}
	}
	if s := night.clockTime(at("2026-12-25T16:10:00Z"), at("2026-12-26T00:00:00Z")); s != "23:10" {
		t.Errorf("clock %s", s)
	}
	if s := night.clockTime(at("2026-12-24T16:10:00Z"), at("2026-12-26T00:00:00Z")); s != "Dec 24 23:10" {
		t.Errorf("clock, days ago %s", s)
	}
	if s := (Quiet{TimeZone: "UTC"}).clockTime(at("2026-12-25T16:10:00Z"), at("2026-12-25T17:00:00Z")); s != "16:10 UTC" {
		t.Errorf("clock, no zone %s", s)
	}
}

// Two passes at once (two API processes) send one digest between them.
func TestDigestRace(t *testing.T) {
	phone := notifytest.NewBrowser(t, "web.push.apple.com")
	e, svc, _ := phoneEnv(t, phone)
	subscribe(t, e, phone, "iPhone, Safari")
	for i := range 9 {
		post(t, e, "", "", fmt.Sprint("item ", i))
	}
	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() {
			if err := Deliver(ctx, e.Deps); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	if got := svc.Take(); titles(got) != "9 updates" {
		t.Fatalf("%s", titles(got))
	}
}

// Telegram, end to end: the token is checked, kept sealed and never shown;
// the chat that sends the code is connected, a stranger's never is; messages
// arrive; a blocked bot says so; another user sees none of it.
func TestTelegramLink(t *testing.T) {
	e, _, tg := phoneEnv(t)
	reply := func(method, path string, body any, code int) channelsReply {
		t.Helper()
		lastCall = map[string]time.Time{} // no waiting between a person's clicks
		w := e.Do(method, path, body)
		if w.Code != code {
			t.Fatalf("%s %s %v: %d %s", method, path, body, w.Code, w.Body)
		}
		if strings.Contains(w.Body.String(), notifytest.Token) {
			t.Fatalf("the reply holds the token: %s", w.Body)
		}
		return apptest.JSON[channelsReply](t, w)
	}
	const link = "/api/notifications/channels/telegram"
	reply("POST", link+"/find", "{}", 400)
	reply("PUT", link, "{}", 400)
	reply("PUT", link, map[string]any{"token": "hello"}, 400)
	reply("PUT", link, map[string]any{"token": "9876543210:BBothertokenothertokenothertoken00"}, 400)
	reply("PUT", link, map[string]any{"chatId": "42"}, 400) // no bot yet
	c := reply("PUT", link, map[string]any{"token": " " + notifytest.Token + " "}, 200).Channels.Telegram
	if c.Enabled || *c.Token != "…wxyz" || *c.Bot != "foretrade_test_bot" || c.Chat != nil || c.StartURL == nil || !strings.HasPrefix(*c.StartURL, "https://t.me/foretrade_test_bot?start=") {
		t.Fatalf("saved %+v", c)
	}
	var sealed []byte
	e.DB.QueryRow(ctx, "select token from telegram_links where user_id = $1", e.User).Scan(&sealed)
	if len(sealed) == 0 || strings.Contains(string(sealed), notifytest.Token[11:]) {
		t.Fatal("the token is stored readable")
	}
	reply("PUT", "/api/notifications/channels", `{"telegram":true}`, 400) // nowhere to write yet

	if got := reply("POST", link+"/find", "{}", 200); len(got.Chats) != 0 || got.Chats == nil || got.Channels.Telegram.Enabled {
		t.Fatalf("nobody wrote yet: %+v", got)
	}
	tg.Write(7, "Stranger", "/start")
	if got := reply("POST", link+"/find", "{}", 200); len(got.Chats) != 1 || got.Chats[0].Name != "Stranger" || got.Channels.Telegram.Enabled || len(tg.Take()) != 0 {
		t.Fatalf("a stranger was connected: %+v", got)
	}
	_, code, _ := strings.Cut(*c.StartURL, "?start=")
	tg.Write(42, "Sam", "/start "+code)
	got := reply("POST", link+"/find", "{}", 200)
	if c := got.Channels.Telegram; !c.Enabled || *c.Chat != "Sam" || c.StartURL != nil || len(got.Chats) != 0 {
		t.Fatalf("connected %+v", got)
	}
	if hello := tg.Take(); len(hello) != 1 || hello[0]["chat_id"] != "42" || !strings.Contains(hello[0]["text"].(string), "connected") {
		t.Fatalf("hello %v", hello)
	}

	post(t, e, bell.Low, bell.Reviews, "Daily brief")
	deliver(t, e)
	deliver(t, e)
	if m := tg.Take(); len(m) != 1 || m[0]["text"] != "Daily brief\nBody of Daily brief\n\nhttps://trade.test/trade/NVDA" || m[0]["disable_notification"] != true {
		t.Fatalf("message %v", m)
	}
	tg.Refuse("Forbidden: bot was blocked by the user")
	post(t, e, "", "", "blocked")
	deliver(t, e)
	if c := getChannels(t, e).Telegram; c.Enabled || c.Error == nil || !strings.Contains(*c.Error, "press Start") {
		t.Fatalf("blocked %+v", c)
	}
	reply("PUT", link, map[string]any{"chatId": "42"}, 400)
	tg.Refuse("")

	stranger := e.Session(storetest.User(t, e.DB))
	if w := e.DoAs(stranger, "GET", "/api/notifications/channels", nil); strings.Contains(w.Body.String(), "foretrade_test_bot") || strings.Contains(w.Body.String(), "wxyz") {
		t.Errorf("another user's bot: %s", w.Body)
	}
	e.DoAs(stranger, "DELETE", link, nil)
	if c := reply("PUT", "/api/notifications/channels", `{"telegram":false}`, 200).Channels.Telegram; c.Enabled || c.Chat == nil {
		t.Fatalf("off, still connected: %+v", c)
	}
	post(t, e, "", "", "while off")
	if c := reply("PUT", "/api/notifications/channels", `{"telegram":true}`, 200).Channels.Telegram; !c.Enabled {
		t.Fatalf("on again: %+v", c)
	}
	deliver(t, e)
	if m := tg.Take(); len(m) != 0 {
		t.Fatalf("sent what came while off: %v", m)
	}
	// A new token starts over: the old chat is not the new bot's.
	if c := reply("PUT", link, map[string]any{"token": notifytest.Token}, 200).Channels.Telegram; c.Enabled || c.Chat != nil || strings.HasSuffix(*c.StartURL, code) {
		t.Fatalf("new token: %+v", c)
	}
	if c := reply("DELETE", link, nil, 200).Channels.Telegram; c.Token != nil || c.Bot != nil {
		t.Fatalf("removed: %+v", c)
	}
}
