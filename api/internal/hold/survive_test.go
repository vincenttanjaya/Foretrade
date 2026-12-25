package hold

import (
	"math"
	"math/rand/v2"
	"testing"

	"github.com/vincenttanjaya/Foretrade/api/internal/paper"
)

var flat = Terms{Venue: "Test", MaxLeverage: 20, FeeRate: 0.001, Tiers: []paper.PerpTier{{UpTo: 1e9, MaxLeverage: 20, MaintenanceRate: 0.029}}}

func near(t *testing.T, what string, got, want float64) {
	t.Helper()
	if math.Abs(got-want) > 1e-9*max(1, math.Abs(want)) {
		t.Errorf("%s = %v, want %v", what, got, want)
	}
}

// bars builds a series with one bar a day from day 0; each bar is o, h, l, c.
func bars(t *testing.T, rows ...[4]float64) *series {
	t.Helper()
	s := &series{symbol: "TEST"}
	for i, r := range rows {
		s.add(int32(i), r[0], r[1], r[2], r[3])
	}
	if err := s.finish(); err != nil {
		t.Fatal(err)
	}
	return s
}

// Worked by hand. Bought at 100 with a 0.1% fee, 3% maintenance (its fee
// included). Day 1 touches 90, day 2 ends at 110.
func TestNeedByHand(t *testing.T) {
	s := bars(t, [4]float64{100, 100, 100, 100}, [4]float64{99, 101, 90, 95}, [4]float64{96, 111, 95, 110})

	// Long: 0.001 fee + 0.10 lost at the low + 0.03 × 0.90 maintenance there.
	need, won := s.need(0, 2, 1, 1000, 0, flat)
	near(t, "long need", need, 0.001+0.10+0.027)
	if !won {
		t.Error("a hold that ends 10% up counts as lost")
	}
	// Short: 0.001 + 0.11 lost at the high of 111 + 0.03 × 1.11.
	need, won = s.need(0, 2, -1, 1000, 0, flat)
	near(t, "short need", need, 0.001+0.11+0.0333)
	if won {
		t.Error("a short that ends 10% against it counts as won")
	}
	// With funding of 0.01% an hour: 24 hours on 100 before day 1's low.
	need, _ = s.need(0, 2, 1, 1000, 0.0001, flat)
	near(t, "long need with funding", need, 0.001+0.0024+0.10+0.027)

	// Need 12.8% → 7.8×: 7× survives, 8× does not.
	starts := []start{{0, 0.128, true}}
	if r := rung(starts, 1, 7); r.LiquidatedPct != 0 || r.WonLaterPct != nil {
		t.Errorf("7×: %+v", r)
	}
	if r := rung(starts, 1, 8); r.LiquidatedPct != 100 || r.WonLaterPct == nil || *r.WonLaterPct != 100 {
		t.Errorf("8×: %+v", r)
	}
}

// A day's worst price is the close before it where the day opened better and never came back.
func TestWorstPrice(t *testing.T) {
	s := bars(t, [4]float64{100, 100, 100, 100}, [4]float64{105, 106, 104, 105})
	near(t, "long", s.worst(1, 1), 100)
	near(t, "short", s.worst(1, -1), 106)
	s.night[1] = 0.01
	near(t, "long with a night", s.worst(1, 1), 99)
	near(t, "short with a night", s.worst(1, -1), 107.06)
}

