package market

import (
	"math"
	"math/rand/v2"
	"testing"
)

// hlc builds candles from high, low, close rows; the open is the previous close.
func hlc(rows ...[3]float64) []Candle {
	out := make([]Candle, len(rows))
	for i, r := range rows {
		out[i] = Candle{T: int64(i) * 3600, O: r[2], H: r[0], L: r[1], C: r[2], V: 1}
		if i > 0 {
			out[i].O = rows[i-1][2]
		}
	}
	return out
}

// walk is n bars of a random walk with fat tails: gaps, wide wicks and
// stretches without any trade.
func walk(r *rand.Rand, n int) []Candle {
	rows := make([][3]float64, n)
	px, still := 100.0, 0
	for i := range rows {
		if still > 0 {
			still--
			rows[i] = [3]float64{px, px, px}
			continue
		}
		vol := px * 0.01 * math.Exp(r.NormFloat64()*0.7)
		if r.IntN(80) == 0 {
			px = max(1, px+px*0.08*r.NormFloat64()) // gap
		}
		if r.IntN(150) == 0 {
			still = r.IntN(30)
		}
		next := max(1, px+vol*r.NormFloat64())
		rows[i] = [3]float64{max(px, next) + vol*r.ExpFloat64()/2, max(0.5, min(px, next)-vol*r.ExpFloat64()/2), next}
		px = next
	}
	return hlc(rows...)
}

// Worked by hand with ATR(2) × 1. The ranges are 2, 2, 4, 2, 2, 2.5, 2, 4, so
// the ATR is 2 at index 1, then 3, 2.5, 2.25, 2.375, 2.1875, 3.09375.
func TestTrendLinesByHand(t *testing.T) {
	N := math.NaN()
	c := hlc([3]float64{11, 9, 10}, [3]float64{12, 10, 11}, [3]float64{15, 11, 14.5}, [3]float64{15, 13, 14},
		[3]float64{14, 12, 12.5}, [3]float64{12.5, 10, 10.5}, [3]float64{11, 9, 9.5}, [3]float64{13.5, 9.5, 13})
	same(t, "chart ATR", chartATR(c, 2), []float64{N, 2, 3, 2.5, 2.25, 2.375, 2.1875, 3.09375})
	same(t, "ATR", ATR(c, 2)[:4], []float64{N, N, 3, 2.5}) // unchanged: the first bar's range does not count

	// Upper bands 13, 13 (held), 16.5, 15.25, 13.625, 12.1875, 12.1875 (held); lower 9, 10, 11.5, 11.5
	// (held), 11.5 (held), 7.8125, 8.40625. It turns up at 14.5 > 13, down at 10.5 < 11.5, up at 13 > 12.1875.
	same(t, "SuperTrend", SuperTrend(c, 2, 1), []float64{N, 13, 10, 11.5, 11.5, 13.625, 12.1875, 8.40625})
	// 11−2, 14.5−3, held twice, then 10.5 closes below: 10.5+2.375, min(12.875, 9.5+2.1875), 13−3.09375.
	same(t, "ATRStop", ATRStop(c, 2, 1), []float64{N, 9, 11.5, 11.5, 11.5, 12.875, 11.6875, 9.90625})
}

