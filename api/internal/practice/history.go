package practice

import (
	"context"
	"fmt"
	"log/slog"
	"math"
	"strings"
	"time"

	"github.com/vincenttanjaya/Foretrade/api/internal/app"
	"github.com/vincenttanjaya/Foretrade/api/internal/market"
	"github.com/vincenttanjaya/Foretrade/api/internal/paper"
)

const (
	before = 100                 // bars shown before the first step
	recent = 30 * 24 * time.Hour // a stretch ends at least this long ago: nobody should remember it from last week
	tries  = 6                   // markets asked before giving up
	budget = 25 * time.Second    // of all of them together
	// A bar that moves the close by more than this, either way, is taken for a split or a bad print, not a price.
	jump     = 2.5
	flatBars = 0.1                      // share of a stretch's bars that may have no range: more is a market nobody traded
	silence  = 15 * 24 * time.Hour      // between two bars: longer is a halt
	oldest   = 946_684_800              // 2000-01-01: older daily bars often lack their real highs and lows
	coinPast = 6 * 365 * 24 * time.Hour // how far back hourly bars of coins are looked for
)

// stretch is a piece of one market's past.
type stretch struct {
	info     market.AssetInfo
	source   string
	currency string
	bars     []market.Candle // real prices
}

// markets are the instruments of a kind: every one whose past can be read.
func markets(kind string) []market.AssetInfo {
	if kind == Coin {
		return market.CryptoUniverse
	}
	var out []market.AssetInfo
	for _, a := range market.Instruments() {
		if a.Class == market.Stock && a.Listing != nil && a.Listing.Yahoo != "" && a.Listing.Region == kind {
			out = append(out, a)
		}
	}
	return out
}

// draw picks a random stretch of n bars. pick(n) is a random number under n.
// What fails here is logged without a round, which does not exist yet.
func draw(ctx context.Context, d *app.Deps, kind, interval string, n int, now time.Time, pick func(int) int) (stretch, error) {
	ctx, cancel := context.WithTimeout(ctx, budget)
	defer cancel()
	for range tries {
		k := kind
		if k == Surprise {
			k = []string{US, Asia, Coin}[pick(3)]
		}
		from := markets(k)
		s := stretch{info: from[pick(len(from))]}
		var err error
		if k == Coin {
			err = s.coin(ctx, d, interval, n, now, pick)
		} else {
			err = s.stock(ctx, d, interval, n, now, pick)
		}
		if ctx.Err() != nil {
			break
		}
		if err != nil {
			slog.Warn("practice: a market's past could not be read", "err", err)
			continue
		}
		if s.bars != nil {
			return s, nil
		}
	}
	if err := context.Cause(ctx); err == context.Canceled {
		return stretch{}, err
	}
	return stretch{}, fmt.Errorf("%w: no past stretch could be read", market.ErrUpstream)
}

// stock takes the stretch from the listing's own history: decades of daily
// bars, two years of hourly ones. bars stays nil when it has no good one.
func (s *stretch) stock(ctx context.Context, d *app.Deps, interval string, n int, now time.Time, pick func(int) int) error {
	rng, iv := "max", "1d"
	if interval != "1d" {
		rng, iv = "2y", "60m"
	}
	ch, err := d.YahooSource().Chart(ctx, s.info.Listing.Yahoo, rng, iv)
	if err != nil {
		return err
	}
	s.currency = ch.Meta.Currency
	s.source = "Yahoo Finance, " + s.info.Listing.Yahoo
	s.bars = window(market.ListingCandles(ch, interval), n, now, pick)
	return nil
}

