package stress

import (
	"math"
	"slices"
	"testing"

	"github.com/vincenttanjaya/Foretrade/api/internal/hold"
	"github.com/vincenttanjaya/Foretrade/api/internal/paper"
)

func near(t *testing.T, what string, got, want float64) {
	t.Helper()
	if math.Abs(got-want) > 1e-6*max(1, math.Abs(want)) {
		t.Errorf("%s = %v, want %v", what, got, want)
	}
}

// thursday is Thursday 3 April 2025.
const thursday int32 = 20181

func bar(day int32, o, c float64) hold.Day {
	return hold.Day{Day: day, O: o, H: max(o, c), L: min(o, c), C: c}
}

func TestOneClock(t *testing.T) {
	if date(thursday) != "2025-04-03" || weekday(thursday) != 4 || weekday(thursday+3) != 0 {
		t.Fatalf("%s is weekday %d", date(thursday), weekday(thursday))
	}
	// New York falls 10% on Friday. Asia has closed by then and opens 10% lower on Monday.
	us := &hold.Daily{Shuts: true, Days: []hold.Day{bar(thursday, 100, 100), bar(thursday+1, 99, 90), bar(thursday+4, 88, 90), bar(thursday+5, 90, 90)}}
	asia := &hold.Daily{Shuts: true, Early: true, Days: []hold.Day{bar(thursday, 100, 100), bar(thursday+1, 100, 102), bar(thursday+4, 90, 92), bar(thursday+5, 91, 91)}}
	coin := &hold.Daily{Days: []hold.Day{bar(thursday, 100, 100), bar(thursday+1, 100, 95), bar(thursday+2, 95, 90), bar(thursday+3, 90, 76), bar(thursday+4, 76, 80)}}
	first, last := thursday, thursday+4
	for name, c := range map[string]struct {
		d    *hold.Daily
		want []float64 // Thursday to Monday
		gaps map[int32]float64
	}{
		"New York: its closes, the weekend flat":            {us, []float64{100, 90, 90, 90, 90}, map[int32]float64{thursday + 1: -0.01, thursday + 2: 88.0/90 - 1}},
		"Asia: its next open, so Friday is New York's fall": {asia, []float64{100, 90, 90, 90, 91}, map[int32]float64{thursday + 1: 0, thursday + 2: 90.0/102 - 1}},
		"a coin: every midnight":                            {coin, []float64{100, 95, 90, 76, 80}, map[int32]float64{thursday + 2: 76.0/95 - 1}},
	} {
		l := lay(c.d, first, last)
		if !slices.Equal(l.mark, c.want) {
			t.Errorf("%s: %v, want %v", name, l.mark, c.want)
		}
		if len(l.gaps) != len(c.gaps) {
			t.Errorf("%s: gaps %v, want %v", name, l.gaps, c.gaps)
		}
		for k, want := range c.gaps {
			near(t, name+", gap of "+date(k), l.gaps[k], want)
		}
	}
	// Friday's low in Asia is the session's own or that night's, whichever is lower.
	if l := lay(asia, first, last); l.low[1] != 90 || l.high[1] != 102 {
		t.Errorf("Friday in Asia: %v to %v", l.low[1], l.high[1])
	}
}

