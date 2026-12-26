package reasons

import (
	"cmp"
	"fmt"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/vincenttanjaya/Foretrade/api/internal/value"
)

// States of a reason, decided by judge alone and never by a model.
const (
	StillTrue = "true"
	Weakening = "weakening"
	Broken    = "broken"
	CantTell  = "unknown"
)

// States of one condition.
const (
	Holding = "holding"
	// Broken and CantTell are the same words as a reason's.
)

// Kinds of condition: only what the app can measure.
const (
	PriceBelow    = "price_below"    // Value: a price in the listing's currency
	PriceAbove    = "price_above"    // the same, for a short
	EarningsFall  = "earnings_fall"  // Value: percent below the figure at the save
	MarginFall    = "margin_fall"    // Value: points below
	DebtRise      = "debt_rise"      // Value: percent above
	Warns         = "warning"        // Key: the trap check that is raised
	BusinessWorse = "business_worse" // a worse answer to "Is the business still good?"
	DatePasses    = "date"           // Date
)

const (
	Long  = "long"
	Short = "short"
)

// The rules' numbers, in one place: docs/API-CONTRACT.md prints them, the tests hold them.
const (
	oldPrice    = 10  // days: an older close says nothing about today
	oldAccounts = 300 // days: a company that reports every half-year has reported again by then
	corrected   = 2.0 // percent: a past figure that changed by more was corrected, not rounded
	correctedPt = 0.5 // the same in points, for a margin
	weakPct     = 5.0 // percent: earnings or revenue this much lower weaken a reason
	weakPoints  = 2.0 // points: so does a margin this much lower
	flat        = 0.5 // percent (points: a fifth): under it nothing moved
	priceMoved  = 1.0 // percent
)

// Condition is one "I'm wrong if …", fixed when the reason is saved.
type Condition struct {
	ID    string   `json:"id"` // "c1"
	Kind  string   `json:"kind"`
	Value *float64 `json:"value,omitempty"`
	Key   string   `json:"key,omitempty"`
	Date  string   `json:"date,omitempty"`
	Label string   `json:"label"` // the whole sentence, with the figures of that day

	BrokenOn string `json:"brokenOn,omitempty"` // the day the check found it broken; it stays broken
	BrokenAs string `json:"brokenAs,omitempty"` // what it said then
}

// Checked is a condition as it stands now.
type Checked struct {
	Condition
	State string `json:"state"`
	Text  string `json:"text"` // the numbers behind the state, or why there is none
}

// Fact is one figure then and now. Then is on today's share count.
type Fact struct {
	Key        string       `json:"key"`
	Label      string       `json:"label"`
	Then       value.Figure `json:"then"`
	Now        value.Figure `json:"now"`
	Change     *float64     `json:"change"`     // percent, or points for a figure in percent; null when it cannot be said
	ChangeText string       `json:"changeText"` // "+12%", "−3.2 points", "to a loss"
	Way        string       `json:"way"`        // better or worse for the reason; "" for a price or without a change
	Note       string       `json:"note"`       // corrected, no newer figure, another currency

	base, again float64 // then, as kept and as the source has it today
	comparable  bool
	moved       bool // the accounts' figure is a newer or a corrected one
}

// Answer is one of the three questions then and now.
type Answer struct {
	Key  string        `json:"key"` // business, cheap, pressure
	Then value.PartSum `json:"then"`
	Now  value.PartSum `json:"now"`
}

// Sign is a warning whose state changed.
type Sign struct {
	Key   string `json:"key"`
	Label string `json:"label"`
	Then  string `json:"then"`
	Now   string `json:"now"`
	Text  string `json:"text"`
}

// Result is a reason held against today.
type Result struct {
	State      string    `json:"state"`
	Headline   string    `json:"headline"`
	Why        []string  `json:"why"` // what else decided it, or is worth knowing
	OnlyPrice  bool      `json:"onlyPrice"`
	NewReport  bool      `json:"newReport"` // the accounts reach further than at the save
	Split      float64   `json:"split"`     // today's shares for one of then; 1 without a split
	Conditions []Checked `json:"conditions"`
	Facts      []Fact    `json:"facts"`
	Answers    []Answer  `json:"answers"` // [] for what has no accounts
	Signs      []Sign    `json:"signs"`
	PriceDate  string    `json:"priceDate"`
}

// present is what a reason is held against: a company or a bare market, now.
type present struct {
	company bool
	basis   value.Basis
	again   func(key, to string) (float64, bool)
	split   func(since string) float64
}

