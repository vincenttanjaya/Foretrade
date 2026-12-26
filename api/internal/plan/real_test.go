package plan

import (
	"math"
	"strings"
	"testing"
	"time"
)

func TestCheckReal(t *testing.T) {
	now := time.Date(2026, 12, 23, 15, 0, 0, 0, time.UTC)
	ago := func(d time.Duration) *time.Time { return new(now.Add(-d)) }
	long := func(symbol string, stop *float64) RealPosition {
		p := RealPosition{Position: Position{Symbol: symbol, Qty: 10, Entry: 100, Mark: 110, Leverage: 5, Liquidation: p(80)}, Stops: "none", NoEarnings: true, LastIn: ago(time.Hour)}
		if stop != nil {
			p.Stops, p.Stop, p.StopCovers = "set", stop, 100
		}
		return p
	}
	with := func(x RealPosition, f func(*RealPosition)) RealPosition { f(&x); return x }
	hidden := with(long("SOL", nil), func(x *RealPosition) { x.Stops = "unknown" })
	noPrice := with(long("SOL", p(95)), func(x *RealPosition) { x.Mark = 0 })
	trade := func(closed time.Duration, pnl *float64) RealTrade {
		return RealTrade{Symbol: "BTC", Entries: []time.Time{*ago(closed + time.Hour)}, ClosedAt: ago(closed), Pnl: pnl}
	}
	opened := func(d time.Duration) RealTrade {
		return RealTrade{Symbol: "SOL", Entries: []time.Time{*ago(d)}, Open: true}
	}
	report := func(in time.Duration) *Earnings { return &Earnings{At: now.Add(in)} }

	for _, c := range []struct {
		name  string
		rule  Rule
		st    RealState
		level string
		says  string
	}{
		{"a day past its limit", Rule{Key: DayLoss, Value: 2}, RealState{Equity: p(9_700), Day: RealPnl{Change: p(-300)}}, Broken, "Down $300 today, past your limit of 2% ($200)."},
		{"about", Rule{Key: DayLoss, Value: 100, Unit: "usd"}, RealState{Day: RealPnl{Change: p(-300), Estimated: true, Missing: "Without funding."}}, Broken, "Down about $300 today, past your limit of $100. Without funding."},
		{"won back", Rule{Key: DayLoss, Value: 2}, RealState{Equity: p(10_100), Day: RealPnl{Change: p(100), Reached: &Reached{Loss: 300, Limit: 200, Estimated: true}}}, Broken, "You were down about $300 earlier today, past your limit of $200. A limit stays reached until tomorrow."},
		{"won back, the result not known now", Rule{Key: WeekLoss, Value: 2}, RealState{Week: RealPnl{Missing: "Why.", Reached: &Reached{Loss: 300, Limit: 200}}}, Broken, "You were down $300 earlier this week, past your limit of $200. A limit stays reached until Monday."},
		{"a limit since raised past the loss", Rule{Key: WeekLoss, Value: 400, Unit: "usd"}, RealState{Week: RealPnl{Change: p(100), Reached: &Reached{Loss: 300, Limit: 200}}}, Kept, "Up $100 this week, limit $400."},
		{"past it again, further", Rule{Key: DayLoss, Value: 100, Unit: "usd"}, RealState{Day: RealPnl{Change: p(-300), Reached: &Reached{Loss: 200, Limit: 100}}}, Broken, "Down $300 today, past your limit of $100."},
		{"within it", Rule{Key: WeekLoss, Value: 5}, RealState{Equity: p(9_700), Week: RealPnl{Change: p(-300)}}, Kept, "Down $300 this week, limit 5% ($500)."},
		{"a percentage of nobody knows what", Rule{Key: DayLoss, Value: 2}, RealState{Day: RealPnl{Change: p(-300)}}, Unknown, "State its balance"},
		{"a day nobody can work out", Rule{Key: DayLoss, Value: 2}, RealState{Equity: p(9_700), Day: RealPnl{Missing: "Why."}}, Unknown, "The result today isn't known. Why."},

		{"no stop", Rule{Key: StopRequired}, RealState{Positions: []RealPosition{long("SOL", nil), long("ETH", p(95))}}, Broken, "No stop on SOL."},
		{"a stop that isn't visible", Rule{Key: StopRequired}, RealState{Positions: []RealPosition{hidden}}, Unknown, "isn't visible here"},
		{"one bare, one unknown", Rule{Key: StopRequired}, RealState{Positions: []RealPosition{long("ETH", nil), hidden}}, Broken, "No stop on ETH. If SOL has a stop isn't visible here."},
		{"a stop past the liquidation", Rule{Key: StopRequired}, RealState{Positions: []RealPosition{long("SOL", p(70))}}, Broken, "beyond its liquidation"},
		{"half a stop", Rule{Key: StopRequired}, RealState{Positions: []RealPosition{with(long("SOL", p(95)), func(x *RealPosition) { x.StopCovers = 50 })}}, Broken, "closes only 50% of it"},
		{"all stopped", Rule{Key: StopRequired}, RealState{Positions: []RealPosition{long("SOL", p(95))}}, Kept, "Every position has a stop."},

		{"risk at the stop", Rule{Key: RiskPerTrade, Value: 1}, RealState{Equity: p(10_000), Positions: []RealPosition{long("SOL", p(95))}}, Kept, ""},
		{"too much at the stop", Rule{Key: RiskPerTrade, Value: .3}, RealState{Equity: p(10_000), Positions: []RealPosition{long("SOL", p(95))}}, Broken, "SOL can lose about $50.66 at its stop"},
		{"half of it runs on to the liquidation", Rule{Key: RiskPerTrade, Value: 1}, RealState{Equity: p(10_000), Positions: []RealPosition{with(long("SOL", p(95)), func(x *RealPosition) { x.StopCovers = 50 })}}, Broken, "SOL can lose about $12"},
		{"risk without a visible stop", Rule{Key: RiskPerTrade, Value: 99}, RealState{Equity: p(10_000), Positions: []RealPosition{hidden}}, Unknown, ""},
		{"open risk, one hidden", Rule{Key: OpenRisk, Value: 50}, RealState{Equity: p(10_000), Positions: []RealPosition{long("ETH", p(95)), hidden}}, Unknown, "What SOL can lose isn't known."},
		{"past the limit without the hidden one", Rule{Key: OpenRisk, Value: 1}, RealState{Equity: p(10_000), Positions: []RealPosition{long("ETH", p(95)), hidden}}, Broken, "you would lose about $1"},

		{"leverage", Rule{Key: TotalLeverage, Value: 2}, RealState{Equity: p(500), Positions: []RealPosition{long("ETH", nil)}}, Broken, "2.2×"},
		{"leverage without a price", Rule{Key: TotalLeverage, Value: 2}, RealState{Equity: p(5_000), Positions: []RealPosition{noPrice}}, Unknown, "no price for SOL"},
		{"5× on one", Rule{Key: PositionLeverage, Value: 4}, RealState{Positions: []RealPosition{long("ETH", nil)}}, Broken, "ETH is at 5×. Your limit is 4×."},
		{"nobody says", Rule{Key: PositionLeverage, Value: 4}, RealState{Positions: []RealPosition{with(long("ETH", nil), func(x *RealPosition) { x.Leverage = 0 })}}, Unknown, ""},
		{"too many", Rule{Key: Positions, Value: 1}, RealState{Positions: []RealPosition{hidden, noPrice}}, Broken, "2 positions open. Your limit is 1."},

		{"moving together", Rule{Key: Correlated, Value: 20}, RealState{Equity: p(10_000), Positions: []RealPosition{long("ETH", nil), long("SOL", nil)}, MovesWith: map[[2]string]float64{{"ETH", "SOL"}: .9}}, Broken, "ETH and SOL move together. They are 22%"},
		{"nobody can tell", Rule{Key: Correlated, Value: 20}, RealState{Equity: p(10_000), Positions: []RealPosition{long("ETH", nil), long("SOL", nil)}}, Unknown, "Too little shared price history"},

		{"opened before earnings", Rule{Key: EarningsGap, Value: 24}, RealState{Positions: []RealPosition{with(long("NVDA", nil), func(x *RealPosition) { x.NoEarnings, x.Earnings = false, report(5*time.Hour) })}}, Broken, "NVDA reports in 5 hours"},
		{"held since long before", Rule{Key: EarningsGap, Value: 24}, RealState{Positions: []RealPosition{with(long("NVDA", nil), func(x *RealPosition) {
			x.NoEarnings, x.Earnings, x.LastIn = false, report(5*time.Hour), ago(90*time.Hour)
		})}}, Kept, ""},
		{"nobody knows when it was opened", Rule{Key: EarningsGap, Value: 24}, RealState{Positions: []RealPosition{with(long("NVDA", nil), func(x *RealPosition) { x.NoEarnings, x.Earnings, x.LastIn = false, report(5*time.Hour), nil })}}, Unknown, ""},
		{"nobody knows the date", Rule{Key: EarningsGap, Value: 24}, RealState{Positions: []RealPosition{with(long("NVDA", nil), func(x *RealPosition) { x.NoEarnings = false })}}, Unknown, "NVDA"},

		{"opened in the cool-down", Rule{Key: CoolDown, Value: 60, Losses: 2}, RealState{Trades: []RealTrade{trade(3*time.Hour, p(-1)), trade(2*time.Hour, p(-1)), opened(100 * time.Minute)}}, Broken, "SOL 20 minutes after 2 losing trades in a row. Your cool-down is 60 minutes."},
		{"opened after it", Rule{Key: CoolDown, Value: 60, Losses: 2}, RealState{Trades: []RealTrade{trade(3*time.Hour, p(-1)), trade(2*time.Hour, p(-1)), opened(time.Minute)}}, Kept, ""},
		{"a win between", Rule{Key: CoolDown, Value: 60, Losses: 2}, RealState{Trades: []RealTrade{trade(4*time.Hour, p(-1)), trade(3*time.Hour, p(5)), trade(2*time.Hour, p(-1)), opened(100 * time.Minute)}}, Kept, ""},
		{"a result nobody knows", Rule{Key: CoolDown, Value: 60, Losses: 2}, RealState{Trades: []RealTrade{trade(3*time.Hour, nil), trade(2*time.Hour, p(-1)), opened(100 * time.Minute)}}, Unknown, ""},
		{"running, and nothing opened", Rule{Key: CoolDown, Value: 60, Losses: 1}, RealState{Trades: []RealTrade{trade(20*time.Minute, p(-1))}}, Kept, "runs for another 40 minutes"},

		{"a poor target", Rule{Key: RewardRisk, Value: 2}, RealState{Positions: []RealPosition{with(long("SOL", p(95)), func(x *RealPosition) { x.Target = p(105) })}}, Broken, "The target of SOL pays 1 for each 1"},
		{"no target", Rule{Key: RewardRisk, Value: 2}, RealState{Positions: []RealPosition{long("SOL", p(95))}}, Broken, "SOL has no target."},
		{"a stop past the entry", Rule{Key: RewardRisk, Value: 2}, RealState{Positions: []RealPosition{with(long("SOL", p(105)), func(x *RealPosition) { x.Target = p(115) })}}, Kept, ""},
	} {
		c.rule.Mode, c.st.At, c.st.Zone = Stop, now, time.UTC
		if c.rule.Unit == "" {
			c.rule.Unit = "pct"
		}
		got := CheckReal([]Rule{c.rule}, c.st)
		if len(got) != 1 || got[0].Level != c.level || !strings.Contains(got[0].Text, c.says) || got[0].Text == "" {
			t.Errorf("%s: %+v, want %s %q", c.name, got, c.level, c.says)
		}
	}
	if got := CheckReal(nil, RealState{}); got == nil || len(got) != 0 {
		t.Errorf("no rules: %v", got)
	}
	// Nothing held and nothing known: no rule may crash, and none about the account's worth may read as fine.
	for _, f := range CheckReal(Suggested(), RealState{At: now, Zone: time.UTC}) {
		if (f.Key == DayLoss || f.Key == WeekLoss || f.Key == OpenRisk || f.Key == TotalLeverage) && f.Level != Unknown {
			t.Errorf("%+v", f)
		}
	}
}