func TestClosuresAndEdges(t *testing.T) {
	// Closed from Saturday to the Sunday of the week after: the last close stands until the evening before it opens.
	d := &hold.Daily{Shuts: true, Early: true, Days: []hold.Day{bar(thursday, 100, 100), bar(thursday+1, 100, 100), bar(thursday+11, 80, 80), bar(thursday+12, 80, 80)}}
	l := lay(d, thursday-1, thursday+12)
	if !math.IsNaN(l.mark[0]) || !math.IsNaN(l.mark[13]) {
		t.Errorf("before its first day %v, and on a day whose next open isn't known %v", l.mark[0], l.mark[13])
	}
	for day, want := range map[int32]float64{thursday + 2: 100, thursday + 7: 100, thursday + 8: 80, thursday + 10: 80} {
		if got := l.mark[day-thursday+1]; got != want {
			t.Errorf("%s: %v, want %v", date(day), got, want)
		}
	}
	// A misprinted open is not a crash.
	bad := []hold.Day{bar(1, 100, 100), {Day: 2, O: 10, H: 101, L: 10, C: 101}, bar(3, 60, 61)}
	if open(bad, 1) != 100 || open(bad, 2) != 60 {
		t.Errorf("opens %v and %v, want the close before a misprint and a real fall kept", open(bad, 1), open(bad, 2))
	}
	// A delisted stock has no price after its last day.
	if l := lay(&hold.Daily{Shuts: true, Days: []hold.Day{bar(thursday, 5, 5)}}, thursday, thursday+3); !math.IsNaN(l.mark[1]) || !math.IsNaN(l.mark[3]) {
		t.Errorf("after the last day: %v", l.mark)
	}
}

// prices is a line of marks whose lows are lower by low and highs higher by it.
func prices(low float64, marks ...float64) *line {
	l := line{mark: marks, gaps: map[int32]float64{}}
	for _, m := range marks {
		l.low, l.high = append(l.low, m*(1-low)), append(l.high, m*(1+low))
	}
	return &l
}

func perp(t *testing.T, symbol string, value float64, l *line) leg {
	t.Helper()
	terms, ok := paper.TradedMargin(symbol)
	if !ok {
		t.Fatalf("%s has no perp", symbol)
	}
	return leg{Symbol: symbol, value: value, terms: terms, lev: 20, line: l}
}

// $10,000 of a 20× stock with $1,000 behind it. PopDEX asks 3% and the 0.032% fee of what it is worth then.
func TestLiquidation(t *testing.T) {
	h := holding{equity: new(1000.0), legs: []leg{perp(t, "NVDA", 10_000, nil)}}
	for _, c := range []struct {
		ratio, pnl, need float64
		gone             bool
	}{
		{0.95, -500, 0, false}, // 500 left, 9,500 × 3.032% = 288.04 asked
		// 300 left, 9,300 × 3.032% = 281.98 asked: just kept. At 9,280 it is 280 against 281.37.
		{0.93, -700, 0, false},
		{0.928, -720, 1.3696, true},
		{0.90, -1000, 272.88, true}, // nothing left, 9,000 × 3.032% asked
	} {
		s := h.after([]float64{c.ratio})
		if s.gone != c.gone || s.unknown {
			t.Errorf("at %v: %+v", c.ratio, s)
		}
		near(t, "result", s.pnl, c.pnl)
		near(t, "short of", s.need, c.need)
	}
	// 1,000 − 10,000x = 303.2 × (1 − x) at x = 696.8 ÷ 9,696.8.
	room, of, ok := h.room()
	if room == nil || of != "" || !ok {
		t.Fatalf("room %v %q %v", room, of, ok)
	}
	near(t, "room", *room, 696.8/9696.8*100)

	// A short beside it: a common fall costs 1,000 and brings 500, but the room counts each against itself.
	h.legs = append(h.legs, perp(t, "AMD", -5_000, nil))
	s := h.after([]float64{0.9, 0.9})
	near(t, "hedged result", s.pnl, -500)
	near(t, "hedged need", s.need, 0)
	room, _, _ = h.room() // 1,000 − 15,000x = 3.032% × (10,000(1−x) + 5,000(1+x))
	near(t, "room of both", *room, (1000-454.8)/(15_000-303.2+151.6)*100)

	// Paid for in full, nothing liquidates it.
	h = holding{equity: new(10_400.0), legs: []leg{perp(t, "NVDA", 10_000, nil)}}
	if room, _, ok := h.room(); room != nil || !ok {
		t.Errorf("no leverage: %v %v", room, ok)
	}
	// Unknown money is unknown, never kept.
	h.equity = nil
	if s := h.after([]float64{0.5}); !s.unknown || s.gone {
		t.Errorf("unknown equity: %+v", s)
	}
	if _, _, ok := h.room(); ok {
		t.Error("the room is told without knowing the equity")
	}
}

