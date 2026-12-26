package value

import (
	"fmt"
	"math"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/vincenttanjaya/Foretrade/api/internal/market"
)

// States of one check.
const (
	pass    = "pass"
	fail    = "fail"
	unknown = "unknown" // the source has no figure for it
	notApp  = "na"      // it says nothing about this kind of company
)

// Verdicts of one part.
const (
	mixed = "mixed"
)

// How well a stock fits the idea "good business, cheap, under pressure".
const (
	Fits         = "fits"          // all three parts pass and the case against raises nothing serious
	FitsWarnings = "fits_warnings" // all three parts pass, with warnings to read first
	Close        = "close"         // two parts pass and the third is mixed
	NoFit        = "no"
	NotEnough    = "not_enough" // too few figures to say
)

// Check is one rule and how the company does on it.
type Check struct {
	Key       string `json:"key"`
	Label     string `json:"label"` // the rule: "Revenue is growing"
	State     string `json:"state"`
	Must      bool   `json:"must"` // the part cannot pass without it
	Text      string `json:"text"` // the numbers behind the state, or why there are none
	To        string `json:"to"`   // the day the figures reach
	Filed     string `json:"filed"`
	Estimated bool   `json:"filedEstimated"`
	Source    string `json:"source"`
	URL       string `json:"url"`
}

// Part is one of the three questions, answered by its own checks. The three
// are never added up.
type Part struct {
	Verdict string  `json:"verdict"` // pass, mixed, fail or unknown
	Passed  int     `json:"passed"`
	Failed  int     `json:"failed"`
	Unknown int     `json:"unknown"`
	Checks  []Check `json:"checks"`
}

// Warning is one argument against the stock.
type Warning struct {
	Key   string `json:"key"`
	Label string `json:"label"`
	State string `json:"state"` // raised, clear or unknown
	Text  string `json:"text"`
}

const (
	raised = "raised"
	clear_ = "clear"
)

// peers is what a company's sector looks like today.
type peers struct {
	n      int // others with a P/E
	pe     float64
	evN    int
	ev     float64
	retN   int
	ret6m  float64
	sector string
}

const minPeers = 4 // fewer than this is not a group to compare with

// peersOf is the sector's medians without the company itself, so one outlier
// is not compared with itself.
func peersOf(all []record, symbol string) peers {
	p := peers{sector: companies[symbol].Sector}
	if p.sector == "" {
		return p
	}
	var pe, ev, ret []float64
	for _, r := range all {
		if r.Symbol == symbol || companies[r.Symbol].Sector != p.sector {
			continue
		}
		if r.PE != nil {
			pe = append(pe, *r.PE)
		}
		if r.EVEBIT != nil && *r.EVEBIT > 0 {
			ev = append(ev, *r.EVEBIT)
		}
		if r.Ret6m != nil {
			ret = append(ret, *r.Ret6m)
		}
	}
	mid := func(v []float64) (int, float64) {
		if len(v) < minPeers {
			return len(v), 0
		}
		slices.Sort(v)
		return len(v), median(v)
	}
	p.n, p.pe = mid(pe)
	p.evN, p.ev = mid(ev)
	p.retN, p.ret6m = mid(ret)
	return p
}

// verdictOf: a failed "must" fails the part. Otherwise the part passes when at
// least two thirds of the checks that could be made pass, fails when under half
// do, and is unknown when a "must" or half the checks could not be made.
func verdictOf(checks []Check) Part {
	p := Part{Checks: checks}
	mustFail, mustUnknown := false, false
	for _, c := range checks {
		switch c.State {
		case pass:
			p.Passed++
		case fail:
			p.Failed++
			mustFail = mustFail || c.Must
		case unknown:
			p.Unknown++
			mustUnknown = mustUnknown || c.Must
		}
	}
	made := p.Passed + p.Failed
	switch {
	case mustFail:
		p.Verdict = fail
	case mustUnknown || made < 2 || p.Unknown > made:
		p.Verdict = unknown
	case p.Passed*3 >= made*2:
		p.Verdict = pass
	case p.Passed*2 >= made:
		p.Verdict = mixed
	default:
		p.Verdict = fail
	}
	return p
}

func sourceName(s string) string {
	switch s {
	case srcSEC:
		return "SEC filings"
	case srcYahoo:
		return "Yahoo Finance"
	}
	return s
}

// The thresholds, in one place: the page prints them, the tests hold them.
const (
	cashShare     = 50.0  // free cash flow as a percent of net income
	goodROIC      = 10.0  // percent
	goodBankROE   = 8.0   // percent
	marginSlip    = 2.0   // points
	steepFall     = -10.0 // percent: operating income (a bank's earnings) down this much fails the part alone
	sinceSlip     = -1.0  // percent: the twelve months since the last full year this much below it fails
	quarterSlip   = -5.0  // percent: a latest quarter this much below last year's fails
	belowOwn      = 15.0  // percent under its own median P/E
	lowThird      = 33.0  // percentile of its own P/E range
	fairPE        = 20.0  // a plain ceiling
	goodFCFYield  = 4.0   // percent
	fallYear      = 20.0  // percent below the 52-week high
	fall3y        = 25.0  // percent below the 3-year high
	lagIndex      = 10.0  // points behind the S&P 500 over six months
	lagPeers      = 5.0   // points behind the sector's middle
	lowRSI        = 40.0  //
	longPressure  = 60    // days since the high
	heavyDebt     = 3.0   // net debt over EBITDA
	thinCover     = 4.0   // operating income over interest
	moreShares    = 3.0   // percent in a year
	peakEarnings  = 1.5   // earnings over their own average
	peakMargin    = 1.4   // margin over its own average
	oneOffShare   = 130.0 // net income as a percent of taxed operating income
	missingShare  = 60.0  // the same: under it, something outside the business took much of the profit
	staleDays     = 200
	maxAccountAge = 550 // days: older accounts say nothing about today's price
)

