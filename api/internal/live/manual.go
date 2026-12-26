package live

import (
	"cmp"
	"context"
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/vincenttanjaya/Foretrade/api/internal/app"
	"github.com/vincenttanjaya/Foretrade/api/internal/httpx"
	"github.com/vincenttanjaya/Foretrade/api/internal/market"
	"github.com/vincenttanjaya/Foretrade/api/internal/scriptalerts"
)

const (
	maxManual   = 200 // positions entered by hand, open and closed, per account
	maxLeverage = 200
)

var symbolPattern = regexp.MustCompile(`^[0-9A-Z][0-9A-Z._:/\-]{0,29}$`)

// parseSymbol is Foretrade's symbol for what a user or a file calls a
// contract, and that name. A contract Foretrade does not know keeps its name:
// it can be followed, without a page or, often, a price.
func parseSymbol(text string) (symbol, venueSymbol string, err error) {
	venueSymbol = strings.ToUpper(strings.TrimSpace(text))
	if secretLike(text) {
		return "", "", bad("%s", SecretRefusal)
	}
	if !symbolPattern.MatchString(venueSymbol) {
		return "", "", bad("Write the symbol as the exchange does, for example NVDA or NVDAUSDT.")
	}
	if info, ok := market.Lookup(venueSymbol); ok {
		return info.Symbol, venueSymbol, nil
	}
	return cmp.Or(scriptalerts.PerpSymbol(venueSymbol), venueSymbol), venueSymbol, nil
}

// manualInput is a position as the user enters or edits it.
type manualInput struct {
	AccountID string // "" = see Service.own
	Label     string
	Symbol    string
	Side      string
	Qty       float64
	Entry     float64
	Leverage  float64
	Stop      *float64
	Target    *float64
	Fees      float64
	OpenedAt  *time.Time // nil = now
}

func (in *manualInput) check(now time.Time) error {
	if in.Side != Long && in.Side != Short {
		return bad("side must be long or short.")
	}
	for _, x := range []struct {
		name string
		v    *float64
	}{{"The size", &in.Qty}, {"The entry price", &in.Entry}, {"The stop", in.Stop}, {"The target", in.Target}} {
		if x.v != nil && (!finite(*x.v) || *x.v <= 0 || *x.v > 1e12) {
			return bad("%s must be more than 0.", x.name)
		}
	}
	if v := in.Qty * in.Entry; v > 1e12 {
		return bad("That is a position of more than $1,000,000,000,000. Check the size and the price.")
	}
	if !finite(in.Leverage) || in.Leverage < 1 || in.Leverage > maxLeverage {
		return bad("The leverage must be from 1 to %d.", maxLeverage)
	}
	if in.Stop != nil && in.Target != nil && (*in.Stop < *in.Target) != (in.Side == Long) {
		return bad("On a %s the stop is %s the target. Check that they are not swapped.", in.Side, map[string]string{Long: "below", Short: "above"}[in.Side])
	}
	if err := checkAmount("The fees", in.Fees); err != nil {
		return err
	}
	if in.OpenedAt == nil {
		in.OpenedAt = &now
	}
	return checkTime(*in.OpenedAt, now)
}

func checkTime(at, now time.Time) error {
	if at.Year() < 2009 || at.After(now.Add(time.Minute)) {
		return bad("The time must be in the past.")
	}
	return nil
}

func (s *Service) handleOpen(w http.ResponseWriter, r *http.Request) {
	ctx, uid := r.Context(), httpx.UserID(r.Context())
	var in manualInput
	if err := httpx.Decode(w, r, &in); err != nil {
		app.WriteError(w, bad("%s", err))
		return
	}
	symbol, venueSymbol, err := parseSymbol(in.Symbol)
	if err == nil {
		err = in.check(time.Now().UTC())
	}
	var a row
	if err == nil {
		a, err = s.own(ctx, uid, in.AccountID, VenueManual, in.Label)
	}
	var id string
	if err == nil {
		err = removed(pgx.BeginFunc(ctx, s.d.DB, func(tx pgx.Tx) error {
			var n int
			if err := tx.QueryRow(ctx, "select from live_accounts where id = $1 for no key update", a.ID).Scan(); err != nil {
				return err
			}
			if err := tx.QueryRow(ctx, "select count(*) from live_manual where account_id = $1", a.ID).Scan(&n); err != nil {
				return err
			}
			if n >= maxManual {
				return &app.Conflict{Msg: fmt.Sprintf("An account holds %d positions entered by hand at most. Delete old ones, or add another account.", maxManual)}
			}
			if err := tx.QueryRow(ctx, `insert into live_manual (account_id, user_id, symbol, venue_symbol, side, qty, entry, leverage, stop, target, fees, opened_at)
				values ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12) returning id::text`,
				a.ID, uid, symbol, venueSymbol, in.Side, in.Qty, in.Entry, in.Leverage, in.Stop, in.Target, in.Fees, *in.OpenedAt).Scan(&id); err != nil {
				return err
			}
			return openingFill(ctx, tx, id)
		}))
	}
	if err != nil {
		app.WriteError(w, err)
		return
	}
	s.writeAccount(w, r, http.StatusCreated, a.ID, map[string]any{"positionId": id})
}

