// Package hold answers whether a leveraged position outlasts the time its
// thesis needs: what past holds of the same length came to at each leverage,
// the money that would have carried them, what the time costs in funding, and
// the same thesis put on in ways that survive more often. Everything is
// arithmetic on the instrument's own daily history; nothing here asks a model,
// stores a row or places an order.
package hold

import (
	"cmp"
	"context"
	"fmt"
	"log/slog"
	"math"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/vincenttanjaya/Foretrade/api/internal/app"
	"github.com/vincenttanjaya/Foretrade/api/internal/httpx"
	"github.com/vincenttanjaya/Foretrade/api/internal/market"
	"github.com/vincenttanjaya/Foretrade/api/internal/paper"
)

// Survival is GET /api/hold/survival: every past start day of a holding time.
type Survival struct {
	Symbol      string  `json:"symbol"`
	Name        string  `json:"name"`
	Tradable    bool    `json:"tradable"` // an instrument with a perpetual here
	Side        string  `json:"side"`
	Days        int     `json:"days"`
	Price       float64 `json:"price"` // USD
	PriceLive   bool    `json:"priceLive"`
	DownNowPct  float64 `json:"downNowPct"` // below the 52-week high, 0 at or above it
	DownPct     float64 `json:"downPct"`    // the condition of Down
	All         Group   `json:"all"`
	Down        Group   `json:"down"`  // the starts at least DownPct below their 52-week high
	Basis       string  `json:"basis"` // all | down: the set the answer reads. down when the stock is that far below now and the set holds enough separate holds
	History     History `json:"history"`
	Terms       Terms   `json:"terms"`
	TermsListed bool    `json:"termsListed"` // false: the venue has no such contract and its terms for large US stocks stand in
	Funding     Funding `json:"funding"`
	// Notes say what the figures rest on, for a reader.
	Notes []string `json:"notes"`
}

// Service computes and caches. Its zero value is not ready: New makes one.
type Service struct {
	d     *app.Deps
	now   func() time.Time
	slots chan struct{} // computations at once

	mu     sync.Mutex
	series map[string]kept[*series]
	rates  map[string]kept[rates]
	// others counts the reads of stocks that are no instrument here, until otherUntil.
	others     int
	otherUntil time.Time
}

type kept[T any] struct {
	val   T
	until time.Time
}

type rates struct {
	hourly []float64
	source string
}

const (
	seriesTTL  = 3 * time.Hour // Yahoo's own cache holds a lifetime chart for 12
	ratesTTL   = 30 * time.Minute
	failTTL    = time.Minute
	maxSeries  = 32 // about 0.6 MB each
	maxRates   = 256
	maxCompute = 2
	maxOthers  = 200
)

func New(d *app.Deps) *Service {
	return &Service{d: d, now: time.Now, slots: make(chan struct{}, maxCompute), series: map[string]kept[*series]{}, rates: map[string]kept[rates]{}}
}

var services sync.Map

// Of is d's service, so the page and the chat share its series in memory.
func Of(d *app.Deps) *Service {
	if s, ok := services.Load(d); ok {
		return s.(*Service)
	}
	s, _ := services.LoadOrStore(d, New(d))
	return s.(*Service)
}

