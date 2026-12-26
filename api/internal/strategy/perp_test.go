package strategy

import (
	"math"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/vincenttanjaya/Foretrade/api/internal/app/apptest"
	"github.com/vincenttanjaya/Foretrade/api/internal/market"
	"github.com/vincenttanjaya/Foretrade/api/internal/paper"
)

// plan holds side after each bar: plan[i] is what bar i's close decides.
type plan []int

func (p plan) next(_, i int) int { return p[min(i, len(p)-1)] }

// bar is one 4h bar as {open, high, low, close}.
func bars(ohlc ...[4]float64) []market.Candle {
	out := make([]market.Candle, len(ohlc))
	for i, x := range ohlc {
		out[i] = market.Candle{T: int64(i) * 4 * 3600, O: x[0], H: x[1], L: x[2], C: x[3], V: 1}
	}
	return out
}

func close6(a, b float64) bool { return math.Abs(a-b) < 1e-6 }

// One tier at 3% maintenance, no fee: a 10× long from 100 has 10 behind it and
// is liquidated where 10 − (100 − p) = 0.03p, at 90/0.97 = 92.7835; a short at 110/1.03 = 106.7961.
func freeTerms() paper.PerpMargin {
	return paper.PerpMargin{Venue: "Test", MaxLeverage: 20, Tiers: []paper.PerpTier{{UpTo: 1e18, MaxLeverage: 20, MaintenanceRate: .03}}}
}

func TestPerpLiquidation(t *testing.T) {
	flat := [4]float64{100, 101, 99, 100}
	const long, short = 90 / .97, 110 / 1.03
	for _, c := range []struct {
		name   string
		side   int
		spec   Spec
		change func(*perp)
		bar    [4]float64 // the third: the position is opened at the second's open, 100
		reason string
		exit   float64
		equity float64
	}{
		{"the low reaches it", 1, Spec{}, nil, [4]float64{100, 101, 92, 100}, "liquidation", long, 100 - 10*(100-long)},
		{"the low stops short of it", 1, Spec{}, nil, [4]float64{100, 101, 93, 100}, "end", 100, 100},
		{"a gap beyond it fills at the open", 1, Spec{}, nil, [4]float64{91, 93, 90.5, 92}, "liquidation", 91, 10},
		{"a gap past the whole margin costs no more than the margin", 1, Spec{}, nil, [4]float64{80, 82, 79, 81}, "liquidation", 80, 0},
		{"a short, by the high", -1, Spec{}, nil, [4]float64{100, 107, 99, 100}, "liquidation", short, 100 - 10*(short-100)},
		{"a short that gaps", -1, Spec{}, nil, [4]float64{120, 121, 119, 120}, "liquidation", 120, 0},
		{"a nearer stop saves it", 1, Spec{StopLossPct: 5}, nil, [4]float64{100, 101, 90, 100}, "stop_loss", 95, 50},
		{"a farther stop does not", 1, Spec{StopLossPct: 8}, nil, [4]float64{100, 101, 90, 100}, "liquidation", long, 100 - 10*(100-long)},
		{"a gap over the stop and it is a liquidation", 1, Spec{StopLossPct: 5}, nil, [4]float64{91, 93, 90, 92}, "liquidation", 91, 10},
		{"a gap over the stop alone is a stop", 1, Spec{StopLossPct: 5}, nil, [4]float64{94, 95, 90, 92}, "stop_loss", 94, 40},
		{"before a target of the same bar", 1, Spec{TakeProfitPct: 5}, nil, [4]float64{100, 106, 92, 100}, "liquidation", long, 100 - 10*(100-long)},
		{"isolated: the rest of the account is safe", 1, Spec{}, func(p *perp) { p.share = .5 }, [4]float64{80, 82, 79, 81}, "liquidation", 80, 50},
		{"cross: the whole account stands behind it", 1, Spec{}, func(p *perp) { p.share, p.cross = .5, true }, [4]float64{85, 86, 83, 84}, "end", 84, 20},
		{"cross: until it does not", 1, Spec{}, func(p *perp) { p.share, p.cross = .5, true }, [4]float64{85, 86, 82, 84}, "liquidation", 80 / .97, 100 - 5*(100-80/.97)},
		{"the venue's charge on it", 1, Spec{}, func(p *perp) { p.terms.LiquidationRate = .01 }, [4]float64{100, 101, 92, 100}, "liquidation", long, 100 - 10*(100-long) - 10*long*.01},
	} {
		p := &perp{terms: freeTerms(), leverage: 10, share: 1, usd: 100}
		if c.change != nil {
			c.change(p)
		}
		r := simulate(c.spec, bars(flat, flat, c.bar), plan{c.side, c.side, c.side}, 0, p)
		if len(r.trades) != 1 || r.trades[0].Reason != c.reason || !close6(r.trades[0].Exit, c.exit) || !close6(r.equity[2], c.equity) {
			t.Errorf("%s: got %+v, equity %v; want %s at %v, equity %v", c.name, r.trades, r.equity, c.reason, c.exit, c.equity)
			continue
		}
		if want := map[bool]int{true: 1}[c.reason == "liquidation"]; r.liquidations != want {
			t.Errorf("%s: %d liquidations", c.name, r.liquidations)
		}
		if got := *r.trades[0].EquityPct; got != round2(c.equity-100) {
			t.Errorf("%s: the trade moved the account %v%%, equity ended at %v", c.name, got, c.equity)
		}
	}
}

