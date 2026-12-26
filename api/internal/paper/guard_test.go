package paper

import (
	"context"
	"errors"
	"math"
	"math/rand/v2"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/vincenttanjaya/Foretrade/api/internal/market"
	"github.com/vincenttanjaya/Foretrade/api/internal/market/markettest"
	"github.com/vincenttanjaya/Foretrade/api/internal/store/storetest"
)

// fakeGuard keeps what it was asked and answers with err.
type fakeGuard struct {
	mu       sync.Mutex
	prepared [][]string
	asked    []Growth
	recorded []string
	err      error
}

func (g *fakeGuard) Prepare(_ context.Context, _ string, symbols ...string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.prepared = append(g.prepared, symbols)
}

func (g *fakeGuard) Check(_ context.Context, _ pgx.Tx, x Growth) (func(string) error, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.asked = append(g.asked, x)
	if g.err != nil {
		return nil, g.err
	}
	return func(id string) error { g.recorded = append(g.recorded, id); return nil }, nil
}

func TestGuardIsAskedAboutNewRisk(t *testing.T) {
	pool := storetest.Schema(t)
	user, bin := storetest.User(t, pool), markettest.New(t)
	e := NewEngine(pool, testMarketClient(bin.URL))
	g := &fakeGuard{}
	e.Guard = g
	order := func(side string, qty float64, by string) (Trade, error) {
		tr, _, err := e.Order(t.Context(), user, OrderRequest{Symbol: "BTC", Side: side, Qty: &qty, Source: by, ByHand: by == "manual", Accept: []string{"x"}})
		return tr, err
	}
	for i, x := range []struct {
		side  string
		qty   float64
		asked bool
	}{{"buy", 0.1, true}, {"buy", 0.1, true}, {"sell", 0.05, false}, {"sell", 0.15, false}, {"sell", 0.1, true}, {"buy", 0.2, true}, {"sell", 0.10005, false}} {
		g.asked, g.recorded = nil, nil
		tr, err := order(x.side, x.qty, "manual")
		if err != nil {
			t.Fatal(err)
		}
		if (len(g.asked) == 1) != x.asked || x.asked && !slices.Equal(g.recorded, []string{tr.ID}) {
			t.Errorf("%d %s %g: asked %+v, recorded %v", i, x.side, x.qty, g.asked, g.recorded)
		}
	}
	if _, _, err := e.Close(t.Context(), user, "BTC", "manual"); err != nil { // the $5 the last one overshot
		t.Fatal(err)
	}
	if _, err := order("buy", 0.1, "alert"); err != nil {
		t.Fatal(err)
	}
	if got := g.asked[len(g.asked)-1]; got.ByHand || got.Source != "alert" || !slices.Equal(got.Accept, []string{"x"}) || got.UserID != user || got.Before.Equity == 0 || len(got.Before.Positions) != 0 {
		t.Errorf("%+v", got)
	}

	// Refused: nothing is booked, and a close still goes through.
	g.err = &RuleError{Msg: "No.", Rules: []string{"dayLoss"}}
	if _, err := order("buy", 0.1, "manual"); !errors.Is(err, g.err) {
		t.Fatal(err)
	}
	p, err := e.Portfolio(t.Context(), user)
	if err != nil || len(p.Positions) != 1 || !near(p.Positions[0].Qty, 0.1) {
		t.Fatalf("%+v %v", p, err)
	}
	if _, _, err := e.Close(t.Context(), user, "BTC", "manual"); err != nil {
		t.Fatalf("a close was refused: %v", err)
	}
	if len(g.prepared) == 0 || !slices.Equal(g.prepared[0], []string{"BTC"}) {
		t.Errorf("prepared %v", g.prepared)
	}
}

func TestRuleErrorOverHTTP(t *testing.T) {
	pool := storetest.Schema(t)
	user := storetest.User(t, pool)
	e := NewEngine(pool, testMarketClient(markettest.New(t).URL))
	g := &fakeGuard{err: &RuleError{Msg: "You are down $300 today.", Rules: []string{"dayLoss"}}}
	e.Guard = g
	do := serve(e)
	body := `{"symbol":"BTC","side":"buy","notional":1000,"accept":["dayLoss"]}`
	if w := do("POST", "/api/orders", user, body); w.Code != http.StatusConflict || code(t, w) != "rule_blocked" || !strings.Contains(w.Body.String(), "You are down $300 today.") {
		t.Errorf("%d %s", w.Code, w.Body)
	}
	if got := g.asked[0]; !got.ByHand || !slices.Equal(got.Accept, []string{"dayLoss"}) {
		t.Errorf("%+v", got)
	}
	g.err.(*RuleError).Remind = true
	if w := do("POST", "/api/orders", user, body); w.Code != http.StatusConflict || code(t, w) != "rule_reminder" {
		t.Errorf("%d %s", w.Code, w.Body)
	}
	// "source" and "byHand" can't be used to look like an automation.
	do("POST", "/api/orders", user, `{"symbol":"BTC","side":"buy","notional":1000,"source":"agent","byHand":false,"ByHand":false}`)
	if got := g.asked[len(g.asked)-1]; !got.ByHand {
		t.Errorf("%+v", got)
	}
	many := `"` + strings.Repeat(`a","`, 20) + `a"`
	if w := do("POST", "/api/orders", user, `{"symbol":"BTC","side":"buy","notional":1000,"accept":[`+many+`]}`); w.Code != 400 {
		t.Errorf("21 ticks: %d", w.Code)
	}
}

