package guardian

import (
	"context"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/vincenttanjaya/Foretrade/api/internal/app"
	"github.com/vincenttanjaya/Foretrade/api/internal/httpx"
)

// Status of a watched position, the worst of what is true of it.
const (
	Danger   = "danger"   // close to its liquidation
	Careful  = "careful"  // something to decide
	Unseen   = "unseen"   // the watch can't tell how close it is: never the same as fine
	Watching = "watching" // nothing to say
)

// Position is an open position as the watch last saw it.
type Position struct {
	ID           string     `json:"id"`
	Account      string     `json:"account"`   // real | paper
	AccountID    string     `json:"accountId"` // a real account's
	EntryID      string     `json:"entryId"`   // of a position entered by hand, else ""
	Symbol       string     `json:"symbol"`
	Contract     string     `json:"contract"`
	MarginMode   string     `json:"marginMode"` // cross | isolated | ""
	Side         string     `json:"side"`
	Leverage     float64    `json:"leverage"` // 0 when unknown
	Status       string     `json:"status"`
	AwayPct      *float64   `json:"awayPct"` // how far the price can go against it; null when unknown, or when nothing liquidates it
	NormalDayPct *float64   `json:"normalDayPct"`
	Notes        []Note     `json:"notes"` // what is true now, the worst first
	SnoozedUntil *time.Time `json:"snoozedUntil"`
	CheckedAt    time.Time  `json:"checkedAt"`

	known bool
}

// Note is one thing that is true of a position now, whether or not it was sent.
type Note struct {
	Check string `json:"check"`
	Text  string `json:"text"`
	About string `json:"about"`
}

// Name is "NVDA long 20×".
func (p Position) Name() string {
	return Seen{Symbol: p.Symbol, Side: p.Side, Leverage: p.Leverage}.name()
}

// Known reports whether Foretrade has a page for its symbol.
func (p Position) Known() bool { return p.known }

// Watched is every open position of userID with what is true of it now.
func (s *Service) Watched(ctx context.Context, userID string) ([]Position, error) {
	set, err := s.Settings(ctx, userID)
	if err != nil {
		return nil, err
	}
	stored, err := s.d.DB.Query(ctx, "select "+rowColumns+" from guardian_positions where user_id = $1 order by key", userID)
	if err != nil {
		return nil, err
	}
	rows, err := pgx.CollectRows(stored, scanRow)
	if err != nil {
		return nil, err
	}
	out := []Position{}
	for _, r := range rows {
		out = append(out, view(set, r, s.now()))
	}
	return out, nil
}

func view(set Settings, r row, now time.Time) Position {
	x := r.Seen
	p := Position{ID: r.ID, Account: x.Account, AccountID: x.AccountID, EntryID: x.EntryID, Symbol: x.Symbol, Contract: x.Contract, MarginMode: x.MarginMode, Side: x.Side, Leverage: x.Leverage,
		Status: Watching, AwayPct: x.Away, NormalDayPct: x.Day, Notes: []Note{}, CheckedAt: r.At, known: x.Known}
	if r.Snoozed != nil && r.Snoozed.After(now) {
		p.SnoozedUntil = r.Snoozed
	}
	if now.Sub(r.At) > unwatched {
		p.Status, p.AwayPct = Unseen, nil
		p.Notes = append(p.Notes, Note{Blind, "The watch has not looked at this position for " + about1(now.Sub(r.At)) + ".", "It looks every 30 seconds while the server runs. Until it does, no warning can reach you."})
		return p
	}
	for _, check := range x.holds(set, now) {
		title, body := words(check, []Seen{x}, now)
		p.Notes = append(p.Notes, Note{check, capital(title) + ".", strings.Join(body, " ")})
	}
	switch {
	case x.Blind != "" && x.leveraged():
		p.Status, p.AwayPct = Unseen, nil
	case x.Away != nil && set.step(*x.Away, x.Day, false) > 1:
		p.Status = Danger
	case len(p.Notes) > 0:
		p.Status = Careful
	}
	return p
}