func TestPerpLowsInsideBars(t *testing.T) {
	// Down 5% inside a bar that closes flat: 10× was half the account down, and no close shows it.
	r := simulate(Spec{}, bars([4]float64{100, 100, 100, 100}, [4]float64{100, 100, 95, 100}, [4]float64{100, 100, 100, 100}),
		plan{1, 1, 1}, 0, &perp{terms: freeTerms(), leverage: 10, share: 1, usd: 100})
	if !close6(r.worstPct, 50) || !close6(r.outcomes[0].low, -.5) || !close6(r.outcomes[0].ret, 0) || r.outcomes[0].bars != 2 {
		t.Fatalf("worst %v, outcomes %+v", r.worstPct, r.outcomes)
	}
}

func TestPerpFunding(t *testing.T) {
	flat := [4]float64{100, 100, 100, 100}
	c := bars(flat, flat, flat, flat)
	hourly := func(x float64) []float64 { return BarFunding(c, 4*3600, func(int64) float64 { return x }) }
	run := func(side int, rate float64) simulation {
		return simulate(Spec{}, c, plan{side, side, 0, 0}, 0, &perp{terms: freeTerms(), leverage: 10, share: 1, usd: 100, funding: hourly(rate)})
	}
	// Held from the second bar's open to the fourth's: 8 hours at 0.01% of 1,000.
	if r := run(1, .0001); !close6(r.funding, -.8) || !close6(r.equity[3], 99.2) || r.trades[0].Reason != "signal" {
		t.Errorf("a long pays: %+v", r)
	}
	if r := run(-1, .0001); !close6(r.funding, .8) || !close6(r.equity[3], 100.8) {
		t.Errorf("a short receives: %+v", r)
	}
	if r := run(-1, -.0001); !close6(r.funding, -.8) {
		t.Errorf("a short pays a negative rate: %+v", r)
	}
	// 2% an hour eats 80 of the 100 in one bar: the price never moved, and it is
	// liquidated all the same. So is the 20 it goes back in with.
	if r := run(1, .02); r.liquidations != 2 || !close6(r.equity[1], 20) || !close6(r.funding, -96) {
		t.Errorf("funding eats the margin: %+v", r)
	}
	// What the rest of a bar would have paid is not received by a position the bar ended.
	short := bars(flat, flat, [4]float64{100, 107, 100, 100})
	r := simulate(Spec{}, short, plan{-1, -1, -1}, 0, &perp{terms: freeTerms(), leverage: 10, share: 1, usd: 100, funding: hourly(.0001)[:3]})
	if r.liquidations != 1 || !close6(r.funding, .4) {
		t.Errorf("a liquidated short: %+v", r)
	}

	// A bar's hours are charged on the way from its open to its close, and a gap's hours too.
	gap := []market.Candle{{T: 0, O: 100, C: 104}, {T: 6 * 3600, O: 104, C: 104}}
	got := BarFunding(gap, 4*3600, func(int64) float64 { return .01 })
	if want := .01 * (101 + 102 + 103 + 104 + 104 + 104); !close6(got[0], want) || !close6(got[1], .01*4*104) {
		t.Errorf("bar funding %v, want %v", got, want)
	}
}

