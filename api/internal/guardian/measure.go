package guardian

import (
	"context"
	"math"
	"slices"
	"time"

	"github.com/vincenttanjaya/Foretrade/api/internal/live"
	"github.com/vincenttanjaya/Foretrade/api/internal/market"
)

const (
	keepMeasure  = 12 * time.Hour
	retryMeasure = 30 * time.Minute // after a read that failed
	readMeasure  = 8 * time.Second
	readsPerPass = 3 // with readMeasure, less than perUser: a new user's long list of stocks is measured over a few passes

	dayWindow = 60 // sessions a normal day is measured on
	dayLeast  = 20

	long      = 30 * time.Hour // an exchange shut for longer than any night: a weekend or a holiday
	breakBars = 3000           // hourly: about four months, all the market data gives at once
	breaks    = 4              // fewer than that measured say nothing
	covered   = 0.8            // of a closure's hours must have a price
)

// measured is a value kept in memory until; nil could not be measured.
type measured[T any] struct {
	value *T
	until time.Time
}

// recall reads a measurement from memory, else takes it while the pass still
// has reads left. nil is unknown: this pass speaks without it.
func recall[T any](ctx context.Context, s *Service, kept map[string]measured[T], symbol string, left *int, now time.Time, read func(context.Context) (*T, error)) *T {
	if m, ok := kept[symbol]; ok && now.Before(m.until) {
		return m.value
	}
	if *left == 0 {
		return kept[symbol].value
	}
	*left--
	ctx, cancel := context.WithTimeout(ctx, readMeasure)
	defer cancel()
	v, err := read(ctx)
	m := measured[T]{v, now.Add(keepMeasure)}
	if err != nil {
		m = measured[T]{kept[symbol].value, now.Add(retryMeasure)}
	}
	kept[symbol] = m
	return m.value
}

// normalDay is how far a stock's price moves on an ordinary day, in percent:
// half of its last 60 sessions moved less, half more.
func (s *Service) normalDay(ctx context.Context, info market.AssetInfo) (*float64, error) {
	var closes []float64
	h, err := s.d.Market.DailyHistoryUSD(ctx, info.Symbol)
	if err == nil {
		for _, c := range h.Closes {
			closes = append(closes, c.C)
		}
		return middle(closes), nil
	}
	// The perpetual's own days, without the weekends on which the stock itself doesn't trade.
	bars, err := s.d.Market.Candles(ctx, info.Symbol, "1d", 2*dayWindow)
	if err != nil {
		return nil, err
	}
	for _, b := range bars {
		if d := time.Unix(b.T, 0).UTC().Weekday(); info.Listing == nil || d != time.Saturday && d != time.Sunday {
			closes = append(closes, b.C)
		}
	}
	return middle(closes), nil
}

// middle is the median size of the last moves from close to close, in percent; nil on too few.
func middle(closes []float64) *float64 {
	var moves []float64
	for i := max(1, len(closes)-dayWindow); i < len(closes); i++ {
		if m := math.Abs(closes[i]/closes[i-1]-1) * 100; closes[i-1] > 0 && !math.IsNaN(m) && !math.IsInf(m, 0) {
			moves = append(moves, m)
		}
	}
	if len(moves) < dayLeast {
		return nil
	}
	slices.Sort(moves)
	n := len(moves)
	m := (moves[(n-1)/2] + moves[n/2]) / 2
	if !(m > 0) {
		return nil
	}
	return &m
}

// swings are how far a perpetual went, in percent of its price when its
// exchange closed, over each past closure: down and up, before it opened again.
type swings struct{ down, up []float64 }

func (s *Service) swings(ctx context.Context, info market.AssetInfo) (*swings, error) {
	bars, err := s.d.Market.Candles(ctx, info.Symbol, "1h", breakBars)
	if err != nil || len(bars) == 0 {
		return nil, err
	}
	return swingsOf(info.Listing.SessionVenue, bars), nil
}

// swingsOf measures every long closure of venue that the hourly bars, oldest first, cover.
func swingsOf(venue string, bars []market.Candle) *swings {
	var out swings
	first, last := time.Unix(bars[0].T, 0), time.Unix(bars[len(bars)-1].T, 0).Add(time.Hour)
	for t := first; t.Before(last); {
		from, to, known := closure(venue, t)
		if !known { // before the first year the exchange's calendar is known for
			t = t.Add(24 * time.Hour)
			continue
		}
		if to.After(last) {
			break
		}
		if down, up, ok := swing(bars, from, to); ok {
			out.down, out.up = append(out.down, down), append(out.up, up)
		}
		t = to
	}
	return &out
}

// swing is the furthest fall and rise over the whole bars between from and to,
// from the last price at from.
func swing(bars []market.Candle, from, to time.Time) (down, up float64, ok bool) {
	i, _ := slices.BinarySearchFunc(bars, from.Add(-time.Hour).Unix(), func(b market.Candle, t int64) int {
		if b.T <= t {
			return -1
		}
		return 1
	})
	if i == 0 || from.Unix()-bars[i-1].T > int64(3*time.Hour/time.Second) {
		return 0, 0, false
	}
	at, n := bars[i-1].C, 0
	for ; i < len(bars) && bars[i].T+3600 <= to.Unix(); i++ {
		if !(at > 0) || !(bars[i].L > 0) || !(bars[i].H > 0) {
			return 0, 0, false
		}
		down, up = max(down, (1-bars[i].L/at)*100), max(up, (bars[i].H/at-1)*100)
		n++
	}
	return down, up, float64(n) >= covered*to.Sub(from).Hours()
}

// closure is venue's next closure longer than a night that begins at or after
// t. known is false past its verified calendar and for a venue without one.
func closure(venue string, t time.Time) (from, to time.Time, known bool) {
	traded := false // a session was seen, so the closing found next is a whole one
	for range 40 {  // a session and a night, or a morning and a lunch, each: longer than any run without a weekend
		h, ok := market.HoursAt(venue, t)
		if !ok || h.ChangesAt == nil {
			break
		}
		if !h.Open && traded && h.ChangesAt.Sub(t) > long {
			return t, *h.ChangesAt, true
		}
		traded = traded || h.Open
		t = *h.ChangesAt
	}
	return from, to, false
}

// closed is the closure of info's exchange that is due within hours, with what
// earlier ones did to a position of that side.
func (s *Service) closed(ctx context.Context, x Seen, info market.AssetInfo, hours float64, left *int, now time.Time) (c *Closed, unknown bool) {
	venue := info.Listing.SessionVenue
	from, to, known := closure(venue, now)
	if !known {
		return nil, true
	}
	if from.Sub(now).Hours() > hours {
		return nil, false
	}
	zone, _ := market.VenueZone(venue)
	c = &Closed{City: market.Cities[venue], Venue: venue, From: from, To: to}
	for d := from.In(zone); d.Before(to); d = d.AddDate(0, 0, 1) {
		c.Weekend = c.Weekend || d.Weekday() == time.Saturday
	}
	past := recall(ctx, s, s.breaks, info.Symbol, left, now, func(ctx context.Context) (*swings, error) { return s.swings(ctx, info) })
	if past == nil || len(past.down) < breaks {
		return c, false
	}
	side := past.down
	if x.Side == live.Short {
		side = past.up
	}
	c.N, c.Worst = len(side), slices.Max(side)
	for _, far := range side {
		if x.Away != nil && far >= *x.Away {
			c.Reached++
		}
	}
	return c, false
}
