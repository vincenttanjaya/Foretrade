package journal

import (
	"context"
	"log/slog"
	"math"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/vincenttanjaya/Foretrade/api/internal/app"
	"github.com/vincenttanjaya/Foretrade/api/internal/market"
)

// The best and worst moment of a trade (MFE and MAE), read from candles that
// lie wholly inside it plus its own fills. A candle that began before the
// entry or ended after the exit would credit the trade with prices it never
// had, so what is shown is a floor: a spike in the first or last minutes can
// be missed.

// Excursion is how far the price went for and against a trade while it was open.
type Excursion struct {
	Status string `json:"status"` // measured | pending (not read yet) | unknown
	// Reason is why it is unknown: short (held too short for the smallest candle), candles (none for that time),
	// symbol (no prices for it here), mismatch (the candles don't cover the fills' prices), open or reset.
	Reason   string   `json:"reason"`
	Bar      string   `json:"bar"`      // the candles it was read from
	Best     *float64 `json:"best"`     // prices
	Worst    *float64 `json:"worst"`    //
	BestPct  *float64 `json:"bestPct"`  // move in the trade's favour from the average entry, ≥ 0
	WorstPct *float64 `json:"worstPct"` // against it, ≤ 0
	BestR    *float64 `json:"bestR"`    // the same in units of the first risk
	WorstR   *float64 `json:"worstR"`
	KeptPct  *float64 `json:"keptPct"` // the exit's move as a share of the best one; < 0 = gave all of it back and more
}

const (
	minBars      = 3   // fewer whole candles than this say too little
	maxBars      = 700 // of one trade: the candle size grows with the holding time
	maxReads     = 40  // trades read in one pass
	readTimeout  = 20 * time.Second
	maxFailed    = 3               // symbols that can't be read, before the pass gives up
	restAfter    = 2 * time.Minute // after a pass with a failure
	priceLeeway  = 0.03            // fills may lie this far outside the candles: another venue, the edges
	quoteFeedGap = 5 * 24 * time.Hour
)

// barFor is the smallest candle that covers a holding time within maxBars.
func barFor(held time.Duration) string {
	for _, bar := range []string{"15m", "1h", "4h"} {
		if held <= maxBars*time.Duration(market.BarSeconds(bar))*time.Second {
			return bar
		}
	}
	return "1d"
}

// extremes are the best and worst price of t between its opening and end, from bars of bar's size. gap is the longest
// wait for the first and after the last whole candle that still counts as covered.
func extremes(t *Trade, end time.Time, bars []market.Candle, bar string, gap time.Duration) (best, worst float64, reason string) {
	size := market.BarSeconds(bar)
	high, low, n := math.Inf(-1), math.Inf(1), 0
	var first, last int64
	for _, b := range bars {
		if b.T < t.OpenedAt.Unix() || b.T+size > end.Unix() {
			continue
		}
		if n == 0 {
			first = b.T
		}
		last = b.T + size
		high, low, n = max(high, b.H), min(low, b.L), n+1
	}
	switch {
	case n < minBars && end.Sub(t.OpenedAt) < time.Duration((minBars+1)*size)*time.Second:
		return 0, 0, "short"
	case n < minBars, first-t.OpenedAt.Unix() > int64(gap/time.Second), end.Unix()-last > int64(gap/time.Second):
		return 0, 0, "candles"
	}
	for _, f := range t.fills {
		if f.Price > high*(1+priceLeeway) || f.Price < low*(1-priceLeeway) {
			return 0, 0, "mismatch"
		}
	}
	for _, f := range t.fills {
		high, low = max(high, f.Price), min(low, f.Price)
	}
	if t.sign() > 0 {
		return high, low, ""
	}
	return low, high, ""
}

// seen is a stored journal_excursions row.
type seen struct {
	closedAt    time.Time
	bar, reason string
	best, worst *float64
}

func readExcursions(ctx context.Context, db *pgxpool.Pool, userID string) (map[string]seen, error) {
	rows, err := db.Query(ctx, "select trade_id, closed_at, bar, best, worst, reason from journal_excursions where user_id = $1", userID)
	if err != nil {
		return nil, err
	}
	out := map[string]seen{}
	var id string
	var x seen
	_, err = pgx.ForEachRow(rows, []any{&id, &x.closedAt, &x.bar, &x.best, &x.worst, &x.reason}, func() error {
		out[id] = x
		return nil
	})
	return out, err
}

// setExcursion shows what was read of t, or that it still has to be.
func (t *Trade) setExcursion(x seen) {
	switch {
	case t.Status != "closed":
		t.Excursion = Excursion{Status: "unknown", Reason: t.Status}
	case !x.closedAt.Equal(t.ClosedAt.Truncate(time.Microsecond)):
		t.Excursion = Excursion{Status: "pending"}
	case x.reason != "" || x.best == nil || x.worst == nil:
		t.Excursion = Excursion{Status: "unknown", Reason: x.reason, Bar: x.bar}
	default:
		t.Excursion = t.excursion(*x.best, *x.worst, x.bar)
	}
}

func (t *Trade) excursion(best, worst float64, bar string) Excursion {
	pct := func(price float64) float64 { return t.sign() * (price - t.Entry) / t.Entry * 100 }
	x := Excursion{Status: "measured", Bar: bar, Best: &best, Worst: &worst, BestPct: new(max(pct(best), 0)), WorstPct: new(min(pct(worst), 0))}
	if t.RiskUsd != nil && *t.RiskUsd > 0 {
		perR := *t.RiskUsd / t.Qty / t.Entry * 100 // the first risk as a percentage move
		x.BestR, x.WorstR = new(*x.BestPct/perR), new(*x.WorstPct/perR)
	}
	if t.Exit != nil && t.Status == "closed" && *x.BestPct > 0 {
		x.KeptPct = new(pct(*t.Exit) / *x.BestPct * 100)
	}
	return x
}

