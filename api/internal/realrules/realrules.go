// Package realrules holds the user's own rules (package plan) against their
// real accounts (package live): which ones what they hold breaks, and what
// today and this week came to there. It only reads and says. It stops nothing:
// an order on an exchange never passes through Foretrade. What an account
// doesn't show is said to be unknown, never fine.
package realrules

import (
	"context"
	"errors"
	"fmt"
	"math"
	"net/http"
	"slices"
	"time"

	"github.com/vincenttanjaya/Foretrade/api/internal/app"
	"github.com/vincenttanjaya/Foretrade/api/internal/httpx"
	"github.com/vincenttanjaya/Foretrade/api/internal/journal"
	"github.com/vincenttanjaya/Foretrade/api/internal/live"
	"github.com/vincenttanjaya/Foretrade/api/internal/market"
	"github.com/vincenttanjaya/Foretrade/api/internal/plan"
)

// How old the last read of an account may be: one that holds something is read every minute, an idle one every 15.
const (
	staleHolding = 5 * time.Minute
	staleIdle    = 40 * time.Minute
)

// apart is how far the last candle here may be from the exchange's price now. Beyond it they are not the same thing.
// Without that price, the last fill's will do to notice another unit: a coin, or a thousand of them.
const (
	apart     = 0.03
	otherUnit = 0.5
)

// Report is every real account against the rules.
type Report struct {
	TimeZone string    `json:"timeZone"` // "" = UTC, none picked
	Rules    int       `json:"rules"`    // how many are on
	Accounts []Account `json:"accounts"`
}

// Account is one real account against the rules.
type Account struct {
	ID       string     `json:"id"`
	Name     string     `json:"name"`
	Venue    string     `json:"venue"`    // popdex | binance | bitget | manual | import
	SyncedAt *time.Time `json:"syncedAt"` // null: entered, or never read
	// Unread is why none of the rules could be held against it, a sentence; "" when they were. Findings is empty then.
	Unread   string         `json:"unread"`
	Day      Result         `json:"day"`
	Week     Result         `json:"week"`
	Findings []plan.Finding `json:"findings"` // one for each rule that is on
}

// Result is what a day or week came to so far, open positions included.
type Result struct {
	Pnl       *float64 `json:"pnl"`       // null: not known
	Estimated bool     `json:"estimated"` // what was held at the start is priced from candles, or a cost isn't in it
	Note      string   `json:"note"`      // what is missing
}

// Service reads the report. New is cheap.
type Service struct {
	d    *app.Deps
	live *live.Service
	book *journal.Service
}

func New(d *app.Deps) *Service {
	l := live.New(d)
	return &Service{d: d, live: l, book: journal.New(d, journal.Live{Service: l})}
}

// Register mounts GET /api/plan/real (contract: "My rules").
func Register(mux *http.ServeMux, d *app.Deps) {
	s := New(d)
	mux.Handle("GET /api/plan/real", d.Auth.Require(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		out, err := s.Report(r.Context(), httpx.UserID(r.Context()))
		if err != nil {
			app.WriteError(w, err)
			return
		}
		httpx.JSON(w, http.StatusOK, out)
	})))
}

