package plan

import (
	"math"
	"strings"
	"testing"
	"time"
)

var noon = time.Date(2026, 12, 23, 12, 0, 0, 0, time.UTC) // a Wednesday

func p(x float64) *float64 { return &x }

// account has $10,000, no costs and nothing open, so the sums can be read by eye.
func account(positions ...Position) AccountState {
	return AccountState{Account: "paper", At: noon, Zone: time.UTC, Equity: 10_000, Positions: positions, Day: &Pnl{From: 10_000}, Week: &Pnl{From: 10_000}}
}

func on(k Key, mode string, value float64) []Rule {
	return []Rule{{Key: k, Mode: mode, Value: value, Unit: "pct", Losses: map[bool]int{true: 3}[k == CoolDown]}}
}

func line(t *testing.T, v Verdict, k Key) Line {
	t.Helper()
	for _, l := range v.Lines {
		if l.Key == k {
			return l
		}
	}
	t.Fatalf("no %s line in %+v", k, v)
	return Line{}
}

func TestCheckEachRule(t *testing.T) {
	long := func(qty, stop float64) Intent {
		in := Intent{Symbol: "NVDA", Side: "buy", Qty: qty, Price: 100, NoEarnings: true}
		if stop > 0 {
			in.Stop = &stop
		}
		return in
	}
	short := func(qty, stop float64) Intent {
		in := long(qty, stop)
		in.Side = "sell"
		return in
	}
	down := func(day float64) AccountState {
		st := account()
		st.Day.Change = day
		return st
	}
	lost := func(n int, ago time.Duration) AccountState {
		st := account()
		st.Losses, st.LastLoss = n, noon.Add(-ago)
		return st
	}
	with := func(in Intent, f func(*Intent)) Intent { f(&in); return in }
	amd := Position{Symbol: "AMD", Qty: 100, Entry: 50, Mark: 50, Stop: p(45)} // worth 5,000, risks 500

	for name, tc := range map[string]struct {
		rules []Rule
		st    AccountState
		in    Intent
		key   Key
		level string
		says  string // "" = whatever
	}{
		"risk within":       {on(RiskPerTrade, Stop, 1), account(), long(10, 90), RiskPerTrade, OK, "Risks $100, 1% of your equity; limit 1%."},
		"risk over":         {on(RiskPerTrade, Stop, 1), account(), long(24, 90), RiskPerTrade, Blocked, "This position loses $240 at its stop, 2.4% of your equity. Your limit is 1%."},
		"risk over, remind": {on(RiskPerTrade, Remind, 1), account(), long(24, 90), RiskPerTrade, Careful, ""},
		"risk of a short":   {on(RiskPerTrade, Stop, 1), account(), short(24, 110), RiskPerTrade, Blocked, "This position loses $240 at its stop, 2.4% of your equity. Your limit is 1%."},
		"risk without a stop": {on(RiskPerTrade, Stop, 1), account(), long(24, 0), RiskPerTrade, Blocked,
			"With no stop this position can lose $2,400, 24% of your equity. Your limit is 1%."},
		"risk to the liquidation before the stop": {on(RiskPerTrade, Stop, 1), account(), with(long(24, 90), func(in *Intent) { in.Leverage, in.Liquidation = 20, p(95.5) }), RiskPerTrade, Blocked,
			"This position loses $108 at its liquidation, 1.1% of your equity. Your limit is 1%."},
		// 10 more at 100 beside 10 at 80 is 20 at 90: the stop at 85 loses 5 on each.
		"risk of the whole position": {on(RiskPerTrade, Stop, 0.5), account(Position{Symbol: "NVDA", Qty: 10, Entry: 80, Mark: 100, Stop: p(70)}), long(10, 85), RiskPerTrade, Blocked, "This position loses $100 at its stop, 1% of your equity. Your limit is 0.5%."},

		"day within":                {on(DayLoss, Stop, 3), down(-299), long(1, 90), DayLoss, OK, "-$299 today, limit 3% ($300)."},
		"day hit":                   {on(DayLoss, Stop, 3), down(-300), long(1, 90), DayLoss, Blocked, "You are down $300 today and your limit is 3% ($300), so nothing new until tomorrow. Closing or reducing still works."},
		"day hit, remind":           {on(DayLoss, Remind, 3), down(-300), long(1, 90), DayLoss, Careful, "You are down $300 today, past your limit of 3% ($300)."},
		"day in dollars":            {[]Rule{{Key: DayLoss, Mode: Stop, Value: 250, Unit: "usd"}}, down(-260), long(1, 90), DayLoss, Blocked, "You are down $260 today and your limit is $250, so nothing new until tomorrow. Closing or reducing still works."},
		"day unknown":               {on(DayLoss, Stop, 3), AccountState{At: noon, Equity: 10_000}, long(1, 90), DayLoss, Unknown, "Your P&L today couldn't be worked out, so this limit wasn't checked."},
		"day after this stop":       {on(DayLoss, Stop, 3), down(-250), long(10, 90), "room", Careful, "If NVDA hits its stop you would be down $350 today, past your limit of $300."},
		"week hit":                  {on(WeekLoss, Stop, 6), AccountState{At: noon, Equity: 9_000, Week: &Pnl{10_000, -1_000}}, long(1, 90), WeekLoss, Blocked, "You are down $1,000 this week and your limit is 6% ($600), so nothing new until Monday. Closing or reducing still works."},
		"open risk within":          {on(OpenRisk, Stop, 6), account(amd), long(10, 90), OpenRisk, OK, "Every stop hit at once: 6% of your equity; limit 6%."},
		"open risk over":            {on(OpenRisk, Stop, 5), account(amd), long(10, 90), OpenRisk, Blocked, "If every position went against you, you would lose $600, 6% of your equity. Your limit is 5%."},
		"open risk, no stop":        {on(OpenRisk, Stop, 5), account(amd), long(10, 0), OpenRisk, Blocked, "If every position went against you, you would lose $1,500, 15% of your equity. Your limit is 5%. NVDA has no stop."},
		"open risk is capped":       {on(OpenRisk, Stop, 5), account(), long(500, 0), OpenRisk, Blocked, "If every position went against you, you would lose $10,000, 100% of your equity. Your limit is 5%. NVDA has no stop."},
		"leverage within":           {on(TotalLeverage, Stop, 1.5), account(amd), long(100, 90), TotalLeverage, OK, "Positions worth 1.5× your equity; limit 1.5×."},
		"leverage over":             {on(TotalLeverage, Stop, 1.5), account(amd), long(101, 90), TotalLeverage, Blocked, "This takes your positions to 1.51× your equity ($15,100). Your limit is 1.5×."},
		"position leverage":         {on(PositionLeverage, Stop, 10), account(), with(long(1, 90), func(in *Intent) { in.Leverage = 20 }), PositionLeverage, Blocked, "20× on NVDA is above your limit of 10× for one position."},
		"position leverage ok":      {on(PositionLeverage, Stop, 10), account(), with(long(1, 90), func(in *Intent) { in.Leverage = 10 }), PositionLeverage, OK, ""},
		"one too many":              {on(Positions, Stop, 1), account(amd), long(1, 90), Positions, Blocked, "This would be open position number 2. Your limit is 1."},
		"adding to one of too many": {on(Positions, Stop, 1), account(amd, Position{Symbol: "NVDA", Qty: 1, Entry: 100, Mark: 100}), long(1, 90), Positions, OK, ""},

		"moves together": {on(Correlated, Stop, 80), account(amd), with(long(50, 90), func(in *Intent) { in.MovesWith = map[string]float64{"AMD": 0.8} }), Correlated, Blocked,
			"NVDA moves with AMD. Together they would be 100% of your equity. Your limit is 80%."},
		"a hedge doesn't add up":    {on(Correlated, Stop, 80), account(amd), with(short(50, 110), func(in *Intent) { in.MovesWith = map[string]float64{"AMD": 0.8} }), Correlated, OK, "Nothing you hold moves closely with NVDA."},
		"long beside an inverse":    {on(Correlated, Stop, 80), account(amd), with(short(50, 110), func(in *Intent) { in.MovesWith = map[string]float64{"AMD": -0.8} }), Correlated, Blocked, ""},
		"unknown correlation":       {on(Correlated, Stop, 80), account(amd), long(50, 90), Correlated, Unknown, "Too little shared price history to tell if NVDA moves with AMD."},
		"alone it isn't correlated": {on(Correlated, Stop, 80), account(), long(500, 90), Correlated, OK, ""},

		"no stop":     {on(StopRequired, Stop, 0), account(), long(1, 0), StopRequired, Blocked, "No stop on NVDA. Your rule is that every position has one."},
		"held stop":   {on(StopRequired, Stop, 0), account(Position{Symbol: "NVDA", Qty: 1, Entry: 100, Mark: 100, Stop: p(95)}), long(1, 0), StopRequired, OK, "Stop set at $95.00."},
		"flip resets": {on(StopRequired, Stop, 0), account(Position{Symbol: "NVDA", Qty: -1, Entry: 100, Mark: 100, Stop: p(105)}), long(3, 0), StopRequired, Blocked, ""},

		"earnings unknown": {on(EarningsGap, Stop, 24), account(), with(long(1, 90), func(in *Intent) { in.NoEarnings = false }), EarningsGap, Unknown, "Foretrade doesn't know when NVDA reports next, so check its earnings date yourself."},
		"earnings soon":    {on(EarningsGap, Stop, 24), account(), with(long(1, 90), func(in *Intent) { in.NoEarnings, in.Earnings = false, &Earnings{At: noon.Add(9 * time.Hour)} }), EarningsGap, Blocked, "NVDA reports in 9 hours. Your rule is nothing new in the last 24 hours before earnings."},
		"earnings later":   {on(EarningsGap, Stop, 24), account(), with(long(1, 90), func(in *Intent) { in.NoEarnings, in.Earnings = false, &Earnings{At: noon.Add(25 * time.Hour)} }), EarningsGap, OK, "No NVDA earnings in the next 24 hours."},
		"earnings past":    {on(EarningsGap, Stop, 24), account(), with(long(1, 90), func(in *Intent) { in.NoEarnings, in.Earnings = false, &Earnings{At: noon.Add(-time.Hour)} }), EarningsGap, OK, ""},
		"earnings today": {on(EarningsGap, Stop, 24), account(), with(long(1, 90), func(in *Intent) {
			in.NoEarnings, in.Earnings = false, &Earnings{At: noon.Add(-12 * time.Hour), DayOnly: true}
		}), EarningsGap, Blocked, "NVDA reports on Dec 23. Your rule is nothing new in the last 24 hours before earnings."},
		"none scheduled":       {on(EarningsGap, Stop, 24), account(), with(long(1, 90), func(in *Intent) { in.NoEarnings, in.Earnings = false, &Earnings{} }), EarningsGap, OK, ""},
		"cooling down":         {on(CoolDown, Stop, 60), lost(3, 18*time.Minute), long(1, 90), CoolDown, Blocked, "3 losing trades in a row. Your cool-down ends in 42 minutes."},
		"cooled down":          {on(CoolDown, Stop, 60), lost(3, 60*time.Minute), long(1, 90), CoolDown, OK, ""},
		"not enough losses":    {on(CoolDown, Stop, 60), lost(2, time.Minute), long(1, 90), CoolDown, OK, ""},
		"reward pays":          {on(RewardRisk, Stop, 1.5), account(), with(long(1, 90), func(in *Intent) { in.Target = p(115) }), RewardRisk, OK, "Pays 1.5 for each 1 you risk; minimum 1.5."},
		"reward too thin":      {on(RewardRisk, Stop, 1.5), account(), with(long(1, 90), func(in *Intent) { in.Target = p(112) }), RewardRisk, Blocked, "The target pays 1.2 for each 1 you risk. Your minimum is 1.5."},
		"reward of a short":    {on(RewardRisk, Stop, 1.5), account(), with(short(1, 110), func(in *Intent) { in.Target = p(85) }), RewardRisk, OK, ""},
		"reward has no target": {on(RewardRisk, Stop, 1.5), account(), long(1, 90), RewardRisk, Blocked, "Set a stop and a target: your rule is at least 1.5 of reward for 1 of risk."},

		"liquidated first": {nil, account(), with(long(1, 94), func(in *Intent) { in.Leverage, in.Liquidation, in.Isolated = 20, p(95.6), true }), "liquidation", Careful,
			"At 20× a 4.4% fall ends this position. Your stop is 6% away, so it would be liquidated first."},
		"liquidated first, shared margin": {nil, account(), with(short(1, 110), func(in *Intent) { in.Leverage, in.Liquidation = 20, p(108) }), "liquidation", Careful,
			"At 20× an 8% rise liquidates the whole account. Your stop is 10% away, so it would be liquidated first."},
		"liquidation without a stop": {nil, account(), with(long(1, 0), func(in *Intent) { in.Leverage, in.Liquidation = 20, p(95) }), "liquidation", Careful,
			"At 20× a 5% fall liquidates the whole account. There is no stop before that."},
	} {
		t.Run(name, func(t *testing.T) {
			v := Check(tc.rules, tc.st, tc.in)
			got := line(t, v, tc.key)
			if got.Level != tc.level || tc.says != "" && got.Text != tc.says {
				t.Fatalf("%+v, want %s %q", got, tc.level, tc.says)
			}
			if want := tc.level == Careful && len(tc.rules) > 0 && tc.key == tc.rules[0].Key; got.Tick != want {
				t.Errorf("tick %v", got.Tick)
			}
			if want := map[string]string{Unknown: OK}[tc.level]; want != "" && v.Level != want || want == "" && tc.level != OK && v.Level != tc.level {
				t.Errorf("verdict %s for a %s line", v.Level, tc.level)
			}
		})
	}
}

