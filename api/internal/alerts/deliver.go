package alerts

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/vincenttanjaya/Foretrade/api/internal/app"
	"github.com/vincenttanjaya/Foretrade/api/internal/bell"
	"github.com/vincenttanjaya/Foretrade/api/internal/httpx"
	"github.com/vincenttanjaya/Foretrade/api/internal/notify"
)

// deliverBatch caps the messages one pass sends a user per channel; the rest
// go on the next pass (15 s later), oldest first.
const deliverBatch = 10

// A channel with Digest on sends at most digestAfter messages in
// digestWindow; what comes on top waits and arrives as one. Urgent items are
// outside both.
const (
	digestAfter  = 3
	digestWindow = 5 * time.Minute
	digestLines  = 8 // the items a digest names; the bell has the rest
)

// recipient is a user as Deliver and the test send see them: their channels,
// what each sends, and when.
type recipient struct {
	id, email, larkWebhook, larkSecret string
	emailOn, larkOn                    bool
	emailSince, larkSince              time.Time
	telegram                           *telegramLink
	devices                            []Device // those this server can send to
	prefs                              map[string]ChannelPrefs
	quiet                              Quiet
}

func readRecipient(ctx context.Context, d *app.Deps, userID string) (u recipient, err error) {
	if err = d.DB.QueryRow(ctx, `select id::text, email, notify_email, notify_email_since, notify_lark, notify_lark_since,
			coalesce(lark_webhook, ''), coalesce(lark_secret, '') from users where id = $1`, userID).
		Scan(&u.id, &u.email, &u.emailOn, &u.emailSince, &u.larkOn, &u.larkSince, &u.larkWebhook, &u.larkSecret); err != nil {
		return u, err
	}
	if u.telegram, err = readTelegram(ctx, d, userID); err != nil {
		return u, err
	}
	all, err := devices(ctx, d, userID)
	if err != nil {
		return u, err
	}
	u.devices = reachable(all)
	u.prefs, u.quiet, err = readPrefs(ctx, d.DB, userID)
	return u, err
}

// on reports whether ch can send to u, and the time its items must be newer than.
func (u recipient) on(d *app.Deps, ch string) (on bool, since time.Time) {
	switch ch {
	case "email":
		on, since = u.emailOn && d.Mailer != nil, u.emailSince
	case "lark":
		on, since = u.larkOn && u.larkWebhook != "", u.larkSince
	case "telegram":
		if on = u.telegram != nil && u.telegram.enabled && u.telegram.token != ""; on {
			since = u.telegram.since
		}
	case "push":
		if on = len(u.devices) > 0; on {
			since = u.devices[0].CreatedAt // the oldest; send leaves out a device newer than the item
		}
	}
	if from := u.prefs[ch].since; from.After(since) {
		since = from
	}
	return on, since
}

// Deliver sends every enabled account's new bell items (feed) on each channel
// it has on: items newer than the channel's start, of the topics it sends,
// and not yet in notification_deliveries. Each item is claimed per channel
// before it is sent, so it goes out at most once there; a failed send keeps
// its error and is not retried. Quiet hours and digests only make an item
// wait, unclaimed, for a later pass.
// ponytail: reads every recipient's feed each pass; fine for a demo's users, a queue if it grows.
func Deliver(ctx context.Context, d *app.Deps) error {
	rows, _ := d.DB.Query(ctx, `select id::text from users u where disabled_at is null and (notify_email or notify_lark
		or exists (select 1 from push_subscriptions where user_id = u.id) or exists (select 1 from telegram_links where user_id = u.id and enabled))`)
	list, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return err
	}
	// A few accounts at a time, so one whose webhook hangs does not hold up another's liquidation.
	errs := make([]error, len(list))
	slots := make(chan struct{}, 4)
	var wg sync.WaitGroup
	for i, id := range list {
		slots <- struct{}{}
		wg.Go(func() {
			defer func() { <-slots }()
			errs[i] = deliverTo(ctx, d, id)
		})
	}
	wg.Wait()
	return errors.Join(errs...)
}

