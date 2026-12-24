package market

import "math"

// Indicator series are pure: the output has the input's length and holds
// math.NaN() until the indicator has enough history (its warm-up).

func Closes(c []Candle) []float64 {
	out := make([]float64, len(c))
	for i, k := range c {
		out[i] = k.C
	}
	return out
}

func nans(n int) []float64 {
	out := make([]float64, n)
	for i := range out {
		out[i] = math.NaN()
	}
	return out
}

// SMA is the simple moving average of the last n values.
func SMA(v []float64, n int) []float64 {
	out := nans(len(v))
	if n <= 0 {
		return out
	}
	sum := 0.0
	for i, x := range v {
		sum += x
		if i >= n {
			sum -= v[i-n]
		}
		if i >= n-1 {
			out[i] = sum / float64(n)
		}
	}
	return out
}

// EMA is seeded with the SMA of the first n values and smoothed by 2/(n+1).
// Leading NaNs are skipped, so an EMA of another indicator (MACD signal) works.
func EMA(v []float64, n int) []float64 {
	out := nans(len(v))
	start := 0
	for start < len(v) && math.IsNaN(v[start]) {
		start++
	}
	if n <= 0 || len(v)-start < n {
		return out
	}
	seed := 0.0
	for _, x := range v[start : start+n] {
		seed += x
	}
	prev := seed / float64(n)
	out[start+n-1] = prev
	k := 2 / float64(n+1)
	for i := start + n; i < len(v); i++ {
		prev = v[i]*k + prev*(1-k)
		out[i] = prev
	}
	return out
}

// RSI is Wilder's relative strength index: the first average gain/loss is
// the mean of the first n changes (value at index n), then Wilder-smoothed.
func RSI(v []float64, n int) []float64 {
	out := nans(len(v))
	if n <= 0 || len(v) <= n {
		return out
	}
	var gain, loss float64
	for i := 1; i <= n; i++ {
		d := v[i] - v[i-1]
		gain += max(d, 0)
		loss += max(-d, 0)
	}
	gain, loss = gain/float64(n), loss/float64(n)
	out[n] = rsi(gain, loss)
	for i := n + 1; i < len(v); i++ {
		d := v[i] - v[i-1]
		gain = (gain*float64(n-1) + max(d, 0)) / float64(n)
		loss = (loss*float64(n-1) + max(-d, 0)) / float64(n)
		out[i] = rsi(gain, loss)
	}
	return out
}

func rsi(gain, loss float64) float64 {
	switch {
	case gain == 0 && loss == 0:
		return 50
	case loss == 0:
		return 100
	}
	return 100 - 100/(1+gain/loss)
}

// ROC is the percent change over n bars.
func ROC(v []float64, n int) []float64 {
	out := nans(len(v))
	if n <= 0 {
		return out
	}
	for i := n; i < len(v); i++ {
		if v[i-n] != 0 {
			out[i] = (v[i]/v[i-n] - 1) * 100
		}
	}
	return out
}

// ATR is Wilder's average true range. True range needs the previous close,
// so it starts at index 1 and the first ATR (mean of n ranges) is at index n.
func ATR(c []Candle, n int) []float64 { return wilderATR(c, n, 1) }

// chartATR is ATR seeded as Pine Script's ta.atr is: bar 0's range counts, as
// its high minus its low, so the first value is at index n-1. The two differ
// by a seed that fades by (n-1)/n a bar; ATR stays as saved strategies use it.
func chartATR(c []Candle, n int) []float64 { return wilderATR(c, n, 0) }

// wilderATR averages the n ranges from index first on, then smooths by 1/n.
func wilderATR(c []Candle, n, first int) []float64 {
	out := nans(len(c))
	if n <= 0 || len(c) < first+n {
		return out
	}
	atr := 0.0
	for i := first; i < first+n; i++ {
		atr += trueRange(c, i)
	}
	atr /= float64(n)
	out[first+n-1] = atr
	for i := first + n; i < len(c); i++ {
		atr = (atr*float64(n-1) + trueRange(c, i)) / float64(n)
		out[i] = atr
	}
	return out
}

