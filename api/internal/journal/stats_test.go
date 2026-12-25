package journal

import (
	"fmt"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestWilson(t *testing.T) {
	for _, c := range []struct {
		k, n      int
		low, high float64
	}{{7, 10, .3968, .8922}, {0, 10, 0, .2775}, {10, 10, .7225, 1}, {50, 100, .4038, .5962}, {0, 0, 0, 1}} {
		low, high := wilson(c.k, c.n)
		if d := max(low-c.low, c.low-low, high-c.high, c.high-high); d > 1e-4 {
			t.Errorf("wilson(%d, %d) = %.4f to %.4f", c.k, c.n, low, high)
		}
	}
}

func TestMeanRange(t *testing.T) {
	if r := meanRange([]float64{1, 2, 3, 4}, resamples); r.Value != 2.5 || r.Low != nil || r.High != nil || r.N != 4 {
		t.Errorf("four values got a range: %+v", r)
	}
	xs := make([]float64, 400)
	rng := rand.New(rand.NewPCG(1, 2))
	for i := range xs {
		xs[i] = 10 + rng.NormFloat64()*20
	}
	r, again := meanRange(xs, resamples), meanRange(xs, resamples)
	if half := (*r.High - *r.Low) / 2; half < 1.5 || half > 2.4 || *r.Low > r.Value || *r.High < r.Value { // 1.96 · 20/√400 ≈ 1.96
		t.Errorf("range %v to %v around %v", *r.Low, *r.High, r.Value)
	}
	if *r.Low != *again.Low || *r.High != *again.High {
		t.Error("the same trades showed two ranges")
	}
	big := slices.Repeat(xs, 3)
	if b := meanRange(big, resamples); (*b.High-*b.Low)/(*r.High-*r.Low) > .7 {
		t.Errorf("three times the sample, range %v to %v", *b.Low, *b.High)
	}
}

// closed is one closed trade of pnl, opened at a minute and held for a while.
func closed(id string, minute, held, pnl float64) Trade {
	return Trade{ID: id, Account: Paper, Symbol: "BTC", Side: "long", Status: "closed", OpenedAt: at(minute), ClosedAt: new(at(minute + held)), HoldSec: int64(held * 60),
		Qty: 1, Entry: 100, Exit: new(100 + pnl), Notional: 100, Gross: pnl, Pnl: pnl, Source: "manual", StopsKnown: true, Flags: []string{}}
}

func TestSummarize(t *testing.T) {
	ts := []Trade{closed("a", 0, 10, 50), closed("b", 20, 10, -30), closed("c", 40, 10, -40), closed("d", 60, 10, 0), closed("e", 80, 10, 100), closed("f", 100, 10, -5)}
	ts[0].Fees, ts[0].Funding, ts[0].Gross = 2, -3, 55
	ts[1].R = new(-1.0)
	ts[4].R = new(3.0)
	s := summarize(ts)
	if s.Trades != 6 || !s.Early || s.Wins != 2 || s.Losses != 3 || s.WinRate.N != 6 || s.Best.ID != "e" || s.Worst.ID != "c" {
		t.Errorf("%+v", s)
	}
	is(t, "win rate", s.WinRate.Value, 100.0/3)
	is(t, "pnl", s.Pnl, 75)
	isPtr(t, "average win", s.AvgWin, 75)
	isPtr(t, "average loss", s.AvgLoss, -25)
	is(t, "expectancy", s.Expectancy.Value, 12.5)
	is(t, "R", s.ExpectancyR.Value, 1)
	isPtr(t, "profit factor", s.ProfitFactor, 2)
	isPtr(t, "fees of gross profit", s.FeesPct, 2.0/155*100)
	isPtr(t, "funding of gross profit", s.FundingPct, 3.0/155*100)
	isPtr(t, "without the best", s.PnlWithoutBest, -25)
	if d := s.Drawdown; d == nil || d.Usd != 70 || !d.Recovered || !d.From.Equal(at(10)) || !d.To.Equal(at(50)) {
		t.Errorf("drawdown %+v", d)
	}

	if s := summarize(nil); s.Trades != 0 || !s.Early || s.WinRate != nil || s.Expectancy != nil || s.Drawdown != nil {
		t.Errorf("no trades: %+v", s)
	}
	s = summarize([]Trade{closed("a", 0, 1, -5), closed("b", 2, 1, 3)})
	if s.Drawdown.Usd != 5 || s.Drawdown.Recovered || s.Expectancy.Low != nil {
		t.Errorf("a losing start: %+v", s.Drawdown)
	}
	if s = summarize([]Trade{closed("a", 0, 1, 5)}); s.ProfitFactor != nil || s.AvgLoss != nil || s.Worst != nil || s.Drawdown != nil {
		t.Errorf("no loss yet: %+v", s)
	}
}

func TestGroupsAndDaysUseTheUsersZone(t *testing.T) {
	jakarta, _ := time.LoadLocation("Asia/Jakarta") // UTC+7
	late := closed("a", 9*60, 30, 10)               // Monday 18:00 UTC = Tuesday 01:00
	late.Note = &Note{Setup: "Breakout", Rating: "good", Mistakes: []string{"chased", "too_big"}}
	late.Leverage = new(20.0)
	short := closed("b", 10*60, 24*60, -4)
	short.Side, short.Symbol, short.Source, short.ExitSource = "short", "NVDA", "agent", "stop_loss"
	h := history{account: Paper, trades: []Trade{late, short}}
	s := h.stats(Filter{Zone: jakarta})
	if s.Zone != "Asia/Jakarta" || len(s.Daily) != 2 || s.Daily[0] != (Day{"2026-11-03", 10, 1, 1}) || s.Daily[1] != (Day{"2026-11-04", -4, 1, 0}) {
		t.Errorf("daily %+v", s.Daily)
	}
	got := map[string]string{}
	for _, g := range s.Groups {
		var keys []string
		for _, r := range g.Rows {
			keys = append(keys, fmt.Sprintf("%s:%d", r.Key, r.Trades))
			if !r.Early || r.WinRate.Low == nil || r.Expectancy.Low != nil {
				t.Errorf("%s %s: %+v", g.By, r.Key, r)
			}
		}
		got[g.By] = strings.Join(keys, " ")
	}
	want := map[string]string{"setup": "Breakout:1 none:1", "symbol": "BTC:1 NVDA:1", "side": "long:1 short:1", "source": "ai:1 hand:1", "weekday": "Tuesday:2",
		"hour": "1:1 2:1", "hold": "15m-1h:1 1d-3d:1", "leverage": "11x-20x:1 none:1", "rating": "good:1 none:1", "feeling": "none:2",
		"mistake": "chased:1 too_big:1 none:1", "exit": "none:1 stop_loss:1"}
	for by, w := range want {
		if got[by] != w {
			t.Errorf("%s: %q, want %q", by, got[by], w)
		}
	}
	if len(got) != len(want) {
		t.Errorf("groups %v", got)
	}
}

func TestStatsLeaveOutWhatHasNoResult(t *testing.T) {
	open, cut, old := closed("o", 0, 5, 7), closed("r", 10, 5, 7), closed("b", 20, 5, 7)
	open.Status, open.ClosedAt = "open", nil
	cut.Status, cut.BeforeReset = "reset", true
	old.BeforeReset = true
	h := history{account: Paper, trades: []Trade{open, cut, old, closed("c", 30, 5, 1)}}
	if s := h.stats(Filter{Status: "open", Limit: 1}); s.Trades != 2 || s.Open != 1 || s.CutByReset != 1 || s.BeforeReset != 1 || s.Pnl != 8 {
		t.Errorf("%+v", s)
	}
	if s := h.stats(Filter{SinceReset: true}); s.Trades != 1 || s.BeforeReset != 0 {
		t.Errorf("since the reset: %+v", s)
	}
}

// run makes trades an hour apart by f, held for ten minutes unless f says otherwise.
func run(n int, f func(i int, t *Trade)) []Trade {
	out := make([]Trade, n)
	for i := range out {
		out[i] = closed(fmt.Sprint("t", i), float64(i*60), 10, 0)
		f(i, &out[i])
	}
	return out
}

func pattern(t *testing.T, id string, ts []Trade) Pattern {
	t.Helper()
	picked := map[string]bool{}
	for _, x := range ts {
		picked[x.ID] = true
	}
	all := patterns(ts, picked)
	i := slices.IndexFunc(all, func(p Pattern) bool { return p.ID == id })
	if i < 0 {
		t.Fatal("no pattern", id)
	}
	if p := all[i]; p.Title == "" || len(p.Evidence) == 0 || p.Trades == nil || p.Verdict != "clear" && p.Tone != "neutral" || p.Verdict == "clear" && p.Tone == "neutral" {
		t.Errorf("%s: %+v", id, p)
	}
	return all[i]
}

func TestPatterns(t *testing.T) {
	mixed := func(i int, x *Trade) { x.Pnl = []float64{10, -10}[i%2] } // so every trade follows the other kind
	size := func(afterLoss, afterWin float64) func(int, *Trade) {
		return func(i int, x *Trade) {
			mixed(i, x)
			x.Notional = []float64{afterLoss, afterWin}[i%2] + float64(i%5)
		}
	}
	slow := func(loser, winner float64) func(int, *Trade) {
		return func(i int, x *Trade) {
			mixed(i, x)
			x.HoldSec = int64([]float64{winner, loser}[i%2]*60) + int64(i%7)
		}
	}
	for name, c := range map[string]struct {
		id            string
		trades        []Trade
		verdict, tone string
		says          string
	}{
		"too few to say":     {"size_after_loss", run(12, size(300, 100)), "early", "neutral", "Needs 10 trades of each kind"},
		"bigger after loss":  {"size_after_loss", run(40, size(200, 100)), "clear", "bad", "2.0 times the size"},
		"smaller after loss": {"size_after_loss", run(40, size(100, 200)), "clear", "good", "0.5 times the size"},
		"same size":          {"size_after_loss", run(40, size(100, 100)), "unclear", "neutral", ""},
		"losers held on to":  {"cut_winners", run(40, slow(300, 30)), "clear", "bad", "held longer than 5h 0m"},
		"winners given time": {"cut_winners", run(40, slow(30, 300)), "clear", "good", ""},
		"no losers yet":      {"cut_winners", run(40, func(_ int, x *Trade) { x.Pnl = 5 }), "early", "neutral", "So far there are 40 and 0"},
		"patient":            {"quick_reentry", run(40, mixed), "clear", "good", "0 of your 40 trades"},
		"stops left alone":   {"moved_stops", run(30, func(_ int, x *Trade) { x.Stop, x.StopFrom = new(90.0), "order" }), "clear", "good", "0 of 30 trades"},
		"stops moved": {"moved_stops", run(30, func(i int, x *Trade) {
			x.Stop, x.StopFrom = new(90.0), "order"
			if i%3 == 0 {
				x.StopMoves.Further = 1
			}
		}), "clear", "bad", "10 of 30 trades"},
		"one slip": {"moved_stops", run(30, func(i int, x *Trade) {
			x.Stop, x.StopFrom = new(90.0), "order"
			if i == 3 {
				x.StopMoves.Removed = 1
			}
		}), "unclear", "neutral", "1 of 30 trades"},
		"no stops":               {"no_stop", run(30, func(int, *Trade) {}), "clear", "bad", "30 of 30 trades never had a stop"},
		"stops not known":        {"no_stop", run(30, func(_ int, x *Trade) { x.StopsKnown = false }), "early", "neutral", "0 of 0 trades"},
		"an autopilot's, not me": {"no_stop", run(30, func(_ int, x *Trade) { x.Source = "autopilot" }), "early", "neutral", "0 of 0 trades"},
	} {
		p := pattern(t, c.id, c.trades)
		if p.Verdict != c.verdict || p.Tone != c.tone || !strings.Contains(strings.Join(p.Evidence, " "), c.says) {
			t.Errorf("%s: %+v", name, p)
		}
	}
}

func TestQuickReentry(t *testing.T) {
	// A loss, a trade 5 minutes after it that loses more, then an hour's rest and a win.
	var ts []Trade
	for i := range 15 {
		m := float64(i * 300)
		ts = append(ts, closed(fmt.Sprint("l", i), m, 10, -5-float64(i%3)), closed(fmt.Sprint("q", i), m+15, 10, -40-float64(i%4)), closed(fmt.Sprint("w", i), m+120, 10, 20+float64(i%5)))
	}
	p := pattern(t, "quick_reentry", ts)
	if p.Verdict != "clear" || p.Tone != "bad" || p.N != 45 || !strings.HasPrefix(p.Evidence[0], "15 of your 45 trades opened within 30 minutes") || p.Trades[0] != "q14" || len(p.Trades) != 5 {
		t.Errorf("%+v", p)
	}
	flag(ts)
	if !slices.Contains(ts[1].Flags, flagAfterLoss) || slices.Contains(ts[2].Flags, flagAfterLoss) || !slices.Contains(ts[0].Flags, flagNoStop) {
		t.Errorf("flags %v %v %v", ts[0].Flags, ts[1].Flags, ts[2].Flags)
	}
}

func TestFlagsNeedAFact(t *testing.T) {
	ts := run(7, func(i int, x *Trade) { x.Stop, x.StopFrom = new(90.0), "order" })
	ts[6].Notional = 250
	ts[5].Pnl, ts[5].Exit = -10, new(90.0)
	ts[5].Excursion = ts[5].excursion(112, 88, "15m")
	ts[4].Pnl, ts[4].Exit = -10, new(90.0)
	ts[4].Excursion = ts[4].excursion(104, 88, "15m")
	ts[3].StopFrom = "plan" // written in the journal, never set on the position
	flag(ts)
	for i, want := range [][]string{{}, {}, {}, {flagNoStop}, {}, {flagGaveBack}, {flagOversized}} {
		if !slices.Equal(ts[i].Flags, want) {
			t.Errorf("trade %d: %v, want %v", i, ts[i].Flags, want)
		}
	}
}

func TestWords(t *testing.T) {
	for got, want := range map[string]string{usd(-1204.4): "-$1,204", usd(12.345): "$12.35", usd(-0.001): "$0.00", usd(1234567): "$1,234,567", usd(999.999): "$1,000.00",
		held(59): "under a minute", held(3600 * 26): "1d 2h", held(7800): "2h 10m", num(9.96): "10.0", num(24.4): "24"} {
		if got != want {
			t.Errorf("%q, want %q", got, want)
		}
	}
}
