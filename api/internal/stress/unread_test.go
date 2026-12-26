package stress

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/vincenttanjaya/Foretrade/api/internal/app/apptest"
	"github.com/vincenttanjaya/Foretrade/api/internal/market"
	"github.com/vincenttanjaya/Foretrade/api/internal/paper"
)

// Without prices for the paper account the real ones are still played, and
// the paper one names what is open in it and that its risk is unknown.
func TestPaperPricesDown(t *testing.T) {
	e := newEnv(t)
	e.Paper.Register(e.Mux, e.Auth.Require)
	down := httptest.NewServer(http.NotFoundHandler())
	t.Cleanup(down.Close)
	closed := market.NewClient(down.URL)
	closed.HyperliquidBase, closed.PopdexBase = down.URL, down.URL
	open := e.Paper
	e.Deps.Paper = paper.NewEngine(e.DB, closed)

	// Nothing open needs no price.
	if b := e.books(t)[0]; b.Problem != "" || b.Equity == nil || *b.Equity != paper.StartingBalance || !b.Liquidates || !b.RoomKnown || len(b.Positions) != 0 {
		t.Errorf("an empty account: %+v", b)
	}
	e.Deps.Paper = open
	e.buy(t, "NVDA", 400_000)
	e.buy(t, "AMD", -1_000)
	e.Deps.Paper = paper.NewEngine(e.DB, closed)
	if w := e.Do("POST", "/api/live/positions", map[string]any{"symbol": "NVDA", "side": "long", "qty": 100, "entry": 235, "leverage": 20}); w.Code != 201 {
		t.Fatalf("%d %s", w.Code, w.Body)
	}

	got := e.books(t)
	if len(got) != 2 {
		t.Fatalf("%d accounts", len(got))
	}
	p, r := got[0], got[1]
	if p.Account != Paper || !strings.Contains(p.Problem, "prices") || p.Equity != nil || p.RoomKnown || p.RoomPct != nil || !p.Liquidates || len(p.Answer) != 0 || p.Past.Days != 0 {
		t.Errorf("paper %+v", p)
	}
	if len(p.Positions) != 2 {
		t.Fatalf("paper positions %+v", p.Positions)
	}
	for i, side := range []string{"short", "long"} { // by symbol: there is no size to order them by
		if x := p.Positions[i]; x.Value != nil || x.LeftOut != leftUnpriced || x.Side != side || x.SharePct != nil {
			t.Errorf("%+v", x)
		}
	}
	if r.Account != Real || r.Problem != "" || r.Past.Days == 0 || r.Gross == 0 || len(r.Answer) == 0 {
		t.Errorf("real %+v", r)
	}

	if w := e.Do("GET", "/api/risk/what-if?chips=-10", nil); w.Code != 502 {
		t.Errorf("a move on an account without prices: %d %s", w.Code, w.Body)
	}
	w := e.Do("GET", "/api/risk/what-if?chips=-10&book="+r.ID, nil)
	if w.Code != 200 {
		t.Fatalf("a move on the real one: %d %s", w.Code, w.Body)
	}
	if x := apptest.JSON[Trial](t, w).Before.Shock; x == nil || !(x.Pnl < 0) {
		t.Errorf("shock %+v", x)
	}
}
