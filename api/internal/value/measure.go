package value

import (
	"math"
	"slices"
	"time"

	"github.com/vincenttanjaya/Foretrade/api/internal/market"
	"github.com/vincenttanjaya/Foretrade/api/internal/yahoo"
)

const (
	historyYears = 5
	minHistory   = 100 // weeks with a P/E before a company has "its own range"
	freshPrice   = 10 * day
	splitWait    = 14 * day // Yahoo restates per-share figures some days after a split
	noRate       = "No exchange rate from "
)

// inputs are everything one company is measured from.
type inputs struct {
	info    market.AssetInfo
	acc     accounts
	splits  []yahoo.Split
	daily   yahoo.Chart   // five years of daily bars in the listing's currency
	index   []yahoo.Bar   // the S&P 500 over the same time
	fx      []yahoo.Point // price currency per unit of the accounts' currency, oldest first; nil when they are the same
	filings *filings
	cik     int64
	now     time.Time
}

// figure is one number from the accounts and where it stands in time.
type figure struct {
	V         float64 `json:"v"`
	From      string  `json:"from,omitempty"` // "" for a balance
	To        string  `json:"to"`
	Filed     string  `json:"filed"`
	Estimated bool    `json:"est,omitempty"` // Filed is estimated
	Derived   bool    `json:"derived,omitempty"`
	Form      string  `json:"form,omitempty"`
	URL       string  `json:"url,omitempty"`
}

// change compares two figures over equally long periods.
type change struct {
	Now  figure   `json:"now"`
	Then figure   `json:"then"`
	Pct  *float64 `json:"pct"`  // nil when the earlier figure was zero or negative
	Year bool     `json:"year"` // both are the newest full fiscal year, since the last twelve months had no counterpart
	// Since is the last twelve months when Now is an older full year, and
	// SincePct what they add to it: a business can turn after its last full year.
	Since    *figure  `json:"since,omitempty"`
	SincePct *float64 `json:"sincePct,omitempty"`
}

// ratioHistory is a valuation ratio against the company's own past.
type ratioHistory struct {
	Median     float64 `json:"median"`
	Low        float64 `json:"low"`
	High       float64 `json:"high"`
	Percentile float64 `json:"percentile"` // share of weeks it was cheaper than now, 0..100
	Since      string  `json:"since"`
	Weeks      int     `json:"weeks"`
	Skipped    int     `json:"skipped"` // weeks without a meaning (a loss)
	Points     []Point `json:"points"`  // about monthly, for a chart
}

// Point is one dated value.
type Point struct {
	Date  string  `json:"date"`
	Value float64 `json:"value"`
}

type quarter struct {
	To        string   `json:"to"`
	Half      bool     `json:"half,omitempty"`
	Revenue   *float64 `json:"revenue"`
	RevGrowth *float64 `json:"revenueGrowthPct"` // against the same period a year earlier
	Margin    *float64 `json:"operatingMarginPct"`
	EPS       *float64 `json:"eps"`
	EPSThen   *float64 `json:"epsYearAgo"`
	Filed     string   `json:"filed"`
	Estimated bool     `json:"filedEstimated"`
	Derived   bool     `json:"derived"` // worked out: a year less nine months
}

// dip is how often a fall of Pct or more came within a week or a month of a
// day in the last three years: what a leveraged long has to live through.
type dip struct {
	Pct   float64 `json:"pct"`
	Week  float64 `json:"weekPct"`  // percent of starting days
	Month float64 `json:"monthPct"` // percent of starting days
}

type drop struct {
	Pct  float64 `json:"pct"` // negative
	Date string  `json:"date"`
}

