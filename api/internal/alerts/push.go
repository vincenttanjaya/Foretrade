package alerts

import (
	"cmp"
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"

	"github.com/vincenttanjaya/Foretrade/api/internal/app"
	"github.com/vincenttanjaya/Foretrade/api/internal/httpx"
	"github.com/vincenttanjaya/Foretrade/api/internal/notify"
)

// Web Push to the user's phones and browsers (contract "Notification
// channels"): the server's VAPID key pair, made once and kept sealed under
// SECRET_KEY, and one subscription per device.

const (
	pushAAD    = "push_keys"
	maxDevices = 10
)

// Device is one browser that takes the user's notifications (contract PushDevice).
type Device struct {
	ID        string     `json:"id"`
	Name      string     `json:"name"` // "iPhone, Safari"
	CreatedAt time.Time  `json:"createdAt"`
	SentAt    *time.Time `json:"sentAt"` // the last message its push service took
	Error     *string    `json:"error"`  // the last send's failure, null once one works

	sub notify.PushSubscription
	key notify.PushKey
}

type pushKey struct {
	id  int
	key notify.PushKey
}

// openPushKeys are the stored key pairs SECRET_KEY opens, the one in use
// first. A pair sealed under a lost SECRET_KEY is skipped: its devices are
// quiet until that key is back or they subscribe again.
func openPushKeys(ctx context.Context, d *app.Deps, db querier) ([]pushKey, error) {
	type row struct {
		id     int
		sealed []byte
	}
	rows, _ := db.Query(ctx, "select id, private_key from push_keys order by id")
	stored, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (row, error) {
		var k row
		return k, r.Scan(&k.id, &k.sealed)
	})
	if err != nil {
		return nil, err
	}
	var out []pushKey
	for _, s := range stored {
		raw, _, err := d.Secrets.Open(s.sealed, pushAAD)
		if err != nil {
			continue
		}
		if k, err := notify.ParsePushKey(raw); err == nil {
			out = append(out, pushKey{s.id, k})
		}
	}
	return out, nil
}

// currentPushKey is the pair browsers subscribe with, made the first time it is asked for.
func currentPushKey(ctx context.Context, d *app.Deps) (k pushKey, err error) {
	keys, err := openPushKeys(ctx, d, d.DB)
	if err != nil || len(keys) > 0 {
		if len(keys) > 0 {
			k = keys[0]
		}
		return k, err
	}
	err = pgx.BeginFunc(ctx, d.DB, func(tx pgx.Tx) error {
		// One at a time: two pairs would leave half the devices on the wrong one.
		if _, err := tx.Exec(ctx, "select pg_advisory_xact_lock(hashtext('push_keys'))"); err != nil {
			return err
		}
		keys, err := openPushKeys(ctx, d, tx)
		if err != nil {
			return err
		}
		if len(keys) > 0 {
			k = keys[0]
			return nil
		}
		if k.key, err = notify.NewPushKey(); err != nil {
			return err
		}
		raw, err := k.key.Bytes()
		if err != nil {
			return err
		}
		sealed, err := d.Secrets.Seal(raw, pushAAD)
		if err != nil {
			return err
		}
		slog.Info("notifications: made the server's push key")
		return tx.QueryRow(ctx, "insert into push_keys (public_key, private_key) values ($1, $2) returning id", k.key.Public(), sealed).Scan(&k.id)
	})
	return k, err
}