func TestWeightedAndRangeIndicatorsByHand(t *testing.T) {
	N := math.NaN()
	v := []float64{1, 2, 4, 7, 11, 10}
	same(t, "WMA", WMA(v, 3)[:4], []float64{N, N, 17.0 / 6, 31.0 / 6})
	same(t, "WMA of a warmed-up series", WMA([]float64{N, N, 1, 2, 4}, 3), []float64{N, N, N, N, 17.0 / 6})
	// 2×WMA(2) − WMA(4) = 7.5, 71/6, 347/30 from index 3 on, then WMA(2) of that.
	same(t, "HMA", HMA(v, 4), []float64{N, N, N, N, (7.5 + 2*71.0/6) / 3, (71.0/6 + 2*347.0/30) / 3})
	same(t, "HMA(1) has no half", HMA(v, 1), []float64{N, N, N, N, N, N})

	c := hlc([3]float64{10, 8, 9}, [3]float64{11, 9, 11}, [3]float64{13, 10, 10}, [3]float64{12, 9, 12}, [3]float64{12.5, 8, 9})
	k, d := Stochastic(c, 3, 1, 2)
	same(t, "stochastic K", k, []float64{N, N, 40, 75, 20}) // (10−8)/(13−8), (12−9)/(13−9), (9−8)/(13−8)
	same(t, "stochastic D", d, []float64{N, N, N, 57.5, 47.5})
	k, _ = Stochastic(c, 3, 2, 1)
	same(t, "smoothed stochastic K", k, []float64{N, N, N, 57.5, 47.5})
	still := hlc([3]float64{10, 10, 10}, [3]float64{10, 10, 10}, [3]float64{12, 10, 11}, [3]float64{11, 11, 11}, [3]float64{11, 11, 11})
	k, _ = Stochastic(still, 2, 1, 1)
	same(t, "a range of zero repeats the value", k, []float64{N, N, 50, 50, 50})

	// Directional moves +1, +2, −1, −1; Wilder(2) of them 1.5/0, 0.75/0.5, 0.375/0.75, so DX is 100, 20, 33.3.
	c = hlc([3]float64{10, 8, 9}, [3]float64{11, 9, 10}, [3]float64{13, 10, 12}, [3]float64{12, 9, 10}, [3]float64{12.5, 8, 9})
	same(t, "ADX", ADX(c, 2), []float64{N, N, N, 60, 30 + 50.0/3})
}

// The published formulas written out once more, one array per Pine variable
// and none of the code under test: na is NaN, nz(x) is 0 for na, x[1] is the
// previous element.
type pine struct{ c []Candle }

func nz(v []float64, i int) float64 {
	if i < 0 || math.IsNaN(v[i]) {
		return 0
	}
	return v[i]
}

func (p pine) rma(src []float64, n int) []float64 {
	out := make([]float64, len(src))
	for i := range src {
		out[i] = math.NaN()
		if i > 0 && !math.IsNaN(out[i-1]) {
			out[i] = src[i]/float64(n) + (1-1/float64(n))*out[i-1]
		} else if i >= n-1 {
			sum := 0.0
			for _, x := range src[i-n+1 : i+1] {
				sum += x // NaN while any of them is
			}
			out[i] = sum / float64(n)
		}
	}
	return out
}

func (p pine) atr(n int) []float64 {
	tr := make([]float64, len(p.c))
	for i, k := range p.c {
		tr[i] = k.H - k.L
		if i > 0 {
			tr[i] = math.Max(tr[i], math.Max(math.Abs(k.H-p.c[i-1].C), math.Abs(k.L-p.c[i-1].C)))
		}
	}
	return p.rma(tr, n)
}

// superTrend returns the line and Pine's direction: −1 up, 1 down.
func (p pine) superTrend(n int, factor float64) (st, dir []float64) {
	atr, size := p.atr(n), len(p.c)
	upper, lower := make([]float64, size), make([]float64, size)
	st, dir = make([]float64, size), make([]float64, size)
	for i, k := range p.c {
		close1 := math.NaN()
		if i > 0 {
			close1 = p.c[i-1].C
		}
		src := (k.H + k.L) / 2
		upper[i], lower[i] = src+factor*atr[i], src-factor*atr[i]
		prevLower, prevUpper := nz(lower, i-1), nz(upper, i-1)
		if math.IsNaN(atr[i]) {
			st[i], dir[i] = math.NaN(), 1
			continue
		}
		if lower[i] > prevLower || close1 < prevLower { // moves
		} else {
			lower[i] = prevLower
		}
		if upper[i] < prevUpper || close1 > prevUpper {
		} else {
			upper[i] = prevUpper
		}
		dir[i] = 1
		if i > 0 && !math.IsNaN(atr[i-1]) {
			if st[i-1] == prevUpper {
				if k.C > upper[i] {
					dir[i] = -1
				}
			} else if k.C >= lower[i] {
				dir[i] = -1
			}
		}
		if st[i] = upper[i]; dir[i] == -1 {
			st[i] = lower[i]
		}
	}
	return st, dir
}

