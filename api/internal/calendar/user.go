package calendar

import (
	"context"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/vincenttanjaya/Foretrade/api/internal/app"
	"github.com/vincenttanjaya/Foretrade/api/internal/httpx"
	"github.com/vincenttanjaya/Foretrade/api/internal/live"
	"github.com/vincenttanjaya/Foretrade/api/internal/market"
	"github.com/vincenttanjaya/Foretrade/api/internal/paper"
)

// Query is what a user asks to see.
type Query struct {
	From, To string   // dates, YYYY-MM-DD, both included
	Symbols  []string // earnings of these only; nil: see Mine
	Mine     bool     // earnings of what the user holds or watches only
}

// Calendar is what the page shows.
type Calendar struct {
	From   string  `json:"from"`
	To     string  `json:"to"`
	Events []Event `json:"events"`
	// Holding and Watching are the user's symbols (Watching leaves out what is held).
	Holding  []string `json:"holding"`
	Watching []string `json:"watching"`
	// Reports is the next report of each symbol asked for (of each held or watched
	// one without Query.Symbols), those nobody knows a date for included.
	Reports   []Report `json:"reports"`
	Missing   []Gap    `json:"missing"` // schedules that end before To: their later dates are not in Events
	Reminders bool     `json:"reminders"`
}

// Gap is a schedule Foretrade doesn't know through the whole range.
type Gap struct {
	Title  string `json:"title"`
	Who    string `json:"who"`
	Source string `json:"source"` // "" where there is no one page
	Last   string `json:"last"`   // the last date known
}

// For is userID's calendar.
func (s *Service) For(ctx context.Context, userID string, q Query) (Calendar, error) {
	out := Calendar{From: q.From, To: q.To, Missing: missing(q.To), Reports: []Report{}}
	k, err := s.known(ctx)
	if err != nil {
		return out, err
	}
	own, err := s.own(ctx, userID)
	if err != nil {
		return out, err
	}
	if out.Holding, err = s.symbols(ctx, heldSQL, userID); err != nil {
		return out, err
	}
	if out.Watching, err = s.symbols(ctx, watchedSQL, userID); err != nil {
		return out, err
	}
	out.Watching = slices.DeleteFunc(out.Watching, func(x string) bool { return slices.Contains(out.Holding, x) })
	if err := s.d.DB.QueryRow(ctx, "select exists (select from calendar_reminders where user_id = $1)", userID).Scan(&out.Reminders); err != nil {
		return out, err
	}

	mine := slices.Concat(out.Holding, out.Watching)
	asked, symbols := mine, q.Symbols
	if q.Symbols != nil {
		asked = q.Symbols
	} else if q.Mine {
		symbols = append([]string{}, mine...)
	}
	now, seen := s.now(), map[string]bool{}
	for _, sym := range asked {
		info, ok := market.Lookup(sym)
		if !ok || seen[info.Symbol] {
			continue
		}
		seen[info.Symbol] = true
		var o *dated
		if d, ok := own[info.Symbol]; ok {
			o = &d
		}
		if r := k.next(info, o, now); r.State != None {
			out.Reports = append(out.Reports, r)
		}
	}
	out.Events = s.events(k, symbols, own, q.From, q.To)
	var held map[string]Liquidation
	mark := func(e *Event) {
		e.Mine = slices.Contains(mine, e.Symbol)
		if slices.Contains(out.Holding, e.Symbol) && held == nil {
			held = s.liquidations(ctx, userID)
		}
		if l, ok := held[e.Symbol]; ok {
			e.Liquidation = &l
		} else {
			e.Liquidation = atMost(e.Symbol)
		}
	}
	for i := range out.Events {
		if out.Events[i].Kind == Earnings {
			mark(&out.Events[i])
		}
	}
	for _, r := range out.Reports {
		if r.Event != nil {
			r.Event.Venues = []Venue{}
			mark(r.Event)
		}
	}
	return out, nil
}

// missing are the schedules with no dates left somewhere before to.
func missing(to string) []Gap {
	out := []Gap{}
	// A month without a meeting is normal, so a schedule counts as ended a while
	// after its last date: FOMC, ECB, BOJ and BOK meetings are up to eight weeks apart.
	for _, h := range endingBy(addDays(to, -30)) {
		out = append(out, Gap{h.Title, h.Who, h.Source, h.Last})
	}
	for venue, last := range market.LastVerified() {
		if last < to {
			out = append(out, Gap{Title: market.Cities[venue] + " exchange holidays", Who: "the exchange", Last: last})
		}
	}
	slices.SortFunc(out, func(a, b Gap) int { return strings.Compare(a.Last+a.Title, b.Last+b.Title) })
	return out
}

