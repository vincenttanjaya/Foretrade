package alerts

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/vincenttanjaya/Foretrade/api/internal/app"
	"github.com/vincenttanjaya/Foretrade/api/internal/httpx"
	"github.com/vincenttanjaya/Foretrade/api/internal/paper"
)

// Entries that belong together (contract "Exits and staged entries"): a pair
// of orders of which the first to fill cancels the other, and a position built
// in steps. Each order is an ordinary price alert that buys or sells, checked,
// fired and filled like any other; the group only says who else to cancel.

// Group is an alert's place among the orders it was placed with.
type Group struct {
	ID   string `json:"id"`
	Kind string `json:"kind"` // oco | staged
	Step int    `json:"step"` // from 1; a staged entry whose first step filled at once starts at 2 here
	Size int    `json:"size"`
}

const (
	groupOCO    = "oco"
	groupStaged = "staged"
	maxExpiry   = 366 * 24 * time.Hour
)

// step is " · step 2 of 4" on a staged entry's trade.
func (g *Group) step() string {
	if g == nil || g.Kind != groupStaged {
		return ""
	}
	return fmt.Sprintf(" · step %d of %d", g.Step, g.Size)
}

// entry checks what only an order that waits for a price may carry, and
// resolves its exits at that price: it fills later without a market call.
func entry(ctx context.Context, d *app.Deps, userID string, in *Input) error {
	order := in.Trigger == "price" && (in.Action == "buy" || in.Action == "sell")
	if in.Sure != nil && !order {
		return bad("Only a buy or sell at a price takes sure.")
	}
	if err := paper.CheckSure(in.Sure); err != nil {
		return err
	}
	if in.Exits == nil && in.ExpiresAt == nil {
		return nil
	}
	if !order {
		return bad("Only a buy or sell at a price takes exits or an expiry.")
	}
	if at := in.ExpiresAt; at != nil {
		if left := time.Until(*at); left < time.Minute || left > maxExpiry {
			return bad("expiresAt must be between a minute and a year from now. Leave it out to keep the order until you cancel it.")
		}
	}
	plan, err := d.Paper.PlanEntry(ctx, userID, in.Symbol, in.Action, in.Price, in.StopLoss, in.Exits)
	in.Exits = plan
	return err
}

// CreateOCO places two orders of which the first to fill cancels the other.
// One that is refused when it fires leaves the other working.
func CreateOCO(ctx context.Context, d *app.Deps, userID string, pair [2]Input) ([]Alert, error) {
	var drafts []draft
	for i, in := range pair {
		dr, err := prepare(ctx, d, userID, in)
		if err != nil {
			return nil, err
		}
		if dr.Trigger != "price" || dr.Action != "buy" && dr.Action != "sell" {
			return nil, bad("Both orders of a pair must buy or sell at a price.")
		}
		dr.group = &Group{Kind: groupOCO, Step: i + 1, Size: len(pair)}
		drafts = append(drafts, dr)
	}
	return insert(ctx, d, userID, drafts, nil)
}

// StagedRequest is a staged entry to place.
type StagedRequest struct {
	paper.StagedPlan
	ExpiresAt  *time.Time `json:"expiresAt"`  // of the steps that wait for a price
	Note       string     `json:"note"`       // of each of them
	Source     string     `json:"source"`     // manual (default) | ticket | agent
	ProposalID *string    `json:"proposalId"` // a client's own id: a second send is refused
	Sure       *int       `json:"sure"`       // of the whole position: whichever step fills first and opens it brings the answer
}

// StagedEntry is what was placed.
type StagedEntry struct {
	Trade   *paper.Trade        `json:"trade"` // the first step, when it was a market order
	Alerts  []Alert             `json:"alerts"`
	Preview paper.StagedPreview `json:"preview"` // the plan as it was placed
}

// CreateStaged places a staged entry: the steps as resting orders and, with
// now, the first at market, all in one transaction. The orders carry the
// plan's stop, target, exits and leverage, so each fill sets them on the
// position as it then is.
func CreateStaged(ctx context.Context, d *app.Deps, userID string, req StagedRequest) (StagedEntry, error) {
	if req.ProposalID != nil && !canonical(*req.ProposalID) {
		return StagedEntry{}, bad("proposalId must be a UUID.")
	}
	preview, err := d.Paper.PreviewSteps(ctx, userID, req.StagedPlan)
	if err != nil {
		return StagedEntry{}, err
	}
	out := StagedEntry{Preview: preview}
	op := map[string]string{"buy": "below", "sell": "above"}[req.Side]
	var drafts []draft
	for _, s := range preview.Steps {
		if s.Now {
			continue
		}
		in := Input{Symbol: preview.Symbol, Op: op, Price: s.Price, Action: req.Side, Notional: new(s.Notional), StopLoss: req.StopLoss, TakeProfit: req.TakeProfit,
			Leverage: req.Leverage, ExpiresAt: req.ExpiresAt, Note: req.Note, Source: req.Source, Sure: req.Sure}
		if len(drafts) == 0 {
			in.ProposalID = req.ProposalID
		}
		dr, err := prepare(ctx, d, userID, in)
		if err != nil {
			return StagedEntry{}, err
		}
		dr.Exits = preview.Exits // against the average of all the steps, not this one's price
		dr.group = &Group{Kind: groupStaged, Step: s.N, Size: len(preview.Steps)}
		drafts = append(drafts, dr)
	}
	var first func(pgx.Tx) error
	if req.Now {
		quotes, err := orderQuotes(ctx, d, preview.Symbol)
		if err != nil {
			return StagedEntry{}, err
		}
		d.Paper.Prepare(ctx, userID, preview.Symbol)
		s := preview.Steps[0]
		first = func(tx pgx.Tx) error {
			ledger, err := d.Paper.LockTx(ctx, tx, userID, quotes)
			if err != nil {
				return err
			}
			t, err := ledger.Order(ctx, paper.OrderRequest{Symbol: preview.Symbol, Side: req.Side, Notional: &s.Notional, StopLoss: req.StopLoss, TakeProfit: req.TakeProfit,
				Exits: preview.Exits, Leverage: req.Leverage, ProposalID: req.ProposalID, Note: fmt.Sprintf("Step 1 of %d", len(preview.Steps)), Sure: req.Sure})
			if errors.Is(err, paper.ErrProposalFilled) {
				return &app.Conflict{Msg: "This entry was already placed."}
			}
			out.Trade = &t
			return err
		}
	}
	out.Alerts, err = insert(ctx, d, userID, drafts, first)
	return out, err
}

