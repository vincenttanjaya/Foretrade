package alerts

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/vincenttanjaya/Foretrade/api/internal/app"
	"github.com/vincenttanjaya/Foretrade/api/internal/bell"
	"github.com/vincenttanjaya/Foretrade/api/internal/notify"
)

// The queue between the bell and the outside (contract "Notification
// channels"). deliver.go puts a message in notification_outbox in the
// transaction that claims its items; a lane, one per channel or device, takes
// it out, sends it and says how it went.
//
// When the process dies after a send and before that is stored, whether the
// message arrived is not known. It is sent again: the same alert twice is a
// nuisance, one that never came is money. On a phone the second replaces the
// first (the same tag); elsewhere it says it is a repeat. After maxMaybe such
// tries it is given up, so a service that takes messages without answering is
// not filled with copies.

const (
	maxLanes = 32
	maxMaybe = 3
	lease    = time.Minute // well past sendTimeout: only a dead process lets one run out
)

var (
	sendTimeout = 12 * time.Second
	// stopGrace is what a send under way gets when the process stops, so that a restart leaves none in doubt.
	stopGrace = 5 * time.Second
)

// keep is how long after it was due a message still goes out. The more it is
// about this minute, the less an old one is worth: past this it is dropped,
// and the user is told that something did not arrive.
func keep(urgency string) time.Duration {
	switch urgency {
	case bell.Urgent:
		return 6 * time.Hour
	case bell.Low:
		return 24 * time.Hour
	}
	return 12 * time.Hour
}

// lateAfter is how long after it was due a message says that it is late.
func lateAfter(urgency string) time.Duration {
	if urgency == bell.Urgent {
		return 5 * time.Minute
	}
	return 15 * time.Minute
}

// retryIn is the wait after the nth failed try: seconds at first, and never
// more than three minutes for what is urgent.
func retryIn(n int, urgency string) time.Duration {
	steps := []time.Duration{30 * time.Second, time.Minute, 2 * time.Minute, 5 * time.Minute, 10 * time.Minute, 15 * time.Minute}
	if urgency == bell.Urgent {
		steps = []time.Duration{10 * time.Second, 30 * time.Second, time.Minute, 2 * time.Minute, 3 * time.Minute}
	}
	return steps[min(max(n, 1), len(steps))-1]
}

// lane is what one message at a time goes out on: a channel of a user, or one of their devices.
type lane struct{ user, channel, device string }

// queued is a message a lane has taken to send.
type queued struct {
	id, title, body, path, tag, urgency string
	happened, due                       time.Time
	attempts, maybe                     int // this try counted in attempts
}

// message is q as it goes out at now: an old one says so, first thing.
func (q queued) message(d *app.Deps, channel string, quiet Quiet, now time.Time) notify.Message {
	title, body := q.title, q.body
	if now.Sub(q.due) > lateAfter(q.urgency) {
		title = "Late · " + title
		note := "Sent late: this is from " + quiet.clockTime(q.happened, now) + "."
		if q.urgency == bell.Urgent {
			note += " Check where it stands now."
		}
		body = note + "\n" + body
	}
	if q.maybe > 0 && channel != "push" {
		body += "\nThis may be a repeat: the last try was not confirmed."
	}
	m := message(d, title, body, q.path)
	m.Tag, m.Urgency, m.At = q.tag, q.urgency, q.happened
	m.Keep = max(q.due.Add(keep(q.urgency)).Sub(now), time.Minute)
	return m
}

// sender runs the lanes. One that hangs holds up nothing but itself: a pass
// starts those that are idle and waits for none.
type sender struct {
	d     *app.Deps
	mu    sync.Mutex
	busy  map[lane]bool
	errs  []error
	wg    sync.WaitGroup
	slots chan struct{}
}

func newSender(d *app.Deps) *sender {
	return &sender{d: d, busy: map[lane]bool{}, slots: make(chan struct{}, maxLanes)}
}

