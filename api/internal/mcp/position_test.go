package mcp

import (
	"strings"
	"testing"

	"github.com/vincenttanjaya/Foretrade/api/internal/paper"
)

// What a paper position's numbers are not good for is said beside them.
func TestPaperPositionSaysWhatDoesNotHold(t *testing.T) {
	at := func(qty, liquidation, stop float64) paper.Position {
		return paper.Position{Symbol: "NVDA", Qty: qty, AvgPrice: 100, MarkPrice: 100, StopLoss: &stop, Perp: &paper.PerpPosition{Leverage: 10, LiquidationPrice: &liquidation}}
	}
	for name, c := range map[string]struct {
		p    paper.Position
		late bool
	}{"a stop in time": {at(10, 90, 95), false}, "a stop too late": {at(10, 90, 85), true}, "a short's in time": {at(-10, 110, 105), false}, "a short's too late": {at(-10, 110, 112), true}} {
		note, _ := paperPosition(c.p)["stop_note"].(string)
		result := resultAt(paper.Portfolio{}, c.p, c.p.StopLoss)
		if strings.Contains(note, "Liquidation comes before") != c.late {
			t.Errorf("%s: %q", name, note)
		}
		if shown := stopResult(paper.Portfolio{}, c.p); (shown == nil) != c.late || !c.late && *shown != *result {
			t.Errorf("%s: the result at the stop is %v", name, shown)
		}
	}
	p := at(10, 90, 95)
	if x := paperPosition(p); x["price_note"] != nil {
		t.Errorf("a live price is called old: %v", x)
	}
	if p.Stopped = true; paperPosition(p)["price_note"] == nil {
		t.Error("an old price passes for a live one")
	}
}