func (p pine) atrStop(n int, key float64) []float64 {
	atr, stop := p.atr(n), make([]float64, len(p.c))
	for i, k := range p.c {
		loss, was := key*atr[i], nz(stop, i-1)
		above, below := i > 0 && p.c[i-1].C > was, i > 0 && p.c[i-1].C < was
		if k.C > was && above {
			stop[i] = math.Max(was, k.C-loss)
		} else if k.C < was && below {
			stop[i] = math.Min(was, k.C+loss)
		} else if k.C > was {
			stop[i] = k.C - loss
		} else {
			stop[i] = k.C + loss
		}
	}
	return stop
}

func (p pine) adx(n int) []float64 {
	size := len(p.c)
	tr, pdm, mdm, dx := nans(size), nans(size), nans(size), nans(size)
	for i := 1; i < size; i++ {
		tr[i] = trueRange(p.c, i)
		up, down := p.c[i].H-p.c[i-1].H, -(p.c[i].L - p.c[i-1].L)
		pdm[i], mdm[i] = 0, 0
		if up > down && up > 0 {
			pdm[i] = up
		}
		if down > up && down > 0 {
			mdm[i] = down
		}
	}
	atr, plus, minus := p.rma(tr, n), p.rma(pdm, n), p.rma(mdm, n)
	for i := range dx {
		if math.IsNaN(atr[i]) {
			continue
		}
		a, b := 0.0, 0.0
		if atr[i] > 0 {
			a, b = 100*plus[i]/atr[i], 100*minus[i]/atr[i]
		}
		dx[i] = 0
		if a+b > 0 {
			dx[i] = 100 * math.Abs(a-b) / (a + b)
		}
	}
	return p.rma(dx, n)
}

func wmaAt(v []float64, i, n int) float64 {
	sum, norm := 0.0, 0.0
	for back := range n {
		if i-back < 0 {
			return math.NaN()
		}
		sum += v[i-back] * float64(n-back)
		norm += float64(n - back)
	}
	return sum / norm
}

// closeTo compares within rounding: the two sides add up in another order.
func closeTo(t *testing.T, name string, got, want []float64) {
	t.Helper()
	for i := range want {
		if math.IsNaN(got[i]) != math.IsNaN(want[i]) || math.Abs(got[i]-want[i]) > 1e-7*max(1, math.Abs(want[i])) {
			t.Fatalf("%s[%d] = %v, want %v", name, i, got[i], want[i])
		}
	}
}

func TestIndicatorsMatchTheReference(t *testing.T) {
	r := rand.New(rand.NewPCG(7, 11))
	for range 40 {
		c := walk(r, 700)
		p, v := pine{c}, Closes(c)
		for _, n := range []int{1, 2, 7, 10, 14, 50} {
			closeTo(t, "chart ATR", chartATR(c, n), p.atr(n))
			for _, mult := range []float64{0.5, 1, 3, 10} {
				st, _ := p.superTrend(n, mult)
				closeTo(t, "SuperTrend", SuperTrend(c, n, mult), st)
				closeTo(t, "ATRStop", ATRStop(c, n, mult), p.atrStop(n, mult))
			}
			closeTo(t, "ADX", ADX(c, n), p.adx(n))
			w, h, want, hull := WMA(v, n), HMA(v, n), nans(len(v)), nans(len(v))
			raw := nans(len(v))
			for i := range v {
				want[i] = wmaAt(v, i, n)
				raw[i] = 2*wmaAt(v, i, n/2) - want[i]
				hull[i] = wmaAt(raw, i, int(math.Floor(math.Sqrt(float64(n)))))
			}
			closeTo(t, "WMA", w, want)
			closeTo(t, "HMA", h, hull)
		}
	}
}

