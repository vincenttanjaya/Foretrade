package calendar

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/vincenttanjaya/Foretrade/api/internal/market"
)

// Sources of earnings dates.
const (
	fromSEC   = "sec"
	fromYahoo = "yahoo"
)

// dated is one day a company reported, or is listed to.
type dated struct {
	Day     string // the exchange's own date
	Session string // "before" or "after" its trading day, "" unknown
	Source  string
}

// book is what is stored of one company.
type book struct {
	days []dated    // oldest first, one per report
	read *time.Time // when a source last answered
}

func (b *book) dates() []dated {
	if b == nil {
		return nil
	}
	return b.days
}

// known is the whole store in memory.
type known struct {
	at        time.Time
	companies map[string]*book
	moves     map[string]*Moves
}

const cacheFor = time.Minute // the job drops it when it has stored something

func (s *Service) known(ctx context.Context) (*known, error) {
	now := s.now()
	s.mu.Lock()
	k := s.cache
	s.mu.Unlock()
	if k != nil && now.Sub(k.at) < cacheFor && !now.Before(k.at) {
		return k, nil
	}
	k, err := s.load(ctx, now)
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	s.cache = k
	s.mu.Unlock()
	return k, nil
}

func (s *Service) forget() {
	s.mu.Lock()
	s.cache = nil
	s.mu.Unlock()
}

func (s *Service) load(ctx context.Context, now time.Time) (*known, error) {
	k := &known{at: now, companies: map[string]*book{}, moves: map[string]*Moves{}}
	rows, err := s.d.DB.Query(ctx, "select symbol, read_at from earnings_reads")
	if err != nil {
		return nil, err
	}
	var sym string
	var at *time.Time
	if _, err := pgx.ForEachRow(rows, []any{&sym, &at}, func() error { k.companies[sym] = &book{read: at}; return nil }); err != nil {
		return nil, err
	}
	if rows, err = s.d.DB.Query(ctx, "select symbol, to_char(day, 'YYYY-MM-DD'), session, source from earnings_dates order by symbol, day"); err != nil {
		return nil, err
	}
	bySource := map[string]map[string][]dated{}
	var d dated
	if _, err := pgx.ForEachRow(rows, []any{&sym, &d.Day, &d.Session, &d.Source}, func() error {
		if bySource[sym] == nil {
			bySource[sym] = map[string][]dated{}
		}
		bySource[sym][d.Source] = append(bySource[sym][d.Source], d)
		return nil
	}); err != nil {
		return nil, err
	}
	for sym, m := range bySource {
		if k.companies[sym] == nil {
			k.companies[sym] = &book{}
		}
		k.companies[sym].days = merge(m[fromSEC], m[fromYahoo])
	}
	if rows, err = s.d.DB.Query(ctx, "select key, moves from calendar_moves"); err != nil {
		return nil, err
	}
	var raw []byte
	if _, err := pgx.ForEachRow(rows, []any{&sym, &raw}, func() error {
		var m Moves
		if err := json.Unmarshal(raw, &m); err != nil {
			return err
		}
		k.moves[sym] = &m
		return nil
	}); err != nil {
		return nil, err
	}
	return k, nil
}

// merge is the company's own filings, and what Yahoo dates beside them: two
// dates less than ten days apart are the same report.
func merge(filed, listed []dated) []dated {
	out := slices.Clone(filed)
	for _, d := range listed {
		if !slices.ContainsFunc(filed, func(f dated) bool { return abs(daysBetween(f.Day, d.Day)) < 10 }) {
			out = append(out, d)
		}
	}
	slices.SortFunc(out, func(a, b dated) int { return cmp.Compare(a.Day, b.Day) })
	return out
}

func daysBetween(a, b string) int {
	x, _ := time.Parse(time.DateOnly, a)
	y, _ := time.Parse(time.DateOnly, b)
	return int(y.Sub(x) / (24 * time.Hour))
}

func addDays(day string, n int) string {
	d, _ := time.Parse(time.DateOnly, day)
	return d.AddDate(0, 0, n).Format(time.DateOnly)
}

func abs(n int) int { return max(n, -n) }

// place is an exchange as an earnings date needs it.
type place struct {
	code string
	loc  *time.Location
	city string
}

// The exchanges without a verified calendar in market (session.go).
var elsewhere = map[string]place{
	market.IDX:   {market.IDX, zone("Asia/Jakarta"), "Jakarta"},
	market.BURSA: {market.BURSA, zone("Asia/Kuala_Lumpur"), "Kuala Lumpur"},
	market.HOSE:  {market.HOSE, zone("Asia/Ho_Chi_Minh"), "Ho Chi Minh City"},
}

func venueOf(info market.AssetInfo) place {
	if info.Listing != nil {
		v := info.Listing.SessionVenue
		if loc, ok := market.VenueZone(v); ok {
			return place{v, loc, market.Cities[v]}
		}
		if p, ok := elsewhere[v]; ok {
			return p
		}
	}
	return place{loc: time.UTC}
}

// moment is when a report on day falls, and what that instant means.
func (p place) moment(day, session string) (time.Time, string) {
	if open, end, ok := market.SessionDay(p.code, day); ok && session != "" {
		if session == Before {
			return open, Before
		}
		return end, After
	}
	d, _ := time.ParseInLocation(time.DateOnly, day, p.loc)
	return d.UTC(), AllDay
}

func (k *known) event(info market.AssetInfo, d dated) Event {
	p := venueOf(info)
	at, when := p.moment(d.Day, d.Session)
	e := Event{ID: Earnings + ":" + info.Symbol + ":" + d.Day, Kind: Earnings, Key: info.Symbol, Symbol: info.Symbol, Name: info.Name,
		Title: info.Name + " reports results", Day: d.Day, At: at, When: when, Certainty: Listed, Region: regionOf(info), Source: "Yahoo Finance",
		About: "Sales, profit and what the company expects next. The price can jump in seconds, past any stop.", Moves: k.moves[info.Symbol]}
	return e
}

