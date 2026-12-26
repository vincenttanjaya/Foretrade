package strategy

import (
	"context"
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/vincenttanjaya/Foretrade/api/internal/app"
	"github.com/vincenttanjaya/Foretrade/api/internal/market"
)

// An indicator can read bars other than the ones the rules trade: a longer
// timeframe of the same market ("only long while the daily close is above its
// 50-day average") or another market ("only while the S&P 500 is above its
// 200-day average"). Such a bar counts only once it has closed, in a backtest
// as in the live signal, so the rules never see a day before it is over.

// BarSource names the bars an indicator reads besides the spec's own: "" is the
// spec's own market or interval.
type BarSource struct{ Symbol, Interval string }

// Others are the bars behind a spec's sources, oldest first; nil for a spec
// that reads only its own.
type Others map[BarSource][]market.Candle

// indexes are the stock indexes a rule can read: their daily closes go back
// years, where the index perps' own bars are too young for a 200-day average.
var indexes = map[string]string{"SPX": "S&P 500", "NDX": "Nasdaq 100", "N225": "Nikkei 225", "KOSPI": "KOSPI", "HSI": "Hang Seng", "TWII": "Taiwan Weighted", "STI": "Straits Times"}

const (
	maxSources = 4
	// sourceStale is how old a source's last closed bar may be and still count:
	// longer than any exchange's holidays. Past it the condition is unknown, and does not hold.
	sourceStale = 12 * 86400
)

func (in Indicator) source() BarSource { return BarSource{in.Symbol, in.Interval} }

// indicators are every indicator of the spec's rules, to read or to change.
func (s *Spec) indicators() []*Indicator {
	var out []*Indicator
	for _, rs := range []*RuleSet{s.LongEntry, s.LongExit, s.ShortEntry, s.ShortExit} {
		if rs == nil {
			continue
		}
		for _, cs := range [][]Condition{rs.All, rs.Any} {
			for i := range cs {
				out = append(out, &cs[i].Left, &cs[i].Right)
			}
		}
	}
	return out
}

// sources are the other bars the spec reads, each once, in the order it names them.
func (s Spec) sources() []BarSource {
	var out []BarSource
	for _, in := range s.indicators() {
		if src := in.source(); src != (BarSource{}) && !slices.Contains(out, src) {
			out = append(out, src)
		}
	}
	return out
}

// checkSource validates where an indicator reads from. A constant reads
// nothing, and the spec's own bars are left unnamed.
func (s *Spec) checkSource(in *Indicator) error {
	if in.Kind == "const" {
		in.Symbol, in.Interval = "", ""
		return nil
	}
	in.Symbol = strings.ToUpper(strings.TrimSpace(in.Symbol))
	if in.Symbol != "" {
		if _, index := indexes[in.Symbol]; index {
			if in.Interval == "" {
				in.Interval = "1d"
			}
			if in.Interval != "1d" {
				return fmt.Errorf("%s has daily bars only: its interval must be 1d", in.Symbol)
			}
			if in.Kind == "volume" || in.Kind == "volume_sma" {
				return fmt.Errorf("%s is an index and has no volume", in.Symbol)
			}
			return nil
		}
		info, ok := market.Lookup(in.Symbol)
		if !ok {
			return fmt.Errorf("an indicator's symbol %q is neither an index (SPX, NDX, N225, KOSPI, HSI, TWII, STI) nor in the universe", in.Symbol)
		}
		in.Symbol = info.Symbol
	}
	if in.Interval != "" && !market.ValidInterval(in.Interval) {
		return fmt.Errorf("an indicator's interval %q must be one of 15m, 1h, 4h, 1d", in.Interval)
	}
	if in.Interval != "" && market.BarSeconds(in.Interval) < market.BarSeconds(s.Interval) {
		return fmt.Errorf("an indicator's interval must not be shorter than the spec's %s", s.Interval)
	}
	if (in.Symbol == "" || in.Symbol == s.Symbol) && (in.Interval == "" || in.Interval == s.Interval) {
		in.Symbol, in.Interval = "", ""
	}
	return nil
}

// priced kinds are in the market's own price: comparing two markets' prices says nothing.
var priced = []string{"price", "sma", "ema", "wma", "hma", "highest", "lowest", "bb_upper", "bb_lower", "supertrend", "atr_stop"}

func (s *Spec) checkSources() error {
	for _, set := range []struct {
		name string
		rs   *RuleSet
	}{{"longEntry", s.LongEntry}, {"longExit", s.LongExit}, {"shortEntry", s.ShortEntry}, {"shortExit", s.ShortExit}} {
		if set.rs == nil {
			continue
		}
		for _, cs := range [][]Condition{set.rs.All, set.rs.Any} {
			for i := range cs {
				l, r := &cs[i].Left, &cs[i].Right
				for _, in := range []*Indicator{l, r} {
					if err := s.checkSource(in); err != nil {
						return fmt.Errorf("%s: %w", set.name, err)
					}
				}
				if l.Symbol != r.Symbol && slices.Contains(priced, l.Kind) && slices.Contains(priced, r.Kind) {
					return fmt.Errorf("%s: a condition compares the prices of two markets; give both sides the same symbol", set.name)
				}
			}
		}
	}
	if len(s.sources()) > maxSources {
		return fmt.Errorf("the rules read more than %d other timeframes and markets", maxSources)
	}
	return nil
}

