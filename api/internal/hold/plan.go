package hold

import (
	"context"
	"fmt"
	"math"
	"slices"

	"github.com/vincenttanjaya/Foretrade/api/internal/app"
)

// Ask is what the planner is asked. Zero values take the defaults named.
type Ask struct {
	Symbol   string  `json:"symbol"`
	Side     string  `json:"side"`     // long (default) | short
	Days     int     `json:"days"`     // 60
	Money    float64 `json:"money"`    // what may be lost on this idea, all of it, in USD: 1000
	Exposure float64 `json:"exposure"` // the position wanted; 0 = all Money carries at Leverage
	Leverage int     `json:"leverage"` // the setting: 20, or the contract's cap where that is lower
	Mode     string  `json:"mode"`     // isolated (default) | cross
	Target   float64 `json:"target"`   // the price that proves the thesis; 0 = none given
	Wrong    float64 `json:"wrong"`    // the price that disproves it; 0 = none given
	Steps    int     `json:"steps"`    // of the staged plan: 4
	DownPct  float64 `json:"downPct"`  // how far below its 52-week high the stock must have been; 0 = from today's distance
}

// Setup is the position as asked for.
type Setup struct {
	Exposure  float64 `json:"exposure"`
	Leverage  int     `json:"leverage"` // the setting, at most the contract's cap
	Mode      string  `json:"mode"`
	Money     float64 `json:"money"`
	Behind    float64 `json:"behind"`    // what a loss can use before the liquidation: the isolated margin, or all of Money in cross
	Effective float64 `json:"effective"` // Exposure ÷ Behind: the leverage that decides
	Spare     float64 `json:"spare"`     // Money that does not stand behind the position
	Now       Rung    `json:"now"`       // at Effective, from the starts of Plan.Basis
	// More is the other end of the answer: Extra dollars added to Behind. All
	// of Spare when there is some, else what 95% of the past starts needed.
	More *More `json:"more"`
}

type More struct {
	Extra     float64 `json:"extra"`
	Effective float64 `json:"effective"`
	Rung      Rung    `json:"rung"`
}

// Money needed behind Setup.Exposure for it to outlast SurvivedPct of the past starts.
type Collateral struct {
	Need
	USD float64 `json:"usd"`
}

// Cost is what the holding time takes from Setup.Exposure. Negative = received.
type Cost struct {
	Now     float64 `json:"now"`     // funding over Days at the last settled rate, in USD
	Average float64 `json:"average"` // at the average of the last 30 days
	High    float64 `json:"high"`    // if it stayed at Funding.HighPct throughout
	Fees    float64 `json:"fees"`    // opening and closing
	// BreakEvenPct is the price move that pays Average and Fees.
	BreakEvenPct float64      `json:"breakEvenPct"`
	OfMargin     []MarginCost `json:"ofMargin"` // the same, fees included, in % of the money behind it at each leverage
}

type MarginCost struct {
	Leverage   float64 `json:"leverage"`
	NowPct     float64 `json:"nowPct"`
	AveragePct float64 `json:"averagePct"`
	HighPct    float64 `json:"highPct"`
}

// Outcome is what became of a plan on the past starts of Plan.Basis.
type Outcome struct {
	Days          int     `json:"days"`
	N             int     `json:"n"`
	Separate      int     `json:"separate"`
	SurvivedPct   float64 `json:"survivedPct"` // not liquidated: held to the end, or stopped out
	LowPct        float64 `json:"lowPct"`
	HighPct       float64 `json:"highPct"`
	StoppedPct    float64 `json:"stoppedPct"`
	WonPct        float64 `json:"wonPct"` // ended in profit after costs
	MedianUSD     float64 `json:"medianUsd"`
	WorstUSD      float64 `json:"worstUsd"`
	MedianLossUSD float64 `json:"medianLossUsd"` // of the liquidated ones, 0 when none was
}

