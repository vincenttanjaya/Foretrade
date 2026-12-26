package paper_test

import (
	"math"
	"net/http"
	"testing"

	"github.com/vincenttanjaya/Foretrade/api/internal/app"
	"github.com/vincenttanjaya/Foretrade/api/internal/app/apptest"
	"github.com/vincenttanjaya/Foretrade/api/internal/journal"
	"github.com/vincenttanjaya/Foretrade/api/internal/paper"
)

// A position taken off by its targets, by hand and by its trailing stop is one trade of the journal, with the stop it
// began with, and the trail's many steps are neither moves the user made nor a row each.
func TestAPositionSoldInPartsIsOneJournalTrade(t *testing.T) {
	var s *journal.Service
	e := apptest.New(t, func(_ *http.ServeMux, d *app.Deps) { s = journal.New(d) }, apptest.Options{})
	ctx := t.Context()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	tick := func(price float64) {
		t.Helper()
		e.Binance.SetPrice("ETHUSDT", price)
		_, err := e.Market.FreshAssets(ctx)
		must(err)
		must(e.Paper.CheckStops(ctx))
	}
	buy := func(plan *paper.ExitPlan) {
		t.Helper()
		_, _, err := e.Paper.Order(ctx, e.User, paper.OrderRequest{Symbol: "ETH", Side: "buy", Qty: new(4.0), StopLoss: new(3800.0), Exits: plan, Source: "manual"})
		must(err)
	}

	tick(4000)
	buy(&paper.ExitPlan{Targets: []paper.ExitTarget{{Price: 4200, SharePct: 25}, {Price: 4400, SharePct: 25}}, BreakEven: true, Trail: &paper.TrailPlan{Pct: 5, ArmPct: 12}})
	tick(4205)
	_, _, err := e.Paper.ClosePart(ctx, e.User, paper.CloseRequest{Symbol: "ETH", Qty: new(.5)})
	must(err)
	tick(4405)
	for _, price := range []float64{4500, 4600, 4700} {
		tick(price)
	}
	tick(4400)

	trades, err := s.Trades(ctx, e.User, journal.Filter{})
	must(err)
	if len(trades) != 1 {
		t.Fatalf("%d trades, want the whole position as one: %+v", len(trades), trades)
	}
	p := trades[0]
	var fills, levels int
	var realized float64
	must(e.DB.QueryRow(ctx, "select count(*), sum(realized_pnl) from trades where user_id = $1", e.User).Scan(&fills, &realized))
	must(e.DB.QueryRow(ctx, "select count(*) from position_levels where user_id = $1", e.User).Scan(&levels))
	if fills != 5 || p.Fills != 5 || p.Status != "closed" || p.Qty != 4 || p.OpenQty != 0 || math.Abs(p.Pnl-realized) > 1e-6 {
		t.Errorf("fills %d/%d status %s qty %g open %g pnl %g, the ledger says %g", p.Fills, fills, p.Status, p.Qty, p.OpenQty, p.Pnl, realized)
	}
	if p.Stop == nil || *p.Stop != 3800 || p.StopFrom != "order" || p.R == nil || p.Target == nil || *p.Target != 4300 {
		t.Errorf("first stop %v from %q, r %v, target %v", p.Stop, p.StopFrom, p.R, p.Target)
	}
	if p.StopMoves != (journal.StopMoves{}) || levels != 1 {
		t.Errorf("the trail's steps: %+v moves by hand, %d rows", p.StopMoves, levels)
	}
	if p.ExitSource != "trailing_stop" {
		t.Errorf("exit %q", p.ExitSource)
	}

	// A stop moved by hand is a move, whichever way it is set; the next trade starts clean.
	tick(4000)
	buy(nil)
	_, err = e.Paper.SetExits(ctx, e.User, "ETH", paper.ExitRequest{StopLoss: paper.LevelAt(new(3700.0))})
	must(err)
	_, err = e.Paper.SetExits(ctx, e.User, "ETH", paper.ExitRequest{ExitPlan: paper.ExitPlan{Trail: &paper.TrailPlan{Pct: 5}}})
	must(err)
	tick(4100)
	tick(4200)
	tick(3900)
	trades, err = s.Trades(ctx, e.User, journal.Filter{Limit: 1})
	must(err)
	if p := trades[0]; p.StopMoves != (journal.StopMoves{Closer: 1, Further: 1}) || p.ExitSource != "trailing_stop" || *p.Stop != 3800 {
		t.Errorf("moved by hand: %+v, exit %q, stop %v", p.StopMoves, p.ExitSource, *p.Stop)
	}
}