// openingFill keeps the fill that opened position id in step with the position.
func openingFill(ctx context.Context, tx pgx.Tx, id string) error {
	_, err := tx.Exec(ctx, `insert into live_fills (account_id, user_id, ext_id, symbol, venue_symbol, side, position_side, qty, price, fee, fee_asset, realized_pnl, order_id, at)
		select account_id, user_id, id || ':open', symbol, venue_symbol, case side when 'long' then 'buy' else 'sell' end, side, qty + closed_qty, entry, fees, 'USD', 0, id::text, opened_at
		from live_manual where id = $1
		on conflict (account_id, ext_id) do update set symbol = excluded.symbol, venue_symbol = excluded.venue_symbol, side = excluded.side,
			position_side = excluded.position_side, qty = excluded.qty, price = excluded.price, fee = excluded.fee, at = excluded.at`, id)
	return err
}

// manual is a live_manual row a request changes, locked.
type manual struct {
	accountID, symbol, side string
	qty, closedQty, entry   float64
	closes                  int
	openedAt                time.Time
	closedAt                *time.Time
}

func lockManual(ctx context.Context, tx pgx.Tx, uid, id string) (m manual, err error) {
	err = tx.QueryRow(ctx, `select account_id::text, venue_symbol, side, qty, closed_qty, entry, closes, opened_at, closed_at
		from live_manual where id::text = $1 and user_id = $2 for update`, id, uid).
		Scan(&m.accountID, &m.symbol, &m.side, &m.qty, &m.closedQty, &m.entry, &m.closes, &m.openedAt, &m.closedAt)
	return m, err
}

// handleEdit is PUT /api/live/positions/{id}: the open position as it is now, whole.
func (s *Service) handleEdit(w http.ResponseWriter, r *http.Request) {
	ctx, uid, id := r.Context(), httpx.UserID(r.Context()), r.PathValue("id")
	var in manualInput
	if err := httpx.Decode(w, r, &in); err != nil {
		app.WriteError(w, bad("%s", err))
		return
	}
	symbol, venueSymbol, err := parseSymbol(in.Symbol)
	if err == nil {
		err = in.check(time.Now().UTC())
	}
	var m manual
	if err == nil {
		err = pgx.BeginFunc(ctx, s.d.DB, func(tx pgx.Tx) error {
			var err error
			if m, err = lockManual(ctx, tx, uid, id); err != nil {
				return err
			}
			if m.closedAt != nil {
				return &app.Conflict{Msg: "This position is closed."}
			}
			if m.closes > 0 && (in.Entry != m.entry || in.Side != m.side || venueSymbol != m.symbol || in.OpenedAt.After(m.openedAt)) {
				return &app.Conflict{Msg: "Part of this position is closed already, with a result worked out from its entry. Its symbol, side, entry and opening time can no longer change."}
			}
			if _, err := tx.Exec(ctx, `update live_manual set symbol = $2, venue_symbol = $3, side = $4, qty = $5, entry = $6, leverage = $7, stop = $8, target = $9,
				fees = $10, opened_at = $11 where id = $1`, id, symbol, venueSymbol, in.Side, in.Qty, in.Entry, in.Leverage, in.Stop, in.Target, in.Fees, *in.OpenedAt); err != nil {
				return err
			}
			return openingFill(ctx, tx, id)
		})
	}
	if err != nil {
		app.WriteError(w, err)
		return
	}
	s.writeAccount(w, r, http.StatusOK, m.accountID, nil)
}

