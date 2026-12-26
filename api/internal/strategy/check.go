package strategy

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"hash/fnv"
	"math"
	"math/rand/v2"
	"slices"
	"strings"

	"github.com/vincenttanjaya/Foretrade/api/internal/market"
	"github.com/vincenttanjaya/Foretrade/api/internal/paper"
)

// A backtest that looks good can be luck, one lucky stretch, two lucky trades,
// or one lucky choice of settings. A check asks each of those about a run, on
// the run's own bars and under its own costs, and says it in words first.

// Check is what the checks of one backtest found (contract StrategyCheck).
type Check struct {
	StartT           int64   `json:"startT"` // the run that was checked
	EndT             int64   `json:"endT"`
	Bars             int     `json:"bars"`
	Trades           int     `json:"trades"`
	TotalReturnPct   float64 `json:"totalReturnPct"`
	BuyHoldReturnPct float64 `json:"buyHoldReturnPct"`
	Leverage         int     `json:"leverage"` // 0: the plain engine
	// Verdict: none (never traded) | few (trades) | lost | luck | unclear | fragile | passed.
	Verdict  string `json:"verdict"`
	Headline string `json:"headline"`

	Luck   *LuckCheck   `json:"luck"`   // the four are nil when the run gives nothing to check
	Parts  *PartsCheck  `json:"parts"`  // also under minPartBars bars
	Best   *BestCheck   `json:"best"`   // also with bestTrades trades or fewer
	Nearby *NearbyCheck `json:"nearby"` // also when the rules have no number to change
	Costs  *CostsCheck  `json:"costs"`
	Notes  []string     `json:"notes"`
}

// LuckCheck sets the run beside runs with the same trades at random dates.
type LuckCheck struct {
	Runs          int      `json:"runs"`
	BetterThanPct *float64 `json:"betterThanPct"` // of them, a tie counting half; nil under minLuckTrades trades
	MedianPct     float64  `json:"medianPct"`     // what they returned: the middle one,
	LowPct        float64  `json:"lowPct"`        // and the range nine in ten were in
	HighPct       float64  `json:"highPct"`
	Flag          bool     `json:"flag"` // luck is not ruled out
	Read          string   `json:"read"`
}

// PartsCheck is the run cut in two, each part starting flat.
type PartsCheck struct {
	Earlier Part   `json:"earlier"` // the first 70% of the bars
	Later   Part   `json:"later"`
	Flag    bool   `json:"flag"`
	Read    string `json:"read"`
}

type Part struct {
	StartT           int64    `json:"startT"`
	EndT             int64    `json:"endT"`
	TotalReturnPct   float64  `json:"totalReturnPct"`
	BuyHoldReturnPct float64  `json:"buyHoldReturnPct"`
	MaxDrawdownPct   float64  `json:"maxDrawdownPct"`
	Trades           int      `json:"trades"`
	PerTradePct      *float64 `json:"perTradePct"` // the average trade, in percent of the account; nil without one
}

// BestCheck is the run without its best trades.
type BestCheck struct {
	Count      int     `json:"count"`
	WithoutPct float64 `json:"withoutPct"`
	Flag       bool    `json:"flag"`
	Read       string  `json:"read"`
}

// NearbyCheck is the run with one or two of its settings moved up to 20%.
type NearbyCheck struct {
	Rows      *Setting       `json:"rows"` // nil: the rules have only one setting to move
	Cols      Setting        `json:"cols"`
	Cells     [][]NearbyCell `json:"cells"` // by row, then column
	Tried     int            `json:"tried"` // neighbours that could be run
	Gained    int            `json:"gained"`
	MedianPct float64        `json:"medianPct"` // of the neighbours, the run itself left out
	Flag      bool           `json:"flag"`      // a cliff: the result needs these exact settings
	Read      string         `json:"read"`
}

type Setting struct {
	Label  string    `json:"label"` // "EMA of 20 bars"
	Values []float64 `json:"values"`
	Now    float64   `json:"now"`
}

