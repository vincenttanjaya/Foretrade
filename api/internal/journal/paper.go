package journal

import (
	"cmp"
	"context"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/vincenttanjaya/Foretrade/api/internal/paper"
)

// paperSource reads the paper account: its trades, and those of the accounts
// that were reset since (journal_fills). A reset names its Book, so a position
// open at the reset ends there and never nets against the next account's.
type paperSource struct{ db *pgxpool.Pool }

// bookOf writes a reset's time as time.RFC3339Nano reads it; "" for the account in use.
const bookOf = `coalesce(to_char(reset_at at time zone 'utc', 'YYYY-MM-DD"T"HH24:MI:SS.US"Z"'), '')`

func (p paperSource) Fills(ctx context.Context, userID string, since time.Time) ([]Fill, error) {
	rows, err := p.db.Query(ctx, `
		select id::text, symbol, side, qty, price, fee, source, note, stop_loss, take_profit, leverage::float8, levels_recorded, stop_auto, created_at, `+bookOf+`
		from (
			select id, symbol, side, qty, price, fee, source, note, stop_loss, take_profit, leverage, levels_recorded, stop_auto, created_at, seq, null::timestamptz as reset_at
				from trades where user_id = $1 and created_at >= $2
			union all
			select id, symbol, side, qty, price, fee, source, note, stop_loss, take_profit, leverage, levels_recorded, stop_auto, created_at, seq, reset_at
				from journal_fills where user_id = $1 and created_at >= $2) f
		order by created_at, seq`, userID, since)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (f Fill, err error) {
		f.Account = Paper
		err = r.Scan(&f.ID, &f.Symbol, &f.Side, &f.Qty, &f.Price, &f.Fee, &f.Source, &f.Note, &f.Stop, &f.Target, &f.Leverage, &f.StopsKnown, &f.StopAuto, &f.At, &f.Book)
		if f.Source == "stop_loss" { // one source in the ledger; its note says which stop it was
			f.Source = cmp.Or(map[string]string{paper.NoteTrail: "trailing_stop", paper.NoteBreakEven: "break_even"}[f.Note], f.Source)
		}
		return f, err
	})
}

func (p paperSource) Funding(ctx context.Context, userID string, since time.Time) ([]Funding, error) {
	rows, err := p.db.Query(ctx, `
		select symbol, at, amount, `+bookOf+` from (
			select symbol, at, amount, null::timestamptz as reset_at from perp_cash where user_id = $1 and kind = 'funding' and at >= $2
			union all
			select symbol, at, amount, reset_at from journal_funding where user_id = $1 and at >= $2) f
		order by at, symbol`, userID, since)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (f Funding, err error) {
		return f, r.Scan(&f.Symbol, &f.At, &f.Amount, &f.Book)
	})
}

// Levels files each change under the account it was made in: the first reset after it, or the one in use.
func (p paperSource) Levels(ctx context.Context, userID string, since time.Time) ([]Level, error) {
	rows, err := p.db.Query(ctx, `
		with resets as materialized (select distinct reset_at from journal_fills where user_id = $1)
		select symbol, at, stop_loss, take_profit, auto, `+bookOf+` from (
			select l.id, l.symbol, l.at, l.stop_loss, l.take_profit, l.auto, (select min(r.reset_at) from resets r where r.reset_at >= l.at) as reset_at
			from position_levels l where l.user_id = $1 and l.at >= $2) x
		order by at, id`, userID, since)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (l Level, err error) {
		return l, r.Scan(&l.Symbol, &l.At, &l.Stop, &l.Target, &l.Auto, &l.Book)
	})
}
