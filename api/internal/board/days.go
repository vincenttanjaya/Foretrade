package board

import (
	"context"
	"errors"
	"log/slog"
	"math"
	"slices"
	"time"

	"github.com/vincenttanjaya/Foretrade/api/internal/market"
	"github.com/vincenttanjaya/Foretrade/api/internal/yahoo"
)

const (
	sessionsKept  = 60 // the daily moves a normal day is taken from: about three months
	sessionsLeast = 20 // fewer say nothing about a normal day
	afterClose    = 20 * time.Minute
	readAgain     = time.Hour // after a failure, or while the day's last bar is missing
	unknownHours  = 12 * time.Hour
)

// session is one finished trading day of what a perp follows.
type session struct {
	Day string // the exchange's own date
	L   float64
	C   float64
}

// history is the last daily prices behind a perp, as the worker read them.
type history struct {
	days     []session
	currency string
	perp     bool      // the perp's own days: there is no stock to read
	tried    time.Time // the last attempt
	covers   time.Time // the close the newest day should be of; zero where the hours are unknown
	late     bool      // that day wasn't there yet
	failed   bool      // the last attempt; days may be from before
}

// due says whether h is worth reading again at t for a stock trading at venue.
func (h history) due(venue string, t time.Time) bool {
	if h.tried.IsZero() {
		return true
	}
	if h.failed || h.late {
		return t.Sub(h.tried) >= readAgain
	}
	last, ok := market.LastClose(venue, t.Add(-afterClose))
	if !ok || h.perp {
		return t.Sub(h.tried) >= unknownHours
	}
	return last.After(h.covers)
}

// normalDay is the middle of the last sessions' moves from close to close,
// up or down, in %. ok is false with too few.
func normalDay(days []session) (pct float64, n int, ok bool) {
	days = recent(days)
	var moves []float64
	for i := 1; i < len(days); i++ {
		moves = append(moves, math.Abs(days[i].C/days[i-1].C-1)*100)
	}
	if len(moves) < sessionsLeast {
		return 0, len(moves), false
	}
	slices.Sort(moves)
	n = len(moves)
	return (moves[(n-1)/2] + moves[n/2]) / 2, n, true
}

// reached counts the last sessions whose low was at least pct below the close
// before: a long opened there and liquidated at that distance was gone within the day.
func reached(days []session, pct float64) (n int) {
	days = recent(days)
	for i := 1; i < len(days); i++ {
		if days[i].L <= days[i-1].C*(1-pct/100) {
			n++
		}
	}
	return n
}

func recent(days []session) []session { return days[max(len(days)-sessionsKept-1, 0):] }

// finished are a daily chart's days without the one still trading at t.
func finished(ch yahoo.Chart, venue string, t time.Time) []session {
	loc, ok := market.VenueZone(venue)
	if !ok {
		loc = ch.Meta.Location()
	}
	var out []session
	for _, b := range ch.Bars {
		day := b.T.In(loc).Format(time.DateOnly)
		if !(b.C > 0) || !(b.L > 0) {
			continue
		}
		if _, end, ok := market.SessionDay(venue, day); ok && t.Before(end) || !ok && day >= t.In(loc).Format(time.DateOnly) {
			continue
		}
		s := session{day, b.L, b.C}
		if n := len(out); n > 0 && out[n-1].Day >= day {
			out[n-1] = s // the same day twice: the later
			continue
		}
		out = append(out, s)
	}
	return out
}

// perpDays are a perp's own finished weekdays (UTC): what stands in for a stock that can't be read.
func perpDays(bars []market.Candle, t time.Time) []session {
	var out []session
	for _, b := range bars {
		at := time.UnixMilli(b.T).UTC()
		if wd := at.Weekday(); wd == time.Saturday || wd == time.Sunday || at.Add(24*time.Hour).After(t) || !(b.C > 0) || !(b.L > 0) {
			continue
		}
		out = append(out, session{at.Format(time.DateOnly), b.L, b.C})
	}
	return out
}

// source is one daily history to read: a stock's by its Yahoo ticker, else a perp's own.
type source struct{ yahoo, symbol, venue string }

func (s source) key() string {
	if s.yahoo != "" {
		return s.yahoo
	}
	return "perp:" + s.symbol
}

func sourceOf(a market.AssetInfo) source {
	s := source{symbol: a.Symbol}
	if a.Listing != nil {
		s.yahoo, s.venue = a.Listing.Yahoo, a.Listing.SessionVenue
	}
	return s
}

// sources are the histories behind every perp of the board, each once.
func sources() (out []source) {
	seen := map[string]bool{}
	add := func(a market.AssetInfo) {
		if s := sourceOf(a); !a.QuoteFeed() && !seen[s.key()] {
			seen[s.key()] = true
			out = append(out, s)
		}
	}
	for _, a := range market.StockPerps {
		add(a)
	}
	for _, f := range market.FuturesInstruments() {
		add(f.AssetInfo)
	}
	return out
}