// holds are the checks that are true of x now, the worst first. What a check
// turned off would say is left out, but for a price that can't be read.
func (x Seen) holds(set Settings, now time.Time) []string {
	var out []string
	add := func(name string, holds bool) {
		if holds {
			out = append(out, name)
		}
	}
	add(Blind, x.Blind != "" && x.leveraged())
	add(Liquidation, set.Liquidation.On && x.Blind == "" && x.Away != nil && set.step(*x.Away, x.Day, false) > 0)
	add(StopBeyond, set.StopBeyond.On && x.StopBeyond)
	add(NoStop, set.NoStop.On && x.Stops == "none" && x.leveraged())
	add(Break, set.Break.On && x.Break != nil && x.Break.near(set, now) && x.risks(*x.Break))
	add(Paid, set.Funding.On && x.paidPct() >= set.Funding.MarginPct)
	add(Dear, set.Funding.On && x.PerDay != nil && x.Margin != nil && *x.Margin > 0 && *x.PerDay / *x.Margin * 100 >= set.Funding.DayPct)
	add(Results, set.Results.On && x.Report != nil && now.Before(x.Report.End))
	return out
}

// Register mounts the watch's routes behind the session check.
func Register(mux *http.ServeMux, d *app.Deps) {
	s := New(d)
	mux.Handle("GET /api/position-watch", d.Auth.Require(http.HandlerFunc(s.handleGet)))
	mux.Handle("PUT /api/position-watch/settings", d.Auth.Require(http.HandlerFunc(s.handleSettings)))
	mux.Handle("PUT /api/position-watch/positions/{id}/snooze", d.Auth.Require(http.HandlerFunc(s.handleSnooze)))
}

func (s *Service) handleGet(w http.ResponseWriter, r *http.Request) {
	uid := httpx.UserID(r.Context())
	set, err := s.Settings(r.Context(), uid)
	var list []Position
	if err == nil {
		list, err = s.Watched(r.Context(), uid)
	}
	if err != nil {
		app.WriteError(w, err)
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"settings": set, "defaults": Defaults(), "positions": list})
}

func (s *Service) handleSettings(w http.ResponseWriter, r *http.Request) {
	var in Settings
	if err := httpx.Decode(w, r, &in); err != nil {
		app.WriteError(w, &app.BadRequest{Msg: err.Error()})
		return
	}
	if err := s.save(r.Context(), httpx.UserID(r.Context()), in); err != nil {
		app.WriteError(w, err)
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"settings": in})
}

const mostSnooze = 7 * 24 // hours

var uuid = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

// handleSnooze is PUT /api/position-watch/positions/{id}/snooze: quiet about
// one position for hours, 0 to end it. A liquidation closer than now still speaks.
func (s *Service) handleSnooze(w http.ResponseWriter, r *http.Request) {
	ctx, uid, id := r.Context(), httpx.UserID(r.Context()), r.PathValue("id")
	var in struct {
		Hours *float64 `json:"hours"`
	}
	if err := httpx.Decode(w, r, &in); err != nil {
		app.WriteError(w, &app.BadRequest{Msg: err.Error()})
		return
	}
	if in.Hours == nil || !(*in.Hours >= 0 && *in.Hours <= mostSnooze) {
		app.WriteError(w, &app.BadRequest{Msg: "hours must be from 0 to 168."})
		return
	}
	if !uuid.MatchString(id) {
		app.WriteError(w, app.ErrNotFound)
		return
	}
	set, err := s.Settings(ctx, uid)
	if err != nil {
		app.WriteError(w, err)
		return
	}
	var p Position
	err = pgx.BeginFunc(ctx, s.d.DB, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, "select pg_advisory_xact_lock("+lockKey+")", uid); err != nil { // not while a pass has the state in its hands
			return err
		}
		stored, err := tx.Query(ctx, `update guardian_positions set snoozed_until = case when $3::float8 > 0 then $4::timestamptz + make_interval(secs => $3 * 3600) end,
				state = jsonb_set(state, '{snoozed}', coalesce(state->'liquidation'->'level', '0'))
			where id = $2 and user_id = $1 returning `+rowColumns, uid, id, *in.Hours, s.now())
		if err != nil {
			return err
		}
		row, err := pgx.CollectExactlyOneRow(stored, scanRow) // none: closed meanwhile, or another user's
		p = view(set, row, s.now())
		return err
	})
	if err != nil {
		app.WriteError(w, err)
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"position": p})
}
