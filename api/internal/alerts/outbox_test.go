package alerts

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/vincenttanjaya/Foretrade/api/internal/app/apptest"
	"github.com/vincenttanjaya/Foretrade/api/internal/bell"
	"github.com/vincenttanjaya/Foretrade/api/internal/notify"
	"github.com/vincenttanjaya/Foretrade/api/internal/notify/notifytest"
)

// setClock puts this package's clock at the wall's, and returns what moves it on.
func setClock(t *testing.T) func(time.Duration) {
	old, ahead := clock, time.Duration(0)
	clock = func() time.Time { return time.Now().Add(ahead) }
	t.Cleanup(func() { clock = old })
	return func(d time.Duration) { ahead += d }
}

// telegramOn connects the env's user to the fake Telegram's chat 42.
func telegramOn(t *testing.T, e *apptest.Env, tg *notifytest.Telegram) {
	t.Helper()
	lastCall = map[string]time.Time{}
	tg.Write(42, "Sam", "hi")
	if w := e.Do("PUT", "/api/notifications/channels/telegram", map[string]any{"token": notifytest.Token, "chatId": "42"}); w.Code != 200 {
		t.Fatalf("telegram: %d %s", w.Code, w.Body)
	}
	tg.Take()
}

func texts(got []map[string]any) string {
	var out []string
	for _, m := range got {
		title, _, _ := strings.Cut(m["text"].(string), "\n")
		out = append(out, title)
	}
	return strings.Join(out, "|")
}

func bellTitles(t *testing.T, e *apptest.Env, kind string) (out []string) {
	t.Helper()
	rows, err := e.DB.Query(ctx, "select title || ' ~ ' || body from bell_items where user_id = $1 and kind = $2 order by at", e.User, kind)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			t.Fatal(err)
		}
		out = append(out, s)
	}
	return out
}

func TestRetryIn(t *testing.T) {
	for _, u := range []string{bell.Urgent, bell.Normal, bell.Low} {
		last := time.Duration(0)
		for n := range 20 {
			d := retryIn(n, u)
			if d < last || d < 10*time.Second || u == bell.Urgent && d > 3*time.Minute || d > 15*time.Minute {
				t.Errorf("%s try %d: %v after %v", u, n, d, last)
			}
			last = d
		}
		if keep(u) <= lateAfter(u) {
			t.Errorf("%s: dropped before it is late", u)
		}
	}
}

// What an old, or a doubtful, message says of itself.
func TestQueuedMessage(t *testing.T) {
	e := apptest.New(t, Register, apptest.Options{})
	at := time.Date(2026, 7, 1, 14, 5, 0, 0, time.UTC)
	quiet := Quiet{TimeZone: "UTC"}
	for name, c := range map[string]struct {
		channel, urgency string
		age              time.Duration
		maybe            int
		title, body      string
		keep             time.Duration
	}{
		"fresh":            {"push", bell.Urgent, time.Minute, 0, "Close to liquidation", "Now", 6*time.Hour - time.Minute},
		"late, urgent":     {"push", bell.Urgent, 40 * time.Minute, 0, "Late · Close to liquidation", "Sent late: this is from 14:05 UTC. Check where it stands now.\nNow", 6*time.Hour - 40*time.Minute},
		"normal, in time":  {"email", bell.Normal, 10 * time.Minute, 0, "Close to liquidation", "Now", 12*time.Hour - 10*time.Minute},
		"late, normal":     {"email", bell.Normal, 20 * time.Minute, 0, "Late · Close to liquidation", "Sent late: this is from 14:05 UTC.\nNow", 12*time.Hour - 20*time.Minute},
		"doubtful":         {"telegram", bell.Urgent, time.Minute, 1, "Close to liquidation", "Now\nThis may be a repeat: the last try was not confirmed.", 6*time.Hour - time.Minute},
		"doubtful on push": {"push", bell.Urgent, time.Minute, 1, "Close to liquidation", "Now", 6*time.Hour - time.Minute},
	} {
		q := queued{title: "Close to liquidation", body: "Now", path: "/account", tag: "t:1", urgency: c.urgency, happened: at, due: at, maybe: c.maybe}
		if m := q.message(e.Deps, c.channel, quiet, at.Add(c.age)); m.Title != c.title || m.Body != c.body || m.Keep != c.keep || m.Tag != "t:1" || !m.At.Equal(at) {
			t.Errorf("%s: %+v", name, m)
		}
	}
}