func TestIsolated(t *testing.T) {
	own := 500.0
	a := perp(t, "NVDA", 10_000, prices(0, 100, 95))
	a.isolated, a.own = true, &own
	h := holding{equity: new(50_000.0), legs: []leg{a, perp(t, "MSFT", 10_000, prices(0, 100, 95))}, first: thursday, days: 2}
	p := h.stretch(kindDay, 1, 1)
	// 500 − 500 = 0 against 288.04: it goes alone, whatever the account has.
	if p.Fate != Liquidated || !slices.Equal(p.Lost, []string{"NVDA"}) || p.On != "2025-04-04" {
		t.Errorf("%+v", p)
	}
	near(t, "need", p.Need, 288.04)
	if room, of, _ := h.room(); room == nil || of != "NVDA" || math.Abs(*room-(500-303.2)/(10_000-303.2)*100) > 1e-6 {
		t.Errorf("room %v of %q", room, of)
	}
}

func TestReplay(t *testing.T) {
	// Each falls 10% once, on different days: the worst day is one of them, not both added up.
	h := holding{equity: new(1000.0), first: thursday, days: 4, legs: []leg{
		perp(t, "NVDA", 6_000, prices(0, 100, 90, 90, 90)),
		perp(t, "LLY", 4_000, prices(0, 50, 50, 50, 45)),
	}}
	past := h.replay()
	if past.Days != 3 || past.Liquidated != 0 || len(past.WorstDays) != 2 || past.From != "2025-04-04" || past.To != "2025-04-06" {
		t.Fatalf("%+v", past)
	}
	near(t, "worst day", past.WorstDays[0].Pnl, -600)
	near(t, "second", past.WorstDays[1].Pnl, -400)
	if m := past.WorstDays[0].Moves; len(m) != 2 || m[0].Symbol != "NVDA" || math.Abs(m[0].MovePct+10) > 1e-9 || m[1].Pnl != 0 {
		t.Errorf("moves %+v", m)
	}

	// The same falls on one day cost both: 0 left, and (5,400 + 3,600) × 3.032% asked.
	h.legs[1].line = prices(0, 50, 45, 45, 45)
	past = h.replay()
	near(t, "together", past.WorstDays[0].Pnl, -1000)
	near(t, "need", past.Need, 272.88)
	if past.Liquidated != 1 || past.WorstDays[0].Fate != Liquidated {
		t.Errorf("%+v", past)
	}

	// Lows that would have done it on their own, if they came at the same moment.
	h.legs[0].line, h.legs[1].line = prices(0.08, 100, 99, 99, 99), prices(0.08, 50, 50, 50, 50)
	if past = h.replay(); past.Liquidated != 0 || past.Maybe != 3 || past.WorstDays[0].Fate != Maybe || past.WorstDays[0].NeedLow <= 0 || past.WorstDays[0].Need != 0 {
		t.Errorf("%+v", past)
	}

	// A stock that wasn't listed: its 40% is too much to leave out, 10% is said.
	none := math.NaN()
	h.legs[0].line, h.legs[1].line = prices(0, 100, 90, 80, 80), prices(0, none, none, 50, 50)
	if past = h.replay(); past.Days != 1 {
		t.Errorf("a day without 40%% of the exposure counted: %+v", past)
	}
	h.legs[1].value = 600
	past = h.replay()
	if w := past.WorstDays[0]; past.Days != 3 || !slices.Equal(w.Missing, []string{"LLY"}) || math.Abs(w.MissingPct-600.0/6600*100) > 1e-9 {
		t.Errorf("%+v", past)
	}

	// On standard rules nothing is liquidated.
	h.unmargined = true
	if past = h.replay(); past.Liquidated != 0 || past.WorstDays[0].Fate != None {
		t.Errorf("%+v", past)
	}
}