func TestPerpOpen(t *testing.T) {
	terms := freeTerms()
	terms.FeeRate = .0005
	p := &perp{terms: terms, leverage: 20, share: 1, slip: .0005, usd: 100}
	// All of a 10,000 account at 20×: v/20 + v·0.001 = 10,000, so v = 10,000/0.051.
	units, margin := p.open(100, 50)
	if v := units * 50; math.Abs(v-10_000/.051/100) > 1e-3 || math.Abs(margin-v/20) > 1e-9 {
		t.Errorf("%v units on %v", units, margin)
	}
	p.share = .5 // room for the costs: exactly what was asked
	if units, margin = p.open(100, 50); !close6(units*50, 1000) || !close6(margin, 50) {
		t.Errorf("half: %v units on %v", units, margin)
	}
	if units, _ = p.open(.001, 50); units != 0 { // $0.10: $1 of position
		t.Errorf("an order under the smallest: %v", units)
	}
	// Two tiers: 20× on the first 10,000, 5× after it, and nothing past 50,000.
	terms.FeeRate = 0
	terms.Tiers = []paper.PerpTier{{UpTo: 10_000, MaxLeverage: 20, MaintenanceRate: .03}, {UpTo: 50_000, MaxLeverage: 5, MaintenanceRate: .1}}
	p = &perp{terms: terms, leverage: 20, share: 1, usd: 25}
	if units, margin = p.open(100, 1); !close6(units*25, 10_000+2_000*5) || !close6(margin, 100) {
		t.Errorf("tiers: %v units on %v", units, margin)
	}
	p.usd = 1000
	if units, _ = p.open(100, 1); !close6(units*1000, 50_000) {
		t.Errorf("the last tier's limit: %v", units)
	}
}

// Borrowing nothing, with the plain engine's costs and no funding, is the plain
// engine: the two modes differ in the rules only.
func TestPerpAtOneIsThePlainEngine(t *testing.T) {
	for i, l := range labs {
		s := l.spec
		s.PositionPct = 50
		c := goldenCandles(uint64(i+1), s.Interval, s.Bars)
		plain, err := Backtest(s, c)
		if err != nil {
			t.Fatal(err)
		}
		zero := 0.0
		o := PerpOptions{Leverage: 1, FeePct: &s.FeePct, FundingPct: &zero}
		got, err := PerpBacktest(s, c, o, freeTerms(), true, Rates{})
		if err != nil {
			t.Fatal(err)
		}
		for k := range plain.Equity {
			if math.Abs(plain.Equity[k].V-got.Equity[k].V) > .011 {
				t.Fatalf("%s: equity %v at point %d, the plain engine has %v", s.Name, got.Equity[k], k, plain.Equity[k])
			}
		}
		if got.Metrics.Trades != plain.Metrics.Trades || got.Metrics.TotalReturnPct != plain.Metrics.TotalReturnPct || got.Metrics.Sharpe != plain.Metrics.Sharpe ||
			*got.Metrics.FeesPct != *plain.Metrics.FeesPct || got.Metrics.BuyHoldReturnPct != plain.Metrics.BuyHoldReturnPct {
			t.Errorf("%s:\n got %+v\nwant %+v", s.Name, got.Metrics, plain.Metrics)
		}
	}
}