// record is what one run measured about a company: facts only. The checks
// (judge) are applied when it is read, with today's peers, so a changed rule
// needs no new run.
type record struct {
	Symbol   string `json:"symbol"`
	Currency string `json:"currency"`
	Accounts string `json:"accountsCurrency"`
	Source   string `json:"source"`
	CIK      int64  `json:"cik,omitempty"`

	Price     float64 `json:"price"`
	PriceDate string  `json:"priceDate"`
	Prices    []Point `json:"prices"` // weekly closes, three years

	// From the accounts.
	EPS        *figure   `json:"eps"`
	NoPE       string    `json:"noPe,omitempty"` // why there is no P/E though there are accounts
	Revenue    *change   `json:"revenue"`
	Operating  *change   `json:"operating"`
	Earnings   *change   `json:"earnings"` // EPS
	RevQuarter *change   `json:"revenueQuarter"`
	EPSQuarter *change   `json:"epsQuarter"`
	RevBefore  *float64  `json:"revenueBeforePct"` // the growth RevQuarter is compared with: the quarter before's, else the last full year's
	BeforeYear bool      `json:"revenueBeforeIsYear,omitempty"`
	Margin     *float64  `json:"marginPct"` // operating margin over twelve months
	MarginThen *float64  `json:"marginThenPct"`
	MarginTo   string    `json:"marginTo,omitempty"`
	FCF        *figure   `json:"fcf"`
	FCFToNet   *float64  `json:"fcfToNetPct"`
	ROIC       *float64  `json:"roicPct"`
	ROE        *float64  `json:"roePct"`
	NetDebt    *figure   `json:"netDebt"` // negative: net cash
	DebtToOp   *float64  `json:"netDebtToEbitda"`
	Cover      *float64  `json:"interestCover"`
	Shares     *change   `json:"shares"`
	OneOff     *float64  `json:"netOverOperatingPct"` // net income as a share of taxed operating income
	Normal     *float64  `json:"averageEps"`          // mean EPS of the full years held
	NormalN    int       `json:"averageEpsYears,omitempty"`
	MarginAvg  *float64  `json:"averageMarginPct"`
	Quarters   []quarter `json:"quarters"`

	// Price against the accounts.
	PE        *float64      `json:"pe"`
	PEHistory *ratioHistory `json:"peHistory"`
	EVEBIT    *float64      `json:"evEbit"`
	EVHistory *ratioHistory `json:"evEbitHistory"`
	FCFYield  *float64      `json:"fcfYieldPct"`
	PB        *float64      `json:"pb"`
	Cap       *float64      `json:"marketCap"` // price currency
	CapUSD    *float64      `json:"marketCapUsd"`

	// Pressure.
	From52w   *drop    `json:"from52w"`
	Short52w  bool     `json:"shortHistory,omitempty"` // listed for under a year: the high is since listing
	From3y    *drop    `json:"from3y"`
	DaysSince *int     `json:"daysSinceHigh"`
	Ret6m     *float64 `json:"ret6mPct"`
	Index6m   *float64 `json:"sp5006mPct"`
	RSI       *float64 `json:"rsi14"`
	Vol       *float64 `json:"volatilityPct"`
	Dips      []dip    `json:"dips"`
	DipDays   int      `json:"dipDays"`
	WorstDay  *drop    `json:"worstDay"`

	Filings *filings `json:"filings"`
}

func dstr(t time.Time) string { return t.UTC().Format(time.DateOnly) }

func ptr[T any](v T) *T { return &v }

func ratio(a, b float64) *float64 {
	if !(b > 0) || math.IsNaN(a) || math.IsInf(a, 0) {
		return nil
	}
	return ptr(a / b)
}

func (in inputs) figure(s span) figure {
	f := figure{V: s.V, To: dstr(s.End), Filed: dstr(s.Filed), Estimated: s.Estimated, Derived: s.Derived, Form: s.Form, URL: filingURL(in.cik, s.Accession)}
	if !s.Start.Equal(s.End) {
		f.From = dstr(s.Start)
	}
	return f
}