// Option is one way to put the thesis on.
type Option struct {
	Key           string   `json:"key"` // all_in | yours | lower | staged | stop | one
	Notional      float64  `json:"notional"`
	Money         float64  `json:"money"` // behind it: also the most it can lose
	Effective     float64  `json:"effective"`
	Leverage      int      `json:"leverage"`      // a setting that carries it on isolated margin with Money
	Liquidation   *float64 `json:"liquidation"`   // the mark today; nil when no price does it
	LiquidatedEnd *float64 `json:"liquidatedEnd"` // after Days of funding at the average rate
	Stop          *float64 `json:"stop"`
	StopLossUSD   *float64 `json:"stopLossUsd"` // lost at Stop, costs included, when it fills there
	Levels        []Level  `json:"levels"`      // the staged plan's purchases, [] otherwise
	CostUSD       float64  `json:"costUsd"`     // average funding over Days and the fees
	CostPct       float64  `json:"costPct"`     // of Money
	// AtTarget is the profit when Target is reached at the end of Days, TwiceAsLong
	// at the end of twice that. A staged plan holds only its first step when the
	// price never falls: AtTargetFull and TwiceAsLongFull are for all steps filled.
	AtTarget        *float64 `json:"atTarget"`
	TwiceAsLong     *float64 `json:"twiceAsLong"`
	AtTargetFull    *float64 `json:"atTargetFull"`
	TwiceAsLongFull *float64 `json:"twiceAsLongFull"`
	Past            Outcome  `json:"past"`
	PastTwice       *Outcome `json:"pastTwice"` // held twice as long; nil when the history is too short
}

type Level struct {
	Price float64 `json:"price"`
	USD   float64 `json:"usd"`
}

// Plan is GET /api/hold/plan.
type Plan struct {
	Survival
	Answer     []string     `json:"answer"` // the result in one to three sentences, the first the shortest that answers
	Setup      Setup        `json:"setup"`
	Collateral []Collateral `json:"collateral"`
	Cost       Cost         `json:"cost"`
	Target     *float64     `json:"target"`
	Wrong      float64      `json:"wrong"`
	// WrongAssumed: no price was given, so Wrong is the one four past holds in five never reached.
	WrongAssumed bool     `json:"wrongAssumed"`
	Options      []Option `json:"options"`
}

const (
	defaultDays = 60
	maxDays     = 365
	maxMoney    = 10e6
	maxExposure = 100e6
	surviveAim  = 95.0 // the share of past starts the lower-leverage plan is sized to outlast
)

