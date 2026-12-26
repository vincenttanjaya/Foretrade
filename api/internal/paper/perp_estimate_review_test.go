package paper

import (
	"math"
	"math/rand/v2"
	"testing"
)

// The same coin entered twice is one risk: when its price moves, both move.
func TestEstimateMarginOfOneSymbolTwice(t *testing.T) {
	_, one := EstimateMargin(1000, []PerpHolding{{"BTCUSDT", 0.1, 100_000, 10}})
	_, two := EstimateMargin(1000, []PerpHolding{{"BTCUSDT", 0.05, 100_000, 10}, {"BTCUSDT", 0.05, 100_000, 10}})
	if want := 9000 / (0.1 * (1 - 0.004 - PerpFeeRate)); math.Abs(*one[0]-want) > 1e-6 { // 90,390
		t.Fatalf("one position: %v, want %v", *one[0], want)
	}
	for i, p := range two {
		if p == nil || math.Abs(*p-*one[0]) > 1e-6 {
			t.Errorf("half %d: %v, want %v", i, show(p), *one[0])
		}
	}
	// A long and a short of the same size: no fall ends the long, and only the
	// maintenance of both sides, growing with the price, ends the short.
	_, both := EstimateMargin(1000, []PerpHolding{{"BTCUSDT", 0.1, 100_000, 10}, {"BTCUSDT", -0.1, 100_000, 10}})
	if both[0] != nil || both[1] == nil || *both[1] < 300_000 {
		t.Errorf("hedged: %v, %v", show(both[0]), show(both[1]))
	}
}

func show(p *float64) any {
	if p == nil {
		return nil
	}
	return *p
}

// However positions are split, each liquidation price is the first price of
// its symbol, on its losing side, at which the equity is down to the
// maintenance margin; and where there is none, no price gets there.
func TestEstimateMarginAgainstASearch(t *testing.T) {
	marks := map[string]float64{"BTCUSDT": 100_000, "NVDAUSDT": 200, "NOSUCHUSDT": 5}
	names := []string{"BTCUSDT", "NVDAUSDT", "NOSUCHUSDT"}
	found, none := 0, 0
	for seed := range uint64(400) {
		r := rand.New(rand.NewPCG(seed, 5))
		var hs []PerpHolding
		gross := 0.0
		for range 1 + r.IntN(5) {
			s := names[r.IntN(3)]
			v := 1000 * math.Exp(4*r.Float64())
			gross += v
			hs = append(hs, PerpHolding{s, v / marks[s] * float64(1-2*r.IntN(2)), marks[s], 10})
		}
		equity := gross * (0.15 + 0.5*r.Float64())
		// left is what stands above the maintenance margin with s at price x, by sums that merge one side of a symbol.
		left := func(s string, x float64) float64 {
			e, need := equity, 0.0
			type key struct {
				s    string
				long bool
			}
			size := map[key]float64{}
			for _, h := range hs {
				if h.Symbol == s {
					e += h.Qty * (x - h.Mark)
				}
				size[key{h.Symbol, h.Qty > 0}] += math.Abs(h.Qty)
			}
			for k, q := range size {
				at := marks[k.s]
				if k.s == s {
					at = x
				}
				m, _ := EstimateMargin(1, []PerpHolding{{k.s, q, at, 10}})
				need += m
			}
			return e - need
		}
		m, liq := EstimateMargin(equity, hs)
		if got := equity - left("", 0); math.Abs(got-m) > 1e-6 {
			t.Fatalf("seed %d: maintenance %v, want %v", seed, m, got)
		}
		for i, h := range hs {
			step := 0.99 // a long's losing side
			if h.Qty < 0 {
				step = 1.01
			}
			x := h.Mark
			for n := 0; n < 900 && left(h.Symbol, x) > 0; n++ {
				x *= step
			}
			crossed := left(h.Symbol, x) <= 0
			if p := liq[i]; p != nil && (*p < h.Mark) == (h.Qty > 0) && *p > h.Mark*1e-3 && *p < h.Mark*1e3 {
				if found++; !crossed || math.Abs(*p/x-1) > 0.011 || math.Abs(left(h.Symbol, *p)) > 1e-6*equity {
					t.Fatalf("seed %d, %+v of %+v on %v: %v, a search finds %v (%v)", seed, h, hs, equity, *p, x, crossed)
				}
			} else if none++; p == nil && crossed {
				t.Fatalf("seed %d, %+v of %+v on %v: no price, a search finds %v", seed, h, hs, equity, x)
			} else if p != nil && (*p < h.Mark) != (h.Qty > 0) {
				t.Fatalf("seed %d, %+v of %+v: %v is on its winning side", seed, h, hs, *p)
			}
		}
	}
	if found < 100 || none < 50 {
		t.Errorf("%d prices, %d without: the search proves little", found, none)
	}
}