type NearbyCell struct {
	ReturnPct *float64 `json:"returnPct"` // nil: these settings make no valid rules, or need more history
	Trades    int      `json:"trades"`
}

// CostsCheck is the run with every fee and all slippage doubled.
type CostsCheck struct {
	ReturnPct float64 `json:"returnPct"`
	Flag      bool    `json:"flag"`
	Read      string  `json:"read"`
}

const (
	luckRuns      = 1000
	minLuckTrades = 10
	minSureTrades = 20   // under this a dip rule on noise passes up to 7% of the time; over it, hardly ever
	couldBeLuck   = 80.0 // better than fewer random runs than this: it could well be luck
	minPartBars   = 60
	minPartTrades = 5
	bestTrades    = 2
)

// beatsLuck is where luck alone gets one time in 20 at most. That is not 95:
// how long a trade lasted already tells something of how it went (a target
// reached soon is a short trade), so on prices without any pattern the random
// runs of a rule that buys dips are too calm, and it passes 95 up to 8% of the
// time and 97 up to 5% (500 made-up histories per rule and length, not the
// ones the mark was chosen on). A rule that trades far more often than
// it usually would passes more often still, so under minSureTrades the verdict stays open.
const beatsLuck = 97.0

// backtested is one run ready to be checked: everything a rerun of it needs.
type backtested struct {
	s       Spec
	candles []market.Candle
	others  Others
	sig     signals
	start   int
	p       *perp // nil: the plain engine
	run     simulation
}

// ready runs s over candles; o are the other bars it reads. perp, when it is
// not nil, gives the exchange's rules for the run that starts at start.
func ready(s Spec, candles []market.Candle, o Others, perp func(start int) *perp) (*backtested, error) {
	ev := newEvaluatorWith(s, candles, o)
	b := &backtested{s: s, candles: candles, others: o, sig: ev.signals(s)}
	var err error
	if b.start, err = ev.start(s, 0); err != nil {
		return nil, err
	}
	if perp != nil {
		b.p = perp(b.start)
	}
	b.run = simulate(s, candles, b.sig, b.start, b.p)
	return b, nil
}

func (b *backtested) returned() float64 { return b.run.equity[len(b.run.equity)-1] - 100 }

// seed is fixed by what was run, so the same run is always checked the same way.
func (b *backtested) seed() uint64 {
	s := b.s
	s.Name = ""
	h := fnv.New64a()
	json.NewEncoder(h).Encode(s)
	fmt.Fprint(h, b.candles[b.start].T, len(b.candles), len(b.run.trades))
	return h.Sum64()
}

// redrawn is a run with its dates drawn anew: it waits, opens a trade, holds it
// as long as the rules would have, and waits again, whatever the rules say. A
// stop or a target ends a trade early, as it does in the run itself.
type redrawn struct {
	trades []planned
	waits  []int // closes to stay flat before each trade
	k      int   // the trade that is on, or next
	left   int   // bars it still has
	open   bool
}

type planned struct{ side, bars int }

func (p *redrawn) next(side, _ int) int {
	if p.open {
		if p.left--; side != 0 && p.left > 0 {
			return side
		}
		p.open = false
		p.k++
	}
	if p.k == len(p.trades) {
		return 0
	}
	if p.waits[p.k] > 0 {
		p.waits[p.k]--
		return 0
	}
	p.open, p.left = true, p.trades[p.k].bars
	return 2 * p.trades[p.k].side // 2: opened anew, even right after a trade on the same side
}

// planned are the run's trades with the time the rules would have held each:
// one that a stop or a target cut short would be cut twice otherwise, and the
// random runs would risk less than the run they are compared with.
func (b *backtested) planned() []planned {
	out := make([]planned, len(b.run.outcomes))
	for k, o := range b.run.outcomes {
		at := b.start + o.entry
		i := at
		for i < len(b.candles)-1 && b.sig.next(o.side, i) == o.side {
			i++
		}
		out[k] = planned{o.side, i - at + 1}
	}
	return out
}