// readExtremes reads t's candles up to end.
func (s *Service) readExtremes(ctx context.Context, t *Trade, end time.Time) (best, worst float64, bar, reason string, err error) {
	info, ok := market.Lookup(t.Symbol)
	if !ok {
		return 0, 0, "", "symbol", nil
	}
	held := end.Sub(t.OpenedAt)
	bar = barFor(held)
	size := time.Duration(market.BarSeconds(bar)) * time.Second
	if held < minBars*size {
		return 0, 0, bar, "short", nil
	}
	select {
	case s.reads <- struct{}{}:
		defer func() { <-s.reads }()
	case <-ctx.Done():
		return 0, 0, bar, "", ctx.Err()
	}
	ctx, cancel := context.WithTimeout(ctx, readTimeout)
	defer cancel()
	bars, err := s.d.Market.CandlesBefore(ctx, info.Symbol, bar, end, min(int(held/size)+2, maxCandleRead))
	if err != nil {
		return 0, 0, bar, "", err
	}
	gap := 2 * size
	if info.QuoteFeed() { // its market sleeps at night and on holidays
		gap = quoteFeedGap
	}
	best, worst, reason = extremes(t, end, bars, bar, gap)
	return best, worst, bar, reason, nil
}

const maxCandleRead = 3000 // market.CandlesBefore's own limit

// measureSoon reads the excursions of up to maxReads closed trades in the background, the ones shown first, and
// reports how many are still to do. One pass per user at a time; after a failed read it rests a while.
func (s *Service) measureSoon(ctx context.Context, userID string, trades []Trade) int {
	var todo []Trade
	for _, t := range trades {
		if t.Excursion.Status == "pending" {
			todo = append(todo, t)
		}
	}
	if len(todo) == 0 {
		return 0
	}
	s.mu.Lock()
	busy := s.measuring[userID]
	rest := time.Now().Before(s.resting[userID])
	if !busy && !rest {
		s.measuring[userID] = true
	}
	s.mu.Unlock()
	if rest {
		return 0 // nothing to wait for now
	}
	if busy {
		return len(todo)
	}
	free := func(failed bool) {
		s.mu.Lock()
		defer s.mu.Unlock()
		delete(s.measuring, userID)
		if delete(s.resting, userID); failed {
			s.resting[userID] = time.Now().Add(restAfter)
		}
	}
	wctx, done, ok := s.d.Tasks.Begin("journal_excursions", ctx)
	if !ok {
		free(false)
		return 0
	}
	s.work.Go(func() {
		failed := map[string]bool{} // symbols: one that can't be read must not hold up the others
		defer done()
		defer func() {
			if v := recover(); v != nil {
				slog.Error("journal: excursion read panicked", "err", v)
				failed["panic"] = true
			}
			free(len(failed) > 0)
		}()
		for i := range todo[:min(len(todo), maxReads)] {
			t := &todo[i]
			if failed[t.Symbol] {
				continue
			}
			best, worst, bar, reason, err := s.readExtremes(wctx, t, *t.ClosedAt)
			if err == nil {
				err = s.storeExcursion(wctx, userID, t, best, worst, bar, reason)
			}
			if wctx.Err() != nil {
				return
			}
			if err != nil {
				slog.Warn("journal: candles for a trade's best and worst price", "symbol", t.Symbol, "err", err)
				if failed[t.Symbol] = true; len(failed) == maxFailed {
					return
				}
			}
		}
	})
	return len(todo)
}

// lookTimeout is how long a trade's page waits for its candles.
const lookTimeout = 8 * time.Second

// measureNow reads t's best and worst moment for its own page: so far, while it is open. On failure it stays as it was.
// ponytail: an open trade's candles are read on every visit; keep them a minute if that page ever polls.
func (s *Service) measureNow(ctx context.Context, userID string, t *Trade) {
	end := time.Now()
	switch {
	case t.Status == "closed" && t.Excursion.Status == "pending":
		end = *t.ClosedAt
	case t.Status != "open":
		return
	}
	lctx, cancel := context.WithTimeout(ctx, lookTimeout)
	defer cancel()
	best, worst, bar, reason, err := s.readExtremes(lctx, t, end)
	switch {
	case err != nil:
		if ctx.Err() == nil {
			slog.Warn("journal: candles for a trade's page", "symbol", t.Symbol, "err", err)
		}
		return
	case reason != "":
		t.Excursion = Excursion{Status: "unknown", Reason: reason, Bar: bar}
	default:
		t.Excursion = t.excursion(best, worst, bar)
	}
	if t.Status == "open" {
		return
	}
	if err := s.storeExcursion(ctx, userID, t, best, worst, bar, reason); err != nil {
		slog.Warn("journal: best and worst price not stored", "err", err)
	}
	if gaveBack(t) {
		t.Flags = append(t.Flags, flagGaveBack)
	}
}

func (s *Service) storeExcursion(ctx context.Context, userID string, t *Trade, best, worst float64, bar, reason string) error {
	var b, w *float64
	if reason == "" {
		b, w = &best, &worst
	}
	ctx, cancel := app.Cleanup(ctx)
	defer cancel()
	_, err := s.d.DB.Exec(ctx, `insert into journal_excursions (user_id, trade_id, closed_at, bar, best, worst, reason)
		values ($1, $2, $3, $4, $5, $6, $7) on conflict (user_id, trade_id) do update set closed_at = excluded.closed_at, bar = excluded.bar,
			best = excluded.best, worst = excluded.worst, reason = excluded.reason, measured_at = now()`, userID, t.ID, *t.ClosedAt, bar, b, w, reason)
	return err
}