func (p present) splitSince(day string) float64 {
	if p.split == nil {
		return 1
	}
	return p.split(day)
}

func parse(s string) time.Time { t, _ := time.Parse(time.DateOnly, s); return t }

func day(t time.Time) string { return t.UTC().Format(time.DateOnly) }

func longDate(s string) string { return parse(s).Format("2 Jan 2006") }

func age(now time.Time, day string) int { return int(now.Sub(parse(day)) / (24 * time.Hour)) }

// judge holds what was kept against what is known now. It is pure: the same
// input always gives the same answer.
// savedOn is the day of the save, for a company nothing was measured of then.
func judge(then value.Basis, savedOn, side string, conds []Condition, p present, now time.Time) Result {
	r := Result{Why: []string{}, Conditions: []Checked{}, Facts: []Fact{}, Answers: []Answer{}, Signs: []Sign{}, PriceDate: p.basis.PriceDate}
	r.Split = p.splitSince(cmp.Or(then.PriceDate, savedOn))
	facts := map[string]*Fact{}
	for _, key := range []string{value.FigPrice, value.FigFrom52w, value.FigPE, value.FigEPS, value.FigRevenue, value.FigMargin, value.FigFCF,
		value.FigNetDebt, value.FigDebt} {
		a, ok1 := then.Figure(key)
		b, ok2 := p.basis.Figure(key)
		if !ok1 && !ok2 || key == value.FigDebt && a.Value == nil && b.Value == nil {
			continue
		}
		r.Facts = append(r.Facts, compare(key, a, b, side, r.Split, p.again))
	}
	for i := range r.Facts {
		f := &r.Facts[i]
		facts[f.Key] = f
		if f.Key != value.FigPrice && f.Key != value.FigFrom52w && f.Key != value.FigPE {
			r.NewReport = r.NewReport || f.Then.To != "" && f.Now.To > f.Then.To
		}
	}
	c := checker{then: then, p: p, facts: facts, split: r.Split, now: now}
	for _, x := range conds {
		r.Conditions = append(r.Conditions, c.check(x))
	}
	if p.company {
		r.Answers = []Answer{{"business", then.Business, p.basis.Business}, {"cheap", then.Cheap, p.basis.Cheap}, {"pressure", then.Pressure, p.basis.Pressure}}
		was := map[string]value.Warning{}
		for _, w := range then.Trap {
			was[w.Key] = w
		}
		for _, w := range p.basis.Trap {
			if old, ok := was[w.Key]; ok && old.State != w.State {
				r.Signs = append(r.Signs, Sign{w.Key, w.Label, old.State, w.State, w.Text})
			}
		}
	}
	r.decide(p, facts, side, now)
	return r
}

// compare sets one figure of then against now's.
func compare(key string, then, now value.Figure, side string, split float64, again func(string, string) (float64, bool)) Fact {
	f := Fact{Key: key, Label: now.Label, Then: then, Now: now}
	if f.Label == "" {
		f.Label = then.Label
	}
	if f.Then.Key == "" {
		f.Then.Why = "It was not kept then."
	}
	if f.Now.Key == "" {
		f.Now.Why = "There is none now."
	}
	if (key == value.FigPrice || key == value.FigEPS) && then.Value != nil && split != 1 {
		v := *then.Value / split
		f.Then.Value, f.Then.Text = &v, value.Say(key, then.Unit, v)
	}
	if f.Then.Value == nil || now.Value == nil {
		return f
	}
	if then.Unit != now.Unit {
		f.Note = "It is given in " + now.Unit + " now, not " + then.Unit + ", so the two cannot be compared."
		return f
	}
	f.comparable = true
	f.base = *f.Then.Value
	f.again = f.base
	accounts := key != value.FigPrice && key != value.FigFrom52w && key != value.FigPE
	if accounts && again != nil {
		if v, ok := again(key, then.To); ok && differs(key, f.base, v) {
			f.again, f.moved = v, true
			f.Note = "The source has corrected the old figure: for " + longDate(then.To) + " it now says " + value.Say(key, then.Unit, v) + "."
		}
	}
	if accounts && now.To == then.To && !f.moved {
		f.Note = "No newer figure yet."
	}
	f.moved = f.moved || accounts && now.To != then.To
	d, text := change(key, now.Unit, f.base, *now.Value)
	f.Change, f.ChangeText = d, text
	better := 0.0
	switch key {
	case value.FigEPS, value.FigRevenue, value.FigMargin, value.FigFCF:
		better = 1
	case value.FigNetDebt, value.FigDebt:
		better = -1
	}
	if side == Short {
		better = -better
	}
	if step := (*now.Value - f.base) * better; step != 0 && !still(d, now.Unit) {
		f.Way = "worse"
		if step > 0 {
			f.Way = "better"
		}
	}
	return f
}