// Plan answers a: what past holds like it came to, what the time costs, and
// the same thesis put on in other ways that can lose the same money.
func (s *Service) Plan(ctx context.Context, a Ask, terms Terms) (Plan, error) {
	side, err := normSide(a.Side)
	if err != nil {
		return Plan{}, err
	}
	bad := func(format string, args ...any) (Plan, error) {
		return Plan{}, &app.BadRequest{Msg: fmt.Sprintf(format, args...)}
	}
	if a.Money == 0 {
		a.Money = 1000
	}
	if a.Steps == 0 {
		a.Steps = 4
	}
	switch {
	case !(a.Money >= 10 && a.Money <= maxMoney):
		return bad("money must be from $10 to $10,000,000.")
	case !(a.Exposure == 0 || a.Exposure >= 10 && a.Exposure <= maxExposure):
		return bad("exposure must be from $10 to $100,000,000.")
	case a.Leverage < 0 || a.Leverage > 200:
		return bad("leverage must be a whole number from 1 to 200.")
	case a.Steps < 2 || a.Steps > 10:
		return bad("steps must be from 2 to 10.")
	case !(a.Target >= 0) || !(a.Wrong >= 0) || math.IsInf(a.Target+a.Wrong, 0):
		return bad("target and wrong must be prices.")
	case a.Mode != "" && a.Mode != "isolated" && a.Mode != "cross":
		return bad("mode must be isolated or cross.")
	}
	q, err := s.load(ctx, a.Symbol, a.Side, a.Days, a.DownPct, terms)
	if err != nil {
		return Plan{}, err
	}
	terms, price := q.terms, q.out.Price
	if a.Target > 0 && (a.Target-price)*side <= 0 {
		return bad("The price that proves you right must be %s today's %s.", map[bool]string{true: "above", false: "below"}[side > 0], usd(price))
	}
	if a.Wrong > 0 && (a.Wrong-price)*side >= 0 {
		return bad("The price that proves you wrong must be %s today's %s.", map[bool]string{true: "below", false: "above"}[side > 0], usd(price))
	}
	setting := min(a.Leverage, terms.MaxLeverage)
	if a.Leverage == 0 {
		setting = min(20, terms.MaxLeverage)
	}
	most := terms.Carries(a.Money, setting)
	if a.Exposure == 0 {
		a.Exposure = min(most, maxExposure)
	}
	if a.Exposure > most*1.0001 {
		return bad("%s at %d× needs %s of margin, more than the %s behind this idea.", usd(a.Exposure), setting, usd(terms.Initial(a.Exposure, setting)), usd(a.Money))
	}
	release, err := s.acquire(ctx)
	if err != nil {
		return Plan{}, err
	}
	defer release()

	p := Plan{Survival: q.out, Options: []Option{}}
	margin := min(terms.Initial(a.Exposure, setting), a.Money)
	p.Setup = Setup{Exposure: a.Exposure, Leverage: setting, Mode: "isolated", Money: a.Money, Behind: margin, Spare: a.Money - margin}
	if a.Mode == "cross" {
		p.Setup.Mode, p.Setup.Behind, p.Setup.Spare = "cross", a.Money, 0
	}
	if p.Setup.Spare < 0.01*a.Money {
		p.Setup.Spare = 0
	}
	p.Setup.Effective = a.Exposure / p.Setup.Behind

	p.Cost = q.cost(a.Exposure, setting)
	if a.Target > 0 {
		p.Target = &a.Target
	}
	basis := q.basis(a.Exposure)
	if len(basis) == 0 { // no past start to learn from: the costs still hold
		p.Wrong, p.Collateral = a.Wrong, []Collateral{}
		p.WrongAssumed = a.Wrong == 0
		p.Answer = []string{fmt.Sprintf("%s has %d days of price history here, too few to look back on a %d-day hold.", q.out.Symbol, q.series.info.Sessions, q.days)}
		return p, nil
	}
	group := q.series.group(basis, q.days, nil)
	p.Setup.Now = rung(basis, group.Separate, p.Setup.Effective)
	for _, n := range group.Needs {
		p.Collateral = append(p.Collateral, Collateral{n, n.CollateralPct / 100 * a.Exposure})
	}
	// needFor is the money 95% of the past starts needed behind each dollar of a position.
	needFor := func(notional float64) float64 {
		g := q.series.group(q.basis(notional), q.days, nil)
		for _, n := range g.Needs {
			if n.SurvivedPct == surviveAim {
				return 1 / n.Leverage
			}
		}
		return 1
	}
	if behind := a.Exposure * needFor(a.Exposure); p.Setup.Spare > 0 {
		p.Setup.More = &More{Extra: p.Setup.Spare, Effective: a.Exposure / a.Money}
	} else if behind > p.Setup.Behind*1.01 {
		p.Setup.More = &More{Extra: behind - p.Setup.Behind, Effective: a.Exposure / behind}
	}
	if m := p.Setup.More; m != nil {
		m.Rung = rung(basis, group.Separate, m.Effective)
	}

	p.Answer = p.answer()

	p.Wrong = a.Wrong
	if p.Wrong == 0 {
		p.Wrong, p.WrongAssumed = price*q.series.reached(basis, q.days, side, 80), true
	}
	wrong := p.Wrong / price
	costs := 2*terms.FeeRate + q.drag*24*float64(q.days)

	// The lower-leverage plan: its size decides its tiers and so its own need.
	lower := a.Money / needFor(a.Money)
	for range 4 {
		next := a.Money / needFor(lower)
		if math.Abs(next-lower) < 0.01*lower {
			break
		}
		lower = next
	}
	lower = min(lower, terms.Carries(a.Money, terms.MaxLeverage))
	var ladder []step
	for k := range a.Steps {
		ladder = append(ladder, step{1 + (wrong-1)*float64(k)/float64(a.Steps), lower / float64(a.Steps)})
	}
	// The stop plan loses its costs and the way to the stop, and must still meet the maintenance margin there.
	way := (1 - wrong) * side
	wide := a.Money / (way + costs + terms.Maintenance(a.Money*wrong)/a.Money*1.05)
	for range 4 {
		wide = a.Money / (way + costs + terms.Maintenance(wide*wrong)/wide*1.05)
	}
	wide = min(wide, terms.Carries(a.Money, terms.MaxLeverage))

	add := func(key string, t ticket) { p.Options = append(p.Options, q.option(key, t, p.Target)) }
	single := func(notional, money, stop float64) ticket {
		return ticket{side: side, money: money, steps: []step{{1, notional}}, stop: stop}
	}
	add("all_in", single(min(most, maxExposure), a.Money, 0))
	if yours := single(a.Exposure, p.Setup.Behind, 0); math.Abs(yours.steps[0].usd/p.Options[0].Notional-1) > 0.02 {
		add("yours", yours)
	}
	add("lower", single(lower, a.Money, 0))
	add("staged", ticket{side: side, money: a.Money, steps: ladder})
	add("stop", single(wide, a.Money, wrong))
	add("one", single(a.Money, a.Money, 0))
	return p, nil
}