// A preview is the fill: same price, fee, position, margin, liquidation, and
// the same answer on whether it fits.
func TestPreviewMatchesTheFill(t *testing.T) {
	for _, mode := range []string{ModeStandard, ModePerp} {
		e, user, set := perpEngine(t)
		if _, err := e.ResetTo(t.Context(), user, mode); err != nil {
			t.Fatal(err)
		}
		rng := rand.New(rand.NewPCG(7, 7))
		symbols := map[string]string{"BTC": "BTCUSDT", "NVDA": "xyz:NVDA", "SOL": "SOLUSDT"}
		fits, refused := 0, 0
		for i := range 60 {
			sym := []string{"BTC", "NVDA", "SOL"}[rng.IntN(3)]
			set(symbols[sym], markettest.Price(symbols[sym])*(0.97+0.06*rng.Float64()))
			before, err := e.Portfolio(t.Context(), user)
			if err != nil {
				t.Fatal(err)
			}
			mark, err := e.market.Price(t.Context(), sym)
			if err != nil {
				t.Fatal(err)
			}
			o := PreviewOrder{Symbol: sym, Side: []string{"buy", "sell"}[rng.IntN(2)], Notional: 1000 * math.Exp(5*rng.Float64()), Price: mark}
			if mode == ModePerp && rng.IntN(2) == 0 {
				o.Leverage = new(1 + rng.IntN(20))
			}
			want, err := before.Preview(o)
			if err != nil {
				t.Fatal(err)
			}
			tr, after, err := e.Order(t.Context(), user, OrderRequest{Symbol: sym, Side: o.Side, Notional: &o.Notional, Leverage: o.Leverage})
			if errors.Is(err, ErrInsufficient) {
				refused++
				if want.Fits {
					t.Fatalf("%s %d: refused, but the preview %+v fits", mode, i, want)
				}
				continue
			}
			if err != nil {
				t.Fatal(err)
			}
			fits++
			if !want.Fits || !near(tr.Price, want.Fill) || !near(tr.Fee, want.Fee) || math.Abs(tr.Qty-want.Qty) > 1e-9*want.Qty {
				t.Fatalf("%s %d: filled %+v, previewed %+v", mode, i, tr, want)
			}
			at := slices.IndexFunc(after.Positions, func(p Position) bool { return p.Symbol == sym })
			if at < 0 {
				if want.Position.Qty != 0 {
					t.Fatalf("%s %d: %+v left", mode, i, want.Position)
				}
				continue
			}
			got := after.Positions[at]
			if math.Abs(got.Qty-want.Position.Qty) > 1e-9 || !near(got.AvgPrice, want.Position.AvgPrice) || (got.Perp == nil) != (want.Position.Perp == nil) {
				t.Fatalf("%s %d: position %+v, previewed %+v", mode, i, got, want.Position)
			}
			if got.Perp != nil {
				a, b := got.Perp, want.Position.Perp
				if a.Leverage != b.Leverage || !near(a.MarginUsed, b.MarginUsed) || (a.LiquidationPrice == nil) != (b.LiquidationPrice == nil) || a.LiquidationPrice != nil && !near(*a.LiquidationPrice, *b.LiquidationPrice) {
					t.Fatalf("%s %d: perp %+v, previewed %+v", mode, i, a, b)
				}
			}
		}
		if fits < 10 || refused < 3 {
			t.Errorf("%s: %d fits, %d refused: the walk proves little", mode, fits, refused)
		}
	}
	var no *ValidationError
	for _, o := range []PreviewOrder{{Symbol: "NOPE", Side: "buy", Qty: 1, Price: 1}, {Symbol: "BTC", Side: "x", Qty: 1, Price: 1}, {Symbol: "BTC", Side: "buy", Price: 1},
		{Symbol: "BTC", Side: "buy", Qty: 1}, {Symbol: "BTC", Side: "buy", Qty: math.Inf(1), Price: 1}, {Symbol: "BTC", Side: "buy", Qty: 1, Price: 1, Leverage: new(5)}} {
		if _, err := (Portfolio{Cash: 1000, Equity: 1000}).Preview(o); !errors.As(err, &no) {
			t.Errorf("%+v: %v", o, err)
		}
	}
}

