package board

import (
	"context"
	"errors"
	"math"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/vincenttanjaya/Foretrade/api/internal/app"
	"github.com/vincenttanjaya/Foretrade/api/internal/httpx"
	"github.com/vincenttanjaya/Foretrade/api/internal/market"
	"github.com/vincenttanjaya/Foretrade/api/internal/paper"
)

// Row is one perp on the board. null is a number nobody could read; Why says so under the field's name.
type Row struct {
	Symbol    string `json:"symbol"`
	Name      string `json:"name"`
	Kind      string `json:"kind"`   // stock | etf | index
	Region    string `json:"region"` // us | asia, "" where it isn't known
	Exchange  string `json:"exchange"`
	Venue     string `json:"venue"` // popdex | binance-futures
	Contract  string `json:"contract"`
	Confirmed bool   `json:"confirmed"` // Foretrade knows which share it follows

	Price           *float64 `json:"price"`
	ChangePct       *float64 `json:"changePct"` // 24 hours
	VolumeUsd       *float64 `json:"volumeUsd"` // 24 hours
	OpenInterestUsd *float64 `json:"openInterestUsd"`

	// A long pays when these are above zero. A year is 365 such days, not compounded.
	FundingDayPct  *float64   `json:"fundingDayPct"`
	FundingYearPct *float64   `json:"fundingYearPct"`
	FundingHours   int        `json:"fundingHours"` // between settlements
	NextFundingAt  *time.Time `json:"nextFundingAt"`

	MaxLeverage    *int     `json:"maxLeverage"`
	MaxLeverageUsd *float64 `json:"maxLeverageUsd"` // the largest position at it
	TermsEstimated bool     `json:"termsEstimated"`
	LiquidationPct *float64 `json:"liquidationPct"` // how far below its entry a small long at the most leverage, on its own margin, is liquidated
	NormalDayPct   *float64 `json:"normalDayPct"`   // the middle of the last sessions' moves
	NormalDayOf    string   `json:"normalDayOf"`    // stock | perp: whose days
	Sessions       int      `json:"sessions"`       // how many
	SessionsPast   *int     `json:"sessionsPast"`   // of those, how many fell that far below the close before
	BasisPct       *float64 `json:"basisPct"`       // the perp's price against the stock's last close, in dollars
	BasisDay       string   `json:"basisDay"`       // that close's own date

	Session   string     `json:"session"` // open | closed | unknown: the stock's own exchange
	ChangesAt *time.Time `json:"changesAt"`

	Paper   bool `json:"paper"`   // an open paper position in this row's symbol
	Real    bool `json:"real"`    // an open real position in the stock, on whichever exchange
	Watched bool `json:"watched"` // on a watchlist, under either exchange's symbol

	Why map[string]string `json:"why"`
}

// Venue is how one exchange's numbers were read this time.
type Venue struct {
	Venue   string `json:"venue"`
	Name    string `json:"name"`
	OK      bool   `json:"ok"`
	Message string `json:"message"`
}

// Board is GET /api/board.
type Board struct {
	Rows   []Row     `json:"rows"`
	Venues []Venue   `json:"venues"`
	At     time.Time `json:"at"`
	// Reading counts the rows whose past days are still to be read after a restart.
	Reading int `json:"reading"`
}

// Service answers both questions. Its zero value is not ready: New makes one.
type Service struct {
	d    *app.Deps
	now  func() time.Time
	pace time.Duration // between two reads of Yahoo Finance, as internal/calendar

	mu       sync.Mutex
	days     map[string]history // by source.key
	rates    map[string]rate    // by currency
	interest map[string]interest
	seen     time.Time     // when somebody last opened the board
	opened   chan struct{} // wakes followInterest
}

func New(d *app.Deps) *Service {
	return &Service{d: d, now: time.Now, pace: 2500 * time.Millisecond, days: map[string]history{}, rates: map[string]rate{},
		interest: map[string]interest{}, opened: make(chan struct{}, 1)}
}

var services sync.Map

// Of is d's service, so the page and the worker share one copy in memory.
func Of(d *app.Deps) *Service {
	if s, ok := services.Load(d); ok {
		return s.(*Service)
	}
	s, _ := services.LoadOrStore(d, New(d))
	return s.(*Service)
}

