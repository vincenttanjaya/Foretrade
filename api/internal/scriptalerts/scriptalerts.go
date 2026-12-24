// Package scriptalerts receives alerts from chart scripts on OpenMarket and
// TradingView (contract "Script alerts"): each user has one private address to
// paste into an alert's webhook field, and what arrives there is read into a
// buy, sell or close signal, kept and put in the bell. It makes no market or
// AI call and never places an order.
//
// Everything in a message is written by whoever holds the address: it is
// stored length-capped without control characters, shown as text only, and
// must never go into an AI prompt or a notification.
package scriptalerts

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"io"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/vincenttanjaya/Foretrade/api/internal/app"
	"github.com/vincenttanjaya/Foretrade/api/internal/auth"
	"github.com/vincenttanjaya/Foretrade/api/internal/httpx"
)

const (
	maxBody     = 8 << 10
	bodyWait    = 5 * time.Second
	keepSignals = 500             // per user, newest
	repeatFor   = 5 * time.Minute // the same signal again within this of its first is the same row
	bellPerHour = 10              // bell items, and so emails, per user per hour

	perUser    = 60  // alerts a minute for one address
	perNetwork = 300 // requests a minute from one client network: a sender's users all arrive from its few addresses
)

type handler struct {
	d             *app.Deps
	user, network func(key string) bool // rate limits: by user id and client network, never by token
}

func newHandler(d *app.Deps) *handler {
	return &handler{d: d, user: auth.NewLimiter(perUser, time.Minute), network: auth.NewLimiter(perNetwork, time.Minute)}
}

// Register mounts the owner's routes behind the session check on mux, and the
// receiving route on public, which the caller serves without the CSRF check:
// the route takes no session, and senders post plain text too.
func Register(mux, public *http.ServeMux, d *app.Deps) {
	h := newHandler(d)
	auth := func(f http.HandlerFunc) http.Handler { return d.Auth.Require(f) }
	public.HandleFunc("POST "+httpx.HookPath+"{token}", h.receive)
	mux.Handle("GET /api/script-alerts", auth(h.read))
	mux.Handle("POST /api/script-alerts/address", auth(h.create))
	mux.Handle("PATCH /api/script-alerts/address", auth(h.update))
	mux.Handle("DELETE /api/script-alerts/address", auth(h.remove))
	mux.Handle("POST /api/script-alerts/test", auth(h.test))
}

// Address is the user's webhook address without its token, which is shown only
// when it is made.
type Address struct {
	CreatedAt time.Time `json:"createdAt"`
	Notify    bool      `json:"notify"`
}

// Signal is one received alert (contract ScriptSignal).
type Signal struct {
	ID         string     `json:"id"`
	Status     string     `json:"status"` // ok | unknown_symbol | not_understood
	Symbol     *string    `json:"symbol"` // Foretrade's; null unless ok
	Ticker     string     `json:"ticker"` // the sender's
	Action     *string    `json:"action"` // buy | sell | close
	Price      *float64   `json:"price"`  // in the chart's currency
	Interval   string     `json:"interval"`
	Note       string     `json:"note"`
	SentAt     *time.Time `json:"sentAt"`
	Reason     string     `json:"reason"`
	Raw        string     `json:"raw"`
	Test       bool       `json:"test"`
	Count      int        `json:"count"`
	ReceivedAt time.Time  `json:"receivedAt"`
	LastAt     time.Time  `json:"lastAt"`
}

const columns = `id::text, status, symbol, ticker, action, price, bar, note, sent_at, reason, raw, test, count, received_at, last_at`

func (s *Signal) fields() []any {
	return []any{&s.ID, &s.Status, &s.Symbol, &s.Ticker, &s.Action, &s.Price, &s.Interval, &s.Note, &s.SentAt, &s.Reason, &s.Raw,
		&s.Test, &s.Count, &s.ReceivedAt, &s.LastAt}
}

// newToken is an address's token: 256 random bits. The prefix lets the request
// log recognise one wherever it stands in a path (httpx.HookTokenPrefix).
func newToken() string {
	raw := make([]byte, 32)
	rand.Read(raw)
	return httpx.HookTokenPrefix + base64.RawURLEncoding.EncodeToString(raw)
}

func hash(token string) []byte {
	sum := sha256.Sum256([]byte(token))
	return sum[:]
}