// differs: the source's figure for the same past period is another one now.
func differs(key string, kept, today float64) bool {
	if key == value.FigMargin {
		return math.Abs(today-kept) > correctedPt
	}
	return math.Abs(today-kept) > max(math.Abs(kept), math.Abs(today))*corrected/100
}

func still(change *float64, unit string) bool {
	if change == nil {
		return false
	}
	if unit == "%" {
		return math.Abs(*change) < flat/5
	}
	return math.Abs(*change) < flat
}

// change is now against then, with the sign: in points for a figure in
// percent, else in percent, and in words when a percentage would mean nothing.
func change(key, unit string, then, now float64) (*float64, string) {
	if unit == "%" {
		d := now - then
		text := number(math.Abs(d)) + " points"
		if still(&d, unit) {
			return &d, "no change"
		}
		return &d, sign(d) + text
	}
	switch {
	case key == value.FigNetDebt && then <= 0 && now > 0:
		return nil, "now in debt"
	case key == value.FigNetDebt && then > 0 && now <= 0:
		return nil, "now more cash than debt"
	case key == value.FigNetDebt && then <= 0:
		if math.Abs(now-then) <= math.Abs(then)*flat/100 {
			return nil, "no change"
		}
		if now < then {
			return nil, "more cash"
		}
		return nil, "less cash"
	case then > 0 && now <= 0:
		return nil, "now negative"
	case then <= 0 && now > 0:
		return nil, "now positive"
	case then <= 0:
		if now > then {
			return nil, "less negative"
		}
		if now < then {
			return nil, "more negative"
		}
		return nil, "no change"
	}
	d := (now/then - 1) * 100
	if still(&d, unit) {
		return &d, "no change"
	}
	return &d, sign(d) + number(math.Abs(d)) + "%"
}

func sign(d float64) string {
	if d < 0 {
		return "−"
	}
	return "+"
}

// number has one decimal under ten and none above.
func number(v float64) string {
	if v >= 9.95 {
		return fmt.Sprintf("%.0f", v)
	}
	return strings.TrimSuffix(fmt.Sprintf("%.1f", v), ".0")
}

// checker answers one condition at a time.
type checker struct {
	then  value.Basis
	p     present
	facts map[string]*Fact
	split float64
	now   time.Time
}

// check says how a condition stands. One that was found broken stays broken:
// it did happen, and what it says now is told beside it.
func (c checker) check(x Condition) Checked {
	state, text := c.state(x)
	if x.BrokenOn != "" {
		if state == Broken {
			return Checked{x, Broken, text}
		}
		after := " Now: " + text
		if state == CantTell {
			after = ""
		}
		return Checked{x, Broken, "It broke on " + longDate(x.BrokenOn) + ". " + x.BrokenAs + after}
	}
	return Checked{x, state, text}
}

func (c checker) state(x Condition) (state, text string) {
	limit := 0.0
	if x.Value != nil {
		limit = *x.Value
	}
	switch x.Kind {
	case PriceBelow, PriceAbove:
		f, why := c.price()
		if why != "" {
			return CantTell, why
		}
		level, at := limit/c.split, *f.Now.Value
		text = f.Now.Text + " on " + longDate(f.Now.To)
		off := (at/level - 1) * 100
		if x.Kind == PriceAbove {
			off = -off
		}
		if c.split != 1 {
			text += ", after a share split; your line is " + value.Say(value.FigPrice, f.Now.Unit, level) + " on today's shares"
		}
		if off < 0 {
			return Broken, text + "."
		}
		return Holding, text + fmt.Sprintf(", %s%% away from your line.", number(off))
	case EarningsFall:
		return c.moved(value.FigEPS, "Earnings per share", func(base, now float64) (bool, bool) {
			return (1-now/base)*100 > limit, base > 0
		})
	case MarginFall:
		return c.moved(value.FigMargin, "Operating margin", func(base, now float64) (bool, bool) { return base-now > limit, true })
	case DebtRise:
		return c.moved(value.FigNetDebt, "Net debt", func(base, now float64) (bool, bool) {
			if base <= 0 {
				return now > 0, true
			}
			return (now/base-1)*100 > limit, true
		})
	case Warns:
		for _, w := range c.p.basis.Trap {
			if w.Key == x.Key {
				switch w.State {
				case "raised":
					return Broken, w.Text
				case "clear":
					return Holding, w.Text
				}
				return CantTell, w.Text
			}
		}
		return CantTell, "This warning is not checked for it now."
	case BusinessWorse:
		was, is := rank[c.then.Business.Verdict], rank[c.p.basis.Business.Verdict]
		if is == 0 || was == 0 {
			return CantTell, "Too few figures to judge the business now."
		}
		text = fmt.Sprintf("The answer is %s, %d of %d checks passed. When you saved it: %s, %d of %d.", word[c.p.basis.Business.Verdict],
			c.p.basis.Business.Passed, c.p.basis.Business.Made, word[c.then.Business.Verdict], c.then.Business.Passed, c.then.Business.Made)
		if is < was {
			return Broken, text
		}
		return Holding, text
	case DatePasses:
		if day(c.now) > x.Date {
			return Broken, longDate(x.Date) + " has passed."
		}
		return Holding, in(age(parse(x.Date), day(c.now))) + "."
	}
	return CantTell, "Foretrade no longer knows this condition."
}