// randomRuns are the returns of runs that take the run's own trades, the same
// sides for the same time, in a random order at random dates of the same
// stretch, through the same engine: its stops, targets, costs and leverage.
func (b *backtested) randomRuns(ctx context.Context, runs int) ([]float64, error) {
	rng := rand.New(rand.NewPCG(b.seed(), 1))
	out := make([]float64, runs)
	d := redrawn{trades: b.planned()}
	d.waits = make([]int, len(d.trades))
	for r := range out {
		if r%16 == 0 && ctx.Err() != nil {
			return nil, ctx.Err()
		}
		b.draw(rng, &d)
		eq := simulate(b.s, b.candles, &d, b.start, b.p).equity
		out[r] = eq[len(eq)-1] - 100
	}
	return out, nil
}

// draw puts d's trades in a random order and spreads the bars the run was flat at random between them.
func (b *backtested) draw(rng *rand.Rand, d *redrawn) {
	flat := len(b.candles) - 1 - b.start
	for _, o := range b.run.outcomes {
		flat -= o.bars
	}
	flat = max(flat, 0)
	d.k, d.open = 0, false
	rng.Shuffle(len(d.trades), func(i, j int) { d.trades[i], d.trades[j] = d.trades[j], d.trades[i] })
	for i := range d.waits {
		d.waits[i] = rng.IntN(flat + 1)
	}
	slices.Sort(d.waits)
	for i := len(d.waits) - 1; i > 0; i-- {
		d.waits[i] -= d.waits[i-1]
	}
}

// betterThan is the share of others below x in percent, a tie counting half.
func betterThan(x float64, others []float64) float64 {
	below := 0.0
	for _, o := range others {
		switch {
		case math.Abs(o-x) < 1e-9:
			below += .5
		case o < x:
			below++
		}
	}
	return 100 * below / float64(len(others))
}

// quantile of sorted values, the nearest one.
func quantile(sorted []float64, q float64) float64 {
	return sorted[int(math.Round(q*float64(len(sorted)-1)))]
}

func pctText(x float64) string { return fmt.Sprintf("%+.1f%%", x) }

func (b *backtested) luck(ctx context.Context) (*LuckCheck, error) {
	got, err := b.randomRuns(ctx, luckRuns)
	if err != nil {
		return nil, err
	}
	n, better := len(b.run.trades), betterThan(b.returned(), got)
	slices.Sort(got)
	c := &LuckCheck{Runs: luckRuns, MedianPct: round2(quantile(got, .5)), LowPct: round2(quantile(got, .05)), HighPct: round2(quantile(got, .95)), Flag: true}
	if n < minLuckTrades {
		c.Read = fmt.Sprintf("Only %s: too few to tell skill from luck.", plural(n, "trade"))
		return c, nil
	}
	c.BetterThanPct, c.Flag = num(math.Floor(better*10)/10), better < beatsLuck // rounded down: never more than was measured
	c.Read = fmt.Sprintf("It did better than %s of the same trades taken at random dates", sharePct(*c.BetterThanPct))
	switch {
	case better < couldBeLuck:
		c.Read += ": this could be luck."
	case better < beatsLuck:
		c.Read += ". That is good, but luck alone still does it now and then."
	default:
		c.Read += ". Luck alone rarely does that."
	}
	return c, nil
}

func sharePct(x float64) string {
	if x >= 99 && x < 100 {
		return fmt.Sprintf("%.1f%%", x)
	}
	return fmt.Sprintf("%.0f%%", math.Floor(x))
}

