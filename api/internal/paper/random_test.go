package paper

import (
	"context"
	"errors"
	"math"
	"math/rand/v2"
	"testing"
	"time"

	"github.com/vincenttanjaya/Foretrade/api/internal/market/markettest"
	"github.com/vincenttanjaya/Foretrade/api/internal/store/storetest"
)

// naive is a second account model that shares no code with the engine: a
// position is a pile of same-sign units at the price each was bought at, a
// reduction takes the same share of every unit, and the money is a running sum.
type naive struct {
	cash, realized float64
	opens          int                     // trades that opened or added
	units          map[string][][2]float64 // signed qty, price
	exits          map[string]*naiveExits  // exits_random_test.go
}

func newNaive() *naive {
	return &naive{cash: 100_000, units: map[string][][2]float64{}, exits: map[string]*naiveExits{}}
}

func (n *naive) qty(sym string) (q float64) {
	for _, u := range n.units[sym] {
		q += u[0]
	}
	return q
}

func (n *naive) cost(sym string) (c float64) {
	for _, u := range n.units[sym] {
		c += u[0] * u[1]
	}
	return c
}

func (n *naive) fill(sym string, signed, price float64) {
	fee := math.Abs(signed) * price / 1000
	n.cash -= signed*price + fee
	n.realized -= fee
	held := n.qty(sym)
	switch over := math.Abs(signed) / math.Abs(held); {
	case held*signed >= 0: // open or add
	case over < 1-1e-9:
		n.realized -= signed*price + n.cost(sym)*over
		for i := range n.units[sym] {
			n.units[sym][i][0] *= 1 - over
		}
		return
	default: // close, or flip and open the rest
		n.realized += held*price - n.cost(sym)
		delete(n.units, sym)
		delete(n.exits, sym)
		if signed += held; over < 1+1e-9 {
			return
		}
	}
	n.opens++
	n.units[sym] = append(n.units[sym], [2]float64{signed, price})
}

