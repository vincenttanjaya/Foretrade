package strategy

import (
	"encoding/json"
	"math"
	"math/rand/v2"
	"testing"

	"github.com/vincenttanjaya/Foretrade/api/internal/market"
)

func trail(kind string, period int, mult float64) Indicator {
	return Indicator{Kind: kind, Period: period, Multiplier: mult}
}

// flips is the pair of rules a SuperTrend or ATR-stop script's Buy and Sell
// labels become.
func flips(line Indicator) Spec {
	return Spec{Name: "t", Symbol: "BTC", Interval: "1h", Bars: 1000, PositionPct: 100,
		LongEntry:  all(when(price, "crosses_above", line)),
		ShortEntry: all(when(price, "crosses_below", line))}
}

func randomWalk(seed uint64, n int) []market.Candle {
	r := rand.New(rand.NewPCG(seed, 1))
	bars, px := make([]bar, n), 100.0
	for i := range bars {
		vol := px * 0.01 * math.Exp(r.NormFloat64()*0.6)
		next := max(1, px+vol*r.NormFloat64())
		bars[i] = bar{px, max(px, next) + vol*r.ExpFloat64()/2, max(0.5, min(px, next)-vol*r.ExpFloat64()/2), next}
		px = next
	}
	return series(bars...)
}

// The candles of market's TestTrendLinesByHand: with ATR(2) × 1 SuperTrend
// turns up on bar 2, down on bar 5 and up on bar 7; the ATR stop's line starts
// on bar 1, under the price, and is crossed on bars 5 and 7. Each label's
// trade fills at the next bar's open.
func TestTrendFlipsFillOnTheNextOpen(t *testing.T) {
	c := series(bar{10, 11, 9, 10}, bar{10, 12, 10, 11}, bar{11, 15, 11, 14.5}, bar{14.5, 15, 13, 14}, bar{14, 14, 12, 12.5},
		bar{12.5, 12.5, 10, 10.5}, bar{10.5, 11, 9, 9.5}, bar{9.5, 13.5, 9.5, 13}, bar{13, 14, 12.5, 13.5})
	for kind, want := range map[string][]Trade{
		"supertrend": {{Side: "long", EntryT: c[3].T, ExitT: c[6].T, Reason: "signal"}, {Side: "short", EntryT: c[6].T, ExitT: c[8].T, Reason: "signal"},
			{Side: "long", EntryT: c[8].T, ExitT: c[8].T, Reason: "end"}},
		"atr_stop": {{Side: "short", EntryT: c[6].T, ExitT: c[8].T, Reason: "signal"}, {Side: "long", EntryT: c[8].T, ExitT: c[8].T, Reason: "end"}},
	} {
		res := run(t, flips(trail(kind, 2, 1)), c)
		if res.Metrics.StartT != c[1].T || len(res.Trades) != len(want) {
			t.Fatalf("%s: from %d, trades %+v", kind, res.Metrics.StartT, res.Trades)
		}
		for i, tr := range res.Trades {
			if w := want[i]; tr.Side != w.Side || tr.EntryT != w.EntryT || tr.ExitT != w.ExitT || tr.Reason != w.Reason {
				t.Errorf("%s trade %d: %+v, want %+v", kind, i, tr, w)
			}
		}
	}
}

// every is one indicator of each kind the rules know.
var every = []Indicator{{Kind: "price"}, {Kind: "volume"}, ind("sma", 9), ind("ema", 9), ind("wma", 9), ind("hma", 9), ind("rsi", 9), ind("roc", 9),
	ind("atr", 9), ind("adx", 9), ind("highest", 9), ind("lowest", 9), ind("volume_sma", 9), trail("supertrend", 9, 2), trail("atr_stop", 9, 2),
	{Kind: "stoch_k", Period: 9, Smooth: 3}, {Kind: "stoch_d", Period: 9, Smooth: 3, Signal: 4}, {Kind: "bb_upper", Period: 9, StdDev: 2},
	{Kind: "bb_lower", Period: 9, StdDev: 2}, {Kind: "macd", Fast: 5, Slow: 9, Signal: 4}, {Kind: "macd_signal", Fast: 5, Slow: 9, Signal: 4}}

