package paper

import (
	"context"
	"errors"
	"math"
	"math/rand/v2"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/vincenttanjaya/Foretrade/api/internal/market/markettest"
	"github.com/vincenttanjaya/Foretrade/api/internal/store/storetest"
)

// perpNaive is the naive ledger of random_test.go under perp rules: its own
// fee, margin and liquidation arithmetic, sharing no code with the engine.
type perpNaive struct {
	naive
	leverage map[string]float64
	funding  float64
	written  float64 // losses beyond the collateral
}

func newPerpNaive() *perpNaive { return &perpNaive{naive: *newNaive(), leverage: map[string]float64{}} }

// perpLadders are the venue's tiers typed in again, apart from the engine's
// table: up to this value, leverage, maintenance rate in percent. PLTR stands for what the venue doesn't list.
var perpLadders = map[string][][3]float64{
	"BTC":  {{100e3, 100, .4}, {500e3, 75, .7}, {2e6, 50, 1}, {5e6, 25, 2}, {10e6, 20, 3}, {20e6, 10, 6}, {50e6, 5, 12}, {100e6, 3, 20}, {200e6, 2, 30}, {1e18, 1, 60}},
	"NVDA": {{200e3, 20, 3}, {500e3, 10, 6}, {1e6, 5, 12}, {2.5e6, 3, 20}, {5e6, 2, 30}, {1e18, 1, 60}},
	"DOGE": {{50e3, 50, 1}, {100e3, 40, 1.3}, {200e3, 20, 3}, {1e6, 10, 6}, {3e6, 5, 12}, {5e6, 3, 20}, {10e6, 2, 30}, {1e18, 1, 60}},
	"PLTR": {{200e3, 5, 12}, {500e3, 4, 15}, {1e6, 3, 20}, {5e6, 2, 30}, {1e18, 1, 60}},
}

// perpHourCaps bound an hour's funding rate: the 8-hour caps 0.3%, 2.25%, 0.75% and 2.25%.
var perpHourCaps = map[string]float64{"BTC": .003 / 8, "NVDA": .0225 / 8, "DOGE": .0075 / 8, "PLTR": .0225 / 8}

// perpMargins walks a ladder for a position worth v at the user's leverage.
func perpMargins(sym string, v, leverage float64) (initial, maintenance float64) {
	from := 0.0
	for _, x := range perpLadders[sym] {
		part := max(0, min(v, x[0])-from)
		initial += part / min(leverage, x[1])
		maintenance += part * (x[2]/100 + 0.00032)
		from = x[0]
	}
	return
}

// trade fills like naive.fill, whose fee is 0.1%: the difference to 0.032% is given back.
func (n *perpNaive) trade(sym string, signed, price float64) {
	n.fill(sym, signed, price)
	back := math.Abs(signed) * price * (0.001 - 0.00032)
	n.cash += back
	n.realized += back
	n.floor()
}

func (n *perpNaive) pay(amount float64) { n.cash, n.realized = n.cash+amount, n.realized+amount }

func (n *perpNaive) floor() {
	if len(n.units) == 0 && n.cash < 0 {
		n.written -= n.cash
		n.pay(-n.cash)
	}
}

func (n *perpNaive) state(marks map[string]float64) (equity, initial, maintenance float64) {
	equity = n.cash
	for sym := range n.units {
		v := n.qty(sym) * marks[sym]
		equity += v
		i, m := perpMargins(sym, math.Abs(v), n.leverage[sym])
		initial, maintenance = initial+i, maintenance+m
	}
	return
}