func deliverTo(ctx context.Context, d *app.Deps, userID string) error {
	u, err := readRecipient(ctx, d, userID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil // deleted meanwhile
	}
	if err != nil {
		return err
	}
	items, _, err := feed(ctx, d.DB, u.id)
	if err != nil {
		return err
	}
	type claimed struct {
		channel, item string
		recent        bool
		at            time.Time
	}
	rows, _ := d.DB.Query(ctx, `select channel, item_id, sent_at > now() - $2::interval, sent_at from notification_deliveries
		where user_id = $1 and sent_at > now() - interval '15 days'`, u.id, digestWindow)
	list, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (c claimed, err error) {
		return c, r.Scan(&c.channel, &c.item, &c.recent, &c.at)
	})
	if err != nil {
		return err
	}
	urgent := map[string]bool{}
	for _, it := range items {
		urgent[it.ID] = it.Urgency == bell.Urgent
	}
	done, recent := map[string]bool{}, map[string]map[time.Time]bool{}
	for _, ch := range channels {
		recent[ch] = map[time.Time]bool{}
	}
	for _, c := range list {
		done[c.channel+" "+c.item] = true
		if c.recent && !urgent[c.item] {
			recent[c.channel][c.at] = true // a digest's items share one time: one message
		}
	}
	slices.Reverse(items) // oldest first

	// The channels go out side by side: a mail server that hangs must not hold up the phone.
	errs := make([]error, len(channels))
	var wg sync.WaitGroup
	for i, ch := range channels {
		on, since := u.on(d, ch)
		if !on {
			continue
		}
		var fresh []Notification
		for _, it := range items {
			if it.At.After(since) && !done[ch+" "+it.ID] && u.prefs[ch].wants(it.topic) {
				fresh = append(fresh, it)
			}
		}
		if len(fresh) > 0 {
			wg.Go(func() { errs[i] = deliverOn(ctx, d, u, ch, fresh, len(recent[ch])) })
		}
	}
	wg.Wait()
	return errors.Join(errs...)
}

// deliverOn sends u's fresh items on ch, as far as quiet hours and its digest
// setting let them go now. recent is how many messages it sent in the last digestWindow.
func deliverOn(ctx context.Context, d *app.Deps, u recipient, ch string, fresh []Notification, recent int) error {
	now := clock()
	if u.quiet.at(now) {
		fresh = slices.DeleteFunc(fresh, func(it Notification) bool { return !u.quiet.UrgentThrough || it.Urgency != bell.Urgent })
	}
	batches := [][]Notification{} // one message each
	var rest []Notification
	for _, it := range fresh {
		if it.Urgency == bell.Urgent || !u.prefs[ch].Digest {
			batches = append(batches, []Notification{it})
		} else {
			rest = append(rest, it)
		}
	}
	switch room := digestAfter - recent; {
	case len(rest) == 0 || room <= 0: // nothing, or it waits for the window to pass
	case len(rest) > room:
		batches = append(batches, rest)
	default:
		for _, it := range rest {
			batches = append(batches, []Notification{it})
		}
	}
	for _, batch := range batches[:min(len(batches), deliverBatch)] {
		ids := make([]string, len(batch))
		for i, it := range batch {
			ids[i] = it.ID
		}
		rows, _ := d.DB.Query(ctx, `insert into notification_deliveries (user_id, item_id, channel) select $1, unnest($2::text[]), $3
			on conflict do nothing returning item_id`, u.id, ids, ch)
		won, err := pgx.CollectRows(rows, pgx.RowTo[string])
		if err != nil {
			return err
		}
		batch = slices.DeleteFunc(batch, func(it Notification) bool { return !slices.Contains(won, it.ID) })
		if len(batch) == 0 {
			continue // another pass or instance has them
		}
		if err := send(ctx, d, u, ch, compose(d, u, ch, batch, now), batch[len(batch)-1].At); err != nil {
			slog.Warn("notification delivery", "channel", ch, "user", u.id, "item", won[0], "items", len(won), "err", err)
			d.DB.Exec(ctx, `update notification_deliveries set error = $4 where user_id = $1 and item_id = any($2) and channel = $3`,
				u.id, won, ch, clip(err.Error(), 500))
		}
	}
	return nil
}

