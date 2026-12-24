package arena

import (
	"math"
	"testing"

	"github.com/vincenttanjaya/Foretrade/api/internal/paper"
)

// Copied fills follow the account's rules: in a perp account they pay its fee
// and tie up margin, not cash, and closing the plan leaves nothing open.
func TestCopyIntoPerpAccount(t *testing.T) {
	e, a := copyEnv(t)
	if _, err := e.Paper.ResetTo(ctx, e.User, paper.ModePerp); err != nil {
		t.Fatal(err)
	}
	p := newCopy(t, e, a[0], .1, 1000)
	copyFill(t, e, a[0], 0, "buy", 5000)
	deliver(t, e)
	var notional, fee float64
	if err := e.DB.QueryRow(ctx, "select notional, fee from trades where ref_id = $1", p.ID).Scan(&notional, &fee); err != nil {
		t.Fatal(err)
	}
	if math.Abs(notional-500) > 1e-6 || math.Abs(fee-0.16) > 1e-6 { // 500 × 0.032%
		t.Fatalf("copied fill: %v fee %v", notional, fee)
	}
	pf, err := e.Paper.Portfolio(ctx, e.User)
	if err != nil || len(pf.Positions) != 1 || pf.Positions[0].Perp == nil {
		t.Fatalf("book: %+v %v", pf, err)
	}
	pos := pf.Positions[0]
	if want := pos.MarketValue / float64(pos.Perp.MaxLeverage); math.Abs(pf.Perp.MarginUsed-want) > 1e-6 {
		t.Fatalf("margin used %v, want %v", pf.Perp.MarginUsed, want)
	}
	if w := e.Do("POST", "/api/copy-plans/"+p.ID+"/stop", `{"closePositions":true}`); w.Code != 200 {
		t.Fatalf("close: %d %s", w.Code, w.Body)
	}
	if pf, err := e.Paper.Portfolio(ctx, e.User); err != nil || len(pf.Positions) != 0 || pf.Perp.MarginUsed != 0 {
		t.Fatalf("closed %+v %v", pf, err)
	}
}
