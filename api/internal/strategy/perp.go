package strategy

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/vincenttanjaya/Foretrade/api/internal/market"
	"github.com/vincenttanjaya/Foretrade/api/internal/paper"
)

// Backtests under perp exchange rules: the same rules and bars, traded with
// borrowed money. The margin arithmetic is the holding planner's and the perp
// account's (paper.PerpMargin), so one set of terms liquidates everywhere.

// PerpOptions is what a leveraged backtest asks for (contract PerpOptions).
// The zero value of every field but Leverage picks its default.
type PerpOptions struct {
	Leverage    int      `json:"leverage"`    // one above the contract's cap is lowered to it
	MarginPct   float64  `json:"marginPct"`   // percent of equity posted per trade; 0 = the spec's positionPct
	Mode        string   `json:"mode"`        // isolated (default): the posted margin stands behind the trade. cross: the whole account does
	FeePct      *float64 `json:"feePct"`      // taker, per side; nil = the venue's
	SlippageBps *float64 `json:"slippageBps"` // per fill; nil = the paper engine's 2
	FundingPct  *float64 `json:"fundingPct"`  // per 8 hours, where no settled rate is known; nil = the known ones' average, else the venue's base rate
	AccountUSD  float64  `json:"accountUsd"`  // the account at the start, which decides the margin tier; 0 = 10,000
}

// PerpReport is the leveraged part of a backtest (contract PerpReport).
type PerpReport struct {
	Leverage    int     `json:"leverage"` // as used
	MaxLeverage int     `json:"maxLeverage"`
	MarginPct   float64 `json:"marginPct"`
	Mode        string  `json:"mode"`
	FeePct      float64 `json:"feePct"`
	SlippageBps float64 `json:"slippageBps"`
	AccountUSD  float64 `json:"accountUsd"`
	Venue       string  `json:"venue"`       // whose margin terms
	TermsListed bool    `json:"termsListed"` // false: it has no such contract, and its terms for large US stocks stand in
	TermsAsOf   string  `json:"termsAsOf"`
	// LiquidationMovePct is how far price has to go against a long opened with
	// the starting account before it is liquidated; 0 = it never is.
	LiquidationMovePct float64 `json:"liquidationMovePct"`
	Liquidations       int     `json:"liquidations"`
	FundingPct         float64 `json:"fundingPct"` // net, in percent of the starting equity; < 0 = paid
	FeesPct            float64 `json:"feesPct"`
	// WorstDrawdownPct counts the lows inside bars; metrics.maxDrawdownPct only sees closes.
	WorstDrawdownPct float64         `json:"worstDrawdownPct"`
	EndUSD           float64         `json:"endUsd"`
	Funding          FundingBasis    `json:"funding"`
	Levels           []LeverageLevel `json:"levels"` // ascending: 1, 3, 5, 10, 20 and the one asked for
	Read             []string        `json:"read"`   // what it comes to, in plain sentences
	Notes            []string        `json:"notes"`  // what the figures rest on
}

// FundingBasis says where the funding of the window came from.
type FundingBasis struct {
	SettledPct     float64  `json:"settledPct"`     // share of the window's hours with a rate a venue settled
	Sources        []string `json:"sources"`        // whose, newest hours first
	AssumedRatePct float64  `json:"assumedRatePct"` // per 8 hours, on the other hours
	AssumedFrom    string   `json:"assumedFrom"`    // yours | average | base
}

// LeverageLevel is the same strategy at one leverage.
type LeverageLevel struct {
	Leverage         int     `json:"leverage"`
	Allowed          bool    `json:"allowed"` // false: above the contract's cap; the figures are zero
	TotalReturnPct   float64 `json:"totalReturnPct"`
	WorstDrawdownPct float64 `json:"worstDrawdownPct"`
	Liquidations     int     `json:"liquidations"`
	Trades           int     `json:"trades"`
	FundingPct       float64 `json:"fundingPct"`
	FeesPct          float64 `json:"feesPct"`
	// Buying at the start with the same margin and leverage, and holding.
	HoldReturnPct  float64 `json:"holdReturnPct"`
	HoldLiquidated bool    `json:"holdLiquidated"`
}

