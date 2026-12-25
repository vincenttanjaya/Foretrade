package paper

import (
	"context"
	"fmt"
	"log/slog"
	"math"
	"slices"
	"time"

	"github.com/vincenttanjaya/Foretrade/api/internal/market"
)

// Round is one position from flat to flat: what a person calls a trade.
type Round struct {
	Symbol   string     `json:"symbol"`
	Side     string     `json:"side"`   // long | short
	Source   string     `json:"source"` // of the trade that opened it
	TradeIDs []string   `json:"tradeIds"`
	OpenedAt time.Time  `json:"openedAt"`
	ClosedAt *time.Time `json:"closedAt"` // nil while it is open
	Pnl      float64    `json:"pnl"`      // realized, net of every fee; funding is not in it
}

// Rounds splits trades (oldest first) into round trips, in the order they
// opened. A fill that flips a position ends one and starts the next; its whole
// fee stays with the one it ends.
func Rounds(trades []Trade) []Round {
	out := []Round{}
	open, held := map[string]int{}, map[string]float64{} // the open round's index in out, and its quantity
	for _, t := range trades {
		q := signedQty(t)
		start := func() {
			r := Round{Symbol: t.Symbol, Side: "long", Source: t.Source, OpenedAt: t.CreatedAt}
			if q < 0 {
				r.Side = "short"
			}
			open[t.Symbol] = len(out)
			out = append(out, r)
		}
		i, ok := open[t.Symbol]
		if !ok {
			start()
			i = open[t.Symbol]
		}
		before := held[t.Symbol]
		after := before + q
		if flat(after, t.Qty) {
			after = 0
		}
		held[t.Symbol] = after
		out[i].TradeIDs = append(out[i].TradeIDs, t.ID)
		out[i].Pnl += t.RealizedPnl
		if after == 0 || before*after < 0 {
			at := t.CreatedAt
			out[i].ClosedAt = &at
			delete(open, t.Symbol)
		}
		if before*after < 0 {
			start()
			out[len(out)-1].TradeIDs = []string{t.ID}
		}
	}
	return out
}

// baselineStep is the candle EquityAt values holdings at.
const baselineStep = 15 * time.Minute

// EquityAt is the account's equity at past times, at most ten days back,
// rebuilt as the equity curve is: what was booked by then, with the holdings at
// the close of the 15-minute candle that ended last. market.ErrUpstream when a
// holding of that time has no candle that old.
func (e *Engine) EquityAt(ctx context.Context, userID string, times ...time.Time) ([]float64, error) {
	p, trades, stakes, err := e.history(ctx, userID)
	if err != nil {
		return nil, err
	}
	candles := map[string][]Point{}
	oldest := slices.MinFunc(times, time.Time.Compare)
	bars := min(int(time.Since(oldest)/baselineStep)+3, 1000)
	out := make([]float64, len(times))
	for i, at := range times {
		for sym, q := range holdings(trades, at.Add(time.Second)) { // replay counts what was booked in at's own second
			if q == 0 {
				continue
			}
			if candles[sym] == nil {
				cs, err := e.market.Candles(ctx, sym, "15m", bars)
				if err != nil {
					return nil, err
				}
				for _, k := range cs {
					if len(candles[sym]) == 0 {
						candles[sym] = append(candles[sym], Point{k.T, k.O})
					}
					candles[sym] = append(candles[sym], Point{k.T + int64(baselineStep/time.Second), k.C})
				}
			}
			if points := candles[sym]; len(points) == 0 || points[0].T > at.Unix() {
				return nil, fmt.Errorf("%w: no candle of %s at %s", market.ErrUpstream, sym, at.UTC().Format(time.RFC3339))
			}
		}
		out[i] = replay(p.StartingBalance, trades, stakes, []int64{at.Unix()}, func(sym string, t int64) float64 {
			return closeAt(candles[sym], t)
		})[0].V
	}
	return out, nil
}

// DailyCorrelations is ρ of symbol's daily returns with each of others over
// the review's window. A pair with under 20 shared days, or a symbol whose
// candles can't be read, is left out: unknown, not zero.
func (e *Engine) DailyCorrelations(ctx context.Context, symbol string, others []string) map[string]float64 {
	out := map[string]float64{}
	if len(others) == 0 {
		return out
	}
	r, _, err := e.dailyReturns(ctx, append([]string{symbol}, others...))
	if err != nil {
		slog.Warn("daily correlations", "symbol", symbol, "err", err)
		return out
	}
	for _, o := range others {
		if rho, ok := market.Correlation(r.bySymbol[symbol], r.bySymbol[o], reviewMinDays); ok && !math.IsNaN(rho) {
			out[o] = rho
		}
	}
	return out
}