func TestPerpLevels(t *testing.T) {
	for i, l := range labs {
		s := l.spec
		c := goldenCandles(uint64(i+1), s.Interval, s.Bars)
		terms := freeTerms()
		terms.FeeRate, terms.BaseFunding, terms.MaxLeverage = .00032, .00001, 12
		terms.Tiers[0].MaxLeverage = 12
		res, err := PerpBacktest(s, c, PerpOptions{Leverage: 7}, terms, true, Rates{})
		if err != nil {
			t.Fatal(err)
		}
		rep := res.Perp
		var at []int
		for _, row := range rep.Levels {
			at = append(at, row.Leverage)
			if row.Allowed != (row.Leverage <= 12) {
				t.Errorf("%s: %d× allowed = %v", s.Name, row.Leverage, row.Allowed)
			}
			if !row.Allowed {
				continue
			}
			one, err := PerpBacktest(s, c, PerpOptions{Leverage: row.Leverage}, terms, true, Rates{})
			if err != nil || one.Metrics.TotalReturnPct != row.TotalReturnPct || one.Perp.Liquidations != row.Liquidations || one.Perp.WorstDrawdownPct != row.WorstDrawdownPct ||
				one.Perp.FundingPct != row.FundingPct || one.Perp.FeesPct != row.FeesPct {
				t.Errorf("%s: the %d× row %+v is not that run: %+v %+v %v", s.Name, row.Leverage, row, one.Metrics, one.Perp, err)
			}
			if row.TotalReturnPct < -100 || row.WorstDrawdownPct > 100 || row.HoldReturnPct < -100 {
				t.Errorf("%s: more than everything was lost: %+v", s.Name, row)
			}
		}
		if !slices.Equal(at, []int{1, 3, 5, 7, 10, 20}) {
			t.Errorf("%s: levels %v", s.Name, at)
		}
		if res.Metrics.MaxDrawdownPct > rep.WorstDrawdownPct+.01 {
			t.Errorf("%s: worst drawdown %v is under the closes' %v", s.Name, rep.WorstDrawdownPct, res.Metrics.MaxDrawdownPct)
		}
	}
	// Above the cap is lowered to it, and said. So is a stop that lies beyond the liquidation: 1 − 0.95/0.97 = 2.06%.
	c := goldenCandles(1, labs[0].spec.Interval, labs[0].spec.Bars)
	stopped := labs[0].spec
	stopped.StopLossPct = 4
	res, err := PerpBacktest(stopped, c, PerpOptions{Leverage: 20, MarginPct: 50}, freeTerms(), true, Rates{})
	if err != nil || res.Perp.LiquidationMovePct != 2.06 || !slices.Contains(res.Perp.Read, "A move of about 2.1% against a new position liquidates it, so the 4% stop never gets its turn.") {
		t.Fatalf("a stop beyond the liquidation: %+v %v", res.Perp, err)
	}
	res, err = PerpBacktest(labs[0].spec, c, PerpOptions{Leverage: 50}, freeTerms(), true, Rates{})
	if err != nil || res.Perp.Leverage != 20 || !strings.Contains(res.Perp.Notes[0], "at most 20×") {
		t.Fatalf("over the cap: %+v %v", res.Perp, err)
	}
}

