package autopilot

import (
	"testing"
	"time"

	"github.com/vincenttanjaya/Foretrade/api/internal/app/apptest"
	"github.com/vincenttanjaya/Foretrade/api/internal/market/markettest"
	"github.com/vincenttanjaya/Foretrade/api/internal/strategy"
)

// Stepped through the same bars, an autopilot holds what the backtest holds,
// whether it was up for every close or was down for several of them: a cross
// on a bar it slept through still opens, closes or flips the position.
func TestStepMatchesTheBacktest(t *testing.T) {
	sma := func(n int) strategy.Indicator { return strategy.Indicator{Kind: "sma", Period: n} }
	when := func(op string) *strategy.RuleSet {
		return &strategy.RuleSet{All: []strategy.Condition{{Left: sma(5), Op: op, Right: sma(20)}}}
	}
	s := spec(func(s *strategy.Spec) {
		s.LongEntry, s.LongExit = when("crosses_above"), when("crosses_below")
		s.ShortEntry = when("crosses_below")
	})

	for name, every := range map[string]int{"every close": 1, "one check in seven bars": 7} {
		t.Run(name, func(t *testing.T) {
			e := apptest.New(t, Register, apptest.Options{})
			candles, err := e.Market.Candles(ctx, s.Symbol, s.Interval, s.Bars)
			if err != nil {
				t.Fatal(err)
			}
			res, err := strategy.Backtest(s, candles)
			if err != nil || len(res.Trades) < 6 {
				t.Fatalf("backtest: %d trades, %v", len(res.Trades), err)
			}
			// held is the backtest's side once it has acted on the close at now, its next bar's open.
			held := func(now int64) string {
				for _, tr := range res.Trades {
					if tr.EntryT <= now && now < tr.ExitT {
						return tr.Side
					}
				}
				return "flat"
			}
			p := deployed(t, e, s, 1000, 50)
			from := max(25, len(candles)-150)
			for i := from; i < len(candles)-1; i += every {
				now := candles[i].T
				if i == from {
					// Deployed flat; from the first change on, both hold the same.
					prev := candles[i-1].T
					p.LastBarT = &prev
					if side := held(now); side != "flat" {
						if _, _, err := p.trade(ctx, e.Deps, side, markettest.Price("SOLUSDT"), time.Unix(now, 0)); err != nil {
							t.Fatal(err)
						}
					}
				}
				mustStep(t, e, p, time.Unix(now, 0))
				if p.side() != held(now) {
					t.Fatalf("after the close at %s the autopilot is %s, the backtest %s", time.Unix(now, 0).UTC(), p.side(), held(now))
				}
			}
		})
	}
}