// Report holds userID's rules against each real account on its own: two accounts are never added up.
func (s *Service) Report(ctx context.Context, userID string) (Report, error) {
	out := Report{Accounts: []Account{}}
	if s.d.Plan == nil {
		return out, nil
	}
	f, err := s.d.Plan.Frame(ctx, userID)
	if err != nil {
		return out, err
	}
	out.TimeZone, out.Rules = f.TimeZone, len(f.Rules)
	snap, err := s.live.Snapshot(ctx, userID)
	if err != nil || len(snap.Accounts) == 0 {
		return out, err
	}
	fills, err := s.live.Fills(ctx, userID, f.Week)
	if err != nil {
		return out, err
	}
	funding, err := s.live.Funding(ctx, userID, f.Week)
	if err != nil {
		return out, err
	}
	trades, err := s.book.Trades(ctx, userID, journal.Filter{Account: journal.Real})
	if err != nil {
		return out, err
	}
	for _, a := range snap.Accounts {
		x := Account{ID: a.ID, Name: a.Label, Venue: a.Venue, SyncedAt: a.SyncedAt, Unread: unread(a, f.Now), Findings: []plan.Finding{}}
		if x.Unread != "" {
			x.Day.Note, x.Week.Note = x.Unread, x.Unread
			out.Accounts = append(out.Accounts, x)
			continue
		}
		mine := func(id string) bool { return id == a.ID }
		x.Day = s.result(ctx, a, f.Day, pick(fills, func(v live.Fill) bool { return mine(v.AccountID) && !v.At.Before(f.Day) }),
			pick(funding, func(v live.Funding) bool { return mine(v.AccountID) && !v.At.Before(f.Day) }))
		x.Week = s.result(ctx, a, f.Week, pick(fills, func(v live.Fill) bool { return mine(v.AccountID) }), pick(funding, func(v live.Funding) bool { return mine(v.AccountID) }))
		if len(f.Rules) > 0 {
			st := state(a, trades, f)
			st.Day, st.Week = x.Day.plan(), x.Week.plan()
			s.d.Plan.Facts(ctx, f, &st)
			x.Findings = plan.CheckReal(f.Rules, st)
		}
		out.Accounts = append(out.Accounts, x)
	}
	return out, ctx.Err()
}

func (r Result) plan() plan.RealPnl {
	return plan.RealPnl{Change: r.Pnl, Estimated: r.Estimated, Missing: r.Note}
}

func pick[T any](all []T, keep func(T) bool) []T {
	var out []T
	for _, x := range all {
		if keep(x) {
			out = append(out, x)
		}
	}
	return out
}

// unread is why what a holds now can't be told, "" when it can.
func unread(a live.Account, now time.Time) string {
	switch {
	case a.Venue == live.VenueImport:
		return "This account comes from a file, so what you hold and did since isn't known here."
	case a.Venue == live.VenueManual:
		return ""
	case a.Problem == "no_account":
		return "The exchange no longer finds this account."
	case a.SyncedAt == nil:
		return "This account hasn't been read yet."
	case len(a.Positions) > 0 && now.Sub(*a.SyncedAt) > staleHolding, now.Sub(*a.SyncedAt) > staleIdle:
		return "This account couldn't be read lately, so what you hold now isn't known."
	}
	return ""
}

// contract is what p nets with.
func contract(p live.Position) string {
	if p.ID != "" {
		return p.ID
	}
	return p.VenueSymbol
}

// state is a as the rules see it.
func state(a live.Account, trades []journal.Trade, f plan.Frame) plan.RealState {
	st := plan.RealState{At: f.Now, Zone: f.Zone, Equity: a.Equity}
	for i := range trades {
		t := &trades[i]
		if !t.Holds(a.ID, "") {
			continue
		}
		x := plan.RealTrade{Symbol: t.Symbol, Entries: t.Entries(), Open: t.Status == "open", ClosedAt: t.ClosedAt}
		if t.Status == "closed" {
			x.Pnl = &t.Pnl
		}
		st.Trades = append(st.Trades, x)
	}
	for _, p := range a.Positions {
		x := plan.RealPosition{Position: plan.Position{Symbol: p.Symbol, Qty: p.Qty, Entry: p.Entry, Liquidation: p.LiquidationPrice}, Stops: p.Stops}
		if p.Side == live.Short {
			x.Qty = -p.Qty
		}
		if p.Mark != nil {
			x.Mark = *p.Mark
		}
		if p.Leverage != nil {
			x.Leverage = int(math.Ceil(*p.Leverage - 1e-9))
		}
		if p.Stop != nil {
			x.Stop, x.StopCovers = &p.Stop.Price, p.Stop.CoversPct
		}
		if p.Target != nil {
			x.Target = &p.Target.Price
		}
		for i := range trades {
			t := &trades[i]
			if e := t.Entries(); t.Status == "open" && t.Side == p.Side && len(e) > 0 && t.Holds(a.ID, contract(p)) && !a.History.Limited {
				x.LastIn = &e[len(e)-1]
			}
		}
		if x.LastIn == nil && p.OpenedAt != nil && p.ID != "" { // entered by hand: opened once
			x.LastIn = p.OpenedAt
		}
		st.Positions = append(st.Positions, x)
	}
	return st
}

