package watchdog

import (
	"bytes"
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/vincenttanjaya/Foretrade/api/internal/app"
	"github.com/vincenttanjaya/Foretrade/api/internal/app/apptest"
	"github.com/vincenttanjaya/Foretrade/api/internal/market"
	"github.com/vincenttanjaya/Foretrade/api/internal/store/storetest"
)

var ctx = context.Background()

func TestMissed(t *testing.T) {
	from := time.Date(2026, 7, 1, 12, 5, 0, 0, time.UTC)
	to := from.Add(2 * time.Hour)
	bar := func(clock string, lo, hi float64) market.Candle {
		at, _ := time.Parse(time.DateTime, "2026-07-01 "+clock+":00")
		return market.Candle{T: at.Unix(), L: lo, H: hi}
	}
	charts := map[string][]market.Candle{
		"BTC": {bar("12:00", 1, 999), bar("12:15", 95, 105), bar("13:45", 90, 100), bar("14:00", 1, 999)}, // the first and last are only partly in the gap
		"ETH": {bar("13:30", 1, 999)},                                                                     // starts too late to say
		"SOL": {bar("11:00", 50, 60)},                                                                     // closed all through
	}
	got := missed([]level{{"u", "BTC", "above", 105}, {"u", "BTC", "above", 106}, {"u", "BTC", "below", 90}, {"u", "BTC", "below", 89}, {"u", "ETH", "above", 5},
		{"u", "SOL", "below", 55}, {"u", "XRP", "below", .5}}, charts, from, to)
	if !slices.Equal(got.names, []string{"BTC above $105.00", "BTC below $90.00"}) || got.unknown != 2 {
		t.Fatalf("%+v", got)
	}
}

func TestGapBody(t *testing.T) {
	const start = "Alerts, stops and schedules were not checked in that time."
	for want, got := range map[string]string{
		start: gapBody(touches{}, 0, false, false),
		start + " On the charts, no price alert was reached and missed.":                                        gapBody(touches{}, 3, false, false),
		start + " On the charts, no price alert was reached and missed. For one price alert that is not known.": gapBody(touches{unknown: 1}, 3, false, false),
		start + " For 3 price alerts that is not known. Check your real positions where you hold them.":         gapBody(touches{unknown: 3}, 3, false, true),
		start + " Prices reached these alerts and came back, so they did not go off: a, b, c, d, e and 2 more.": gapBody(touches{names: strings.Split("abcdefg", "")}, 7, false, false),
		start + " Paper stops passed meanwhile fill at the price now, not at the stop.":                         gapBody(touches{}, 0, true, false),
	} {
		if got != want {
			t.Errorf("%q, want %q", got, want)
		}
	}
}

func TestAliveMessage(t *testing.T) {
	const down = "If this message stops coming, Foretrade or the machine it runs on is down."
	for _, c := range []struct {
		n           watched
		behind      []string
		title, body string
	}{
		{watched{}, nil, "Foretrade is running, with nothing to watch", down},
		{watched{real: 1, paper: 2, alerts: 1}, nil, "Foretrade is running, watching 1 real position, 2 paper positions, 1 alert", down},
		{watched{real: 1, unread: []string{"Main"}}, nil, "Foretrade is running, watching 1 real position",
			"These accounts could not be read, so what they hold may have changed: Main. " + down},
		{watched{paper: 1}, []string{"paper stops", "price alerts"}, "Foretrade is running, but not everything works",
			"Not being checked right now: paper stops, price alerts. You have 1 paper position. " + down},
	} {
		if title, body := c.n.message(c.behind); title != c.title || body != c.body {
			t.Errorf("%+v:\n%s\n%s", c.n, title, body)
		}
	}
}

// dog is a watchdog at a clock the test moves, whose checks have all just worked.
func dog(t *testing.T, heartbeatURL string) (e *apptest.Env, w *Dog, forward func(time.Duration), work func()) {
	e = apptest.New(t, func(*http.ServeMux, *app.Deps) {}, apptest.Options{})
	now := time.Now().UTC().Truncate(time.Second)
	clock := func() time.Time { return now }
	e.Pulse = app.NewPulse(clock, Checks...)
	w = New(e.Deps, heartbeatURL)
	w.now, w.booted = clock, now
	work = func() {
		for _, c := range Checks {
			e.Pulse.Mark(c)
		}
	}
	work()
	return e, w, func(d time.Duration) { now = now.Add(d) }, work
}

