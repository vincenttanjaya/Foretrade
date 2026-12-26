// Package value finds good businesses that are cheap and under pressure: the
// "Conviction ideas" page. It measures companies from their reported accounts
// (facts.go, periods.go, measure.go), judges them on three separate questions
// and argues the other side (judge.go), and can write a cited note on why a
// stock is down (note.go). It never predicts and never trades.
//
// Go API, for the chat and the Today page:
//
//	Of(d *app.Deps) *Service                          the server's one service
//	(*Service).Ideas(ctx, Filter) (Board, error)     the ranked list, lighter rows
//	(*Service).Snapshot(ctx, symbol) (Snapshot, error) one company in full; app.ErrNotFound
//	    when the symbol is not a company we cover (a coin, a fund, an index)
//	(*Service).Company(ctx, symbol) (*Company, error) its figures as plain numbers, to keep
//	    and compare later (basis.go; saved reasons); app.ErrNotFound the same
//
// All read the database (and a copy in memory) only: no upstream, no credits.
package value

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/vincenttanjaya/Foretrade/api/internal/app"
	"github.com/vincenttanjaya/Foretrade/api/internal/httpx"
	"github.com/vincenttanjaya/Foretrade/api/internal/market"
	"github.com/vincenttanjaya/Foretrade/api/internal/usage"
)

// Options configure the service.
type Options struct {
	Companies    int           // VALUE_COMPANIES: how many companies the job reads, perpetuals first; 0 → no job
	SECUserAgent string        // SEC_USER_AGENT: names a contact, as the SEC asks; "" → no SEC reader
	SECBase      string        // SEC_BASE: replaces both SEC hosts (tests)
	Pace         time.Duration // least time between two companies; 0 → 2.5 s
}

// services holds one Service for each server's Deps, so the pages, the job and
// the chat share its copy in memory.
var services sync.Map

// Of is d's service, set up from its ValueCompanies and SEC settings.
func Of(d *app.Deps) *Service {
	if s, ok := services.Load(d); ok {
		return s.(*Service)
	}
	s, _ := services.LoadOrStore(d, New(d, Options{Companies: d.ValueCompanies, SECUserAgent: d.SECUserAgent, SECBase: d.SECBase}))
	return s.(*Service)
}

// Register mounts d's service.
func Register(mux *http.ServeMux, d *app.Deps) { Of(d).Register(mux) }

type Service struct {
	d     *app.Deps
	o     Options
	sec   *edgar
	clock func() time.Time // tests

	mu    sync.Mutex
	cache *board
}

func New(d *app.Deps, o Options) *Service {
	o.Pace = cmp.Or(o.Pace, defaultPace)
	return &Service{d: d, o: o, sec: newEdgar(o.SECUserAgent, o.SECBase)}
}

func (s *Service) now() time.Time {
	if s.clock != nil {
		return s.clock()
	}
	return time.Now().UTC()
}

// Idea is one row of the ranked list.
type Idea struct {
	Symbol    string  `json:"symbol"`
	Name      string  `json:"name"`
	Venue     string  `json:"venue"`
	Perp      bool    `json:"perp"`
	Region    string  `json:"region"`
	Sector    string  `json:"sector"`
	Currency  string  `json:"currency"`
	Price     float64 `json:"price"`
	PriceDate string  `json:"priceDate"`

	Fit      string  `json:"fit"`
	Reason   string  `json:"reason"` // why there is not enough data
	Business PartSum `json:"business"`
	Cheap    PartSum `json:"cheap"`
	Pressure PartSum `json:"pressure"`

	Warnings []string `json:"warnings"` // labels of what the trap check raised
	Serious  bool     `json:"serious"`

	PE         *float64  `json:"pe"`
	PEMedian   *float64  `json:"peMedian"`
	PEDiscount *float64  `json:"peDiscountPct"` // below its own median; negative: above
	EPSGrowth  *float64  `json:"epsGrowthPct"`
	From52w    *float64  `json:"from52wPct"`
	Accounts   string    `json:"accountsTo"` // the newest earnings used, "" without
	Spark      []float64 `json:"spark"`      // weekly closes, one year
	Saved      bool      `json:"saved"`
	Summary    string    `json:"summary"`
}