// Validate accepts every kind as written, the evaluator computes it, and no
// value reads a later bar.
func TestEveryIndicatorIsKnownAndCausal(t *testing.T) {
	c := randomWalk(4, 160)
	ev := newEvaluator(c)
	for _, in := range every {
		same := in
		if err := same.validate(); err != nil || same != in {
			t.Fatalf("%+v: %v, canonicalized to %+v", in, err, same)
		}
		full := ev.series(in)
		if len(full) != len(c) || math.IsNaN(full[len(c)-1]) {
			t.Fatalf("%s: %d values", in.Kind, len(full))
		}
		for i := range c {
			if part := newEvaluator(c[:i+1]).series(in); math.Float64bits(part[i]) != math.Float64bits(full[i]) && !(math.IsNaN(part[i]) && math.IsNaN(full[i])) {
				t.Fatalf("%s: bar %d is %v without the later bars, %v with them", in.Kind, i, part[i], full[i])
			}
		}
	}
}

func TestTrendIndicatorsValidateAndCache(t *testing.T) {
	for _, bad := range []Indicator{trail("supertrend", 0, 3), trail("supertrend", 401, 3), trail("supertrend", 10, 0), trail("atr_stop", 10, -1),
		trail("atr_stop", 10, 10.5), trail("supertrend", 10, math.NaN()), {Kind: "stoch_k", Period: 14}, {Kind: "stoch_d", Period: 14, Smooth: 3}, ind("hma", 1), ind("adx", 0)} {
		if err := bad.validate(); err == nil {
			t.Errorf("%+v accepted", bad)
		}
	}
	// Fields a kind does not use are dropped, so equal indicators compare equal and share one series.
	var in Indicator
	if err := json.Unmarshal([]byte(`{"kind":"supertrend","period":10,"multiplier":3,"fast":4,"stdDev":2,"smooth":1}`), &in); err != nil || in.validate() != nil || in != trail("supertrend", 10, 3) {
		t.Fatalf("canonicalized to %+v, %v", in, err)
	}
	ev := newEvaluator(randomWalk(5, 200))
	seen := map[*float64]Indicator{}
	for _, in := range append(every[:len(every):len(every)], trail("supertrend", 9, 3), trail("supertrend", 8, 2), trail("atr_stop", 9, 3),
		Indicator{Kind: "stoch_k", Period: 9, Smooth: 1}, Indicator{Kind: "stoch_d", Period: 9, Smooth: 1, Signal: 4}) {
		s := ev.series(in)
		if other, ok := seen[&s[0]]; ok {
			t.Errorf("%+v and %+v share a series", in, other)
		}
		if seen[&s[0]] = in; &ev.series(in)[0] != &s[0] {
			t.Errorf("%+v computed twice", in)
		}
	}
}

// An ATR trail's state depends on every bar since the last turn, so a run that
// starts from fewer bars must still reach the full history's signals: the
// forward run from warmBars, and autopilot from its newest 1000 closed bars
// (step's window) where the backtest saw up to 3000.
func TestTrailsConvergeFromFewerBars(t *testing.T) {
	const autopilotBars = 1000
	total := 0
	for _, kind := range []string{"supertrend", "atr_stop"} {
		for _, p := range []struct {
			period int
			mult   float64
			warm   int
		}{{10, 1, 120}, {10, 3, 200}, {22, 3, 296}, {50, 3, 520}, {10, 10, 480}} {
			s := flips(trail(kind, p.period, p.mult))
			if got := warmBars(s); got != p.warm {
				t.Errorf("%s(%d, %g): %d warm bars, want %d", kind, p.period, p.mult, got, p.warm)
			}
			off, n := 0, 0
			for seed := range uint64(6) {
				c := randomWalk(seed, 3000)
				full := newEvaluator(c).signals(s)
				for from := 1100; from < 2900; from += 100 {
					for _, before := range []int{p.warm, autopilotBars} {
						part := newEvaluator(c[from-before : from+100]).signals(s)
						for i := range 100 { // the bars after the warm-up, as the run replays them
							if n++; full.next(0, from+i) != part.next(0, before+i) {
								off++
							}
							total += full.next(0, from+i) & 1
						}
					}
				}
			}
			if off*2000 > n { // the seed can still move a band by a hair
				t.Errorf("%s(%d, %g): %d of %d bars signal differently on the shorter history", kind, p.period, p.mult, off, n)
			}
		}
	}
	if total < 1000 {
		t.Fatalf("only %d signals compared", total)
	}
}
