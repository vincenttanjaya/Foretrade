// Package bell is how any feature puts an item in a user's notifications bell
// and, through it, on their phone (contract "Notification channels"): Post
// stores the item, and internal/alerts shows it in the feed and sends it by
// push, Telegram, email and Lark as the user chose. It also says how urgent
// each kind is and which of the user's topics it belongs to. It imports no
// feature, so every feature may import it.
package bell

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Urgency decides when an item may reach the user, never whether it is shown in the bell.
const (
	Low    = "low"    // arrives without a sound; waits for quiet hours to end
	Normal = "normal" // waits for quiet hours to end, and is grouped when many come at once
	Urgent = "urgent" // money, or the account, is at risk now: through quiet hours, at once, on its own
)

// AccessToken is the kind that tells a user of a new access token to their account (internal/mcp).
const AccessToken = "access_token"

// Topics are what a user can choose per channel. An item with no topic goes
// only to channels set to everything.
const (
	Everything = "everything" // a choice, not an item's topic
	Positions  = "positions"  // my positions and stops
	Alerts     = "alerts"     // alerts I set
	Signals    = "signals"
	Reviews    = "reviews" // reviews and briefs
)

// Topics lists the choices in the order they are shown.
var Topics = []string{Everything, Positions, Alerts, Signals, Reviews}

// kinds are the bell's own kinds; paper marks those that report a fill in the
// paper account, which must never read as a real one on a lock screen.
var kinds = map[string]struct {
	topic, urgency string
	paper          bool
}{
	"liquidation":  {Positions, Urgent, true},
	"stop_loss":    {Positions, Urgent, true},
	"take_profit":  {Positions, Normal, true},
	"autopilot":    {Positions, Normal, true},
	"copy_order":   {Positions, Normal, true},
	"copy_stopped": {Positions, Low, true},
	// What an exchange changed about a contract (internal/venues). The title says Paper or Real: it is no fill.
	"exchange_position": {Positions, Normal, false},
	"exchange_watched":  {"", Low, false},
	"exchange_key":      {Positions, Urgent, false}, // an API key that Foretrade must not use any more (internal/live)

	"alert":           {Alerts, Normal, false},
	"alert_order":     {Alerts, Normal, true},
	"alert_failed":    {Alerts, Normal, true},
	"odds_alert":      {Alerts, Normal, false},
	"drawdown_alert":  {Alerts, Normal, false},
	"drawdown_order":  {Alerts, Normal, true},
	"drawdown_failed": {Alerts, Normal, true},
	"workflow_order":  {Alerts, Normal, true},
	"workflow_failed": {Alerts, Normal, true},

	// About the watching itself; they go to every channel that is on (internal/alerts).
	"delivery_failed":  {"", Normal, false},
	"delivery_stopped": {"", Normal, false},
	"server_gap":       {"", Normal, false},
	"alive":            {"", Low, false},
	// Whoever has a session can make one: its owner is told on every channel that is on, at night too.
	AccessToken: {"", Urgent, false},

	"script_alert":        {Signals, Normal, false},
	"script_alert_unread": {Signals, Low, false},
	"script_alert_more":   {Signals, Low, false},
	"strategy_signal":     {Signals, Normal, false},

	"workflow":           {Reviews, Low, false},
	"workflow_research":  {Reviews, Low, false},
	"forecast_completed": {Reviews, Low, false},
	"forecast_failed":    {Reviews, Low, false},
	"forecast_resolved":  {Reviews, Low, false},

	"reason_broken": {Alerts, Normal, false}, // a condition the user set on a saved reason
	"reason_due":    {Reviews, Low, false},   // its review date came
}

// Defaults are a kind's topic and urgency: "" and Normal for a kind this package does not list.
func Defaults(kind string) (topic, urgency string) {
	if k, ok := kinds[kind]; ok {
		return k.topic, k.urgency
	}
	return "", Normal
}

