package strategy

import (
	"context"
	"log/slog"
	"maps"
	"slices"
	"sync"
	"time"

	"github.com/vincenttanjaya/Foretrade/api/internal/market"
	"github.com/vincenttanjaya/Foretrade/api/internal/paper"
)

const (
	// ponytail: a leveraged backtest reads at most its last 7 months of settled
	// funding (a page of Hyperliquid's weighs about 45 of its 1,200 a minute);
	// the hours before them are assumed, and labelled so.
	fundingPageHours = 499
	fundingPages     = 10
	fundingBudget    = 10 * time.Second // of one request's reading
	fundingRetry     = time.Minute      // after a failure, what is known is served this long
	maxFundingKept   = 32               // symbols
	minAverageHours  = 7 * 24           // settled hours before their average stands in for the others
)

// Rates is a market's settled hourly funding: what longs paid at the top of
// each hour, by its unix time, as a fraction of the position. The zero value knows none.
type Rates struct {
	hourly  map[int64]float64
	sources []string
}

// NewRates is the settled rates source published.
func NewRates(source string, settled []market.FundingRate) Rates {
	r := Rates{hourly: make(map[int64]float64, len(settled))}
	for _, f := range settled {
		r.hourly[f.Hour.Unix()] = f.Rate
	}
	if len(settled) > 0 {
		r.sources = []string{source}
	}
	return r
}

// over is the hourly rate at every hour in (from, to], and what it rests on:
// the settled one, clamped to the venue's cap, else ask (percent per 8 hours),
// the average of the settled ones in the window, or the venue's base rate.
func (r Rates) over(from, to int64, terms paper.PerpMargin, ask *float64) (func(hour int64) float64, FundingBasis) {
	clamp := func(x float64) float64 {
		if c := terms.FundingCap; c > 0 {
			return max(-c, min(x, c))
		}
		return x
	}
	hours, settled, sum := 0, 0, 0.0
	for h := (from/3600 + 1) * 3600; h <= to; h += 3600 {
		hours++
		if x, ok := r.hourly[h]; ok {
			settled++
			sum += clamp(x)
		}
	}
	b := FundingBasis{Sources: []string{}, AssumedFrom: "base"}
	assumed := terms.BaseFunding
	switch {
	case ask != nil:
		assumed, b.AssumedFrom = *ask/100/8, "yours"
	case settled >= minAverageHours:
		assumed, b.AssumedFrom = sum/float64(settled), "average"
	}
	if settled > 0 {
		b.Sources, b.SettledPct = r.sources, round2(float64(settled)/float64(hours)*100)
	}
	b.AssumedRatePct = assumed * 8 * 100
	return func(h int64) float64 {
		if x, ok := r.hourly[h]; ok {
			return clamp(x)
		}
		return assumed
	}, b
}

// fundingCache keeps the settled funding leveraged backtests have read. The
// zero value is ready.
type fundingCache struct {
	mu   sync.Mutex
	kept map[string]*fundingEntry
}

type fundingEntry struct {
	busy         chan struct{} // held while reading
	used         time.Time     // guarded by the cache's mu
	rates        Rates         // replaced, never changed: runs read it while the next request reads more
	oldest, last time.Time     // the hours read so far, both included; zero before the first
	start        bool          // no venue has anything before oldest
	failed       time.Time
}

// read is symbol's settled rates for the hours from..to, as far back as
// fundingPages reaches. What can't be read is left out: the caller sees which
// hours it has.
func (f *fundingCache) read(ctx context.Context, m *market.Client, symbol string, from, to time.Time) Rates {
	f.mu.Lock()
	if f.kept == nil {
		f.kept = map[string]*fundingEntry{}
	}
	e := f.kept[symbol]
	if e == nil {
		if len(f.kept) >= maxFundingKept {
			delete(f.kept, slices.MinFunc(slices.Collect(maps.Keys(f.kept)), func(a, b string) int { return f.kept[a].used.Compare(f.kept[b].used) }))
		}
		e = &fundingEntry{busy: make(chan struct{}, 1)}
		f.kept[symbol] = e
	}
	e.used = time.Now()
	f.mu.Unlock()

	select {
	case e.busy <- struct{}{}:
	case <-ctx.Done():
		return Rates{}
	}
	defer func() { <-e.busy }()
	ctx, cancel := context.WithTimeout(ctx, fundingBudget)
	defer cancel()
	if time.Since(e.failed) < fundingRetry {
		return e.rates
	}
	to = to.UTC().Truncate(time.Hour)
	if now := time.Now().UTC().Truncate(time.Hour); to.After(now) {
		to = now
	}
	const reach = fundingPages * fundingPageHours * time.Hour
	if floor := to.Add(-reach); from.Before(floor) {
		from = floor
	}
	from = from.UTC().Truncate(time.Hour)
	if e.last.IsZero() || e.last.Before(from) || e.oldest.After(to) { // nothing kept that touches this window
		e.rates, e.oldest, e.last, e.start = Rates{}, to.Add(time.Hour), to, false
	}
	if to.After(e.last) {
		if err := e.page(ctx, m, symbol, e.last.Add(time.Hour), to); err != nil {
			e.fail(ctx, symbol, err)
			return e.rates
		}
		e.last = to
	}
	for !e.start && from.Before(e.oldest) {
		hi := e.oldest.Add(-time.Hour)
		lo := hi.Add(-fundingPageHours * time.Hour).Add(time.Hour)
		if lo.Before(from) {
			lo = from
		}
		known := len(e.rates.hourly)
		if err := e.page(ctx, m, symbol, lo, hi); err != nil {
			e.fail(ctx, symbol, err)
			break
		}
		e.oldest = lo
		// A page of only a few hours can be empty by chance; a full one means the contract is younger.
		e.start = len(e.rates.hourly) == known && hi.Sub(lo) > 24*time.Hour
	}
	return e.rates
}

func (e *fundingEntry) fail(ctx context.Context, symbol string, err error) {
	if ctx.Err() == nil || context.Cause(ctx) == context.DeadlineExceeded { // not the client leaving
		e.failed = time.Now()
		slog.Warn("strategy: funding history", "symbol", symbol, "err", err)
	}
}

// page adds the hours lo..hi: PopDEX's own contract first, and Hyperliquid's
// where PopDEX had none settled.
func (e *fundingEntry) page(ctx context.Context, m *market.Client, symbol string, lo, hi time.Time) error {
	hourly, sources := maps.Clone(e.rates.hourly), slices.Clone(e.rates.sources)
	if hourly == nil {
		hourly = map[int64]float64{}
	}
	add := func(source string, rates []market.FundingRate) {
		n := len(hourly)
		for _, r := range rates {
			if _, ok := hourly[r.Hour.Unix()]; !ok {
				hourly[r.Hour.Unix()] = r.Rate
			}
		}
		if len(hourly) > n && !slices.Contains(sources, source) {
			sources = append(sources, source)
		}
	}
	rates, _, err := m.PopdexFunding(ctx, symbol, lo, hi)
	add("PopDEX", rates)
	if info, _ := market.Lookup(symbol); info.Venue != market.PopdexVenue && (len(rates) == 0 || rates[0].Hour.After(lo.Add(time.Hour))) {
		var err2 error
		if rates, _, err2 = m.FundingHistory(ctx, symbol, lo, hi); err2 != nil {
			err = err2
		} else {
			err = nil // PopDEX is down, and this venue's rates stand in for its
		}
		add("Hyperliquid", rates)
	}
	if err != nil {
		return err
	}
	e.rates = Rates{hourly: hourly, sources: sources}
	return nil
}