// compose is a batch as one message on ch: the item itself, or a digest that
// names the first few and opens the bell.
func compose(d *app.Deps, u recipient, ch string, batch []Notification, now time.Time) notify.Message {
	title := func(it Notification) string {
		if (ch == "push" || ch == "telegram") && bell.Paper(it.Kind) {
			return "Paper · " + it.Title // on a lock screen nothing else says these are simulated fills
		}
		return it.Title
	}
	// An item that waited says when it happened: its "now" is not now any more.
	when := func(it Notification) string {
		if now.Sub(it.At) < digestWindow || !u.quiet.Enabled && !u.prefs[ch].Digest {
			return ""
		}
		return u.quiet.clockTime(it.At, now) + " · "
	}
	if len(batch) == 1 {
		it := batch[0]
		m := message(d, title(it), when(it)+it.Body, it.Link)
		m.Tag, m.Urgency = it.ID, it.Urgency
		return m
	}
	lines, link, urgency := []string{}, batch[0].Link, bell.Low
	for i, it := range batch {
		if i < digestLines {
			lines = append(lines, when(it)+title(it))
		}
		if it.Link != link {
			link = "/?bell=open"
		}
		if it.Urgency != bell.Low {
			urgency = bell.Normal
		}
	}
	if more := len(batch) - digestLines; more > 0 {
		lines = append(lines, fmt.Sprintf("and %d more", more))
	}
	m := message(d, fmt.Sprintf("%d updates", len(batch)), strings.Join(lines, "\n"), link)
	m.Tag, m.Urgency = "digest:"+batch[0].ID, urgency
	return m
}

// message is a bell item as sent: its link made absolute on the web app.
func message(d *app.Deps, title, body, link string) notify.Message {
	return notify.Message{Title: title, Body: body, Link: strings.TrimSuffix(d.AppURL, "/") + link, Path: link}
}

// send puts one message on ch. at is its newest item's time: a device that
// subscribed later does not get it.
func send(ctx context.Context, d *app.Deps, u recipient, ch string, m notify.Message, at time.Time) error {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	switch ch {
	case "email":
		return d.Mailer.Send(ctx, u.email, m)
	case "push":
		return sendPush(ctx, d, slices.DeleteFunc(slices.Clone(u.devices), func(v Device) bool { return !v.CreatedAt.Before(at) }), m)
	case "telegram":
		_, err := telegramClient(d).Send(ctx, u.telegram.token, *u.telegram.chatID, m)
		return err
	}
	l := d.Lark
	if l == nil {
		l = &notify.Lark{}
	}
	return l.Send(ctx, u.larkWebhook, u.larkSecret, m)
}

// Channels is the caller's notification channels (contract NotificationChannels).
type Channels struct {
	Email struct {
		Enabled   bool   `json:"enabled"`
		Address   string `json:"address"`
		Available bool   `json:"available"` // this server can send email
	} `json:"email"`
	Lark struct {
		Enabled bool    `json:"enabled"`
		Webhook *string `json:"webhook"` // masked: host and the token's last 4 characters
		Signed  bool    `json:"signed"`  // a signing secret is saved
	} `json:"lark"`
	Push struct {
		Available bool     `json:"available"` // SECRET_KEY is set
		PublicKey *string  `json:"publicKey"` // what a browser subscribes with (applicationServerKey)
		Devices   []Device `json:"devices"`   // on for each; none = off
	} `json:"push"`
	Telegram struct {
		Available bool    `json:"available"` // SECRET_KEY is set
		Enabled   bool    `json:"enabled"`
		Token     *string `json:"token"`    // masked: "…" and its last 4 characters; null = no bot yet
		Bot       *string `json:"bot"`      // its username
		StartURL  *string `json:"startUrl"` // opens the bot with its code; null once a chat is connected
		Chat      *string `json:"chat"`     // the connected chat's name
		Error     *string `json:"error"`    // why it is not working, null when it is
	} `json:"telegram"`
	Prefs map[string]ChannelPrefs `json:"prefs"` // by channel, each of them
	Quiet Quiet                   `json:"quiet"`
}