// acquire waits for a computing slot: a year-long hold over forty years of
// bars takes a few hundred milliseconds of one core, and no more than maxCompute run at once.
func (s *Service) acquire(ctx context.Context) (release func(), err error) {
	select {
	case s.slots <- struct{}{}:
		return func() { <-s.slots }, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// Survival is the past holds of symbol for days, on side ("long" or "short"),
// under terms; the zero Terms are PopDEX's for the symbol.
func (s *Service) Survival(ctx context.Context, symbol, side string, days int, terms Terms) (Survival, error) {
	q, err := s.load(ctx, symbol, side, days, 0, terms)
	if err != nil {
		return Survival{}, err
	}
	return q.out, nil
}

// query is one question's inputs and its answer so far.
type query struct {
	series   *series
	side     float64
	days     int
	drag     float64 // hourly funding charged to past holds, a fraction: a cost, never an income
	terms    Terms
	onlyDown bool // the basis
	all      []start
	out      Survival
}

func leverages(most int) []float64 {
	out := []float64{}
	for _, l := range []float64{1, 1.5, 2, 2.5, 3, 4, 5, 6, 8, 10, 12, 15, 20, 25, 30, 40, 50, 75, 100} {
		if l <= float64(most) {
			out = append(out, l)
		}
	}
	return withSetting(out, most)
}

// withSetting adds a leverage to an ascending list that lacks it.
func withSetting(list []float64, leverage int) []float64 {
	l := float64(leverage)
	if i, found := slices.BinarySearch(list, l); !found {
		list = slices.Insert(list, i, l)
	}
	return list
}

func (s *Service) load(ctx context.Context, symbol, side string, days int, downPct float64, terms Terms) (*query, error) {
	sign, err := normSide(side)
	if err != nil {
		return nil, err
	}
	if days == 0 {
		days = defaultDays
	}
	if days < 1 || days > maxDays {
		return nil, &app.BadRequest{Msg: "days must be from 1 to 365."}
	}
	if downPct != 0 && !(downPct >= 5 && downPct <= 90) {
		return nil, &app.BadRequest{Msg: "down must be from 5 to 90."}
	}
	sr, err := s.history(ctx, symbol)
	if err != nil {
		return nil, err
	}
	listed := true
	if len(terms.Tiers) == 0 {
		terms, listed = paper.PopdexMargin(sr.symbol)
	}
	q := &query{series: sr, side: sign, days: days, terms: terms}
	o := &q.out
	*o = Survival{Symbol: sr.symbol, Name: sr.name, Tradable: sr.perp, Side: map[bool]string{true: "long", false: "short"}[sign > 0], Days: days,
		History: sr.info, Terms: terms, TermsListed: listed, Price: sr.c[len(sr.c)-1]}
	dollars := sr.info.Currency == "USD"
	if sr.instrument {
		if a, err := s.d.Market.Quote(ctx, sr.symbol); err == nil && a.Price > 0 {
			o.Price, o.PriceLive, dollars = a.Price, !a.Halted, true
		} else if ctx.Err() != nil {
			return nil, ctx.Err()
		}
	}
	if !dollars {
		return nil, fmt.Errorf("%w: no price in dollars for %s", market.ErrUpstream, sr.symbol)
	}
	latest := o.Price
	if sr.info.Currency != "USD" {
		latest = sr.c[len(sr.c)-1] // its history is in another currency than the price
	}
	o.DownNowPct = max(1-latest/sr.info.High52w, 0) * 100
	if o.DownPct = downPct; downPct == 0 {
		o.DownPct = min(math.Floor(o.DownNowPct/10)*10, 50)
		if o.DownPct < 10 {
			o.DownPct = 20
		}
	}

	r := s.hourly(ctx, sr)
	o.Funding = fundingFor(r.hourly, r.source, sign, terms)
	q.drag = max(sign*o.Funding.AvgPct/100, 0)

	release, err := s.acquire(ctx)
	if err != nil {
		return nil, err
	}
	defer release()
	q.all = sr.starts(days, sign, 1, q.drag, terms)
	down := sr.down(q.all, o.DownPct)
	rungs := leverages(terms.MaxLeverage)
	o.All, o.Down = sr.group(q.all, days, rungs), sr.group(down, days, rungs)
	o.Basis = "all"
	if o.DownNowPct >= o.DownPct && !o.Down.Thin {
		o.Basis, q.onlyDown = "down", true
	}
	o.Notes = q.notes()
	return q, nil
}

// basis is the past starts the answer reads, for a position worth value: its
// size matters only once it leaves the first margin tier.
func (q *query) basis(value float64) []start {
	all := q.all
	if value > q.terms.Tiers[0].UpTo/2 {
		all = q.series.starts(q.days, q.side, value, q.drag, q.terms)
	}
	if q.onlyDown {
		return q.series.down(all, q.out.DownPct)
	}
	return all
}

func (q *query) notes() []string {
	o, t := &q.out, q.terms
	notes := []string{
		fmt.Sprintf("Prices: %s, %s to %s, split-adjusted. Every day the exchange traded is one start, bought at its close and held %d days.", o.History.Source, o.History.From, o.History.To, o.Days),
		fmt.Sprintf("Neighbouring starts share most of their days, so %s starts are worth about %d separate holds. The ranges shown are for that many.", thousands(o.All.N), o.All.Separate),
	}
	if o.History.Nights {
		notes = append(notes, "Perps also trade at night and on weekends, where the listing shows no price. Each day's worst price is pushed a tenth of a normal day's move further for that. Estimate, measured on 29 PopDEX stock perps from mid-November to 24 December 2026.")
	}
	if o.TermsListed {
		notes = append(notes, fmt.Sprintf("Margin: %s's terms for %s of %s, %.4g%% maintenance plus the %.4g%% taker fee on the first tier, at most %d×.", t.Venue, t.Contract, t.AsOf, t.Tiers[0].MaintenanceRate*100, t.FeeRate*100, t.MaxLeverage))
	} else {
		notes = append(notes, fmt.Sprintf("%s has no %s contract. Its terms for large US stocks stand in: up to %d×, %.4g%% maintenance. The venue you use may ask for more.", t.Venue, o.Symbol, t.MaxLeverage, t.Tiers[0].MaintenanceRate*100))
	}
	notes = append(notes, "Liquidated means the money behind the position fell to its maintenance margin on some day. PopDEX closes a small isolated position there at market; what is left, if anything, comes back. In cross margin it first closes only a part.")
	if o.Funding.Assumed {
		notes = append(notes, fmt.Sprintf("No funding rate could be read for %s. %s's base rate stands in: %.3g%% a year.", o.Symbol, t.Venue, o.Funding.AvgPct*24*365))
	} else {
		notes = append(notes, fmt.Sprintf("Funding: the average hourly rate %s settled over the last %d hours, %.3g%% a year, charged through every past hold. What it was then is not known.", o.Funding.Source, o.Funding.Hours, o.Funding.AvgPct*24*365))
	}
	return append(notes, "The history is of a company that is still listed: the ones that failed are not in it. Dividends are not counted.")
}

// history is symbol's bars, read at most every seriesTTL.
func (s *Service) history(ctx context.Context, symbol string) (*series, error) {
	info, ok := market.Lookup(symbol)
	key := cmp.Or(info.Symbol, strings.ToUpper(strings.TrimSpace(symbol)))
	s.mu.Lock()
	k, now := s.series[key], s.now()
	cached := k.val != nil && now.Before(k.until)
	if !cached && !ok { // any US ticker is read, so the shared Yahoo budget needs a bound
		if now.After(s.otherUntil) {
			s.others, s.otherUntil = 0, now.Add(time.Hour)
		}
		s.others++
	}
	busy := s.others > maxOthers
	s.mu.Unlock()
	if cached {
		return k.val, nil
	}
	if !ok && busy {
		return nil, fmt.Errorf("%w: %d stocks outside the market list read this hour", market.ErrUpstream, maxOthers)
	}
	sr, err := loadSeries(ctx, s.d, symbol)
	if err != nil {
		return nil, err
	}
	keep(s, s.series, sr.symbol, sr, seriesTTL, maxSeries)
	return sr, nil
}

// hourly is the symbol's recent funding, none for a stock without a perp or when it can't be read.
func (s *Service) hourly(ctx context.Context, sr *series) rates {
	if !sr.perp {
		return rates{}
	}
	s.mu.Lock()
	k, ok := s.rates[sr.symbol]
	s.mu.Unlock()
	if ok && s.now().Before(k.until) {
		return k.val
	}
	var r rates
	var err error
	r.hourly, r.source, err = loadRates(ctx, s.d.Market, sr.symbol, s.now())
	ttl := ratesTTL
	if err != nil {
		if ctx.Err() != nil {
			return r
		}
		slog.Warn("hold: funding history", "symbol", sr.symbol, "err", err)
		ttl = failTTL
	}
	keep(s, s.rates, sr.symbol, r, ttl, maxRates)
	return r
}

// keep stores val, dropping the entry that ends first when the map is full.
func keep[T any](s *Service, m map[string]kept[T], key string, val T, ttl time.Duration, most int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := m[key]; !ok && len(m) >= most {
		oldest := ""
		for k, v := range m {
			if oldest == "" || v.until.Before(m[oldest].until) {
				oldest = k
			}
		}
		delete(m, oldest)
	}
	m[key] = kept[T]{val, s.now().Add(ttl)}
}

type handler struct{ s *Service }

// Register mounts GET /api/hold/survival and GET /api/hold/plan.
func Register(mux *http.ServeMux, d *app.Deps, s *Service) {
	h := handler{s}
	mux.Handle("GET /api/hold/survival", d.Auth.Require(http.HandlerFunc(h.survival)))
	mux.Handle("GET /api/hold/plan", d.Auth.Require(http.HandlerFunc(h.plan)))
}

// form reads numbers from a query string; the first that is not one is err.
type form struct {
	r   *http.Request
	err error
}

func (f *form) num(name string) float64 {
	v := f.r.URL.Query().Get(name)
	if v == "" {
		return 0
	}
	x, err := strconv.ParseFloat(v, 64)
	if err != nil || math.IsNaN(x) || math.IsInf(x, 0) {
		f.err = cmp.Or(f.err, error(&app.BadRequest{Msg: name + " must be a number."}))
	}
	return x
}

func (f *form) whole(name string) int {
	x := f.num(name)
	if x != math.Trunc(x) || math.Abs(x) > 1e6 {
		f.err = cmp.Or(f.err, error(&app.BadRequest{Msg: name + " must be a whole number."}))
		return 0
	}
	return int(x)
}

func (h handler) survival(w http.ResponseWriter, r *http.Request) {
	f, q := form{r: r}, r.URL.Query()
	days, down := f.whole("days"), f.num("down")
	if f.err != nil {
		app.WriteError(w, f.err)
		return
	}
	out, err := h.s.load(r.Context(), q.Get("symbol"), q.Get("side"), days, down, Terms{})
	if err != nil {
		app.WriteError(w, err)
		return
	}
	httpx.JSON(w, http.StatusOK, out.out)
}

func (h handler) plan(w http.ResponseWriter, r *http.Request) {
	f, q := form{r: r}, r.URL.Query()
	ask := Ask{Symbol: q.Get("symbol"), Side: q.Get("side"), Days: f.whole("days"), Money: f.num("money"), Exposure: f.num("exposure"),
		Leverage: f.whole("leverage"), Mode: q.Get("mode"), Target: f.num("target"), Wrong: f.num("wrong"), Steps: f.whole("steps"), DownPct: f.num("down")}
	if f.err != nil {
		app.WriteError(w, f.err)
		return
	}
	out, err := h.s.Plan(r.Context(), ask, Terms{})
	if err != nil {
		app.WriteError(w, err)
		return
	}
	httpx.JSON(w, http.StatusOK, out)
}

func usd(x float64) string { return paper.Money(x) }

func thousands(n int) string {
	s := strconv.Itoa(n)
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	return s
}
