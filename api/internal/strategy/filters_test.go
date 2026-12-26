package strategy

import (
	"context"
	"encoding/json"
	"math"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/vincenttanjaya/Foretrade/api/internal/app/apptest"
	"github.com/vincenttanjaya/Foretrade/api/internal/market"
	"github.com/vincenttanjaya/Foretrade/api/internal/yahoo/yahootest"
)

func on(in Indicator, symbol, interval string) Indicator {
	in.Symbol, in.Interval = symbol, interval
	return in
}

// rollup is c in longer bars, the last one still open when c ends inside it.
func rollup(c []market.Candle, sec int64) []market.Candle {
	var out []market.Candle
	for _, b := range c {
		t := b.T / sec * sec
		if n := len(out); n == 0 || out[n-1].T != t {
			out = append(out, market.Candle{T: t, O: b.O, H: b.H, L: b.L, C: b.C, V: b.V})
			continue
		}
		x := &out[len(out)-1]
		x.H, x.L, x.C, x.V = max(x.H, b.H), min(x.L, b.L), b.C, x.V+b.V
	}
	return out
}

// A day counts from the close of its last hour on, and not an hour sooner.
func TestLongerBarCountsOnceClosed(t *testing.T) {
	const day = 86400
	var hours, days []market.Candle
	for d := range int64(3) {
		days = append(days, market.Candle{T: d * day, O: 1, H: 1, L: 1, C: float64(d + 1)})
		for h := range int64(24) {
			hours = append(hours, market.Candle{T: d*day + h*3600, O: 9, H: 9, L: 9, C: 9})
		}
	}
	src := BarSource{"", "1d"}
	ev := newEvaluatorWith(Spec{Symbol: "BTC", Interval: "1h"}, hours, Others{src: days})
	got := ev.foreign(on(price, "", "1d"))
	for i, v := range got {
		want := math.NaN()
		if n := (i + 1) / 24; n > 0 { // hour 23 ends with the day
			want = float64(n)
		}
		if v != want && !(math.IsNaN(v) && math.IsNaN(want)) {
			t.Fatalf("hour %d reads %v, want %v", i, v, want)
		}
	}
	// A source that stopped long ago is unknown, not its last value for ever.
	late := []market.Candle{{T: 3*day + sourceStale - 7200, C: 9}, {T: 3*day + sourceStale - 3600, C: 9}, {T: 3*day + sourceStale, C: 9}}
	ev = newEvaluatorWith(Spec{Symbol: "BTC", Interval: "1h"}, late, Others{src: days})
	if got := ev.foreign(on(price, "", "1d")); got[0] != 3 || got[1] != 3 || !math.IsNaN(got[2]) {
		t.Errorf("a stale source: %v", got)
	}
}

// filtered is a rule with both filters: the market's own daily trend, and an index.
func filtered() Spec {
	return Spec{Symbol: "BTC", Interval: "4h", Bars: 1500, PositionPct: 100, StopLossPct: 6,
		LongEntry:  all(when(ind("ema", 5), "crosses_above", ind("ema", 15)), when(on(price, "", "1d"), ">", on(ind("ema", 10), "", "1d")), when(on(price, "SPX", "1d"), ">", on(ind("sma", 20), "SPX", "1d"))),
		ShortEntry: all(when(ind("ema", 5), "crosses_below", ind("ema", 15)), when(on(price, "", "1d"), "<", on(ind("ema", 10), "", "1d"))),
		LongExit:   all(when(ind("ema", 5), "crosses_below", ind("ema", 15))), ShortExit: all(when(ind("ema", 5), "crosses_above", ind("ema", 15)))}
}