func (h *handler) channels(ctx context.Context, uid string) (Channels, error) {
	var c Channels
	var hook, secret string
	if err := h.d.DB.QueryRow(ctx, `select email, notify_email, notify_lark, coalesce(lark_webhook, ''), coalesce(lark_secret, '')
		from users where id = $1`, uid).Scan(&c.Email.Address, &c.Email.Enabled, &c.Lark.Enabled, &hook, &secret); err != nil {
		return c, err
	}
	c.Email.Available = h.d.Mailer != nil
	if hook != "" {
		masked := notify.MaskLarkWebhook(hook)
		c.Lark.Webhook = &masked
	}
	c.Lark.Signed = secret != ""
	var err error
	if c.Prefs, c.Quiet, err = readPrefs(ctx, h.d.DB, uid); err != nil {
		return c, err
	}
	if c.Push.Devices, err = devices(ctx, h.d, uid); err != nil {
		return c, err
	}
	l, err := readTelegram(ctx, h.d, uid)
	if err != nil {
		return c, err
	}
	if l != nil {
		t := &c.Telegram
		t.Enabled, t.Token, t.Bot, t.Chat = l.enabled, &l.hint, &l.bot, l.chatName
		if l.chatID == nil {
			t.StartURL = new("https://t.me/" + l.bot + "?start=" + l.code)
		}
		if l.token == "" {
			t.Error = new("The saved bot token can't be read any more. Paste it again.")
		} else if l.enabled { // the last message's failure, until one arrives
			if err := h.d.DB.QueryRow(ctx, `select (select error from notification_deliveries where user_id = $1 and channel = 'telegram' and sent_at > $2
				order by sent_at desc limit 1)`, uid, l.since).Scan(&t.Error); err != nil {
				return c, err
			}
		}
	}
	if c.Push.Available, c.Telegram.Available = h.d.Secrets.Ready(), h.d.Secrets.Ready(); c.Push.Available {
		k, err := currentPushKey(ctx, h.d)
		if err != nil {
			return c, err
		}
		c.Push.PublicKey = new(k.key.Public())
	}
	return c, nil
}

func (h *handler) getChannels(w http.ResponseWriter, r *http.Request) {
	c, err := h.channels(r.Context(), httpx.UserID(r.Context()))
	if err != nil {
		app.WriteError(w, err)
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"channels": c})
}

// putChannels turns the channels on or off, saves or clears the Lark webhook
// and secret (omitted: kept; "": cleared), and saves what each channel sends
// and the quiet hours. Turning a channel on starts it from now.
func (h *handler) putChannels(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Email       *bool   `json:"email"`
		Lark        *bool   `json:"lark"`
		LarkWebhook *string `json:"larkWebhook"`
		LarkSecret  *string `json:"larkSecret"`

		Telegram *bool           `json:"telegram"`
		Prefs    prefsDraft      `json:"prefs"` // by channel
		Quiet    json.RawMessage `json:"quiet"` // a Quiet; a field left out is kept
	}
	if err := httpx.Decode(w, r, &in); err != nil {
		app.WriteError(w, bad("%s", err.Error()))
		return
	}
	ctx, uid := r.Context(), httpx.UserID(r.Context())
	cur, err := h.channels(ctx, uid)
	if err != nil {
		app.WriteError(w, err)
		return
	}
	var hook, secret string
	if err := h.d.DB.QueryRow(ctx, "select coalesce(lark_webhook, ''), coalesce(lark_secret, '') from users where id = $1", uid).Scan(&hook, &secret); err != nil {
		app.WriteError(w, err)
		return
	}
	email, lark := cur.Email.Enabled, cur.Lark.Enabled
	if in.Email != nil {
		email = *in.Email
	}
	if in.Lark != nil {
		lark = *in.Lark
	}
	if in.LarkWebhook != nil {
		hook = strings.TrimSpace(*in.LarkWebhook)
		if hook != "" && !notify.ValidLarkWebhook(hook) {
			app.WriteError(w, bad("Paste the webhook URL of a Lark custom bot (https://open.larksuite.com/open-apis/bot/v2/hook/…)."))
			return
		}
	}
	if in.LarkSecret != nil {
		secret = strings.TrimSpace(*in.LarkSecret)
		if len(secret) > 128 {
			app.WriteError(w, bad("The signing secret is at most 128 characters."))
			return
		}
	}
	switch {
	case email && !cur.Email.Enabled && h.d.Mailer == nil:
		app.WriteError(w, bad("Email notifications are not set up on this server."))
		return
	case lark && hook == "":
		app.WriteError(w, bad("Add your Lark bot's webhook URL to turn Lark on."))
		return
	}
	err = pgx.BeginFunc(ctx, h.d.DB, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `update users set
			notify_email_since = case when $2 and not notify_email then now() else notify_email_since end,
			notify_lark_since = case when $3 and not (notify_lark and lark_webhook is not distinct from nullif($4, '')) then now() else notify_lark_since end,
			notify_email = $2, notify_lark = $3, lark_webhook = nullif($4, ''), lark_secret = nullif($5, '')
		where id = $1`, uid, email, lark, hook, secret); err != nil {
			return err
		}
		if in.Telegram != nil {
			tag, err := tx.Exec(ctx, `update telegram_links set since = case when $2 and not enabled then clock_timestamp() else since end, enabled = $2
				where user_id = $1 and (chat_id is not null or not $2)`, uid, *in.Telegram)
			if err != nil {
				return err
			}
			if tag.RowsAffected() == 0 && *in.Telegram {
				return bad("Connect your Telegram bot to turn Telegram on.")
			}
		}
		prefs, quiet, err := readPrefs(ctx, tx, uid) // after the update above, which holds the user's row
		if err != nil {
			return err
		}
		if err := savePrefs(ctx, tx, uid, prefs, in.Prefs); err != nil {
			return err
		}
		return saveQuiet(ctx, tx, uid, quiet, in.Quiet)
	})
	if err != nil {
		app.WriteError(w, err)
		return
	}
	h.getChannels(w, r)
}