// compare pairs the newest twelve months with the twelve before; when the
// source does not reach that far back, the newest full year with the one before.
func (in inputs) compare(spans []span) *change {
	now, ok := latestYear(spans)
	if !ok {
		return nil
	}
	if then, ok := yearEnding(spans, yearBefore(now.End)); ok {
		return in.change(now, then, false)
	}
	for i := len(spans) - 1; i >= 0; i-- {
		if d := spans[i].days(); d < minYear || d > maxYear || spans[i].Derived {
			continue
		}
		if then, ok := matching(spans, spans[i], yearBefore(spans[i].End)); ok {
			c := in.change(spans[i], then, true)
			if now.End.Sub(spans[i].End) > slack*day && spans[i].V > 0 {
				c.Since, c.SincePct = ptr(in.figure(now)), ptr((now.V/spans[i].V-1)*100)
			}
			return c
		}
	}
	return nil
}

func (in inputs) change(now, then span, year bool) *change {
	c := &change{Now: in.figure(now), Then: in.figure(then), Year: year}
	if then.V > 0 {
		c.Pct = ptr((now.V/then.V - 1) * 100)
	}
	return c
}

// measure works a company out. ok is false without a recent price: there is
// nothing to say about a value then.
func measure(in inputs) (record, bool) {
	r := record{Symbol: in.info.Symbol, Currency: in.daily.Meta.Currency, Accounts: in.acc.Currency, Source: in.acc.Source, CIK: in.cik,
		Filings: in.filings, Quarters: []quarter{}, Prices: []Point{}, Dips: []dip{}}
	bars := in.daily.Bars
	if len(bars) == 0 || in.now.Sub(bars[len(bars)-1].T) > freshPrice {
		return r, false
	}
	last := bars[len(bars)-1]
	r.Price, r.PriceDate = last.C, last.T.In(in.daily.Meta.Location()).Format(time.DateOnly)
	r.pressure(in)
	if len(in.acc.Facts) > 0 {
		b := newBook(in.acc.Facts, in.splits)
		r.business(in, b)
		r.value(in, b)
	}
	return r, true
}

