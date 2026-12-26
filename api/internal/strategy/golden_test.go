package strategy

import (
	"crypto/sha256"
	"encoding/json"
	"flag"
	"fmt"
	"math"
	"math/rand/v2"
	"os"
	"runtime"
	"testing"

	"github.com/vincenttanjaya/Foretrade/api/internal/market"
)

var updateGolden = flag.Bool("update-golden", false, "rewrite testdata/backtest-golden.json (only when the plain engine is meant to change)")

// goldenCandles are seeded bars with trends, gaps, quiet spells and jumps.
func goldenCandles(seed uint64, interval string, n int) []market.Candle {
	rng := rand.New(rand.NewPCG(seed, 7))
	sec := market.BarSeconds(interval)
	out := make([]market.Candle, n)
	px, drift := 100.0, 0.0
	for i := range out {
		if i%60 == 0 {
			drift = rng.NormFloat64() * 0.004
		}
		o := px
		if rng.IntN(25) == 0 { // a gap between two bars
			o *= 1 + rng.NormFloat64()*0.02
		}
		c := max(o*(1+drift+rng.NormFloat64()*0.015), 1)
		hi, lo := max(o, c)*(1+rng.Float64()*0.012), min(o, c)*(1-rng.Float64()*0.012)
		out[i] = market.Candle{T: 1_700_006_400 + int64(i)*sec, O: o, H: hi, L: lo, C: c, V: 100 + rng.Float64()*400}
		px = c
	}
	return out
}

type goldenRow struct {
	Name     string  `json:"name"`
	Metrics  Metrics `json:"metrics"`
	Decide   string  `json:"decide"`   // from flat, at the last close
	Checksum string  `json:"checksum"` // SHA-256 of the whole Result's JSON
}

// TestBacktestGolden pins every number of the plain engine (no perp rules, no
// filters) over the built-ins and the specs the prompts teach, on fixed bars.
// The file was written by the engine as it was before those options existed.
func TestBacktestGolden(t *testing.T) {
	var specs []Spec
	for _, l := range labs {
		specs = append(specs, l.spec)
	}
	for _, e := range designExamples {
		var g generated
		if err := json.Unmarshal([]byte(e.reply), &g); err != nil {
			t.Fatal(err)
		}
		if len(g.Spec.sources()) > 0 { // rules over other bars came later: filters_test.go
			continue
		}
		specs = append(specs, g.Spec)
	}
	trailing := labs[7].spec // both ways, with every kind of exit
	trailing.Name, trailing.TrailingStopPct, trailing.TakeProfitPct, trailing.PositionPct = "Trailing both ways", 4, 12, 60
	feed := labs[0].spec // a quote feed annualizes on its own bars
	feed.Name, feed.Symbol = "Quote feed", market.QuoteFeeds[0].Symbol
	specs = append(specs, trailing, feed)

	got := make([]goldenRow, len(specs))
	for i, s := range specs {
		if err := s.Validate(); err != nil {
			t.Fatalf("%s: %v", s.Name, err)
		}
		c := goldenCandles(uint64(i+1), s.Interval, s.Bars)
		res, err := Backtest(s, c)
		if err != nil {
			t.Fatalf("%s: %v", s.Name, err)
		}
		if res.Metrics.Trades == 0 {
			t.Errorf("%s never traded: it pins nothing", s.Name)
		}
		b, err := json.Marshal(res)
		if err != nil {
			t.Fatal(err)
		}
		got[i] = goldenRow{s.Name, res.Metrics, Decide(s, c, "flat"), fmt.Sprintf("%x", sha256.Sum256(b))}
	}

	const file = "testdata/backtest-golden.json"
	if *updateGolden {
		b, _ := json.MarshalIndent(got, "", " ")
		if err := os.WriteFile(file, append(b, '\n'), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	b, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	var want []goldenRow
	if err := json.Unmarshal(b, &want); err != nil || len(want) != len(got) {
		t.Fatalf("golden file: %d rows, want %d: %v", len(want), len(got), err)
	}
	for i, w := range want {
		g := got[i]
		if gm, wm := fmt.Sprint(plainMetrics(g.Metrics)), fmt.Sprint(plainMetrics(w.Metrics)); g.Name != w.Name || g.Decide != w.Decide || gm != wm {
			t.Errorf("%s changed:\n got %s %s\nwant %s %s", w.Name, g.Decide, gm, w.Decide, wm)
		}
		// Other processors may fuse a multiply and an add, which moves a price's last bit.
		if runtime.GOARCH == "amd64" && g.Checksum != w.Checksum {
			t.Errorf("%s: the curve or the trades changed", w.Name)
		}
	}
}

// plainMetrics lays m's pointers out as values, for a comparison and a message.
func plainMetrics(m Metrics) []float64 {
	v := func(p *float64) float64 {
		if p == nil {
			return math.NaN()
		}
		return *p
	}
	return []float64{m.TotalReturnPct, v(m.AnnualizedReturnPct), m.BuyHoldReturnPct, m.Sharpe, v(m.Sortino), v(m.VolatilityAnnPct), m.MaxDrawdownPct,
		v(m.Calmar), v(m.WinRatePct), float64(m.Trades), m.ProfitFactor, m.ExposurePct, v(m.FeesPct), float64(m.StartT), float64(m.EndT), float64(m.Bars), v(m.BarsPerYear)}
}