type PartSum struct {
	Verdict string `json:"verdict"`
	Passed  int    `json:"passed"`
	Made    int    `json:"made"` // checks that could be made
}

func sum(p Part) PartSum { return PartSum{p.Verdict, p.Passed, p.Passed + p.Failed} }

// board is every covered company judged against the others.
type board struct {
	key   string
	ideas []Idea // ranked
	full  map[string]Snapshot
	asOf  *time.Time // the newest measurement
	first *time.Time
}

// board returns the judged companies, from memory while nothing was measured
// since (and the day is the same: some checks count days).
func (s *Service) board(ctx context.Context) (*board, error) {
	now := s.now()
	var n int
	var newest, attempted *time.Time
	if err := s.d.DB.QueryRow(ctx, "select count(*), max(measured_at), max(attempted_at) from value_companies").Scan(&n, &newest, &attempted); err != nil {
		return nil, err
	}
	key := fmt.Sprint(n, stamp(newest), stamp(attempted), now.Format(time.DateOnly))
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.cache != nil && s.cache.key == key {
		return s.cache, nil
	}
	b, err := s.load(ctx, now)
	if err != nil {
		return nil, err
	}
	b.key, b.asOf = key, newest
	s.cache = b
	return b, nil
}

func stamp(t *time.Time) string {
	if t == nil {
		return "-"
	}
	return t.Format(time.RFC3339Nano)
}

func (s *Service) load(ctx context.Context, now time.Time) (*board, error) {
	type stored struct {
		status, reason, accErr string
		rec                    *record
		at                     time.Time
	}
	rows, err := s.d.DB.Query(ctx, `select symbol, status, coalesce(reason, ''), coalesce(accounts_error, ''), measured, coalesce(measured_at, 'epoch') from value_companies`)
	if err != nil {
		return nil, err
	}
	by := map[string]stored{}
	var all []record
	var sym string
	var x stored
	var raw []byte
	if _, err := pgx.ForEachRow(rows, []any{&sym, &x.status, &x.reason, &x.accErr, &raw, &x.at}, func() error {
		x.rec = nil
		if raw != nil {
			if err := json.Unmarshal(raw, &x.rec); err != nil {
				return err
			}
			if now.Sub(parse(x.rec.PriceDate)) < 2*freshPrice {
				all = append(all, *x.rec)
			}
		}
		by[sym] = x
		return nil
	}); err != nil {
		return nil, err
	}
	b := &board{full: map[string]Snapshot{}}
	for _, a := range covered() {
		got := by[a.Symbol]
		var snap Snapshot
		if got.rec == nil {
			snap = unread(a, cmp.Or(got.reason, "Not read yet. The next run will."))
		} else {
			snap = assess(*got.rec, a, peersOf(all, a.Symbol), got.at, now)
			if snap.Fit == NotEnough {
				snap.Reason = cmp.Or(got.accErr, missing(snap))
			}
			if now.Sub(parse(got.rec.PriceDate)) >= 2*freshPrice {
				snap.Fit, snap.Reason = NotEnough, cmp.Or(got.reason, "Its last price here is from "+longDate(got.rec.PriceDate)+".")
			}
		}
		b.full[a.Symbol] = snap
		b.ideas = append(b.ideas, idea(snap))
	}
	slices.SortStableFunc(b.ideas, rank)
	return b, nil
}

// unread is a company with nothing measured: everything unknown, said as such.
func unread(a market.AssetInfo, reason string) Snapshot {
	none := func() Part { return Part{Verdict: unknown, Checks: []Check{}} }
	return Snapshot{Symbol: a.Symbol, Name: a.Name, Venue: a.VenueName(), Perp: hasPerp(a), Region: a.Listing.Region,
		Sector: companies[a.Symbol].Sector, Cyclical: companies[a.Symbol].Cyclical, Currency: a.Listing.LocalCurrency, Fit: NotEnough,
		Reason: reason, Summary: a.Name + ": not enough data. " + reason, Business: none(), Cheap: none(), Pressure: none(),
		Trap: []Warning{}, Measures: []Measure{}, Quarters: []quarter{}, Prices: []Point{}, Source: "Yahoo Finance",
		SourceURL: yahooPage(a.Listing.Yahoo), Tested: notTested}
}

