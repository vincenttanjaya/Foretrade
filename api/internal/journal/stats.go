package journal

import (
	"cmp"
	"context"
	"math"
	"math/rand/v2"
	"slices"
	"strconv"
	"time"
)

// MinTrades is the sample below which a figure is shown as a range and called too early to judge.
const MinTrades = 20

// Range is a figure with the 95% range the sample leaves open.
type Range struct {
	Value float64  `json:"value"`
	Low   *float64 `json:"low"` // null with fewer than minRange trades: no range would be honest
	High  *float64 `json:"high"`
	N     int      `json:"n"`
}

// Summary is the headline figures of a set of closed round trips.
type Summary struct {
	Trades         int       `json:"trades"`
	Early          bool      `json:"early"` // fewer than MinTrades: ranges, no verdicts
	Wins           int       `json:"wins"`
	Losses         int       `json:"losses"`  // the rest ended at exactly zero
	WinRate        *Range    `json:"winRate"` // percent, Wilson; null without trades, like what follows
	Pnl            float64   `json:"pnl"`
	AvgWin         *float64  `json:"avgWin"`
	AvgLoss        *float64  `json:"avgLoss"`      // negative
	Expectancy     *Range    `json:"expectancy"`   // mean P&L per trade in USD, bootstrap
	ExpectancyR    *Range    `json:"expectancyR"`  // the same in units of the first risk, over trades that had one
	ProfitFactor   *float64  `json:"profitFactor"` // won / lost; null without a loss
	Drawdown       *Drawdown `json:"drawdown"`     // null when the total never fell
	Fees           float64   `json:"fees"`
	Funding        float64   `json:"funding"`     // < 0 = paid
	GrossProfit    float64   `json:"grossProfit"` // of the trades that made money before costs
	FeesPct        *float64  `json:"feesPct"`     // of gross profit
	FundingPct     *float64  `json:"fundingPct"`  // of gross profit, > 0 = paid
	Best           *Mark     `json:"best"`
	Worst          *Mark     `json:"worst"`
	PnlWithoutBest *float64  `json:"pnlWithoutBest"` // one trade can carry a whole record
}

// Mark points at one trade.
type Mark struct {
	ID     string  `json:"id"`
	Symbol string  `json:"symbol"`
	Pnl    float64 `json:"pnl"`
}

// Drawdown is the largest fall of the running total from its highest point (zero at the start), trade by trade.
type Drawdown struct {
	Usd       float64   `json:"usd"` // > 0
	From      time.Time `json:"from"`
	To        time.Time `json:"to"`
	Recovered bool      `json:"recovered"`
}

// Group is one way of splitting the trades.
type Group struct {
	By   string `json:"by"` // symbol, setup, side, weekday, hour, hold, leverage, source, rating, feeling, mistake or exit
	Rows []Row  `json:"rows"`
}

// Row is one part of a Group.
type Row struct {
	Key        string   `json:"key"`
	Trades     int      `json:"trades"`
	Early      bool     `json:"early"`
	WinRate    Range    `json:"winRate"`
	Pnl        float64  `json:"pnl"`
	Expectancy Range    `json:"expectancy"`
	AvgR       *float64 `json:"avgR"`
	RTrades    int      `json:"rTrades"`
}

// Day is one calendar day of closed trades: a trade's whole result falls on the day it closed.
type Day struct {
	Date   string  `json:"date"`
	Pnl    float64 `json:"pnl"`
	Trades int     `json:"trades"`
	Wins   int     `json:"wins"`
}

// Stats is everything measured about the trades a Filter picks.
type Stats struct {
	Account string `json:"account"`
	Zone    string `json:"zone"`
	Summary
	Open        int `json:"open"`        // of the filter's trades, not in any figure here
	CutByReset  int `json:"cutByReset"`  // still open at a paper reset, so without a result
	BeforeReset int `json:"beforeReset"` // of Trades, in paper accounts reset since
	Skipped     int `json:"skipped"`     // fills that closed something older than the history at hand
	Partial     int `json:"partial"`     // no longer open, but without a known result: some of their fills are missing
	// Of Trades, in a real account: those some costs of which are not known, and those nobody can say are whole.
	FeesMissing    int       `json:"feesMissing"`
	FundingMissing int       `json:"fundingMissing"`
	Unverified     int       `json:"unverified"`
	Accounts       []Account `json:"accounts"` // the real accounts read, and how far; empty for paper
	Groups         []Group   `json:"groups"`
	Patterns       []Pattern `json:"patterns"`
	Daily          []Day     `json:"daily"`

	Sure Calibration `json:"sure"` // how sure the user was against what happened (sure.go)
}

