package alerts

import (
	"strings"
	"testing"

	"github.com/vincenttanjaya/Foretrade/api/internal/app/apptest"
	"github.com/vincenttanjaya/Foretrade/api/internal/paper"
)

// said is every stored answer as "pct note-of-its-trade".
func said(t *testing.T, e *apptest.Env) string {
	t.Helper()
	rows, err := e.DB.Query(ctx, "select s.pct || ' ' || t.note from trade_sure s join trades t on s.trade_id = 'p_' || t.id where s.user_id = $1 order by s.id", e.User)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var x string
		if err := rows.Scan(&x); err != nil {
			t.Fatal(err)
		}
		out = append(out, x)
	}
	return strings.Join(out, ", ")
}

func sure(body, pct string) string { return strings.TrimSuffix(body, "}") + `,"sure":` + pct + `}` }

func TestOrdersThatWaitCarryTheAnswer(t *testing.T) {
	t.Run("a pair: the one that fills brings its own", func(t *testing.T) {
		e := apptest.New(t, Register, apptest.Options{})
		list := oco(t, e, sure(dip, "60"), sure(breakout, "80"))
		if *list[0].Sure != 60 || *load(t, e, list[1].ID).Sure != 80 || said(t, e) != "" {
			t.Fatalf("%+v", list)
		}
		price(e, "SOLUSDT", 211)
		check(t, e)
		price(e, "SOLUSDT", 180)
		check(t, e)
		if got := said(t, e); got != "80 Alert: SOL above $210.00" {
			t.Fatal(got)
		}
	})
	t.Run("steps: only the one that opens the position", func(t *testing.T) {
		e := apptest.New(t, Register, apptest.Options{})
		got := stage(t, e, `{"symbol":"SOL","side":"buy","now":true,"to":170,"steps":4,"notional":8000,"sure":70}`)
		if said(t, e) != "70 Step 1 of 4" || *got.Alerts[2].Sure != 70 {
			t.Fatal(said(t, e))
		}
		price(e, "SOLUSDT", 165)
		check(t, e)
		if n := len(tradeIDs(t, e)); n != 4 || said(t, e) != "70 Step 1 of 4" {
			t.Fatalf("%d trades, %q", n, said(t, e))
		}
	})
	t.Run("steps: the first one cancelled, the second opens", func(t *testing.T) {
		e := apptest.New(t, Register, apptest.Options{})
		list := stage(t, e, `{"symbol":"SOL","side":"buy","from":195,"to":165,"steps":4,"notional":4000,"sure":40}`).Alerts
		if w := e.Do("DELETE", "/api/alerts/"+list[0].ID, nil); w.Code != 204 {
			t.Fatal(w.Code, w.Body)
		}
		price(e, "SOLUSDT", 160)
		check(t, e)
		if got := said(t, e); got != "40 Alert: SOL below $185.00 · step 2 of 4" {
			t.Fatal(got)
		}
	})
	t.Run("an order into a position that is already there", func(t *testing.T) {
		e := apptest.New(t, Register, apptest.Options{})
		create(t, e, sure(dip, "90"))
		if _, _, err := e.Paper.Order(ctx, e.User, paper.OrderRequest{Symbol: "SOL", Side: "buy", Notional: new(500.0), Source: "autopilot"}); err != nil {
			t.Fatal(err)
		}
		price(e, "SOLUSDT", 189)
		check(t, e)
		if n := len(tradeIDs(t, e)); n != 2 || said(t, e) != "" {
			t.Fatalf("%d trades, %q", n, said(t, e))
		}
	})
	t.Run("the same order twice", func(t *testing.T) {
		e := apptest.New(t, Register, apptest.Options{})
		body := strings.TrimSuffix(dip, "}") + `,"proposalId":"6f0f1f1e-3d55-4c53-9b1c-6a3f0c1d2e3f"}`
		a := create(t, e, sure(body, "50"))
		if code, msg := errMsg(t, e, "POST", "/api/alerts", sure(body, "90")); code != 409 || msg != "This alert was already set." || *load(t, e, a.ID).Sure != 50 {
			t.Fatalf("%d %s", code, msg)
		}
	})
	t.Run("moving the level keeps it", func(t *testing.T) {
		e := apptest.New(t, Register, apptest.Options{})
		a := create(t, e, sure(dip, "50"))
		if w := e.Do("PATCH", "/api/alerts/"+a.ID, `{"price":188}`); w.Code != 200 || *load(t, e, a.ID).Sure != 50 {
			t.Fatal(w.Code, w.Body)
		}
	})
	t.Run("refused", func(t *testing.T) {
		e := apptest.New(t, Register, apptest.Options{})
		for body, want := range map[string]string{
			sure(dip, "55"): "sure must be 30",
			`{"symbol":"SOL","op":"below","price":190,"sure":50}`:                                                             "takes sure",
			`{"symbol":"SOL","trigger":"schedule","every":"day","at":"08:00","action":"buy","notional":100,"sure":50}`:        "takes sure",
			`{"symbol":"SOL","trigger":"drawdown","drawdownPct":90,"action":"sell","source":"manual","sellPct":50,"sure":50}`: "",
		} {
			if code, msg := errMsg(t, e, "POST", "/api/alerts", body); code != 400 || !strings.Contains(msg, want) {
				t.Errorf("%s: %d %q", body, code, msg)
			}
		}
	})
}