// What the rules decide on a close is the same whether they see the whole
// history or only what there was then, with the day and the index bar of that
// moment still open and wrong: nothing reads ahead, and live is the backtest.
func TestFiltersNeverLookAhead(t *testing.T) {
	s := filtered()
	if err := s.Validate(); err != nil {
		t.Fatal(err)
	}
	c := goldenCandles(5, "4h", 1200)
	index := rollup(goldenCandles(6, "4h", 1200), 86400)
	daily, spx := BarSource{"", "1d"}, BarSource{"SPX", "1d"}
	known := func(at int64, bars []market.Candle) []market.Candle {
		var out []market.Candle
		for _, b := range bars {
			if b.T >= at {
				break
			}
			if b.T+86400 > at { // open: its close is not known, and what it shows now is far off
				b.C, b.H, b.L = b.C*3, b.H*3, b.L/3
			}
			out = append(out, b)
		}
		return out
	}
	whole := Others{daily: rollup(c, 86400), spx: index}
	s.StopLossPct = 0 // rules alone: a stop closes between two decisions
	full, err := BacktestWith(s, c, whole)
	if err != nil || len(full.Trades) < 8 {
		t.Fatalf("%d trades, %v", len(full.Trades), err)
	}
	open := s
	open.LongEntry, open.ShortEntry = all(s.LongEntry.All[0]), all(s.ShortEntry.All[0])
	if free, _ := BacktestWith(open, c, nil); len(free.Trades) <= len(full.Trades) {
		t.Fatalf("the filters keep nothing out: %d trades with, %d without", len(full.Trades), len(free.Trades))
	}
	held := func(at int64) string {
		for _, tr := range full.Trades {
			if tr.EntryT <= at && at < tr.ExitT {
				return tr.Side
			}
		}
		return "flat"
	}
	side := held(c[300].T)
	for i := 300; i < len(c)-1; i++ {
		at := c[i+1].T
		side = DecideWith(s, c[:i+1], Others{daily: known(at, whole[daily]), spx: known(at, index)}, side, i)
		if side != held(at) {
			t.Fatalf("after bar %d live is %s, the backtest %s", i, side, held(at))
		}
	}
}

// Without the bars a filter needs nothing is decided and nothing is backtested.
func TestFilterWithoutItsBars(t *testing.T) {
	s, c := filtered(), goldenCandles(5, "4h", 600)
	for _, side := range []string{"flat", "long", "short"} {
		if got := DecideWith(s, c, nil, side, 100); got != side {
			t.Errorf("%s became %s with nothing known", side, got)
		}
	}
	if _, err := Backtest(s, c); err == nil || !strings.Contains(err.Error(), "no BTC 1d bars could be read") {
		t.Errorf("a backtest without its filter: %v", err)
	}
	few := Others{{"", "1d"}: rollup(c, 86400), {"SPX", "1d"}: rollup(c, 86400)[:5]}
	if _, err := BacktestWith(s, c, few); err == nil || !strings.Contains(err.Error(), "SPX 1d has too few bars") {
		t.Errorf("an index of five days: %v", err)
	}
}

func TestFilterValidation(t *testing.T) {
	spec := func(l, r Indicator, op string) *Spec {
		return &Spec{Symbol: "BTC", Interval: "4h", Bars: 500, PositionPct: 100, LongEntry: all(when(l, op, r))}
	}
	for _, c := range []struct {
		name, msg string
		s         *Spec
	}{
		{"a shorter timeframe", "must not be shorter than the spec's 4h", spec(on(price, "", "1h"), k(1), ">")},
		{"an unknown one", "must be one of 15m, 1h, 4h, 1d", spec(on(price, "", "1w"), k(1), ">")},
		{"an unknown market", "neither an index", spec(on(price, "NOPE", "1d"), k(1), ">")},
		{"an index by the hour", "daily bars only", spec(on(price, "SPX", "4h"), k(1), ">")},
		{"an index's volume", "has no volume", spec(on(Indicator{Kind: "volume"}, "SPX", ""), k(1), ">")},
		{"two markets' prices", "compares the prices of two markets", spec(on(price, "ETH", ""), ind("sma", 20), ">")},
	} {
		if err := c.s.Validate(); err == nil || !strings.Contains(err.Error(), c.msg) {
			t.Errorf("%s: %v", c.name, err)
		}
	}
	ok := spec(on(ind("rsi", 14), "eth", "4h"), on(ind("rsi", 14), "BTC", "4h"), ">") // strength against another market
	if err := ok.Validate(); err != nil {
		t.Fatal(err)
	}
	if l, r := ok.LongEntry.All[0].Left, ok.LongEntry.All[0].Right; l.Symbol != "ETH" || r.Symbol != "" || r.Interval != "" {
		t.Errorf("sources are not in one form: %+v %+v", l, r)
	}
	spx := spec(on(price, "spx", ""), on(ind("sma", 200), "spx", ""), ">")
	if err := spx.Validate(); err != nil || spx.LongEntry.All[0].Left.source() != (BarSource{"SPX", "1d"}) || len(spx.sources()) != 1 {
		t.Errorf("%+v %v", spx.LongEntry, err)
	}
	many := &Spec{Symbol: "BTC", Interval: "4h", Bars: 500, PositionPct: 100, LongEntry: &RuleSet{}}
	for _, sym := range []string{"ETH", "SOL", "BNB", "XRP", "ADA"} {
		many.LongEntry.All = append(many.LongEntry.All, when(on(ind("rsi", 14), sym, ""), ">", k(50)))
	}
	if err := many.Validate(); err == nil || !strings.Contains(err.Error(), "more than 4 other") {
		t.Errorf("five other markets: %v", err)
	}
}