// pass queues what is new, drops what is too old and starts every idle lane that has something to send.
func (s *sender) pass(ctx context.Context) error {
	queuing := enqueue(ctx, s.d)
	aging := expireOld(ctx, s.d)
	lanes, err := dueLanes(ctx, s.d)
	for _, l := range lanes {
		s.mu.Lock()
		idle := !s.busy[l]
		s.busy[l] = true
		s.mu.Unlock()
		if !idle {
			continue
		}
		s.wg.Go(func() {
			s.slots <- struct{}{}
			err := drain(ctx, s.d, l)
			<-s.slots
			s.mu.Lock()
			defer s.mu.Unlock()
			delete(s.busy, l)
			if err != nil && ctx.Err() == nil {
				s.errs = append(s.errs, fmt.Errorf("%s: %w", l.channel, err))
			}
		})
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	err = errors.Join(append(s.errs, queuing, aging, err)...) // the lanes' since the last pass
	s.errs = nil
	return err
}

// wait returns once every lane has stopped.
func (s *sender) wait() error {
	s.wg.Wait()
	s.mu.Lock()
	defer s.mu.Unlock()
	return errors.Join(s.errs...)
}

// Deliver sends every enabled account's new bell items and whatever is due
// for another try, and waits for it.
func Deliver(ctx context.Context, d *app.Deps) error {
	s := newSender(d)
	err := s.pass(ctx)
	return errors.Join(err, s.wait())
}

// runDeliveries is Deliver on every tick, without waiting for a slow channel.
func runDeliveries(ctx context.Context, d *app.Deps) {
	s := newSender(d)
	every(ctx, "notification delivery", func() error {
		err := s.pass(ctx)
		if err == nil {
			d.Pulse.Mark("notifications")
		}
		return err
	})
	s.wait()
}

// dueLanes are the lanes with a message to send now: not those a service asked to leave alone.
func dueLanes(ctx context.Context, d *app.Deps) ([]lane, error) {
	rows, _ := d.DB.Query(ctx, `select o.user_id::text, o.channel, coalesce(o.device_id::text, '') from notification_outbox o
		join users u on u.id = o.user_id and u.disabled_at is null
		left join notification_health h on h.user_id = o.user_id and h.channel = o.channel and o.channel <> 'push'
		left join push_subscriptions p on p.id = o.device_id
		where (o.state = 'queued' and o.next_at <= $1 or o.state = 'sending' and o.lease_until < $1)
			and coalesce(h.paused_until, p.paused_until, 'epoch') <= $1
		group by 1, 2, 3 order by bool_or(o.urgency = 'urgent') desc, min(o.due_at)`, clock())
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (l lane, err error) {
		return l, r.Scan(&l.user, &l.channel, &l.device)
	})
}

// drain sends l's messages one after the other, urgent ones first and then
// the oldest, up to deliverBatch. It stops at the first one that shows the
// channel in trouble: the rest get their turn on a later pass.
func drain(ctx context.Context, d *app.Deps, l lane) error {
	for range deliverBatch {
		if ctx.Err() != nil {
			return nil
		}
		u, err := readRecipient(ctx, d, l.user)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil // deleted meanwhile, and its queue with it
		}
		if err != nil {
			return err
		}
		to, ok := u.target(d, l)
		if !ok {
			return dropOff(ctx, d, u, l)
		}
		// Quiet hours hold a second try as they hold a first one.
		quiet := u.quiet.at(clock())
		if quiet && !u.quiet.UrgentThrough {
			return nil
		}
		q, ok, err := take(ctx, d, l, quiet)
		if err != nil || !ok {
			return err
		}
		if q.maybe >= maxMaybe {
			if err := giveUp(ctx, d, l, q, "It was sent several times and never confirmed, so it may have arrived."); err != nil {
				return err
			}
			continue
		}
		sent := transmit(ctx, d, to, q.message(d, l.channel, u.quiet, clock()))
		if sent != nil {
			slog.Warn("notification delivery", "channel", l.channel, "user", l.user, "message", q.id, "tag", q.tag, "try", q.attempts, "err", sent)
		}
		verdict := notify.Judge(sent)
		if err := settle(ctx, d, l, q, to, sent, verdict); err != nil {
			return err // its lease runs out, and it is tried again as one that may have arrived
		}
		if sent != nil && (verdict.Over || !verdict.Final) {
			return nil
		}
	}
	return nil
}