// symbols are userID's rows of heldSQL or watchedSQL that Foretrade knows, in its own spelling.
func (s *Service) symbols(ctx context.Context, sql, userID string) ([]string, error) {
	rows, err := s.d.DB.Query(ctx, "select distinct symbol from ("+sql+") x where user_id = $1 and symbol is not null order by symbol", userID)
	if err != nil {
		return nil, err
	}
	all, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return nil, err
	}
	out := []string{}
	for _, sym := range all {
		if info, ok := market.Lookup(sym); ok && !slices.Contains(out, info.Symbol) {
			out = append(out, info.Symbol)
		}
	}
	return out, nil
}

func (s *Service) own(ctx context.Context, userID string) (map[string]dated, error) {
	rows, err := s.d.DB.Query(ctx, "select symbol, to_char(day, 'YYYY-MM-DD'), session from earnings_own where user_id = $1", userID)
	if err != nil {
		return nil, err
	}
	out := map[string]dated{}
	var sym string
	var d dated
	_, err = pgx.ForEachRow(rows, []any{&sym, &d.Day, &d.Session}, func() error { out[sym] = d; return nil })
	return out, err
}

// liquidations is how far the price can go against each of userID's leveraged
// positions, the closest of a symbol's. A position without a known one is left out.
func (s *Service) liquidations(ctx context.Context, userID string) map[string]Liquidation {
	out := map[string]Liquidation{}
	add := func(symbol, held, side string, leverage, move float64) {
		info, ok := market.Lookup(symbol)
		away := live.Against(move, side)
		if was, have := out[info.Symbol]; ok && away != nil && (!have || *away < was.Pct) {
			out[info.Symbol] = Liquidation{held, side, leverage, round2(*away)}
		}
	}
	// An error leaves the comparison out, not the event.
	if snap, err := s.live.Snapshot(ctx, userID); err == nil {
		for _, a := range snap.Accounts {
			for _, p := range a.Positions {
				if p.LiquidationMovePct != nil {
					leverage := 0.0
					if p.Leverage != nil {
						leverage = *p.Leverage
					}
					add(p.Symbol, "real", p.Side, leverage, *p.LiquidationMovePct)
				}
			}
		}
	}
	if p, err := s.d.Paper.Portfolio(ctx, userID); err == nil && p.Perp.Waiting() == "" { // else its distances are unknown
		for _, x := range p.Positions {
			if x.Perp != nil && x.Perp.LiquidationPrice != nil && x.MarkPrice > 0 {
				side := live.Long
				if x.Qty < 0 {
					side = live.Short
				}
				add(x.Symbol, "paper", side, float64(x.Perp.Leverage), (*x.Perp.LiquidationPrice/x.MarkPrice-1)*100)
			}
		}
	}
	return out
}

// atMost is a new long's distance at the most leverage PopDEX gives on symbol
// (what it gives large US stocks when it doesn't list it), with nothing beside
// its own margin behind it.
func atMost(symbol string) *Liquidation {
	m, _ := paper.PopdexMargin(symbol)
	const size = 10_000.0 // dollars: inside every contract's first tier
	p := m.LiquidationPrice(size/float64(m.MaxLeverage), size, 1)
	if p == nil {
		return nil
	}
	return &Liquidation{Side: "long", Leverage: float64(m.MaxLeverage), Pct: round2((1 - *p) * 100)}
}

// Register mounts /api/calendar behind the session check.
func (s *Service) Register(mux *http.ServeMux) {
	auth := func(f http.HandlerFunc) http.Handler { return s.d.Auth.Require(f) }
	mux.Handle("GET /api/calendar", auth(s.handleGet))
	mux.Handle("PUT /api/calendar/reminders", auth(s.handleReminders))
	mux.Handle("PUT /api/calendar/earnings/{symbol}", auth(s.handleSetOwn))
	mux.Handle("DELETE /api/calendar/earnings/{symbol}", auth(s.handleDeleteOwn))
}

const (
	mostDays    = 100
	mostSymbols = 60
	usualDays   = 14
)