// answer says Setup.Now and Setup.More in words.
func (p *Plan) answer() []string {
	x := p.Setup
	what := fmt.Sprintf("past %d-day %ss of %s", p.Days, map[string]string{"long": "hold", "short": "short"}[p.Side], p.Symbol)
	if p.Basis == "down" {
		what += fmt.Sprintf(" that started %.0f%% or more below its 52-week high", p.DownPct)
	}
	lead := fmt.Sprintf("At %d× isolated", x.Leverage)
	if x.Mode == "cross" {
		lead = fmt.Sprintf("In cross margin, %s with %s behind it (effective %s×)", usd(x.Exposure), usd(x.Money), times(x.Effective))
	}
	out := []string{fmt.Sprintf("%s, %s of %s were liquidated.", lead, share(x.Now.LiquidatedPct), what)}
	if m := x.More; m != nil {
		out = append(out, fmt.Sprintf("With %s more behind it (effective %s×): %s.", usd(math.Ceil(m.Extra)), times(m.Effective), share(m.Rung.LiquidatedPct)))
	}
	if won := x.Now.WonLaterPct; won != nil && x.Now.LiquidatedPct >= 1 {
		out = append(out, fmt.Sprintf("Of the liquidated ones, %s would have ended in profit had they survived.", share(*won)))
	}
	return out
}

// share is a percentage in words where the number would mislead: none seen is not 0%.
func share(pct float64) string {
	switch {
	case pct == 0:
		return "none"
	case pct == 100:
		return "all"
	case pct < 1:
		return "under 1%"
	case pct > 99:
		return "over 99%"
	}
	return fmt.Sprintf("%.0f%%", pct)
}

// times is a leverage to a tenth, without a useless ".0".
func times(x float64) string { return fmt.Sprintf("%g", math.Round(x*10)/10) }

// cost is what q.days cost a position of exposure.
func (q *query) cost(exposure float64, setting int) Cost {
	hours, side := 24*float64(q.days), q.side
	of := func(pct float64) float64 { return side * pct / 100 * hours }
	fees, f := 2*q.terms.FeeRate, q.out.Funding
	c := Cost{Now: of(f.NowPct) * exposure, Average: of(f.AvgPct) * exposure, High: of(f.HighPct) * exposure, Fees: fees * exposure,
		BreakEvenPct: max(of(f.AvgPct)+fees, 0) * 100}
	for _, l := range withSetting(leverages(q.terms.MaxLeverage), setting) {
		c.OfMargin = append(c.OfMargin, MarginCost{l, (of(f.NowPct) + fees) * l * 100, (of(f.AvgPct) + fees) * l * 100, (of(f.HighPct) + fees) * l * 100})
	}
	return c
}