// target is where l's messages go for u. ok is false when u no longer sends there.
func (u recipient) target(d *app.Deps, l lane) (to target, ok bool) {
	to = target{recipient: u, channel: l.channel}
	if l.channel != "push" {
		on, _ := u.on(d, l.channel)
		return to, on
	}
	for _, v := range u.devices {
		if v.ID == l.device {
			to.device = v
			return to, true
		}
	}
	return to, false
}

type target struct {
	recipient
	channel string
	device  Device // push
}

// dropOff forgets what waits for a channel its user has turned off. A channel
// that is on and can't be used just now (its secret does not open, the server
// lost its mail settings) keeps its messages until they are too old.
func dropOff(ctx context.Context, d *app.Deps, u recipient, l lane) error {
	switch l.channel {
	case "email":
		if u.emailOn {
			return nil
		}
	case "telegram":
		if u.telegram != nil && u.telegram.enabled {
			return nil
		}
	case "push":
		return nil // a removed device's went with it; what is left waits for its key
	}
	_, err := d.DB.Exec(ctx, "delete from notification_outbox where user_id = $1 and channel = $2 and state in ('queued', 'sending')", l.user, l.channel)
	return err
}

// take leases l's next message. One whose lease ran out was being sent when
// its process died, so it may have arrived.
func take(ctx context.Context, d *app.Deps, l lane, urgentOnly bool) (q queued, ok bool, err error) {
	now := clock()
	err = d.DB.QueryRow(ctx, `update notification_outbox set maybe = maybe + (state = 'sending')::int, state = 'sending', attempts = attempts + 1, lease_until = $5
		where id = (select id from notification_outbox where user_id = $1 and channel = $2 and coalesce(device_id::text, '') = $3
				and (state = 'queued' and next_at <= $4 or state = 'sending' and lease_until < $4) and (urgency = 'urgent' or not $6)
			order by (urgency = 'urgent') desc, due_at, id limit 1 for update skip locked)
		returning id::text, title, body, path, tag, urgency, happened_at, due_at, attempts, maybe`, l.user, l.channel, l.device, now, now.Add(lease), urgentOnly).
		Scan(&q.id, &q.title, &q.body, &q.path, &q.tag, &q.urgency, &q.happened, &q.due, &q.attempts, &q.maybe)
	if errors.Is(err, pgx.ErrNoRows) {
		return q, false, nil
	}
	return q, err == nil, err
}

// transmit puts m on its way. A process that stops gives it stopGrace to end.
func transmit(ctx context.Context, d *app.Deps, to target, m notify.Message) error {
	sending, cancel := context.WithTimeout(context.WithoutCancel(ctx), sendTimeout)
	defer cancel()
	moment := stopGrace // read here: what follows can outlive this send
	defer context.AfterFunc(ctx, func() {
		grace := time.AfterFunc(moment, cancel)
		<-sending.Done()
		grace.Stop()
	})()
	switch to.channel {
	case "email":
		return d.Mailer.Send(sending, to.email, m)
	case "push":
		p := d.Push
		if p == nil {
			p = &notify.WebPush{}
		}
		return p.Send(sending, to.device.key, contact(d.AppURL), to.device.sub, m)
	case "telegram":
		_, err := telegramClient(d).Send(sending, to.telegram.token, *to.telegram.chatID, m)
		return err
	}
	l := d.Lark
	if l == nil {
		l = &notify.Lark{}
	}
	return l.Send(sending, to.larkWebhook, to.larkSecret, m)
}

