package practice

import (
	"fmt"
	"math"
	"strconv"

	"github.com/vincenttanjaya/Foretrade/api/internal/journal"
)

// Result is a finished round's score.
type Result struct {
	EndUSD       float64     `json:"endUsd"`
	ReturnPct    float64     `json:"returnPct"`
	HoldPct      float64     `json:"holdPct"` // the whole account in it from the start, at 1x
	OnePct       float64     `json:"onePct"`  // the same trades at 1x
	WorstPct     float64     `json:"worstPct"`
	HoldWorstPct float64     `json:"holdWorstPct"`
	OneWorstPct  float64     `json:"oneWorstPct"`
	Fees         float64     `json:"fees"`
	Funding      float64     `json:"funding"` // < 0 = paid
	Liquidations int         `json:"liquidations"`
	Early        bool        `json:"early"` // ended before the bars ran out
	Trades       []Trade     `json:"trades"`
	Fills        []Fill      `json:"fills"`
	Curve        []float64   `json:"curve"` // the account at each close, from the bar before the first step
	HoldCurve    []float64   `json:"holdCurve"`
	Discipline   *Discipline `json:"discipline"` // null without a trade
}

// Discipline is whether the user did what they set out to do, whatever came of it.
type Discipline struct {
	Held   bool    `json:"held"` // no check failed
	Checks []Check `json:"checks"`
}

// Check is one part of it.
type Check struct {
	Key  string `json:"key"` // stop | moved | risk
	OK   *bool  `json:"ok"`  // null: a figure with no rule to hold it against
	Text string `json:"text"`
}

// score ends the game and measures it. rule is the most a trade may risk, percent; nil without one.
func score(g *Game, actions []Action, rule *float64) Result {
	early := !g.Over()
	g.end()
	kept, one := hold(g.Setup, g.now), playAtOne(g.Setup, actions, g.now)
	pct := func(x *Game) float64 { return round2((x.cash/StartUSD - 1) * 100) }
	r := Result{EndUSD: round2(g.cash), ReturnPct: pct(g), HoldPct: pct(kept), OnePct: pct(one),
		WorstPct: round2(g.worst), HoldWorstPct: round2(kept.worst), OneWorstPct: round2(one.worst),
		Fees: round2(g.fees), Funding: round2(g.funding), Liquidations: g.liquidations, Early: early,
		Trades: []Trade{}, Fills: shownFills(g.fills), Curve: rounded(g.curve), HoldCurve: rounded(kept.curve), Discipline: discipline(g.trades, rule)}
	for _, t := range g.trades {
		t.Entry, t.Exit, t.Pnl, t.PnlPct, t.RiskPct = fig(t.Entry), fig(t.Exit), round2(t.Pnl), round2(t.PnlPct), round2(t.RiskPct)
		r.Trades = append(r.Trades, t)
	}
	return r
}

func discipline(trades []Trade, rule *float64) *Discipline {
	if len(trades) == 0 {
		return nil
	}
	bare, further, most, over := 0, 0, 0.0, 0
	for _, t := range trades {
		if !t.StopFirst {
			bare++
		}
		further += t.Further
		most = max(most, t.RiskPct)
		if rule != nil && t.RiskPct > *rule*(1+1e-9) {
			over++
		}
	}
	n := len(trades)
	stop := Check{"stop", new(bare == 0), "Every trade had its stop before it started."}
	switch {
	case bare == 0 && n == 1:
		stop.Text = "The trade had its stop before it started."
	case bare == 1 && n == 1:
		stop.Text = "The trade started without a stop."
	case bare > 0:
		stop.Text = fmt.Sprintf("%d of %d trades started without a stop.", bare, n)
	}
	moved := Check{"moved", new(further == 0), "No stop was moved further away or taken off."}
	if further > 0 {
		moved.Text = "A stop was moved further away or taken off " + times(further) + "."
	}
	risk := Check{"risk", nil, fmt.Sprintf("The most one trade put at risk was %s%% of the account. You have no rule for that yet.", num(round2(most)))}
	if rule != nil {
		risk.OK = new(over == 0)
		risk.Text = fmt.Sprintf("The most one trade put at risk was %s%% of the account. Your rule allows %s%%.", num(round2(most)), num(*rule))
	}
	d := &Discipline{Checks: []Check{stop, moved, risk}, Held: true}
	for _, c := range d.Checks {
		d.Held = d.Held && (c.OK == nil || *c.OK)
	}
	return d
}