// Every trade's effect on the account compounds to the run's result, whatever
// the leverage: the luck check resamples them on that.
func TestOutcomesCompound(t *testing.T) {
	for i, l := range labs {
		s := l.spec
		c := goldenCandles(uint64(i+1), s.Interval, s.Bars)
		ev := newEvaluator(c)
		sig := ev.signals(s)
		start, err := ev.start(s, 0)
		if err != nil {
			t.Fatal(err)
		}
		funding := BarFunding(c, market.BarSeconds(s.Interval), func(h int64) float64 { return .00002 * math.Sin(float64(h)) })
		for _, p := range []*perp{nil, {terms: freeTerms(), leverage: 5, share: .4, usd: 100, slip: .0002, funding: funding}} {
			r := simulate(s, c, sig, start, p)
			got, held := 100.0, 0
			for _, o := range r.outcomes {
				got *= 1 + o.ret
				held += o.bars
				if o.low > o.ret+1e-12 || o.low < -1-1e-12 {
					t.Fatalf("%s: outcome %+v", s.Name, o)
				}
			}
			if end := r.equity[len(r.equity)-1]; math.Abs(got-end) > 1e-6 || held != r.held || len(r.outcomes) != len(r.trades) {
				t.Errorf("%s: trades compound to %v over %d bars, the run ended at %v over %d", s.Name, got, held, end, r.held)
			}
		}
	}
}

func TestRatesOver(t *testing.T) {
	terms := freeTerms()
	terms.BaseFunding, terms.FundingCap = .00001, .001
	const day = 24 * 3600
	settled := func(hours int, x float64) (out []market.FundingRate) {
		for h := range hours {
			out = append(out, market.FundingRate{Hour: time.Unix(int64(10*day-h*3600), 0), Rate: x})
		}
		return out
	}
	ask := .08 // per 8 hours
	for _, c := range []struct {
		name  string
		rates Rates
		ask   *float64
		want  FundingBasis
		first float64 // the rate at hour 1
	}{
		{"none known", Rates{}, nil, FundingBasis{Sources: []string{}, AssumedRatePct: .008, AssumedFrom: "base"}, .00001},
		{"none known, one asked for", Rates{}, &ask, FundingBasis{Sources: []string{}, AssumedRatePct: .08, AssumedFrom: "yours"}, .0001},
		{"too few for an average", NewRates("PopDEX", settled(24, .0002)), nil, FundingBasis{SettledPct: 10, Sources: []string{"PopDEX"}, AssumedRatePct: .008, AssumedFrom: "base"}, .00001},
		{"their average", NewRates("PopDEX", settled(192, .0002)), nil, FundingBasis{SettledPct: 80, Sources: []string{"PopDEX"}, AssumedRatePct: .16, AssumedFrom: "average"}, .0002},
		{"clamped to the cap", NewRates("PopDEX", settled(240, .5)), nil, FundingBasis{SettledPct: 100, Sources: []string{"PopDEX"}, AssumedRatePct: .8, AssumedFrom: "average"}, .001},
	} {
		rate, b := c.rates.over(0, 10*day, terms, c.ask)
		if !close6(b.AssumedRatePct, c.want.AssumedRatePct) || b.SettledPct != c.want.SettledPct || !slices.Equal(b.Sources, c.want.Sources) || b.AssumedFrom != c.want.AssumedFrom {
			t.Errorf("%s: %+v, want %+v", c.name, b, c.want)
		}
		if got := rate(3600); !close6(got, c.first) {
			t.Errorf("%s: the first hour's rate is %v", c.name, got)
		}
	}
}