// Whatever the rules and however bad the day, taking risk off is never refused.
func TestCheckNeverStopsAnExit(t *testing.T) {
	var rules []Rule
	for _, r := range Suggested() {
		r.Mode, r.Value = Stop, specs[r.Key].min
		rules = append(rules, r)
	}
	st := account(Position{Symbol: "NVDA", Qty: 10, Entry: 120, Mark: 100})
	st.Day.Change, st.Week.Change, st.Losses, st.LastLoss = -9_000, -9_000, 9, noon
	for _, qty := range []float64{1, 9.5, 10, 10.05} { // the last overshoots by $5: "sell it all" in dollars
		if v := Check(rules, st, Intent{Symbol: "NVDA", Side: "sell", Qty: qty, Price: 100}); v.Level != OK || len(v.Lines) != 1 {
			t.Errorf("sell %g of 10: %+v", qty, v)
		}
	}
	st.Equity = -50 // even an account that is under water
	if v := Check(rules, st, Intent{Symbol: "NVDA", Side: "sell", Qty: 10, Price: 100}); v.Level != OK {
		t.Errorf("under water: %+v", v)
	}
	st.Equity = 10_000
	for side, qty := range map[string]float64{"sell": 25, "buy": 1} { // a flip and an addition are new risk
		v := Check(rules, st, Intent{Symbol: "NVDA", Side: side, Qty: qty, Price: 100})
		if v.Level != Blocked || v.Broken(Blocked)[0].Key != DayLoss {
			t.Errorf("%s %g: %+v", side, qty, v)
		}
	}
}

