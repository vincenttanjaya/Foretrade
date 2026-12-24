package alerts

import (
	"strings"
	"testing"

	"github.com/vincenttanjaya/Foretrade/api/internal/app/apptest"
	"github.com/vincenttanjaya/Foretrade/api/internal/paper"
	"github.com/vincenttanjaya/Foretrade/api/internal/yahoo/yahootest"
)

// quoteKIA prices KIA, a listed stock without a perp here.
func quoteKIA(e *apptest.Env) {
	e.Yahoo.Set(yahootest.Daily("000270.KS", "KRW", 98_000, 100_000))
	e.Yahoo.SetFX("KRW", 0.0007)
}

// A limit order in a perp account keeps the leverage it was placed with; what
// the account's rules could never fill is refused when it is placed.
func TestPerpAccountAlerts(t *testing.T) {
	e := apptest.New(t, Register, apptest.Options{})
	quoteKIA(e)
	limit := `{"symbol":"NVDA","op":"below","price":200,"action":"buy","notional":700000,"leverage":%s}`
	if code, msg := errMsg(t, e, "POST", "/api/alerts", strings.Replace(limit, "%s", "10", 1)); code != 400 || !strings.Contains(msg, "standard rules") {
		t.Fatalf("leverage in a standard account: %d %s", code, msg)
	}
	if _, err := e.Paper.ResetTo(ctx, e.User, paper.ModePerp); err != nil {
		t.Fatal(err)
	}
	for body, want := range map[string]string{
		strings.Replace(limit, "%s", "21", 1):                                                            "leverage for NVDA must be a whole number from 1 to 20",
		`{"symbol":"KIA","op":"below","price":10,"action":"buy","notional":100}`:                         "KIA has no perpetual here",
		`{"symbol":"KIA","trigger":"schedule","every":"day","at":"13:00","action":"buy","notional":100}`: "KIA has no perpetual here",
		`{"symbol":"NVDA","op":"below","price":200,"leverage":5}`:                                        "leverage is only for a buy or sell.",
	} {
		if code, msg := errMsg(t, e, "POST", "/api/alerts", body); code != 400 || !strings.Contains(msg, want) {
			t.Errorf("%s: %d %q, want %q", body, code, msg, want)
		}
	}
	a := create(t, e, strings.Replace(limit, "%s", "15", 1))
	big := create(t, e, strings.Replace(strings.Replace(limit, "%s", "15", 1), "700000", "900000", 1))
	if a.Leverage == nil || *a.Leverage != 15 {
		t.Fatalf("created: %+v", a)
	}
	price(e, "xyz:NVDA", 199)
	if err := Check(ctx, e.Deps); err != nil {
		t.Fatal(err)
	}
	pf, _ := e.Paper.Portfolio(ctx, e.User)
	statuses := []Alert{load(t, e, a.ID), load(t, e, big.ID)}
	filled, failed := statuses[0], statuses[1]
	if filled.Status != "fired" { // whichever is checked first fills; together they need more than the account has
		filled, failed = failed, filled
	}
	if filled.Status != "fired" || failed.Status != "failed" || failed.Error == nil || *failed.Error != "Not enough margin when the alert fired." ||
		len(pf.Positions) != 1 || pf.Positions[0].Perp.Leverage != 15 {
		t.Fatalf("fired %+v, failed %+v, positions %+v", filled, failed, pf.Positions)
	}
}

// A workflow placed under standard rules on a stock without a perp says so when
// it runs after a reset into perp rules. A liquidation is a notification.
func TestPerpAccountWorkflowAndLiquidationNotice(t *testing.T) {
	e := apptest.New(t, Register, apptest.Options{})
	quoteKIA(e)
	s := create(t, e, `{"symbol":"KIA","trigger":"schedule","every":"day","at":"13:00","action":"buy","notional":100}`)
	if _, err := e.Paper.ResetTo(ctx, e.User, paper.ModePerp); err != nil {
		t.Fatal(err)
	}
	if _, err := e.DB.Exec(ctx, "update alerts set next_run_at = now() - interval '1 minute' where id = $1", s.ID); err != nil {
		t.Fatal(err)
	}
	if err := runSchedules(ctx, e.Deps); err != nil {
		t.Fatal(err)
	}
	var status, msg string
	if err := e.DB.QueryRow(ctx, "select status, coalesce(error, '') from alert_runs where alert_id = $1", s.ID).Scan(&status, &msg); err != nil ||
		status == "ok" || !strings.Contains(msg, "KIA has no perpetual here") {
		t.Fatalf("run: %q %q %v", status, msg, err)
	}
	if _, err := e.DB.Exec(ctx, `insert into trades (user_id, symbol, side, qty, price, notional, fee, realized_pnl, source, note)
		values ($1, 'NVDA', 'sell', 10, 200, 2000, 0.64, -100, 'liquidation', 'Liquidated')`, e.User); err != nil {
		t.Fatal(err)
	}
	notices, _, err := feed(ctx, e.DB, e.User)
	if err != nil {
		t.Fatal(err)
	}
	for _, n := range notices {
		if n.Kind == "liquidation" && n.Title == "Liquidated · NVDA" && n.Symbol != nil && *n.Symbol == "NVDA" {
			return
		}
	}
	t.Fatalf("no liquidation notice in %+v", notices)
}