// receive takes one alert. TradingView waits about 3 s for the answer and may
// not send again: no market or AI call, and the write goes on if the caller
// hangs up. An unknown, replaced or deleted token and a disabled account's all
// answer the same 404, from the same query.
func (h *handler) receive(w http.ResponseWriter, r *http.Request) {
	if !h.network(h.d.Auth.ClientNetwork(r)) {
		tooMany(w)
		return
	}
	// httpx.BodyDeadline's, shorter; its reader lifts it once the body is in.
	http.NewResponseController(w).SetReadDeadline(time.Now().Add(bodyWait))
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxBody))
	message := clean(string(body))
	var big *http.MaxBytesError
	switch {
	case errors.As(err, &big):
		httpx.Error(w, http.StatusRequestEntityTooLarge, "bad_request", "The message is larger than 8 KB.")
		return
	case errors.Is(err, os.ErrDeadlineExceeded):
		httpx.Error(w, http.StatusRequestTimeout, "bad_request", "The message took too long to arrive.")
		return
	case err != nil:
		httpx.Error(w, http.StatusBadRequest, "bad_request", "The message did not arrive in full.")
		return
	case message == "":
		httpx.Error(w, http.StatusBadRequest, "bad_request", "The message is empty.")
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), 10*time.Second)
	defer cancel()
	sum := hash(r.PathValue("token"))
	var userID string
	err = h.d.DB.QueryRow(ctx, `select u.id::text from script_webhooks w join users u on u.id = w.user_id
		where w.token_hash = $1 and u.disabled_at is null`, sum).Scan(&userID)
	if err != nil {
		app.WriteError(w, err) // no rows: 404
		return
	}
	if !h.user(userID) {
		tooMany(w)
		return
	}
	s, err := save(ctx, h.d.DB, userID, sum, message, false)
	if err != nil {
		app.WriteError(w, err)
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]string{"status": s.Status})
}

func tooMany(w http.ResponseWriter) {
	w.Header().Set("Retry-After", "60")
	httpx.Error(w, http.StatusTooManyRequests, "rate_limited", "Too many alerts at once. Try again in a minute.")
}

// save reads message and stores it as the user's newest signal, or counts it on
// the last one of the same symbol when it is that signal again. The owner's row
// is locked first, as account disabling and deletion do, so nothing is stored
// for an account disabled, or an address replaced, in the meantime (ErrNoRows).
func save(ctx context.Context, db *pgxpool.Pool, userID string, tokenHash []byte, message string, test bool) (Signal, error) {
	p := parse(message)
	same := strings.Join([]string{p.Status, p.Ticker, p.Action, p.Interval, p.Note}, "\x00")
	if p.Status == statusBad {
		same = message
	}
	var s Signal
	err := pgx.BeginFunc(ctx, db, func(tx pgx.Tx) error {
		if err := tx.QueryRow(ctx, "select from users where id = $1 and disabled_at is null for no key update", userID).Scan(); err != nil {
			return err
		}
		var fresh bool
		if err := tx.QueryRow(ctx, `
			with hook as (select notify from script_webhooks where user_id = $1 and ($2::bytea is null or token_hash = $2)),
			again as (update script_signals set count = count + 1, last_at = clock_timestamp()
				where id = (select id from script_signals where user_id = $1 and ticker = $5 and test = $14 order by received_at desc, id desc limit 1)
					and key = $3 and received_at > clock_timestamp() - make_interval(secs => $15) and exists (select from hook)
				returning *),
			fresh as (insert into script_signals (user_id, key, status, ticker, symbol, action, price, bar, note, sent_at, reason, raw, test, bell, received_at, last_at)
				select $1, $3, $4, $5, nullif($6, ''), nullif($7, ''), $8, $9, $10, $11, $12, $13, $14,
					case when not hook.notify then 'off'
						when (select count(*) from script_signals where user_id = $1 and bell = 'item' and received_at > clock_timestamp() - interval '1 hour') < $16 then 'item'
						else 'held' end, clock_timestamp(), clock_timestamp()
				from hook where not exists (select from again)
				returning *)
			select `+columns+`, false from again union all select `+columns+`, true from fresh`,
			userID, tokenHash, hash(same), p.Status, p.Ticker, p.Symbol, p.Action, p.Price, p.Interval, p.Note, p.SentAt, p.Reason,
			clip(message, maxRaw), test, repeatFor.Seconds(), bellPerHour).Scan(append(s.fields(), &fresh)...); err != nil || !fresh {
			return err
		}
		// The hour's bell items stay a little longer: the cap above counts them, and a flood would start it again.
		_, err := tx.Exec(ctx, `delete from script_signals where user_id = $1 and not (bell = 'item' and received_at > clock_timestamp() - interval '1 hour')
			and id in (select id from script_signals where user_id = $1 order by received_at desc, id desc offset $2)`, userID, keepSignals)
		return err
	})
	return s, err
}