var leverageLevels = []int{1, 3, 5, 10, 20}

const (
	defaultAccountUSD = 10_000
	minOrderUSD       = 10 // the paper engine's too
	wipedOutPct       = 95 // an account that lost this much is called lost
	maxLeverageAsked  = 200
)

func (o *PerpOptions) validate() error {
	in := func(p *float64, lo, hi float64) bool { return p == nil || *p >= lo && *p <= hi } // false for NaN
	switch {
	case o.Leverage < 1 || o.Leverage > maxLeverageAsked:
		return errors.New("leverage must be a whole number from 1 to 200.")
	case o.MarginPct != 0 && !(o.MarginPct >= 1 && o.MarginPct <= 100):
		return errors.New("marginPct must be 1 to 100.")
	case !slices.Contains([]string{"", "isolated", "cross"}, o.Mode):
		return errors.New("mode must be isolated or cross.")
	case !in(o.FeePct, 0, 1):
		return errors.New("feePct must be 0 to 1.")
	case !in(o.SlippageBps, 0, 200):
		return errors.New("slippageBps must be 0 to 200.")
	case !in(o.FundingPct, -2, 2):
		return errors.New("fundingPct must be -2 to 2 per 8 hours.")
	case o.AccountUSD != 0 && !(o.AccountUSD >= 100 && o.AccountUSD <= 10_000_000):
		return errors.New("accountUsd must be 100 to 10,000,000.")
	}
	return nil
}

// on is validate, and that symbol has a perpetual to borrow against.
func (o *PerpOptions) on(symbol string) error {
	if info, _ := market.Lookup(symbol); info.QuoteFeed() {
		return fmt.Errorf("%s has no perpetual here, so leverage can't be tested on it. Its plain backtest still works.", info.Symbol)
	}
	return o.validate()
}

// perp is the exchange's rules for one run.
type perp struct {
	terms    paper.PerpMargin // its FeeRate is the run's taker fee
	leverage int
	share    float64 // of equity, posted as initial margin per trade
	cross    bool
	slip     float64
	usd      float64   // dollars per point of equity: the margin tiers are in dollars
	funding  []float64 // by bar: what one unit held long through it pays, in price; < 0 = receives
}

// open sizes an order at price from equity cash: the units, and the margin
// behind them. Zero units when it would be under the smallest order.
func (p *perp) open(cash, price float64) (units, margin float64) {
	equity := cash * p.usd
	value := min(p.terms.Carries(equity*p.share, p.leverage), p.terms.Tiers[len(p.terms.Tiers)-1].UpTo)
	// The fee and the slippage come out of the same equity, so a trade that posts all of it is a little smaller.
	fits := func(v float64) bool {
		return p.terms.Initial(v, p.leverage)+v*(p.terms.FeeRate+p.slip) <= equity
	}
	if !fits(value) {
		lo, hi := 0.0, value
		for range 50 {
			if mid := (lo + hi) / 2; fits(mid) {
				lo = mid
			} else {
				hi = mid
			}
		}
		value = lo
	}
	if value < minOrderUSD {
		return 0, 0
	}
	margin = p.terms.Initial(value, p.leverage) / p.usd
	if p.cross {
		margin = cash - value/p.usd*p.terms.FeeRate
	}
	return value / p.usd / price, margin
}

// liquidation is the price at which a position of qty (signed) with margin
// behind it at entry is liquidated; 0 when none does, and under the plain engine.
func (p *perp) liquidation(margin, qty, entry float64) float64 {
	if p == nil {
		return 0
	}
	if q := p.terms.LiquidationPrice(margin*p.usd, qty*p.usd, entry); q != nil {
		return *q
	}
	return 0
}

func (p *perp) pays(i int) float64 {
	if p.funding == nil {
		return 0
	}
	return p.funding[i]
}

