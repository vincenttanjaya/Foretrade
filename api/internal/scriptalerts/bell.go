package scriptalerts

import (
	"context"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Item is a received signal as the notifications bell lists it (alerts.feed).
type Item struct {
	Kind, ID, Title, Body, Link string
	Symbol                      *string
	At                          time.Time
}

// Bell is the user's signals of the last 14 days, newest 50, that were let
// into the bell, plus one item for each hour that had more. Items also go out
// by email and chat, so they carry nothing the message wrote freely: no note,
// no text, and no symbol Foretrade does not know.
func Bell(ctx context.Context, db *pgxpool.Pool, userID string) ([]Item, error) {
	const page = "/signals?tab=alerts"
	rows, _ := db.Query(ctx, `select id::text, status, symbol, coalesce(action, ''), price, bar, test, received_at from script_signals
		where user_id = $1 and bell = 'item' and received_at > now() - interval '14 days' order by received_at desc, id desc limit 50`, userID)
	items, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (Item, error) {
		var status, action, bar string
		var price *float64
		var test bool
		it := Item{Kind: "script_alert", Link: page}
		if err := r.Scan(&it.ID, &status, &it.Symbol, &action, &price, &bar, &test, &it.At); err != nil {
			return it, err
		}
		var about []string
		if price != nil {
			about = append(about, "Price "+strconv.FormatFloat(*price, 'f', -1, 64))
		}
		if bar != "" {
			about = append(about, "interval "+bar)
		}
		switch status {
		case statusOK:
			it.Title = "Script alert: " + action + " " + *it.Symbol
			about = append(about, "nothing is ordered until you confirm a ticket")
		case statusNoMap:
			it.Title = "Script alert: " + action + " a symbol not in Foretrade"
			about = append(about, "open Signals to see which")
		default:
			it.Kind, it.Title = "script_alert_unread", "Script alert not understood"
			about = []string{"Open Signals to see what arrived"}
		}
		if test {
			it.Title = "Test · " + it.Title
		}
		it.Body = strings.Join(about, " · ")
		return it, nil
	})
	if err != nil {
		return nil, err
	}
	rows, _ = db.Query(ctx, `select extract(epoch from date_trunc('hour', received_at))::bigint::text, min(received_at) from script_signals
		where user_id = $1 and bell = 'held' and received_at > now() - interval '14 days' group by 1 order by 2 desc limit 50`, userID)
	more, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (Item, error) {
		it := Item{Kind: "script_alert_more", Title: "More script alerts", Link: page,
			Body: "They are arriving faster than Foretrade notifies one by one. Signals has them all."}
		return it, r.Scan(&it.ID, &it.At)
	})
	return append(items, more...), err
}
