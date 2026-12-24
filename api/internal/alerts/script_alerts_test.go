package alerts

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/vincenttanjaya/Foretrade/api/internal/app"
	"github.com/vincenttanjaya/Foretrade/api/internal/app/apptest"
	"github.com/vincenttanjaya/Foretrade/api/internal/scriptalerts"
)

// A burst of script alerts reaches the inbox as ten emails and one that says
// there is more, whatever else it brings; with the choice off, as none.
func TestScriptAlertsDelivery(t *testing.T) {
	e := apptest.New(t, func(mux *http.ServeMux, d *app.Deps) {
		Register(mux, d)
		scriptalerts.Register(mux, mux, d)
	}, apptest.Options{})
	ctx, mail := context.Background(), &fakeMailer{}
	e.Mailer, e.AppURL = mail, "https://trade.test"
	if w := e.Do("PUT", "/api/notifications/channels", map[string]any{"email": true}); w.Code != 200 {
		t.Fatalf("email on: %d %s", w.Code, w.Body)
	}
	hook := func() string {
		t.Helper()
		return strings.TrimPrefix(apptest.JSON[struct{ URL string }](t, e.Do("POST", "/api/script-alerts/address", nil)).URL, "https://trade.test")
	}
	path := hook()
	send := func(from, to int) {
		t.Helper()
		for i := from; i < to; i++ {
			if w := e.DoAs(nil, "POST", path, fmt.Sprintf(`{"symbol":"NVDA","action":"buy","note":"SPAM %d"}`, i)); w.Code != 200 {
				t.Fatalf("alert %d: %d %s", i, w.Code, w.Body)
			}
		}
	}
	deliver := func() []string {
		t.Helper()
		var sent []string
		for range 4 { // passes, ten items each
			if err := Deliver(ctx, e.Deps); err != nil {
				t.Fatal(err)
			}
			sent = append(sent, mail.take()...)
		}
		return sent
	}

	send(0, 30)
	sent := deliver()
	alerts, more := 0, 0
	for _, m := range sent {
		if strings.Contains(m, "|Script alert: buy NVDA|") && strings.HasSuffix(m, "|https://trade.test/signals?tab=alerts") {
			alerts++
		} else if strings.Contains(m, "|More script alerts|") {
			more++
		}
		if strings.Contains(m, "SPAM") {
			t.Errorf("the message's own text in an email: %s", m)
		}
	}
	if alerts != 10 || more < 1 || more > 2 || len(sent) != alerts+more { // two when the clock hour turned meanwhile
		t.Fatalf("30 alerts: %d emails, %d one by one, %d more", len(sent), alerts, more)
	}
	send(30, 50)
	if again := deliver(); len(again) > 1 { // one only when the clock hour turned
		t.Fatalf("20 more in the same hour: %d emails", len(again))
	}

	// The bell lists them, unread.
	feed := apptest.JSON[struct {
		Items  []Notification
		Unread int
	}](t, e.Do("GET", "/api/notifications", nil))
	if feed.Unread < 11 || feed.Items[0].Link != "/signals?tab=alerts" {
		t.Errorf("bell: %d unread, %+v", feed.Unread, feed.Items[0])
	}

	// Off: a new hour's alerts are kept but not announced.
	if _, err := e.DB.Exec(ctx, "update script_signals set received_at = received_at - interval '2 hours'"); err != nil {
		t.Fatal(err)
	}
	deliver()
	if w := e.Do("PATCH", "/api/script-alerts/address", map[string]bool{"notify": false}); w.Code != 200 {
		t.Fatalf("notify off: %d", w.Code)
	}
	path = hook() // the choice outlives the address
	send(50, 55)
	if sent := deliver(); len(sent) != 0 {
		t.Fatalf("sent while off: %v", sent)
	}
}

// A followed strategy's change of side is a bell item, and so goes out by email.
func TestStrategySignalDelivery(t *testing.T) {
	e := apptest.New(t, Register, apptest.Options{})
	ctx, mail := context.Background(), &fakeMailer{}
	e.Mailer, e.AppURL = mail, "https://trade.test"
	if w := e.Do("PUT", "/api/notifications/channels", map[string]any{"email": true}); w.Code != 200 {
		t.Fatalf("email on: %d %s", w.Code, w.Body)
	}
	const id = "0b0e4c7e-5a39-4a7a-9d6c-0d5b1b1f7c11"
	if _, err := e.DB.Exec(ctx, `insert into strategy_flips (user_id, strategy_id, name, symbol, bar, was, side, price)
		values ($1, $2, 'NVDA SuperTrend', 'NVDA', '1h', 'flat', 'long', 180.5)`, e.User, id); err != nil {
		t.Fatal(err)
	}
	items, unread, err := feed(ctx, e.DB, e.User)
	if err != nil || unread != 1 || len(items) != 1 || items[0].Kind != "strategy_signal" || *items[0].Symbol != "NVDA" ||
		items[0].Title != "Signal: NVDA is now long" || items[0].Body != "NVDA SuperTrend · was flat · last 1h close $180.50 · nothing is ordered" ||
		items[0].Link != "/strategies/"+id {
		t.Fatalf("feed: %+v, %d unread, %v", items, unread, err)
	}
	if err := Deliver(ctx, e.Deps); err != nil {
		t.Fatal(err)
	}
	if sent := mail.take(); len(sent) != 1 || !strings.HasSuffix(sent[0], "|https://trade.test/strategies/"+id) {
		t.Fatalf("sent %v", sent)
	}
}