func (r *record) business(in inputs, b *book) {
	co := companies[in.info.Symbol]
	rev, op, eps := b.flows(cRevenue, in.now), b.operating(in.now), b.flows(cEPS, in.now)
	net, cfo, capex, da := b.flows(cNet, in.now), b.flows(cCFO, in.now), b.flows(cCapex, in.now), b.flows(cDA, in.now)
	interest, tax, pretax := b.flows(cInterest, in.now), b.flows(cTax, in.now), b.flows(cPretax, in.now)
	shares := b.flows(cShares, in.now)

	r.Revenue, r.Operating, r.Earnings = in.compare(rev), in.compare(op), in.compare(eps)
	if y, ok := latestYear(eps); ok {
		r.EPS = ptr(in.figure(y))
		r.NoPE = in.perShareDoubt(b, y)
	}

	// Margins over the same twelve months in both lines.
	marginAt := func(end time.Time) *float64 {
		o, ok1 := yearEnding(op, end)
		v, ok2 := yearEnding(rev, end)
		if !ok1 || !ok2 {
			return nil
		}
		return pctOf(o.V, v.V)
	}
	if !co.Bank {
		if end, ok := commonYear(op, rev); ok {
			r.Margin, r.MarginThen, r.MarginTo = marginAt(end), marginAt(yearBefore(end)), dstr(end)
		}
		if c := r.Operating; r.MarginThen == nil && c != nil && c.Year { // full year against full year
			if m, then := marginAt(parse(c.Now.To)), marginAt(parse(c.Then.To)); m != nil && then != nil {
				r.Margin, r.MarginThen, r.MarginTo = m, then, c.Now.To
			}
		}
	}

	// Free cash flow, and whether the profit arrives as cash.
	if end, ok := commonYear(cfo, capex); ok {
		c, _ := yearEnding(cfo, end)
		x, _ := yearEnding(capex, end)
		c.V, c.Filed, c.Derived = c.V-x.V, later(c.Filed, x.Filed), true
		r.FCF = ptr(in.figure(c))
		if n, ok := yearEnding(net, end); ok {
			r.FCFToNet = pctOf(c.V, n.V)
		}
	}

	equity, okE := b.balance(cEquity, in.now)
	debt, okD := b.balance(cDebt, in.now)
	cash, okC := b.balance(cCash, in.now)
	if n, ok := latestYear(net); ok && okE {
		r.ROE = pctOf(n.V, equity.V)
	}
	if y, ok := latestYear(op); ok && !co.Bank {
		rate := 0.21
		if t, ok1 := yearEnding(tax, y.End); ok1 {
			if p, ok2 := yearEnding(pretax, y.End); ok2 && p.V > 0 {
				rate = min(max(t.V/p.V, 0), 0.35)
			}
		}
		after := y.V * (1 - rate)
		if okE && okD && okC {
			r.ROIC = pctOf(after, equity.V+debt.V-cash.V)
		}
		if n, ok := yearEnding(net, y.End); ok {
			r.OneOff = pctOf(n.V, after)
		}
		if i, ok := yearEnding(interest, y.End); ok && i.V > 0 {
			r.Cover = ptr(y.V / i.V)
		}
		if okD && okC {
			nd := debt
			nd.V, nd.Filed = debt.V-cash.V, later(debt.Filed, cash.Filed)
			r.NetDebt = ptr(in.figure(nd))
			if d, ok := yearEnding(da, y.End); ok {
				r.DebtToOp = ratio(nd.V, y.V+d.V)
			}
		}
	}

	// Diluted shares, like period against like.
	for i := len(shares) - 1; i >= 0; i-- {
		if then, ok := matching(shares, shares[i], yearBefore(shares[i].End)); ok {
			r.Shares = in.change(shares[i], then, shares[i].days() >= minYear)
			break
		}
	}

	r.quarters(in, rev, op, eps)

	// The average of its full years, to see a cycle's peak.
	var sum, msum float64
	mn := 0
	for _, s := range eps {
		if d := s.days(); d >= minYear && d <= maxYear && !s.Derived {
			sum, r.NormalN = sum+s.V, r.NormalN+1
			if m := marginAt(s.End); m != nil {
				msum, mn = msum+*m, mn+1
			}
		}
	}
	if r.NormalN >= 3 {
		r.Normal = ptr(sum / float64(r.NormalN))
	}
	if mn >= 3 {
		r.MarginAvg = ptr(msum / float64(mn))
	}
}

// operating is operating income, or profit before tax and interest for a
// filer that reports no operating line.
func (b *book) operating(asOf time.Time) []span {
	if op := b.flows(cOperating, asOf); len(op) > 0 {
		return op
	}
	interest := b.flows(cInterest, asOf)
	var out []span
	for _, p := range b.flows(cPretax, asOf) {
		if i, ok := matching(interest, p, p.End); ok {
			p.V, p.Filed, p.Derived = p.V+i.V, later(p.Filed, i.Filed), true
			out = append(out, p)
		}
	}
	return out
}

func pctOf(a, b float64) *float64 {
	p := ratio(a, b)
	if p != nil {
		*p *= 100
	}
	return p
}

func parse(s string) time.Time { t, _ := time.Parse(time.DateOnly, s); return t }

// commonYear is the end of the newest twelve months both lines cover.
func commonYear(a, b []span) (time.Time, bool) {
	for i := len(a) - 1; i >= 0; i-- {
		if _, ok := yearEnding(a, a[i].End); !ok {
			continue
		}
		if _, ok := yearEnding(b, a[i].End); ok {
			return a[i].End, true
		}
	}
	return time.Time{}, false
}