// Random leveraged orders, flips, partial closes, exits with the watcher working
// them, funding hours, violent moves, liquidations and resets through the real engine agree with the naive perp ledger after
// every step, and the trades and cash entries rebuild the same account.
func TestRandomPerpLedger(t *testing.T) {
	pool := storetest.Schema(t)
	bin := markettest.New(t)
	e := NewEngine(pool, testMarketClient(bin.URL))
	ctx := t.Context()
	pairs := map[string]string{"BTC": "BTCUSDT", "NVDA": "xyz:NVDA", "PLTR": "xyz:PLTR", "DOGE": "DOGEUSDT"}
	coins := map[string]string{"BTC": "popdex:BTCUSDT", "NVDA": "popdex:NVDAUSDT", "PLTR": "xyz:PLTR", "DOGE": "popdex:DOGEUSDT"}
	symbols := []string{"BTC", "NVDA", "PLTR", "DOGE"}
	liquidations, gaps, fundings, stops, targets, parts := 0, 0, 0, 0, 0, 0
	for seed := range uint64(4) {
		r := rand.New(rand.NewPCG(seed, 4242))
		user := storetest.User(t, pool)
		if _, err := e.ResetTo(ctx, user, ModePerp); err != nil {
			t.Fatal(err)
		}
		model := newPerpNaive()
		marks := map[string]float64{"BTC": 100_000, "NVDA": 200, "PLTR": 180, "DOGE": 0.2}
		move := func(vol float64) {
			for _, sym := range symbols {
				marks[sym] *= math.Exp(r.NormFloat64() * vol)
				bin.SetPrice(pairs[sym], marks[sym])
			}
			if _, err := e.market.FreshAssets(ctx); err != nil {
				t.Fatal(err)
			}
		}
		move(0.01)
		filled, refused, resets := 0, 0, 0
		for step := range 320 {
			switch k := r.IntN(30); {
			case k >= 23:
				sym := symbols[r.IntN(4)]
				model.setExits(t, r, e, user, sym, marks[sym], 0.00032)
			case k >= 20:
				sym := symbols[r.IntN(4)]
				if model.closePart(t, r, e, user, sym, marks[sym], 0.00032, func(signed, price float64) { model.trade(sym, signed, price) }) {
					parts++
				}
			case k < 5: // the market moves, now and then through every liquidation price at once
				move([]float64{0.005, 0.01, 0.02, 0.15}[r.IntN(4)])
				if err := e.checkStops(ctx); err != nil {
					t.Fatal(err)
				}
				for _, sym := range symbols {
					s, n := model.work(sym, marks[sym], 0.00032, func(signed, price float64) { model.trade(sym, signed, price) })
					stops, targets = stops+s, targets+n
				}
				equity, _, maintenance := model.state(marks)
				if err := e.checkLiquidations(ctx); err != nil {
					t.Fatal(err)
				}
				if len(model.units) > 0 && maintenance >= equity {
					liquidations++
					was := model.written
					for _, sym := range symbols {
						if q := model.qty(sym); q != 0 {
							model.trade(sym, -q, marks[sym]*(1-0.0002*sign(q)))
						}
					}
					if model.written > was {
						gaps++
					}
				}
			case k < 8: // an hour passes: the account is set back to one unsettled hour, held as it stands now
				rate := r.NormFloat64() * 0.001
				due := time.Now().UTC().Truncate(time.Hour)
				for _, coin := range coins {
					bin.SetFunding(coin, func(time.Time) (float64, bool) { return rate, true })
				}
				if _, err := pool.Exec(ctx, "update trades set created_at = created_at - interval '1 hour' where user_id = $1 and created_at >= $2", user, due); err != nil {
					t.Fatal(err)
				}
				for _, shift := range []string{"at - interval '100001 hours'", "at + interval '100000 hours'"} { // in two steps: no row lands on another's hour on the way
					if _, err := pool.Exec(ctx, "update perp_cash set at = "+shift+" where user_id = $1", user); err != nil {
						t.Fatal(err)
					}
				}
				if _, err := pool.Exec(ctx, "update accounts set funded_to = $2 where user_id = $1", user, due.Add(-time.Hour)); err != nil {
					t.Fatal(err)
				}
				e.funding = nil // the rate just changed under the cache
				if err := e.settleFunding(ctx, due.Add(30*time.Minute)); err != nil {
					t.Fatal(err)
				}
				for _, sym := range symbols {
					if q := model.qty(sym); q != 0 {
						fundings++
						paid := -q * hourClose(t, e, sym, due) * max(-perpHourCaps[sym], min(rate, perpHourCaps[sym]))
						model.funding += paid
						model.pay(paid)
					}
				}
				model.floor()
			case k == 8 && step > 60 && r.IntN(3) == 0:
				if _, err := e.Reset(ctx, user); err != nil {
					t.Fatal(err)
				}
				model = newPerpNaive()
				resets++
			case k < 10:
				sym := symbols[r.IntN(4)]
				if _, _, err := e.Close(ctx, user, sym, "manual"); err == nil {
					q := model.qty(sym)
					model.trade(sym, -q, marks[sym]*(1-0.0002*sign(q)))
					filled++
				} else if !errors.Is(err, ErrNoPosition) || model.qty(sym) != 0 {
					t.Fatalf("seed %d step %d: close %s: %v", seed, step, sym, err)
				}
			default:
				sym := symbols[r.IntN(4)]
				equity, _, _ := model.state(marks)
				most := perpLadders[sym][0][1]
				lev := 1 + r.IntN(int(most))
				req := OrderRequest{Symbol: sym, Side: []string{"buy", "sell"}[r.IntN(2)], Leverage: &lev,
					Notional: ptr(max(10, equity*r.Float64()*min(most, 20)*0.7))}
				tr, _, err := e.Order(ctx, user, req)
				after := newPerpNaive()
				after.cash, after.realized, after.opens, after.exits = model.cash, model.realized, model.opens, model.cloneExits()
				for s, u := range model.units {
					after.units[s], after.leverage[s] = append([][2]float64(nil), u...), model.leverage[s]
				}
				held, signed, price := model.qty(sym), 0.0, marks[sym]*1.0002
				if req.Side == "sell" {
					price = marks[sym] * 0.9998
				}
				if signed = *req.Notional / price; req.Side == "sell" {
					signed = -signed
				}
				after.trade(sym, signed, price)
				after.follow(sym, marks[sym], 0.00032)
				if grows := math.Abs(after.qty(sym)) > math.Abs(held); grows {
					after.leverage[sym] = float64(lev)
					if eq, initial, _ := after.state(marks); !(eq >= initial) {
						if !errors.Is(err, ErrInsufficient) {
							t.Fatalf("seed %d step %d: %+v at %d×: %v, want a refusal (equity %v, initial margin %v)", seed, step, req, lev, err, eq, initial)
						}
						refused++
						break
					}
				}
				if err != nil {
					t.Fatalf("seed %d step %d: %+v at %d×: %v", seed, step, req, lev, err)
				}
				if !cents(tr.Fee, math.Abs(signed)*price*0.00032) || !cents(tr.Notional, *req.Notional) {
					t.Fatalf("seed %d step %d: %+v", seed, step, tr)
				}
				after.funding, after.written = model.funding, model.written+after.written
				model = after
				filled++
			}

			p, err := e.Portfolio(ctx, user)
			if err != nil {
				t.Fatal(err)
			}
			equity, initial, maintenance := model.state(marks)
			held := 0
			for _, pos := range p.Positions {
				q := model.qty(pos.Symbol)
				held++
				model.sameExits(t, pos)
				if !cents(pos.Qty*marks[pos.Symbol], q*marks[pos.Symbol]) || !cents(pos.Qty*pos.AvgPrice, model.cost(pos.Symbol)) ||
					float64(pos.Perp.Leverage) != model.leverage[pos.Symbol] {
					t.Fatalf("seed %d step %d: %+v %+v, want qty %v cost %v leverage %v", seed, step, pos, pos.Perp, q, model.cost(pos.Symbol), model.leverage[pos.Symbol])
				}
				// Its liquidation price is where the naive account breaks even with its maintenance margin.
				if liq := pos.Perp.LiquidationPrice; liq != nil {
					there := map[string]float64{}
					for s, m := range marks {
						there[s] = m
					}
					there[pos.Symbol] = *liq
					if eq, _, mm := model.state(there); math.Abs(eq-mm) > 1e-4 {
						t.Fatalf("seed %d step %d: %s liquidates at %v, where equity is %v and maintenance %v", seed, step, pos.Symbol, *liq, eq, mm)
					}
				}
			}
			if held != len(model.units) || !cents(p.Cash, model.cash) || !cents(p.RealizedPnl, model.realized) || !cents(p.Equity, equity) ||
				!cents(p.Perp.MarginUsed, initial) || !cents(p.Perp.MaintenanceMargin, maintenance) || !cents(p.Perp.Funding, model.funding) ||
				held == 0 && p.Equity < 0 {
				t.Fatalf("seed %d step %d: %+v %+v, want cash %v realized %v equity %v margin %v/%v funding %v", seed, step, p, p.Perp,
					model.cash, model.realized, equity, initial, maintenance, model.funding)
			}
			if step%10 == 9 {
				reconcile(t, e, user)
			}
			if p.Equity < 1000 { // nothing left to trade with: start over
				if _, err := e.Reset(ctx, user); err != nil {
					t.Fatal(err)
				}
				model = newPerpNaive()
			}
		}
		if filled < 40 || refused == 0 {
			t.Errorf("seed %d exercised too little: %d fills, %d refusals, %d resets", seed, filled, refused, resets)
		}
	}
	if liquidations < 5 || gaps == 0 || fundings < 20 || stops < 10 || targets < 20 || parts < 20 {
		t.Errorf("exercised too little: %d liquidations, %d through a gap, %d funding payments, %d stops, %d targets, %d partial closes",
			liquidations, gaps, fundings, stops, targets, parts)
	}
}