func missing(s Snapshot) string {
	var parts []string
	for _, p := range []struct {
		name string
		part Part
	}{{"business", s.Business}, {"price", s.Cheap}, {"pressure", s.Pressure}} {
		if p.part.Verdict == unknown {
			parts = append(parts, p.name)
		}
	}
	return "Too few figures to judge the " + strings.Join(parts, " and the ") + "."
}

func idea(s Snapshot) Idea {
	i := Idea{Symbol: s.Symbol, Name: s.Name, Venue: s.Venue, Perp: s.Perp, Region: s.Region, Sector: s.Sector, Currency: s.Currency,
		Price: s.Price, PriceDate: s.PriceDate, Fit: s.Fit, Reason: s.Reason, Business: sum(s.Business), Cheap: sum(s.Cheap),
		Pressure: sum(s.Pressure), Serious: s.Serious, Warnings: []string{}, Spark: []float64{}, Summary: s.Summary}
	for _, w := range s.Trap {
		if w.State == raised {
			i.Warnings = append(i.Warnings, w.Label)
		}
	}
	for _, m := range s.Measures {
		v := m.Value
		switch m.Key {
		case "pe":
			i.PE, i.Accounts = &v, m.To
		case "peMedian":
			i.PEMedian = &v
		case "epsGrowth":
			i.EPSGrowth = &v
		case "from52w":
			i.From52w = &v
		}
	}
	if i.PE != nil && i.PEMedian != nil {
		i.PEDiscount = ptr((1 - *i.PE / *i.PEMedian) * 100)
	}
	for _, p := range s.Prices[max(0, len(s.Prices)-52):] {
		i.Spark = append(i.Spark, p.Value)
	}
	return i
}

var tier = map[string]int{Fits: 0, FitsWarnings: 1, Close: 2, NoFit: 3, NotEnough: 4}

// rankedBy says rank in words, for the page and the chat.
const rankedBy = "By rules, not by a score: stocks that pass all three questions first, then those with warnings, then the close ones. Within each group, fewer warnings first, then the largest discount to the stock's own usual P/E."

func rank(a, b Idea) int {
	return cmp.Or(cmp.Compare(tier[a.Fit], tier[b.Fit]), cmp.Compare(len(a.Warnings), len(b.Warnings)), byDesc(a.PEDiscount, b.PEDiscount),
		cmp.Compare(a.Symbol, b.Symbol))
}

// byDesc orders larger first and unknown last.
func byDesc(a, b *float64) int {
	switch {
	case a == nil && b == nil:
		return 0
	case a == nil:
		return 1
	case b == nil:
		return -1
	}
	return cmp.Compare(*b, *a)
}

// Filter narrows the list. The zero value is every covered company, ranked.
type Filter struct {
	Fit    string // one fit, or "ideas": fits, fits_warnings and close; "" any
	Perp   bool   // only what trades as a perpetual
	Region string // us, asia or ""
	Sector string
	Query  string // in the symbol or name
	Saved  string // a user id: only that user's saved stocks
	Sort   string // "" (the ranking), pe, fall or growth
	Limit  int    // 0 → 50, at most 200
	Offset int
}

// Board is the ranked list and what it was drawn from.
type Board struct {
	Ideas    []Idea         `json:"ideas"`
	Total    int            `json:"total"`  // matching the filter
	Counts   map[string]int `json:"counts"` // by fit, under every filter but fit
	Covered  int            `json:"covered"`
	Read     int            `json:"read"` // measured at least once
	Sectors  []string       `json:"sectors"`
	AsOf     *time.Time     `json:"asOf"` // the newest measurement
	RankedBy string         `json:"rankedBy"`
	Tested   string         `json:"tested"`
	Record   Track          `json:"record"`
	SEC      bool           `json:"sec"`     // filing dates and restatements come from the SEC
	Job      bool           `json:"running"` // the daily job is on
}

