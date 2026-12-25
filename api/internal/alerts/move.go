package alerts

import (
	"context"
	"errors"
	"net/http"

	"github.com/jackc/pgx/v5"

	"github.com/vincenttanjaya/Foretrade/api/internal/app"
	"github.com/vincenttanjaya/Foretrade/api/internal/httpx"
)

// Move changes the level of the user's active price alert, in the alert's own
// currency, and checks it as Create does. It is one write: cancelling an order
// and placing another could fill both, or neither. An alert moved to the other
// side of the price waits for it from there; an order keeps its meaning, so a
// limit buy moved above the price is refused. Its stop, target and exits stay
// where they are, so a level that would pass one of them is refused too.
func Move(ctx context.Context, d *app.Deps, userID, id string, price float64) (Alert, error) {
	if !canonical(id) {
		return Alert{}, app.ErrNotFound
	}
	a, err := scan(d.DB.QueryRow(ctx, "select "+columns+" from alerts where id = $1 and user_id = $2", id, userID))
	switch {
	case err != nil:
		return Alert{}, err // no rows: unknown or another user's → 404
	case a.Status != "active":
		return Alert{}, &app.Conflict{Msg: "This alert is no longer active."}
	case a.Trigger != "price" || a.Op == nil || a.Price == nil:
		return Alert{}, bad("Only a price alert has a level to move.")
	}
	in := Input{Symbol: a.Symbol, Op: *a.Op, Price: price, Action: a.Action, Notional: a.Notional, StopLoss: a.StopLoss, TakeProfit: a.TakeProfit,
		Note: a.Note, Source: a.Source, Leverage: a.Leverage}
	if a.Currency != nil {
		in.Currency = *a.Currency
	}
	in, mark, err := Validate(ctx, d.Market, in)
	if err != nil && mark > 0 && a.Action == "notify" { // a mark comes back with an error only when the level is already crossed
		in.Op = map[string]string{"above": "below", "below": "above"}[in.Op]
		in, _, err = Validate(ctx, d.Market, in)
	}
	if err == nil && a.Exits != nil {
		_, err = d.Paper.PlanEntry(ctx, userID, in.Symbol, in.Action, in.Price, in.StopLoss, a.Exits)
	}
	if err != nil {
		return Alert{}, err
	}
	// Only while it still waits at the level that was read: it may fire, or move in another tab, in the meantime.
	moved, err := scan(d.DB.QueryRow(ctx, `update alerts set op = $3, price = $4, currency = nullif($5::text, '')
		where id = $1 and user_id = $2 and status = 'active' and price = $6 and (expires_at is null or expires_at > now()) returning `+columns, id, userID, in.Op, in.Price, in.Currency, *a.Price))
	if errors.Is(err, pgx.ErrNoRows) {
		return Alert{}, &app.Conflict{Msg: "This alert fired, expired or changed in the meantime."}
	}
	return moved, err
}

func (h *handler) move(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Price float64 `json:"price"`
	}
	if err := httpx.Decode(w, r, &in); err != nil {
		app.WriteError(w, bad("%s", err.Error()))
		return
	}
	a, err := Move(r.Context(), h.d, httpx.UserID(r.Context()), r.PathValue("id"), in.Price)
	if err != nil {
		app.WriteError(w, err)
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"alert": a})
}