func TestEstimatePerp(t *testing.T) {
	// 20× of a contract with 0.05 initial and its own maintenance rate: isolated, the
	// margin is gone when price falls by about 1/20 less the maintenance.
	alone, ok := EstimatePerp("NVDA", 100, 200, 20, 0)
	if !ok || !near(alone.Margin, 1000) || alone.Liquidation == nil || !(*alone.Liquidation > 190 && *alone.Liquidation < 200) || alone.MaxLeverage != 20 {
		t.Fatalf("%+v %v", alone, ok)
	}
	if shared, _ := EstimatePerp("NVDA", 100, 200, 20, 5000); !(*shared.Liquidation < *alone.Liquidation) {
		t.Errorf("more behind it, liquidated sooner: %+v", shared)
	}
	if short, _ := EstimatePerp("NVDA", -100, 200, 20, 0); !(*short.Liquidation > 200) {
		t.Errorf("%+v", short)
	}
	if rich, _ := EstimatePerp("NVDA", 100, 200, 1, 50_000); rich.Liquidation != nil {
		t.Errorf("can't be liquidated above zero: %+v", *rich.Liquidation)
	}
	if capped, _ := EstimatePerp("NVDA", 1, 200, 125, 0); capped.Leverage != 20 {
		t.Errorf("%+v", capped)
	}
	for _, x := range [][2]float64{{0, 200}, {1, 0}, {math.NaN(), 200}, {1, math.Inf(1)}} {
		if got, ok := EstimatePerp("NVDA", x[0], x[1], 5, 0); ok {
			t.Errorf("%v: %+v", x, got)
		}
	}
	if _, ok := EstimatePerp(market.Listed[0].Symbol, 1, 1, 5, 0); ok {
		t.Error("a listed share has no perp")
	}
}

func TestRounds(t *testing.T) {
	trade := func(sec int64, id, symbol, side string, qty, pnl float64) Trade {
		x := tr(sec, symbol, side, qty, 100, 0, "manual")
		x.ID, x.RealizedPnl = id, pnl
		return x
	}
	got := Rounds([]Trade{
		trade(1, "a", "BTC", "buy", 1, -1), trade(2, "b", "ETH", "sell", 2, -2), trade(3, "c", "BTC", "buy", 1, -1),
		trade(4, "d", "BTC", "sell", 0.5, 10), trade(5, "e", "BTC", "sell", 1.5, 20), // flat
		trade(6, "f", "ETH", "buy", 5, -30),                                                    // flips 2 short into 3 long
		trade(7, "g", "BTC", "sell", 0.1, 0), trade(8, "h", "ETH", "sell", 3.0000000000001, 5), // a dust of rounding is flat
	})
	type want struct {
		symbol, side, ids string
		open, closed      int64
		pnl               float64
	}
	for i, w := range []want{{"BTC", "long", "acde", 1, 5, 28}, {"ETH", "short", "bf", 2, 6, -32}, {"ETH", "long", "fh", 6, 8, 5}, {"BTC", "short", "g", 7, 0, 0}} {
		r := got[i]
		closed := int64(0)
		if r.ClosedAt != nil {
			closed = r.ClosedAt.Unix()
		}
		if r.Symbol != w.symbol || r.Side != w.side || strings.Join(r.TradeIDs, "") != w.ids || r.OpenedAt.Unix() != w.open || closed != w.closed || !approx(r.Pnl, w.pnl) {
			t.Errorf("%d: %+v, want %+v", i, r, w)
		}
	}
	if len(got) != 4 || Rounds(nil) == nil {
		t.Errorf("%d rounds", len(got))
	}
}

// A first sign-in while the exchanges can't be reached shows the account's cash; one position more and the worth is unknown.
func TestPortfolioWithoutPrices(t *testing.T) {
	e, user, _ := perpEngine(t)
	empty := storetest.User(t, e.db)
	if _, _, err := e.Order(t.Context(), user, OrderRequest{Symbol: "NVDA", Side: "buy", Qty: ptr(1)}); err != nil {
		t.Fatal(err)
	}
	down := httptest.NewServer(http.NotFoundHandler())
	defer down.Close()
	e.market = testMarketClient(down.URL) // "" would be the exchange itself
	if p, err := e.Portfolio(t.Context(), empty); err != nil || p.Equity != StartingBalance || p.Cash != StartingBalance || len(p.Positions) != 0 {
		t.Errorf("no positions: %+v %v", p, err)
	}
	if _, err := e.Portfolio(t.Context(), user); !errors.Is(err, market.ErrUpstream) {
		t.Errorf("an open position: %v", err)
	}
}