// Ideas is the ranked list under a filter.
func (s *Service) Ideas(ctx context.Context, f Filter) (Board, error) {
	b, err := s.board(ctx)
	if err != nil {
		return Board{}, err
	}
	saved := map[string]bool{}
	if f.Saved != "" {
		if saved, err = s.saved(ctx, f.Saved); err != nil {
			return Board{}, err
		}
	}
	out := Board{Ideas: []Idea{}, Counts: map[string]int{Fits: 0, FitsWarnings: 0, Close: 0, NoFit: 0, NotEnough: 0}, Covered: len(b.ideas),
		AsOf: b.asOf, RankedBy: rankedBy, Tested: notTested, Sectors: []string{}, SEC: s.sec != nil, Job: s.o.Companies > 0}
	for _, x := range sectors {
		out.Sectors = append(out.Sectors, x.name)
	}
	slices.Sort(out.Sectors)
	q := strings.ToLower(strings.TrimSpace(f.Query))
	var hit []Idea
	for _, i := range b.ideas {
		if i.PriceDate != "" {
			out.Read++
		}
		if f.Perp && !i.Perp || f.Region != "" && i.Region != f.Region || f.Sector != "" && i.Sector != f.Sector ||
			q != "" && !strings.Contains(strings.ToLower(i.Symbol+" "+i.Name), q) || f.Saved != "" && !saved[i.Symbol] {
			continue
		}
		out.Counts[i.Fit]++
		if f.Fit != "" && f.Fit != i.Fit && !(f.Fit == "ideas" && tier[i.Fit] <= tier[Close]) {
			continue
		}
		hit = append(hit, i)
	}
	key := map[string]func(Idea) *float64{
		"pe":     func(i Idea) *float64 { return neg(i.PE) },
		"fall":   func(i Idea) *float64 { return neg(i.From52w) },
		"growth": func(i Idea) *float64 { return i.EPSGrowth },
	}[f.Sort]
	if key != nil {
		slices.SortStableFunc(hit, func(a, b Idea) int { return byDesc(key(a), key(b)) })
	}
	out.Total = len(hit)
	limit := f.Limit
	if limit <= 0 {
		limit = 50
	}
	lo := min(max(f.Offset, 0), len(hit))
	out.Ideas = append(out.Ideas, hit[lo:min(lo+min(limit, 200), len(hit))]...)
	out.Record, err = s.track(ctx)
	return out, err
}

func neg(v *float64) *float64 {
	if v == nil {
		return nil
	}
	return ptr(-*v)
}

// Snapshot is one company in full.
func (s *Service) Snapshot(ctx context.Context, symbol string) (Snapshot, error) {
	a, ok := market.Lookup(strings.ToUpper(strings.TrimSpace(symbol)))
	if !ok {
		return Snapshot{}, app.ErrNotFound
	}
	b, err := s.board(ctx)
	if err != nil {
		return Snapshot{}, err
	}
	snap, ok := b.full[a.Symbol]
	if !ok {
		return Snapshot{}, app.ErrNotFound
	}
	return snap, nil
}

// Track is what stocks did after the page first showed them as fitting.
type Track struct {
	Picks  []Pick   `json:"picks"` // newest first, at most 50
	Count  int      `json:"count"`
	Since  string   `json:"since"` // the first pick's day
	Up     int      `json:"up"`    // how many are above their price then
	Change *float64 `json:"medianChangePct"`
	Index  *float64 `json:"medianIndexPct"` // the S&P 500 over each one's own days
	Low    *float64 `json:"medianLowPct"`   // the deepest fall on the way
	Note   string   `json:"note"`
}

type Pick struct {
	Symbol   string   `json:"symbol"`
	Name     string   `json:"name"`
	Fit      string   `json:"fit"`
	PickedOn string   `json:"pickedOn"`
	LastOn   string   `json:"lastOn"`
	Change   float64  `json:"changePct"`
	Low      float64  `json:"lowPct"`
	Index    *float64 `json:"indexPct"`
}

const smallSample = 30