// Stats is the user's finished rounds together.
type Stats struct {
	Rounds       int            `json:"rounds"`
	Traded       int            `json:"traded"`      // of them, those with a trade: what the figures below are of
	Early        bool           `json:"early"`       // too few to judge
	Won          *journal.Range `json:"won"`         // percent of rounds that ended up; like the others null without a round
	Average      *journal.Range `json:"average"`     // result, percent
	AgainstHold  *journal.Range `json:"againstHold"` // result minus holding's, percentage points
	AgainstOne   *journal.Range `json:"againstOne"`  // result minus the same trades' at 1x
	WorstPct     *float64       `json:"worstPct"`    // the deepest fall in any round
	Liquidated   int            `json:"liquidated"`  // rounds with a liquidation
	StoppedEarly int            `json:"stoppedEarly"`
	Disciplined  *Split         `json:"disciplined"`
	Notes        []string       `json:"notes"`
}

// Split compares the rounds where discipline held with the others.
type Split struct {
	Held    int            `json:"held"`
	Broken  int            `json:"broken"`
	AvgHeld *journal.Range `json:"avgHeld"`
	AvgNot  *journal.Range `json:"avgBroken"`
}

// line is one finished round, as the statistics need it.
type line struct {
	ret, hold, one, worst float64
	trades, liquidations  int
	disciplined           *bool
	early                 bool
}

func statsOf(all []line) Stats {
	s := Stats{Rounds: len(all), Notes: []string{}}
	var ret, hold, one, held, broken []float64
	wins, worst := 0, 0.0
	for _, l := range all {
		if l.early {
			s.StoppedEarly++
		}
		if l.trades == 0 {
			continue
		}
		s.Traded++
		if l.ret > 0 {
			wins++
		}
		if l.liquidations > 0 {
			s.Liquidated++
		}
		worst = max(worst, l.worst)
		ret, hold, one = append(ret, l.ret), append(hold, l.ret-l.hold), append(one, l.ret-l.one)
		if l.disciplined != nil && *l.disciplined {
			held = append(held, l.ret)
		} else {
			broken = append(broken, l.ret)
		}
	}
	s.Early = s.Traded < journal.MinTrades
	if s.Traded == 0 {
		return s
	}
	s.Won = new(journal.WinRate(wins, s.Traded))
	s.Average, s.AgainstHold, s.AgainstOne = mean(ret), mean(hold), mean(one)
	s.WorstPct = &worst
	s.Disciplined = &Split{Held: len(held), Broken: len(broken), AvgHeld: mean(held), AvgNot: mean(broken)}

	switch a := s.Average; {
	case s.Early:
		s.Notes = append(s.Notes, fmt.Sprintf("%s so far: too few to tell skill from luck. From %d on the ranges start to mean something.", plural(s.Traded, "round with a trade", "rounds with a trade"), journal.MinTrades))
	case a.Low != nil && *a.Low <= 0 && *a.High >= 0:
		s.Notes = append(s.Notes, "The range of your average still holds zero, so luck explains it as well as skill does.")
	default:
		s.Notes = append(s.Notes, "The range of your average is on one side of zero. That is a sign, not a promise: the next rounds are other markets in other years.")
	}
	s.Notes = append(s.Notes, "Practice is kinder than trading: nothing real is at stake, and the stocks here are companies that still exist today.")
	return s
}

func mean(xs []float64) *journal.Range {
	if len(xs) == 0 {
		return nil
	}
	r := journal.MeanRange(xs)
	return &r
}

func shownFills(all []Fill) []Fill {
	out := make([]Fill, len(all))
	for i, f := range all {
		f.Price, f.Usd, f.Fee = fig(f.Price), round2(f.Usd), round2(f.Fee)
		if f.Pnl != nil {
			f.Pnl = new(round2(*f.Pnl))
		}
		out[i] = f
	}
	return out
}

func rounded(xs []float64) []float64 {
	out := make([]float64, len(xs))
	for i, x := range xs {
		out[i] = round2(x)
	}
	return out
}

func round2(x float64) float64 {
	if math.IsNaN(x) || math.IsInf(x, 0) {
		return 0 // JSON cannot carry them
	}
	return math.Round(x*100) / 100
}

func num(x float64) string { return strconv.FormatFloat(x, 'f', -1, 64) }

func plural(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return strconv.Itoa(n) + " " + many
}

func times(n int) string {
	switch n {
	case 1:
		return "once"
	case 2:
		return "twice"
	}
	return strconv.Itoa(n) + " times"
}
