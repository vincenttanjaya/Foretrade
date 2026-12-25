package value

import (
	"math"
	"strings"
	"testing"
	"time"

	"github.com/vincenttanjaya/Foretrade/api/internal/market"
	"github.com/vincenttanjaya/Foretrade/api/internal/yahoo"
)

// bars is a chart of weekdays ending on end whose close on day i of n is at(i/n).
func bars(end time.Time, years int, ccy string, at func(x float64) float64) yahoo.Chart {
	start := end.AddDate(-years, 0, 0)
	n := end.Sub(start).Hours() / 24
	var out []yahoo.Bar
	for d := start; !d.After(end); d = d.AddDate(0, 0, 1) {
		if d.Weekday() == time.Saturday || d.Weekday() == time.Sunday {
			continue
		}
		c := at(d.Sub(start).Hours() / 24 / n)
		out = append(out, yahoo.Bar{T: d.Add(20 * time.Hour), O: c, H: c * 1.005, L: c * 0.995, C: c, Adj: c, V: 1000})
	}
	return yahoo.Chart{Meta: yahoo.Meta{Currency: ccy, Timezone: "America/New_York"}, Bars: out}
}

// steady builds five years of quarterly accounts whose earnings grow by g a year.
func steady(end time.Time, g float64) []Fact {
	var out []Fact
	for i := 0; i < 22; i++ {
		last := time.Date(end.Year(), end.Month()-time.Month(3*i)+1, 0, 0, 0, 0, 0, time.UTC)
		first := monthsBefore(last, 3)
		k := math.Pow(1+g, -float64(i)/4)
		filed := last.AddDate(0, 0, 40)
		flow := func(c string, v float64) {
			out = append(out, Fact{Concept: c, Start: first, End: last, Value: v, Filed: filed, Basis: filed})
		}
		bal := func(c string, v float64) {
			out = append(out, Fact{Concept: c, Start: last, End: last, Value: v, Filed: filed, Basis: filed})
		}
		flow(cRevenue, 1000*k)
		flow(cOperating, 200*k)
		flow(cPretax, 195*k)
		flow(cTax, 39*k)
		flow(cInterest, 5)
		flow(cNet, 156*k)
		flow(cEPS, 1.56*k)
		flow(cShares, 100)
		flow(cCFO, 200*k)
		flow(cCapex, 50*k)
		flow(cDA, 40*k)
		bal(cEquity, 2000)
		bal(cDebt, 500)
		bal(cCash, 300)
	}
	return out
}

func asset(t *testing.T, sym string) market.AssetInfo {
	t.Helper()
	a, ok := market.Lookup(sym)
	if !ok {
		t.Fatal(sym)
	}
	return a
}

var today = date("2026-12-24")

// sold is a good company sold off: earnings grow 10% a year while the price,
// after four good years, falls by 40% in the last seven months.
func sold(t *testing.T) (record, inputs) {
	in := inputs{info: asset(t, "PFE"), now: today,
		acc: accounts{Source: srcSEC, Currency: "USD", Facts: steady(date("2026-09-30"), 0.10)},
		daily: bars(date("2026-12-23"), 5, "USD", func(x float64) float64 {
			if x > 0.88 {
				return 125 * (1 - 0.4*(x-0.88)/0.12)
			}
			return 100 + 25*x/0.88
		}),
		index: bars(date("2026-12-23"), 5, "USD", func(x float64) float64 { return 4000 + 2000*x }).Bars}
	r, ok := measure(in)
	if !ok {
		t.Fatal("not measured")
	}
	return r, in
}

func check(t *testing.T, p Part, key string) Check {
	t.Helper()
	for _, c := range p.Checks {
		if c.Key == key {
			return c
		}
	}
	t.Fatalf("no check %q", key)
	return Check{}
}

func warning(t *testing.T, s Snapshot, key string) Warning {
	t.Helper()
	for _, w := range s.Trap {
		if w.Key == key {
			return w
		}
	}
	t.Fatalf("no warning %q", key)
	return Warning{}
}

