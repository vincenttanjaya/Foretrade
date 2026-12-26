package strategy

import (
	"context"
	"log/slog"
	"time"

	"github.com/vincenttanjaya/Foretrade/api/internal/market"
)

// Signal is where a strategy's rules stand on the last closed bar: the
// position its backtest would hold now (contract StrategySignal).
type Signal struct {
	Side  string     `json:"side"`  // long | short | flat
	Since *time.Time `json:"since"` // when the bar that gave it closed (a stop: the bar it hit); nil when flat for the whole history
	AsOf  time.Time  `json:"asOf"`  // the last closed bar's close
}

// signalOf reads the signal off a backtest over closed: the position still
// open at its end, moved on by what the last bar's close decides, which no
// bar has filled yet. Nil when the history is too short to say.
func signalOf(s Spec, closed []market.Candle, o Others) *Signal {
	res, err := BacktestWith(s, closed, o)
	if err != nil {
		return nil
	}
	return signalFrom(res, s, closed, o)
}

// signalFrom is signalOf for the backtest already run over closed.
func signalFrom(res Result, s Spec, closed []market.Candle, o Others) *Signal {
	at := func(t int64) *time.Time { u := time.Unix(t, 0).UTC(); return &u }
	sig := &Signal{Side: "flat", AsOf: *at(closed[len(closed)-1].T + market.BarSeconds(s.Interval))}
	if n := len(res.Trades); n > 0 {
		t := res.Trades[n-1]
		sig.Since = at(t.ExitT)
		if t.Reason == "end" { // still open; a fill's bar opens when the signal's bar closed
			sig.Side, sig.Since = t.Side, at(t.EntryT)
		}
	}
	if next := DecideWith(s, closed, o, sig.Side, len(closed)-1); next != sig.Side {
		sig.Side, sig.Since = next, &sig.AsOf
	}
	return sig
}

// signal is s's signal on the market's newest closed bar, nil when the
// candles cannot be had in time: the page is still worth showing.
func (h *handler) signal(ctx context.Context, s Spec) *Signal {
	ctx, cancel := context.WithTimeout(ctx, forwardBudget)
	defer cancel()
	closed, others, err := h.bars(ctx, s)
	if err != nil {
		slog.Warn("strategy signal", "symbol", s.Symbol, "interval", s.Interval, "err", err)
		return nil
	}
	return signalOf(s, closed, others)
}