// handleClose is POST /api/live/positions/{id}/close: all of it, or qty.
func (s *Service) handleClose(w http.ResponseWriter, r *http.Request) {
	ctx, uid, id := r.Context(), httpx.UserID(r.Context()), r.PathValue("id")
	var in struct {
		Price float64
		Qty   *float64
		Fee   float64
		At    *time.Time
	}
	if err := httpx.Decode(w, r, &in); err != nil {
		app.WriteError(w, bad("%s", err))
		return
	}
	now := time.Now().UTC()
	if in.At == nil {
		in.At = &now
	}
	var m manual
	realized := 0.0
	err := func() error {
		if !finite(in.Price) || in.Price <= 0 || in.Price > 1e12 {
			return bad("The closing price must be more than 0.")
		}
		if in.Qty != nil && (!finite(*in.Qty) || *in.Qty <= 0) {
			return bad("The size to close must be more than 0.")
		}
		if err := checkAmount("The fee", in.Fee); err != nil {
			return err
		}
		if err := checkTime(*in.At, now); err != nil {
			return err
		}
		return pgx.BeginFunc(ctx, s.d.DB, func(tx pgx.Tx) error {
			var err error
			if m, err = lockManual(ctx, tx, uid, id); err != nil {
				return err
			}
			if m.closedAt != nil {
				return &app.Conflict{Msg: "This position is closed already."}
			}
			if in.At.Before(m.openedAt) {
				return bad("It can't close before it was opened.")
			}
			qty := m.qty
			if in.Qty != nil && *in.Qty < m.qty*(1-1e-9) {
				qty = *in.Qty
			} else if in.Qty != nil && *in.Qty > m.qty*(1+1e-9) {
				return bad("That is more than the position holds.")
			}
			left, side := m.qty-qty, "sell"
			realized = (in.Price - m.entry) * qty
			if m.side == Short {
				realized, side = -realized, "buy"
			}
			if _, err := tx.Exec(ctx, `update live_manual set qty = $2::float8, closed_qty = closed_qty + $3, closes = closes + 1, closed_at = case when $2::float8 = 0 then $4::timestamptz end where id = $1`,
				id, left, qty, *in.At); err != nil {
				return err
			}
			_, err = tx.Exec(ctx, `insert into live_fills (account_id, user_id, ext_id, symbol, venue_symbol, side, position_side, qty, price, fee, fee_asset, realized_pnl, order_id, at)
				select account_id, user_id, id || ':close:' || closes, symbol, venue_symbol, $2, side, $3, $4, $5, 'USD', $6, id::text, $7 from live_manual where id = $1`,
				id, side, qty, in.Price, in.Fee, realized, *in.At)
			return err
		})
	}()
	if err != nil {
		app.WriteError(w, err)
		return
	}
	s.writeAccount(w, r, http.StatusOK, m.accountID, map[string]any{"realizedPnl": realized})
}

// handleDelete is DELETE /api/live/positions/{id}: a position entered by mistake, with its fills.
func (s *Service) handleDelete(w http.ResponseWriter, r *http.Request) {
	ctx, uid, id := r.Context(), httpx.UserID(r.Context()), r.PathValue("id")
	err := pgx.BeginFunc(ctx, s.d.DB, func(tx pgx.Tx) error {
		m, err := lockManual(ctx, tx, uid, id)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, "delete from live_fills where account_id = $1 and order_id = $2", m.accountID, id); err != nil {
			return err
		}
		_, err = tx.Exec(ctx, "delete from live_manual where id = $1", id)
		return err
	})
	if err != nil {
		app.WriteError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// entered is what an account without a venue holds, and what its fills since
// the stated balance realized after fees.
func (s *Service) entered(ctx context.Context, a row) (positions []held, realized float64, err error) {
	if a.Venue == VenueImport {
		rows, err := s.d.DB.Query(ctx, "select "+fillColumns+" from live_fills where account_id = $1 order by at, ext_id", a.ID)
		if err != nil {
			return nil, 0, err
		}
		fills, err := pgx.CollectRows(rows, pgx.RowToStructByPos[Fill])
		positions, realized = replay(fills, a.BalanceAt)
		return positions, realized, err
	}
	if a.BalanceAt != nil {
		// ponytail: a fee in another coin (BNB) is not converted, so not subtracted.
		if err := s.d.DB.QueryRow(ctx, `select coalesce(sum(coalesce(realized_pnl, 0) - case when fee_asset = any($3) then fee else 0 end), 0)
			from live_fills where account_id = $1 and at >= $2`, a.ID, *a.BalanceAt, dollars).Scan(&realized); err != nil {
			return nil, 0, err
		}
	}
	rows, err := s.d.DB.Query(ctx, `select id::text, venue_symbol, symbol, side, qty, entry, leverage, stop, target, opened_at,
			(select sum(fee) from live_fills f where f.account_id = m.account_id and f.order_id = m.id::text)
		from live_manual m where account_id = $1 and closed_at is null order by opened_at, id`, a.ID)
	if err != nil {
		return nil, 0, err
	}
	positions, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (h held, err error) {
		h.stopsKnown = true
		return h, r.Scan(&h.ID, &h.VenueSymbol, &h.Symbol, &h.Side, &h.Qty, &h.Entry, &h.Leverage, &h.stop, &h.target, &h.OpenedAt, &h.Fees)
	})
	return positions, realized, err
}
