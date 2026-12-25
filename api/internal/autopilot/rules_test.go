package autopilot

import (
	"strings"
	"testing"

	"github.com/vincenttanjaya/Foretrade/api/internal/app/apptest"
	"github.com/vincenttanjaya/Foretrade/api/internal/paper"
	"github.com/vincenttanjaya/Foretrade/api/internal/plan"
	"github.com/vincenttanjaya/Foretrade/api/internal/strategy"
)

// The daily loss limit keeps an autopilot from opening, never from closing:
// a flip gives up its new side and still ends the old one.
func TestDailyLimitSkipsEntriesOnly(t *testing.T) {
	e := apptest.New(t, Register, apptest.Options{})
	guard := func() *plan.Service {
		s := plan.New(e.DB, e.Market, e.Paper)
		e.Paper.Guard = s
		return s
	}
	rules := []plan.Rule{{Key: plan.DayLoss, Mode: plan.Stop, Value: 100, Unit: "usd"}, {Key: plan.StopRequired, Mode: plan.Stop}}
	if _, err := guard().Save(ctx, e.User, "UTC", rules); err != nil {
		t.Fatal(err)
	}
	p := deployed(t, e, spec(func(s *strategy.Spec) { s.ShortEntry = always() }), 10_000, 90)
	if in := mustStep(t, e, p, bar1); len(in) != 1 { // a required stop is not the autopilot's rule
		t.Fatalf("entry: %+v %+v", in, p.Log)
	}
	used := 10_000.0
	if _, _, err := e.Paper.Order(ctx, e.User, paper.OrderRequest{Symbol: "BTC", Side: "buy", Notional: &used, StopLoss: new(50_000.0)}); err != nil {
		t.Fatal(err)
	}
	e.Binance.SetPrice("BTCUSDT", 95_000) // 500 down today
	fresh(e)
	guard()
	out := mustStep(t, e, p, bar2)
	if len(out) != 1 || out[0].Side != "sell" || p.Qty != 0 {
		t.Fatalf("flip under a hit limit: %+v, books %+v", out, p)
	}
	said := false
	for _, l := range p.Log {
		said = said || strings.HasPrefix(l.Text, "Entry skipped: You are down $5") && strings.Contains(l.Text, "your limit is $100")
	}
	if !said {
		t.Errorf("log %+v", p.Log)
	}
}