func TestPerpBacktestEndpoint(t *testing.T) {
	e := apptest.New(t, Register, apptest.Options{})
	s := labs[0].spec
	s.Symbol, s.Interval, s.Bars = "NVDA", "4h", 1000
	ask := func(spec Spec, perp map[string]any) map[string]any { return map[string]any{"spec": spec, "perp": perp} }
	feed := s
	feed.Symbol = market.QuoteFeeds[0].Symbol
	for _, c := range []struct {
		body any
		msg  string
	}{
		{ask(s, map[string]any{}), "leverage must be"},
		{ask(s, map[string]any{"leverage": 0}), "leverage must be"},
		{ask(s, map[string]any{"leverage": 2.5}), ""},
		{ask(s, map[string]any{"leverage": 5, "marginPct": 101}), "marginPct"},
		{ask(s, map[string]any{"leverage": 5, "marginPct": .5}), "marginPct"},
		{ask(s, map[string]any{"leverage": 5, "mode": "hedge"}), "mode"},
		{ask(s, map[string]any{"leverage": 5, "feePct": -1}), "feePct"},
		{ask(s, map[string]any{"leverage": 5, "slippageBps": 500}), "slippageBps"},
		{ask(s, map[string]any{"leverage": 5, "fundingPct": 3}), "fundingPct"},
		{ask(s, map[string]any{"leverage": 5, "accountUsd": 1}), "accountUsd"},
		{ask(feed, map[string]any{"leverage": 5}), "no perpetual here"},
	} {
		for _, path := range []string{"/api/strategies/backtest", "/api/strategies/optimize"} {
			if w := e.Do("POST", path, c.body); w.Code != 400 || !strings.Contains(w.Body.String(), c.msg) {
				t.Errorf("%s %v: %d %s", path, c.body, w.Code, w.Body)
			}
		}
	}

	w := e.Do("POST", "/api/strategies/backtest", ask(s, map[string]any{"leverage": 10}))
	res := apptest.JSON[Result](t, w)
	if w.Code != 200 || res.Perp == nil || res.Metrics.Trades == 0 {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	p := res.Perp
	if p.Venue != "PopDEX" || !p.TermsListed || p.Mode != "isolated" || p.MarginPct != s.PositionPct || p.AccountUSD != 10_000 || !close6(p.FeePct, .032) || p.SlippageBps != 2 ||
		len(p.Levels) != 5 || len(p.Read) == 0 || len(p.Notes) < 4 || p.Funding.SettledPct == 0 {
		t.Fatalf("report: %+v", p)
	}
	if strings.Contains(e.Do("POST", "/api/strategies/backtest", map[string]any{"spec": s}).Body.String(), `"perp"`) {
		t.Error("a plain backtest grew a perp block")
	}
	w = e.Do("POST", "/api/strategies/optimize", ask(s, map[string]any{"leverage": 10}))
	type opt struct{ Current OptimizeCell }
	if cur := apptest.JSON[opt](t, w).Current; w.Code != 200 || cur.TotalReturnPct != res.Metrics.TotalReturnPct || cur.MaxDrawdownPct != p.WorstDrawdownPct || cur.Liquidations != p.Liquidations {
		t.Errorf("optimize under the same rules: %d %+v, the backtest had %+v %+v", w.Code, cur, res.Metrics, p)
	}
}

func TestPerpFundingRead(t *testing.T) {
	e := apptest.New(t, Register, apptest.Options{})
	s := labs[0].spec
	s.Symbol, s.Interval, s.Bars = "NVDA", "4h", 1000
	body := map[string]any{"spec": s, "perp": map[string]any{"leverage": 3}}
	basis := func(symbol string) FundingBasis {
		t.Helper()
		s.Symbol = symbol
		body["spec"] = s
		w := e.Do("POST", "/api/strategies/backtest", body)
		if w.Code != 200 {
			t.Fatalf("%d %s", w.Code, w.Body)
		}
		return apptest.JSON[Result](t, w).Perp.Funding
	}
	e.Binance.Down("funding", true)
	if b := basis("NVDA"); b.SettledPct != 0 || b.AssumedFrom != "base" {
		t.Fatalf("no funding to read: %+v", b)
	}
	e.Binance.Down("funding", false)
	if b := basis("TSLA"); b.SettledPct == 0 || b.SettledPct > 100 {
		t.Fatalf("funding: %+v", b)
	}
	n := e.Binance.Requests("popdex:funding-rate") + e.Binance.Requests("funding:xyz:TSLA")
	basis("TSLA")
	if again := e.Binance.Requests("popdex:funding-rate") + e.Binance.Requests("funding:xyz:TSLA"); again != n {
		t.Errorf("the same window was read again: %d requests, then %d", n, again)
	}
}