var (
	callsMu  sync.Mutex
	lastCall = map[string]time.Time{} // what and whose → when it last went through
)

// allow reports whether key may go through again: at most once per gap.
func allow(key string, gap time.Duration) bool {
	callsMu.Lock()
	defer callsMu.Unlock()
	if clock().Sub(lastCall[key]) < gap {
		return false
	}
	lastCall[key] = clock()
	return true
}

func tooSoon(w http.ResponseWriter) {
	httpx.Error(w, http.StatusTooManyRequests, "rate_limited", "Wait a few seconds, then try again.")
}

// testChannels sends one test message to each channel the caller has on (or
// to the one named, or to one device) and reports each outcome: "sent", "off"
// or the send's error. At most one test a user per 10 s. Quiet hours do not
// hold it: the user is there, looking.
func (h *handler) testChannels(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Channel string `json:"channel"`
		Device  string `json:"device"`
	}
	if r.ContentLength != 0 { // a bare POST has always tested every channel
		if err := httpx.Decode(w, r, &in); err != nil {
			app.WriteError(w, bad("%s", err.Error()))
			return
		}
	}
	if in.Device != "" {
		in.Channel = "push"
	}
	if in.Channel != "" && !slices.Contains(channels, in.Channel) {
		app.WriteError(w, bad("channel must be email, lark, push or telegram."))
		return
	}
	ctx, uid := r.Context(), httpx.UserID(r.Context())
	if !allow("test "+uid, 10*time.Second) {
		httpx.Error(w, http.StatusTooManyRequests, "rate_limited", "Wait a few seconds before sending another test.")
		return
	}
	u, err := readRecipient(ctx, h.d, uid)
	if err != nil {
		app.WriteError(w, err)
		return
	}
	if in.Device != "" {
		u.devices = slices.DeleteFunc(u.devices, func(v Device) bool { return v.ID != in.Device })
	}
	m := message(h.d, "Test notification", "Foretrade alerts will arrive here.", "/account")
	m.Tag = "test"
	out := map[string]string{}
	var mu sync.Mutex
	var wg sync.WaitGroup
	for _, ch := range channels { // all of them before the first send starts writing to out
		out[ch] = "off"
	}
	for _, ch := range channels {
		if on, _ := u.on(h.d, ch); on && (in.Channel == "" || in.Channel == ch) {
			wg.Go(func() {
				res := outcome(send(ctx, h.d, u, ch, m, clock().Add(time.Hour))) // every device
				mu.Lock()
				defer mu.Unlock()
				out[ch] = res
			})
		}
	}
	wg.Wait()
	httpx.JSON(w, http.StatusOK, out)
}

func outcome(err error) string {
	if err != nil {
		return clip(err.Error(), 300)
	}
	return "sent"
}