func (s *Service) track(ctx context.Context) (Track, error) {
	t := Track{Picks: []Pick{}}
	rows, err := s.d.DB.Query(ctx, "select symbol, fit, picked_on, last_on, change_pct, low_pct, index_pct from value_picks order by picked_on desc, symbol")
	if err != nil {
		return t, err
	}
	var change, index, low []float64
	var p Pick
	var on, last time.Time
	if _, err := pgx.ForEachRow(rows, []any{&p.Symbol, &p.Fit, &on, &last, &p.Change, &p.Low, &p.Index}, func() error {
		if last.After(on) { // nothing has happened to a pick on its own day
			change, low = append(change, p.Change), append(low, p.Low)
			if p.Change > 0 {
				t.Up++
			}
			if p.Index != nil {
				index = append(index, *p.Index)
			}
		}
		if len(t.Picks) < 50 {
			q := p
			q.PickedOn, q.LastOn, q.Name = dstr(on), dstr(last), p.Symbol
			if a, ok := market.Lookup(p.Symbol); ok {
				q.Name = a.Name
			}
			t.Picks = append(t.Picks, q)
		}
		t.Since = dstr(on)
		return nil
	}); err != nil {
		return t, err
	}
	t.Count = len(change)
	mid := func(v []float64) *float64 {
		if len(v) == 0 {
			return nil
		}
		slices.Sort(v)
		return ptr(math.Round(median(v)*10) / 10)
	}
	t.Change, t.Index, t.Low = mid(change), mid(index), mid(low)
	switch {
	case t.Count == 0:
		t.Note = "The record starts with the first stock that fits. Nothing can be said about how these picks do yet."
	case t.Count < smallSample:
		t.Note = fmt.Sprintf("%d stocks so far: too few to say whether these rules work. Prices only, without dividends, fees or funding.", t.Count)
	default:
		t.Note = "Prices only, without dividends, fees or funding. Each stock is followed for a year from the day it first fitted."
	}
	return t, nil
}

func (s *Service) saved(ctx context.Context, user string) (map[string]bool, error) {
	rows, err := s.d.DB.Query(ctx, "select symbol from value_saves where user_id = $1", user)
	if err != nil {
		return nil, err
	}
	out := map[string]bool{}
	var sym string
	_, err = pgx.ForEachRow(rows, []any{&sym}, func() error { out[sym] = true; return nil })
	return out, err
}

// Register mounts /api/value/* behind the session check.
func (s *Service) Register(mux *http.ServeMux) {
	auth := func(f http.HandlerFunc) http.Handler { return s.d.Auth.Require(f) }
	mux.Handle("GET /api/value/ideas", auth(s.handleIdeas))
	mux.Handle("GET /api/value/stocks/{symbol}", auth(s.handleStock))
	mux.Handle("PUT /api/value/saves/{symbol}", auth(s.handleSave))
	mux.Handle("DELETE /api/value/saves/{symbol}", auth(s.handleUnsave))
	mux.Handle("POST /api/value/notes", auth(s.handleNote))
	mux.Handle("GET /api/value/notes/{id}", auth(s.handleGetNote))
}

func badQuery(name, allowed string) error {
	return &app.BadRequest{Msg: name + " must be " + allowed + "."}
}

func parseFilter(q url.Values, user string) (Filter, error) {
	f := Filter{Fit: q.Get("fit"), Region: q.Get("region"), Sector: q.Get("sector"), Query: q.Get("q"), Sort: q.Get("sort")}
	if _, ok := tier[f.Fit]; !ok && f.Fit != "" && f.Fit != "ideas" {
		return f, badQuery("fit", "ideas, fits, fits_warnings, close, no or not_enough")
	}
	switch q.Get("perp") {
	case "", "0", "false":
	case "1", "true":
		f.Perp = true
	default:
		return f, badQuery("perp", "true or false")
	}
	switch q.Get("saved") {
	case "", "0", "false":
	case "1", "true":
		f.Saved = user
	default:
		return f, badQuery("saved", "true or false")
	}
	if f.Region != "" && f.Region != "us" && f.Region != "asia" {
		return f, badQuery("region", "us or asia")
	}
	if f.Sector != "" && !slices.ContainsFunc(sectors, func(x sector) bool { return x.name == f.Sector }) {
		return f, badQuery("sector", "one of the listed sectors")
	}
	if f.Sort != "" && f.Sort != "pe" && f.Sort != "fall" && f.Sort != "growth" {
		return f, badQuery("sort", "pe, fall or growth")
	}
	if len(f.Query) > 60 {
		return f, badQuery("q", "at most 60 characters")
	}
	for name, p := range map[string]*int{"limit": &f.Limit, "offset": &f.Offset} {
		if v := q.Get(name); v != "" {
			n, err := strconv.Atoi(v)
			if err != nil || n < 0 || n > 10000 {
				return f, badQuery(name, "a whole number from 0")
			}
			*p = n
		}
	}
	return f, nil
}