// coin takes the stretch from Binance's spot bars.
func (s *stretch) coin(ctx context.Context, d *app.Deps, interval string, n int, now time.Time, pick func(int) int) error {
	s.currency, s.source = "USD", "Binance, "+strings.TrimSuffix(s.info.Pair, "USDT")+"/USDT"
	days, err := d.Market.Candles(ctx, s.info.Symbol, "1d", 3000)
	if err != nil {
		return err
	}
	if interval == "1d" {
		s.bars = window(days, n, now, pick)
		return nil
	}
	if len(days) == 0 {
		return nil
	}
	// Anywhere between its listing and lately.
	first := max(days[0].T, now.Add(-coinPast).Unix()) + int64(n)*market.BarSeconds(interval)
	last := now.Add(-recent).Unix()
	if first >= last {
		return nil
	}
	end := time.Unix(first+int64(pick(int(last-first))), 0)
	bars, err := d.Market.CandlesBefore(ctx, s.info.Symbol, interval, end, n)
	if err != nil {
		return err
	}
	s.bars = window(bars, n, now, pick)
	return nil
}

// window is n consecutive good bars from anywhere in the history, all of them
// recent enough ago; nil when a few looks find none.
func window(all []market.Candle, n int, now time.Time, pick func(int) int) []market.Candle {
	limit := now.Add(-recent).Unix()
	for len(all) > 0 && all[len(all)-1].T > limit {
		all = all[:len(all)-1]
	}
	for len(all) > 0 && all[0].T < oldest {
		all = all[1:]
	}
	if len(all) < n {
		return nil
	}
	for range 8 {
		i := pick(len(all) - n + 1)
		if w, ok := clean(all[i : i+n]); ok {
			return w
		}
	}
	return nil
}

// clean is a copy of bars that are fit to trade on: whole prices, in order,
// with no break that is not the market's own.
func clean(bars []market.Candle) ([]market.Candle, bool) {
	out := make([]market.Candle, len(bars))
	flat := 0
	for i, c := range bars {
		for _, x := range []float64{c.O, c.H, c.L, c.C} {
			if !(x > 0) || math.IsInf(x, 0) {
				return nil, false
			}
		}
		// Old bars can hold an open outside the day's range.
		c = market.Candle{T: c.T, O: c.O, H: max(c.H, c.O, c.C), L: min(c.L, c.O, c.C), C: c.C}
		if c.H == c.L {
			flat++
		}
		if i > 0 {
			last := out[i-1]
			if c.T <= last.T || c.T-last.T > int64(silence.Seconds()) || c.C > last.C*jump || c.C*jump < last.C || c.H > last.C*2*jump || c.L*2*jump < last.C {
				return nil, false
			}
		}
		out[i] = c
	}
	return out, float64(flat) <= flatBars*float64(len(out))
}

// show turns real bars into the ones a round is played on: from 100 at the
// close before the first step when scaled, and to six figures either way, so
// what the user sees is exactly what their orders are filled on.
func show(bars []market.Candle, start int, scaled bool) (shown []market.Candle, factor float64) {
	factor = 1
	if scaled {
		factor = 100 / bars[start].C
	}
	shown = make([]market.Candle, len(bars))
	for i, c := range bars {
		shown[i] = market.Candle{T: c.T, O: fig(c.O * factor), H: fig(c.H * factor), L: fig(c.L * factor), C: fig(c.C * factor)}
	}
	return shown, factor
}

// termsFor is what every round is played under: PopDEX's terms for large
// stocks, whatever the market is. Its own terms would name it (100x is BTC or
// ETH), so they are told at the end. Only the base funding rate is the kind's.
func termsFor(info market.AssetInfo) paper.PerpMargin {
	t, _ := paper.PopdexMargin("")
	own, _ := paper.PopdexMargin(info.Symbol)
	t.BaseFunding = own.BaseFunding
	return t
}

// fig rounds to six significant figures.
func fig(x float64) float64 {
	if x == 0 || math.IsNaN(x) || math.IsInf(x, 0) {
		return 0
	}
	p := math.Pow(10, 5-math.Floor(math.Log10(math.Abs(x))))
	return math.Round(x*p) / p
}