// Reseal finishes a SECRET_KEY rotation at boot: every push key and bot token
// that only SECRET_KEY_PREVIOUS opens is sealed again under SECRET_KEY, in one
// transaction. What neither opens stays as it is.
func Reseal(ctx context.Context, d *app.Deps) error {
	if !d.Secrets.Ready() || d.Secrets.Previous == nil {
		return nil
	}
	moved := 0
	err := pgx.BeginFunc(ctx, d.DB, func(tx pgx.Tx) error {
		type secret struct {
			id, aad string
			sealed  []byte
		}
		for _, table := range []struct{ read, write string }{
			{"select id::text, 'push_keys', private_key from push_keys for update", "update push_keys set private_key = $2 where id::text = $1"},
			{"select user_id::text, 'telegram:' || user_id, token from telegram_links for update", "update telegram_links set token = $2 where user_id::text = $1"},
		} {
			rows, _ := tx.Query(ctx, table.read)
			list, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (secret, error) {
				var s secret
				return s, r.Scan(&s.id, &s.aad, &s.sealed)
			})
			if err != nil {
				return err
			}
			for _, s := range list {
				plain, stale, err := d.Secrets.Open(s.sealed, s.aad)
				if err != nil || !stale {
					continue
				}
				again, err := d.Secrets.Seal(plain, s.aad)
				if err != nil {
					return err
				}
				if _, err := tx.Exec(ctx, table.write, s.id, again); err != nil {
					return err
				}
				moved++
			}
		}
		return nil
	})
	if err == nil && moved > 0 {
		slog.Info("notifications: stored secrets moved from SECRET_KEY_PREVIOUS to SECRET_KEY", "secrets", moved)
	}
	return err
}

// devices are the user's, oldest first. One whose key pair no longer opens says so and is not sent to.
func devices(ctx context.Context, d *app.Deps, userID string) ([]Device, error) {
	rows, _ := d.DB.Query(ctx, `select id::text, name, created_at, sent_at, error, endpoint, p256dh, auth, key_id
		from push_subscriptions where user_id = $1 order by created_at, id`, userID)
	var keyIDs []int
	list, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (Device, error) {
		var v Device
		var key int
		err := r.Scan(&v.ID, &v.Name, &v.CreatedAt, &v.SentAt, &v.Error, &v.sub.Endpoint, &v.sub.P256DH, &v.sub.Auth, &key)
		keyIDs = append(keyIDs, key)
		return v, err
	})
	if err != nil || len(list) == 0 {
		return []Device{}, err
	}
	keys, err := openPushKeys(ctx, d, d.DB)
	if err != nil {
		return nil, err
	}
	byID := map[int]notify.PushKey{}
	for _, k := range keys {
		byID[k.id] = k.key
	}
	for i := range list {
		var ok bool
		if list[i].key, ok = byID[keyIDs[i]]; !ok {
			list[i].Error = new("This server's key changed. Turn notifications on again on this device.")
		}
	}
	return list, nil
}

// reachable is d's list without those this server can't send to.
func reachable(list []Device) []Device {
	var out []Device
	for _, v := range list {
		if v.key != (notify.PushKey{}) {
			out = append(out, v)
		}
	}
	return out
}

// sendPush sends m to every device at once. It fails only when none took it:
// each device keeps its own error, and one its push service has dropped is forgotten.
func sendPush(ctx context.Context, d *app.Deps, to []Device, m notify.Message) error {
	p := d.Push
	if p == nil {
		p = &notify.WebPush{}
	}
	if len(to) == 0 {
		return errors.New("no device takes notifications")
	}
	errs := make([]error, len(to))
	var wg sync.WaitGroup
	for i, v := range to {
		wg.Go(func() {
			errs[i] = p.Send(ctx, v.key, contact(d.AppURL), v.sub, m)
			// What happened is stored even when the pass is cancelled meanwhile, against the
			// subscription it happened to: the device may have renewed its address since.
			ctx, cancel := app.Cleanup(ctx)
			defer cancel()
			var err error
			switch {
			case errors.Is(errs[i], notify.ErrPushGone):
				_, err = d.DB.Exec(ctx, "delete from push_subscriptions where id = $1 and endpoint = $2", v.ID, v.sub.Endpoint)
			case errs[i] != nil:
				_, err = d.DB.Exec(ctx, "update push_subscriptions set error = $3 where id = $1 and endpoint = $2", v.ID, v.sub.Endpoint, clip(errs[i].Error(), 300))
			default:
				_, err = d.DB.Exec(ctx, "update push_subscriptions set error = null, sent_at = now() where id = $1 and endpoint = $2", v.ID, v.sub.Endpoint)
			}
			if err != nil {
				slog.Warn("push subscription", "device", v.ID, "err", err)
			}
		})
	}
	wg.Wait()
	for _, err := range errs {
		if err == nil {
			return nil
		}
	}
	return errors.Join(errs...)
}

// contact is how a push service's operator can reach this server's: its own
// address, else (over plain http, where only localhost can subscribe) a
// placeholder, since Apple refuses a token without one.
func contact(appURL string) string {
	if strings.HasPrefix(appURL, "https://") {
		return appURL
	}
	return "mailto:foretrade@example.com"
}

