package plan

import (
	"testing"

	"github.com/vincenttanjaya/Foretrade/api/internal/paper"
)

// Adding to a position keeps its target, so the check before the order must
// not ask for one the engine doesn't miss.
func TestCheckCountsTheTargetHeld(t *testing.T) {
	r := newRig(t, "perp")
	r.rules(Rule{Key: RewardRisk, Mode: Stop, Value: 2})
	price, err := r.market.Price(t.Context(), "BTC")
	if err != nil {
		t.Fatal(err)
	}
	stop, target, usd := price*0.95, price*1.15, 5_000.0
	for name, req := range map[string]paper.OrderRequest{
		"one target": {TakeProfit: &target},
		"scaled out": {Exits: &paper.ExitPlan{Targets: []paper.ExitTarget{{Price: price * 1.12, SharePct: 50}, {Price: price * 1.18, SharePct: 50}}}},
	} {
		req.Symbol, req.Side, req.Notional, req.StopLoss, req.ByHand = "BTC", "buy", &usd, &stop, true
		if _, _, err := r.paper.Order(t.Context(), r.user, req); err != nil {
			t.Fatal(name, err)
		}
		got, err := r.CheckOrder(t.Context(), r.user, OrderCheck{Symbol: "BTC", Side: "buy", Notional: &usd})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := r.order("buy", "BTC", usd, nil); err != nil || got.Level != OK {
			t.Errorf("%s: the check says %+v, the engine %v", name, got.Verdict, err)
		}
		// Turned over, nothing of it is kept.
		most := 50_000.0
		if got, err = r.CheckOrder(t.Context(), r.user, OrderCheck{Symbol: "BTC", Side: "sell", Notional: &most}); err != nil || got.Level != Blocked {
			t.Errorf("%s, turned over: %+v %v", name, got.Verdict, err)
		}
		if _, _, err := r.paper.Close(t.Context(), r.user, "BTC", "manual"); err != nil {
			t.Fatal(err)
		}
	}
}
