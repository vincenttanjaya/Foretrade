package paper

import (
	"context"

	"github.com/vincenttanjaya/Foretrade/api/internal/httpx"
)

// tradesPage reads up to limit of userID's trades older than before (nil: the
// newest) in reverse booking order, each with its ref (see refs), and the
// cursor of the page's last trade when older ones follow (else nil). Trades
// are only ever appended or all deleted by a reset, so a walk is stable while
// new fills arrive. symbol "" is every symbol.
func (e *Engine) tradesPage(ctx context.Context, userID, symbol string, limit int, before *httpx.Cursor) ([]Trade, *httpx.Cursor, error) {
	older, args := "", []any{userID, limit + 1, symbol}
	if before != nil {
		// seq, the order of trades that share a timestamp, is read back from the
		// cursor's own trade; an id that is not the caller's gives null, which
		// leaves only the strictly older trades.
		older = " and (created_at, seq) < ($4, (select seq from trades where id = $5 and user_id = $1))"
		args = append(args, before.At, before.ID)
	}
	rows, err := e.db.Query(ctx, `
		select id, symbol, side, qty, price, notional, fee, realized_pnl, source, note, created_at,
			coalesce(proposal_id::text, ''), coalesce(ref_id::text, '')
		from trades where user_id = $1 and ($3 = '' or symbol = $3)`+older+`
		order by created_at desc, seq desc limit $2`, args...)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	trades, proposals := []Trade{}, []string{}
	for rows.Next() {
		var t Trade
		var proposal string
		if err := rows.Scan(&t.ID, &t.Symbol, &t.Side, &t.Qty, &t.Price, &t.Notional, &t.Fee,
			&t.RealizedPnl, &t.Source, &t.Note, &t.CreatedAt, &proposal, &t.refID); err != nil {
			return nil, nil, err
		}
		trades, proposals = append(trades, t), append(proposals, proposal)
	}
	if err := rows.Err(); err != nil {
		return nil, nil, err
	}
	var next *httpx.Cursor
	if len(trades) > limit {
		trades, proposals = trades[:limit], proposals[:limit]
		next = &httpx.Cursor{At: trades[limit-1].CreatedAt, ID: trades[limit-1].ID}
	}
	return trades, next, e.refs(ctx, userID, trades, proposals)
}