// option prices t today and tries it on the past starts.
func (q *query) option(key string, t ticket, target *float64) Option {
	price, days, avg := q.out.Price, float64(q.days), q.out.Funding.AvgPct/100
	n := t.notional()
	o := Option{Key: key, Notional: n, Money: t.money, Effective: n / t.money, Levels: []Level{},
		CostUSD: (2*q.terms.FeeRate + t.side*avg*24*days) * n}
	o.CostPct = o.CostUSD / t.money * 100
	o.Leverage = q.terms.MaxLeverage
	for l := range q.terms.MaxLeverage {
		if q.terms.Carries(t.money, l+1) >= n*0.9999 {
			o.Leverage = l + 1
			break
		}
	}
	mark := func(p float64) *float64 {
		if !(p > 0.01) { // a fall of 99% is no liquidation price anyone needs
			return nil
		}
		p *= price
		return &p
	}
	all := len(t.steps)
	o.Liquidation, o.LiquidatedEnd = mark(t.liquidationAt(all, 0, 0, q.terms)), mark(t.liquidationAt(all, days, q.drag, q.terms))
	if t.stop > 0 {
		lost := -t.at(t.stop, 1, days, avg, q.terms)
		o.Stop, o.StopLossUSD = mark(t.stop), &lost
	}
	if all > 1 {
		for _, x := range t.steps {
			o.Levels = append(o.Levels, Level{x.at * price, x.usd})
		}
	}
	if target != nil {
		to := *target / price
		made := func(steps int, times float64) *float64 {
			x := t.at(to, steps, days*times, avg, q.terms)
			return &x
		}
		o.AtTarget, o.TwiceAsLong = made(1, 1), made(1, 2)
		if all > 1 {
			o.AtTargetFull, o.TwiceAsLongFull = made(all, 1), made(all, 2)
		}
	}
	o.Past = *q.outcome(t, q.days)
	o.PastTwice = q.outcome(t, 2*q.days)
	return o
}

// outcome plays t from every past start of the basis; nil when the history has none that long.
func (q *query) outcome(t ticket, days int) *Outcome {
	s, ends := q.series, q.series.ends(days)
	var pnl, lost []float64
	var from []start
	o := Outcome{Days: days}
	for i, end := range ends {
		if end <= i || q.onlyDown && s.c[i] > s.high[i]*(1-q.out.DownPct/100) {
			continue
		}
		r := s.run(i, end, t, q.drag, q.terms)
		from, pnl = append(from, start{at: i}), append(pnl, r.pnl)
		switch {
		case r.fate == liquidated:
			lost = append(lost, r.pnl)
		case r.fate == stopped:
			o.StoppedPct++
		}
		if r.pnl > 0 {
			o.WonPct++
		}
	}
	o.N = len(pnl)
	if o.N == 0 {
		return nil
	}
	n := float64(o.N)
	o.Separate = s.separate(from, days)
	o.StoppedPct, o.WonPct = o.StoppedPct/n*100, o.WonPct/n*100
	o.SurvivedPct = 100 - float64(len(lost))/n*100
	o.LowPct, o.HighPct = wilson(o.SurvivedPct, o.Separate)
	slices.Sort(pnl)
	slices.Sort(lost)
	o.MedianUSD, o.WorstUSD = pnl[len(pnl)/2], pnl[0]
	if len(lost) > 0 {
		o.MedianLossUSD = lost[len(lost)/2]
	}
	return &o
}

// reached is the price, in units of the start's close, that pct percent of the starts never got to.
func (s *series) reached(starts []start, days int, side, pct float64) float64 {
	ends := s.ends(days)
	worst := make([]float64, 0, len(starts))
	for _, x := range starts {
		w := 1.0
		for j := x.at + 1; j <= ends[x.at]; j++ {
			if p := s.worst(j, side) / s.c[x.at]; (p-w)*side < 0 {
				w = p
			}
		}
		worst = append(worst, w*side)
	}
	slices.Sort(worst) // the worst first, on either side
	return worst[int(float64(len(worst))*(1-pct/100))] * side
}
