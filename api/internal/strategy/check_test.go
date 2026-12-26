package strategy

import (
	"context"
	"math"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/vincenttanjaya/Foretrade/api/internal/market"
)

// noise is a price nobody can predict: bars whose moves have no memory and no
// drift. follow makes it predictable: the next move leans the way of the last 10.
func noise(seed uint64, n int, follow float64) []market.Candle {
	rng := rand.New(rand.NewPCG(seed, 99))
	out := make([]market.Candle, n)
	px := 100.0
	for i := range out {
		lean := 0.0
		if i > 10 {
			lean = follow * math.Copysign(1, out[i-1].C-out[i-11].C)
		}
		o := px
		c := o * math.Exp(lean+rng.NormFloat64()*.01-.00005)
		hi, lo := max(o, c)*(1+rng.ExpFloat64()*.002), min(o, c)*(1-rng.ExpFloat64()*.002)
		out[i] = market.Candle{T: 1_700_006_400 + int64(i)*4*3600, O: o, H: hi, L: lo, C: c, V: 1}
		px = c
	}
	return out
}

// tried are rules of every shape: trend and reversal, one side and both, with
// stops and targets, and one that is always in the market.
func tried() map[string]Spec {
	base := Spec{Symbol: "BTC", Interval: "4h", Bars: 1500, PositionPct: 100}
	cross := base
	cross.LongEntry, cross.LongExit = all(when(ind("ema", 10), "crosses_above", ind("ema", 30))), all(when(ind("ema", 10), "crosses_below", ind("ema", 30)))
	dip := base
	dip.StopLossPct, dip.TakeProfitPct = 4, 3
	dip.LongEntry, dip.LongExit = all(when(ind("rsi", 14), "crosses_below", Indicator{Kind: "const", Value: num(32)})), all(when(ind("rsi", 14), "crosses_above", Indicator{Kind: "const", Value: num(55)}))
	both := base
	both.LongEntry, both.ShortEntry = all(when(price, "crosses_above", trail("supertrend", 10, 3))), all(when(price, "crosses_below", trail("supertrend", 10, 3)))
	stopped := base
	stopped.StopLossPct, stopped.FeePct = 2, .05
	stopped.ShortEntry, stopped.ShortExit = all(when(price, "crosses_below", ind("lowest", 20))), all(when(price, "crosses_above", ind("highest", 10)))
	return map[string]Spec{"cross": cross, "dip with stop and target": dip, "both ways, always in": both, "short with a stop": stopped}
}

func checked(t *testing.T, s Spec, c []market.Candle, p func(int) *perp) *backtested {
	t.Helper()
	b, err := ready(s, c, nil, p)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// On noise a rule is no better than its own trades at random dates: over many
// histories it lands anywhere from 0 to 100%, on average at 50, and it passes
// for better than luck about one time in twenty.
func TestLuckOnNoise(t *testing.T) {
	const histories = 150
	for name, s := range tried() {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			var got []float64
			for seed := range uint64(histories) {
				b := checked(t, s, noise(seed+1, 1000, 0), nil)
				runs, err := b.randomRuns(context.Background(), 200)
				if err != nil {
					t.Fatal(err)
				}
				if len(b.run.trades) >= minLuckTrades {
					got = append(got, betterThan(b.returned(), runs))
				}
			}
			sum, high, low := 0.0, 0, 0
			for _, x := range got {
				sum += x
				if x >= beatsLuck {
					high++
				}
				if x < 100-beatsLuck {
					low++
				}
			}
			mean := sum / float64(len(got))
			t.Logf("%d histories: %.1f%% on average, %d pass, %d are as far below", len(got), mean, high, low)
			if len(got) < histories*2/3 || mean < 42 || mean > 58 {
				t.Errorf("noise lands at %.1f%% on average over %d histories", mean, len(got))
			}
			if share := float64(high) / float64(len(got)); share > .1 { // 5% at most over many more histories
				t.Errorf("noise passes for better than luck %.0f%% of the time", share*100)
			}
		})
	}
}