func TestGroup(t *testing.T) {
	// 20 daily starts needing 1%, 2%, … 20%.
	rows := make([][4]float64, 20)
	for i := range rows {
		rows[i] = [4]float64{100, 100, 100, 100}
	}
	s := bars(t, rows...)
	var starts []start
	for i := range 20 {
		starts = append(starts, start{i, float64(i+1) / 100, i%2 == 0})
	}
	g := s.group(starts, 5, []float64{10})
	if g.N != 20 || g.Separate != 4 || !g.Thin {
		t.Errorf("n %d, separate %d, thin %v; want 20, 4 (days 0, 5, 10, 15), true", g.N, g.Separate, g.Thin)
	}
	near(t, "liquidated at 10×", g.Rungs[0].LiquidatedPct, 55) // 10% … 20% of the value: 11 of 20
	near(t, "won later", *g.Rungs[0].WonLaterPct, 100*5.0/11)  // the even indexes 10 … 18
	for i, want := range []float64{18, 19, 20, 20} {
		near(t, "need", g.Needs[i].CollateralPct, want)
	}
	near(t, "leverage for 95%", g.Needs[1].Leverage, 5.2) // 1/0.19 = 5.26
	if g.Worst != "1970-01-20" {
		t.Errorf("worst start %s", g.Worst)
	}
	// Wilson's 95% interval for 55% of 4, by hand: (0.55 + 3.8415/8 ± 1.96·√(0.2475/4 + 3.8415/64)) ÷ (1 + 3.8415/4) = 0.5255 ± 0.3491.
	if lo, hi := g.Rungs[0].LowPct, g.Rungs[0].HighPct; math.Abs(lo-17.64) > 0.02 || math.Abs(hi-87.46) > 0.02 {
		t.Errorf("range %.2f to %.2f, want 17.64 to 87.46", lo, hi)
	}
	if lo, hi := wilson(0, 30); lo != 0 || hi < 11 || hi > 12 {
		t.Errorf("0 of 30 is %.1f to %.1f, want 0 to about 11.4: never seen is not never", lo, hi)
	}
}

func TestDownAndEnds(t *testing.T) {
	s := bars(t, [4]float64{100, 100, 100, 100}, [4]float64{80, 80, 80, 80}, [4]float64{70, 70, 70, 70}, [4]float64{100, 100, 100, 100})
	all := s.starts(1, 1, 1, 0, flat)
	if len(all) != 3 {
		t.Fatalf("%d starts of one day in 4 bars, want 3", len(all))
	}
	if d := s.down(all, 20); len(d) != 2 || d[0].at != 1 {
		t.Errorf("starts 20%% down: %+v, want days 1 and 2", d)
	}
	// A weekend: a hold of 2 days from Friday ends at Friday's own close, so it is no hold.
	s = &series{}
	for _, d := range []int32{0, 3, 4, 5} {
		s.add(d, 1, 1, 1, 1)
	}
	if e := s.ends(2); e[0] != 0 || e[1] != 3 || e[2] != -1 {
		t.Errorf("ends %v", e)
	}
	// The high of the last 365 days forgets what is older.
	s = &series{}
	s.add(0, 9, 9, 9, 9)
	s.add(1, 5, 5, 5, 5)
	s.add(366, 4, 4, 4, 4)
	s.finish()
	if s.high[1] != 9 || s.high[2] != 5 {
		t.Errorf("52-week highs %v, want 9 9 5", s.high)
	}
}

// walk is a second, plainer way to the same answers: dollars and shares, one
// leverage and one day at a time.
func walk(s *series, i, days int, side, value, leverage, drag float64, terms Terms) (dead bool, pnl float64) {
	shares := value / s.c[i]
	money := value/leverage - value*terms.FeeRate
	maintenance := func(v float64) (sum float64) {
		from := 0.0
		for k, x := range terms.Tiers {
			to := x.UpTo
			if k == len(terms.Tiers)-1 {
				to = math.Inf(1)
			}
			if v > from {
				sum += (min(v, to) - from) * (x.MaintenanceRate + terms.FeeRate)
			}
			from = x.UpTo
		}
		return sum
	}
	broke := func(p float64) bool { return money+side*shares*(p-s.c[i]) <= maintenance(shares*p) }
	dead = broke(s.c[i])
	j := i + 1
	for ; j < len(s.day) && s.day[j]-s.day[i] <= int32(days); j++ {
		money -= float64(s.day[j]-s.day[j-1]) * 24 * drag * shares * s.c[j-1]
		p := s.l[j]
		if side > 0 && s.c[j-1] < p || side < 0 {
			p = s.c[j-1]
		}
		if side < 0 && s.h[j] > p {
			p = s.h[j]
		}
		dead = dead || broke(p*(1-side*s.night[j]))
	}
	end := s.c[j-1]
	return dead, money + side*shares*(end-s.c[i]) - shares*end*terms.FeeRate - value/leverage
}