// perShareDoubt is why the per-share figures cannot be trusted against the
// price now; "" when they can.
func (in inputs) perShareDoubt(b *book, eps span) string {
	if in.acc.Source == srcYahoo {
		for _, s := range in.splits {
			if d := in.now.Sub(s.At); d >= 0 && d < splitWait {
				return "Its shares were split on " + dstr(s.At) + ". The per-share figures may still be on the old count, so there is no P/E for two weeks."
			}
		}
	}
	// Earnings per share × shares should be the net income of the same year.
	for _, y := range b.flows(cEPS, in.now) {
		if y.days() < minYear || y.End.Before(yearBefore(eps.End)) {
			continue
		}
		sh, ok1 := matching(b.flows(cShares, in.now), y, y.End)
		n, ok2 := matching(b.flows(cNet, in.now), y, y.End)
		if !ok1 || !ok2 || n.V <= 0 || y.V <= 0 {
			continue
		}
		if q := y.V * sh.V / n.V; q < 0.6 || q > 1.6 {
			return "Its earnings per share and its net income do not agree in the source, so a P/E would be a guess."
		}
	}
	return ""
}

func (r *record) quarters(in inputs, rev, op, eps []span) {
	revs, half := interims(rev, 8)
	growth := func(s span) *float64 {
		if then, ok := matching(rev, s, yearBefore(s.End)); ok {
			return in.change(s, then, false).Pct
		}
		return nil
	}
	for _, s := range revs {
		q := quarter{To: dstr(s.End), Half: half, Revenue: ptr(s.V), RevGrowth: growth(s), Filed: dstr(s.Filed), Estimated: s.Estimated, Derived: s.Derived}
		if o, ok := matching(op, s, s.End); ok {
			q.Margin = pctOf(o.V, s.V)
		}
		if e, ok := matching(eps, s, s.End); ok {
			q.EPS = ptr(e.V)
			if then, ok := matching(eps, s, yearBefore(s.End)); ok {
				q.EPSThen = ptr(then.V)
			}
		}
		r.Quarters = append(r.Quarters, q)
	}
	if n := len(revs); n > 0 {
		if then, ok := matching(rev, revs[n-1], yearBefore(revs[n-1].End)); ok {
			r.RevQuarter = in.change(revs[n-1], then, false)
			if n > 1 {
				r.RevBefore = growth(revs[n-2])
			}
			if r.RevBefore == nil { // Yahoo's five quarters pair only the newest
				if y := in.fullYears(rev); y != nil {
					r.RevBefore, r.BeforeYear = y.Pct, true
				}
			}
		}
	}
	if qs, _ := interims(eps, 1); len(qs) == 1 {
		if then, ok := matching(eps, qs[0], yearBefore(qs[0].End)); ok {
			r.EPSQuarter = in.change(qs[0], then, false)
		}
	}
}

// fullYears compares the newest reported fiscal year with the one before.
func (in inputs) fullYears(spans []span) *change {
	for i := len(spans) - 1; i >= 0; i-- {
		if d := spans[i].days(); d < minYear || d > maxYear || spans[i].Derived {
			continue
		}
		if then, ok := matching(spans, spans[i], yearBefore(spans[i].End)); ok {
			return in.change(spans[i], then, true)
		}
	}
	return nil
}

// rate is price currency per unit of the accounts' currency on a day.
func (in inputs) rate(t time.Time) (float64, bool) {
	if in.acc.Currency == in.daily.Meta.Currency {
		return 1, true
	}
	i, _ := slices.BinarySearchFunc(in.fx, t.Add(day), func(p yahoo.Point, t time.Time) int { return p.T.Compare(t) })
	if i == 0 {
		return 0, false
	}
	return in.fx[i-1].V, true
}

