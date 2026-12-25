// Package chartnotes keeps what a user draws on a symbol's chart (contract
// "Chart drawings"): lines, zones, Fibonacci levels and notes. Each one is
// stored on its own under the id its browser gave it, so two open tabs never
// overwrite each other's work and an undo puts the same drawing back.
//
// A note is the user's own text: length-capped and shown as text only.
package chartnotes

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"uuid"

	"github.com/vincenttanjaya/Foretrade/api/internal/app"
	"github.com/vincenttanjaya/Foretrade/api/internal/httpx"
	"github.com/vincenttanjaya/Foretrade/api/internal/market"
)

const (
	perSymbol = 100
	perUser   = 1000
	maxText   = 200
	maxTime   = 4_102_444_800 // 2100-01-01: a point may lie in the future
)

// Point anchors a drawing to the chart: a bar's open time (unix seconds) and
// a price in the drawing's currency.
type Point struct {
	T     int64   `json:"t"`
	Price float64 `json:"price"`
}

// Drawing is one thing drawn on a symbol's chart.
type Drawing struct {
	ID        string    `json:"id"`
	Symbol    string    `json:"symbol"`
	Kind      string    `json:"kind"` // hline | trend | zone | fib | text
	Points    []Point   `json:"points"`
	Currency  string    `json:"currency"`
	Color     string    `json:"color"` // gold | blue | green | red | gray
	Text      string    `json:"text"`  // a note's words
	CreatedAt time.Time `json:"createdAt"`
	UpdatedAt time.Time `json:"updatedAt"`
}

// Service reads and writes drawings; every call is one user's own.
type Service struct{ db *pgxpool.Pool }

func New(db *pgxpool.Pool) *Service { return &Service{db} }

const columns = "id::text, symbol, kind, points, currency, color, body, created_at, updated_at"

func scan(row pgx.CollectableRow) (d Drawing, err error) {
	return d, row.Scan(&d.ID, &d.Symbol, &d.Kind, &d.Points, &d.Currency, &d.Color, &d.Text, &d.CreatedAt, &d.UpdatedAt)
}

// List is the user's drawings on symbol, oldest first.
func (s *Service) List(ctx context.Context, userID, symbol string) ([]Drawing, error) {
	info, ok := market.Lookup(symbol)
	if !ok {
		return nil, bad("unknown symbol %q", symbol)
	}
	rows, _ := s.db.Query(ctx, "select "+columns+" from chart_drawings where user_id = $1 and symbol = $2 order by created_at, id", userID, info.Symbol)
	return pgx.AppendRows([]Drawing{}, rows, scan)
}

// Save stores d under its id, or changes the drawing that has it. The user's
// row is locked first, so two saves at once cannot pass the caps together.
func (s *Service) Save(ctx context.Context, userID string, d Drawing) (Drawing, error) {
	d, err := valid(d)
	if err != nil {
		return Drawing{}, err
	}
	var saved Drawing
	err = pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		if err := tx.QueryRow(ctx, "select from users where id = $1 for no key update", userID).Scan(); err != nil {
			return err
		}
		rows, _ := tx.Query(ctx, "update chart_drawings set points = $4, currency = $5, color = $6, body = $7, updated_at = now() where user_id = $1 and id = $2 and symbol = $3 and kind = $8 returning "+columns,
			userID, d.ID, d.Symbol, d.Points, d.Currency, d.Color, d.Text, d.Kind)
		if saved, err = pgx.CollectExactlyOneRow(rows, scan); !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		var here, all int
		var taken bool
		if err := tx.QueryRow(ctx, "select count(*) filter (where symbol = $2), count(*), coalesce(bool_or(id = $3), false) from chart_drawings where user_id = $1",
			userID, d.Symbol, d.ID).Scan(&here, &all, &taken); err != nil {
			return err
		}
		switch {
		case taken:
			return &app.Conflict{Msg: "This id is another drawing's."}
		case here >= perSymbol:
			return &app.Conflict{Msg: fmt.Sprintf("This chart has %d drawings, the most it keeps. Delete one first.", perSymbol)}
		case all >= perUser:
			return &app.Conflict{Msg: fmt.Sprintf("You have %d drawings, the most an account keeps. Delete some first.", perUser)}
		}
		rows, _ = tx.Query(ctx, "insert into chart_drawings (user_id, id, symbol, kind, points, currency, color, body) values ($1, $2, $3, $4, $5, $6, $7, $8) returning "+columns,
			userID, d.ID, d.Symbol, d.Kind, d.Points, d.Currency, d.Color, d.Text)
		saved, err = pgx.CollectExactlyOneRow(rows, scan)
		return err
	})
	return saved, err
}