func (b *backtested) part(from, to int) (Part, bool) {
	c := b.candles[:to]
	r := simulate(b.s, c, b.sig, from, b.p)
	m := r.result(b.s, c[from:]).Metrics
	out := Part{StartT: m.StartT, EndT: m.EndT, TotalReturnPct: m.TotalReturnPct, BuyHoldReturnPct: m.BuyHoldReturnPct, MaxDrawdownPct: m.MaxDrawdownPct, Trades: m.Trades}
	if b.p != nil {
		out.MaxDrawdownPct = round2(r.worstPct)
	}
	if n := len(r.outcomes); n > 0 {
		sum := 0.0
		for _, o := range r.outcomes {
			sum += o.ret
		}
		out.PerTradePct = num(round2(sum / float64(n) * 100))
	}
	return out, m.Trades >= minPartTrades
}

func (b *backtested) parts() *PartsCheck {
	n := len(b.candles) - b.start
	if n < minPartBars {
		return nil
	}
	cut := b.start + n*7/10
	c := &PartsCheck{}
	var enough, also bool
	c.Earlier, enough = b.part(b.start, cut)
	c.Later, also = b.part(cut, len(b.candles))
	one, two := c.Earlier.TotalReturnPct, c.Later.TotalReturnPct
	then := fmt.Sprintf("%s in the earlier part, %s in the later one", pctText(one), pctText(two))
	switch {
	case !enough || !also:
		c.Flag = b.returned() > 0
		few := c.Later
		which := "later"
		if also {
			few, which = c.Earlier, "earlier"
		}
		c.Read = fmt.Sprintf("%s. The %s part has only %s, so it can't confirm the other.", then, which, plural(few.Trades, "trade"))
	case one <= 0 && two <= 0:
		c.Read = then + ": it made money in neither."
	case b.returned() <= 0:
		c.Read = then + ": what one part made, the other lost."
	case two <= 0:
		c.Flag, c.Read = true, then+": all of the gain is from the earlier part."
	case one <= 0:
		c.Flag, c.Read = true, then+": all of the gain is from the later part."
	case *c.Later.PerTradePct < *c.Earlier.PerTradePct/3:
		c.Flag, c.Read = true, then+": it made money in both, but a trade earned far less in the later part."
	case *c.Earlier.PerTradePct < *c.Later.PerTradePct/3:
		c.Flag, c.Read = true, then+": it made money in both, but most of the edge is recent."
	default:
		c.Read = then + ": it made money in both."
	}
	return c
}

// best is the run without its best trades: each trade's outcome is what it did
// to the whole account, so leaving one out divides it out of the product.
func (b *backtested) best() *BestCheck {
	n := len(b.run.outcomes)
	if n <= bestTrades {
		return nil
	}
	left := slices.Clone(b.run.outcomes)
	slices.SortFunc(left, func(x, y outcome) int { return cmp.Compare(y.ret, x.ret) })
	end := 1.0
	for _, o := range left[bestTrades:] {
		end *= 1 + o.ret
	}
	c := &BestCheck{Count: bestTrades, WithoutPct: round2((end - 1) * 100)}
	c.Flag = b.returned() > 0 && c.WithoutPct <= 0
	c.Read = fmt.Sprintf("Without its best %d of %d trades it ends at %s", bestTrades, n, pctText(c.WithoutPct))
	if c.Flag {
		c.Read += ": those two made the whole gain."
	} else {
		c.Read += "."
	}
	return c
}

func (b *backtested) costs() *CostsCheck {
	s, p, slip := b.s, b.p, 2*paper.Slippage
	s.FeePct *= 2
	if p != nil {
		q := *p
		q.terms.FeeRate, q.slip = 2*q.terms.FeeRate, 2*q.slip
		p = &q
	}
	eq := simulateAt(s, b.candles, b.sig, b.start, p, slip).equity
	c := &CostsCheck{ReturnPct: round2(eq[len(eq)-1] - 100)}
	c.Flag = b.returned() > 0 && c.ReturnPct <= 0
	c.Read = fmt.Sprintf("With fees and slippage doubled it ends at %s instead of %s", pctText(c.ReturnPct), pctText(b.returned()))
	if c.Flag {
		c.Read += ": the gain is thinner than the costs could turn out to be"
	}
	c.Read += "."
	return c
}