// Stats measures the round trips f picks. f.Status is ignored: only closed ones have a result.
func (s *Service) Stats(ctx context.Context, userID string, f Filter) (Stats, error) {
	h, err := s.load(ctx, userID, f.account())
	if err != nil {
		return Stats{}, err
	}
	return h.stats(f), nil
}

func (h *history) stats(f Filter) Stats {
	f.Status, f.Limit = "", 0
	zone := f.zone()
	out := Stats{Account: h.account, Zone: zone.String(), Skipped: h.skipped, Accounts: append([]Account{}, h.sources...)}
	picked := map[string]bool{}
	var closed []Trade
	for _, t := range h.pick(f) {
		switch t.Status {
		case "open":
			out.Open++
		case "reset":
			out.CutByReset++
		case "partial":
			out.Partial++
		default:
			if t.BeforeReset {
				out.BeforeReset++
			}
			if h.account == Real {
				out.FeesMissing += btoi(t.FeesMissing)
				out.FundingMissing += btoi(t.FundingMissing)
				out.Unverified += btoi(t.unverified)
			}
			closed = append(closed, t)
			picked[t.ID] = true
		}
	}
	slices.Reverse(closed) // as they closed
	out.Summary = summarize(closed)
	out.Groups = groups(closed, zone)
	out.Patterns = patterns(h.trades, picked)
	out.Daily = daily(closed, zone)
	out.Sure = calibrate(h.pick(f))
	return out
}

func btoi(b bool) int {
	if b {
		return 1
	}
	return 0
}

// summarize takes closed trades in closing order.
func summarize(closed []Trade) Summary {
	s := Summary{Trades: len(closed), Early: len(closed) < MinTrades}
	if len(closed) == 0 {
		return s
	}
	pnls := make([]float64, len(closed))
	var rs []float64
	won, lost := 0.0, 0.0
	peak, total, peakAt := 0.0, 0.0, closed[0].OpenedAt
	best, worst := &closed[0], &closed[0]
	for i := range closed {
		t := &closed[i]
		pnls[i] = t.Pnl
		if t.R != nil {
			rs = append(rs, *t.R)
		}
		switch {
		case t.Pnl > 0:
			s.Wins++
			won += t.Pnl
		case t.Pnl < 0:
			s.Losses++
			lost -= t.Pnl
		}
		s.Fees += t.Fees
		s.Funding += t.Funding
		s.GrossProfit += max(t.Gross, 0)
		if t.Pnl > best.Pnl {
			best = t
		}
		if t.Pnl < worst.Pnl {
			worst = t
		}
		if total += t.Pnl; total >= peak {
			peak, peakAt = total, *t.ClosedAt
			if s.Drawdown != nil {
				s.Drawdown.Recovered = true
			}
		} else if fall := peak - total; s.Drawdown == nil || fall > s.Drawdown.Usd {
			s.Drawdown = &Drawdown{Usd: fall, From: peakAt, To: *t.ClosedAt}
		}
	}
	s.Pnl = total
	s.WinRate = new(winRate(s.Wins, len(closed)))
	s.Expectancy = new(meanRange(pnls, resamples))
	if len(rs) > 0 {
		s.ExpectancyR = new(meanRange(rs, resamples))
	}
	if s.Wins > 0 {
		s.AvgWin = new(won / float64(s.Wins))
		s.Best = &Mark{best.ID, best.Symbol, best.Pnl}
		s.PnlWithoutBest = new(total - best.Pnl)
	}
	if s.Losses > 0 {
		s.AvgLoss = new(-lost / float64(s.Losses))
		s.ProfitFactor = new(won / lost)
		s.Worst = &Mark{worst.ID, worst.Symbol, worst.Pnl}
	}
	if s.GrossProfit > 0 {
		s.FeesPct, s.FundingPct = new(s.Fees/s.GrossProfit*100), new(-s.Funding/s.GrossProfit*100)
	}
	return s
}

