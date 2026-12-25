package alerts

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/vincenttanjaya/Foretrade/api/internal/bell"
)

// channels are the ways a bell item leaves the app, in the order they are reported.
var channels = []string{"email", "lark", "push", "telegram"}

// ChannelPrefs is what one channel sends (contract ChannelPrefs).
type ChannelPrefs struct {
	Topics []string `json:"topics"` // bell.Topics; "everything" stands alone
	Digest bool     `json:"digest"` // many at once arrive as one message
	since  time.Time
}

// defaultPrefs are a channel's before the user chooses: everything, and one
// message per item where a message is a line in a list (email, Lark) but
// grouped where each one is a buzz in a pocket.
func defaultPrefs(channel string) ChannelPrefs {
	return ChannelPrefs{Topics: []string{bell.Everything}, Digest: channel == "push" || channel == "telegram"}
}

func (p ChannelPrefs) wants(topic string) bool {
	return slices.Contains(p.Topics, bell.Everything) || slices.Contains(p.Topics, topic)
}

// Quiet is the user's quiet hours (contract QuietHours): between From and To,
// in TimeZone, only urgent items are sent, or none; the rest wait until To.
type Quiet struct {
	Enabled       bool   `json:"enabled"`
	From          string `json:"from"` // "HH:MM"
	To            string `json:"to"`
	TimeZone      string `json:"timeZone"` // IANA
	UrgentThrough bool   `json:"urgentThrough"`
}

// at reports whether now is inside the quiet hours. They may run over midnight.
func (q Quiet) at(now time.Time) bool {
	loc, err := time.LoadLocation(q.TimeZone)
	if !q.Enabled || err != nil {
		return false
	}
	local := now.In(loc)
	m, from, to := local.Hour()*60+local.Minute(), atMinute(q.From), atMinute(q.To)
	if from < to {
		return m >= from && m < to
	}
	return m >= from || m < to
}

// clockTime is when at was for the user: "23:10", with the date once that is
// ambiguous, and the zone when they have not told theirs.
func (q Quiet) clockTime(at, now time.Time) string {
	layout := "15:04"
	if now.Sub(at) > 18*time.Hour {
		layout = "Jan 2 15:04"
	}
	loc, err := time.LoadLocation(q.TimeZone)
	if err != nil || q.TimeZone == "UTC" {
		return at.UTC().Format(layout) + " UTC"
	}
	return at.In(loc).Format(layout)
}

func (q Quiet) validate() error {
	_, badFrom := time.Parse("15:04", q.From)
	_, badTo := time.Parse("15:04", q.To)
	switch {
	case badFrom != nil || badTo != nil || len(q.From) != 5 || len(q.To) != 5:
		return bad("Quiet hours need a start and an end, as HH:MM.")
	case q.From == q.To:
		return bad("Quiet hours need an end that differs from their start.")
	}
	if _, err := time.LoadLocation(q.TimeZone); err != nil || q.TimeZone == "" || q.TimeZone == "Local" || len(q.TimeZone) > 64 {
		return bad("Unknown time zone.")
	}
	return nil
}

// readPrefs are the user's choices per channel, and their quiet hours.
func readPrefs(ctx context.Context, db querier, userID string) (map[string]ChannelPrefs, Quiet, error) {
	prefs := map[string]ChannelPrefs{}
	for _, ch := range channels {
		prefs[ch] = defaultPrefs(ch)
	}
	quiet := Quiet{From: "22:00", To: "07:00", TimeZone: "UTC", UrgentThrough: true}
	rows, _ := db.Query(ctx, "select channel, topics, digest, since from notification_prefs where user_id = $1", userID)
	var ch string
	var p ChannelPrefs
	if _, err := pgx.ForEachRow(rows, []any{&ch, &p.Topics, &p.Digest, &p.since}, func() error {
		prefs[ch] = p
		p = ChannelPrefs{}
		return nil
	}); err != nil {
		return nil, quiet, err
	}
	rows, _ = db.Query(ctx, "select enabled, from_minute, to_minute, time_zone, urgent_through from notification_quiet where user_id = $1", userID)
	var from, to int
	_, err := pgx.ForEachRow(rows, []any{&quiet.Enabled, &from, &to, &quiet.TimeZone, &quiet.UrgentThrough}, func() error {
		quiet.From, quiet.To = fmt.Sprintf("%02d:%02d", from/60, from%60), fmt.Sprintf("%02d:%02d", to/60, to%60)
		return nil
	})
	return prefs, quiet, err
}

type querier interface {
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
}

// prefsDraft is PUT /api/notifications/channels' "prefs": per channel, what
// is given replaces what is saved.
type prefsDraft map[string]struct {
	Topics []string `json:"topics"`
	Digest *bool    `json:"digest"`
}

// savePrefs stores the drafts over cur in tx. A channel that gains a topic
// starts it from now: the items it was not asked for are not sent after all.
// Those still waiting for quiet hours to end go with them.
func savePrefs(ctx context.Context, tx pgx.Tx, userID string, cur map[string]ChannelPrefs, drafts prefsDraft) error {
	for ch, d := range drafts {
		p, known := cur[ch]
		if !known {
			return bad("Unknown channel %q.", clip(ch, 20))
		}
		more := false
		if d.Topics != nil {
			next := []string{}
			for _, t := range bell.Topics { // in their order, once each
				if slices.Contains(d.Topics, t) {
					next = append(next, t)
				}
			}
			for _, t := range d.Topics {
				if !slices.Contains(bell.Topics, t) {
					return bad("Unknown topic %q.", clip(t, 20))
				}
				more = more || !p.wants(t)
			}
			if len(next) == 0 {
				return bad("Choose at least one kind of notification, or turn the channel off.")
			}
			if next[0] == bell.Everything {
				next = next[:1]
			}
			p.Topics = next
		}
		if d.Digest != nil {
			p.Digest = *d.Digest
		}
		if _, err := tx.Exec(ctx, `insert into notification_prefs (user_id, channel, topics, digest, since)
				values ($1, $2, $3, $4, case when $5 then clock_timestamp() else 'epoch'::timestamptz end)
			on conflict (user_id, channel) do update set topics = excluded.topics, digest = excluded.digest,
				since = greatest(notification_prefs.since, excluded.since)`, userID, ch, p.Topics, p.Digest, more); err != nil {
			return err
		}
	}
	return nil
}

// saveQuiet merges draft (a QuietHours, any field left out) over cur in tx.
func saveQuiet(ctx context.Context, tx pgx.Tx, userID string, cur Quiet, draft json.RawMessage) error {
	if len(draft) == 0 || string(draft) == "null" {
		return nil
	}
	if err := json.Unmarshal(draft, &cur); err != nil {
		return bad("Quiet hours could not be read.")
	}
	if err := cur.validate(); err != nil {
		return err
	}
	_, err := tx.Exec(ctx, `insert into notification_quiet (user_id, enabled, from_minute, to_minute, time_zone, urgent_through)
		values ($1, $2, $3, $4, $5, $6) on conflict (user_id) do update set enabled = excluded.enabled, from_minute = excluded.from_minute,
			to_minute = excluded.to_minute, time_zone = excluded.time_zone, urgent_through = excluded.urgent_through`,
		userID, cur.Enabled, atMinute(cur.From), atMinute(cur.To), cur.TimeZone, cur.UrgentThrough)
	return err
}