func (s *Service) handleIdeas(w http.ResponseWriter, r *http.Request) {
	user := httpx.UserID(r.Context())
	f, err := parseFilter(r.URL.Query(), user)
	if err != nil {
		app.WriteError(w, err)
		return
	}
	b, err := s.Ideas(r.Context(), f)
	if err != nil {
		app.WriteError(w, err)
		return
	}
	saved, err := s.saved(r.Context(), user)
	if err != nil {
		app.WriteError(w, err)
		return
	}
	for i := range b.Ideas {
		b.Ideas[i].Saved = saved[b.Ideas[i].Symbol]
	}
	httpx.JSON(w, http.StatusOK, b)
}

// stockView is a company with what this user has done about it.
type stockView struct {
	Snapshot
	Saved    *savedAt  `json:"saved"`
	Note     *NoteView `json:"note"` // this user's newest note
	NoteCost int       `json:"noteCost"`
	CanNote  bool      `json:"canNote"` // AI and news search are both set up
}

type savedAt struct {
	At       time.Time `json:"at"`
	Price    *float64  `json:"price"`
	Currency string    `json:"currency"`
}

func (s *Service) handleStock(w http.ResponseWriter, r *http.Request) {
	ctx, user := r.Context(), httpx.UserID(r.Context())
	snap, err := s.Snapshot(ctx, r.PathValue("symbol"))
	if err != nil {
		app.WriteError(w, err)
		return
	}
	v := stockView{Snapshot: snap, NoteCost: usage.CostValueNote, CanNote: s.canNote() == nil}
	var sv savedAt
	err = s.d.DB.QueryRow(ctx, "select saved_at, price, currency from value_saves where user_id = $1 and symbol = $2", user, snap.Symbol).
		Scan(&sv.At, &sv.Price, &sv.Currency)
	if err == nil {
		v.Saved = &sv
	} else if !errors.Is(err, pgx.ErrNoRows) {
		app.WriteError(w, err)
		return
	}
	if v.Note, err = s.latestNote(ctx, user, snap.Symbol); err != nil {
		app.WriteError(w, err)
		return
	}
	httpx.JSON(w, http.StatusOK, v)
}

func (s *Service) handleSave(w http.ResponseWriter, r *http.Request) {
	snap, err := s.Snapshot(r.Context(), r.PathValue("symbol"))
	if err != nil {
		app.WriteError(w, err)
		return
	}
	var price *float64
	if snap.Price > 0 {
		price = &snap.Price
	}
	var v savedAt
	err = s.d.DB.QueryRow(r.Context(), `insert into value_saves as x (user_id, symbol, price, currency) values ($1, $2, $3, $4)
		on conflict (user_id, symbol) do update set symbol = x.symbol returning saved_at, price, currency`,
		httpx.UserID(r.Context()), snap.Symbol, price, snap.Currency).Scan(&v.At, &v.Price, &v.Currency)
	if err != nil {
		app.WriteError(w, err)
		return
	}
	httpx.JSON(w, http.StatusOK, v)
}

func (s *Service) handleUnsave(w http.ResponseWriter, r *http.Request) {
	if _, err := s.d.DB.Exec(r.Context(), "delete from value_saves where user_id = $1 and symbol = $2",
		httpx.UserID(r.Context()), strings.ToUpper(r.PathValue("symbol"))); err != nil {
		app.WriteError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