type judge struct {
	r   record
	co  company
	p   peers
	now time.Time
}

func (j judge) src() string { return sourceName(j.r.Source) }

func (j judge) fromChange(c Check, x *change) Check {
	c.To, c.Filed, c.Estimated, c.Source, c.URL = x.Now.To, x.Now.Filed, x.Now.Estimated, j.src(), x.Now.URL
	return c
}

func (j judge) fromFigure(c Check, f *figure) Check {
	c.To, c.Filed, c.Estimated, c.Source, c.URL = f.To, f.Filed, f.Estimated, j.src(), f.URL
	return c
}

func (j judge) priced(c Check) Check {
	c.To, c.Source = j.r.PriceDate, "Yahoo Finance"
	return c
}

func state(ok bool) string {
	if ok {
		return pass
	}
	return fail
}

// num writes a number the way a reader says it: two decimals under 10, one
// under 100, none above.
func num(v float64) string {
	a := math.Abs(v)
	switch {
	case a < 9.995:
		return trimZeros(fmt.Sprintf("%.2f", v))
	case a < 99.95:
		return trimZeros(fmt.Sprintf("%.1f", v))
	}
	return trimZeros(fmt.Sprintf("%.0f", v))
}

func trimZeros(s string) string {
	if strings.Contains(s, ".") {
		s = strings.TrimRight(strings.TrimRight(s, "0"), ".")
	}
	if s == "-0" {
		return "0"
	}
	return strings.Replace(s, "-", "−", 1)
}

func pct(v float64) string {
	if math.Abs(v) >= 9.95 {
		return trimZeros(fmt.Sprintf("%.0f", v)) + "%"
	}
	return trimZeros(fmt.Sprintf("%.1f", v)) + "%"
}

func money(v float64, ccy string) string {
	sign, a := "", math.Abs(v)
	if v < 0 {
		sign = "−"
	}
	for _, u := range []struct {
		n float64
		s string
	}{{1e12, " trillion"}, {1e9, " billion"}, {1e6, " million"}} {
		if a >= u.n {
			return sign + ccy + " " + num(a/u.n) + u.s
		}
	}
	return sign + ccy + " " + num(a)
}

// few counts the others in a sector that is too small to compare with.
func few(n int) string {
	switch n {
	case 0:
		return "There is no other company"
	case 1:
		return "There is only one other company"
	}
	return fmt.Sprintf("There are only %d other companies", n)
}

func longDate(s string) string { return parse(s).Format("2 Jan 2006") }

func over(c *change) string {
	if c.Year {
		return "in the year to " + longDate(c.Now.To) + " against the year before"
	}
	return "in the twelve months to " + longDate(c.Now.To) + " against the twelve before"
}

func moved(p float64) string {
	switch {
	case p <= -100:
		return "turned negative" // "fell 108%" says nothing about a profit that became a loss
	case p >= 0.05:
		return "rose " + pct(p)
	case p <= -0.05:
		return "fell " + pct(-p)
	}
	return "was flat"
}

// slipped says what the twelve months since the last full year did to it when
// they are lower: Yahoo's few quarters often allow only full years to be
// compared, and the newest of those can be most of a year old. "" otherwise.
func slipped(c *change) string {
	if c.Since == nil || c.SincePct == nil || *c.SincePct >= sinceSlip {
		return ""
	}
	if *c.SincePct <= -100 {
		return " Since then it turned negative (the twelve months to " + longDate(c.Since.To) + ")."
	}
	return " Since then it fell: the twelve months to " + longDate(c.Since.To) + " were " + pct(-*c.SincePct) + " lower."
}

// growth is a check that a figure did not shrink. A steep fall in the core
// one fails the whole part: that business is not "still doing well".
func (j judge) growth(key, label, what string, c *change, core bool) Check {
	k := Check{Key: key, Label: label, State: unknown, Text: "The source has no two comparable years of " + strings.ToLower(what) + "."}
	if c == nil {
		return k
	}
	k = j.fromChange(k, c)
	switch {
	case c.Pct != nil:
		k.State, k.Text = state(*c.Pct >= 0), what+" "+moved(*c.Pct)+" "+over(c)+"."
		k.Must = core && *c.Pct <= steepFall
		if t := slipped(c); t != "" {
			k.State, k.Text = fail, k.Text+t
			k.Must = k.Must || core && *c.SincePct <= steepFall
		}
	case c.Now.V > 0:
		k.State, k.Text = pass, what+" turned positive "+over(c)+", so no growth rate can be stated."
	default:
		k.State, k.Text, k.Must = fail, what+" is negative, as it was a year before ("+longDate(c.Now.To)+").", core
	}
	return k
}