const noSecretKey = "This server can't keep secrets yet: whoever runs it needs to set SECRET_KEY."

// addDevice subscribes the browser that asks. With "replaces" it only renews
// a device the user still has (browsers change their endpoint now and then).
func (h *handler) addDevice(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Endpoint  string `json:"endpoint"`
		P256DH    string `json:"p256dh"`
		Auth      string `json:"auth"`
		PublicKey string `json:"publicKey"` // the server's, as the browser subscribed with it
		Name      string `json:"name"`
		Replaces  string `json:"replaces"` // the endpoint it had before
	}
	if err := httpx.Decode(w, r, &in); err != nil {
		app.WriteError(w, bad("%s", err.Error()))
		return
	}
	sub, err := notify.ParsePushSubscription(in.Endpoint, in.P256DH, in.Auth)
	if err != nil {
		app.WriteError(w, bad("This browser's push address can't be used: %s.", err.Error()))
		return
	}
	ctx, uid := r.Context(), httpx.UserID(r.Context())
	if !h.d.Secrets.Ready() {
		app.WriteError(w, bad(noSecretKey))
		return
	}
	keys, err := openPushKeys(ctx, h.d, h.d.DB)
	if err != nil {
		app.WriteError(w, err)
		return
	}
	keyID := 0
	for _, k := range keys {
		if k.key.Public() == in.PublicKey {
			keyID = k.id
		}
	}
	if keyID == 0 {
		app.WriteError(w, &app.Conflict{Msg: "This server's push key changed. Reload the page and turn notifications on again."})
		return
	}
	name := clip(strings.Join(strings.Fields(in.Name), " "), 60)
	var id string
	err = pgx.BeginFunc(ctx, h.d.DB, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, "select 1 from users where id = $1 for no key update", uid); err != nil { // counts one request at a time
			return err
		}
		// One browser is one person's: whoever signed in on it last.
		if _, err := tx.Exec(ctx, "delete from push_subscriptions where endpoint = $1 and user_id <> $2", sub.Endpoint, uid); err != nil {
			return err
		}
		err := tx.QueryRow(ctx, `update push_subscriptions set key_id = $3, endpoint = $4, p256dh = $5, auth = $6, name = coalesce(nullif($7, ''), name), error = null
			where id = (select id from push_subscriptions where user_id = $1 and endpoint in ($4, $2) order by endpoint = $4 desc limit 1) returning id::text`,
			uid, in.Replaces, keyID, sub.Endpoint, sub.P256DH, sub.Auth, name).Scan(&id)
		if !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		if in.Replaces != "" { // turned off from another device since
			return app.ErrNotFound
		}
		var n int
		if err := tx.QueryRow(ctx, "select count(*) from push_subscriptions where user_id = $1", uid).Scan(&n); err != nil {
			return err
		}
		if n >= maxDevices {
			return &app.Conflict{Msg: "You have 10 devices. Remove one first."}
		}
		return tx.QueryRow(ctx, `insert into push_subscriptions (user_id, key_id, endpoint, p256dh, auth, name) values ($1, $2, $3, $4, $5, $6)
			returning id::text`, uid, keyID, sub.Endpoint, sub.P256DH, sub.Auth, cmp.Or(name, "Browser")).Scan(&id)
	})
	if err != nil {
		app.WriteError(w, err)
		return
	}
	c, err := h.channels(ctx, uid)
	if err != nil {
		app.WriteError(w, err)
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"id": id, "channels": c})
}

func (h *handler) removeDevice(w http.ResponseWriter, r *http.Request) {
	ctx, id := r.Context(), r.PathValue("id")
	if _, err := uuid.Parse(id); err != nil {
		app.WriteError(w, app.ErrNotFound)
		return
	}
	tag, err := h.d.DB.Exec(ctx, "delete from push_subscriptions where id = $1 and user_id = $2", id, httpx.UserID(ctx))
	if err == nil && tag.RowsAffected() == 0 {
		err = app.ErrNotFound
	}
	if err != nil {
		app.WriteError(w, err)
		return
	}
	h.getChannels(w, r)
}