func TestWeeksDoNotOverlap(t *testing.T) {
	marks := make([]float64, 40)
	for i := range marks {
		marks[i] = 100
		if i >= 10 {
			marks[i] = 90 // −10% on day 10
		}
		if i >= 30 {
			marks[i] = 85.5 // −5% on day 30
		}
	}
	h := holding{equity: new(300.0), first: thursday, days: 40, legs: []leg{perp(t, "NVDA", 1000, prices(0, marks...))}}
	past := h.replay()
	if len(past.WorstWeeks) != 2 {
		t.Fatalf("%d weeks: %+v", len(past.WorstWeeks), past.WorstWeeks)
	}
	near(t, "first week", past.WorstWeeks[0].Pnl, -100)
	near(t, "second week", past.WorstWeeks[1].Pnl, -50)
}

func TestGaps(t *testing.T) {
	a, b := prices(0, 100, 100, 100, 100, 100, 100), prices(0, 100, 100, 100, 100, 100, 100)
	a.gaps = map[int32]float64{thursday + 1: -0.01, thursday + 2: -0.05} // under the Saturday
	b.gaps = map[int32]float64{thursday + 2: -0.06}
	h := holding{equity: new(1000.0), first: thursday, days: 6, legs: []leg{perp(t, "NVDA", 6000, a), perp(t, "AMD", 4000, b)}}
	got := h.gaps()
	if len(got) != 2 || !got[0].Weekend || got[1].Weekend || got[0].From != "2025-04-05" || got[0].To != "2025-04-06" || len(got[1].Moves) != 1 {
		t.Fatalf("%+v", got)
	}
	near(t, "weekend", got[0].Pnl, -300-240)
	near(t, "night", got[1].Pnl, -60)
}

func TestBets(t *testing.T) {
	// Two equal positions with correlation ρ are 2 ÷ (1 + ρ²) bets, three are 3 ÷ (1 + 2ρ²).
	matrix := func(n int, rho float64) [][]float64 {
		out := make([][]float64, n)
		for i := range out {
			out[i] = make([]float64, n)
			for j := range out[i] {
				out[i][j] = rho
			}
			out[i][i] = 1
		}
		return out
	}
	for _, c := range []struct {
		n         int
		rho, want float64
	}{{2, 0, 2}, {2, 1, 1}, {2, 0.8, 1.2195121951}, {3, 0.8, 1.3157894737}, {3, -0.5, 2}, {5, 0, 5}} {
		near(t, "bets", effective(matrix(c.n, c.rho)), c.want)
	}
	// One position far larger than the other is nearly one bet: (100+1)² ÷ (100²+1).
	near(t, "size counts", effective([][]float64{{100, 0}, {0, 1}}), 10201.0/10001)

	// Variances 4 and 1, covariance 2: the sums of the rows are 6 and 3 of 9.
	part, total := shares([][]float64{{4, 2}, {2, 1}})
	near(t, "variance", total, 9)
	near(t, "first share", part[0], 200.0/3)
	near(t, "second share", part[1], 100.0/3)
	// A hedge takes risk away: 4 − 1 = 3 and 1 − 1 = 0 of 3.
	part, _ = shares([][]float64{{4, -1}, {-1, 1}})
	near(t, "hedged share", part[0], 100)
	near(t, "the hedge's", part[1], 0)

	// 0 and 1 are close, 2 joins them on average (0.7 + 0.5) ÷ 2 = 0.6, 3 stays alone.
	got := groups([][]float64{{1, 0.9, 0.7, 0.1}, {0.9, 1, 0.5, 0.2}, {0.7, 0.5, 1, 0}, {0.1, 0.2, 0, 1}})
	if len(got) != 2 || !slices.Equal(got[0], []int{0, 1, 2}) {
		t.Errorf("groups %v", got)
	}
}

