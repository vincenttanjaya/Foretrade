package paper

import (
	"context"
	"slices"

	"github.com/jackc/pgx/v5"
)

// SureLevels are the answers to "how sure are you?": the chance in percent that the trade works, which is that the
// position closes with a profit after fees and funding. The journal compares them with what happened (journal/sure.go).
var SureLevels = []int{30, 40, 50, 60, 70, 80, 90}

// CheckSure refuses an answer that is none of SureLevels; nil, no answer, is fine.
func CheckSure(pct *int) error {
	if pct != nil && !slices.Contains(SureLevels, *pct) {
		return invalid("sure must be 30, 40, 50, 60, 70, 80 or 90.")
	}
	return nil
}

// keepSure stores the answer that came with the order t filled, if t opened the position (was is its size before, now
// after). An order that adds to one, trims it or closes it changes no answer: the trade keeps the one it began with, and
// one given later would know how it is going.
func keepSure(ctx context.Context, tx pgx.Tx, userID string, pct *int, t Trade, was, now float64) error {
	if pct == nil || now == 0 || was*now > 0 {
		return nil
	}
	_, err := tx.Exec(ctx, "insert into trade_sure (user_id, trade_id, pct, at) values ($1, 'p_' || $2, $3, $4)", userID, t.ID, *pct, t.CreatedAt)
	return err
}