// Random opens, adds, partial closes, flips, baskets, refusals, closes, exits
// with the watcher working them, and resets through the real engine must agree with the naive model after every
// step, and the trade log must rebuild the same account: replayed equity, and
// P&L by source summing to the total. Seeded, so a failure repeats.
func TestRandomOrdersMatchANaiveLedger(t *testing.T) {
	pool := storetest.Pool(t)
	bin := markettest.New(t)
	e := NewEngine(pool, testMarketClient(bin.URL))
	ctx := context.Background()
	pairs := map[string]string{"BTC": "BTCUSDT", "SOL": "SOLUSDT", "DOGE": "DOGEUSDT"}
	symbols := []string{"BTC", "SOL", "DOGE"}
	sources := []string{"manual", "agent", "copilot", "portfolio", "autopilot"}

	stops, targets, parts := 0, 0, 0
	for seed := range uint64(4) {
		r := rand.New(rand.NewPCG(seed, 42))
		user := storetest.User(t, pool)
		model := newNaive()
		marks := map[string]float64{"BTC": 100_000, "SOL": 200, "DOGE": 0.01}
		move := func() {
			for _, sym := range symbols {
				marks[sym] *= math.Exp(r.NormFloat64() * 0.02)
				bin.SetPrice(pairs[sym], marks[sym])
			}
			if _, err := e.market.FreshAssets(ctx); err != nil {
				t.Fatal(err)
			}
		}
		move()
		filled, refused, flips := 0, 0, 0
		for step := range 200 {
			if r.IntN(2) == 0 {
				move()
				if err := e.checkStops(ctx); err != nil {
					t.Fatal(err)
				}
				for _, sym := range symbols {
					s, n := model.work(sym, marks[sym], 0.001, func(signed, price float64) { model.fill(sym, signed, price) })
					stops, targets = stops+s, targets+n
				}
			}
			var trades []Trade
			var p Portfolio
			var err error
			before := map[string]float64{}
			for _, sym := range symbols {
				before[sym] = model.qty(sym)
			}
			switch k := r.IntN(66); {
			case k >= 50:
				sym := symbols[r.IntN(3)]
				if k < 61 {
					model.setExits(t, r, e, user, sym, marks[sym], 0.001)
				} else if model.closePart(t, r, e, user, sym, marks[sym], 0.001, func(signed, price float64) { model.fill(sym, signed, price) }) {
					parts++
				}
				p, err = e.Portfolio(ctx, user)
			case k == 0 && step > 60:
				p, err = e.Reset(ctx, user)
				model = newNaive()
			case k < 5:
				var tr Trade
				tr, p, err = e.Close(ctx, user, symbols[r.IntN(3)], "manual")
				if err == nil {
					trades = []Trade{tr}
				}
			default:
				reqs := make([]OrderRequest, 1+r.IntN(8)/6)
				for i := range reqs {
					sym := symbols[r.IntN(3)]
					req := OrderRequest{Symbol: sym, Side: []string{"buy", "sell"}[r.IntN(2)], Source: sources[r.IntN(5)]}
					if held := math.Abs(before[sym]); held > 0 && r.IntN(3) == 0 {
						req.Qty = ptr(held * []float64{0.1, 0.5, 1. / 3, 1, 1.7}[r.IntN(5)])
					} else {
						req.Notional = ptr(10 + math.Pow(10, 1+r.Float64()*4))
					}
					reqs[i] = req
				}
				trades, p, err = e.Orders(ctx, user, reqs)
			}
			switch {
			case errors.Is(err, ErrInsufficient), errors.Is(err, ErrNoPosition):
				refused++
				if p, err = e.Portfolio(ctx, user); err != nil {
					t.Fatal(err)
				}
			case err != nil:
				t.Fatalf("seed %d step %d: %v", seed, step, err)
			}
			for _, tr := range trades {
				filled++
				signed, price := tr.Qty, marks[tr.Symbol]*1.0002
				if tr.Side == "sell" {
					signed, price = -tr.Qty, marks[tr.Symbol]*0.9998
				}
				wantRealized, held := model.realized, model.qty(tr.Symbol)
				model.fill(tr.Symbol, signed, price)
				model.follow(tr.Symbol, marks[tr.Symbol], 0.001)
				if held*model.qty(tr.Symbol) < 0 {
					flips++
				}
				wantRealized = model.realized - wantRealized
				if !cents(tr.Price*tr.Qty, price*tr.Qty) || !cents(tr.Fee, tr.Qty*price/1000) || !cents(tr.RealizedPnl, wantRealized) {
					t.Fatalf("seed %d step %d: trade %+v, want price %v realized %v", seed, step, tr, price, wantRealized)
				}
			}
			if after, err := e.Portfolio(ctx, user); err != nil || !cents(after.Equity, p.Equity) || !cents(after.Cash, p.Cash) || after.Revision != p.Revision {
				t.Fatalf("seed %d step %d: returned %+v, stored %+v (%v)", seed, step, p, after, err)
			}

			equity, gross, held := model.cash, 0.0, 0
			for _, sym := range symbols {
				q := model.qty(sym)
				equity += q * marks[sym]
				gross += math.Abs(q * marks[sym])
				var pos Position
				for _, x := range p.Positions {
					if x.Symbol == sym {
						pos = x
					}
				}
				if q != 0 {
					held++
					model.sameExits(t, pos)
				}
				if (q == 0) != (pos.Qty == 0) || !cents(pos.Qty*marks[sym], q*marks[sym]) || !cents(pos.Qty*pos.AvgPrice, model.cost(sym)) ||
					!cents(pos.UnrealizedPnl, q*marks[sym]-model.cost(sym)) {
					t.Fatalf("seed %d step %d %s: position %+v, want qty %v cost %v", seed, step, sym, pos, q, model.cost(sym))
				}
			}
			if !cents(p.Cash, model.cash) || !cents(p.RealizedPnl, model.realized) || !cents(p.Equity, equity) || !cents(p.GrossExposure, gross) ||
				!cents(p.Equity, StartingBalance+p.RealizedPnl+p.UnrealizedPnl) || !cents(p.TotalPnl, equity-StartingBalance) || len(p.Positions) != held {
				t.Fatalf("seed %d step %d: portfolio %+v, want cash %v realized %v equity %v gross %v", seed, step, p, model.cash, model.realized, equity, gross)
			}
			if step%10 != 9 {
				continue
			}
			_, log, _, err := e.history(ctx, user)
			if err != nil {
				t.Fatal(err)
			}
			end := replay(StartingBalance, log, nil, []int64{time.Now().Unix() + 1}, func(sym string, _ int64) float64 { return marks[sym] })
			if !cents(end[0].V, equity) {
				t.Fatalf("seed %d step %d: replayed equity %v, want %v", seed, step, end[0].V, equity)
			}
			a, err := e.Attribution(ctx, user)
			if err != nil {
				t.Fatal(err)
			}
			total, fees, wantFees, opens := 0.0, 0.0, 0.0, 0
			for _, s := range a.Sources {
				total += s.TotalPnl
				fees += s.Fees
				opens += s.Trades
			}
			for _, tr := range log {
				wantFees += tr.Fee
			}
			if !cents(total, equity-StartingBalance) || !cents(a.TotalPnl, total) || !cents(fees, wantFees) || opens != model.opens {
				t.Fatalf("seed %d step %d: attribution %+v, want total %v fees %v opens %d", seed, step, a, equity-StartingBalance, wantFees, model.opens)
			}
		}
		if filled < 60 || refused == 0 || flips == 0 {
			t.Errorf("seed %d exercised too little: %d fills, %d refusals, %d flips", seed, filled, refused, flips)
		}
	}
	if stops < 15 || targets < 20 || parts < 40 {
		t.Errorf("exercised too little: %d stops, %d targets, %d partial closes", stops, targets, parts)
	}
}

// cents reports that two dollar amounts agree to a thousandth of a cent.
func cents(a, b float64) bool { return math.Abs(a-b) < 1e-5 }
