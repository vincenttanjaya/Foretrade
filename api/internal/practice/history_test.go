package practice

import (
	"math"
	"testing"
	"time"

	"github.com/vincenttanjaya/Foretrade/api/internal/market"
)

func flatDays(n int, from time.Time) []market.Candle {
	out := make([]market.Candle, n)
	for i := range out {
		p := 100 + float64(i%7)
		out[i] = market.Candle{T: from.AddDate(0, 0, i).Unix(), O: p, H: p + 1, L: p - 1, C: p, V: 5}
	}
	return out
}

func TestWindow(t *testing.T) {
	now := time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC)
	all := flatDays(400, now.AddDate(0, 0, -399))
	last := func(n int) int { return n - 1 }
	w := window(all, 130, now, last)
	if len(w) != 130 || w[129].T > now.Add(-recent).Unix() || w[129].T < now.Add(-recent-48*time.Hour).Unix() {
		t.Fatalf("the newest stretch ends %v", w)
	}
	if w[0].V != 0 {
		t.Error("the volume was kept: it can name a market")
	}
	if window(all[:120], 130, now, last) != nil {
		t.Error("a stretch out of too few bars")
	}
	if window(flatDays(400, time.Date(1995, 1, 1, 0, 0, 0, 0, time.UTC)), 130, now, last) != nil {
		t.Error("a stretch from before 2000")
	}
}

func TestClean(t *testing.T) {
	from := time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC)
	for name, c := range map[string]struct {
		change func([]market.Candle)
		ok     bool
	}{
		"good":                 {func([]market.Candle) {}, true},
		"open outside its bar": {func(b []market.Candle) { b[5].O = b[5].H + 3 }, true},
		"no price":             {func(b []market.Candle) { b[5].L = 0 }, false},
		"not a number":         {func(b []market.Candle) { b[5].C = math.NaN() }, false},
		"a split left in":      {func(b []market.Candle) { b[5].O, b[5].H, b[5].L, b[5].C = 10, 11, 9, 10 }, false},
		"a bad print":          {func(b []market.Candle) { b[5].H = 9999 }, false},
		"out of order":         {func(b []market.Candle) { b[5].T = b[4].T }, false},
		"a month without bars": {func(b []market.Candle) { b[0].T -= 30 * day }, false},
		"a market nobody trades": {func(b []market.Candle) {
			for i := range b[:4] {
				b[i].O, b[i].H, b[i].L = b[i].C, b[i].C, b[i].C
			}
		}, false},
	} {
		b := flatDays(20, from)
		c.change(b)
		w, ok := clean(b)
		if ok != c.ok {
			t.Errorf("%s: ok %v", name, ok)
		}
		for _, x := range w {
			if ok && (x.H < x.O || x.L > x.O || x.H < x.C) {
				t.Errorf("%s: %+v", name, x)
			}
		}
	}
}

func TestShow(t *testing.T) {
	bars := []market.Candle{{T: 1, O: 0.00001234567, H: 0.0000125, L: 0.000012, C: 0.0000123}, {T: 2, O: 0.0000123, H: 0.0000246, L: 0.0000123, C: 0.0000246}}
	shown, factor := show(bars, 0, true)
	if shown[0].C != 100 || shown[1].C != 200 || math.Abs(factor*0.0000123-100) > 1e-9 {
		t.Errorf("scaled %+v %v", shown, factor)
	}
	if shown, factor = show(bars, 0, false); factor != 1 || shown[0].O != 0.0000123457 {
		t.Errorf("as it was %+v", shown)
	}
}

func TestMarkets(t *testing.T) {
	for _, k := range []string{US, Asia, Coin} {
		all := markets(k)
		if len(all) < 20 {
			t.Errorf("%s: %d markets", k, len(all))
		}
		for _, a := range all {
			if (a.Class == market.Stock) != (k != Coin) || a.Listing != nil && a.Listing.Region != k {
				t.Errorf("%s holds %s", k, a.Symbol)
			}
		}
	}
}

// The terms are the same whatever the market, so they do not give it away.
func TestTermsHideTheMarket(t *testing.T) {
	for _, k := range []string{US, Asia, Coin} {
		all := markets(k)
		first := termsFor(all[0])
		for _, a := range all {
			got := termsFor(a)
			if got.Contract != "" || got.MaxLeverage != first.MaxLeverage || got.FeeRate != first.FeeRate || len(got.Tiers) != len(first.Tiers) || got.BaseFunding != first.BaseFunding {
				t.Errorf("%s: %s has terms of its own: %+v", k, a.Symbol, got)
			}
		}
	}
}