// settle stores how a send went, with what follows from it.
func settle(ctx context.Context, d *app.Deps, l lane, q queued, to target, sent error, v notify.Verdict) error {
	ctx, cancel := app.Cleanup(ctx) // also when the process is stopping
	defer cancel()
	now := clock()
	return pgx.BeginFunc(ctx, d.DB, func(tx pgx.Tx) error {
		if sent == nil {
			if _, err := tx.Exec(ctx, "update notification_outbox set state = 'sent', lease_until = null, error = null, finished_at = $2 where id = $1", q.id, now); err != nil {
				return err
			}
			return record(ctx, tx, to, nil, v, now)
		}
		if err := record(ctx, tx, to, sent, v, now); err != nil {
			return err
		}
		if v.Over {
			return end(ctx, tx, l, to, v)
		}
		if v.Final {
			if err := finish(ctx, tx, q.id, "failed", sent.Error(), now); err != nil {
				return err
			}
			return tellUndelivered(ctx, tx, l.user, l.channel, q.title, q.tag, v.Say, now)
		}
		maybe := 0
		if v.Maybe {
			maybe = 1
		}
		_, err := tx.Exec(ctx, `update notification_outbox set state = 'queued', lease_until = null, maybe = maybe + $2, error = $3, next_at = $4 where id = $1`,
			q.id, maybe, clip(sent.Error(), 500), now.Add(max(retryIn(q.attempts, q.urgency), v.After)))
		return err
	})
}

func finish(ctx context.Context, tx pgx.Tx, id, state, why string, now time.Time) error {
	_, err := tx.Exec(ctx, "update notification_outbox set state = $2, lease_until = null, error = $3, finished_at = $4 where id = $1", id, state, clip(why, 500), now)
	return err
}

func giveUp(ctx context.Context, d *app.Deps, l lane, q queued, why string) error {
	now := clock()
	return pgx.BeginFunc(ctx, d.DB, func(tx pgx.Tx) error {
		if err := finish(ctx, tx, q.id, "failed", why, now); err != nil {
			return err
		}
		return tellUndelivered(ctx, tx, l.user, l.channel, q.title, q.tag, why, now)
	})
}

// record keeps how the channel is doing, and the device.
func record(ctx context.Context, tx pgx.Tx, to target, sent error, v notify.Verdict, now time.Time) error {
	var paused *time.Time
	if v.After > 0 {
		paused = new(now.Add(v.After))
	}
	say := v.Say
	if to.channel == "push" {
		// Against the subscription it happened to: the device may have renewed its address since.
		if _, err := tx.Exec(ctx, `update push_subscriptions set sent_at = case when $3 then $4 else sent_at end, failed_at = case when $3 then failed_at else $4 end,
			error = case when $3 then null else $5 end, paused_until = $6 where id = $1 and endpoint = $2`,
			to.device.ID, to.device.sub.Endpoint, sent == nil, now, clip(say, 300), paused); err != nil {
			return err
		}
		say, paused = to.device.Name+": "+say, nil
	}
	if sent == nil {
		_, err := tx.Exec(ctx, `insert into notification_health (user_id, channel, sent_at) values ($1, $2, $3)
			on conflict (user_id, channel) do update set sent_at = excluded.sent_at, fails = 0, paused_until = null`, to.id, to.channel, now)
		return err
	}
	_, err := tx.Exec(ctx, `insert into notification_health (user_id, channel, failed_at, error, fails, paused_until) values ($1, $2, $3, $4, 1, $5)
		on conflict (user_id, channel) do update set failed_at = excluded.failed_at, error = excluded.error, fails = notification_health.fails + 1,
			paused_until = excluded.paused_until`, to.id, to.channel, now, clip(say, 400), paused)
	return err
}