// result is what a came to since start, from its fills and funding since then. Nothing records what a real account was
// worth at midnight, so it is worked back: what is held now, with every fill since taken back, was held then.
func (s *Service) result(ctx context.Context, a live.Account, start time.Time, fills []live.Fill, funding []live.Funding) Result {
	if !a.History.Complete {
		if a.History.Limited {
			return Result{Note: "It has more trades than Foretrade keeps."}
		}
		return Result{Note: "Its history is still being read."}
	}
	d := plan.RealDay{Held: map[string]float64{}, Mark: map[string]float64{}, Then: map[string]float64{}}
	symbols, names := map[string]string{}, map[string]string{}
	for _, p := range a.Positions {
		q := p.Qty
		if p.Side == live.Short {
			q = -q
		}
		k := p.VenueSymbol // both sides of a hedged account together: they have one price
		d.Held[k] += q
		symbols[k], names[k] = p.Symbol, p.Symbol
		if p.Mark != nil {
			d.Mark[k] = *p.Mark
		}
	}
	other, traded := false, map[string]float64{}
	for _, f := range fills {
		traded[f.VenueSymbol] = f.Price
		q := f.Qty
		if f.Side == "sell" {
			q = -q
		}
		d.Fills = append(d.Fills, plan.RealFill{Contract: f.VenueSymbol, Qty: q, Price: f.Price})
		symbols[f.VenueSymbol], names[f.VenueSymbol] = f.Symbol, f.Symbol
		if live.Dollar(f.FeeAsset) {
			d.Costs += f.Fee
		} else {
			other = other || f.Fee != 0
		}
	}
	for _, f := range funding {
		d.Costs -= f.Amount
	}
	out := Result{Note: ""}
	for k := range d.Before() {
		out.Estimated = true
		near, off := d.Mark[k], apart
		if near == 0 {
			near, off = traded[k], otherUnit
		}
		at, err := s.priceAt(ctx, symbols[k], start, near, off)
		if err != nil {
			return Result{Note: fmt.Sprintf("The price of %s when it began isn't known here.", names[k])}
		}
		d.Then[k] = at
	}
	usd, missing := d.Result()
	if missing != "" {
		return Result{Note: fmt.Sprintf("There is no price for %s here.", names[missing])}
	}
	out.Pnl = &usd
	switch {
	case other:
		out.Estimated, out.Note = true, "Fees paid in another coin aren't in it."
	case a.Venue == live.VenueManual && (len(a.Positions) > 0 || len(fills) > 0):
		out.Estimated, out.Note = true, "It stands on what you entered, without funding."
	}
	return out
}

var errNoPrice = errors.New("no price")

// priceAt is symbol's price at a past time: the close of the 15-minute candle that ended last. Candles whose last price
// is more than off away from near, a share of it, are of something else.
func (s *Service) priceAt(ctx context.Context, symbol string, at time.Time, near, off float64) (float64, error) {
	const bar = 15 * time.Minute
	info, ok := market.Lookup(symbol)
	if !ok {
		return 0, errNoPrice
	}
	bars, err := s.d.Market.Candles(ctx, info.Symbol, "15m", min(int(time.Since(at)/bar)+3, 1000))
	if err != nil {
		return 0, err
	}
	if n := len(bars); n == 0 || !(math.Abs(bars[n-1].C/near-1) <= off) {
		return 0, errNoPrice
	}
	i, _ := slices.BinarySearchFunc(bars, at.Unix(), func(b market.Candle, at int64) int { return int(b.T + int64(bar/time.Second) - at - 1) })
	if i == 0 { // none had ended by then: the first may begin right there
		if bars[0].T != at.Unix() {
			return 0, errNoPrice
		}
		return bars[0].O, nil
	}
	return bars[i-1].C, nil
}