func (p perp) at(leverage int) *perp { p.leverage = leverage; return &p }

// holdOnce buys at the first open and never sells.
type holdOnce struct{ start int }

func (h holdOnce) next(side, i int) int {
	if i == h.start {
		return 1
	}
	return side
}

// barFunding is what one unit held long through each bar pays: a venue charges
// the hours after the bar's open up to the next one's, on the price then,
// which lies on the line from the bar's open to its close.
func barFunding(candles []market.Candle, sec int64, rate func(hour int64) float64) []float64 {
	out := make([]float64, len(candles))
	for i, c := range candles {
		end := c.T + sec
		if i+1 < len(candles) {
			end = max(end, candles[i+1].T) // no bar for a while, but the hours were charged
		}
		for h := (c.T/3600 + 1) * 3600; h <= end; h += 3600 {
			px := c.O + (c.C-c.O)*min(float64(h-c.T)/float64(sec), 1)
			out[i] += rate(h) * px
		}
	}
	return out
}

// PerpBacktest runs s over closed candles under o and the venue's terms, with
// rates the settled hourly funding by unix hour. It is Backtest with leverage:
// signals on the close, fills at the next open, stop before target. What a
// position adds: funding every hour; and liquidation once a bar's low (a
// short's high) reaches the price where its margin falls to the maintenance
// margin, before a target of the same bar and before a stop that lies beyond it.
func PerpBacktest(s Spec, candles []market.Candle, o PerpOptions, terms paper.PerpMargin, listed bool, rates Rates) (Result, error) {
	return perpBacktest(s, candles, nil, o, terms, listed, rates, leverageLevels)
}

// perpRules are o as the venue applies it to a run over candles[start:]: the
// engine's rules, and the report they are described in.
func perpRules(s Spec, candles []market.Candle, start int, o PerpOptions, terms paper.PerpMargin, listed bool, rates Rates) (perp, *PerpReport) {
	rep := &PerpReport{Leverage: min(o.Leverage, terms.MaxLeverage), MaxLeverage: terms.MaxLeverage, MarginPct: o.MarginPct, Mode: o.Mode,
		FeePct: terms.FeeRate * 100, SlippageBps: paper.Slippage * 10_000, AccountUSD: o.AccountUSD,
		Venue: terms.Venue, TermsListed: listed, TermsAsOf: terms.AsOf}
	if rep.MarginPct == 0 {
		rep.MarginPct = s.PositionPct
	}
	if rep.Mode == "" {
		rep.Mode = "isolated"
	}
	if o.FeePct != nil {
		rep.FeePct = *o.FeePct
	}
	if o.SlippageBps != nil {
		rep.SlippageBps = *o.SlippageBps
	}
	if rep.AccountUSD == 0 {
		rep.AccountUSD = defaultAccountUSD
	}
	terms.FeeRate = rep.FeePct / 100
	rate, basis := rates.over(candles[start].T, candles[len(candles)-1].T+market.BarSeconds(s.Interval), terms, o.FundingPct)
	rep.Funding = basis
	p := perp{terms: terms, leverage: rep.Leverage, share: rep.MarginPct / 100, cross: rep.Mode == "cross",
		slip: rep.SlippageBps / 10_000, usd: rep.AccountUSD / 100, funding: barFunding(candles, market.BarSeconds(s.Interval), rate)}

	if units, margin := p.open(100, 100); units > 0 {
		if q := p.liquidation(margin, units, 100); q > 0 {
			rep.LiquidationMovePct = round2(100 - q)
		}
	}

	return p, rep
}

