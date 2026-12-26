package alerts

import (
	"context"

	"github.com/jackc/pgx/v5/pgxpool"
)

// Recent is what the user's notifications bell shows: the last 14 days,
// newest first. Reading it does not mark anything seen.
func Recent(ctx context.Context, db *pgxpool.Pool, userID string) ([]Notification, error) {
	list, _, err := feed(ctx, db, userID)
	return list, err
}