func TestEquityAt(t *testing.T) {
	e, user, set := perpEngine(t)
	if _, _, err := e.Order(t.Context(), user, OrderRequest{Symbol: "NVDA", Side: "buy", Qty: ptr(100)}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.db.Exec(t.Context(), "update trades set created_at = now() - interval '3 days'"); err != nil {
		t.Fatal(err)
	}
	set("xyz:NVDA", 100)
	now := time.Now().UTC().Truncate(time.Second)
	got, err := e.EquityAt(t.Context(), user, now.Add(-100*time.Hour), now.Add(-24*time.Hour))
	if err != nil || got[0] != StartingBalance || !(got[1] < StartingBalance && got[1] > StartingBalance-50) { // the fee and slippage, at the candle's 235, not at today's 100
		t.Fatalf("%v %v", got, err)
	}
	e.market = testMarketClient("http://127.0.0.1:1") // nobody answers
	if _, err := e.EquityAt(t.Context(), user, now.Add(-24*time.Hour)); !errors.Is(err, market.ErrUpstream) {
		t.Errorf("no candles: %v", err)
	}
	if got, err := e.EquityAt(t.Context(), storetest.User(t, e.db), now); err != nil && !errors.Is(err, market.ErrUpstream) || err == nil && got[0] != StartingBalance {
		t.Errorf("an empty account: %v %v", got, err)
	}
}

func TestDailyCorrelations(t *testing.T) {
	bin := markettest.New(t)
	bin.Down("SOLUSDT", true)
	e := NewEngine(nil, testMarketClient(bin.URL))
	got := e.DailyCorrelations(t.Context(), "BTC", []string{"ETH", "SOL"})
	if _, there := got["SOL"]; there || !(got["ETH"] > 0.99) {
		t.Errorf("%v", got)
	}
	if got := e.DailyCorrelations(t.Context(), "BTC", nil); len(got) != 0 {
		t.Errorf("%v", got)
	}
}

// A stop loosened or taken off through the exits asks the rules as a stop
// moved by hand does; tightening it, a dry run and a trailing stop at work don't.
func TestGuardIsAskedAboutExits(t *testing.T) {
	eachMode(t, func(t *testing.T, r *exitRig) {
		ctx, g := t.Context(), &fakeGuard{}
		r.e.Guard = g
		ladder := &ExitPlan{Trail: &TrailPlan{Pct: 10}, Targets: []ExitTarget{{Price: 220, SharePct: 50}, {Price: 240, SharePct: 25}}}
		r.open("buy", 10, nil, ladder)
		if len(g.asked) != 1 || g.asked[0].StopLoss == nil || !near(*g.asked[0].StopLoss, 180) || !near(*g.asked[0].TakeProfit, (220*50+240*25)/75.0) {
			t.Fatalf("the order: %+v", g.asked)
		}
		r.tick(210) // the trail moves the stop to 189
		if g.asked = nil; *r.pos().StopLoss != 189 {
			t.Fatalf("stop %v", *r.pos().StopLoss)
		}
		g.err = &RuleError{Msg: "No stop on NVDA.", Rules: []string{"stopRequired"}}
		if _, err := r.e.SetExits(ctx, r.user, "NVDA", ExitRequest{StopLoss: LevelAt(ptr(195))}); err != nil {
			t.Fatalf("a tighter stop: %v", err)
		}
		if _, err := r.e.SetExits(ctx, r.user, "NVDA", ExitRequest{StopLoss: LevelAt(nil), ExitPlan: ExitPlan{}, DryRun: true}); err != nil || len(g.asked) != 0 {
			t.Fatalf("a dry run: %v, asked %+v", err, g.asked)
		}
		for name, stop := range map[string]*float64{"off": nil, "looser": ptr(150)} {
			g.asked = nil
			if _, err := r.e.SetExits(ctx, r.user, "NVDA", ExitRequest{StopLoss: LevelAt(stop)}); !errors.Is(err, g.err) {
				t.Fatalf("%s: %v", name, err)
			}
			if len(g.asked) != 1 || !g.asked[0].StopMove || !sameLevel(g.asked[0].StopLoss, stop) {
				t.Fatalf("%s: asked %+v", name, g.asked)
			}
			if p := r.pos(); p.StopLoss == nil || *p.StopLoss != 195 {
				t.Fatalf("%s was refused and stored: %+v", name, p)
			}
		}
		pct := 50.0
		if _, _, err := r.e.ClosePart(ctx, r.user, CloseRequest{Symbol: "NVDA", Pct: &pct}); err != nil {
			t.Fatalf("a part close was refused: %v", err)
		}
	})
}
