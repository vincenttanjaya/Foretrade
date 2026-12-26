// Package calendar knows what is coming that can move a position: company
// results, central-bank decisions and economic releases (macro.go), exchange
// holidays and US options expiry. It says how far prices moved on such days
// before, reminds a user before the events of what they hold, and answers the
// "nothing new before earnings" rule.
//
// Go API, for the chat and the Today page:
//
//	Of(d *app.Deps) *Service                                  the server's one service
//	(*Service).Upcoming(ctx, symbols, from, to) ([]Event, error)
//	    every event in the days from through to; earnings of symbols only, or of
//	    every company when symbols is nil
//	(*Service).For(ctx, userID, Query) (Calendar, error)      the same with the user's
//	    own dates, what they hold and what their liquidation is away: what the page shows
//	(*Service).NextEarnings(ctx, symbol) (Report, error)      one company's next report,
//	    and how sure that is; app.ErrNotFound for a symbol Foretrade doesn't have
//
// All read the database (and a copy in memory) only. A date nobody published
// is never given as one: see the Certainty constants and the states of Report.
package calendar

import (
	"cmp"
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/vincenttanjaya/Foretrade/api/internal/app"
	"github.com/vincenttanjaya/Foretrade/api/internal/live"
	"github.com/vincenttanjaya/Foretrade/api/internal/market"
	"github.com/vincenttanjaya/Foretrade/api/internal/value"
)

// Kinds of Event.
const (
	Earnings = "earnings"
	Macro    = "macro"
	Holiday  = "holiday" // exchanges closed on a weekday
	HalfDay  = "halfDay" // exchanges closing early
	Expiry   = "expiry"  // US stock options expire
)

// What Event.At means.
const (
	Exact  = "exact"  // it happens then
	Before = "before" // some time before At, when the exchange opens
	After  = "after"  // some time after At, when the exchange closes
	AllDay = "day"    // only the date is known: At is when that date begins there
)

// Certainty of an event's date.
const (
	Published = "published" // the publisher lists it
	Ruled     = "ruled"     // it follows from a rule the publisher states
	Listed    = "listed"    // a data source lists it; the company may still move it
	Estimated = "estimated" // worked out from last year's: From and To say how wrong that has been
	Yours     = "yours"     // the user entered it
	Unknown   = "unknown"   // Report only: nobody says
	None      = "none"      // Report only: not a company, so it never reports
)

// Event is one thing that is going to happen.
type Event struct {
	ID        string    `json:"id"`
	Kind      string    `json:"kind"`
	Key       string    `json:"key"` // which one of its kind: "fomc", "cpi"; a company's symbol
	Title     string    `json:"title"`
	About     string    `json:"about"` // what it is, for someone new to it
	Symbol    string    `json:"symbol"`
	Name      string    `json:"name"` // the company's
	Day       string    `json:"day"`  // the date where it happens, YYYY-MM-DD
	At        time.Time `json:"at"`
	When      string    `json:"when"`
	Certainty string    `json:"certainty"`
	From      string    `json:"from"` // an estimate's window, dates where it happens
	To        string    `json:"to"`
	Major     bool      `json:"major"` // moves the whole market
	Mine      bool      `json:"mine"`  // of something the user holds or watches
	Region    string    `json:"region"`
	Venues    []Venue   `json:"venues"` // the exchanges closed or closing early
	Source    string    `json:"source"` // who says so
	SourceURL string    `json:"sourceUrl"`

	Moves       *Moves       `json:"moves"`       // how prices moved the last times; nil when not known
	Liquidation *Liquidation `json:"liquidation"` // what a move is measured against; earnings only
}

// Venue is an exchange in a holiday or an early close.
type Venue struct {
	Code   string `json:"code"`
	City   string `json:"city"`
	Closes string `json:"closes"` // its own clock, "13:00"; "" closed all day
}

// Moves are the price moves on the last days of a kind, up to eight.
type Moves struct {
	Of         string  `json:"of"` // "NVDA", or "S&P 500" for a macro event
	N          int     `json:"n"`
	MedianPct  float64 `json:"medianPct"`  // of their sizes, whichever way
	LargestPct float64 `json:"largestPct"` // signed
	LargestDay string  `json:"largestDay"`
	Over       int     `json:"over"` // trading days each move spans: 1, or 2 where the hour of the report isn't known
	Past       []Move  `json:"past"` // oldest first
}

type Move struct {
	Day string  `json:"day"` // the event's
	Pct float64 `json:"pct"`
}

// Liquidation is how far the price can go against a position.
type Liquidation struct {
	Held     string  `json:"held"`     // "real", "paper", or "" when the user holds none: then at the most leverage PopDEX gives
	Side     string  `json:"side"`     // long | short
	Leverage float64 `json:"leverage"` // 0 = not known
	Pct      float64 `json:"pct"`      // the size of the move; 0 or less: the price of the position held is there already
}

// Says is it for the user who holds the position.
func (l Liquidation) Says() string {
	if l.Pct <= 0 {
		return fmt.Sprintf("Your %s %s is past its liquidation price.", l.Held, l.Side)
	}
	return fmt.Sprintf("Your %s %s is liquidated %.1f%% away.", l.Held, l.Side, l.Pct)
}

// Report is what is known of a company's next results.
type Report struct {
	Symbol string `json:"symbol"`
	Name   string `json:"name"`
	State  string `json:"state"` // Yours, Listed, Estimated, Unknown or None
	Why    string `json:"why"`   // what an estimate rests on, or why nothing is known
	Event  *Event `json:"event"` // nil when Unknown or None
}