// trueRange of bar i; the first bar has no previous close and is its high
// minus its low.
func trueRange(c []Candle, i int) float64 {
	if i == 0 {
		return c[0].H - c[0].L
	}
	prev := c[i-1].C
	return max(c[i].H-c[i].L, math.Abs(c[i].H-prev), math.Abs(c[i].L-prev))
}

// SuperTrend is Pine Script's ta.supertrend line: bands at hl2 ± mult × ATR(n)
// that only move toward the price until a close beyond them, and the line on
// the lower band in an uptrend, the upper one in a downtrend. The trend turns
// when a close passes the opposite band. The first bar with an ATR reads as a
// downtrend, as in Pine.
func SuperTrend(c []Candle, n int, mult float64) []float64 {
	out, atr := nans(len(c)), chartATR(c, n)
	// The previous bar's final bands, line and close. Bands start at Pine's
	// nz() zero; comparing the NaN close before bar 0 is false, as na is.
	var lower, upper float64
	line, prev := math.NaN(), math.NaN()
	for i, k := range c {
		if !math.IsNaN(atr[i]) {
			mid := (k.H + k.L) / 2
			lo, hi := mid-mult*atr[i], mid+mult*atr[i]
			if !(lo > lower || prev < lower) {
				lo = lower
			}
			if !(hi < upper || prev > upper) {
				hi = upper
			}
			rising := false
			switch {
			case math.IsNaN(line): // the first value
			case line == upper: // was falling: a close above the upper band turns it
				rising = k.C > hi
			default:
				rising = !(k.C < lo)
			}
			lower, upper, line = lo, hi, hi
			if rising {
				line = lo
			}
			out[i] = line
		}
		prev = k.C
	}
	return out
}

// ATRStop is the ratcheting trailing stop of the popular ATR-stop signal
// scripts, on the close at a distance of mult × ATR(n): it follows the close
// up while the close holds above it, down while it holds below, and jumps to
// the other side on the bar whose close crosses it.
func ATRStop(c []Candle, n int, mult float64) []float64 {
	out, atr := nans(len(c)), chartATR(c, n)
	stop, prev := 0.0, math.NaN() // Pine's nz(stop[1]) and close[1]
	for i, k := range c {
		if x := k.C; !math.IsNaN(atr[i]) {
			switch dist := mult * atr[i]; {
			case x > stop && prev > stop:
				stop = max(stop, x-dist)
			case x < stop && prev < stop:
				stop = min(stop, x+dist)
			case x > stop:
				stop = x - dist
			default:
				stop = x + dist
			}
			out[i] = stop
		}
		prev = k.C
	}
	return out
}

// warmed runs f on v from its first value on: a series whose warm-up is NaN
// can then feed another average.
func warmed(v []float64, f func([]float64) []float64) []float64 {
	out, start := nans(len(v)), 0
	for start < len(v) && math.IsNaN(v[start]) {
		start++
	}
	copy(out[start:], f(v[start:]))
	return out
}

// WMA is the weighted moving average: the newest of the last n values weighs
// n, the oldest 1. Leading NaNs are skipped.
// ponytail: O(len·n), as window below.
func WMA(v []float64, n int) []float64 {
	return warmed(v, func(v []float64) []float64 {
		out := nans(len(v))
		if n <= 0 {
			return out
		}
		for i := n - 1; i < len(v); i++ {
			sum := 0.0
			for w := 1; w <= n; w++ {
				sum += v[i-n+w] * float64(w)
			}
			out[i] = sum / float64(n*(n+1)/2)
		}
		return out
	})
}

// HMA is the Hull moving average, WMA(2 × WMA(n/2) − WMA(n), √n), with n/2 and
// √n rounded down as TradingView's does.
func HMA(v []float64, n int) []float64 {
	half, full := WMA(v, n/2), WMA(v, n)
	raw := make([]float64, len(v))
	for i := range raw {
		raw[i] = 2*half[i] - full[i]
	}
	return WMA(raw, int(math.Sqrt(float64(n))))
}

