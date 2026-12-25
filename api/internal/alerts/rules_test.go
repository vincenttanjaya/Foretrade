package alerts

import (
	"strings"
	"testing"

	"github.com/vincenttanjaya/Foretrade/api/internal/app/apptest"
	"github.com/vincenttanjaya/Foretrade/api/internal/plan"
)

// An alert's order answers to the user's stop-me rules like one sent by hand,
// and says which one refused it.
func TestAnAlertOrderObeysTheRules(t *testing.T) {
	e := apptest.New(t, Register, apptest.Options{})
	guard := func() *plan.Service {
		s := plan.New(e.DB, e.Market, e.Paper)
		e.Paper.Guard = s
		return s
	}
	if _, err := guard().Save(ctx, e.User, "Asia/Jakarta", []plan.Rule{{Key: plan.StopRequired, Mode: plan.Stop}}); err != nil {
		t.Fatal(err)
	}
	bare := create(t, e, `{"symbol":"SOL","op":"below","price":190,"action":"buy","notional":1000}`)
	safe := create(t, e, `{"symbol":"SOL","op":"below","price":189,"action":"buy","notional":1000,"stopLoss":180}`)
	price(e, "SOLUSDT", 189)
	guard()
	if err := Check(ctx, e.Deps); err != nil {
		t.Fatal(err)
	}
	if a := load(t, e, bare.ID); a.Status != "failed" || a.TradeID != nil || !strings.Contains(deref(a.Error), "No stop on SOL. Your rule is that every position has one") {
		t.Errorf("without a stop: %+v %s", a, deref(a.Error))
	}
	if a := load(t, e, safe.ID); a.TradeID == nil {
		t.Errorf("with a stop: %+v %s", a, deref(a.Error))
	}
}