// Every bar's value depends on the bars up to it only: computed on a prefix it
// is the same as on the whole series, to the bit.
func TestIndicatorsDoNotLookAhead(t *testing.T) {
	c := walk(rand.New(rand.NewPCG(3, 5)), 260)
	for name, f := range map[string]func([]Candle) []float64{
		"SuperTrend":   func(c []Candle) []float64 { return SuperTrend(c, 10, 3) },
		"ATRStop":      func(c []Candle) []float64 { return ATRStop(c, 10, 1) },
		"WMA":          func(c []Candle) []float64 { return WMA(Closes(c), 20) },
		"HMA":          func(c []Candle) []float64 { return HMA(Closes(c), 21) },
		"Stochastic K": func(c []Candle) []float64 { k, _ := Stochastic(c, 14, 3, 3); return k },
		"Stochastic D": func(c []Candle) []float64 { _, d := Stochastic(c, 14, 3, 3); return d },
		"ADX":          func(c []Candle) []float64 { return ADX(c, 14) },
	} {
		full := f(c)
		if len(full) != len(c) || math.IsNaN(full[len(c)-1]) {
			t.Fatalf("%s: %d values, last %v", name, len(full), full[len(full)-1])
		}
		for i := range c {
			part := f(c[:i+1])
			if len(part) != i+1 || math.Float64bits(part[i]) != math.Float64bits(full[i]) && !(math.IsNaN(part[i]) && math.IsNaN(full[i])) {
				t.Fatalf("%s: bar %d is %v without the later bars, %v with them", name, i, part[i], full[i])
			}
		}
		for n := range 3 { // too short a series has no value, and does not panic
			for _, x := range f(c[:n]) {
				if !math.IsNaN(x) {
					t.Fatalf("%s on %d bars: %v", name, n, x)
				}
			}
		}
	}
}

// A rule "price crosses_above supertrend" (close at or under the line, then
// above it) fires on the bar where the script's direction turns up, which is
// where a SuperTrend script prints its Buy; crosses_below mirrors it. The one
// exception is a bar so wide that the two bands cross: the close is then past
// one band but not yet the other, and the rule fires a bar later. That is
// under 1 flip in 1,000 at 3 × ATR and under 1 in 100 at 1 ×, on a walk with
// more gaps and wicks than a real chart. For the ATR stop there is none: the
// cross is the scripts' own signal, the close passing the previous stop.
func TestCrossesFireOnTheFlipBar(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 2))
	for _, mult := range []float64{1, 3, 5} {
		flips, off := 0, 0
		for range 60 {
			c := walk(r, 3000)
			line, stop := SuperTrend(c, 10, mult), ATRStop(c, 10, mult)
			_, dir := pine{c}.superTrend(10, mult)
			for i := 10; i < len(c); i++ {
				was, now := c[i-1].C, c[i].C
				up, down := was <= line[i-1] && now > line[i], was >= line[i-1] && now < line[i]
				if dir[i] != dir[i-1] {
					flips++
				}
				if up != (dir[i] < dir[i-1]) || down != (dir[i] > dir[i-1]) {
					off++ // a late flip counts twice: the bar it missed and the one it fired on
				}
				if up, down := was <= stop[i-1] && now > stop[i], was >= stop[i-1] && now < stop[i]; up != (was <= stop[i-1] && now > stop[i-1]) || down != (was >= stop[i-1] && now < stop[i-1]) {
					t.Fatalf("ATR stop %v, bar %d: up %v, down %v on %v → %v at %v → %v", mult, i, up, down, was, now, stop[i-1], stop[i])
				}
			}
		}
		if flips < 1000 || off*50 > flips || mult >= 3 && off*500 > flips {
			t.Errorf("SuperTrend %v: %d bars off for %d flips", mult, off, flips)
		}
	}
}
