// Package watchdog tells the user when Foretrade itself was not watching: once
// it is back, what the gap was and what is known of it; every day, on request,
// that it still runs; and through HEARTBEAT_URL to a service outside, the only
// one that can speak up while it is down.
package watchdog

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/vincenttanjaya/Foretrade/api/internal/alerts"
	"github.com/vincenttanjaya/Foretrade/api/internal/app"
	"github.com/vincenttanjaya/Foretrade/api/internal/bell"
	"github.com/vincenttanjaya/Foretrade/api/internal/live"
	"github.com/vincenttanjaya/Foretrade/api/internal/market"
)

// Checks are what app.Pulse expects: the work a user would miss within
// minutes. Each marks itself after a pass that worked. A pass that reads a
// price which has stopped moving counts as one that worked: whether a quote is
// fresh is said beside the quote.
var Checks = []string{"notifications", "paper liquidations", "paper stops", "price alerts", "scheduled orders"}

const (
	tick         = time.Minute
	stale        = 5 * time.Minute // several passes missed; shorter is a restart, which is no news
	heartbeat    = 5 * time.Minute
	aliveWithin  = 6 * time.Hour // a server that was off in the morning still says so by noon
	levelsRead   = 40            // price alerts looked up after a gap, for each user
	levelsNamed  = 5
	readCandles  = 45 * time.Second
	candlesLimit = 1500
)

// Dog is the watchdog of one process.
type Dog struct {
	Client *http.Client // nil → one that follows no redirect

	d      *app.Deps
	url    string // HEARTBEAT_URL, "" = off; never logged
	now    func() time.Time
	booted time.Time
	beatAt time.Time
	quiet  bool // the last heartbeat failed, and the log has it
	late   bool // the checks are behind, and the log has it
}

func New(d *app.Deps, heartbeatURL string) *Dog {
	return &Dog{d: d, url: heartbeatURL, now: time.Now, booted: time.Now()}
}

// Run looks every minute until ctx ends.
func (w *Dog) Run(ctx context.Context) {
	t := time.NewTicker(tick)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			if err := w.look(ctx); err != nil && ctx.Err() == nil {
				slog.Error("watchdog", "err", err)
			}
		}
	}
}

func (w *Dog) look(ctx context.Context) error {
	behind := w.d.Pulse.Stale(stale)
	if len(behind) > 0 && !w.late {
		slog.Error("watchdog: checks are not working", "checks", strings.Join(behind, ", "))
	}
	w.late = len(behind) > 0
	var pulse error
	if at, ok := w.d.Pulse.Oldest(); ok && !w.late {
		w.beat(ctx)
		pulse = w.record(ctx, at)
	}
	return errors.Join(pulse, w.alive(ctx, behind))
}

// record moves the stored pulse on to at. When the last one is further back
// than a restart takes, nothing was watched in between, and everybody who had
// something to watch is told first: a process that dies here tells them on the
// next try, and once, since the item's key is where the gap began.
func (w *Dog) record(ctx context.Context, at time.Time) error {
	var last time.Time
	err := w.d.DB.QueryRow(ctx, "select at from server_pulse").Scan(&last)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return err
	}
	if err == nil && at.Sub(last) > stale {
		if err := w.tellGap(ctx, last, at); err != nil {
			return err
		}
	}
	_, err = w.d.DB.Exec(ctx, "insert into server_pulse (at) values ($1) on conflict (id) do update set at = greatest(server_pulse.at, excluded.at)", at)
	return err
}

// level is a price alert that was armed through the whole gap and still is.
type level struct {
	user, symbol, op string
	price            float64
}