func TestGoodCheapPressured(t *testing.T) {
	r, _ := sold(t)
	for name, c := range map[string]struct{ got, want float64 }{
		"eps":    {r.EPS.V, 1.56 * (1 + math.Pow(1.1, -0.25) + math.Pow(1.1, -0.5) + math.Pow(1.1, -0.75))},
		"growth": {*r.Revenue.Pct, 10}, "eps growth": {*r.Earnings.Pct, 10},
		"margin": {*r.Margin, 20}, "margin then": {*r.MarginThen, 20},
		"pe": {*r.PE, 75 / r.EPS.V}, "cap": {*r.Cap, 7500},
		"roic":     {*r.ROIC, r.Operating.Now.V * 0.8 / 2200 * 100},
		"cover":    {*r.Cover, r.Operating.Now.V / 20},
		"net debt": {r.NetDebt.V, 200}, "nd/ebitda": {*r.DebtToOp, 200 / (r.Operating.Now.V * 1.2)},
		"fcf": {r.FCF.V, r.Revenue.Now.V * 0.15}, "fcf yield": {*r.FCFYield, r.FCF.V / 7500 * 100},
		"ev/ebit": {*r.EVEBIT, 7700 / r.Operating.Now.V}, "from high": {r.From52w.Pct, (75/(125*1.005) - 1) * 100},
	} {
		if math.Abs(c.got-c.want) > 0.02*math.Abs(c.want) {
			t.Errorf("%s = %v, want %v", name, c.got, c.want)
		}
	}
	if len(r.Quarters) != 8 || r.Quarters[7].To != "2026-09-30" || r.Quarters[7].EPSThen == nil {
		t.Fatalf("quarters %+v", r.Quarters)
	}
	s := assess(r, asset(t, "PFE"), peers{sector: "Health care", n: 5, pe: 22, retN: 5, ret6m: 5}, today, today)
	if s.Fit != Fits || s.Business.Verdict != pass || s.Cheap.Verdict != pass || s.Pressure.Verdict != pass {
		t.Fatalf("%s: %+v\n%+v\n%+v\n%+v", s.Fit, s.Business, s.Cheap, s.Pressure, s.Trap)
	}
	if s.Leverage == nil || s.Leverage.Dips[0].Month <= s.Leverage.Dips[0].Week || !strings.Contains(s.Leverage.Text, "20×") {
		t.Fatalf("leverage %+v", s.Leverage)
	}
	for _, m := range s.Measures {
		if m.To == "" || m.Source == "" || m.Text == "" {
			t.Errorf("a number without its date or source: %+v", m)
		}
	}
	if w := warning(t, s, "one_customer"); w.State != unknown {
		t.Errorf("customer concentration is not measured: %+v", w)
	}
	t.Log(s.Summary)
}

// The same price with earnings that fell is a trap, and says why.
func TestFallingEarningsAreATrap(t *testing.T) {
	_, in := sold(t)
	in.acc.Facts = steady(date("2026-09-30"), -0.30)
	r, _ := measure(in)
	s := assess(r, in.info, peers{sector: "Health care"}, today, today)
	if s.Business.Verdict != fail || s.Fit != NoFit || !s.Serious || warning(t, s, "eps_falling").State != raised {
		t.Fatalf("%s %+v %+v", s.Fit, s.Business, s.Trap)
	}
}

// A small dip in operating income is one failed check, not a failed business.
func TestSmallDipIsNotAFailedBusiness(t *testing.T) {
	_, in := sold(t)
	in.acc.Facts = steady(date("2026-09-30"), -0.04)
	r, _ := measure(in)
	s := assess(r, in.info, peers{}, today, today)
	if s.Business.Verdict != pass || warning(t, s, "eps_falling").State != raised || s.Fit == Fits {
		t.Fatalf("%s %+v", s.Fit, s.Business)
	}
}

func TestLossHasNoPE(t *testing.T) {
	_, in := sold(t)
	for i := range in.acc.Facts {
		if c := in.acc.Facts[i].Concept; c == cEPS || c == cNet {
			in.acc.Facts[i].Value *= -1
		}
	}
	r, _ := measure(in)
	if r.PE != nil || r.PEHistory != nil {
		t.Fatalf("P/E of a loss: %v", *r.PE)
	}
	s := assess(r, in.info, peers{}, today, today)
	c := check(t, s.Cheap, "earnings")
	if c.State != fail || !strings.Contains(c.Text, "no meaning") || s.Fit != NoFit {
		t.Fatalf("%+v %s", c, s.Fit)
	}
}