func (j judge) business() Part {
	r, ccy := j.r, j.r.Accounts
	prof := Check{Key: "profitable", Label: "It makes money", Must: true, State: unknown, Text: "The source has no full year of earnings per share."}
	if r.EPS != nil {
		prof = j.fromFigure(prof, r.EPS)
		prof.State = state(r.EPS.V > 0)
		verb := "It earned "
		if r.EPS.V <= 0 {
			verb = "It lost "
		}
		prof.Text = verb + money(math.Abs(r.EPS.V), ccy) + " a share in the twelve months to " + longDate(r.EPS.To) + "."
	}
	checks := []Check{prof, j.growth("revenue", "Revenue is growing", "Revenue", r.Revenue, false)}
	if j.co.Bank {
		checks = append(checks, j.growth("earnings", "Earnings are not shrinking", "Earnings per share", r.Earnings, true))
	} else {
		checks = append(checks, j.growth("operating", "Operating income is not shrinking", "Operating income", r.Operating, true))
	}
	latest := Check{Key: "latest", Label: "The latest report holds up", State: unknown, Text: "The source has no quarter or half-year to compare with a year earlier."}
	if c := r.EPSQuarter; c != nil {
		latest = j.fromChange(latest, c)
		span := "quarter"
		if parse(c.Now.To).Sub(parse(c.Now.From)) > 150*day {
			span = "half-year"
		}
		if c.Pct != nil {
			latest.State, latest.Text = state(*c.Pct >= quarterSlip), "Earnings per share "+moved(*c.Pct)+" in the "+span+" to "+longDate(c.Now.To)+" against a year earlier."
		} else {
			latest.State = state(c.Now.V > 0)
			latest.Text = "Earnings per share went from " + money(c.Then.V, ccy) + " to " + money(c.Now.V, ccy) + " in the " + span + " to " + longDate(c.Now.To) + "."
		}
	}
	checks = append(checks, latest)

	if j.co.Bank {
		k := Check{Key: "return", Label: fmt.Sprintf("Return on equity is %.0f%% or more", goodBankROE), State: unknown, Text: "No return on equity could be worked out."}
		if r.ROE != nil && r.EPS != nil {
			k = j.fromFigure(k, r.EPS)
			k.State, k.Text = state(*r.ROE >= goodBankROE), "It earned "+pct(*r.ROE)+" on its shareholders' equity."
		}
		return verdictOf(append(checks, k,
			Check{Key: "cash", Label: "Profit arrives as cash", State: notApp, Text: "A bank's or insurer's cash flow does not show this."}))
	}

	cash := Check{Key: "cash", Label: "Profit arrives as cash", State: unknown, Text: "The source has no full year of cash flow."}
	if r.FCF != nil {
		cash = j.fromFigure(cash, r.FCF)
		cash.State = state(r.FCF.V > 0 && (r.FCFToNet == nil || *r.FCFToNet >= cashShare))
		cash.Text = "Free cash flow was " + money(r.FCF.V, ccy) + " in the twelve months to " + longDate(r.FCF.To)
		if r.FCFToNet != nil {
			cash.Text += ", " + pct(*r.FCFToNet) + " of net income"
		}
		cash.Text += "."
	}
	ret := Check{Key: "return", Label: fmt.Sprintf("Return on capital is %.0f%% or more", goodROIC), State: unknown, Text: "No return on capital could be worked out."}
	if r.ROIC != nil && r.Operating != nil {
		ret = j.fromChange(ret, r.Operating)
		ret.State, ret.Text = state(*r.ROIC >= goodROIC), "After tax, operations earned "+pct(*r.ROIC)+" on the capital put in (equity plus net debt)."
	}
	mar := Check{Key: "margin", Label: "Margins are holding", State: unknown, Text: "The source has no two years of margins to compare."}
	if r.Margin != nil && r.MarginThen != nil {
		mar.State = state(*r.Margin >= *r.MarginThen-marginSlip)
		mar.Text = "Operating margin is " + pct(*r.Margin) + ", against " + pct(*r.MarginThen) + " a year before."
		mar.To, mar.Source = r.MarginTo, j.src()
	}
	return verdictOf(append(checks, cash, ret, mar))
}