// Specs from before the filters read, save and run as they did: no new field in
// their JSON, no other bars asked for, the same result through both doors
// (TestBacktestGolden pins the numbers themselves).
func TestOldSpecsAreUntouched(t *testing.T) {
	c := goldenCandles(3, "4h", 1500)
	for i, l := range labs {
		before, _ := json.Marshal(l.spec)
		s := l.spec
		if err := s.Validate(); err != nil {
			t.Fatal(err)
		}
		after, _ := json.Marshal(s)
		if strings.Contains(string(after), `"left":{"kind":"price","interval"`) || len(s.sources()) != 0 {
			t.Errorf("built-in %d reads other bars", i)
		}
		if string(before) != string(after) {
			t.Errorf("built-in %d changed when it was validated:\n%s\n%s", i, before, after)
		}
		others, err := LoadOthers(context.Background(), nil, s, c) // no feed to ask: it must not try
		if err != nil || others != nil {
			t.Errorf("built-in %d: %v %v", i, others, err)
		}
		x, err1 := Backtest(s, c)
		y, err2 := BacktestWith(s, c, Others{{"", "1d"}: rollup(c, 86400)})
		if err1 != nil || err2 != nil || !reflect.DeepEqual(x, y) {
			t.Errorf("built-in %d: bars it does not name change it (%v, %v)", i, err1, err2)
		}
		if a, b := DecideFrom(s, c, "flat", 400), DecideWith(s, c, nil, "flat", 400); a != b {
			t.Errorf("built-in %d decides %s and %s", i, a, b)
		}
	}
}

// Through the feeds: the daily bars of the market itself and an index's, and
// a plain error, never an unfiltered result, when the index can't be read.
func TestFilteredBacktestEndpoint(t *testing.T) {
	e := apptest.New(t, Register, apptest.Options{})
	s := filtered()
	s.Symbol, s.Bars = "SOL", 600
	run := func() (int, string, Result) {
		w := e.Do("POST", "/api/strategies/backtest", map[string]any{"spec": s})
		var res Result
		json.Unmarshal(w.Body.Bytes(), &res)
		return w.Code, w.Body.String(), res
	}
	if code, body, _ := run(); code < 400 {
		t.Fatalf("no index, and still a result: %d %.200s", code, body)
	}
	closes := make([]float64, 400)
	for i := range closes {
		closes[i] = 5000 + float64(i) // always above its average
	}
	e.Yahoo.Set(yahootest.Daily("^GSPC", "USD", closes...))
	h := &handler{d: e.Deps}
	closed, others, err := h.bars(context.Background(), s)
	if err != nil {
		t.Fatal(err)
	}
	spx, daily := others[BarSource{"SPX", "1d"}], others[BarSource{"", "1d"}]
	if len(spx) != 400 || spx[0].T%86400 != 0 || len(daily) < 100 || daily[0].T > closed[0].T-10*86400 {
		t.Fatalf("%d index bars, %d daily ones from %s", len(spx), len(daily), time.Unix(daily[0].T, 0).UTC())
	}
	code, body, res := run()
	if code != 200 {
		t.Fatalf("%d %s", code, body)
	}
	want, err := BacktestWith(s, closed, others)
	if err != nil || res.Metrics.Trades != want.Metrics.Trades {
		t.Errorf("%d trades, want %d (%v)", res.Metrics.Trades, want.Metrics.Trades, err)
	}
}