// A rule that catches something real lands high, and one that trades against it low.
func TestLuckFindsAPlantedEdge(t *testing.T) {
	follows, fades := tried()["cross"], tried()["dip with stop and target"]
	fades.StopLossPct, fades.TakeProfitPct = 0, 0
	for seed := range uint64(5) {
		c := noise(seed+1, 1500, .0025)
		b := checked(t, follows, c, nil)
		got, err := b.check(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		if got.Luck.BetterThanPct == nil || *got.Luck.BetterThanPct < beatsLuck || got.Luck.Flag {
			t.Errorf("seed %d: a planted edge lands at %+v", seed, got.Luck)
		}
		b = checked(t, fades, c, nil)
		runs, _ := b.randomRuns(context.Background(), 200)
		if x := betterThan(b.returned(), runs); x > 50 {
			t.Errorf("seed %d: trading against it lands at %.0f%%", seed, x)
		}
	}
}

// Random runs keep what the real one had: the trades, their sides and how long
// they last. A stop cuts a random trade once, not a trade it had already cut.
func TestRandomRunsKeepTheTrades(t *testing.T) {
	s := tried()["both ways, always in"]
	c := noise(3, 800, 0)
	b := checked(t, s, c, nil)
	count := func(r simulation) (trades, longs, held int) {
		for _, o := range r.outcomes {
			held += o.bars
			if o.side > 0 {
				longs++
			}
		}
		return len(r.outcomes), longs, held
	}
	rng := rand.New(rand.NewPCG(1, 1))
	redraw := func(b *backtested) simulation {
		d := redrawn{trades: b.planned(), waits: make([]int, len(b.run.outcomes))}
		b.draw(rng, &d)
		return simulate(b.s, b.candles, &d, b.start, nil)
	}
	n, l, h := count(b.run)
	for range 20 {
		if n2, l2, h2 := count(redraw(b)); n2 != n || l2 != l || h2 != h {
			t.Fatalf("%d trades, %d long, %d bars; the run had %d, %d, %d", n2, l2, h2, n, l, h)
		}
	}
	for k, p := range b.planned() {
		if p.bars != b.run.outcomes[k].bars {
			t.Errorf("trade %d: the rules held it %d bars, the plan says %d", k, b.run.outcomes[k].bars, p.bars)
		}
	}
	cut := 0
	for seed := range uint64(20) {
		b := checked(t, tried()["short with a stop"], noise(seed+1, 800, 0), nil)
		for k, p := range b.planned() {
			o := b.run.outcomes[k]
			if reason := b.run.trades[k].Reason; p.bars < o.bars || reason == "signal" && p.bars != o.bars {
				t.Errorf("trade %d ended by %s after %d bars, the plan holds it %d", k, reason, o.bars, p.bars)
			}
			if p.bars > o.bars {
				cut++
			}
		}
	}
	if cut == 0 {
		t.Error("no trade was cut by its stop: nothing was tested")
	}

	x, _ := b.randomRuns(context.Background(), 50)
	y, _ := b.randomRuns(context.Background(), 50)
	if !slices.Equal(x, y) {
		t.Error("the same run is checked differently the second time")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := b.check(ctx); err == nil {
		t.Error("a cancelled check goes on")
	}

	p := &perp{terms: freeTerms(), leverage: 20, share: 1, usd: 100}
	b = checked(t, tried()["cross"], c, func(int) *perp { return p })
	got, err := b.check(context.Background())
	if err != nil || got.Leverage != 20 || got.Luck.LowPct > -90 { // 20× on 1% bars: random dates get liquidated too
		t.Errorf("20×: %+v %v", got, err)
	}
}

// A plan opens a trade anew on the side it was on: two trades, two entries and two fees.
func TestRedrawnReopens(t *testing.T) {
	flat := [4]float64{100, 100, 100, 100}
	d := redrawn{trades: []planned{{1, 2}, {1, 2}}, waits: []int{0, 0}}
	r := simulate(Spec{PositionPct: 100, FeePct: 1}, bars(flat, flat, flat, flat, flat), &d, 0, nil)
	if len(r.trades) != 2 || r.trades[0].Side != "long" || r.trades[1].Side != "long" || r.outcomes[0].bars != 2 || r.outcomes[1].bars != 2 {
		t.Fatalf("%+v", r.trades)
	}
}

func TestBetterThan(t *testing.T) {
	if got := betterThan(2, []float64{1, 2, 3, 0}); got != 62.5 {
		t.Errorf("a tie counts half: %v", got)
	}
	if got := quantile([]float64{0, 1, 2, 3, 4}, .5); got != 2 {
		t.Errorf("middle %v", got)
	}
}

func TestCheckVerdicts(t *testing.T) {
	run := func(s Spec, c []market.Candle) *Check {
		t.Helper()
		got, err := checked(t, s, c, nil).check(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	s := tried()["cross"]
	if got := run(s, noise(1, 260, 0)); got.Verdict != "few" || got.Luck.BetterThanPct != nil || !strings.HasPrefix(got.Headline, "Too few trades to tell") || !strings.Contains(got.Luck.Read, "too few to tell") {
		t.Errorf("few trades: %+v %+v", got, got.Luck)
	}
	never := s
	never.LongEntry = all(when(price, ">", Indicator{Kind: "const", Value: num(1e9)}))
	if got := run(never, noise(1, 300, 0)); got.Verdict != "none" || got.Luck != nil || got.Costs != nil {
		t.Errorf("no trades: %+v", got)
	}
	if got := run(s, noise(2, 1500, .0025)); got.Verdict != "unclear" || got.Luck.Flag || !strings.Contains(got.Headline, "16 trades are too few") {
		t.Errorf("an edge over 16 trades is not proof: %+v", got)
	}
	edge := run(s, noise(2, 3000, .0025))
	if edge.Verdict != "passed" && edge.Verdict != "fragile" || edge.Parts == nil || edge.Best == nil || edge.Nearby == nil || edge.TotalReturnPct <= 0 {
		t.Errorf("an edge: %+v", edge)
	}
	if edge.Nearby.Flag || edge.Nearby.Tried != 24 || len(edge.Nearby.Cells) != 5 {
		t.Errorf("an edge of its kind has no cliff: %+v", edge.Nearby)
	}
	if mid := edge.Nearby.Cells[2][2].ReturnPct; mid == nil || *mid != edge.TotalReturnPct {
		t.Errorf("the middle of the grid is not the run itself: %v, %v", mid, edge.TotalReturnPct)
	}
}

// The edge that lives in one part, and the one that is two trades.
func TestCheckPartsAndBest(t *testing.T) {
	// Predictable for the first 70%, noise after it.
	good, bad := noise(4, 1050, .004), noise(5, 450, 0)
	c := slices.Clone(good)
	k := good[len(good)-1].C / 100
	for i, b := range bad {
		b.T = good[len(good)-1].T + int64(i+1)*4*3600
		b.O, b.H, b.L, b.C = b.O*k, b.H*k, b.L*k, b.C*k
		c = append(c, b)
	}
	s := tried()["cross"]
	s.FeePct = .2
	b := checked(t, s, c, nil)
	p := b.parts()
	if !p.Flag || p.Earlier.TotalReturnPct <= p.Later.TotalReturnPct || p.Earlier.EndT >= p.Later.StartT || *p.Earlier.PerTradePct <= *p.Later.PerTradePct {
		t.Errorf("an edge that stopped: %+v", p)
	}
	b.run = simulation{equity: []float64{100, 121}, outcomes: []outcome{{ret: .15}, {ret: -.02}, {ret: .1}, {ret: -.03}, {ret: .01}}}
	if got := b.best(); !got.Flag || got.WithoutPct != round2((.98*.97*1.01-1)*100) || !strings.Contains(got.Read, "those two made the whole gain") {
		t.Errorf("without the best two: %+v", got)
	}
	b.run.outcomes = b.run.outcomes[:2]
	if b.best() != nil {
		t.Error("nothing is left without two of two")
	}
}

// Leaving no trade out gives the run's own end: the product is the account.
func TestOutcomesMultiplyToTheEnd(t *testing.T) {
	for name, s := range tried() {
		s.FeePct = .05
		b := checked(t, s, noise(7, 900, 0), nil)
		end := 100.0
		for _, o := range b.run.outcomes {
			end *= 1 + o.ret
		}
		if math.Abs(end-100-b.returned()) > 1e-6 {
			t.Errorf("%s: %v, the run ended at %v", name, end-100, b.returned())
		}
	}
}

func TestSettings(t *testing.T) {
	names := func(s Spec) (out []string) {
		for _, x := range settings(s) {
			out = append(out, x.Label)
		}
		return out
	}
	if got := names(tried()["dip with stop and target"]); !slices.Equal(got, []string{"RSI of 14 bars", "RSI level 32", "RSI level 55", "Stop loss 4%", "Take profit 3%"}) {
		t.Errorf("%q", got)
	}
	if got := names(tried()["both ways, always in"]); !slices.Equal(got, []string{"SuperTrend of 10 bars", "SuperTrend distance of 3 ATRs"}) {
		t.Errorf("%q", got)
	}
	// One number everywhere it stands: both sides of a flip, the MACD and its signal line.
	s := labs[3].spec
	list := settings(s)
	moved := s.clone()
	list[0].set(&moved, 10)
	for _, in := range moved.indicators() {
		if in.Kind != "const" && in.Fast != 10 {
			t.Errorf("%+v kept its own", in)
		}
	}
	if s.LongEntry.All[0].Left.Fast != 12 {
		t.Error("the spec itself was changed")
	}
	dip := tried()["dip with stop and target"]
	for _, x := range settings(dip) {
		if x.Label == "RSI level 32" {
			m := dip.clone()
			x.set(&m, 40)
			if *m.LongEntry.All[0].Right.Value != 40 || *m.LongExit.All[0].Right.Value != 55 {
				t.Errorf("%+v", m.LongEntry)
			}
		}
	}
	for _, c := range []struct {
		now   float64
		whole bool
		want  []float64
	}{{20, true, []float64{16, 18, 20, 22, 24}}, {3, true, []float64{1, 2, 3, 4, 5}}, {1, true, []float64{1, 2, 3}}, {3, false, []float64{2.4, 2.7, 3, 3.3, 3.6}}, {400, true, []float64{320, 360, 400}}} {
		if got := around(c.now, c.whole); !slices.Equal(got, c.want) {
			t.Errorf("around %v: %v", c.now, got)
		}
	}
}

// A cliff: one length happens to fit a cycle, its neighbours do not.
func TestNearbyFlagsACliff(t *testing.T) {
	c := noise(1, 600, 0)
	b := checked(t, tried()["cross"], c, nil)
	b.run.equity[len(b.run.equity)-1] = 100_000 // as if these settings alone had made it
	got, err := b.nearby(context.Background())
	if err != nil || !got.Flag || !strings.Contains(got.Read, "A small change breaks it") {
		t.Errorf("%+v %v", got, err)
	}
}

func TestCheckIsQuick(t *testing.T) {
	s := tried()["both ways, always in"]
	b := checked(t, s, noise(1, 3000, 0), nil)
	at := time.Now()
	if _, err := b.check(context.Background()); err != nil {
		t.Fatal(err)
	}
	took := time.Since(at)
	t.Logf("3000 bars: %v", took)
	if took > 20*time.Second { // about a tenth of a second on an idle core; this is a guard, not a measure
		t.Errorf("a check takes %v", took)
	}
}