func (j judge) cheap() Part {
	r := j.r
	pe := Check{Key: "pe", Label: fmt.Sprintf("P/E is %.0f or less", fairPE), Must: false, State: unknown, Text: "There is no P/E."}
	has := Check{Key: "earnings", Label: "It has a meaningful P/E", Must: true, State: unknown, Text: "The source has no full year of earnings per share."}
	switch {
	case r.NoPE != "":
		has.Text = r.NoPE
	case r.EPS != nil && r.EPS.V <= 0:
		has = j.fromFigure(has, r.EPS)
		has.State, has.Text = fail, "It lost money over the last twelve months, so a P/E has no meaning."
		pe.State, pe.Text = notApp, "No P/E for a loss."
	case r.PE != nil && j.co.Coins:
		has = j.fromFigure(has, r.EPS)
		has.State, has.Text = fail, "Its result is mostly the change in value of the coins it holds, so its P/E says little."
		pe.State, pe.Text = notApp, "Its P/E of "+num(*r.PE)+" follows coin prices, not a business."
	case r.PE != nil:
		has, pe = j.fromFigure(has, r.EPS), j.fromFigure(pe, r.EPS)
		has.State = pass
		has.Text = "P/E " + num(*r.PE) + ": the price of " + longDate(r.PriceDate) + " over earnings for the twelve months to " + longDate(r.EPS.To) + "."
		if r.EPS.Form == perShareForm {
			has.Text += " Yahoo has no per-share figure for the newest quarter yet, so that one is its net income over the share count."
		}
		pe.State, pe.Text = state(*r.PE <= fairPE), "It costs "+num(*r.PE)+" times its earnings."
	}

	own := Check{Key: "own_median", Label: fmt.Sprintf("P/E is %.0f%% or more below its own usual level", belowOwn), State: unknown,
		Text: "There are under two years of P/E history, so it has no usual level yet."}
	low := Check{Key: "own_range", Label: "P/E is in the lower third of its own range", State: unknown, Text: own.Text}
	if has.State == fail {
		own.State, own.Text, low.State, low.Text = notApp, has.Text, notApp, has.Text
	} else if h := r.PEHistory; h != nil && r.PE != nil {
		off := (1 - *r.PE/h.Median) * 100
		side := pct(off) + " below"
		if off < 0 {
			side = pct(-off) + " above"
		}
		own, low = j.priced(own), j.priced(low)
		own.State = state(off >= belowOwn)
		own.Text = fmt.Sprintf("P/E %s is %s its own median of %s since %s (%d weeks).", num(*r.PE), side, num(h.Median), longDate(h.Since), h.Weeks)
		low.State = state(h.Percentile <= lowThird)
		cheaper := fmt.Sprintf("cheaper in %s of %d weeks", pct(h.Percentile), h.Weeks)
		if h.Percentile < 0.5 {
			cheaper = fmt.Sprintf("hardly ever cheaper in %d weeks", h.Weeks)
		}
		low.Text = "It was " + cheaper + "; its P/E ran from " + num(h.Low) + " to " + num(h.High) + "."
	}

	peer := Check{Key: "peers", Label: "P/E is below its sector's middle", State: unknown, Text: "We have not sorted this company into a sector, so it has no peers here."}
	switch {
	case has.State == fail:
		peer.State, peer.Text = notApp, has.Text
	case j.p.sector != "" && j.p.n < minPeers:
		peer.Text = few(j.p.n) + " in " + j.p.sector + " with a P/E: too few to compare."
	case j.p.sector != "" && r.PE != nil:
		peer = j.priced(peer)
		peer.State = state(*r.PE < j.p.pe)
		peer.Text = fmt.Sprintf("The middle P/E of %d others in %s is %s.", j.p.n, j.p.sector, num(j.p.pe))
	}
	checks := []Check{has, pe, own, low, peer}

	yield := Check{Key: "fcf_yield", Label: fmt.Sprintf("Free cash flow yields %.0f%% or more", goodFCFYield), State: unknown, Text: "No free cash flow yield could be worked out."}
	switch {
	case j.co.Bank:
		yield.State, yield.Text = notApp, "Free cash flow does not describe a bank or insurer."
	case r.FCFYield != nil:
		yield = j.fromFigure(yield, r.FCF)
		yield.State, yield.Text = state(*r.FCFYield >= goodFCFYield), "A year's free cash flow is "+pct(*r.FCFYield)+" of what the whole company costs."
	}
	return verdictOf(append(checks, yield))
}

func (j judge) pressure() Part {
	r := j.r
	year := Check{Key: "from_52w", Label: fmt.Sprintf("%.0f%% or more below its 52-week high", fallYear), Must: true, State: unknown, Text: "No 52-week high."}
	if d := r.From52w; d != nil {
		year = j.priced(year)
		year.State = state(-d.Pct >= fallYear)
		year.Text = fmt.Sprintf("%s below its high of %s.", pct(-d.Pct), longDate(d.Date))
		if r.Short52w {
			year.Text += " It has been listed for less than a year."
		}
	}
	three := Check{Key: "from_3y", Label: fmt.Sprintf("%.0f%% or more below its 3-year high", fall3y), State: unknown, Text: "It has under three years of prices."}
	if d := r.From3y; d != nil {
		three = j.priced(three)
		three.State, three.Text = state(-d.Pct >= fall3y), fmt.Sprintf("%s below its high of %s.", pct(-d.Pct), longDate(d.Date))
	}
	lag := Check{Key: "vs_index", Label: fmt.Sprintf("%.0f points or more behind the S&P 500 over six months", lagIndex), State: unknown, Text: "No six months of prices to compare."}
	if r.Ret6m != nil && r.Index6m != nil {
		lag = j.priced(lag)
		lag.State = state(*r.Index6m-*r.Ret6m >= lagIndex)
		lag.Text = "It " + moved(*r.Ret6m) + " in six months; the S&P 500 " + moved(*r.Index6m) + "."
		if r.Currency != "USD" {
			lag.Text += " Each in its own currency."
		}
	}
	sect := Check{Key: "vs_sector", Label: fmt.Sprintf("%.0f points or more behind its sector over six months", lagPeers), State: unknown, Text: "We have not sorted this company into a sector, so it has no peers here."}
	switch {
	case j.p.sector != "" && j.p.retN < minPeers:
		sect.Text = few(j.p.retN) + " in " + j.p.sector + " with prices here: too few to compare."
	case j.p.sector != "" && r.Ret6m != nil:
		sect = j.priced(sect)
		sect.State = state(j.p.ret6m-*r.Ret6m >= lagPeers)
		sect.Text = fmt.Sprintf("It %s; the middle of %d others in %s %s.", moved(*r.Ret6m), j.p.retN, j.p.sector, moved(j.p.ret6m))
	}
	rsi := Check{Key: "rsi", Label: fmt.Sprintf("14-day RSI is %.0f or less", lowRSI), State: unknown, Text: "Too few prices for an RSI."}
	if r.RSI != nil {
		rsi = j.priced(rsi)
		rsi.State, rsi.Text = state(*r.RSI <= lowRSI), "RSI is "+num(math.Round(*r.RSI))+": "+map[bool]string{true: "sellers have had the upper hand lately.", false: "the selling is not fresh."}[*r.RSI <= lowRSI]
	}
	days := Check{Key: "days", Label: fmt.Sprintf("%d days or more since its 52-week high", longPressure), State: unknown, Text: "No 52-week high."}
	if r.DaysSince != nil {
		days = j.priced(days)
		days.State, days.Text = state(*r.DaysSince >= longPressure), fmt.Sprintf("Its high was %d days ago.", *r.DaysSince)
	}
	return verdictOf([]Check{year, three, lag, sect, rsi, days})
}