// A setting is one number of the rules and every place it stands in: the 20 of
// an EMA(20) moves in the entry and in the exit together.
type setting struct {
	Setting
	set func(*Spec, float64)
}

var families = map[string]string{"macd_signal": "macd", "stoch_d": "stoch_k", "bb_lower": "bb_upper", "lowest": "highest"}

func family(kind string) string { return cmp.Or(families[kind], kind) }

var kindNames = map[string]string{"macd": "MACD", "stoch_k": "Stochastic", "bb_upper": "Bollinger", "highest": "High or low", "supertrend": "SuperTrend",
	"atr_stop": "ATR stop", "volume_sma": "Average volume", "price": "Price", "volume": "Volume"}

func kindName(kind string) string {
	return cmp.Or(kindNames[family(kind)], strings.ToUpper(kind))
}

// numbers are an indicator's settings by name; at reads and writes one.
var numbers = []struct {
	name, label string
	whole       bool
	at          func(*Indicator) (get float64, set func(float64))
}{
	{"period", "of %s bars", true, func(in *Indicator) (float64, func(float64)) {
		return float64(in.Period), func(v float64) { in.Period = int(v) }
	}},
	{"fast", "fast %s", true, func(in *Indicator) (float64, func(float64)) {
		return float64(in.Fast), func(v float64) { in.Fast = int(v) }
	}},
	{"slow", "slow %s", true, func(in *Indicator) (float64, func(float64)) {
		return float64(in.Slow), func(v float64) { in.Slow = int(v) }
	}},
	{"multiplier", "distance of %s ATRs", false, func(in *Indicator) (float64, func(float64)) {
		return in.Multiplier, func(v float64) { in.Multiplier = v }
	}},
	{"stdDev", "width of %s", false, func(in *Indicator) (float64, func(float64)) {
		return in.StdDev, func(v float64) { in.StdDev = v }
	}},
	{"signal", "signal %s", true, func(in *Indicator) (float64, func(float64)) {
		return float64(in.Signal), func(v float64) { in.Signal = int(v) }
	}},
}

func amount(x float64) string { return fmt.Sprintf("%.4g", x) }

// around are now and the values up to 20% either side of it, in two steps each.
func around(now float64, whole bool) []float64 {
	step := now * .1
	if whole {
		step = max(1, math.Round(step))
	}
	var out []float64
	for i := -2; i <= 2; i++ {
		v := math.Round((now+float64(i)*step)*1e4) / 1e4
		if !whole || v >= 1 && v <= maxPeriod {
			out = append(out, v)
		}
	}
	return out
}