// end takes a channel out of use that will take nothing more: the device is
// forgotten, the bot turned off. The bell says so, and so do the other channels.
func end(ctx context.Context, tx pgx.Tx, l lane, to target, v notify.Verdict) error {
	var waiting int
	if l.channel == "push" {
		if err := tx.QueryRow(ctx, "select count(*) from notification_outbox where device_id = $1 and state in ('queued', 'sending')", l.device).Scan(&waiting); err != nil {
			return err
		}
		tag, err := tx.Exec(ctx, "delete from push_subscriptions where id = $1 and endpoint = $2", l.device, to.device.sub.Endpoint)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 { // it has a new address: what waits goes there
			_, err = tx.Exec(ctx, "update notification_outbox set state = 'queued', lease_until = null where device_id = $1 and state = 'sending'", l.device)
			return err
		}
		_, err = bell.Post(ctx, tx, bell.Item{UserID: l.user, Kind: kindStopped, Key: l.device, Link: settingsLink,
			Title: "Notifications stopped on " + to.device.Name,
			Body: missed(waiting) + "That browser no longer takes them: they were turned off in its settings, or the app or its data was removed. " +
				"To have them back, turn them on again on that device."})
		return err
	}
	// Only the link that failed: one connected meanwhile is another.
	tag, err := tx.Exec(ctx, "update telegram_links set enabled = false where user_id = $1 and code = $2 and since = $3 and enabled", l.user, to.telegram.code, to.telegram.since)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		_, err = tx.Exec(ctx, "update notification_outbox set state = 'queued', lease_until = null where user_id = $1 and channel = 'telegram' and state = 'sending'", l.user)
		return err
	}
	gone, err := tx.Exec(ctx, `update notification_outbox set state = 'failed', lease_until = null, error = $2, finished_at = $3
		where user_id = $1 and channel = 'telegram' and state in ('queued', 'sending')`, l.user, clip(v.Say, 500), clock())
	if err != nil {
		return err
	}
	_, err = bell.Post(ctx, tx, bell.Item{UserID: l.user, Kind: kindStopped, Key: "telegram:" + to.telegram.since.UTC().Format(time.RFC3339Nano), Link: settingsLink,
		Title: "Telegram notifications were turned off", Body: missed(int(gone.RowsAffected())) + v.Say})
	return err
}

// missed says how many messages an ended channel took down with it.
func missed(n int) string {
	switch n {
	case 0:
		return ""
	case 1:
		return "One notification did not arrive. "
	}
	return fmt.Sprintf("%d notifications did not arrive. ", n)
}

// The bell's own items about delivery (bell.go has their defaults). They go
// out on every channel that is on, whatever topics it sends.
const (
	settingsLink = "/account#notifications"

	kindStopped = "delivery_stopped" // a channel was turned off, a device dropped
	kindFailed  = "delivery_failed"  // something was given up
)

// reached is how a channel is spoken of: "did not reach you …".
var reached = map[string]string{"email": "by email", "lark": "on Lark", "push": "on your devices", "telegram": "on Telegram"}

// tellUndelivered puts it in the bell that title was given up on channel, once
// a day for each channel. What it says goes out like any other item, so the
// channels that do work carry it.
func tellUndelivered(ctx context.Context, tx pgx.Tx, user, channel, title, tag, why string, now time.Time) error {
	if strings.HasPrefix(tag, kindFailed) || strings.HasPrefix(tag, kindStopped) {
		return nil // no news about the news
	}
	_, err := bell.Post(ctx, tx, bell.Item{UserID: user, Kind: kindFailed, Key: channel + ":" + now.UTC().Format(time.DateOnly), Link: settingsLink,
		Title: "Some notifications did not reach you " + reached[channel],
		Body:  "The first: “" + clip(title, 120) + "”. " + why + " Everything is still here, in your notifications."})
	return err
}

// expireOld gives up what is too old to be worth sending (keep).
func expireOld(ctx context.Context, d *app.Deps) error {
	now := clock()
	return pgx.BeginFunc(ctx, d.DB, func(tx pgx.Tx) error {
		type old struct{ user, channel, title, tag string }
		rows, _ := tx.Query(ctx, `with gone as (update notification_outbox set state = 'expired', lease_until = null, finished_at = $1
				where (state = 'queued' or state = 'sending' and lease_until < $1)
					and due_at <= case urgency when 'urgent' then $2::timestamptz when 'low' then $4 else $3 end
				returning user_id, channel, title, tag, due_at)
			select distinct on (user_id, channel) user_id::text, channel, title, tag from gone order by user_id, channel, tag like 'delivery\_%', due_at`,
			now, now.Add(-keep(bell.Urgent)), now.Add(-keep(bell.Normal)), now.Add(-keep(bell.Low)))
		list, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (o old, err error) { return o, r.Scan(&o.user, &o.channel, &o.title, &o.tag) })
		if err != nil {
			return err
		}
		for _, o := range list {
			if err := tellUndelivered(ctx, tx, o.user, o.channel, o.title, o.tag, "It could not be sent for so long that it was too old to be of use.", now); err != nil {
				return err
			}
		}
		return nil
	})
}