// perpBacktest is PerpBacktest with its table at levels; none leaves out the table and the text.
func perpBacktest(s Spec, candles []market.Candle, others Others, o PerpOptions, terms paper.PerpMargin, listed bool, rates Rates, levels []int) (Result, error) {
	if err := o.validate(); err != nil {
		return Result{}, err
	}
	ev := newEvaluatorWith(s, candles, others)
	sig := ev.signals(s)
	start, err := ev.start(s, 0)
	if err != nil {
		return Result{}, err
	}
	p, rep := perpRules(s, candles, start, o, terms, listed, rates)
	terms = p.terms
	run := simulate(s, candles, sig, start, &p)
	res := run.result(s, candles[start:])
	end := run.equity[len(run.equity)-1]
	rep.Liquidations, rep.FundingPct, rep.FeesPct = run.liquidations, round2(run.funding), round2(run.fees)
	rep.WorstDrawdownPct, rep.EndUSD = round2(run.worstPct), round2(end*p.usd)

	res.Perp = rep
	if len(levels) == 0 {
		return res, nil
	}
	held := Spec{Symbol: s.Symbol, Interval: s.Interval} // no stop, no target
	levels = slices.Clone(levels)
	if i, found := slices.BinarySearch(levels, rep.Leverage); !found {
		levels = slices.Insert(levels, i, rep.Leverage)
	}
	for _, l := range levels {
		row := LeverageLevel{Leverage: l, Allowed: l <= terms.MaxLeverage}
		if row.Allowed {
			x, h := run, simulate(held, candles, holdOnce{start}, start, p.at(l))
			if l != rep.Leverage {
				x = simulate(s, candles, sig, start, p.at(l))
			}
			row.TotalReturnPct, row.WorstDrawdownPct = round2(x.equity[len(x.equity)-1]-100), round2(x.worstPct)
			row.Liquidations, row.Trades, row.FundingPct, row.FeesPct = x.liquidations, len(x.trades), round2(x.funding), round2(x.fees)
			row.HoldReturnPct, row.HoldLiquidated = round2(h.equity[len(h.equity)-1]-100), h.liquidations > 0
		}
		rep.Levels = append(rep.Levels, row)
	}
	rep.Read, rep.Notes = rep.read(s, res.Metrics), rep.notes(s, o)
	return res, nil
}

func (r *PerpReport) level(leverage int) LeverageLevel {
	i := slices.IndexFunc(r.Levels, func(l LeverageLevel) bool { return l.Leverage == leverage })
	return r.Levels[i]
}

// read says what the run comes to. Measured figures only: no advice, no forecast.
func (r *PerpReport) read(s Spec, m Metrics) []string {
	if m.Trades == 0 {
		return []string{"The rules never fired in this window, so there is nothing to compare."}
	}
	one, now := r.level(1), r.level(r.Leverage)
	signed := func(x float64) string { return fmt.Sprintf("%+.1f%%", x) }
	var out []string
	first := fmt.Sprintf("At %d× the account ended at %s.", r.Leverage, signed(now.TotalReturnPct))
	switch {
	case now.TotalReturnPct <= -wipedOutPct:
		first = fmt.Sprintf("At %d× the account was lost: it ended at %s.", r.Leverage, signed(now.TotalReturnPct))
	case r.Liquidations == 1:
		first = fmt.Sprintf("At %d× one trade was liquidated and the account ended at %s.", r.Leverage, signed(now.TotalReturnPct))
	case r.Liquidations > 1:
		first = fmt.Sprintf("At %d×, %d of %d trades were liquidated and the account ended at %s.", r.Leverage, r.Liquidations, m.Trades, signed(now.TotalReturnPct))
	}
	out = append(out, first)
	hold := fmt.Sprintf("buying %s and holding it without leverage", s.Symbol)
	if r.Leverage == 1 {
		out = append(out, fmt.Sprintf("Over the same time %s made %s.", hold, signed(m.BuyHoldReturnPct)))
	} else {
		out = append(out, fmt.Sprintf("The same trades at 1× ended at %s, and %s at %s.", signed(one.TotalReturnPct), hold, signed(m.BuyHoldReturnPct)))
	}
	if r.Leverage > 1 && now.TotalReturnPct < one.TotalReturnPct {
		out = append(out, fmt.Sprintf("Leverage made it worse: the extra borrowing at %d× cost more than it earned.", r.Leverage))
	} else if r.Leverage > 1 && r.WorstDrawdownPct >= 50 {
		out = append(out, fmt.Sprintf("On the way it was %.0f%% below its high at one point. Few people sit through that.", r.WorstDrawdownPct))
	}
	if move := r.LiquidationMovePct; move > 0 {
		line := fmt.Sprintf("A move of about %.1f%% against a new position liquidates it", move)
		if s.StopLossPct >= move {
			line += fmt.Sprintf(", so the %.4g%% stop never gets its turn", s.StopLossPct)
		}
		out = append(out, line+".")
	}
	if m.Trades < 30 {
		out = append(out, fmt.Sprintf("That is %s: too few to expect the same again.", plural(m.Trades, "trade")))
	}
	return out
}

