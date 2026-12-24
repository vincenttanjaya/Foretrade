package alerts

import (
	"testing"
	"time"

	"github.com/vincenttanjaya/Foretrade/api/internal/app/apptest"
	"github.com/vincenttanjaya/Foretrade/api/internal/market"
	"github.com/vincenttanjaya/Foretrade/api/internal/paper"
	"github.com/vincenttanjaya/Foretrade/api/internal/yahoo/yahootest"
)

// IDX has no verified calendar, the state every venue is in past its calendar's
// last day: a holiday longer than four days reads as a stale quote, which the
// engine refuses every order on. An order alert that FX carries past its USD
// level meanwhile waits for the market to reopen instead of ending failed, and
// notify alerts keep running.
func TestOrderAlertWaitsOutAClosedVenue(t *testing.T) {
	e := apptest.New(t, Register, apptest.Options{})
	quote := func(price float64, at time.Time, fx float64) {
		c := yahootest.Daily("BBCA.JK", "IDR", 9000, price)
		c.Meta.Price, c.Meta.PriceTime = &price, &at
		e.Yahoo.Set(c)
		e.Yahoo.SetFX("IDR", fx)
		e.Market = testMarketClient(e.Binance.URL)
		e.Market.Yahoo = e.Yahoo
		e.Paper = paper.NewEngine(e.DB, e.Market)
	}
	quote(9000, time.Now(), 0.0001)
	buy := create(t, e, `{"symbol":"BBCA","op":"below","price":0.8,"action":"buy","notional":100}`)
	local := create(t, e, `{"symbol":"BBCA","op":"below","price":8500,"currency":"IDR"}`)

	quote(8400, time.Now().Add(-market.QuoteStaleAfter-time.Hour), 0.00009)
	if q, err := e.Market.Quote(ctx, "BBCA"); err != nil || !q.Halted || q.Session != nil {
		t.Fatalf("the quote is not stale with an unknown session: %+v %v", q, err)
	}
	if err := Check(ctx, e.Deps); err != nil {
		t.Fatal(err)
	}
	if a := load(t, e, buy.ID); a.Status != "active" || a.Error != nil || len(tradeIDs(t, e)) != 0 {
		t.Fatalf("the order did not wait: %s %s, %d trades", a.Status, deref(a.Error), len(tradeIDs(t, e)))
	}
	if a := load(t, e, local.ID); a.Status != "fired" || *a.FiredPrice != 8400 {
		t.Fatalf("the notify alert: %+v", a)
	}

	quote(8300, time.Now(), 0.00009)
	if err := Check(ctx, e.Deps); err != nil {
		t.Fatal(err)
	}
	if a := load(t, e, buy.ID); a.Status != "fired" || a.TradeID == nil || len(tradeIDs(t, e)) != 1 {
		t.Fatalf("after the reopening: %+v, %d trades", a, len(tradeIDs(t, e)))
	}
}
