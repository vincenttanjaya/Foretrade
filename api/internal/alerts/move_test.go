package alerts

import (
	"strings"
	"testing"

	"github.com/vincenttanjaya/Foretrade/api/internal/app/apptest"
	"github.com/vincenttanjaya/Foretrade/api/internal/store/storetest"
)

// PATCH moves an active price alert in one write (fake SOL $200): a notify
// alert turns round when its level crosses the price, an order never does.
func TestMove(t *testing.T) {
	e := apptest.New(t, Register, apptest.Options{})
	a := create(t, e, `{"symbol":"SOL","op":"below","price":180,"note":"support"}`)
	move := func(id, body string) Alert {
		t.Helper()
		w := e.Do("PATCH", "/api/alerts/"+id, body)
		if w.Code != 200 {
			t.Fatalf("move %s: %d %s", body, w.Code, w.Body)
		}
		return apptest.JSON[struct{ Alert Alert }](t, w).Alert
	}
	if m := move(a.ID, `{"price":175.5}`); *m.Price != 175.5 || *m.Op != "below" || m.Note != "support" || m.Status != "active" || !m.CreatedAt.Equal(a.CreatedAt) {
		t.Fatalf("moved: %+v", m)
	}
	if m := move(a.ID, `{"price":220}`); *m.Price != 220 || *m.Op != "above" {
		t.Fatalf("turned round: %+v", m)
	}

	order := create(t, e, `{"symbol":"SOL","op":"below","price":190,"action":"buy","notional":100,"stopLoss":180,"takeProfit":240}`)
	if m := move(order.ID, `{"price":185}`); *m.Price != 185 || *m.Op != "below" || *m.Notional != 100 || *m.StopLoss != 180 {
		t.Fatalf("order moved: %+v", m)
	}
	for body, want := range map[string]string{
		`{"price":210}`: "SOL is already below $210.00 (now $200.00).",             // a limit buy stays one
		`{"price":175}`: "For a long, the stop must be below the price ($175.00).", // under its own stop
		`{"price":0}`:   "price must be a positive number.",
	} {
		if code, msg := errMsg(t, e, "PATCH", "/api/alerts/"+order.ID, body); code != 400 || !strings.Contains(msg, want) {
			t.Errorf("%s: %d %q, want %q", body, code, msg, want)
		}
	}
	if got := load(t, e, order.ID); *got.Price != 185 {
		t.Fatalf("a refused move changed the order: %+v", got)
	}

	// Another user's, an unknown one, a schedule and a cancelled one.
	other := e.Session(storetest.User(t, e.DB))
	if w := e.DoAs(other, "PATCH", "/api/alerts/"+a.ID, `{"price":170}`); w.Code != 404 {
		t.Fatalf("another user's alert: %d %s", w.Code, w.Body)
	}
	if w := e.Do("PATCH", "/api/alerts/nope", `{"price":170}`); w.Code != 404 {
		t.Fatalf("unknown alert: %d", w.Code)
	}
	schedule := create(t, e, `{"symbol":"SOL","trigger":"schedule","every":"day","at":"09:00"}`)
	if code, msg := errMsg(t, e, "PATCH", "/api/alerts/"+schedule.ID, `{"price":170}`); code != 400 || msg != "Only a price alert has a level to move." {
		t.Fatalf("schedule: %d %q", code, msg)
	}
	if w := e.Do("DELETE", "/api/alerts/"+a.ID, nil); w.Code != 204 {
		t.Fatalf("cancel: %d", w.Code)
	}
	if w := e.Do("PATCH", "/api/alerts/"+a.ID, `{"price":170}`); w.Code != 409 {
		t.Fatalf("cancelled alert: %d %s", w.Code, w.Body)
	}
	if got := load(t, e, a.ID); *got.Price != 220 {
		t.Fatalf("moved after all: %+v", got)
	}
}

// A listed stock's alert moves in its own currency.
func TestMoveLocalCurrency(t *testing.T) {
	e := apptest.New(t, Register, apptest.Options{})
	sgd(e, 36, 30, 40, 36)
	e.Yahoo.SetFX("SGD", 0.8)
	a := create(t, e, `{"symbol":"DBS","op":"below","price":25,"currency":"SGD"}`)
	w := e.Do("PATCH", "/api/alerts/"+a.ID, `{"price":38}`)
	m := apptest.JSON[struct{ Alert Alert }](t, w).Alert
	if w.Code != 200 || *m.Price != 38 || *m.Op != "above" || m.Currency == nil || *m.Currency != "SGD" {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
}

// An order, a step of a staged entry too, keeps the exits it carries: its level can't pass one of them. One whose time is
// up doesn't move.
func TestMoveCarriedExits(t *testing.T) {
	e := apptest.New(t, Register, apptest.Options{})
	order := create(t, e, `{"symbol":"SOL","op":"below","price":180,"action":"buy","notional":100,"stopLoss":160,"exits":{"targets":[{"price":190,"sharePct":50}]}}`)
	if code, msg := errMsg(t, e, "PATCH", "/api/alerts/"+order.ID, `{"price":195}`); code != 400 || !strings.Contains(msg, "every target must be above the price ($195.00)") {
		t.Fatalf("past its target: %d %q", code, msg)
	}
	w := e.Do("PATCH", "/api/alerts/"+order.ID, `{"price":185}`)
	m := apptest.JSON[struct{ Alert Alert }](t, w).Alert
	if w.Code != 200 || *m.Price != 185 || m.Exits == nil || len(m.Exits.Targets) != 1 || m.Exits.Targets[0].Price != 190 {
		t.Fatalf("moved: %d %s", w.Code, w.Body)
	}

	w = e.Do("POST", "/api/alerts/staged", `{"symbol":"SOL","side":"buy","from":190,"to":150,"steps":3,"notional":300,"stopLoss":140,"exits":{"targets":[{"price":195,"sharePct":50}]}}`)
	if w.Code != 201 {
		t.Fatalf("staged: %d %s", w.Code, w.Body)
	}
	first := apptest.JSON[struct{ Alerts []Alert }](t, w).Alerts[0]
	if w := e.Do("PATCH", "/api/alerts/"+first.ID, `{"price":188}`); w.Code != 200 {
		t.Fatalf("a step: %d %s", w.Code, w.Body)
	}
	if code, msg := errMsg(t, e, "PATCH", "/api/alerts/"+first.ID, `{"price":197}`); code != 400 || !strings.Contains(msg, "every target") {
		t.Fatalf("a step past the target: %d %q", code, msg)
	}

	if _, err := e.DB.Exec(t.Context(), "update alerts set expires_at = now() - interval '1 second' where id = $1", order.ID); err != nil {
		t.Fatal(err)
	}
	if w := e.Do("PATCH", "/api/alerts/"+order.ID, `{"price":181}`); w.Code != 409 {
		t.Fatalf("expired order: %d %s", w.Code, w.Body)
	}
}