// Random walks, both sides, several sizes across the tiers: the one-pass need,
// the simulated ticket and the plain walk agree on every start.
func TestAgainstBruteForce(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 2))
	terms, _ := paper.PopdexMargin("AAPL")
	liquidations := 0
	for range 12 {
		s := &series{info: History{Nights: r.IntN(2) == 0}}
		p, day := 100.0, int32(0)
		for range 260 {
			o := p * math.Exp(0.01*r.NormFloat64())
			c := o * math.Exp(0.03*r.NormFloat64())
			s.add(day, o, max(o, c)*(1+0.01*r.Float64()), min(o, c)*(1-0.01*r.Float64()), c)
			p, day = c, day+1+int32(r.IntN(3)/2*2)
		}
		if err := s.finish(); err != nil {
			t.Fatal(err)
		}
		days, side := 5+r.IntN(60), 1.0-2*float64(r.IntN(2))
		value, drag := []float64{1000, 150e3, 900e3}[r.IntN(3)], 0.00002*r.Float64()
		starts := s.starts(days, side, value, drag, terms)
		if len(starts) == 0 {
			t.Fatal("no starts")
		}
		ends := s.ends(days)
		for _, leverage := range []float64{1, 2, 3.7, 10, 20} {
			for _, x := range starts {
				dead, pnl := walk(s, x.at, days, side, value, leverage, drag, terms)
				if got := x.need >= 1/leverage; got != dead && math.Abs(x.need*leverage-1) > 1e-9 {
					t.Fatalf("start %d at %g×: need %v says liquidated %v, the walk %v", x.at, leverage, x.need, got, dead)
				}
				if x.won != (pnl > 0) && math.Abs(pnl) > 1e-6 {
					t.Fatalf("start %d: won %v, the walk made %v", x.at, x.won, pnl)
				}
				got := s.run(x.at, ends[x.at], ticket{side: side, money: value / leverage, steps: []step{{1, value}}}, drag, terms)
				if (got.fate == liquidated) != dead && math.Abs(x.need*leverage-1) > 1e-9 {
					t.Fatalf("start %d at %g×: the ticket ends %v, the walk says liquidated %v", x.at, leverage, got.fate, dead)
				}
				if !dead && math.Abs(got.pnl-pnl) > 1e-6*value {
					t.Fatalf("start %d at %g×: the ticket made %v, the walk %v", x.at, leverage, got.pnl, pnl)
				}
				if dead {
					liquidations++
				}
			}
		}
	}
	if liquidations < 500 {
		t.Errorf("only %d liquidations: the walks test nothing", liquidations)
	}
}

func TestFundingFor(t *testing.T) {
	hours := make([]float64, 10)
	for i := range hours {
		hours[i] = float64(i+1) / 1e5 // 0.001% … 0.01%
	}
	terms := Terms{Venue: "Test", BaseFunding: 0.00001, FundingCap: 0.5}
	long := fundingFor(hours, "Test", 1, terms)
	near(t, "now", long.NowPct, 0.01)
	near(t, "average", long.AvgPct, 0.0055)
	near(t, "dear for a long", long.HighPct, 0.009)
	near(t, "dear for a short", fundingFor(hours, "Test", -1, terms).HighPct, 0.002)
	terms.FundingCap = 0.00006
	near(t, "capped", fundingFor(hours, "Test", 1, terms).HighPct, 0.006)
	if none := fundingFor(nil, "", 1, terms); !none.Assumed || none.AvgPct != 0.001 {
		t.Errorf("without a rate: %+v, want the base rate, marked assumed", none)
	}
}