func TestClusters(t *testing.T) {
	// Two that swing as one, held the same way; one that does its own thing.
	n := 200
	moves := make([][]float64, 3)
	index := make([]float64, n)
	for i := range n {
		chip, coin := 0.02*math.Sin(float64(i)*1.3), 0.02*math.Sin(float64(i)*2.1+1)
		moves[0] = append(moves[0], chip+0.002*math.Sin(float64(i)*5))
		moves[1] = append(moves[1], chip-0.002*math.Sin(float64(i)*5))
		moves[2] = append(moves[2], coin)
		index[i] = chip / 2
	}
	legs := []leg{{Symbol: "NVDA", value: 1000}, {Symbol: "AMD", value: 1000}, {Symbol: "BTC", value: 1000}}
	b, share := bets(legs, moves)
	if b == nil || len(b.Clusters) != 1 || len(b.Hedges) != 0 || !slices.Contains(b.Clusters[0].Symbols, "AMD") || len(b.Clusters[0].Symbols) != 2 {
		t.Fatalf("%+v", b)
	}
	if b.Effective < 1.6 || b.Effective > 1.9 { // λ of about 2, 0 and 1: 9 ÷ 5
		t.Errorf("effective %v", b.Effective)
	}
	near(t, "shares add up", share[0]+share[1]+share[2], 100)
	near(t, "the cluster's risk", b.Clusters[0].RiskPct, share[0]+share[1])
	if r := b.Clusters[0].RiskPct; r < 75 || r > 85 { // (1+1)² ÷ ((1+1)² + 1)
		t.Errorf("risk %v", r)
	}
	// Each chip moves twice the index: $2,000 of them are $4,000 of it.
	if m := against(legs[:2], moves[:2], index); m == nil || math.Abs(m.Usd-4000) > 1 || m.Corr < 0.99 {
		t.Errorf("market %+v", m)
	}

	// Long one and short the other is a hedge, not a group.
	legs[1].value = -1000
	if b, _ = bets(legs, moves); len(b.Clusters) != 0 || len(b.Hedges) != 1 || b.Hedges[0].Rho > -0.9 {
		t.Errorf("%+v", b)
	}
	if b, _ := bets(legs, [][]float64{moves[0][:59], moves[1][:59], moves[2][:59]}); b != nil {
		t.Error("59 days are said to be enough")
	}
}

func TestCuts(t *testing.T) {
	// Day 1: A −1,000. Day 2: B −800. Halving A leaves B's day, $200 less for $5,000; halving B leaves A's day.
	h := holding{equity: new(5000.0), first: thursday, days: 3, legs: []leg{
		perp(t, "NVDA", 10_000, prices(0, 100, 90, 90)), perp(t, "AMD", 4_000, prices(0, 100, 100, 80))}}
	got := h.cuts()
	if len(got) != 2 || got[0].Symbol != "NVDA" || got[0].WorstOn != "2025-04-05" {
		t.Fatalf("%+v", got)
	}
	near(t, "saves", got[0].Saves, 200)
	near(t, "worst then", got[0].Worst, -800)
	near(t, "per dollar", got[0].PerDollar, 0.04)
	near(t, "the other", got[1].Saves, 0)
	// A short that made money on the worst day: halving it makes the day worse.
	h.legs[1] = perp(t, "AMD", -4_000, prices(0, 100, 90, 90))
	got = h.cuts()
	near(t, "a hedge", got[1].Saves, -200)
}

func TestGroups(t *testing.T) {
	for symbol, want := range map[string]string{"NVDA": Chips, "TSM": Chips, "SMSN": Chips, "SOXL": Chips, "0981.HK": Chips, "AAPL": Stocks, "SP500": Stocks, "BTC": Coins, "PAXG": Other, "NOSUCH": Stocks} {
		if got := groupOf(symbol); got != want {
			t.Errorf("%s is in %q, want %q", symbol, got, want)
		}
	}
	if multiple("SOXS") != -3 || multiple("NVDA") != 1 {
		t.Error("a fund's multiple is lost")
	}
}