func plural(n int, word string) string {
	if n == 1 {
		return "1 " + word
	}
	return fmt.Sprintf("%d %ss", n, word)
}

func (r *PerpReport) notes(s Spec, o PerpOptions) []string {
	var notes []string
	if o.Leverage > r.MaxLeverage {
		notes = append(notes, fmt.Sprintf("%s allows at most %d× on %s, so %d× was lowered to it.", r.Venue, r.MaxLeverage, s.Symbol, o.Leverage))
	}
	if r.TermsListed {
		notes = append(notes, fmt.Sprintf("Margin: %s's terms for %s of %s. Another exchange, Binance included, can ask for more or less.", r.Venue, s.Symbol, r.TermsAsOf))
	} else {
		notes = append(notes, fmt.Sprintf("%s has no %s contract, so its terms for large US stocks stand in. The exchange you use may ask for more.", r.Venue, s.Symbol))
	}
	notes = append(notes,
		fmt.Sprintf("Each trade posts %.4g%% of the account as margin, starting from $%s. A bigger account gets less leverage on the part of a position above the first margin tier.", r.MarginPct, thousands(r.AccountUSD)),
		"Liquidation is read from each bar's low (a short's high), before a target of the same bar. The position is closed at that price, or at the open after a gap, with slippage and the fee. What is left stays in the account; an exchange can keep it.")
	f := r.Funding
	assumed := map[string]string{"yours": "the rate you set", "average": "the average of the settled ones", "base": r.Venue + "'s base rate"}[f.AssumedFrom]
	switch {
	case f.SettledPct >= 99.95:
		notes = append(notes, fmt.Sprintf("Funding: the hourly rates %s settled.", joinAnd(f.Sources)))
	case f.SettledPct > 0:
		notes = append(notes, fmt.Sprintf("Funding: for %.0f%% of the hours the rates %s settled; the rest is assumed at %s, %.4g%% per 8 hours.", f.SettledPct, joinAnd(f.Sources), assumed, f.AssumedRatePct))
	default:
		notes = append(notes, fmt.Sprintf("Funding is assumed: no settled rates could be read for this time, so %s stands in, %.4g%% per 8 hours.", assumed, f.AssumedRatePct))
	}
	return notes
}

func joinAnd(l []string) string {
	switch len(l) {
	case 0:
		return ""
	case 1:
		return l[0]
	}
	return l[0] + " and " + l[1]
}

func thousands(x float64) string {
	t := fmt.Sprintf("%.0f", x)
	for i := len(t) - 3; i > 0; i -= 3 {
		t = t[:i] + "," + t[i:]
	}
	return t
}

// perpEngine is what backtests s's market under o on candles: at levels, or without their table.
func (h *handler) perpEngine(ctx context.Context, symbol, interval string, candles []market.Candle, others Others, o PerpOptions) (func(s Spec, levels []int) (Result, error), error) {
	var rates Rates
	if n := len(candles); n > 0 {
		rates = h.funding.read(ctx, h.d.Market, symbol, time.Unix(candles[0].T, 0), time.Unix(candles[n-1].T+market.BarSeconds(interval), 0))
	}
	terms, listed := paper.PopdexMargin(symbol)
	return func(s Spec, levels []int) (Result, error) {
		return perpBacktest(s, candles, others, o, terms, listed, rates, levels)
	}, ctx.Err()
}