// trap argues the other side: every reason its low price may be deserved that
// can be read from the accounts, and those that cannot, said as such.
func (j judge) trap() []Warning {
	r, ccy := j.r, j.r.Accounts
	var out []Warning
	add := func(key, label string, known, bad bool, text, none string) {
		w := Warning{Key: key, Label: label, State: unknown, Text: none}
		if known {
			w.State, w.Text = clear_, text
			if bad {
				w.State = raised
			}
		}
		out = append(out, w)
	}

	falling, text := false, ""
	known := r.Earnings != nil
	if known {
		c := r.Earnings
		since := slipped(c)
		falling = c.Pct != nil && *c.Pct < 0 || c.Now.V <= 0 || since != ""
		text = "Earnings per share went from " + money(c.Then.V, ccy) + " to " + money(c.Now.V, ccy) + " " + over(c) + "." + since
		if falling {
			text += " A low P/E on falling earnings can rise by itself."
		}
	}
	add("eps_falling", "Earnings are falling", known, falling, text, "The source has no two comparable years of earnings per share.")

	known = r.Margin != nil && r.MarginThen != nil
	text = ""
	bad := false
	if known {
		bad = *r.Margin < *r.MarginThen-0.5
		text = "Operating margin went from " + pct(*r.MarginThen) + " to " + pct(*r.Margin) + " in a year."
	}
	none := "The source has no two years of margins to compare."
	if j.co.Bank {
		known, none = false, "A bank's or insurer's margin is not comparable here."
	}
	add("margins", "Margins are shrinking", known, bad, text, none)

	known = r.RevQuarter != nil && r.RevQuarter.Pct != nil && r.RevBefore != nil
	text, bad = "", false
	if known {
		now, before := *r.RevQuarter.Pct, *r.RevBefore
		bad = now < before-3
		than := "the report before"
		if r.BeforeYear {
			than = "its last full year"
		}
		text = "Revenue growth was " + pct(now) + " in the latest report, against " + pct(before) + " in " + than + "."
	}
	add("slowing", "Growth is slowing", known, bad, text, "The source has too few quarters to see growth speeding up or slowing.")

	known = r.NetDebt != nil && (r.NetDebt.V <= 0 || r.DebtToOp != nil || r.Cover != nil)
	text, bad = "", false
	if known {
		if r.NetDebt.V <= 0 {
			text = "It holds " + money(-r.NetDebt.V, ccy) + " more cash than debt (" + longDate(r.NetDebt.To) + ")."
		} else {
			text = "Net debt is " + money(r.NetDebt.V, ccy) + " (" + longDate(r.NetDebt.To) + ")"
			if r.DebtToOp != nil {
				bad = *r.DebtToOp > heavyDebt
				text += ", " + num(*r.DebtToOp) + " times a year's EBITDA"
			}
			if r.Cover != nil {
				bad = bad || *r.Cover < thinCover
				text += "; operating income covers interest " + num(*r.Cover) + " times"
			}
			text += "."
		}
	}
	none = "The source has no debt and cash figures to work with."
	if j.co.Bank {
		known, none = false, "Debt is a bank's or insurer's raw material. Read its capital ratio instead; it is not measured here."
	}
	add("debt", "Debt is heavy", known, bad, text, none)

	known = r.Shares != nil && r.Shares.Pct != nil
	text, bad = "", false
	if known {
		bad = *r.Shares.Pct >= moreShares
		text = "The diluted share count " + moved(*r.Shares.Pct) + " in a year."
	}
	add("dilution", "New shares dilute owners", known, bad, text, "The source has no share count a year apart.")

	known = r.EPS != nil && r.EPS.V > 0 && r.Normal != nil && *r.Normal > 0 || r.EPS != nil && r.EPS.V > 0 && r.Normal != nil && j.co.Cyclical
	text, bad = "", false
	if known {
		times := 0.0
		if *r.Normal > 0 {
			times = r.EPS.V / *r.Normal
		}
		bad = *r.Normal <= 0 || times >= peakEarnings
		if r.Margin != nil && r.MarginAvg != nil && *r.MarginAvg > 0 && *r.Margin >= peakMargin**r.MarginAvg {
			bad = true
		}
		text = fmt.Sprintf("Its average over %d full years was %s a share; it now earns %s.", r.NormalN, money(*r.Normal, ccy), money(r.EPS.V, ccy))
		if pe := j.normalPE(); pe != nil {
			text += " On that average the P/E would be " + num(*pe) + "."
		}
		if bad && j.co.Cyclical {
			text += " Its profits move with a cycle, so the P/E looks lowest near the top."
		}
	}
	add("peak", "Earnings may be at a peak", known, bad, text, "Under three full years of earnings: no average to compare with.")

	known = r.OneOff != nil
	text, bad = "", false
	if known {
		bad = *r.OneOff >= oneOffShare
		text = "Net income is " + pct(*r.OneOff) + " of what operations earned after tax."
		if bad {
			text += " Part of the profit came from outside the business (a sale, a revaluation, a tax credit), so the P/E looks lower than it is."
		} else if *r.OneOff < missingShare {
			text += " Interest, tax or a one-off charge such as a write-down took the rest. If it does not come back, the P/E looks higher than it is."
		}
	}
	add("one_off", "Profit includes one-off gains", known, bad, text, "The source has no operating income to set net income against.")

	known = r.FCF != nil && r.FCFToNet != nil
	text, bad = "", false
	if known {
		bad = *r.FCFToNet < cashShare
		text = "Free cash flow was " + pct(*r.FCFToNet) + " of net income."
	}
	add("cash_gap", "Profit does not turn into cash", known, bad, text, "No full year of cash flow and net income.")

	w := Warning{Key: "restatement", Label: "Its accounts were corrected or late", State: unknown, Text: "Not checked: Yahoo Finance does not say. Look for a restatement or a late filing yourself."}
	if f := r.Filings; f != nil {
		w.State, w.Text = clear_, "No notice in the last two years that earlier accounts cannot be relied on, and no late filing (checked "+longDate(f.Checked)+")."
		var bits []string
		if f.NonReliance != nil {
			bits = append(bits, "On "+longDate(*f.NonReliance)+" it told the SEC that earlier accounts should not be relied on")
		}
		if f.Late != nil {
			bits = append(bits, "it gave notice of a late filing on "+longDate(*f.Late))
		}
		if f.Amended != nil {
			bits = append(bits, "it amended a report on "+longDate(*f.Amended)+" (often harmless)")
		}
		if len(bits) > 0 {
			t := strings.Join(bits, "; ")
			w.Text = strings.ToUpper(t[:1]) + t[1:] + "."
			if f.NonReliance != nil || f.Late != nil {
				w.State = raised
			}
		}
	}
	out = append(out, w)

	newest := j.newestAccounts()
	known = !newest.IsZero()
	text, bad = "", false
	if known {
		age := int(j.now.Sub(newest) / day)
		bad = age > staleDays
		text = fmt.Sprintf("The newest earnings here reach %s, %d days ago.", newest.Format("2 Jan 2006"), age)
		if bad {
			text += " Something may have changed since."
		}
	}
	add("stale", "The accounts are old", known, bad, text, "No accounts.")
	return append(out, Warning{Key: "one_customer", Label: "It depends on a few customers", State: unknown,
		Text: "Not measured: no free source states customer shares. It is in the risk section of the annual report."})
}