// value sets the price against the accounts, now and over the last five years.
func (r *record) value(in inputs, b *book) {
	co := companies[in.info.Symbol]
	fx, ok := in.rate(in.now)
	if !ok {
		r.NoPE = noRate + in.acc.Currency + " to " + in.daily.Meta.Currency + " could be read, so its accounts cannot be set against its price."
		return
	}
	now := b.multiples(in.now)
	if r.NoPE == "" && r.EPS != nil {
		r.PE = ratio(r.Price, now.eps*fx)
	}
	if now.shares > 0 && r.NoPE == "" {
		r.Cap = ptr(r.Price * now.shares)
		if eq, ok := b.balance(cEquity, in.now); ok {
			r.PB = ratio(*r.Cap, eq.V*fx)
		}
		if r.FCF != nil && !co.Bank {
			r.FCFYield = pctOf(r.FCF.V*fx, *r.Cap)
		}
		if now.ev && !co.Bank {
			r.EVEBIT = ratio(*r.Cap+(now.debt-now.cash)*fx, now.ebit*fx)
		}
	}
	if r.NoPE != "" {
		return
	}

	// The accounts change only on the days something was filed.
	type step struct {
		at time.Time
		m  multiples
	}
	since := in.now.AddDate(-historyYears, 0, 0)
	days := map[time.Time]bool{since: true}
	for _, f := range in.acc.Facts {
		if f.Filed.After(since) && !f.Filed.After(in.now) {
			days[f.Filed] = true
		}
	}
	var steps []step
	for d := range days {
		steps = append(steps, step{d, b.multiples(d)})
	}
	slices.SortFunc(steps, func(a, b step) int { return a.at.Compare(b.at) })
	var pe, ev []Point
	peSkip, evSkip := 0, 0
	for _, w := range yahoo.WeeklyCloses(in.daily.Bars, in.daily.Meta.Location()) {
		i, _ := slices.BinarySearchFunc(steps, w.T.Add(time.Second), func(s step, t time.Time) int { return s.at.Compare(t) })
		fx, ok := in.rate(w.T)
		if i == 0 || !ok {
			continue
		}
		m := steps[i-1].m
		if m.hasEPS {
			if p := ratio(w.V, m.eps*fx); p != nil {
				pe = append(pe, Point{dstr(w.T), *p})
			} else {
				peSkip++
			}
		}
		if m.ev && m.shares > 0 && !co.Bank {
			if p := ratio(w.V*m.shares+(m.debt-m.cash)*fx, m.ebit*fx); p != nil && *p > 0 {
				ev = append(ev, Point{dstr(w.T), *p})
			} else {
				evSkip++
			}
		}
	}
	r.PEHistory = history(pe, peSkip, r.PE)
	r.EVHistory = history(ev, evSkip, r.EVEBIT)
}

// multiples are the figures a price is divided by, as known on a day.
type multiples struct {
	eps, ebit, shares, debt, cash float64
	hasEPS, ev                    bool
}

func (b *book) multiples(asOf time.Time) multiples {
	var m multiples
	if y, ok := latestYear(b.flows(cEPS, asOf)); ok && asOf.Sub(y.End) < 550*day {
		m.eps, m.hasEPS = y.V, true
	}
	if sh := b.flows(cShares, asOf); len(sh) > 0 {
		m.shares = sh[len(sh)-1].V
	}
	op, ok1 := latestYear(b.operating(asOf))
	d, ok2 := b.balance(cDebt, asOf)
	c, ok3 := b.balance(cCash, asOf)
	m.ebit, m.debt, m.cash, m.ev = op.V, d.V, c.V, ok1 && ok2 && ok3
	return m
}

// history is a ratio's own past, nil without about two years of it.
func history(points []Point, skipped int, now *float64) *ratioHistory {
	if len(points) < minHistory || now == nil {
		return nil
	}
	v := make([]float64, len(points))
	below := 0
	for i, p := range points {
		v[i] = p.Value
		if p.Value < *now {
			below++
		}
	}
	slices.Sort(v)
	h := &ratioHistory{Median: median(v), Low: v[0], High: v[len(v)-1], Percentile: float64(below) / float64(len(v)) * 100,
		Since: points[0].Date, Weeks: len(v), Skipped: skipped}
	for i := len(points) - 1; i >= 0; i -= 4 {
		h.Points = append(h.Points, points[i])
	}
	slices.Reverse(h.Points)
	return h
}