// Service holds the calendar. New makes one; Of is the server's.
type Service struct {
	d     *app.Deps
	live  *live.Service
	pace  time.Duration
	clock func() time.Time // tests

	mu    sync.Mutex
	cache *known
}

var services sync.Map

// Of is d's service, so the page, the jobs and the chat share its copy in memory.
func Of(d *app.Deps) *Service {
	if s, ok := services.Load(d); ok {
		return s.(*Service)
	}
	s, _ := services.LoadOrStore(d, New(d))
	return s.(*Service)
}

func New(d *app.Deps) *Service { return &Service{d: d, live: live.New(d), pace: defaultPace} }

// Register mounts d's service.
func Register(mux *http.ServeMux, d *app.Deps) { Of(d).Register(mux) }

func (s *Service) now() time.Time {
	if s.clock != nil {
		return s.clock()
	}
	return time.Now().UTC()
}

// companies are the stocks that report results and whose dates can be looked up, by symbol.
var companies = sync.OnceValue(func() map[string]market.AssetInfo {
	out := map[string]market.AssetInfo{}
	for _, a := range value.Companies() {
		out[a.Symbol] = a
	}
	return out
})

// Upcoming is every event on the dates from through to (their UTC days, a day
// of slack for other clocks left to the caller), soonest first: the earnings of
// symbols, or of every company Foretrade follows when symbols is nil, and all
// macro events, holidays and expiries.
func (s *Service) Upcoming(ctx context.Context, symbols []string, from, to time.Time) ([]Event, error) {
	k, err := s.known(ctx)
	if err != nil {
		return nil, err
	}
	return s.events(k, symbols, nil, from.UTC().Format(time.DateOnly), to.UTC().Format(time.DateOnly)), nil
}

// NextEarnings is symbol's next results, or why they are not known.
func (s *Service) NextEarnings(ctx context.Context, symbol string) (Report, error) {
	info, ok := market.Lookup(symbol)
	if !ok {
		return Report{}, app.ErrNotFound
	}
	k, err := s.known(ctx)
	if err != nil {
		return Report{}, err
	}
	return k.next(info, nil, s.now()), nil
}

func (s *Service) events(k *known, symbols []string, own map[string]dated, from, to string) []Event {
	out := append(optionsExpiry(from, to), closures(from, to)...)
	for i := range macro {
		for _, r := range macro[i].releases() {
			if r.day >= from && r.day <= to {
				e := r.event()
				e.Moves = k.moves["macro:"+e.Key]
				out = append(out, e)
			}
		}
	}
	now := s.now()
	add := func(info market.AssetInfo) {
		var o *dated
		if d, ok := own[info.Symbol]; ok {
			o = &d
		}
		// An estimate is in the range when any day of its window is.
		if r := k.next(info, o, now); r.Event != nil && cmp.Or(r.Event.To, r.Event.Day) >= from && cmp.Or(r.Event.From, r.Event.Day) <= to {
			out = append(out, *r.Event)
		}
		// Reports of the past days a range starts with.
		if today := now.In(venueOf(info).loc).Format(time.DateOnly); from < today {
			for _, d := range k.companies[info.Symbol].dates() {
				if d.Day >= from && d.Day <= to && d.Day < today {
					out = append(out, k.reported(info, d))
				}
			}
		}
	}
	if symbols == nil {
		for _, info := range companies() {
			add(info)
		}
	}
	seen := map[string]bool{}
	for _, sym := range symbols {
		if info, ok := companies()[canonical(sym)]; ok && !seen[info.Symbol] {
			seen[info.Symbol] = true
			add(info)
		}
	}
	for i := range out {
		if out[i].Venues == nil {
			out[i].Venues = []Venue{}
		}
	}
	slices.SortFunc(out, func(a, b Event) int {
		return cmp.Or(a.At.Compare(b.At), cmp.Compare(rank(a), rank(b)), cmp.Compare(a.ID, b.ID))
	})
	return out
}

// rank puts what moves more first among events at the same moment.
func rank(e Event) int {
	switch {
	case e.Kind == Macro && e.Major:
		return 0
	case e.Kind == Macro:
		return 1
	case e.Kind == Earnings:
		return 2
	}
	return 3
}

func canonical(symbol string) string {
	if info, ok := market.Lookup(strings.TrimSpace(symbol)); ok {
		return info.Symbol
	}
	return strings.ToUpper(strings.TrimSpace(symbol))
}

// start is the earliest moment e can happen: what a reminder counts back from.
func (e Event) start() time.Time {
	switch {
	case e.Certainty == Estimated:
		if d, err := time.Parse(time.DateOnly, e.From); err == nil {
			return d
		}
	case e.When == Before:
		return e.At.Add(-beforeOpen)
	}
	return e.At
}

// beforeOpen is how long before the opening bell a "before the open" report
// can come: the SEC starts taking filings at 06:00 in New York, 3½ hours ahead.
const beforeOpen = 3*time.Hour + 30*time.Minute

// WarnHorizons logs, once at boot, the macro schedules that end soon.
func WarnHorizons(now time.Time) {
	h := Horizons(now)
	if len(h) == 0 {
		return
	}
	ends := make([]string, len(h))
	for i, x := range h {
		ends[i] = x.Key + " " + x.Last
	}
	slog.Warn("event calendar ends soon: add each publisher's next dates (internal/calendar/macro.go)",
		"withinDays", market.CalendarWarnDays, "lastDate", strings.Join(ends, ", "))
}