// read is the user's address (null when there is none), where it is served,
// and the signals received, newest first.
func (h *handler) read(w http.ResponseWriter, r *http.Request) {
	ctx, uid := r.Context(), httpx.UserID(r.Context())
	limit := 100
	if v := r.URL.Query().Get("limit"); v != "" {
		var err error
		if limit, err = strconv.Atoi(v); err != nil || limit < 1 || limit > keepSignals {
			app.WriteError(w, &app.BadRequest{Msg: "limit must be 1..500."})
			return
		}
	}
	rows, _ := h.d.DB.Query(ctx, "select created_at, notify from script_webhooks where user_id = $1", uid)
	addresses, err := pgx.CollectRows(rows, pgx.RowToStructByPos[Address])
	if err != nil {
		app.WriteError(w, err)
		return
	}
	var address *Address
	if len(addresses) > 0 {
		address = &addresses[0]
	}
	rows, _ = h.d.DB.Query(ctx, "select "+columns+" from script_signals where user_id = $1 order by received_at desc, id desc limit $2", uid, limit)
	signals, err := pgx.AppendRows([]Signal{}, rows, func(row pgx.CollectableRow) (s Signal, err error) {
		return s, row.Scan(s.fields()...)
	})
	if err != nil {
		app.WriteError(w, err)
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"address": address, "server": serverOf(h.d.AppURL), "signals": signals})
}

// owner runs f in a transaction that holds the user's row, as save does: an
// alert is stored before a change to the address or refused after it.
func (h *handler) owner(ctx context.Context, userID string, f func(pgx.Tx) error) error {
	return pgx.BeginFunc(ctx, h.d.DB, func(tx pgx.Tx) error {
		if err := tx.QueryRow(ctx, "select from users where id = $1 for no key update", userID).Scan(); err != nil {
			return err
		}
		return f(tx)
	})
}

// create makes the user's address, or replaces it: the old one stops working
// at once. The answer is the only time the address is shown.
func (h *handler) create(w http.ResponseWriter, r *http.Request) {
	ctx, uid, token := r.Context(), httpx.UserID(r.Context()), newToken()
	w.Header().Set("Cache-Control", "no-store")
	var a Address
	if err := h.owner(ctx, uid, func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, `insert into script_webhooks (user_id, token_hash) values ($1, $2)
			on conflict (user_id) do update set token_hash = excluded.token_hash, created_at = now()
			returning created_at, notify`, uid, hash(token)).Scan(&a.CreatedAt, &a.Notify)
	}); err != nil {
		app.WriteError(w, err)
		return
	}
	httpx.JSON(w, http.StatusCreated, map[string]any{"url": serverOf(h.d.AppURL).Origin + httpx.HookPath + token, "address": a})
}

func (h *handler) update(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Notify *bool `json:"notify"`
	}
	if err := httpx.Decode(w, r, &in); err != nil {
		app.WriteError(w, &app.BadRequest{Msg: err.Error()})
		return
	}
	if in.Notify == nil {
		app.WriteError(w, &app.BadRequest{Msg: "notify must be true or false."})
		return
	}
	var a Address
	if err := h.d.DB.QueryRow(r.Context(), "update script_webhooks set notify = $2 where user_id = $1 returning created_at, notify",
		httpx.UserID(r.Context()), *in.Notify).Scan(&a.CreatedAt, &a.Notify); err != nil {
		app.WriteError(w, err) // no rows: no address, 404
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"address": a})
}

// remove deletes the address; the signals it received stay.
func (h *handler) remove(w http.ResponseWriter, r *http.Request) {
	uid := httpx.UserID(r.Context())
	if err := h.owner(r.Context(), uid, func(tx pgx.Tx) error {
		_, err := tx.Exec(r.Context(), "delete from script_webhooks where user_id = $1", uid)
		return err
	}); err != nil {
		app.WriteError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// test stores the message as if a sender had posted it from an NVDA chart,
// with its placeholders filled in; the row is marked as a test.
func (h *handler) test(w http.ResponseWriter, r *http.Request) {
	ctx, uid := r.Context(), httpx.UserID(r.Context())
	var in struct {
		Message string `json:"message"`
	}
	if err := httpx.Decode(w, r, &in); err != nil {
		app.WriteError(w, &app.BadRequest{Msg: err.Error()})
		return
	}
	message := clean(sample(in.Message, time.Now()))
	switch {
	case message == "":
		app.WriteError(w, &app.BadRequest{Msg: "The message is empty."})
		return
	case len(message) > maxBody:
		app.WriteError(w, &app.BadRequest{Msg: "The message is larger than 8 KB."})
		return
	case !h.user(uid):
		tooMany(w)
		return
	}
	s, err := save(ctx, h.d.DB, uid, nil, message, true)
	if errors.Is(err, pgx.ErrNoRows) {
		err = &app.Conflict{Msg: "Create your address first."}
	}
	if err != nil {
		app.WriteError(w, err)
		return
	}
	httpx.JSON(w, http.StatusCreated, map[string]any{"signal": s})
}

// sample fills in the placeholders the setup steps use: OpenMarket's
// {{symbol}}, the rest TradingView's, {{close}} both.
func sample(message string, now time.Time) string {
	at := now.UTC().Format(time.RFC3339)
	return strings.NewReplacer("{{symbol}}", "NVDA/USD", "{{ticker}}", "NVDA", "{{exchange}}", "NASDAQ", "{{close}}", "180.5",
		"{{interval}}", "60", "{{time}}", at, "{{timenow}}", at, "{{strategy.order.action}}", "buy").Replace(message)
}