// median of a sorted, non-empty slice.
func median(v []float64) float64 {
	n := len(v)
	if n%2 == 1 {
		return v[n/2]
	}
	return (v[n/2-1] + v[n/2]) / 2
}

// pressure measures the price alone.
func (r *record) pressure(in inputs) {
	bars := in.daily.Bars
	last := bars[len(bars)-1]
	loc := in.daily.Meta.Location()
	since := func(years int) []yahoo.Bar {
		cut := last.T.AddDate(-years, 0, 0)
		i := slices.IndexFunc(bars, func(b yahoo.Bar) bool { return !b.T.Before(cut) })
		return bars[i:]
	}
	fall := func(window []yahoo.Bar) (*drop, time.Time) {
		high, _ := yahoo.AllTimeHigh(window)
		return &drop{Pct: yahoo.DrawdownPct(last.C, high.High), Date: high.At.In(loc).Format(time.DateOnly)}, high.At
	}
	year := since(1)
	var highAt time.Time
	r.From52w, highAt = fall(year)
	r.DaysSince = ptr(int(last.T.Sub(highAt) / day))
	r.Short52w = bars[0].T.After(last.T.AddDate(-1, 0, 10))
	three := since(3)
	if !bars[0].T.After(last.T.AddDate(-3, 0, 10)) {
		r.From3y, _ = fall(three)
	}
	r.Ret6m = returnSince(bars, last.T.AddDate(0, -6, 0))
	if len(in.index) > 0 && r.Ret6m != nil {
		r.Index6m = returnSince(in.index, last.T.AddDate(0, -6, 0))
	}
	r.RSI = yahoo.RSI(yahoo.Closes(bars), 14)
	r.Vol = yahoo.VolatilityPct(bars)
	for i := 1; i < len(three); i++ {
		if p := (three[i].C/three[i-1].C - 1) * 100; r.WorstDay == nil || p < r.WorstDay.Pct {
			r.WorstDay = &drop{Pct: p, Date: three[i].T.In(loc).Format(time.DateOnly)}
		}
	}
	if len(three) >= 250 {
		r.Dips, r.DipDays = dips(three)
	}
	weekly := yahoo.WeeklyCloses(three, loc)
	for _, w := range weekly {
		r.Prices = append(r.Prices, Point{w.T.In(loc).Format(time.DateOnly), w.V})
	}
}

// returnSince is the percent change from the last close at or before a day.
func returnSince(bars []yahoo.Bar, from time.Time) *float64 {
	i, _ := slices.BinarySearchFunc(bars, from.Add(time.Second), func(b yahoo.Bar, t time.Time) int { return b.T.Compare(t) })
	if i == 0 {
		return nil
	}
	return ptr((bars[len(bars)-1].C/bars[i-1].C - 1) * 100)
}

// dips counts, over every starting day with a full month after it, how often
// the low went the given percent below that day's close.
func dips(bars []yahoo.Bar) ([]dip, int) {
	const week, month = 5, 21
	out := []dip{{Pct: 5}, {Pct: 10}, {Pct: 20}}
	n := 0
	for i := 0; i+month < len(bars); i++ {
		n++
		lowW, lowM := math.Inf(1), math.Inf(1)
		for j := 1; j <= month; j++ {
			lowM = min(lowM, bars[i+j].L)
			if j <= week {
				lowW = lowM
			}
		}
		for k := range out {
			level := bars[i].C * (1 - out[k].Pct/100)
			if lowW <= level {
				out[k].Week++
			}
			if lowM <= level {
				out[k].Month++
			}
		}
	}
	for k := range out {
		out[k].Week, out[k].Month = out[k].Week/float64(n)*100, out[k].Month/float64(n)*100
	}
	return out, n
}