// name says which bars a source is, for a message.
func (src BarSource) name(s Spec) string {
	symbol, interval := src.Symbol, src.Interval
	if symbol == "" {
		symbol = s.Symbol
	}
	if interval == "" {
		interval = s.Interval
	}
	return symbol + " " + interval
}

// foreign is a series over another source's bars, on the spec's own: at each
// bar, the value of the newest source bar that had closed when it closed.
func (ev *evaluator) foreign(in Indicator) []float64 {
	src := in.source()
	out := make([]float64, len(ev.candles))
	for i := range out {
		out[i] = math.NaN()
	}
	bars := ev.others[src]
	if len(bars) == 0 {
		ev.missing = append(ev.missing, src)
		return out
	}
	sub := ev.subs[src]
	if sub == nil {
		sub = newEvaluator(bars)
		if ev.subs == nil {
			ev.subs = map[BarSource]*evaluator{}
		}
		ev.subs[src] = sub
	}
	in.Symbol, in.Interval = "", ""
	own := sub.series(in)
	sec := ev.sec
	if src.Interval != "" {
		sec = market.BarSeconds(src.Interval)
	}
	j := -1
	for i, c := range ev.candles {
		at := c.T + ev.sec // when this bar closes and the rules are read
		for j+1 < len(bars) && bars[j+1].T+sec <= at {
			j++
		}
		if j >= 0 && at-(bars[j].T+sec) <= sourceStale {
			out[i] = own[j]
		}
	}
	return out
}

// LoadOthers reads the bars behind s's sources that its rules need over
// closed, warm-up included. A spec without sources costs nothing. A source
// that cannot be read is an error: a filter is never taken as passed.
func LoadOthers(ctx context.Context, d *app.Deps, s Spec, closed []market.Candle) (Others, error) {
	return loadOthers(ctx, d, s, closed, nil)
}

// loadOthers is LoadOthers with before called ahead of each candle read (a scan's pacing).
func loadOthers(ctx context.Context, d *app.Deps, s Spec, closed []market.Candle, before func(symbol string, bars int) error) (Others, error) {
	sources := s.sources()
	if len(sources) == 0 || len(closed) == 0 {
		return nil, nil
	}
	out := Others{}
	from, to := closed[0].T, closed[len(closed)-1].T+market.BarSeconds(s.Interval)
	for _, src := range sources {
		warm := 100
		for _, in := range s.indicators() {
			if in.source() == src {
				warm = max(warm, 4*reach(*in))
			}
		}
		var bars []market.Candle
		var err error
		if _, index := indexes[src.Symbol]; index {
			bars, err = indexBars(ctx, d, src.Symbol)
		} else {
			on := s
			if src.Symbol != "" {
				on.Symbol = src.Symbol
			}
			if src.Interval != "" {
				on.Interval = src.Interval
			}
			bars, err = sourceBars(ctx, d, on.Symbol, on.Interval, from, to, warm, before)
		}
		if err != nil {
			return nil, fmt.Errorf("%s for the filter: %w", src.name(s), err)
		}
		out[src] = bars
	}
	return out, nil
}

// maxSourceBars is what one candle read returns at most.
const maxSourceBars = 3000

func sourceBars(ctx context.Context, d *app.Deps, symbol, interval string, from, to int64, warm int, before func(string, int) error) ([]market.Candle, error) {
	sec := market.BarSeconds(interval)
	need := func(until int64) int { return int((until-from)/sec) + warm + 2 }
	n := need(time.Now().Unix())
	if before != nil {
		if err := before(symbol, min(n, maxSourceBars)); err != nil {
			return nil, err
		}
	}
	if n <= maxSourceBars { // the newest bars reach back far enough, and they are cached
		return d.Market.Candles(ctx, symbol, interval, n)
	}
	return d.Market.CandlesBefore(ctx, symbol, interval, time.Unix(to, 0), min(need(to), maxSourceBars))
}

// indexBars are an index's daily bars, each stamped 00:00 UTC of its session's
// date. The feed keeps a chart an hour at most, and every session ends hours
// before its date does in UTC, so a bar that counts as closed holds its final close.
func indexBars(ctx context.Context, d *app.Deps, key string) ([]market.Candle, error) {
	ch, err := d.YahooSource().Chart(ctx, market.Benchmarks[key], "10y", "1d")
	if err != nil {
		return nil, err
	}
	loc := ch.Meta.Location()
	var out []market.Candle
	for _, b := range ch.Bars {
		y, m, day := b.T.In(loc).Date()
		c := market.Candle{T: time.Date(y, m, day, 0, 0, 0, 0, time.UTC).Unix(), O: b.O, H: b.H, L: b.L, C: b.C, V: b.V}
		if n := len(out); n > 0 && out[n-1].T >= c.T {
			out[n-1] = c // the same session read twice: the live bar
			continue
		}
		out = append(out, c)
	}
	if len(out) == 0 {
		return nil, errors.New("no daily bars")
	}
	return out, nil
}