// Delete removes one drawing; one the user does not have is app.ErrNotFound.
func (s *Service) Delete(ctx context.Context, userID, id string) error {
	if !canonical(id) {
		return app.ErrNotFound
	}
	tag, err := s.db.Exec(ctx, "delete from chart_drawings where user_id = $1 and id = $2", userID, id)
	if err == nil && tag.RowsAffected() == 0 {
		return app.ErrNotFound
	}
	return err
}

// points is how many anchors each kind has.
var points = map[string]int{"hline": 1, "text": 1, "trend": 2, "zone": 2, "fib": 2}
var colors = map[string]bool{"gold": true, "blue": true, "green": true, "red": true, "gray": true}
var currency = regexp.MustCompile(`^[A-Z]{3}$`)

// valid is d with its symbol and text normalized, or why it is refused.
func valid(d Drawing) (Drawing, error) {
	info, ok := market.Lookup(d.Symbol)
	d.Text = strings.TrimSpace(d.Text)
	switch n := points[d.Kind]; {
	case !canonical(d.ID):
		return d, bad("id must be a UUID.")
	case !ok:
		return d, bad("unknown symbol %q", d.Symbol)
	case n == 0:
		return d, bad("kind must be hline, trend, zone, fib or text.")
	case len(d.Points) != n:
		return d, bad("A %s takes %d points.", d.Kind, n)
	case !currency.MatchString(d.Currency):
		return d, bad("currency must be a three-letter code.")
	case !colors[d.Color]:
		return d, bad("color must be gold, blue, green, red or gray.")
	case utf8.RuneCountInString(d.Text) > maxText:
		return d, bad("text must be at most %d characters.", maxText)
	case d.Kind == "text" && d.Text == "":
		return d, bad("Write the note first.")
	}
	for _, p := range d.Points {
		if p.T <= 0 || p.T > maxTime || !(p.Price > 0 && p.Price < 1e12) {
			return d, bad("Each point needs a time and a price above zero.")
		}
	}
	d.Symbol = info.Symbol
	return d, nil
}

func bad(format string, args ...any) error { return &app.BadRequest{Msg: fmt.Sprintf(format, args...)} }

// canonical is a UUID in the 8-4-4-4-12 form only.
func canonical(s string) bool {
	_, err := uuid.Parse(s)
	return err == nil && len(s) == 36
}

func Register(mux *http.ServeMux, d *app.Deps) {
	s := New(d.DB)
	auth := func(f http.HandlerFunc) http.Handler { return d.Auth.Require(f) }
	mux.Handle("GET /api/chart/drawings", auth(s.handleList))
	mux.Handle("PUT /api/chart/drawings/{id}", auth(s.handleSave))
	mux.Handle("DELETE /api/chart/drawings/{id}", auth(s.handleDelete))
}

func (s *Service) handleList(w http.ResponseWriter, r *http.Request) {
	list, err := s.List(r.Context(), httpx.UserID(r.Context()), r.URL.Query().Get("symbol"))
	if err != nil {
		app.WriteError(w, err)
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"drawings": list})
}

func (s *Service) handleSave(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Symbol   string  `json:"symbol"`
		Kind     string  `json:"kind"`
		Points   []Point `json:"points"`
		Currency string  `json:"currency"`
		Color    string  `json:"color"`
		Text     string  `json:"text"`
	}
	if err := httpx.Decode(w, r, &in); err != nil {
		app.WriteError(w, bad("%s", err.Error()))
		return
	}
	d, err := s.Save(r.Context(), httpx.UserID(r.Context()),
		Drawing{ID: r.PathValue("id"), Symbol: in.Symbol, Kind: in.Kind, Points: in.Points, Currency: in.Currency, Color: in.Color, Text: in.Text})
	if err != nil {
		app.WriteError(w, err)
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"drawing": d})
}

func (s *Service) handleDelete(w http.ResponseWriter, r *http.Request) {
	if err := s.Delete(r.Context(), httpx.UserID(r.Context()), r.PathValue("id")); err != nil {
		app.WriteError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