func TestNotEnoughData(t *testing.T) {
	_, in := sold(t)
	in.acc = accounts{}
	r, ok := measure(in)
	if !ok {
		t.Fatal("prices alone are still something")
	}
	s := assess(r, in.info, peers{}, today, today)
	if s.Fit != NotEnough || s.Business.Verdict != unknown || s.Cheap.Verdict != unknown || s.Pressure.Verdict != pass {
		t.Fatalf("%s %s %s %s", s.Fit, s.Business.Verdict, s.Cheap.Verdict, s.Pressure.Verdict)
	}
	in.daily.Bars = in.daily.Bars[:len(in.daily.Bars)-30]
	if _, ok := measure(in); ok {
		t.Fatal("a price six weeks old is no price")
	}
}

func TestCurrencies(t *testing.T) {
	_, in := sold(t)
	in.acc.Currency = "TWD"
	if r, _ := measure(in); r.PE != nil || !strings.Contains(r.NoPE, "TWD") {
		t.Fatalf("a P/E across currencies without a rate: %v", r.PE)
	}
	for d := date("2021-12-01"); !d.After(today); d = d.AddDate(0, 0, 1) {
		in.fx = append(in.fx, yahoo.Point{T: d, V: 1.0 / 32})
	}
	r, _ := measure(in)
	if want := 75 / (r.EPS.V / 32); r.PE == nil || !about(*r.PE, want) {
		t.Fatalf("P/E %v, want %v", r.PE, want)
	}
}

func TestSplitWithholdsPE(t *testing.T) {
	_, in := sold(t)
	in.acc.Source = srcYahoo
	in.splits = []yahoo.Split{{At: today.AddDate(0, 0, -3), Ratio: 4}}
	if r, _ := measure(in); r.PE != nil || !strings.Contains(r.NoPE, "split") {
		t.Fatalf("P/E %v three days after a split (%q)", r.PE, r.NoPE)
	}
	in.splits[0].At = today.AddDate(0, 0, -20)
	for i := range in.acc.Facts { // re-read after the split: Yahoo restated them
		in.acc.Facts[i].Basis = today
	}
	if r, _ := measure(in); r.PE == nil {
		t.Fatalf("no P/E twenty days after: %q", r.NoPE)
	}
}

// Micron, from Yahoo's own answer: twelve-month earnings a hundred times those
// of 2025. Its P/E is low because its profits are at a peak.
func TestPeakEarnings(t *testing.T) {
	facts, ccy := yahooFacts(t, "MU", today)
	in := inputs{info: asset(t, "MU"), now: today, acc: accounts{Source: srcYahoo, Currency: ccy, Facts: facts},
		daily: bars(date("2026-12-23"), 5, "USD", func(x float64) float64 { return 100 + 800*x }),
		index: bars(date("2026-12-23"), 5, "USD", func(x float64) float64 { return 4000 + 2000*x }).Bars}
	r, _ := measure(in)
	s := assess(r, in.info, peers{sector: "Memory chips"}, today, today)
	w := warning(t, s, "peak")
	if w.State != raised || !s.Serious || !strings.Contains(w.Text, "cycle") {
		t.Fatalf("%+v", w)
	}
	if s.Fit == Fits {
		t.Fatal("a peak fits without a word")
	}
	t.Log(w.Text)
}

func TestNumbersRead(t *testing.T) {
	for in, want := range map[float64]string{14.23: "14.2", 9.999: "10", 0.1: "0.1", -3.456: "−3.46", 1234.5: "1234", -0.001: "0", 100: "100"} {
		if got := num(in); got != want {
			t.Errorf("num(%v) = %q, want %q", in, got, want)
		}
	}
	if got := money(-2.5e9, "USD"); got != "−USD 2.5 billion" {
		t.Error(got)
	}
	if pct(-12.4) != "−12%" || pct(0) != "0%" || pct(3.04) != "3%" {
		t.Error(pct(-12.4), pct(0), pct(3.04))
	}
}

