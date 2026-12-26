package paper

import (
	"context"
	"errors"
	"math/rand/v2"
	"sync"
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/vincenttanjaya/Foretrade/api/internal/market/markettest"
	"github.com/vincenttanjaya/Foretrade/api/internal/store/storetest"
)

// Orders, closes, the stop watcher, stop edits, stakes and their settlement,
// resets and reads of one account all at once: nothing deadlocks or fails, and the
// account that comes out is the one its surviving trades and stakes add up to.
func TestConcurrentWritersKeepTheLedger(t *testing.T) {
	pool := storetest.Schema(t)
	user := storetest.User(t, pool)
	e := NewEngine(pool, testMarketClient(markettest.New(t).URL))
	ctx := context.Background()
	mark, err := e.market.Price(ctx, "SOL")
	if err != nil {
		t.Fatal(err)
	}
	forecasts := []string{forecastRow(t, pool, user), forecastRow(t, pool, user)}
	var wg sync.WaitGroup
	for w := range 8 {
		wg.Go(func() {
			r := rand.New(rand.NewPCG(uint64(w), 7))
			for range 25 {
				var err error
				switch k := r.IntN(20); {
				case k < 8:
					req := OrderRequest{Symbol: "SOL", Side: []string{"buy", "sell"}[r.IntN(2)], Notional: ptr(10 + 5000*r.Float64())}
					if req.Side == "buy" && k < 4 { // armed so the next watcher pass fires it
						req.StopLoss = ptr(mark * 1.0001)
					}
					_, _, err = e.Order(ctx, user, req)
				case k < 11:
					_, _, err = e.Close(ctx, user, "SOL", "manual")
				case k < 14:
					err = e.checkStops(ctx)
				case k < 15:
					err = e.SetStop(ctx, user, "SOL", mark*0.9)
				case k < 17:
					f := forecasts[r.IntN(2)]
					_, err = e.Stake(ctx, user, 50, func(ctx context.Context, tx pgx.Tx) error {
						_, err := tx.Exec(ctx, `insert into market_positions (user_id, forecast_id, outcome, side, question, url, price, contracts, cost)
							values ($1, $2, 'Nvidia', 'yes', 'Q?', 'https://polymarket.com/event/q', 0.5, 100, 50)`, user, f)
						return err
					})
				case k < 18:
					err = pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
						if _, err := e.LockTx(ctx, tx, user, nil); err != nil { // as every caller does: a stake can't slip in while this settles
							return err
						}
						return SettleTx(ctx, tx, forecasts, []string{"Nvidia", "Apple"}[r.IntN(2)])
					})
				case k < 19 && r.IntN(4) == 0:
					_, err = e.Reset(ctx, user)
				default:
					_, err = e.Attribution(ctx, user)
				}
				var invalid *ValidationError // a stop on the wrong side of a flipped position
				if err != nil && !errors.Is(err, ErrNoPosition) && !errors.Is(err, ErrInsufficient) && !errors.As(err, &invalid) {
					t.Error(err)
				}
			}
		})
	}
	wg.Wait()

	p, trades, stakes, err := e.history(ctx, user)
	if err != nil {
		t.Fatal(err)
	}
	cash, qty, realized := StartingBalance-p.PredictionStakes, 0.0, 0.0
	for _, tr := range trades {
		cash += -signedQty(tr)*tr.Price - tr.Fee
		qty += signedQty(tr)
		realized += tr.RealizedPnl
	}
	for _, s := range stakes {
		cash += s.pnl
		realized += s.pnl
	}
	held := 0.0
	for _, pos := range p.Positions {
		held += pos.Qty
	}
	if len(trades) == 0 || !cents(p.Cash, cash) || !cents(held*mark, qty*mark) || !cents(p.RealizedPnl, realized) ||
		!cents(p.Equity, StartingBalance+p.RealizedPnl+p.UnrealizedPnl) {
		t.Fatalf("%d trades, %d stakes: %+v, want cash %v qty %v realized %v", len(trades), len(stakes), p, cash, qty, realized)
	}
}