const (
	resamples      = 2000
	resamplesGroup = 600  // per row: there are many
	minRange       = 5    // a bootstrap of fewer values says little more than the values
	maxResampled   = 1000 // past this the mean is normal enough
)

// winRate is wins of n in percent with its 95% Wilson interval.
func winRate(wins, n int) Range {
	low, high := wilson(wins, n)
	return Range{Value: float64(wins) / float64(n) * 100, Low: new(low * 100), High: new(high * 100), N: n}
}

// wilson is the 95% Wilson score interval of k of n, as fractions.
func wilson(k, n int) (low, high float64) {
	if n == 0 {
		return 0, 1
	}
	const z = 1.959964
	p, m := float64(k)/float64(n), float64(n)
	mid := p + z*z/(2*m)
	half := z * math.Sqrt(p*(1-p)/m+z*z/(4*m*m))
	den := 1 + z*z/m
	return max((mid-half)/den, 0), min((mid+half)/den, 1)
}

func mean(xs []float64) float64 {
	sum := 0.0
	for _, x := range xs {
		sum += x
	}
	return sum / float64(len(xs))
}

// meanRange is the mean of xs with its 95% bootstrap range (normal for a large sample).
func meanRange(xs []float64, times int) Range {
	r := Range{Value: mean(xs), N: len(xs)}
	switch {
	case len(xs) < minRange:
	case len(xs) > maxResampled:
		ss := 0.0
		for _, x := range xs {
			ss += (x - r.Value) * (x - r.Value)
		}
		half := 1.959964 * math.Sqrt(ss/float64(len(xs)-1)/float64(len(xs)))
		r.Low, r.High = new(r.Value-half), new(r.Value+half)
	default:
		low, high := bootstrap(times, func(rng *rand.Rand) float64 { return mean(resample(rng, xs)) })
		r.Low, r.High = &low, &high
	}
	return r
}

// bootstrap is the 95% percentile range of draw over times resamples. The seed is fixed: the same trades always show
// the same range.
// ponytail: plain percentiles run a little narrow for small or lopsided samples; BCa corrects that if it ever matters.
func bootstrap(times int, draw func(*rand.Rand) float64) (low, high float64) {
	rng := rand.New(rand.NewPCG(20, 26))
	vals := make([]float64, times)
	for i := range vals {
		vals[i] = draw(rng)
	}
	slices.Sort(vals)
	return vals[times*25/1000], vals[times-1-times*25/1000]
}

func resample(rng *rand.Rand, xs []float64) []float64 {
	out := make([]float64, len(xs))
	for i := range out {
		out[i] = xs[rng.IntN(len(xs))]
	}
	return out
}

func daily(closed []Trade, zone *time.Location) []Day {
	out := []Day{}
	for i := range closed {
		date := closed[i].ClosedAt.In(zone).Format(time.DateOnly)
		if len(out) == 0 || out[len(out)-1].Date != date {
			out = append(out, Day{Date: date})
		}
		d := &out[len(out)-1]
		d.Pnl += closed[i].Pnl
		d.Trades++
		if closed[i].Pnl > 0 {
			d.Wins++
		}
	}
	return out
}

// grouping is one split: the keys a trade belongs to, and the keys' order (nil: most trades first).
type grouping struct {
	by    string
	keys  func(t *Trade, zone *time.Location) []string
	order []string
}

func one(key func(t *Trade) string) func(*Trade, *time.Location) []string {
	return func(t *Trade, _ *time.Location) []string { return []string{key(t)} }
}

func noted(pick func(n *Note) string) func(*Trade, *time.Location) []string {
	return one(func(t *Trade) string {
		if t.Note == nil {
			return NoSetup
		}
		return cmp.Or(pick(t.Note), NoSetup)
	})
}