// Paper reports whether kind tells of a fill in the paper account.
func Paper(kind string) bool { return kinds[kind].paper }

// Item is one thing to tell a user.
type Item struct {
	UserID string
	Kind   string // snake_case, the feature's own: "earnings_tomorrow"
	// Key makes the post happen once: a second Post with the same user, kind
	// and key changes nothing. "NVDA:2026-Q4", say. "" always posts.
	Key     string
	Title   string // up to 140 characters; the whole message in five seconds. Say "Paper" or "Real" for a fill or position.
	Body    string // up to 600 characters
	Symbol  string // "" when it is about no one symbol
	Link    string // the page it opens: a path in the web app, "/trade/NVDA"
	Urgency string // Low, Normal or Urgent; "" → the kind's default
	Topic   string // Positions, Alerts, Signals or Reviews; "" → the kind's default
}

// DB is a pool or a transaction: posting inside the transaction that made the
// news means neither happens without the other.
type DB interface {
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
}

var kindName = regexp.MustCompile(`^[a-z][a-z0-9_]{0,39}$`)

// Post puts it in the user's bell; within about 15 seconds it also goes to
// the channels they turned on. It reports whether this call posted it (false:
// the key was already used). An Item that cannot be shown is an error.
func Post(ctx context.Context, db DB, it Item) (bool, error) {
	topic, urgency := Defaults(it.Kind)
	if it.Topic != "" {
		topic = it.Topic
	}
	if it.Urgency != "" {
		urgency = it.Urgency
	}
	title := strings.Join(strings.Fields(it.Title), " ")
	switch {
	case !kindName.MatchString(it.Kind):
		return false, fmt.Errorf("bell: kind %q is not snake_case", it.Kind)
	case title == "":
		return false, errors.New("bell: an item needs a title")
	case !strings.HasPrefix(it.Link, "/") || strings.HasPrefix(it.Link, "//"):
		return false, fmt.Errorf("bell: link %q is not a path in the web app", it.Link)
	case urgency != Low && urgency != Normal && urgency != Urgent:
		return false, fmt.Errorf("bell: unknown urgency %q", urgency)
	case topic != "" && topic != Positions && topic != Alerts && topic != Signals && topic != Reviews:
		return false, fmt.Errorf("bell: unknown topic %q", topic)
	}
	tag, err := db.Exec(ctx, `insert into bell_items (user_id, kind, key, title, body, symbol, link, urgency, topic)
		values ($1, $2, coalesce(nullif($3, ''), gen_random_uuid()::text), $4, $5, nullif($6, ''), $7, $8, $9)
		on conflict (user_id, kind, key) do nothing`,
		it.UserID, it.Kind, it.Key, clip(title, 140), clip(strings.TrimSpace(it.Body), 600), it.Symbol, it.Link, urgency, topic)
	return err == nil && tag.RowsAffected() == 1, err
}

// Posted is a stored item as the feed reads it.
type Posted struct {
	ID, Kind, Title, Body, Link, Urgency, Topic string
	Symbol                                      *string
	At                                          time.Time
}

// List is the user's newest 100 posted items of the last 14 days.
func List(ctx context.Context, db *pgxpool.Pool, userID string) ([]Posted, error) {
	rows, _ := db.Query(ctx, `select id::text, kind, title, body, symbol, link, urgency, topic, at from bell_items
		where user_id = $1 and at > now() - interval '14 days' order by at desc, id desc limit 100`, userID)
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (Posted, error) {
		var p Posted
		return p, r.Scan(&p.ID, &p.Kind, &p.Title, &p.Body, &p.Symbol, &p.Link, &p.Urgency, &p.Topic, &p.At)
	})
}

// Prune drops items past any use. A key can be posted again after 90 days.
func Prune(ctx context.Context, db DB) error {
	_, err := db.Exec(ctx, `delete from bell_items where at < now() - interval '90 days'`)
	return err
}

func clip(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n-1]) + "…"
	}
	return s
}