// settings are the numbers of s worth moving, the entries' before the exits' and the stops last.
func settings(s Spec) []setting {
	var out []setting
	seen := map[string]bool{}
	add := func(key, label string, now float64, whole bool, set func(*Spec, float64)) {
		if now == 0 || seen[key] {
			return
		}
		seen[key] = true
		out = append(out, setting{Setting{label, around(now, whole), now}, set})
	}
	where := func(in Indicator) string { return in.Symbol + "/" + in.Interval }
	for _, rs := range []*RuleSet{s.LongEntry, s.ShortEntry, s.LongExit, s.ShortExit} {
		if rs == nil {
			continue
		}
		for _, c := range slices.Concat(rs.All, rs.Any) {
			for i, in := range []Indicator{c.Left, c.Right} {
				if in.Kind == "const" {
					with, level := []Indicator{c.Right, c.Left}[i], *in.Value
					key := fmt.Sprintf("level/%s/%s/%g", family(with.Kind), where(with), level)
					add(key, fmt.Sprintf("%s level %s", kindName(with.Kind), amount(level)), level, false, func(t *Spec, v float64) {
						all := t.indicators()
						for j := 0; j < len(all); j += 2 { // in pairs: a condition's two sides
							for _, pair := range [][2]*Indicator{{all[j], all[j+1]}, {all[j+1], all[j]}} {
								if k, w := pair[0], pair[1]; k.Kind == "const" && *k.Value == level && family(w.Kind) == family(with.Kind) && where(*w) == where(with) {
									k.Value = num(v)
								}
							}
						}
					})
					continue
				}
				for _, n := range numbers {
					now, _ := n.at(&in)
					key := fmt.Sprintf("%s/%s/%s/%g", n.name, family(in.Kind), where(in), now)
					label := kindName(in.Kind) + " " + fmt.Sprintf(n.label, amount(now))
					if in.source() != (BarSource{}) {
						label += " (" + in.source().name(s) + ")"
					}
					add(key, label, now, n.whole, func(t *Spec, v float64) {
						for _, x := range t.indicators() {
							if cur, set := n.at(x); family(x.Kind) == family(in.Kind) && where(*x) == where(in) && cur == now {
								set(v)
							}
						}
					})
				}
			}
		}
	}
	add("stop", "Stop loss "+amount(s.StopLossPct)+"%", s.StopLossPct, false, func(t *Spec, v float64) { t.StopLossPct = v })
	add("trail", "Trailing stop "+amount(s.TrailingStopPct)+"%", s.TrailingStopPct, false, func(t *Spec, v float64) { t.TrailingStopPct = v })
	add("target", "Take profit "+amount(s.TakeProfitPct)+"%", s.TakeProfitPct, false, func(t *Spec, v float64) { t.TakeProfitPct = v })
	return out
}

func (s Spec) clone() Spec {
	var out Spec
	b, _ := json.Marshal(s)
	json.Unmarshal(b, &out)
	return out
}

// nearby reruns the rules with their first two settings moved, over the same stretch.
func (b *backtested) nearby(ctx context.Context) (*NearbyCheck, error) {
	list := settings(b.s)
	if len(list) == 0 {
		return nil, nil
	}
	c := &NearbyCheck{Cols: list[0].Setting}
	rows := []float64{0}
	if len(list) > 1 {
		c.Rows, c.Cols = &list[0].Setting, list[1].Setting
		rows = c.Rows.Values
	}
	var got []float64
	for _, r := range rows {
		line := make([]NearbyCell, len(c.Cols.Values))
		for i, v := range c.Cols.Values {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			t := b.s.clone()
			if c.Rows != nil {
				list[0].set(&t, r)
				list[1].set(&t, v)
			} else {
				list[0].set(&t, v)
			}
			if t.Validate() != nil {
				continue
			}
			ev := newEvaluatorWith(t, b.candles, b.others)
			sig := ev.signals(t)
			start, err := ev.start(t, b.start)
			if err != nil {
				continue
			}
			run := simulate(t, b.candles, sig, start, b.p)
			ret := run.equity[len(run.equity)-1] - 100
			line[i] = NearbyCell{num(round2(ret)), len(run.trades)}
			if v == c.Cols.Now && (c.Rows == nil || r == c.Rows.Now) {
				continue // the run itself
			}
			got = append(got, ret)
			if ret > 0 {
				c.Gained++
			}
		}
		c.Cells = append(c.Cells, line)
	}
	c.Tried = len(got)
	if c.Tried == 0 {
		return nil, nil
	}
	slices.Sort(got)
	middle := quantile(got, .5)
	c.MedianPct = round2(middle)
	c.Read = fmt.Sprintf("With these settings moved by up to 20%%, %d of %d versions made money; the middle one made %s", c.Gained, c.Tried, pctText(middle))
	now := b.returned()
	switch {
	case now <= 0:
		c.Read += "."
	case middle < now/4 || 3*c.Gained < 2*c.Tried:
		c.Flag = true
		c.Read += fmt.Sprintf(" against %s. A small change breaks it, which is how a setting picked by luck looks.", pctText(now))
	default:
		c.Read += fmt.Sprintf(" against %s. It does not hang on the exact setting.", pctText(now))
	}
	return c, nil
}