// tellGap posts one item to every enabled account with something to watch.
func (w *Dog) tellGap(ctx context.Context, from, to time.Time) error {
	rows, _ := w.d.DB.Query(ctx, `select u.id::text, exists (select 1 from positions where user_id = u.id and qty <> 0),
			exists (select 1 from live_accounts where user_id = u.id)
		from users u where u.disabled_at is null and (exists (select 1 from positions where user_id = u.id and qty <> 0)
			or exists (select 1 from live_accounts where user_id = u.id) or exists (select 1 from alerts where user_id = u.id and status = 'active'))`)
	type owner struct {
		id          string
		paper, real bool
	}
	owners, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (o owner, err error) { return o, r.Scan(&o.id, &o.paper, &o.real) })
	if err != nil {
		return err
	}
	rows, _ = w.d.DB.Query(ctx, `select user_id::text, symbol, op, price from (select *, row_number() over (partition by user_id order by created_at) n from alerts
			where status = 'active' and trigger = 'price' and currency is null and created_at <= $1) a where n <= $2`, from, levelsRead)
	armed, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (l level, err error) { return l, r.Scan(&l.user, &l.symbol, &l.op, &l.price) })
	if err != nil {
		return err
	}
	charts := w.charts(ctx, armed, from, to)
	// This process was up already: the checks failed, or the machine slept.
	down := !w.booted.Before(from)
	var errs []error
	for _, o := range owners {
		q, err := alerts.ReadQuiet(ctx, w.d.DB, o.id)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		var mine []level
		for _, l := range armed {
			if l.user == o.id {
				mine = append(mine, l)
			}
		}
		a, b := q.Clock(from, w.now()), q.Clock(to, w.now())
		title := "Foretrade was off from " + a + " to " + b
		if !down {
			title = "Foretrade was not checking from " + a + " to " + b
		}
		_, err = bell.Post(ctx, w.d.DB, bell.Item{UserID: o.id, Kind: "server_gap", Key: from.UTC().Format(time.RFC3339), Title: title,
			Body: gapBody(missed(mine, charts, from, to), len(mine), o.paper, o.real), Link: "/today"})
		errs = append(errs, err)
	}
	return errors.Join(errs...)
}

// charts reads the candles of every symbol in armed over the gap. A symbol
// whose chart can't be read is not in it.
func (w *Dog) charts(ctx context.Context, armed []level, from, to time.Time) map[string][]market.Candle {
	ctx, cancel := context.WithTimeout(ctx, readCandles)
	defer cancel()
	interval, step := bars(to.Sub(from))
	out, asked := map[string][]market.Candle{}, map[string]bool{}
	for _, l := range armed {
		if asked[l.symbol] || ctx.Err() != nil {
			continue
		}
		asked[l.symbol] = true
		candles, err := w.d.Market.Candles(ctx, l.symbol, interval, min(int(w.now().Sub(from)/step)+2, candlesLimit))
		if err != nil {
			slog.Warn("watchdog: chart after a gap", "symbol", l.symbol, "err", err)
			continue
		}
		out[l.symbol] = candles
	}
	return out
}

// bars is the interval a gap of length d is read in.
func bars(d time.Duration) (string, time.Duration) {
	if d > 7*24*time.Hour {
		return "1h", time.Hour
	}
	return "15m", 15 * time.Minute
}

// touches is what the charts say about the levels: which a price reached
// between from and to, and of how many nothing is known.
type touches struct {
	names   []string
	unknown int
}

// missed reads levels against charts. Only bars wholly inside the gap count:
// one that began before it may have touched the level while it was watched. A
// market that was closed all through has no bar, and nothing to miss.
func missed(levels []level, charts map[string][]market.Candle, from, to time.Time) (out touches) {
	_, step := bars(to.Sub(from))
	for _, l := range levels {
		candles, ok := charts[l.symbol]
		if !ok || len(candles) == 0 || time.Unix(candles[0].T, 0).After(from.Add(step)) {
			out.unknown++ // no chart, or one that starts later
			continue
		}
		for _, c := range candles {
			at := time.Unix(c.T, 0)
			if at.Before(from) || at.Add(step).After(to) {
				continue
			}
			if l.op == "above" && c.H >= l.price || l.op == "below" && c.L <= l.price {
				out.names = append(out.names, fmt.Sprintf("%s %s %s", l.symbol, l.op, usd(l.price)))
				break
			}
		}
	}
	return out
}

func usd(v float64) string {
	if v < 1 {
		return fmt.Sprintf("$%.4g", v)
	}
	return fmt.Sprintf("$%.2f", v)
}

// gapBody says what a gap meant for someone with that many levels.
func gapBody(t touches, levels int, paper, real bool) string {
	parts := []string{"Alerts, stops and schedules were not checked in that time."}
	if n := len(t.names); n > 0 {
		names := strings.Join(t.names[:min(n, levelsNamed)], ", ")
		if n > levelsNamed {
			names += fmt.Sprintf(" and %d more", n-levelsNamed)
		}
		parts = append(parts, "Prices reached these alerts and came back, so they did not go off: "+names+".")
	} else if levels > t.unknown {
		parts = append(parts, "On the charts, no price alert was reached and missed.")
	}
	if t.unknown == 1 {
		parts = append(parts, "For one price alert that is not known.")
	} else if t.unknown > 1 {
		parts = append(parts, fmt.Sprintf("For %d price alerts that is not known.", t.unknown))
	}
	if paper {
		parts = append(parts, "Paper stops passed meanwhile fill at the price now, not at the stop.")
	}
	if real {
		parts = append(parts, "Check your real positions where you hold them.")
	}
	return strings.Join(parts, " ")
}