func in(days int) string {
	switch days {
	case 0:
		return "That is today"
	case 1:
		return "Tomorrow"
	}
	return fmt.Sprintf("In %d days", days)
}

// The answers to a question, worst first; an unknown one has no rank.
var (
	rank = map[string]int{"fail": 1, "mixed": 2, "pass": 3}
	word = map[string]string{"fail": "no", "mixed": "partly", "pass": "yes"}
)

// price is the price fact, or why it cannot be used.
func (c checker) price() (*Fact, string) {
	f := c.facts[value.FigPrice]
	switch {
	case f == nil:
		return nil, "There is no price for it now."
	case f.Now.Value == nil:
		return nil, "There is no price for it now. " + f.Now.Why
	case age(c.now, f.Now.To) > oldPrice:
		return nil, "The last price here is from " + longDate(f.Now.To) + ", too old to tell."
	case c.then.Currency != "" && c.then.Currency != f.Now.Unit:
		return nil, "Your line is in " + c.then.Currency + " and the price is given in " + f.Now.Unit + " now."
	}
	return f, ""
}

// moved asks a figure of the accounts. When the source has corrected the old
// one since, the answer must be the same from both, or nobody can tell.
func (c checker) moved(key, name string, over func(base, now float64) (broken, meant bool)) (state, text string) {
	f := c.facts[key]
	switch {
	case f == nil:
		return CantTell, name + " is not in the accounts now."
	case f.Now.Value == nil:
		return CantTell, name + " is missing now. " + f.Now.Why
	case f.Then.Value == nil:
		return CantTell, name + " was missing when you saved it."
	case !f.comparable:
		return CantTell, f.Note
	case age(c.now, f.Now.To) > oldAccounts:
		return CantTell, "The newest figure here reaches " + longDate(f.Now.To) + ". A later report is missing, so nobody can tell yet."
	}
	broken, meant := over(f.base, *f.Now.Value)
	broken2, meant2 := over(f.again, *f.Now.Value)
	text = fmt.Sprintf("%s: %s then, %s now (to %s)", name, f.Then.Text, f.Now.Text, longDate(f.Now.To))
	if f.ChangeText != "" {
		text += ", " + f.ChangeText
	}
	text += "."
	if f.Note != "" {
		text += " " + f.Note
	}
	switch {
	case !meant || !meant2 || broken != broken2:
		return CantTell, text + " Against the corrected figure the answer is another one."
	case broken:
		return Broken, text
	}
	return Holding, text
}

