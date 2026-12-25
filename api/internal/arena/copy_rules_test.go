package arena

import (
	"strings"
	"testing"

	rules "github.com/vincenttanjaya/Foretrade/api/internal/plan"
)

// A copy plan stops opening at the daily loss limit, says so, and still copies a sale.
func TestCopyObeysTheDailyLimit(t *testing.T) {
	e, a := copyEnv(t)
	guard := rules.New(e.DB, e.Market, e.Paper)
	e.Paper.Guard = guard
	p := newCopy(t, e, a[0], 1, 5000)
	copyFill(t, e, a[0], 0, "buy", 2000)
	deliver(t, e)
	held := copyBook(t, e, p.ID).positions["BTC"]
	if held == 0 {
		t.Fatal("nothing copied")
	}
	// The fee and slippage of that fill are a loss already.
	if _, err := guard.Save(ctx, e.User, "UTC", []rules.Rule{{Key: rules.DayLoss, Mode: rules.Stop, Value: 0.1, Unit: "usd"}}); err != nil {
		t.Fatal(err)
	}
	copyFill(t, e, a[0], 1, "buy", 1000)
	deliver(t, e)
	b := copyBook(t, e, p.ID)
	if b.positions["BTC"] != held || !strings.Contains(b.log[0].Text, "your limit is $0.10") {
		t.Fatalf("%v %+v", b.positions, b.log)
	}
	copyFill(t, e, a[0], 2, "sell", 1500)
	deliver(t, e)
	if got := copyBook(t, e, p.ID).positions["BTC"]; got >= held {
		t.Errorf("a sale was held up: %v of %v", got, held)
	}
}
