package alerts

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"
)

// The daily "still watching" message (contract "Notification channels"): here
// its switch and its time, in internal/watchdog what it says.

// Alive is the switch as the user sees it.
type Alive struct {
	Enabled  bool   `json:"enabled"`
	At       string `json:"at"`       // "HH:MM" in TimeZone
	TimeZone string `json:"timeZone"` // the quiet hours' own
}

// Morning is when a daily message comes: as quiet hours end, else at 08:00.
func (q Quiet) Morning() string {
	if q.Enabled {
		return q.To
	}
	return "08:00"
}

// Today is the user's local date at now, and that day's Morning.
func (q Quiet) Today(now time.Time) (date string, morning time.Time) {
	loc, err := time.LoadLocation(q.TimeZone)
	if err != nil {
		loc = time.UTC
	}
	local, m := now.In(loc), atMinute(q.Morning())
	return local.Format(time.DateOnly), time.Date(local.Year(), local.Month(), local.Day(), m/60, m%60, 0, 0, loc)
}

// Clock is when at was on the user's clock.
func (q Quiet) Clock(at, now time.Time) string { return q.clockTime(at, now) }

// AliveUser is one who asked for the daily message, since when.
type AliveUser struct {
	ID    string
	Since time.Time
	Quiet Quiet
}

// AliveUsers are the enabled accounts that asked for it.
func AliveUsers(ctx context.Context, db querier) ([]AliveUser, error) {
	rows, _ := db.Query(ctx, "select a.user_id::text, a.since from notification_alive a join users u on u.id = a.user_id where u.disabled_at is null")
	list, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (a AliveUser, err error) { return a, r.Scan(&a.ID, &a.Since) })
	for i := range list {
		if err == nil {
			_, list[i].Quiet, err = readPrefs(ctx, db, list[i].ID)
		}
	}
	return list, err
}

// ReadQuiet is the user's quiet hours, and with them their time zone.
func ReadQuiet(ctx context.Context, db querier, userID string) (Quiet, error) {
	_, q, err := readPrefs(ctx, db, userID)
	return q, err
}

func saveAlive(ctx context.Context, tx pgx.Tx, userID string, on *bool) error {
	if on == nil {
		return nil
	}
	sql := "delete from notification_alive where user_id = $1"
	if *on {
		sql = "insert into notification_alive (user_id) values ($1) on conflict do nothing"
	}
	_, err := tx.Exec(ctx, sql, userID)
	return err
}