// decide sums it up: broken, then weakening, then what cannot be told, and
// only then still true. An unknown never passes for fine.
func (r *Result) decide(p present, facts map[string]*Fact, side string, now time.Time) {
	var broken, unknown, weak []string
	for _, c := range r.Conditions {
		switch c.State {
		case Broken:
			broken = append(broken, c.Label)
		case CantTell:
			unknown = append(unknown, c.Text)
		}
	}
	for _, l := range []struct {
		key   string
		least float64
	}{{value.FigEPS, weakPct}, {value.FigRevenue, weakPct}, {value.FigMargin, weakPoints}} {
		f := facts[l.key]
		if f == nil || !f.comparable || !f.moved || f.Way != "worse" {
			continue
		}
		// Against the corrected figure: a correction is not a decline.
		d, _ := change(l.key, f.Now.Unit, f.again, *f.Now.Value)
		if step := *f.Now.Value - f.again; (step < 0) == (side != Short) && (d == nil || math.Abs(*d) >= l.least) {
			weak = append(weak, f.Label+": "+f.Then.Text+" then, "+f.Now.Text+" now.")
		}
	}
	if p.company {
		b := r.Answers[0]
		was, is := rank[b.Then.Verdict], rank[b.Now.Verdict]
		if is > 0 && was > 0 && (side != Short && is < was || side == Short && is > was) {
			weak = append(weak, fmt.Sprintf("“Is the business still good?” went from %s to %s.", word[b.Then.Verdict], word[b.Now.Verdict]))
		}
		if was > 0 && is == 0 {
			unknown = append(unknown, "Too few figures to judge the business now.")
		}
		if side != Short {
			for _, s := range r.Signs {
				if s.Now == "raised" && s.Key != "stale" {
					weak = append(weak, "New warning: "+s.Label+".")
				}
			}
		}
		f := facts[value.FigEPS]
		switch {
		case f == nil || f.Now.Value == nil:
			why := "There are no earnings to look at."
			if f != nil && f.Now.Why != "" {
				why = f.Now.Why
			}
			if !slices.ContainsFunc(unknown, func(said string) bool { return strings.Contains(said, why) }) {
				unknown = append(unknown, why)
			}
		case f.Then.Value == nil:
			unknown = append(unknown, "Its earnings were not known when you saved it, so there is nothing to compare with.")
		case !f.comparable:
			unknown = append(unknown, f.Note)
		case age(now, f.Now.To) > oldAccounts:
			unknown = append(unknown, "The newest accounts here reach "+longDate(f.Now.To)+". A later report is missing.")
		}
	} else if len(r.Conditions) == 0 {
		unknown = append(unknown, "It reports no accounts and you set no condition, so there is nothing Foretrade can check.")
	}
	price := facts[value.FigPrice]
	if p.company { // read with the accounts: an old close means nothing newer was read either
		if _, why := (checker{facts: facts, now: now}).price(); why != "" {
			unknown = append(unknown, why)
		}
	}
	unknown = unique(unknown)
	moved := price != nil && price.Change != nil && math.Abs(*price.Change) >= priceMoved && age(now, price.Now.To) <= oldPrice
	other := r.NewReport || len(r.Signs) > 0
	for _, f := range facts {
		other = other || f.moved
	}
	r.OnlyPrice = moved && !other && p.company
	aside := ""
	if moved && price.Change != nil {
		against := (*price.Change < 0) == (side != Short)
		way := "rose"
		if *price.Change < 0 {
			way = "fell"
		}
		if r.OnlyPrice {
			aside = fmt.Sprintf("Only the price moved: it %s %s%%.", way, number(math.Abs(*price.Change)))
		}
		if against && math.Abs(*price.Change) >= weakPct && len(broken) == 0 {
			if aside == "" {
				aside = fmt.Sprintf("The price %s %s%%.", way, number(math.Abs(*price.Change)))
			}
			aside += " A price against you is not by itself a broken reason, unless you said so."
		}
	}
	add := func(list []string) { r.Why = append(r.Why, list...) }
	switch {
	case len(broken) > 0:
		r.State = Broken
		r.Headline = "What you said would prove you wrong has happened: " + strings.Join(broken, "; ") + "."
		add(weak)
		add(unknown)
	case len(weak) > 0:
		r.State, r.Headline = Weakening, "Not broken, but the business is not where it was."
		if side == Short {
			r.Headline = "Not broken, but the business is doing better than when you saved it."
		}
		add(weak)
		add(unknown)
	case len(unknown) > 0:
		r.State, r.Headline = CantTell, "Can't tell right now. "+unknown[0]
		add(unknown[1:])
	default:
		r.State = StillTrue
		switch {
		case !p.company:
			r.Headline = "Nothing you said would prove you wrong has happened."
		case !r.NewReport:
			r.Headline = "No new report since you saved it, and nothing you set has happened."
			if len(r.Conditions) == 0 {
				r.Headline = "No new report since you saved it, so the business figures are the same."
			}
		default:
			r.Headline = "It has reported since, and the figures behind your reason hold up."
		}
	}
	if aside != "" {
		r.Why = append(r.Why, aside)
	}
}

func unique(in []string) []string {
	out := in[:0]
	seen := map[string]bool{}
	for _, s := range in {
		if !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	return out
}