// afterFill cancels what the fill of a makes pointless: the other order of its pair.
func (a Alert) afterFill(ctx context.Context, tx pgx.Tx) error {
	if a.Group == nil || a.Group.Kind != groupOCO {
		return nil
	}
	_, err := tx.Exec(ctx, `update alerts set status = 'cancelled', error = 'The other order of the pair filled first.'
		where group_id = $1 and id <> $2 and status = 'active'`, a.Group.ID, a.ID)
	return err
}

// expire ends the orders whose time is up. A row someone else holds (a fill in
// progress, a cancel) is left to them and to the next pass.
func expire(ctx context.Context, d *app.Deps) error {
	tag, err := d.DB.Exec(ctx, `update alerts set status = 'expired', fired_at = now() where id in
		(select id from alerts where status = 'active' and expires_at <= now() for update skip locked)`)
	if err == nil && tag.RowsAffected() > 0 {
		slog.Info("alerts expired", "count", tag.RowsAffected())
	}
	return err
}

// CancelGroup cancels what is still working of a group userID owns: ErrNotFound
// when there is none, a Conflict when nothing is left to cancel.
func CancelGroup(ctx context.Context, d *app.Deps, userID, id string) error {
	if !canonical(id) {
		return app.ErrNotFound
	}
	return pgx.BeginFunc(ctx, d.DB, func(tx pgx.Tx) error {
		// The owner, then the account, then the alerts, as a fill locks them:
		// both touch several alerts of one group.
		for _, sql := range []string{"select 1 from users where id = $1 for no key update", "select 1 from accounts where user_id = $1 for update"} {
			if _, err := tx.Exec(ctx, sql, userID); err != nil {
				return err
			}
		}
		var all, cancelled int
		if err := tx.QueryRow(ctx, `with c as (update alerts set status = 'cancelled' where group_id = $1 and user_id = $2 and status = 'active' returning 1)
			select (select count(*) from alerts where group_id = $1 and user_id = $2), (select count(*) from c)`, id, userID).Scan(&all, &cancelled); err != nil {
			return err
		}
		switch {
		case all == 0:
			return app.ErrNotFound
		case cancelled == 0:
			return &app.Conflict{Msg: "None of these orders is still working."}
		}
		return nil
	})
}

func (h *handler) createOCO(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Orders []Input `json:"orders"`
	}
	if err := httpx.Decode(w, r, &req); err != nil {
		app.WriteError(w, bad("%s", err.Error()))
		return
	}
	if len(req.Orders) != 2 {
		app.WriteError(w, bad("Send exactly two orders."))
		return
	}
	list, err := CreateOCO(r.Context(), h.d, httpx.UserID(r.Context()), [2]Input(req.Orders))
	if err != nil {
		app.WriteError(w, err)
		return
	}
	httpx.JSON(w, http.StatusCreated, map[string]any{"alerts": list})
}

func (h *handler) previewStaged(w http.ResponseWriter, r *http.Request) {
	var req StagedRequest
	if err := httpx.Decode(w, r, &req); err != nil {
		app.WriteError(w, bad("%s", err.Error()))
		return
	}
	p, err := h.d.Paper.PreviewSteps(r.Context(), httpx.UserID(r.Context()), req.StagedPlan)
	if err != nil {
		app.WriteError(w, err)
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"preview": p})
}

func (h *handler) createStaged(w http.ResponseWriter, r *http.Request) {
	var req StagedRequest
	if err := httpx.Decode(w, r, &req); err != nil {
		app.WriteError(w, bad("%s", err.Error()))
		return
	}
	entry, err := CreateStaged(r.Context(), h.d, httpx.UserID(r.Context()), req)
	if err != nil {
		app.WriteError(w, err)
		return
	}
	httpx.JSON(w, http.StatusCreated, entry)
}

func (h *handler) cancelGroup(w http.ResponseWriter, r *http.Request) {
	if err := CancelGroup(r.Context(), h.d, httpx.UserID(r.Context()), r.PathValue("id")); err != nil {
		app.WriteError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