// Register mounts GET /api/market/order-cost and GET /api/board.
func Register(mux *http.ServeMux, d *app.Deps) {
	s := Of(d)
	mux.Handle("GET /api/market/order-cost", d.Auth.Require(http.HandlerFunc(s.handleCost)))
	mux.Handle("GET /api/board", d.Auth.Require(http.HandlerFunc(s.handleBoard)))
}

func venueName(venue string) string { return market.AssetInfo{Venue: venue}.VenueName() }

// venueProblem is Binance's own word on why it doesn't answer, "" when there is none.
func (s *Service) venueProblem(venue string, err error) string {
	if venue != market.BinanceFuturesVenue || err != nil && !errors.Is(err, market.ErrVenueUnavailable) {
		return ""
	}
	for _, v := range s.d.Market.Venues() {
		if v.Venue == venue {
			return v.Message
		}
	}
	return ""
}

const maxNotional = 1e9

func (s *Service) handleCost(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	bad := func(msg string) { app.WriteError(w, &app.BadRequest{Msg: msg}) }
	info, ok := market.Lookup(strings.ToUpper(q.Get("symbol")))
	if !ok {
		bad("Unknown symbol.")
		return
	}
	side := q.Get("side")
	if side != "buy" && side != "sell" {
		bad("side must be buy or sell.")
		return
	}
	notional, err := strconv.ParseFloat(q.Get("notional"), 64)
	if err != nil || !(notional > 0) || notional > maxNotional {
		bad("notional must be a number of dollars above 0 and at most 1,000,000,000.")
		return
	}
	leverage, err := strconv.Atoi(q.Get("leverage"))
	if err != nil || leverage < 1 || leverage > 1000 {
		bad("leverage must be a whole number of at least 1.")
		return
	}
	httpx.JSON(w, http.StatusOK, s.Cost(r.Context(), info, side, notional, leverage))
}

// Cost is what a market order for notional dollars of info would cost on its
// exchange's own order book now. What couldn't be read is a Reason in it.
func (s *Service) Cost(ctx context.Context, info market.AssetInfo, side string, notional float64, leverage int) Cost {
	venue := market.PopdexVenue
	if info.FuturesContractName() != "" {
		venue = market.BinanceFuturesVenue
	}
	c := Cost{Symbol: info.Symbol, Side: side, Notional: notional, Leverage: leverage, Venue: venueName(venue)}
	book, err := s.d.Market.OrderBook(ctx, info.Symbol)
	switch {
	case err == nil:
	case errors.Is(err, market.ErrNoContract):
		c.Venue = ""
		c.Reason = "Neither PopDEX nor Binance lists this, so there is no order book to read."
		return c
	default:
		c.Reason = s.venueProblem(venue, err)
		if c.Reason == "" {
			c.Reason = c.Venue + "'s order book can't be read right now, so the cost is unknown."
		}
		return c
	}
	c.Contract = book.Contract
	terms, known := paper.VenueTermsOf(info.Symbol)
	rate := 0.0
	if known {
		rate, c.FeeEstimated = terms.FeeRate, terms.Estimated
	}
	c.fill(book, rate, func(qty, price float64) *float64 {
		est, ok := paper.EstimatePerp(info.Symbol, qty, price, leverage, 0)
		if !ok {
			return nil
		}
		c.Leverage = est.Leverage
		return &est.Margin
	}, s.now())
	if f, ok := market.FuturesOf(info.Symbol); ok && c.Book != nil {
		if least := max(f.Contract.MinNotional, f.Contract.MinQty*c.Book.Mid); least > notional {
			c.SmallestUsd = &least
		}
	}
	return c
}

func (s *Service) handleBoard(w http.ResponseWriter, r *http.Request) {
	b, err := s.Board(r.Context(), httpx.UserID(r.Context()))
	if err != nil {
		app.WriteError(w, err)
		return
	}
	httpx.JSON(w, http.StatusOK, b)
}