// normalPE is the price over the average of its full years' earnings.
func (j judge) normalPE() *float64 {
	r := j.r
	if r.PE == nil || r.EPS == nil || r.Normal == nil || *r.Normal <= 0 {
		return nil
	}
	return ptr(*r.PE * r.EPS.V / *r.Normal)
}

func (j judge) newestAccounts() time.Time {
	var t time.Time
	for _, q := range j.r.Quarters {
		if q.EPS != nil {
			t = later(t, parse(q.To))
		}
	}
	if j.r.EPS != nil {
		t = later(t, parse(j.r.EPS.To))
	}
	return t
}

// Snapshot is everything known about one company: what the page, the trade
// page's card, Today and the chat read.
type Snapshot struct {
	Symbol    string  `json:"symbol"`
	Name      string  `json:"name"`
	Venue     string  `json:"venue"`
	Perp      bool    `json:"perp"` // trades as a perpetual
	Region    string  `json:"region"`
	Sector    string  `json:"sector"` // our own coarse group, "" when not sorted
	Cyclical  bool    `json:"cyclical"`
	Currency  string  `json:"currency"`
	Accounts  string  `json:"accountsCurrency"`
	Price     float64 `json:"price"`
	PriceDate string  `json:"priceDate"`
	HighOn    string  `json:"high52wOn"` // the day of its 52-week high, "" without prices

	Fit      string    `json:"fit"`
	Reason   string    `json:"reason"`  // why there is not enough data
	Summary  string    `json:"summary"` // one sentence, for the chat and Today
	Business Part      `json:"business"`
	Cheap    Part      `json:"cheap"`
	Pressure Part      `json:"pressure"`
	Trap     []Warning `json:"trap"`
	Raised   int       `json:"warnings"` // how many of Trap are raised
	Serious  bool      `json:"serious"`  // one of those undermines the low P/E itself

	Measures  []Measure     `json:"measures"`
	Quarters  []quarter     `json:"quarters"`
	PEHistory *ratioHistory `json:"peHistory"`
	Prices    []Point       `json:"prices"`
	Leverage  *Leverage     `json:"leverage"`

	Source     string     `json:"source"`
	SourceURL  string     `json:"sourceUrl"`
	MeasuredAt *time.Time `json:"measuredAt"` // null: never measured
	Tested     string     `json:"tested"`     // what is known about how such picks did
}

// Measure is one number with where and when it comes from.
type Measure struct {
	Key       string  `json:"key"`
	Group     string  `json:"group"` // valuation, growth, quality, balance, price
	Label     string  `json:"label"`
	Value     float64 `json:"value"`
	Unit      string  `json:"unit"` // x, %, pts, days or a currency
	Text      string  `json:"text"` // the value as written: "14.2×"
	Note      string  `json:"note"`
	To        string  `json:"to"`
	Filed     string  `json:"filed"`
	Estimated bool    `json:"filedEstimated"`
	Source    string  `json:"source"`
	URL       string  `json:"url"`
}

// Leverage is what the stock's own moves would do to a leveraged long.
type Leverage struct {
	Days  int    `json:"days"` // starting days counted
	Dips  []dip  `json:"dips"`
	Worst *drop  `json:"worstDay"`
	Text  string `json:"text"`
}