// hourClose is the funding price the fake's fixed candles give.
func hourClose(t *testing.T, e *Engine, symbol string, hour time.Time) float64 {
	t.Helper()
	bars, err := e.market.CandlesBefore(t.Context(), symbol, "1h", hour, 2)
	if err != nil || len(bars) == 0 {
		t.Fatal(bars, err)
	}
	return bars[len(bars)-1].C
}

// Orders, closes, liquidations, funding, stakes, resets into either mode and
// reads of one account at once, from two engines as two servers would: no
// deadlock, no failure, nothing charged twice, and a ledger that adds up.
func TestConcurrentPerpWriters(t *testing.T) {
	pool := storetest.Schema(t)
	user := storetest.User(t, pool)
	bin := markettest.New(t)
	engines := []*Engine{NewEngine(pool, testMarketClient(bin.URL)), NewEngine(pool, testMarketClient(bin.URL))}
	ctx := t.Context()
	forecast := forecastRow(t, pool, user)
	for round := range 3 {
		if _, err := engines[0].ResetTo(ctx, user, ModePerp); err != nil {
			t.Fatal(err)
		}
		due := time.Now().UTC().Truncate(time.Hour)
		if _, _, err := engines[0].Order(ctx, user, OrderRequest{Symbol: "NVDA", Side: "buy", Notional: ptr(780_000)}); err != nil {
			t.Fatal(err)
		}
		if _, err := pool.Exec(ctx, "update trades set created_at = $2 where user_id = $1", user, due.Add(-30*time.Hour)); err != nil {
			t.Fatal(err)
		}
		if _, err := pool.Exec(ctx, "update accounts set funded_to = $2 where user_id = $1", user, due.Add(-24*time.Hour)); err != nil {
			t.Fatal(err)
		}
		var wg sync.WaitGroup
		for w := range 8 {
			wg.Go(func() {
				r, e := rand.New(rand.NewPCG(uint64(w), uint64(round))), engines[w%2]
				for range 15 {
					var err error
					switch k := r.IntN(20); {
					case k < 7:
						lev := 5 + r.IntN(16)
						_, _, err = e.Order(ctx, user, OrderRequest{Symbol: []string{"NVDA", "TSLA"}[r.IntN(2)], Side: []string{"buy", "sell"}[r.IntN(2)],
							Notional: ptr(10 + 200_000*r.Float64()), Leverage: &lev})
					case k < 8:
						_, _, err = e.Close(ctx, user, "TSLA", "manual")
					case k < 9:
						if _, _, err = e.ClosePart(ctx, user, CloseRequest{Symbol: "NVDA", Pct: ptr(20)}); err == nil {
							_, err = e.SetExits(ctx, user, "NVDA", ExitRequest{ExitPlan: ExitPlan{Trail: &TrailPlan{Pct: 1}}})
						}
						if err == nil {
							err = e.checkStops(ctx)
						}
					case k < 12:
						if r.IntN(2) == 0 {
							bin.SetPrice("xyz:NVDA", 235*(0.93+0.1*r.Float64()))
							_, err = e.market.FreshAssets(ctx)
						}
						if err == nil {
							err = e.checkLiquidations(ctx)
						}
					case k < 16:
						err = e.settleFunding(ctx, time.Now())
					case k < 17:
						_, err = e.Stake(ctx, user, 50, func(ctx context.Context, tx pgx.Tx) error {
							_, err := tx.Exec(ctx, `insert into market_positions (user_id, forecast_id, outcome, side, question, url, price, contracts, cost)
								values ($1, $2, 'Nvidia', 'yes', 'Q?', 'https://polymarket.com/event/q', 0.5, 100, 50)`, user, forecast)
							return err
						})
					case k < 18 && r.IntN(5) == 0:
						_, err = e.ResetTo(ctx, user, []string{ModePerp, ModeStandard}[r.IntN(2)])
					default:
						_, err = e.Attribution(ctx, user)
					}
					var invalid *ValidationError // leverage after a reset to standard rules
					if err != nil && !errors.Is(err, ErrNoPosition) && !errors.Is(err, ErrInsufficient) && !errors.As(err, &invalid) {
						t.Error(err)
					}
				}
			})
		}
		wg.Wait()
		reconcile(t, engines[0], user)
	}
}