func items(t *testing.T, e *apptest.Env, user, kind string) (out []string) {
	t.Helper()
	rows, err := e.DB.Query(ctx, "select title || ' ~ ' || body from bell_items where user_id = $1 and kind = $2 order by at", user, kind)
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

func look(t *testing.T, w *Dog) {
	t.Helper()
	if err := w.look(ctx); err != nil {
		t.Fatal(err)
	}
}

// A first start and a quick restart are no news. An outage is one item for each
// user with something at stake, said again by no later look, and by no second process.
func TestGap(t *testing.T) {
	e, w, forward, work := dog(t, "")
	idle, off := storetest.User(t, e.DB), storetest.User(t, e.DB)
	for _, sql := range []string{"insert into positions (user_id, symbol, qty, avg_price) values ($1, 'BTC', 1, 100)",
		"insert into alerts (user_id, symbol, op, price, created_at) values ($1, 'ETH', 'above', 1e9, now() - interval '1 day')"} {
		for _, user := range []string{e.User, off} {
			if _, err := e.DB.Exec(ctx, sql, user); err != nil {
				t.Fatal(err)
			}
		}
	}
	e.DB.Exec(ctx, "update users set disabled_at = now() where id = $1", off)
	look(t, w)
	forward(4 * time.Minute)
	work()
	look(t, w)
	if got := items(t, e, e.User, "server_gap"); len(got) != 0 {
		t.Fatalf("a restart: %v", got)
	}

	forward(3 * time.Hour)
	w.booted = w.now() // a new process
	again := New(e.Deps, "")
	again.now, again.booted = w.now, w.booted
	look(t, w) // its checks have not worked yet: Pulse is this test's, so they are 3 hours behind
	if got := items(t, e, e.User, "server_gap"); len(got) != 0 {
		t.Fatalf("before anything works: %v", got)
	}
	work()
	look(t, w)
	look(t, again)
	forward(time.Minute)
	work()
	look(t, w)
	got := items(t, e, e.User, "server_gap")
	if len(got) != 1 || !strings.HasPrefix(got[0], "Foretrade was off from ") || !strings.Contains(got[0], "no price alert was reached") || !strings.Contains(got[0], "Paper stops") {
		t.Fatalf("after an outage: %v", got)
	}
	if n := len(items(t, e, idle, "server_gap")) + len(items(t, e, off, "server_gap")); n != 0 {
		t.Fatalf("%d items for users with nothing at stake", n)
	}

	// Up all along, and the checks failed.
	forward(20 * time.Minute)
	look(t, w)
	work()
	look(t, w)
	if got := items(t, e, e.User, "server_gap"); len(got) != 2 || !strings.HasPrefix(got[1], "Foretrade was not checking from ") {
		t.Fatalf("after a stall: %v", got)
	}
}

// The daily message: off by default, once a day in the morning, never for a morning before it was asked for.
func TestAlive(t *testing.T) {
	e, w, _, _ := dog(t, "")
	day := time.Now().UTC().Truncate(24*time.Hour).AddDate(0, 0, 2)
	at := func(h, m int) {
		w.now = func() time.Time { return day.Add(time.Duration(h)*time.Hour + time.Duration(m)*time.Minute) }
		if err := w.alive(ctx, nil); err != nil {
			t.Fatal(err)
		}
	}
	count := func() int { return len(items(t, e, e.User, "alive")) }
	at(8, 0)
	if count() != 0 {
		t.Fatal("nobody asked")
	}
	if _, err := e.DB.Exec(ctx, "insert into notification_alive (user_id, since) values ($1, $2)", e.User, day.Add(9*time.Hour)); err != nil {
		t.Fatal(err)
	}
	at(10, 0)
	if count() != 0 {
		t.Fatal("asked after today's")
	}
	day = day.AddDate(0, 0, 1)
	if at(7, 59); count() != 0 {
		t.Fatal("too early")
	}
	at(8, 1)
	at(8, 2)
	if count() != 1 {
		t.Fatalf("%d on the first morning", count())
	}
	day = day.AddDate(0, 0, 1)
	if at(15, 0); count() != 1 {
		t.Fatal("too late in the day to say")
	}
	if _, err := e.DB.Exec(ctx, "insert into notification_quiet (user_id, enabled, from_minute, to_minute, time_zone, urgent_through) values ($1, true, 1380, 390, 'Asia/Jakarta', true)", e.User); err != nil {
		t.Fatal(err)
	}
	day = day.AddDate(0, 0, 1)
	if at(-1, 29); count() != 1 { // 06:29 in Jakarta
		t.Fatal("within quiet hours")
	}
	if at(-1, 31); count() != 2 {
		t.Fatal("not as quiet hours end")
	}
}

// The heartbeat goes out every few minutes, only while the checks work, with
// nothing in it, and its address never reaches the log.
func TestHeartbeat(t *testing.T) {
	var got []*http.Request
	status := 200
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = append(got, r)
		w.Header().Set("Location", "/elsewhere")
		w.WriteHeader(status)
	}))
	defer srv.Close()
	var logs bytes.Buffer
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, nil)))
	defer slog.SetDefault(old)

	_, w, forward, work := dog(t, srv.URL+"/secret-uuid")
	look(t, w)
	forward(2 * time.Minute)
	work()
	look(t, w)
	if len(got) != 1 || got[0].Method != "GET" || got[0].URL.Path != "/secret-uuid" || got[0].URL.RawQuery != "" || got[0].ContentLength > 0 || got[0].UserAgent() != "Foretrade" {
		t.Fatalf("%d beats: %+v", len(got), got)
	}
	forward(4 * time.Minute)
	work()
	look(t, w)
	if len(got) != 2 {
		t.Fatalf("%d beats after 6 minutes", len(got))
	}
	forward(6 * time.Minute) // nothing worked
	look(t, w)
	if len(got) != 2 {
		t.Fatal("a beat while nothing is being checked")
	}
	for _, status = range []int{302, 500} {
		forward(6 * time.Minute)
		work()
		look(t, w)
	}
	srv.Close()
	forward(6 * time.Minute)
	work()
	look(t, w)
	if len(got) != 4 {
		t.Fatalf("%d requests: a redirect was followed", len(got))
	}
	if s := logs.String(); strings.Contains(s, "secret-uuid") || strings.Count(s, "HEARTBEAT_URL was not reached") != 1 || !strings.Contains(s, "checks are not working") {
		t.Fatalf("log:\n%s", s)
	}
}