// A service in trouble: tried again after a growing wait, not sooner; then
// all of it arrives, once, the urgent one first and the late ones saying so.
func TestRetryAndOrder(t *testing.T) {
	forward := setClock(t)
	e, _, tg := phoneEnv(t)
	telegramOn(t, e, tg)
	tg.Fail(502, "Bad Gateway", 0)
	post(t, e, bell.Low, "", "low")
	post(t, e, bell.Normal, "", "normal")
	post(t, e, bell.Urgent, "", "urgent")
	deliver(t, e)
	tries := func() (n int) {
		t.Helper()
		if err := e.DB.QueryRow(ctx, "select sum(attempts) from notification_outbox where user_id = $1", e.User).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	if n := tries(); n != 1 {
		t.Fatalf("%d tries: the first failure stops the lane", n)
	}
	h := getChannels(t, e).Health["telegram"]
	if !h.Failing || h.Waiting != 1 || h.NextTry == nil || h.Error == nil || !strings.Contains(*h.Error, "HTTP 502") || h.SentAt != nil || h.Undelivered != 0 {
		t.Fatalf("health %+v", h)
	}
	tg.Fail(0, "", 0)
	e.DB.Exec(ctx, "update notification_outbox set next_at = next_at + interval '1 hour' where user_id = $1 and attempts = 0", e.User) // only the failed one, for now
	deliver(t, e)
	if got := texts(tg.Take()); got != "" {
		t.Fatalf("tried again at once: %s", got)
	}
	e.DB.Exec(ctx, "update notification_outbox set next_at = next_at - interval '1 hour' where user_id = $1 and attempts = 0", e.User)
	forward(20 * time.Minute)
	deliver(t, e)
	deliver(t, e)
	if got := texts(tg.Take()); got != "Late · urgent|Late · low|Late · normal" {
		t.Fatalf("order: %s", got)
	}
	if h := getChannels(t, e).Health["telegram"]; h.Failing || h.Waiting != 0 || h.SentAt == nil || h.FailedAt == nil {
		t.Fatalf("health after %+v", h)
	}
	if told := bellTitles(t, e, kindFailed); len(told) != 0 {
		t.Fatalf("it all arrived: %v", told)
	}
}

// Retry-After holds the whole channel, for messages that never failed too, and no other channel.
func TestRetryAfterIsRespected(t *testing.T) {
	forward := setClock(t)
	phone, laptop := notifytest.NewBrowser(t, "web.push.apple.com"), notifytest.NewBrowser(t, "fcm.googleapis.com")
	e, svc, tg := phoneEnv(t, phone, laptop)
	subscribe(t, e, phone, "iPhone")
	subscribe(t, e, laptop, "Mac")
	telegramOn(t, e, tg)
	svc.Busy(phone, 600)
	tg.Fail(429, "Too Many Requests: retry after 300", 300)
	post(t, e, "", "", "one")
	deliver(t, e)
	svc.Answer(phone, 0)
	tg.Fail(0, "", 0)
	forward(4 * time.Minute)
	post(t, e, bell.Urgent, "", "two")
	deliver(t, e)
	got := svc.Take()
	if titles(got) != "one|two" || got[0].Endpoint != laptop.Endpoint || got[1].Endpoint != laptop.Endpoint || len(tg.Take()) != 0 {
		t.Fatalf("within the pause: %s", titles(got))
	}
	forward(2 * time.Minute)
	deliver(t, e)
	if got := texts(tg.Take()); got != "Late · two|one" && got != "two|one" {
		t.Fatalf("telegram after its pause: %s", got)
	}
	forward(5 * time.Minute)
	deliver(t, e)
	if got := svc.Take(); len(got) != 2 || got[0].Endpoint != phone.Endpoint || !strings.HasSuffix(got[0].Payload["title"], "two") {
		t.Fatalf("phone after its pause: %s", titles(got))
	}
}

// The process dies: before a send, the message goes out once; between the send
// and storing it, it goes out again and says so. It never goes missing.
func TestCrash(t *testing.T) {
	forward := setClock(t)
	phone := notifytest.NewBrowser(t, "web.push.apple.com")
	e, svc, tg := phoneEnv(t, phone)
	subscribe(t, e, phone, "iPhone")
	telegramOn(t, e, tg)

	post(t, e, bell.Urgent, "", "before the send")
	if err := enqueue(ctx, e.Deps); err != nil { // and no further
		t.Fatal(err)
	}
	deliver(t, e)
	deliver(t, e)
	if a, b := titles(svc.Take()), texts(tg.Take()); a != "before the send" || b != "before the send" {
		t.Fatalf("%q %q", a, b)
	}

	post(t, e, bell.Urgent, "", "after the send")
	if err := enqueue(ctx, e.Deps); err != nil {
		t.Fatal(err)
	}
	lanes, err := dueLanes(ctx, e.Deps)
	if err != nil || len(lanes) != 2 {
		t.Fatal(lanes, err)
	}
	for _, l := range lanes {
		u, err := readRecipient(ctx, e.Deps, l.user)
		if err != nil {
			t.Fatal(err)
		}
		to, _ := u.target(e.Deps, l)
		q, ok, err := take(ctx, e.Deps, l, false)
		if err != nil || !ok {
			t.Fatal(ok, err)
		}
		if err := transmit(ctx, e.Deps, to, q.message(e.Deps, l.channel, u.quiet, clock())); err != nil {
			t.Fatal(err)
		}
	}
	first := svc.Take()
	tg.Take()
	deliver(t, e)
	if n := len(svc.Take()) + len(tg.Take()); n != 0 {
		t.Fatalf("%d sent while another process may still have it", n)
	}
	forward(lease + time.Second)
	deliver(t, e)
	deliver(t, e)
	again, said := svc.Take(), tg.Take()
	if len(again) != 1 || again[0].Payload["tag"] != first[0].Payload["tag"] || len(said) != 1 || !strings.Contains(said[0]["text"].(string), "may be a repeat") {
		t.Fatalf("after the crash: %v %v", again, said)
	}

	// A service that takes messages and never answers is not sent copies for hours.
	post(t, e, bell.Urgent, "", "again and again")
	if err := enqueue(ctx, e.Deps); err != nil {
		t.Fatal(err)
	}
	e.DB.Exec(ctx, "update notification_outbox set maybe = $2 where user_id = $1 and state = 'queued'", e.User, maxMaybe)
	deliver(t, e)
	if n := len(svc.Take()) + len(tg.Take()); n != 0 {
		t.Fatalf("%d copies more", n)
	}
	if told := bellTitles(t, e, kindFailed); len(told) != 2 || !strings.Contains(told[0], "may have arrived") {
		t.Fatalf("told %v", told)
	}
}

// Too old to be of use: dropped by its urgency, said in the bell, and not news about the news.
func TestExpiry(t *testing.T) {
	forward := setClock(t)
	e, _, tg := phoneEnv(t)
	telegramOn(t, e, tg)
	tg.Fail(500, "Internal Server Error", 0)
	post(t, e, bell.Urgent, "", "close to liquidation")
	post(t, e, bell.Normal, "", "normal")
	post(t, e, bell.Low, "", "low")
	deliver(t, e)
	forward(7 * time.Hour)
	deliver(t, e)
	told := bellTitles(t, e, kindFailed)
	if len(told) != 1 || !strings.Contains(told[0], "on Telegram ~ The first: “close to liquidation”") {
		t.Fatalf("told %v", told)
	}
	tg.Fail(0, "", 0)
	forward(time.Hour)
	deliver(t, e)
	if got := texts(tg.Take()); got != "Late · normal|Late · low|Some notifications did not reach you on Telegram" && got != "Late · normal|Late · low|Late · Some notifications did not reach you on Telegram" {
		t.Fatalf("after: %s", got)
	}
	if h := getChannels(t, e).Health["telegram"]; h.Undelivered != 1 || h.Failing {
		t.Fatalf("health %+v", h)
	}
}

// A device its browser gave up is forgotten, a blocked bot turned off, and the
// channels left say so.
func TestEndedChannels(t *testing.T) {
	setClock(t)
	phone, laptop := notifytest.NewBrowser(t, "web.push.apple.com"), notifytest.NewBrowser(t, "fcm.googleapis.com")
	e, svc, tg := phoneEnv(t, phone, laptop)
	subscribe(t, e, phone, "iPhone, Safari")
	subscribe(t, e, laptop, "Mac, Chrome")
	telegramOn(t, e, tg)
	svc.Answer(phone, 404)
	tg.Refuse("Forbidden: bot was blocked by the user")
	post(t, e, "", "", "one")
	deliver(t, e)
	c := getChannels(t, e)
	if len(c.Push.Devices) != 1 || c.Push.Devices[0].Name != "Mac, Chrome" || c.Telegram.Enabled || c.Telegram.Error == nil {
		t.Fatalf("channels %+v", c)
	}
	told := bellTitles(t, e, kindStopped)
	slices.Sort(told)
	if len(told) != 2 || !strings.HasPrefix(told[0], "Notifications stopped on iPhone, Safari ~ One notification did not arrive.") ||
		!strings.HasPrefix(told[1], "Telegram notifications were turned off ~ One notification did not arrive.") {
		t.Fatalf("told %v", told)
	}
	svc.Take()
	deliver(t, e)
	if got := svc.Take(); len(got) != 2 || got[0].Endpoint != laptop.Endpoint {
		t.Fatalf("the laptop hears %s", titles(got))
	}
	if told := bellTitles(t, e, kindFailed); len(told) != 0 {
		t.Fatalf("said twice: %v", told)
	}
}

// Quiet hours hold a second try too; urgent ones go through when they may.
func TestQuietHoursHoldRetries(t *testing.T) {
	forward := setClock(t)
	e, _, tg := phoneEnv(t)
	telegramOn(t, e, tg)
	tg.Fail(500, "Internal Server Error", 0)
	post(t, e, "", "", "normal")
	post(t, e, bell.Urgent, "", "urgent")
	deliver(t, e)
	tg.Fail(0, "", 0)
	from := clock().UTC()
	if _, err := e.DB.Exec(ctx, `insert into notification_quiet (user_id, enabled, from_minute, to_minute, time_zone, urgent_through) values ($1, true, $2, $3, 'UTC', true)`,
		e.User, from.Hour()*60+from.Minute(), (from.Hour()*60+from.Minute()+120)%1440); err != nil {
		t.Fatal(err)
	}
	forward(2 * time.Minute)
	deliver(t, e)
	if got := texts(tg.Take()); got != "urgent" {
		t.Fatalf("in quiet hours: %s", got)
	}
	forward(2 * time.Hour)
	deliver(t, e)
	if got := texts(tg.Take()); got != "Late · normal" {
		t.Fatalf("after them: %s", got)
	}
}

// A new access token is told at once on every channel that is on: at night, and whatever the channel is set to send.
func TestANewAccessTokenGoesOutAnyway(t *testing.T) {
	setClock(t)
	e, _, tg := phoneEnv(t)
	telegramOn(t, e, tg)
	if w := e.Do("PUT", "/api/notifications/channels", `{"prefs":{"telegram":{"topics":["signals"]}}}`); w.Code != 200 {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	from := clock().UTC()
	if _, err := e.DB.Exec(ctx, `insert into notification_quiet (user_id, enabled, from_minute, to_minute, time_zone, urgent_through) values ($1, true, $2, $3, 'UTC', true)`,
		e.User, from.Hour()*60+from.Minute(), (from.Hour()*60+from.Minute()+120)%1440); err != nil {
		t.Fatal(err)
	}
	if _, err := bell.Post(ctx, e.DB, bell.Item{UserID: e.User, Kind: "access_token", Title: "New access token", Link: "/account"}); err != nil {
		t.Fatal(err)
	}
	deliver(t, e)
	if got := texts(tg.Take()); got != "New access token" {
		t.Errorf("sent %q", got)
	}
}

// One lane that hangs: the others go on, and so does the next pass; stopping
// the process gives it a moment and then lets go.
func TestHungLane(t *testing.T) {
	setClock(t)
	oldGrace := stopGrace
	stopGrace = 50 * time.Millisecond
	t.Cleanup(func() { stopGrace = oldGrace })
	e, _, tg := phoneEnv(t)
	telegramOn(t, e, tg)
	mail := hungMailer{make(chan struct{}, 1)}
	e.Mailer = mail
	if w := e.Do("PUT", "/api/notifications/channels", map[string]any{"email": true}); w.Code != 200 {
		t.Fatal(w.Body)
	}
	run, stop := context.WithCancel(ctx)
	s := newSender(e.Deps)
	arrived := func(want string) {
		t.Helper()
		post(t, e, "", "", want)
		if err := s.pass(run); err != nil {
			t.Fatal(err)
		}
		for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(5 * time.Millisecond) {
			if got := texts(tg.Take()); got == want {
				return
			} else if got != "" || time.Now().After(deadline) {
				t.Fatalf("%s: got %q", want, got)
			}
		}
	}
	arrived("one")
	<-mail.sending
	s.mu.Lock() // its telegram lane may still be putting itself away
	for s.busy[lane{e.User, "telegram", ""}] {
		s.mu.Unlock()
		time.Sleep(time.Millisecond)
		s.mu.Lock()
	}
	s.mu.Unlock()
	arrived("two")
	stop()
	if err := s.wait(); err != nil {
		t.Fatal(err)
	}
	var state string
	var maybe int
	if err := e.DB.QueryRow(ctx, "select state, maybe from notification_outbox where user_id = $1 and channel = 'email' and attempts > 0", e.User).Scan(&state, &maybe); err != nil || state != "queued" || maybe != 1 {
		t.Fatalf("%s %d %v", state, maybe, err)
	}
}

// failMailer fails until told otherwise.
type failMailer struct {
	mu   sync.Mutex
	err  error
	sent []string
}

func (f *failMailer) Send(_ context.Context, _ string, m notify.Message) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.err == nil {
		f.sent = append(f.sent, m.Title)
	}
	return f.err
}

// A channel turned off forgets what waited for it.
func TestOffForgetsTheQueue(t *testing.T) {
	forward := setClock(t)
	e := apptest.New(t, Register, apptest.Options{})
	mail := &failMailer{err: errors.New("dial tcp: no route")}
	e.Mailer = mail
	put := func(on bool) {
		t.Helper()
		if w := e.Do("PUT", "/api/notifications/channels", map[string]any{"email": on}); w.Code != 200 {
			t.Fatal(w.Body)
		}
	}
	put(true)
	post(t, e, "", "", "one")
	deliver(t, e)
	put(false)
	mail.err = nil
	forward(time.Minute)
	deliver(t, e)
	put(true)
	deliver(t, e)
	if len(mail.sent) != 0 {
		t.Fatalf("sent %v", mail.sent)
	}
}