func TestPartVerdicts(t *testing.T) {
	mk := func(states ...string) []Check {
		out := []Check{}
		for i, s := range states {
			out = append(out, Check{State: s, Must: i == 0})
		}
		return out
	}
	for want, cases := range map[string][][]Check{
		pass:    {mk(pass, pass, pass), mk(pass, pass, fail), mk(pass, pass, unknown, notApp)},
		mixed:   {mk(pass, fail)},
		fail:    {mk(fail, pass, pass, pass), mk(pass, fail, fail)},
		unknown: {mk(unknown, pass, pass, pass), mk(pass), mk(pass, pass, unknown, unknown, unknown)},
	} {
		for _, c := range cases {
			if got := verdictOf(c).Verdict; got != want {
				t.Errorf("%+v = %s, want %s", c, got, want)
			}
		}
	}
}

func TestPeersLeaveTheCompanyOut(t *testing.T) {
	var all []record
	for sym, pe := range map[string]float64{"LLY": 40, "UNH": 20, "PFE": 8, "MRNA": 30, "SAMBIO": 60, "NVDA": 1} {
		all = append(all, record{Symbol: sym, PE: ptr(pe)})
	}
	if p := peersOf(all, "PFE"); p.n != 4 || p.pe != 35 {
		t.Fatalf("%+v", p)
	}
	if p := peersOf(all, "NVDA"); p.n != 0 {
		t.Fatalf("%+v", p)
	}
}

// Yahoo often reaches back only far enough to compare full years. What the
// quarters since then did must not be lost: here the last full year still
// grew, and the twelve months since are 40% lower.
func TestASlideSinceTheLastFullYear(t *testing.T) {
	_, in := sold(t)
	var facts []Fact
	for _, f := range steady(date("2026-09-30"), 0.10) {
		switch y := f.End.Year(); {
		case f.balance():
			facts = append(facts, f)
		case f.End.After(date("2025-09-01")): // the five newest quarters
			if y == 2026 && f.Concept != cShares {
				f.Value *= 0.5
			}
			facts = append(facts, f)
		}
	}
	for y, k := 2022, 1.0; y <= 2025; y, k = y+1, k*1.1 {
		for c, v := range map[string]float64{cRevenue: 3000, cOperating: 600, cEPS: 4.7, cNet: 470, cShares: 100} {
			if c != cShares {
				v *= k
			}
			facts = append(facts, Fact{Concept: c, Start: time.Date(y, 1, 1, 0, 0, 0, 0, time.UTC), End: time.Date(y, 12, 31, 0, 0, 0, 0, time.UTC),
				Value: v, Filed: time.Date(y+1, 3, 1, 0, 0, 0, 0, time.UTC), Basis: today})
		}
	}
	in.acc.Facts = facts
	r, _ := measure(in)
	if c := r.Operating; c == nil || !c.Year || *c.Pct < 9 || c.SincePct == nil || *c.SincePct > steepFall {
		t.Fatalf("%+v", r.Operating)
	}
	s := assess(r, in.info, peers{}, today, today)
	c := check(t, s.Business, "operating")
	if c.State != fail || !c.Must || s.Business.Verdict != fail || !strings.Contains(c.Text, "Since then it fell: the twelve months to 30 Sep 2026") {
		t.Fatalf("%+v", c)
	}
	if w := warning(t, s, "eps_falling"); w.State != raised || !strings.Contains(w.Text, "lower.") {
		t.Fatalf("%+v", w)
	}
}

func TestAProfitThatBecameALossHasNoRate(t *testing.T) {
	if got := moved(-108); got != "turned negative" {
		t.Fatal(got)
	}
	c := &change{Now: figure{To: "2025-12-31"}, Pct: ptr(3.0), Year: true, Since: &figure{To: "2026-09-30"}, SincePct: ptr(-140.0)}
	if got := slipped(c); !strings.Contains(got, "turned negative") {
		t.Fatal(got)
	}
	c.SincePct = ptr(12.0)
	if got := slipped(c); got != "" {
		t.Fatal(got)
	}
}