func TestCheckStopMove(t *testing.T) {
	var rules []Rule
	for _, r := range Suggested() {
		r.Mode = Stop
		rules = append(rules, r)
	}
	st := account(Position{Symbol: "NVDA", Qty: 10, Entry: 100, Mark: 100, Stop: p(95)})
	st.Day.Change = -5_000 // a hit loss limit says nothing about a stop
	for want, stop := range map[string]*float64{"No stop on NVDA.": nil, "This position loses $300 at its stop, 3% of your equity.": p(70), "": p(94)} {
		v := Check(rules, st, Intent{Symbol: "NVDA", StopMove: true, Stop: stop})
		blocked := v.Broken(Blocked)
		if want == "" && len(blocked) > 0 || want != "" && (len(blocked) == 0 || !strings.HasPrefix(blocked[0].Text, want)) {
			t.Errorf("want %q: %+v", want, v)
		}
	}
}

// The costs count: the fee of both fills and the slippage of the exit.
func TestCheckCountsCosts(t *testing.T) {
	st := account()
	st.FeeRate, st.Slippage = 0.001, 0.0002
	v := Check(on(RiskPerTrade, Stop, 100), st, Intent{Symbol: "BTC", Side: "buy", Qty: 1, Price: 1000, Stop: p(900)})
	fill, exit := 1000*1.0002, 900*0.9998
	if want := "Risks " + money(fill-exit+fill*0.001+exit*0.001); !strings.HasPrefix(line(t, v, RiskPerTrade).Text, want) {
		t.Errorf("%+v, want %s", v.Lines, want)
	}
}