// check runs every check on b. The same run always gets the same answer.
func (b *backtested) check(ctx context.Context) (*Check, error) {
	m := b.run.result(b.s, b.candles[b.start:]).Metrics
	c := &Check{StartT: m.StartT, EndT: m.EndT, Bars: m.Bars, Trades: m.Trades, TotalReturnPct: m.TotalReturnPct, BuyHoldReturnPct: m.BuyHoldReturnPct, Notes: []string{}}
	if b.p != nil {
		c.Leverage = b.p.leverage
	}
	if m.Trades == 0 {
		c.Verdict, c.Headline = "none", "The rules never traded here, so there is nothing to check."
		return c, nil
	}
	var err error
	if c.Luck, err = b.luck(ctx); err != nil {
		return nil, err
	}
	if c.Nearby, err = b.nearby(ctx); err != nil {
		return nil, err
	}
	c.Parts, c.Best, c.Costs = b.parts(), b.best(), b.costs()

	var weak []string
	for _, w := range []struct {
		flag bool
		name string
	}{
		{c.Parts != nil && c.Parts.Flag, "one part of the history"},
		{c.Best != nil && c.Best.Flag, "two trades"},
		{c.Nearby != nil && c.Nearby.Flag, "its exact settings"},
		{c.Costs.Flag, "low costs"},
	} {
		if w.flag {
			weak = append(weak, w.name)
		}
	}
	switch better := c.Luck.BetterThanPct; {
	case better == nil:
		c.Verdict, c.Headline = "few", fmt.Sprintf("Too few trades to tell: only %d.", m.Trades)
	case b.returned() <= 0:
		c.Verdict, c.Headline = "lost", "The rules lost money here, so there is no gain to trust."
	case *better < couldBeLuck:
		c.Verdict, c.Headline = "luck", "This result could be luck."
	case *better < beatsLuck:
		c.Verdict, c.Headline = "unclear", "Better than most random entries, but luck is not ruled out."
	case m.Trades < minSureTrades:
		c.Verdict, c.Headline = "unclear", fmt.Sprintf("Better than most random entries, but %d trades are too few to rule out luck.", m.Trades)
	case len(weak) > 0:
		c.Verdict, c.Headline = "fragile", "Better than luck, but it leans on "+list(weak)+"."
	default:
		c.Verdict, c.Headline = "passed", "It passed every check here. The months ahead can still differ."
	}

	c.Notes = append(c.Notes, fmt.Sprintf("Random entries: %d runs over the same bars, each with the same number of trades on the same sides, held as long as the rules held them, at random dates. Stop, target and costs%s are the same, so a stop can end one sooner. They share the market's own trend, so a rising market alone does not count as skill.",
		luckRuns, map[bool]string{true: ", leverage and funding"}[b.p != nil]))
	if one := c.Luck; one.HighPct-one.LowPct < 1 {
		c.Notes = append(c.Notes, "The random runs all end close together: these rules are in the market nearly all the time, so when they enter hardly matters. Compare with just holding instead.")
	}
	if c.Parts != nil {
		c.Notes = append(c.Notes, "The two parts are the first 70% and the last 30% of the bars. Each starts without a position, so together they need not add up to the whole.")
	}
	if n := len(settings(b.s)); c.Nearby != nil && n > 2 {
		c.Notes = append(c.Notes, fmt.Sprintf("Only two of the %d settings were moved; the others stayed as they are.", n))
	}
	c.Notes = append(c.Notes, "Each version of the rules you try is another draw: after 20 tries, expect one to pass the luck check by luck.")
	return c, nil
}

// list is "a, b and c".
func list(l []string) string {
	if len(l) < 2 {
		return strings.Join(l, "")
	}
	return strings.Join(l[:len(l)-1], ", ") + " and " + l[len(l)-1]
}