var groupings = []grouping{
	{"setup", noted(func(n *Note) string { return n.Setup }), nil},
	{"symbol", one(func(t *Trade) string { return t.Symbol }), nil},
	{"side", one(func(t *Trade) string { return t.Side }), []string{"long", "short"}},
	{"source", one(sourceGroup), nil},
	{"weekday", func(t *Trade, z *time.Location) []string { return []string{t.OpenedAt.In(z).Weekday().String()} },
		[]string{"Monday", "Tuesday", "Wednesday", "Thursday", "Friday", "Saturday", "Sunday"}},
	{"hour", func(t *Trade, z *time.Location) []string { return []string{strconv.Itoa(t.OpenedAt.In(z).Hour())} }, hours()},
	{"hold", one(holdBucket), []string{"<15m", "15m-1h", "1h-4h", "4h-1d", "1d-3d", "3d-7d", ">7d"}},
	{"leverage", one(leverageBucket), []string{"1x", "2x-5x", "6x-10x", "11x-20x", ">20x", NoSetup}},
	{"rating", noted(func(n *Note) string { return n.Rating }), []string{"good", "ok", "poor", NoSetup}},
	{"feeling", noted(func(n *Note) string { return n.Feeling }), append(slices.Clone(Feelings), NoSetup)},
	{"mistake", func(t *Trade, _ *time.Location) []string { // a trade counts under each of its mistakes
		if t.Note == nil || len(t.Note.Mistakes) == 0 {
			return []string{NoSetup}
		}
		return t.Note.Mistakes
	}, append(slices.Clone(Mistakes), NoSetup)},
	{"exit", one(exitGroup), nil},
}

func hours() []string {
	out := make([]string, 24)
	for i := range out {
		out[i] = strconv.Itoa(i)
	}
	return out
}

func holdBucket(t *Trade) string {
	switch h := time.Duration(t.HoldSec) * time.Second; {
	case h < 15*time.Minute:
		return "<15m"
	case h < time.Hour:
		return "15m-1h"
	case h < 4*time.Hour:
		return "1h-4h"
	case h < 24*time.Hour:
		return "4h-1d"
	case h < 72*time.Hour:
		return "1d-3d"
	case h < 7*24*time.Hour:
		return "3d-7d"
	}
	return ">7d"
}

func leverageBucket(t *Trade) string {
	switch x := t.Leverage; {
	case x == nil: // the account sets none, or the venue doesn't say
		return NoSetup
	case *x < 2:
		return "1x"
	case *x <= 5:
		return "2x-5x"
	case *x <= 10:
		return "6x-10x"
	case *x <= 20:
		return "11x-20x"
	}
	return ">20x"
}

// exitGroup is what closed the trade.
func exitGroup(t *Trade) string {
	switch t.ExitSource {
	case "stop_loss", "trailing_stop", "break_even", "take_profit", "liquidation", "exchange", "stop_order", "adl", "delisting":
		return t.ExitSource
	case "manual", "copilot", "agent":
		return "hand"
	case "":
		return NoSetup
	}
	return "automation"
}

func groups(closed []Trade, zone *time.Location) []Group {
	out := []Group{}
	for _, g := range groupings {
		parts := map[string][]*Trade{}
		for i := range closed {
			for _, key := range g.keys(&closed[i], zone) {
				parts[key] = append(parts[key], &closed[i])
			}
		}
		group := Group{By: g.by, Rows: []Row{}}
		for key, trades := range parts {
			row := Row{Key: key, Trades: len(trades), Early: len(trades) < MinTrades}
			wins, pnls, sumR := 0, make([]float64, len(trades)), 0.0
			for i, t := range trades {
				pnls[i] = t.Pnl
				row.Pnl += t.Pnl
				if t.Pnl > 0 {
					wins++
				}
				if t.R != nil {
					sumR += *t.R
					row.RTrades++
				}
			}
			if row.RTrades > 0 {
				row.AvgR = new(sumR / float64(row.RTrades))
			}
			row.WinRate, row.Expectancy = winRate(wins, len(trades)), meanRange(pnls, resamplesGroup)
			group.Rows = append(group.Rows, row)
		}
		slices.SortFunc(group.Rows, func(a, b Row) int {
			if g.order != nil {
				return cmp.Compare(slices.Index(g.order, a.Key), slices.Index(g.order, b.Key))
			}
			return cmp.Or(cmp.Compare(b.Trades, a.Trades), cmp.Compare(a.Key, b.Key))
		})
		out = append(out, group)
	}
	return out
}