// Board is every stock, fund and index perp on both exchanges, with userID's own marked.
func (s *Service) Board(ctx context.Context, userID string) (Board, error) {
	s.mu.Lock()
	s.seen = s.now()
	s.mu.Unlock()
	select {
	case s.opened <- struct{}{}:
	default:
	}
	mine, err := s.mine(ctx, userID)
	if err != nil {
		return Board{}, err
	}
	perps, failed := s.d.Market.PerpMarkets(ctx)
	if err := ctx.Err(); err != nil {
		return Board{}, err
	}
	now := s.now()
	b := Board{Rows: make([]Row, 0, len(perps)), At: now.UTC()}
	for _, venue := range []string{market.PopdexVenue, market.BinanceFuturesVenue} {
		v := Venue{Venue: venue, Name: venueName(venue), OK: true}
		if err, bad := failed[venue]; bad {
			v.OK, v.Message = false, s.venueProblem(venue, err)
			if v.Message == "" {
				v.Message = v.Name + "'s prices can't be read right now."
			}
		} else if venue == market.BinanceFuturesVenue && !hasVenue(perps, venue) {
			v.OK, v.Message = false, s.venueProblem(venue, nil)
			if v.Message == "" {
				v.Message = "Binance's stock perps haven't been read yet."
			}
		}
		b.Venues = append(b.Venues, v)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, p := range perps {
		row := s.row(p, failed[p.On] != nil, now)
		of := market.OfInstrument(p.Symbol)
		row.Paper, row.Real, row.Watched = mine.paper[p.Symbol], mine.real[of], mine.watched[of]
		if s.days[sourceOf(p.AssetInfo).key()].tried.IsZero() {
			b.Reading++
		}
		b.Rows = append(b.Rows, row)
	}
	return b, nil
}

func hasVenue(perps []market.PerpMarket, venue string) bool {
	for _, p := range perps {
		if p.On == venue {
			return true
		}
	}
	return false
}

// row works out one perp's numbers; s.mu is held.
func (s *Service) row(p market.PerpMarket, failed bool, now time.Time) Row {
	r := Row{Symbol: p.Symbol, Name: p.Name, Kind: p.Kind(), Venue: p.On, Contract: p.Contract, Confirmed: true,
		Price: p.Price, ChangePct: p.Change24hPct, VolumeUsd: p.Volume24hUsd, OpenInterestUsd: p.OpenInterestUsd,
		FundingHours: p.FundingHours, NextFundingAt: p.NextFundingAt, Session: "unknown", Why: map[string]string{}}
	if f, ok := market.FuturesOf(p.Symbol); ok {
		r.Confirmed = f.Confirmed
	}
	name := venueName(p.On)
	unread := name + " didn't give this number."
	if failed {
		unread = name + " can't be read right now."
	}
	why := func(field string, missing bool, reason string) {
		if missing {
			r.Why[field] = reason
		}
	}

	if p.On == market.BinanceFuturesVenue {
		x := s.interest[p.Contract]
		if fresh := now.Sub(x.at) <= interestKept; fresh && p.Price != nil {
			usd := x.qty * *p.Price
			r.OpenInterestUsd = &usd
		}
		if !failed {
			why("openInterestUsd", r.OpenInterestUsd == nil, "Binance gives this one contract at a time. It is being read.")
		}
	}
	if p.FundingRate != nil && p.FundingHours > 0 {
		day := *p.FundingRate * 24 / float64(p.FundingHours) * 100
		year := day * 365
		r.FundingDayPct, r.FundingYearPct = &day, &year
	}
	for field, missing := range map[string]bool{"price": r.Price == nil, "changePct": r.ChangePct == nil, "volumeUsd": r.VolumeUsd == nil,
		"openInterestUsd": r.OpenInterestUsd == nil && r.Why["openInterestUsd"] == "", "funding": r.FundingDayPct == nil} {
		why(field, missing, unread)
	}

	if terms, ok := paper.VenueTermsOf(p.Symbol); ok {
		r.MaxLeverage, r.MaxLeverageUsd, r.TermsEstimated = &terms.MaxLeverage, &terms.UpTo, terms.Estimated
		// The distance is a share of the entry price, so any price will do.
		if est, ok := paper.EstimatePerp(p.Symbol, min(1000, terms.UpTo)/100, 100, terms.MaxLeverage, 0); ok && est.Liquidation != nil {
			away := 100 - *est.Liquidation
			r.LiquidationPct = &away
		}
	}
	why("maxLeverage", r.MaxLeverage == nil, "The exchange's leverage steps for this contract aren't known here.")
	why("liquidationPct", r.LiquidationPct == nil, "Unknown without the exchange's leverage steps.")

	h := s.days[sourceOf(p.AssetInfo).key()]
	r.NormalDayOf = "stock"
	if h.perp || p.Listing == nil || p.Listing.Yahoo == "" {
		r.NormalDayOf = "perp"
	}
	if pct, n, ok := normalDay(h.days); ok {
		r.NormalDayPct, r.Sessions = &pct, n
		if r.LiquidationPct != nil {
			past := reached(h.days, *r.LiquidationPct)
			r.SessionsPast = &past
		}
	} else {
		switch {
		case h.tried.IsZero():
			r.Why["normalDayPct"] = "Its past days are still being read. This takes a few minutes after a restart."
		case h.failed && len(h.days) == 0:
			r.Why["normalDayPct"] = "Its past days can't be read right now."
		default:
			r.Why["normalDayPct"] = "Too few past days to say what a normal one is."
		}
	}
	if reason := s.basis(&r, p, h, now); reason != "" {
		r.Why["basisPct"] = reason
	}

	if l := p.Listing; l != nil {
		r.Region, r.Exchange = l.Region, l.SessionVenue
		if hours, ok := market.HoursAt(l.SessionVenue, now); ok {
			if r.Session, r.ChangesAt = "closed", hours.ChangesAt; hours.Open {
				r.Session = "open"
			}
		}
	}
	why("session", r.Session == "unknown", "The exchange's hours for today aren't confirmed here.")
	return r
}

const (
	basisMost = 30.0                // % apart; further, the two are more likely on different scales
	closeKept = 12 * 24 * time.Hour // the longest closure is 11 days
)

// basis sets the perp's distance from the stock's last close, or says why there is none.
func (s *Service) basis(r *Row, p market.PerpMarket, h history, now time.Time) string {
	switch {
	case p.Listing == nil || p.Listing.Yahoo == "":
		return "There is no stock price to compare it with here."
	case p.Price == nil:
		return "Unknown without the perp's price."
	case h.tried.IsZero():
		return "The stock's last close is still being read."
	case len(h.days) == 0:
		return "The stock's last close can't be read right now."
	}
	last := h.days[len(h.days)-1]
	if day, err := time.Parse(time.DateOnly, last.Day); err != nil || now.Sub(day) > closeKept {
		return "The last close read is from " + last.Day + ", too long ago to compare."
	}
	usd := 1.0
	if h.currency != "USD" {
		x := s.rates[h.currency]
		if x.usd <= 0 || now.Sub(x.at) > ratesKept {
			return "The exchange rate can't be read right now."
		}
		usd = x.usd
	}
	pct := (*p.Price/(last.C*usd) - 1) * 100
	if math.IsNaN(pct) || math.Abs(pct) > basisMost {
		return "The perp and the stock are more than 30% apart, so they may not be priced for the same amount of stock."
	}
	r.BasisPct, r.BasisDay = &pct, last.Day
	return ""
}

// own is what a user has open or follows, by symbol. Paper and real stay apart.
type own struct{ paper, real, watched map[string]bool }

// mine reads userID's own. Real positions and watchlists count for the stock on both exchanges.
func (s *Service) mine(ctx context.Context, userID string) (own, error) {
	o := own{map[string]bool{}, map[string]bool{}, map[string]bool{}}
	rows, err := s.d.DB.Query(ctx, `select 'paper', symbol from positions where user_id = $1 and qty <> 0
		union select 'real', symbol from live_manual where user_id = $1 and closed_at is null
		union select 'real', p->>'symbol' from live_accounts a, jsonb_array_elements(case jsonb_typeof(a.state->'positions') when 'array' then a.state->'positions' else '[]' end) p
			where a.user_id = $1 and p->>'symbol' is not null
		union select 'watched', i.symbol from watchlists l join watchlist_items i on i.list_id = l.id where l.user_id = $1`, userID)
	if err != nil {
		return o, err
	}
	var kind, symbol string
	_, err = pgx.ForEachRow(rows, []any{&kind, &symbol}, func() error {
		switch kind {
		case "paper":
			o.paper[symbol] = true
		case "real":
			o.real[market.OfInstrument(symbol)] = true
		default:
			o.watched[market.OfInstrument(symbol)] = true
		}
		return nil
	})
	return o, err
}