// alive posts the daily message to those who asked for it. behind are the checks that don't work now.
func (w *Dog) alive(ctx context.Context, behind []string) error {
	users, err := alerts.AliveUsers(ctx, w.d.DB)
	if err != nil {
		return err
	}
	now := w.now()
	var errs []error
	for _, u := range users {
		date, morning := u.Quiet.Today(now)
		if now.Before(morning) || now.Sub(morning) > aliveWithin || u.Since.After(morning) {
			continue
		}
		var told bool
		if err := w.d.DB.QueryRow(ctx, "select exists (select 1 from bell_items where user_id = $1 and kind = 'alive' and key = $2)", u.ID, date).Scan(&told); err != nil || told {
			errs = append(errs, err)
			continue
		}
		n, err := w.count(ctx, u.ID)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		title, body := n.message(behind)
		_, err = bell.Post(ctx, w.d.DB, bell.Item{UserID: u.ID, Kind: "alive", Key: date, Title: title, Body: body, Link: "/today"})
		errs = append(errs, err)
	}
	return errors.Join(errs...)
}

// watched is what Foretrade has its eye on for one user.
type watched struct {
	real, paper, alerts int
	unread              []string // real accounts whose last read failed, or that were never read
}

func (w *Dog) count(ctx context.Context, userID string) (n watched, err error) {
	if err = w.d.DB.QueryRow(ctx, `select (select count(*) from positions where user_id = $1 and qty <> 0), (select count(*) from alerts where user_id = $1 and status = 'active')`,
		userID).Scan(&n.paper, &n.alerts); err != nil {
		return n, err
	}
	snap, err := live.New(w.d).Snapshot(ctx, userID)
	if err != nil {
		return n, err
	}
	for _, a := range snap.Accounts {
		n.real += len(a.Positions)
		if a.Problem != "" {
			n.unread = append(n.unread, a.Label)
		}
	}
	return n, nil
}

func plural(n int, one string) string {
	if n == 1 {
		return "1 " + one
	}
	return fmt.Sprintf("%d %ss", n, one)
}

func (n watched) message(behind []string) (title, body string) {
	title = "Foretrade is running, with nothing to watch"
	var what []string
	if n.real > 0 {
		what = append(what, plural(n.real, "real position"))
	}
	if n.paper > 0 {
		what = append(what, plural(n.paper, "paper position"))
	}
	if n.alerts > 0 {
		what = append(what, plural(n.alerts, "alert"))
	}
	if len(what) > 0 {
		title = "Foretrade is running, watching " + strings.Join(what, ", ")
	}
	var parts []string
	if len(behind) > 0 {
		title = "Foretrade is running, but not everything works"
		parts = append(parts, "Not being checked right now: "+strings.Join(behind, ", ")+".")
		if len(what) > 0 {
			parts = append(parts, "You have "+strings.Join(what, ", ")+".")
		}
	}
	if len(n.unread) > 0 {
		names := strings.Join(n.unread[:min(len(n.unread), 5)], ", ")
		parts = append(parts, "These accounts could not be read, so what they hold may have changed: "+names+".")
	}
	parts = append(parts, "If this message stops coming, Foretrade or the machine it runs on is down.")
	return title, strings.Join(parts, " ")
}

// beat fetches HEARTBEAT_URL, bare: no body, no user, no count. It is only
// called while the checks work, so a service waiting for it notices a process
// that is up and does nothing, too.
func (w *Dog) beat(ctx context.Context) {
	if w.url == "" || w.now().Sub(w.beatAt) < heartbeat {
		return
	}
	w.beatAt = w.now()
	err := w.fetch(ctx)
	if err != nil && !w.quiet && ctx.Err() == nil {
		slog.Warn("watchdog: HEARTBEAT_URL was not reached; it is tried again every few minutes", "err", err)
	}
	w.quiet = err != nil
}

func (w *Dog) fetch(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, w.url, nil)
	if err != nil {
		return errors.New("not an address") // the error quotes it
	}
	req.Header.Set("User-Agent", "Foretrade")
	client := cmp.Or(w.Client, &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }})
	resp, err := client.Do(req)
	if err != nil {
		var u *url.Error
		if errors.As(err, &u) {
			err = u.Err // u quotes the address
		}
		return fmt.Errorf("%s: %w", req.URL.Hostname(), err)
	}
	defer resp.Body.Close()
	io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	if resp.StatusCode/100 != 2 {
		return fmt.Errorf("%s: HTTP %d", req.URL.Hostname(), resp.StatusCode)
	}
	return nil
}