// Stochastic is %K, where the close sits in the last n bars' range (0..100,
// the current bar included) averaged over smooth bars, and %D, its SMA over
// signal bars. While the range is zero the raw value repeats, as ta.stoch's does.
func Stochastic(c []Candle, n, smooth, signal int) (k, d []float64) {
	raw, last := nans(len(c)), math.NaN()
	for i := max(n, 1) - 1; i < len(c); i++ {
		hi, lo := c[i].H, c[i].L
		for _, b := range c[i-max(n, 1)+1 : i] {
			hi, lo = max(hi, b.H), min(lo, b.L)
		}
		if hi > lo {
			last = 100 * (c[i].C - lo) / (hi - lo)
		}
		raw[i] = last
	}
	k = warmed(raw, func(v []float64) []float64 { return SMA(v, smooth) })
	return k, warmed(k, func(v []float64) []float64 { return SMA(v, signal) })
}

// ADX is Wilder's average directional index (0..100): the trend's strength,
// whichever its direction. Ranges and directional moves start at index 1, are
// Wilder-smoothed over n bars and the resulting DX is smoothed over n again,
// so the first value is at index 2n-1. The true range +DI and −DI are both
// divided by cancels out of DX, so it is left out.
func ADX(c []Candle, n int) []float64 {
	out := nans(len(c))
	if n <= 0 || len(c) < 2*n {
		return out
	}
	N := float64(n)
	var plus, minus, adx float64 // Wilder averages; the first n values add up to a mean
	for i := 1; i < len(c); i++ {
		up, down := c[i].H-c[i-1].H, c[i-1].L-c[i].L
		var p, m float64
		if up > down && up > 0 {
			p = up
		}
		if down > up && down > 0 {
			m = down
		}
		keep := 1.0 // while seeding
		if i > n {
			keep = (N - 1) / N
		}
		plus, minus = plus*keep+p/N, minus*keep+m/N
		if i < n {
			continue
		}
		dx := 0.0
		if sum := plus + minus; sum > 0 {
			dx = 100 * math.Abs(plus-minus) / sum
		}
		if keep = 1; i >= 2*n {
			keep = (N - 1) / N
		}
		if adx = adx*keep + dx/N; i >= 2*n-1 {
			out[i] = adx
		}
	}
	return out
}

// Bollinger bands: SMA(n) ± k population standard deviations.
func Bollinger(v []float64, n int, k float64) (upper, mid, lower []float64) {
	mid = SMA(v, n)
	upper, lower = nans(len(v)), nans(len(v))
	for i := range v {
		if math.IsNaN(mid[i]) {
			continue
		}
		ss := 0.0
		for _, x := range v[i-n+1 : i+1] {
			ss += (x - mid[i]) * (x - mid[i])
		}
		sd := math.Sqrt(ss / float64(n))
		upper[i], lower[i] = mid[i]+k*sd, mid[i]-k*sd
	}
	return upper, mid, lower
}

// MACD is EMA(fast) − EMA(slow); the signal line is an EMA of MACD.
func MACD(v []float64, fast, slow, signal int) (macd, sig []float64) {
	f, s := EMA(v, fast), EMA(v, slow)
	macd = nans(len(v))
	for i := range v {
		if !math.IsNaN(f[i]) && !math.IsNaN(s[i]) {
			macd[i] = f[i] - s[i]
		}
	}
	return macd, EMA(macd, signal)
}

// Highest is the max of the previous n values, excluding the current one
// (a close above it is a Donchian breakout).
func Highest(v []float64, n int) []float64 { return window(v, n, math.Max) }

// Lowest is the min of the previous n values, excluding the current one.
func Lowest(v []float64, n int) []float64 { return window(v, n, math.Min) }

// ponytail: O(len·n) scan; a monotonic deque if periods ever reach thousands.
func window(v []float64, n int, pick func(a, b float64) float64) []float64 {
	out := nans(len(v))
	if n <= 0 {
		return out
	}
	for i := n; i < len(v); i++ {
		m := v[i-n]
		for _, x := range v[i-n+1 : i] {
			m = pick(m, x)
		}
		out[i] = m
	}
	return out
}