func yahooPage(symbol string) string {
	return "https://finance.yahoo.com/quote/" + url.PathEscape(symbol) + "/financials"
}

const tested = "Whether these rules pick winners is not proven. The ideas page keeps the score under \"Has this worked?\": every pick against its home index and against the rest of the list, and the same rules run on past dates, which flatters them, because only companies that still exist can be tested."

func assess(r record, info market.AssetInfo, p peers, measuredAt, now time.Time) Snapshot {
	j := judge{r: r, co: companies[r.Symbol], p: p, now: now}
	s := Snapshot{Symbol: r.Symbol, Name: info.Name, Venue: info.VenueName(), Perp: hasPerp(info), Sector: j.co.Sector, Cyclical: j.co.Cyclical,
		Currency: r.Currency, Accounts: r.Accounts, Price: r.Price, PriceDate: r.PriceDate,
		Business: j.business(), Cheap: j.cheap(), Pressure: j.pressure(), Trap: j.trap(),
		Measures: j.measures(), Quarters: r.Quarters, PEHistory: r.PEHistory, Prices: r.Prices,
		Source: sourceName(r.Source), Tested: tested}
	if !measuredAt.IsZero() {
		s.MeasuredAt = &measuredAt
	}
	if info.Listing != nil {
		s.Region = info.Listing.Region
		s.SourceURL = yahooPage(info.Listing.Yahoo)
	}
	if r.Source == srcSEC && r.CIK > 0 {
		s.SourceURL = fmt.Sprintf("https://www.sec.gov/cgi-bin/browse-edgar?action=getcompany&CIK=%010d&type=10-", r.CIK)
	}
	if r.From52w != nil {
		s.HighOn = r.From52w.Date
	}
	if t := j.newestAccounts(); !t.IsZero() && now.Sub(t) > maxAccountAge*day {
		s.Business.Verdict, s.Cheap.Verdict = unknown, unknown // two years old: about another company
	}
	for _, w := range s.Trap {
		if w.State != raised {
			continue
		}
		s.Raised++
		switch w.Key {
		case "eps_falling", "peak", "one_off", "restatement":
			s.Serious = true
		}
	}
	s.Fit = fit(s)
	s.Leverage = leverage(r)
	s.Summary = summary(s, r)
	return s
}

func fit(s Snapshot) string {
	v := []string{s.Business.Verdict, s.Cheap.Verdict, s.Pressure.Verdict}
	n := map[string]int{}
	for _, x := range v {
		n[x]++
	}
	switch {
	case n[fail] > 0: // a clear no stays a no, whatever else is missing
		return NoFit
	case n[unknown] > 0:
		return NotEnough
	case n[pass] == 3 && !s.Serious && s.Raised <= 1:
		return Fits
	case n[pass] == 3:
		return FitsWarnings
	case n[pass] == 2:
		return Close
	}
	return NoFit
}

func summary(s Snapshot, r record) string {
	word := map[string]string{pass: "passes", mixed: "is mixed", fail: "fails", unknown: "is unknown"}
	out := fmt.Sprintf("%s: business %s, price %s, pressure %s", s.Name, word[s.Business.Verdict], word[s.Cheap.Verdict], word[s.Pressure.Verdict])
	if r.PE != nil {
		out += "; P/E " + num(*r.PE)
		if r.PEHistory != nil {
			out += " against its own median of " + num(r.PEHistory.Median)
		}
	}
	if r.From52w != nil {
		out += ", " + pct(-r.From52w.Pct) + " below its 52-week high"
	}
	switch s.Raised {
	case 0:
	case 1:
		out += "; 1 warning"
	default:
		out += fmt.Sprintf("; %d warnings", s.Raised)
	}
	return out + " (prices to " + longDate(r.PriceDate) + ")."
}

func leverage(r record) *Leverage {
	if len(r.Dips) == 0 {
		return nil
	}
	l := &Leverage{Days: r.DipDays, Dips: r.Dips, Worst: r.WorstDay}
	five := r.Dips[0]
	l.Text = fmt.Sprintf("At 20×, a 5%% fall takes the whole margin, however good the business is, and an exchange closes the position before that. Counting from each of the last %d trading days with a month after it, this stock fell 5%% or more within a week %s of the time, and within a month %s of the time.",
		r.DipDays, pct(five.Week), pct(five.Month))
	if five.Month == 0 {
		l.Text += " That it did not in this window does not mean it cannot."
	}
	return l
}

