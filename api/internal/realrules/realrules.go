// Package realrules holds the user's own rules (package plan) against their
// real accounts (package live): which ones what they hold breaks, and what
// today and this week came to there. It says and stops nothing:
// an order on an exchange never passes through Foretrade. What an account
// doesn't show is said to be unknown, never fine.
package realrules

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"net/http"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"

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
	h, err := s.history(ctx, userID, f)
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
		x.Day, x.Week = s.results(ctx, a, f, h)
		if len(f.Rules) > 0 {
			st := state(a, trades, f)
			st.Day, st.Week = x.Day.plan(), x.Week.plan()
			if err := s.reach(ctx, userID, a, f, h, &st); err != nil {
				return out, err
			}
			s.d.Plan.Facts(ctx, f, &st)
			x.Findings = plan.CheckReal(f.Rules, st)
		}
		out.Accounts = append(out.Accounts, x)
	}
	return out, ctx.Err()
}

// history is what the user's real accounts did since the week began, and what they came to before it.
type history struct {
	fills   []live.Fill
	funding []live.Funding
	before  map[string]map[string]float64 // signed size by account and contract
}

func (s *Service) history(ctx context.Context, userID string, f plan.Frame) (h history, err error) {
	if h.fills, err = s.live.Fills(ctx, userID, f.Week); err != nil {
		return h, err
	}
	if h.funding, err = s.live.Funding(ctx, userID, f.Week); err != nil {
		return h, err
	}
	h.before, err = s.live.Net(ctx, userID, f.Week)
	return h, err
}

// results are what a came to since the day and the week of f began.
func (s *Service) results(ctx context.Context, a live.Account, f plan.Frame, h history) (day, week Result) {
	since := func(at time.Time) Result {
		return s.result(ctx, a, at, pick(h.fills, func(v live.Fill) bool { return v.AccountID == a.ID && !v.At.Before(at) }),
			pick(h.funding, func(v live.Funding) bool { return v.AccountID == a.ID && !v.At.Before(at) }))
	}
	return since(f.Day), since(f.Week)
}

// reach has a's loss limits stay reached (plan.Reach). Only an account that is read from an exchange: what was entered by
// hand can be a slip of the finger, corrected a minute later.
func (s *Service) reach(ctx context.Context, userID string, a live.Account, f plan.Frame, h history, st *plan.RealState) error {
	if a.Venue == live.VenueManual || a.Venue == live.VenueImport {
		return nil
	}
	return s.d.Plan.Reach(ctx, userID, a.ID, f, st, func() bool { return h.explains(a) })
}

// explains is whether the executions known add up to what a holds. When a position was read a moment before the fill
// that made it, its result is off, and a limit must not count as reached for that.
// ponytail: a position older than the history read never adds up, so its account shows the result now and no more.
func (h history) explains(a live.Account) bool {
	net, size := map[string]float64{}, map[string]float64{}
	add := func(contract string, q float64) {
		net[contract] += q
		size[contract] += math.Abs(q)
	}
	for k, q := range h.before[a.ID] {
		add(k, q)
	}
	for _, v := range h.fills {
		if v.AccountID == a.ID {
			add(v.VenueSymbol, signed(v.Qty, v.Side == "sell"))
		}
	}
	for _, p := range a.Positions {
		add(p.VenueSymbol, -signed(p.Qty, p.Side == live.Short))
	}
	for k, q := range net {
		if math.Abs(q) > 1e-6*size[k] {
			return false
		}
	}
	return true
}

func signed(qty float64, short bool) float64 {
	if short {
		return -qty
	}
	return qty
}

// watchEvery is how often the loss limits are looked at: an account that holds something is read as often.
const watchEvery = time.Minute

// Run watches the loss limits of every followed account until ctx ends, so that one reached while nobody is looking counts
// too. ponytail: a loss that comes and goes between two reads isn't seen.
func (s *Service) Run(ctx context.Context) {
	t := time.NewTicker(watchEvery)
	defer t.Stop()
	for {
		if err := s.watch(ctx); err != nil && ctx.Err() == nil {
			slog.Warn("real accounts: watching loss limits", "err", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// watch looks once at every account that was read lately, of the users with a loss limit.
func (s *Service) watch(ctx context.Context) error {
	if s.d.Plan == nil {
		return nil
	}
	rows, err := s.d.DB.Query(ctx, `select user_id::text from (
			select distinct on (user_id, key) user_id, mode from plan_rules
			where key in ('dayLoss', 'weekLoss') and effective_at <= now() order by user_id, key, effective_at desc, id desc) r
		where mode <> 'off' and exists (select from live_accounts a where a.user_id = r.user_id and a.venue not in ('manual', 'import')
			and a.synced_at > now() - make_interval(secs => $1)) group by 1`, staleIdle.Seconds())
	if err != nil {
		return err
	}
	users, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return err
	}
	var errs []error
	for _, u := range users {
		if ctx.Err() != nil {
			break
		}
		errs = append(errs, s.look(ctx, u))
	}
	return errors.Join(errs...)
}

// look holds userID's accounts against their loss limits alone.
func (s *Service) look(ctx context.Context, userID string) error {
	f, err := s.d.Plan.Frame(ctx, userID)
	if err != nil {
		return err
	}
	snap, err := s.live.Snapshot(ctx, userID)
	if err != nil {
		return err
	}
	h, err := s.history(ctx, userID, f)
	if err != nil {
		return err
	}
	for _, a := range snap.Accounts {
		if unread(a, f.Now) != "" {
			continue
		}
		day, week := s.results(ctx, a, f, h)
		if err := s.reach(ctx, userID, a, f, h, &plan.RealState{Equity: a.Equity, Day: day.plan(), Week: week.plan()}); err != nil {
			return err
		}
	}
	return nil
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