func parseQuery(q url.Values, now time.Time) (Query, error) {
	bad := func(msg string) (Query, error) { return Query{}, &app.BadRequest{Msg: msg} }
	from := now.UTC().Truncate(24 * time.Hour)
	if v := q.Get("from"); v != "" {
		var err error
		if from, err = time.Parse(time.DateOnly, v); err != nil {
			return bad("from must be a date like 2027-01-31.")
		}
	}
	to := from.AddDate(0, 0, usualDays)
	if v := q.Get("to"); v != "" {
		var err error
		if to, err = time.Parse(time.DateOnly, v); err != nil {
			return bad("to must be a date like 2027-01-31.")
		}
	}
	if to.Before(from) || to.Sub(from) > mostDays*24*time.Hour {
		return bad("to must be the same day as from or up to 100 days later.")
	}
	out := Query{From: from.Format(time.DateOnly), To: to.Format(time.DateOnly)}
	switch q.Get("mine") {
	case "", "0", "false":
	case "1", "true":
		out.Mine = true
	default:
		return bad("mine must be true or false.")
	}
	if q.Has("symbols") {
		out.Symbols = []string{}
		for _, x := range strings.Split(q.Get("symbols"), ",") {
			if x = strings.TrimSpace(x); x != "" {
				out.Symbols = append(out.Symbols, x)
			}
		}
		if len(out.Symbols) > mostSymbols {
			return bad("symbols can name at most 60 at once.")
		}
	}
	return out, nil
}

func (s *Service) handleGet(w http.ResponseWriter, r *http.Request) {
	q, err := parseQuery(r.URL.Query(), s.now())
	if err != nil {
		app.WriteError(w, err)
		return
	}
	c, err := s.For(r.Context(), httpx.UserID(r.Context()), q)
	if err != nil {
		app.WriteError(w, err)
		return
	}
	httpx.JSON(w, http.StatusOK, c)
}

func (s *Service) handleReminders(w http.ResponseWriter, r *http.Request) {
	var in struct {
		On *bool `json:"on"`
	}
	if err := httpx.Decode(w, r, &in); err != nil {
		app.WriteError(w, &app.BadRequest{Msg: err.Error()})
		return
	}
	if in.On == nil {
		app.WriteError(w, &app.BadRequest{Msg: "on must be true or false."})
		return
	}
	sql := "delete from calendar_reminders where user_id = $1"
	if *in.On {
		sql = "insert into calendar_reminders (user_id) values ($1) on conflict do nothing"
	}
	if _, err := s.d.DB.Exec(r.Context(), sql, httpx.UserID(r.Context())); err != nil {
		app.WriteError(w, err)
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]bool{"on": *in.On})
}

func (s *Service) handleSetOwn(w http.ResponseWriter, r *http.Request) {
	info, ok := companies()[canonical(r.PathValue("symbol"))]
	if !ok {
		app.WriteError(w, app.ErrNotFound)
		return
	}
	var in struct {
		Day     string `json:"day"`
		Session string `json:"session"`
	}
	if err := httpx.Decode(w, r, &in); err != nil {
		app.WriteError(w, &app.BadRequest{Msg: err.Error()})
		return
	}
	now := s.now()
	today := now.In(venueOf(info).loc).Format(time.DateOnly)
	if _, err := time.Parse(time.DateOnly, in.Day); err != nil || in.Day < today || in.Day > addDays(today, 370) {
		app.WriteError(w, &app.BadRequest{Msg: "Pick a day from today to a year ahead."})
		return
	}
	if in.Session != "" && in.Session != Before && in.Session != After {
		app.WriteError(w, &app.BadRequest{Msg: "session must be before, after or empty."})
		return
	}
	if _, err := s.d.DB.Exec(r.Context(), `insert into earnings_own (user_id, symbol, day, session) values ($1, $2, $3, $4)
		on conflict (user_id, symbol) do update set day = excluded.day, session = excluded.session, updated_at = now()`,
		httpx.UserID(r.Context()), info.Symbol, in.Day, in.Session); err != nil {
		app.WriteError(w, err)
		return
	}
	s.writeReport(w, r, info)
}

func (s *Service) handleDeleteOwn(w http.ResponseWriter, r *http.Request) {
	info, ok := companies()[canonical(r.PathValue("symbol"))]
	if !ok {
		app.WriteError(w, app.ErrNotFound)
		return
	}
	if _, err := s.d.DB.Exec(r.Context(), "delete from earnings_own where user_id = $1 and symbol = $2", httpx.UserID(r.Context()), info.Symbol); err != nil {
		app.WriteError(w, err)
		return
	}
	s.writeReport(w, r, info)
}

// writeReport answers with what is now known of info's next report.
func (s *Service) writeReport(w http.ResponseWriter, r *http.Request, info market.AssetInfo) {
	today := s.now().UTC().Format(time.DateOnly)
	c, err := s.For(r.Context(), httpx.UserID(r.Context()), Query{From: today, To: today, Symbols: []string{info.Symbol}})
	if err != nil {
		app.WriteError(w, err)
		return
	}
	httpx.JSON(w, http.StatusOK, c.Reports[0])
}