func (j judge) measures() []Measure {
	r := j.r
	out := []Measure{}
	acct := func(group, key, label string, v float64, unit, text, note string, f *figure) {
		out = append(out, Measure{Key: key, Group: group, Label: label, Value: v, Unit: unit, Text: text, Note: note,
			To: f.To, Filed: f.Filed, Estimated: f.Estimated, Source: j.src(), URL: f.URL})
	}
	price := func(group, key, label string, v float64, unit, text, note string) {
		out = append(out, Measure{Key: key, Group: group, Label: label, Value: v, Unit: unit, Text: text, Note: note, To: r.PriceDate, Source: "Yahoo Finance"})
	}
	x := func(v float64) string { return num(v) + "×" }
	signed := func(v float64) string {
		if s := pct(v); v > 0 && s != "0%" {
			return "+" + s
		}
		return pct(v)
	}
	grew := func(v float64) string {
		if v <= -100 {
			return "a loss"
		}
		return signed(v)
	}
	if r.PE != nil {
		acct("valuation", "pe", "P/E, last twelve months", *r.PE, "x", x(*r.PE), "Price over diluted earnings per share.", r.EPS)
	}
	if h := r.PEHistory; h != nil {
		price("valuation", "peMedian", "Its own median P/E", h.Median, "x", x(h.Median), fmt.Sprintf("%d weeks since %s.", h.Weeks, longDate(h.Since)))
	}
	if j.p.n >= minPeers {
		price("valuation", "pePeers", "Middle P/E of its sector", j.p.pe, "x", x(j.p.pe), fmt.Sprintf("%d others in %s.", j.p.n, j.p.sector))
	}
	if pe := j.normalPE(); pe != nil {
		acct("valuation", "peNormal", "P/E on average earnings", *pe, "x", x(*pe), fmt.Sprintf("Over %d full years.", r.NormalN), r.EPS)
	}
	if r.EVEBIT != nil && r.Operating != nil {
		note := "Price of the whole company with its net debt, over operating income."
		if h := r.EVHistory; h != nil {
			note += " Its own median is " + x(h.Median) + "."
		}
		acct("valuation", "evEbit", "EV/EBIT", *r.EVEBIT, "x", x(*r.EVEBIT), note, &r.Operating.Now)
	}
	if r.FCFYield != nil {
		acct("valuation", "fcfYield", "Free cash flow yield", *r.FCFYield, "%", pct(*r.FCFYield), "", r.FCF)
	}
	if r.PB != nil && j.co.Bank && r.EPS != nil {
		acct("valuation", "pb", "Price to book", *r.PB, "x", x(*r.PB), "", r.EPS)
	}
	if r.Cap != nil {
		note := "Price times the diluted share count."
		if r.CapUSD != nil && r.Currency != "USD" {
			note += " About " + money(*r.CapUSD, "USD") + "."
		}
		price("valuation", "marketCap", "Market value", *r.Cap, r.Currency, money(*r.Cap, r.Currency), note)
	}
	for _, g := range []struct {
		key, label string
		c          *change
	}{{"revenueGrowth", "Revenue growth", r.Revenue}, {"operatingGrowth", "Operating income growth", r.Operating}, {"epsGrowth", "Earnings per share growth", r.Earnings},
		{"revenueQuarter", "Revenue growth, latest report", r.RevQuarter}, {"epsQuarter", "Earnings per share growth, latest report", r.EPSQuarter}} {
		if g.c != nil && g.c.Pct != nil {
			acct("growth", g.key, g.label, *g.c.Pct, "%", grew(*g.c.Pct), "From "+longDate(g.c.Now.From)+" to "+longDate(g.c.Now.To)+".", &g.c.Now)
		}
	}
	if r.Margin != nil && r.Operating != nil {
		note := ""
		if r.MarginThen != nil {
			note = "A year before: " + pct(*r.MarginThen) + "."
		}
		acct("quality", "margin", "Operating margin", *r.Margin, "%", pct(*r.Margin), note, &r.Operating.Now)
	}
	if r.ROIC != nil && r.Operating != nil {
		acct("quality", "roic", "Return on capital", *r.ROIC, "%", pct(*r.ROIC), "Operating income after tax, over equity plus net debt.", &r.Operating.Now)
	}
	if r.ROE != nil && r.EPS != nil {
		acct("quality", "roe", "Return on equity", *r.ROE, "%", pct(*r.ROE), "", r.EPS)
	}
	if r.FCF != nil {
		acct("quality", "fcf", "Free cash flow", r.FCF.V, r.Accounts, money(r.FCF.V, r.Accounts), "Twelve months.", r.FCF)
	}
	if r.NetDebt != nil {
		label, v := "Net debt", r.NetDebt.V
		if v < 0 {
			label, v = "Net cash", -v
		}
		acct("balance", "netDebt", label, v, r.Accounts, money(v, r.Accounts), "", r.NetDebt)
	}
	if r.DebtToOp != nil && r.NetDebt.V > 0 {
		acct("balance", "netDebtEbitda", "Net debt to EBITDA", *r.DebtToOp, "x", x(*r.DebtToOp), "", r.NetDebt)
	}
	if r.Cover != nil && r.Operating != nil {
		acct("balance", "cover", "Interest cover", *r.Cover, "x", x(*r.Cover), "Operating income over interest.", &r.Operating.Now)
	}
	if r.Shares != nil && r.Shares.Pct != nil {
		acct("balance", "shares", "Share count, one year", *r.Shares.Pct, "%", signed(*r.Shares.Pct), "Diluted.", &r.Shares.Now)
	}
	if r.From52w != nil {
		price("price", "from52w", "From its 52-week high", r.From52w.Pct, "%", signed(r.From52w.Pct), "High on "+longDate(r.From52w.Date)+".")
	}
	if r.From3y != nil {
		price("price", "from3y", "From its 3-year high", r.From3y.Pct, "%", signed(r.From3y.Pct), "High on "+longDate(r.From3y.Date)+".")
	}
	if r.Ret6m != nil {
		note := ""
		if r.Index6m != nil {
			note = "S&P 500: " + signed(*r.Index6m) + "."
		}
		price("price", "ret6m", "Price change, six months", *r.Ret6m, "%", signed(*r.Ret6m), note)
	}
	if r.RSI != nil {
		price("price", "rsi", "RSI, 14 days", *r.RSI, "", num(math.Round(*r.RSI)), "")
	}
	if r.Vol != nil {
		price("price", "volatility", "Volatility a year", *r.Vol, "%", pct(*r.Vol), "From a year of daily closes.")
	}
	return out
}
