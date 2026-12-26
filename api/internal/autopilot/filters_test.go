package autopilot

import (
	"errors"
	"testing"
	"time"

	"github.com/vincenttanjaya/Foretrade/api/internal/app/apptest"
	"github.com/vincenttanjaya/Foretrade/api/internal/strategy"
	"github.com/vincenttanjaya/Foretrade/api/internal/yahoo/yahootest"
)

func indexSpec() strategy.Spec {
	spx := func(kind string, period int) strategy.Indicator {
		return strategy.Indicator{Kind: kind, Period: period, Symbol: "SPX", Interval: "1d"}
	}
	return spec(func(s *strategy.Spec) {
		s.LongEntry = &strategy.RuleSet{All: []strategy.Condition{{Left: spx("price", 0), Op: ">", Right: spx("sma", 20)}}}
	})
}

// An index filter works live as in a backtest: above its average the rules
// enter, below it they stay out, and while it can't be read nothing is decided
// and the same close is asked again.
func TestStepFollowsAnIndexFilter(t *testing.T) {
	closes := func(step float64) []float64 {
		out := make([]float64, 300)
		for i := range out {
			out[i] = 5000 + step*float64(i)
		}
		return out
	}
	for name, c := range map[string]struct {
		step float64
		want string
	}{"index above its average": {5, "long"}, "index below it": {-5, "flat"}} {
		t.Run(name, func(t *testing.T) {
			e := apptest.New(t, Register, apptest.Options{})
			e.Yahoo.Set(yahootest.Daily("^GSPC", "USD", closes(c.step)...))
			p := deployed(t, e, indexSpec(), 1000, 50)
			mustStep(t, e, p, bar1)
			if p.side() != c.want {
				t.Errorf("holds %s, want %s", p.side(), c.want)
			}
		})
	}

	e := apptest.New(t, Register, apptest.Options{})
	p := deployed(t, e, indexSpec(), 1000, 50)
	mustStep(t, e, p, bar1)
	mustStep(t, e, p, bar1.Add(time.Minute))
	if p.side() != "flat" || p.LastBarT != nil || len(p.Log) != 1 || p.Log[0].Text != noFilters {
		t.Fatalf("with the index down: %s, last bar %v, log %+v", p.side(), p.LastBarT, p.Log)
	}
	e.Yahoo.Set(yahootest.Daily("^GSPC", "USD", closes(5)...))
	mustStep(t, e, p, bar1.Add(2*time.Minute))
	if p.side() != "long" || p.LastBarT == nil {
		t.Errorf("the index is back: %s, last bar %v", p.side(), p.LastBarT)
	}
}

// The drawdown cap still works while the filter's bars can't be read.
func TestDrawdownStopsWithoutTheFilter(t *testing.T) {
	e := apptest.New(t, Register, apptest.Options{})
	closes := make([]float64, 300)
	for i := range closes {
		closes[i] = 5000 + float64(i)
	}
	e.Yahoo.Set(yahootest.Daily("^GSPC", "USD", closes...))
	p := deployed(t, e, indexSpec(), 1000, 10)
	mustStep(t, e, p, bar1)
	if p.side() != "long" {
		t.Fatal("not entered")
	}
	e.Yahoo.SetErr("^GSPC", errors.New("down"))
	e.Binance.SetPrice("SOLUSDT", p.Avg*.6)
	fresh(e)
	mustStep(t, e, p, bar2)
	if p.Status != "stopped" || p.Qty != 0 {
		t.Errorf("40%% down with a 10%% cap: %s, %v held; log %+v", p.Status, p.Qty, p.Log)
	}
}