// Run keeps the daily histories and Binance's open interest until ctx ends.
// They are in memory only: a restart reads them again in a few minutes.
func (s *Service) Run(ctx context.Context) {
	done := make(chan struct{})
	go func() { defer close(done); s.followInterest(ctx) }()
	defer func() { <-done }()
	t := time.NewTicker(time.Minute)
	defer t.Stop()
	for {
		s.readDays(ctx)
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// readDays reads every history that is due, one every pace.
func (s *Service) readDays(ctx context.Context) {
	read, failed := 0, 0
	for _, src := range sources() {
		s.mu.Lock()
		h := s.days[src.key()]
		s.mu.Unlock()
		if !h.due(src.venue, s.now()) {
			continue
		}
		if read++; read > 1 && !wait(ctx, s.pace) {
			return
		}
		h = s.readOne(ctx, src, h)
		if ctx.Err() != nil {
			return
		}
		if h.failed {
			failed++
		}
		s.mu.Lock()
		s.days[src.key()] = h
		s.mu.Unlock()
	}
	s.readRates(ctx)
	if failed > 0 {
		slog.Warn("board: daily prices not read", "failed", failed, "of", read)
	}
}

func (s *Service) readOne(ctx context.Context, src source, was history) history {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	now := s.now()
	h := was
	h.tried, h.failed, h.late = now, false, false
	if src.yahoo == "" {
		bars, err := s.d.Market.Candles(ctx, src.symbol, "1d", 100)
		if h.failed = err != nil; err == nil {
			h.days, h.perp = recent(perpDays(bars, now)), true
		}
		return h
	}
	ch, err := s.d.YahooSource().Chart(yahoo.NoCache(ctx), src.yahoo, "6mo", "1d")
	if err != nil {
		h.failed = true
		return h
	}
	h.days, h.currency = recent(finished(ch, src.venue, now)), ch.Meta.Currency
	if last, ok := market.LastClose(src.venue, now.Add(-afterClose)); ok {
		loc, _ := market.VenueZone(src.venue)
		h.covers = last
		h.late = len(h.days) == 0 || h.days[len(h.days)-1].Day < last.In(loc).Format(time.DateOnly)
	}
	return h
}

const (
	ratesEvery = 30 * time.Minute
	ratesKept  = 6 * time.Hour // a currency moves little in that time against a perp's basis
)

type rate struct {
	usd   float64
	at    time.Time
	tried time.Time
}

// readRates reads the dollar rate of every currency the histories are in.
func (s *Service) readRates(ctx context.Context) {
	wanted := map[string]bool{}
	s.mu.Lock()
	for _, h := range s.days {
		if c := h.currency; c != "" && c != "USD" && s.now().Sub(s.rates[c].tried) >= ratesEvery {
			wanted[c] = true
		}
	}
	s.mu.Unlock()
	for c := range wanted {
		got, err := s.d.YahooSource().FX(ctx, c)
		if errors.Is(err, context.Canceled) {
			return
		}
		s.mu.Lock()
		r := s.rates[c]
		r.tried = s.now()
		if err == nil && got.USD > 0 {
			r.usd, r.at = got.USD, r.tried
		}
		s.rates[c] = r
		s.mu.Unlock()
		if err != nil {
			slog.Warn("board: exchange rate not read", "currency", c, "err", err)
		}
		if !wait(ctx, s.pace) {
			return
		}
	}
}

const (
	interestEvery  = 5 * time.Minute
	interestKept   = 15 * time.Minute
	interestPace   = 150 * time.Millisecond // Binance answers one contract at a time
	interestWanted = 10 * time.Minute       // after somebody last opened the board
)

type interest struct {
	qty       float64
	at, tried time.Time
}

// followInterest reads Binance's open interest while somebody looks at the board.
func (s *Service) followInterest(ctx context.Context) {
	t := time.NewTicker(time.Minute)
	defer t.Stop()
	for {
		s.readInterest(ctx)
		select {
		case <-ctx.Done():
			return
		case <-s.opened:
		case <-t.C:
		}
	}
}

func (s *Service) readInterest(ctx context.Context) {
	s.mu.Lock()
	idle := s.now().Sub(s.seen) > interestWanted
	s.mu.Unlock()
	if idle || s.d.Market.Futures == nil {
		return
	}
	for _, f := range market.FuturesInstruments() {
		name := f.Contract.Contract
		s.mu.Lock()
		was := s.interest[name]
		s.mu.Unlock()
		if s.now().Sub(was.tried) < interestEvery {
			continue
		}
		qty, err := s.d.Market.Futures.OpenInterest(ctx, name)
		if ctx.Err() != nil || errors.Is(err, market.ErrVenueUnavailable) {
			return // Binance turns this server away for now: the next pass asks again
		}
		was.tried = s.now()
		if err == nil {
			was.qty, was.at = qty, was.tried
		}
		s.mu.Lock()
		s.interest[name] = was
		s.mu.Unlock()
		if !wait(ctx, interestPace) {
			return
		}
	}
}

// wait sleeps d; false when ctx ended first.
func wait(ctx context.Context, d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-t.C:
		return true
	}
}
