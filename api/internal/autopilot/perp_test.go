package autopilot

import (
	"strings"
	"testing"

	"github.com/vincenttanjaya/Foretrade/api/internal/app/apptest"
	"github.com/vincenttanjaya/Foretrade/api/internal/paper"
	"github.com/vincenttanjaya/Foretrade/api/internal/strategy"
)

// In a perp account the autopilot's own books carry the perp fee, and its
// round trip still adds up to its realized P&L.
func TestStepPerpFees(t *testing.T) {
	e := apptest.New(t, Register, apptest.Options{})
	if _, err := e.Paper.ResetTo(ctx, e.User, paper.ModePerp); err != nil {
		t.Fatal(err)
	}
	p := deployed(t, e, spec(func(s *strategy.Spec) { s.LongExit, s.StopLossPct, s.TakeProfitPct = always(), 5, 10 }), 10_000, 20)
	in := mustStep(t, e, p, bar1)
	out := mustStep(t, e, p, bar2)
	if len(in) != 1 || len(out) != 1 || !near(in[0].Fee, 5000*0.00032) {
		t.Fatalf("fills %+v %+v", in, out)
	}
	if want := -in[0].Fee + in[0].Qty*(out[0].Price-in[0].Price) - out[0].Fee; !near(p.Realized, want) {
		t.Fatalf("realized %v, want %v", p.Realized, want)
	}
}

func TestDeployNeedsAPerp(t *testing.T) {
	e := apptest.New(t, Register, apptest.Options{})
	if _, err := e.Paper.ResetTo(ctx, e.User, paper.ModePerp); err != nil {
		t.Fatal(err)
	}
	body := func(symbol string) map[string]any {
		id := saved(t, e, spec(func(s *strategy.Spec) { s.Symbol = symbol }))
		return map[string]any{"strategyId": id, "allocationUsd": 5000, "maxDrawdownPct": 10, "stopLossPct": 5, "takeProfitPct": 10}
	}
	w := e.Do("POST", "/api/autopilots", body("KIA"))
	if w.Code != 400 || !strings.Contains(w.Body.String(), "KIA has no perpetual here") {
		t.Fatalf("deploy KIA: %d %s", w.Code, w.Body)
	}
	if w := e.Do("POST", "/api/autopilots", body("SOL")); w.Code != 201 {
		t.Fatalf("deploy SOL: %d %s", w.Code, w.Body)
	}
}