// A position pays the fee of the exchange it is on, which can be more than the account's.
func TestCheckCountsTheVenuesOwnFee(t *testing.T) {
	st := account()
	st.FeeRate = 0.0003
	in := Intent{Symbol: "NVDA@BINANCE", Side: "buy", Qty: 10, Price: 100, Stop: p(90), NoEarnings: true}
	limit := on(RiskPerTrade, Stop, 1.0075) // $100 to the stop, and $0.57 in fees at the account's rate or $0.95 at its own
	under := Check(limit, st, in)
	in.FeeRate = 0.0005
	if over := Check(limit, st, in); over.Level != Blocked || under.Level != OK {
		t.Errorf("at its own fee %+v, at the account's %+v", over, under)
	}

	st.Positions = []Position{{Symbol: "NVDA@BINANCE", Qty: 10, Entry: 100, Mark: 100, Stop: p(90)}}
	low, _ := st.atRisk(st.Positions[0], 100)
	st.Positions[0].FeeRate = 0.0005
	if high, _ := st.atRisk(st.Positions[0], 100); math.Abs(high-low-10*90*0.0002) > 1e-9 {
		t.Errorf("an open position risks %v at its own fee, %v at the account's", high, low)
	}
}

func TestCheckHoldsUpToOddNumbers(t *testing.T) {
	st := account()
	for _, equity := range []float64{0, -1, math.NaN()} {
		st.Equity = equity
		if v := Check(on(RiskPerTrade, Stop, 1), st, Intent{Symbol: "BTC", Side: "buy", Qty: 1, Price: 1000}); v.Level != Blocked {
			t.Errorf("equity %g: %+v", equity, v)
		}
	}
	if v := Check(nil, account(), Intent{Symbol: "BTC", Side: "buy", Qty: 1, Price: 1000}); v.Level != OK || v.Lines == nil || len(v.Lines) != 0 {
		t.Errorf("no rules: %+v", v)
	}
}

func TestFormats(t *testing.T) {
	for want, got := range map[string]string{
		"$1,240": money(1240.4), "$12.50": money(12.5), "$0.42": money(0.42), "-$300": money(-300), "+$12.00": signedMoney(12), "$0.00": money(0),
		"4.4%": pct(4.44), "0.04%": pct(0.041), "2%": pct(2), "5×": times(5), "5.01×": times(5.0001), "1.5×": times(1.5),
		"42 minutes": span(42 * time.Minute), "1 minute": span(10 * time.Second), "2 hours": span(95 * time.Minute), "3 days": span(71 * time.Hour),
		"A": list([]string{"A"}), "A and B": list([]string{"A", "B"}), "A, B and C": list([]string{"A", "B", "C"}),
	} {
		if got != want {
			t.Errorf("%q, want %q", got, want)
		}
	}
}