func regionOf(info market.AssetInfo) string {
	if info.Listing != nil && info.Listing.Region == "us" {
		return "US"
	}
	return "Asia"
}

// reported is a report of the past.
func (k *known) reported(info market.AssetInfo, d dated) Event {
	e := k.event(info, d)
	e.Title = info.Name + " reported results"
	if d.Source == fromSEC {
		e.Certainty, e.Source, e.SourceURL = Published, "the company's SEC filing", "https://www.sec.gov/edgar/search/"
	}
	return e
}

// next is info's next report: the user's own date, else the first a source
// lists from today on, else an estimate from last year's.
func (k *known) next(info market.AssetInfo, own *dated, now time.Time) Report {
	r := Report{Symbol: info.Symbol, Name: info.Name, State: Unknown}
	if info.Class != market.Stock {
		r.State, r.Why = None, info.Name+" is not a company, so it never reports."
		return r
	}
	if _, ok := companies()[info.Symbol]; !ok {
		if info.Listing != nil && info.Listing.Yahoo != "" {
			r.State, r.Why = None, info.Name+" is a fund, so it never reports."
		} else {
			r.Why = "Foretrade knows no share listing for it, so no source for its report dates."
		}
		return r
	}
	b := k.companies[info.Symbol]
	today := now.In(venueOf(info).loc).Format(time.DateOnly)
	if own != nil && own.Day >= today {
		e := k.event(info, *own)
		e.Certainty, e.Source = Yours, "you"
		r.State, r.Event, r.Why = Yours, &e, "You entered this date."
		return r
	}
	for _, d := range b.dates() {
		if d.Day >= today {
			e := k.event(info, d)
			r.State, r.Event, r.Why = Listed, &e, "Listed by Yahoo Finance. The company can still move it."
			return r
		}
	}
	g, ok := estimate(b.dates(), today)
	switch {
	case ok:
		e := k.event(info, dated{Day: g.day, Session: g.session})
		// The id stays the same while the estimate's own day moves on with today.
		e.ID, e.Certainty, e.From, e.To = Earnings+":"+info.Symbol+":~"+g.anchor, Estimated, g.from, g.to
		e.At, e.When = venueOf(info).moment(g.day, "")
		e.Title, e.Source = info.Name+" probably reports", "its past dates"
		r.State, r.Event, r.Why = Estimated, &e, g.why()
	case b == nil:
		r.Why = "Foretrade has not read the report dates yet."
	case b.read == nil:
		r.Why = "The report dates could not be read yet. Foretrade tries again by itself."
	default:
		r.Why = "No source Foretrade reads lists the next report."
	}
	return r
}

// guess is an estimated report day.
type guess struct {
	anchor        string // last year's report, a stable name for this one
	day, from, to string
	session       string // when it has reported for the last four times or more
	within, pairs int    // the largest miss of this same estimate for past reports, in days, and over how many
}

const (
	year       = 364 // 52 weeks: the same weekday
	leastSlack = 3   // days either side, however regular the past
	slackAlone = 10  // without a past year to measure the estimate on
	slackMost  = 21  // a wilder company than that is not one to estimate
	apart      = 45  // days: two reports are never closer
)

// estimate says when a company that reported on days (oldest first, all before
// today) reports next: 52 weeks after last year's report, give or take what the
// same estimate missed by in the years before. ok is false when there is no
// report of a year ago to go by, nothing recent, or too wild a past.
func estimate(days []dated, today string) (guess, bool) {
	days = slices.DeleteFunc(slices.Clone(days), func(d dated) bool { return d.Day >= today })
	if len(days) < 2 || daysBetween(days[len(days)-1].Day, today) > 230 { // half-yearly reporters pause about 180 days
		return guess{}, false
	}
	g := guess{}
	for i, d := range days {
		for _, e := range days[i+1:] {
			if miss := abs(daysBetween(d.Day, e.Day) - year); miss <= apart/2 {
				g.within, g.pairs = max(g.within, miss), g.pairs+1
				break
			}
		}
	}
	slack := max(g.within, leastSlack)
	if g.pairs == 0 {
		slack = slackAlone
	}
	if slack > slackMost {
		return guess{}, false
	}
	last := days[len(days)-1].Day
	for _, d := range days {
		day := addDays(d.Day, year)
		if daysBetween(last, day) < apart || addDays(day, slack) < today {
			continue // reported already, or long past
		}
		g.anchor, g.from, g.to = d.Day, max(addDays(day, -slack), today), addDays(day, slack)
		g.day, g.session = max(day, today), usual(days)
		return g, true
	}
	return guess{}, false
}

// usual is the side of the trading day all of the last four reports came on.
func usual(days []dated) string {
	if len(days) < 4 {
		return ""
	}
	last := days[len(days)-4:]
	for _, d := range last {
		if d.Session != last[0].Session {
			return ""
		}
	}
	return last[0].Session
}

func (g guess) why() string {
	hour := map[string]string{Before: " It usually reports before the market opens.", After: " It usually reports after the market closes."}[g.session]
	if g.pairs == 0 {
		return "An estimate: 52 weeks after last year's report. There is no longer past to test it on." + hour
	}
	miss := fmt.Sprintf("to within %d days", g.within)
	switch g.within {
	case 0:
		miss = "to the day"
	case 1:
		miss = "to within a day"
	}
	times := fmt.Sprintf("the last %d reports", g.pairs)
	if g.pairs == 1 {
		times = "the last report"
	}
	return "An estimate: 52 weeks after last year's report. For " + times + " that was right " + miss + "." + hour
}