func TestRealDay(t *testing.T) {
	for name, c := range map[string]struct {
		d       RealDay
		want    float64
		missing string
	}{
		"held all day":                 {RealDay{Held: map[string]float64{"A": 2}, Mark: map[string]float64{"A": 90}, Then: map[string]float64{"A": 100}}, -20, ""},
		"a short, half closed":         {RealDay{Held: map[string]float64{"A": -1}, Mark: map[string]float64{"A": 90}, Then: map[string]float64{"A": 100}, Fills: []RealFill{{"A", 1, 95}}, Costs: 1}, 10 + 5 - 1, ""},
		"opened and closed today":      {RealDay{Fills: []RealFill{{"A", .1, 100}, {"A", .2, 100}, {"A", -.3, 110}}, Costs: 1}, 2, ""},
		"flipped":                      {RealDay{Held: map[string]float64{"A": -1}, Mark: map[string]float64{"A": 100}, Then: map[string]float64{"A": 90}, Fills: []RealFill{{"A", -2, 95}}}, 5 - 5, ""},
		"closed, from before":          {RealDay{Fills: []RealFill{{"A", -1, 95}}}, 0, "A"},
		"a position without a price":   {RealDay{Held: map[string]float64{"A": 1}, Then: map[string]float64{"A": 1}}, 0, "A"},
		"nothing held, nothing traded": {RealDay{}, 0, ""},
	} {
		got, missing := c.d.Result()
		if missing != c.missing || missing == "" && math.Abs(got-c.want) > 1e-9 {
			t.Errorf("%s: %v missing %q, want %v", name, got, missing, c.want)
		}
	}
}
