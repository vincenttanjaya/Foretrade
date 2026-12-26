package main

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/vincenttanjaya/Foretrade/api/internal/aiconfig"
	"github.com/vincenttanjaya/Foretrade/api/internal/config"
	"github.com/vincenttanjaya/Foretrade/api/internal/llm"
	"github.com/vincenttanjaya/Foretrade/api/internal/market"
	"github.com/vincenttanjaya/Foretrade/api/internal/research"
	"github.com/vincenttanjaya/Foretrade/api/internal/secretbox"
	"github.com/vincenttanjaya/Foretrade/api/internal/store"
	"github.com/vincenttanjaya/Foretrade/api/internal/yahoo"
)

const doctorUsage = `Usage: api doctor [--ai]

Checks this installation and says in one line each what works and what doesn't.
It changes nothing. Exit code: 0 when nothing failed, 1 when something did.

  --ai   also ask the AI one tiny question, which uses a little of your plan or credit
`

// doctor is `api doctor`: every part an installation needs, each looked at
// once. No line ever holds a password, a key or a token.
func doctor(args []string, out io.Writer) int {
	askAI := false
	for _, a := range args {
		switch a {
		case "--ai", "-ai":
			askAI = true
		case "-h", "--help", "help":
			fmt.Fprint(out, doctorUsage)
			return 0
		default:
			fmt.Fprintf(out, "Unknown option %q.\n\n%s", a, doctorUsage)
			return 2
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	cfg, err := config.Load()
	return (&checkup{out: out, cfg: cfg}).run(ctx, err, askAI)
}

type checkup struct {
	out              io.Writer
	cfg              config.Config
	failed, warnings int
}

func (c *checkup) ok(format string, a ...any) { fmt.Fprintf(c.out, "ok    "+format+"\n", a...) }
func (c *checkup) warn(format string, a ...any) {
	c.warnings++
	fmt.Fprintf(c.out, "warn  "+format+"\n", a...)
}
func (c *checkup) fail(format string, a ...any) {
	c.failed++
	fmt.Fprintf(c.out, "FAIL  "+format+"\n", a...)
}

func (c *checkup) run(ctx context.Context, loadErr error, askAI bool) int {
	if loadErr != nil {
		c.fail("Settings: %s. The app won't start until this is right.", loadErr)
	}
	c.app(ctx)
	c.secretKey()
	if pool := c.database(ctx); pool != nil {
		defer pool.Close()
		c.account(ctx, pool)
		c.ai(ctx, pool, askAI)
	}
	c.sources(ctx)
	c.addresses()
	switch {
	case c.failed > 0:
		fmt.Fprintf(c.out, "\n%d failed, %d to look at.\n", c.failed, c.warnings)
		return 1
	case c.warnings > 0:
		fmt.Fprintf(c.out, "\nNothing failed, %d to look at.\n", c.warnings)
	default:
		fmt.Fprintln(c.out, "\nEverything works.")
	}
	return 0
}

func (c *checkup) app(ctx context.Context) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://127.0.0.1:"+c.cfg.Port+"/healthz", nil)
	if err != nil {
		c.fail("App: PORT is not a port number.")
		return
	}
	resp, err := (&http.Client{Timeout: 5 * time.Second}).Do(req)
	if err != nil {
		c.warn("App: nothing answers on port %s here. That is right if it isn't started yet; else read its log (docker compose logs app).", c.cfg.Port)
		return
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		c.fail("App: it runs, but reports a problem (HTTP %d on /healthz). Read its log (docker compose logs app).", resp.StatusCode)
		return
	}
	c.ok("App: running.")
}

func (c *checkup) secretKey() {
	switch {
	case c.cfg.SecretKey == "":
		c.warn("SECRET_KEY: not set, so no key can be saved in the admin console, nor a phone or chat connected for alerts. scripts/setup.sh makes one.")
	case secretbox.New(c.cfg.SecretKey) == nil:
		c.fail("SECRET_KEY: set, but not 64 hex characters, so stored keys can't be read. Put the old one back, or make one with: openssl rand -hex 32")
	default:
		c.ok("SECRET_KEY: set.")
	}
}

// database opens the database; nil when nothing more can be read from it.
func (c *checkup) database(ctx context.Context) *pgxpool.Pool {
	// The driver's own texts may quote the address, password included: they are not shown.
	conf, err := pgxpool.ParseConfig(c.cfg.DatabaseURL)
	if err != nil || c.cfg.DatabaseURL == "" {
		c.fail("Database: DATABASE_URL is missing or not a Postgres address.")
		return nil
	}
	at := fmt.Sprintf("%s:%d", conf.ConnConfig.Host, conf.ConnConfig.Port)
	tctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	pool, err := store.Open(tctx, c.cfg.DatabaseURL)
	if err != nil {
		var refused *pgconn.PgError
		switch {
		case errors.As(err, &refused) && strings.HasPrefix(refused.Code, "28"):
			c.fail("Database: %s refuses the sign-in. POSTGRES_PASSWORD counts only when the database is first made: put the first one back in .env.", at)
		case errors.As(err, &refused):
			c.fail("Database: %s answers with an error (%s).", at, refused.Code)
		default:
			c.fail("Database: nothing answers at %s. Is it running (docker compose ps)?", at)
		}
		return nil
	}
	missing, unknown, err := store.Pending(tctx, pool)
	switch {
	case err != nil:
		c.fail("Database: reachable, but its list of updates can't be read.")
	case len(missing) > 0:
		c.fail("Database: %d of this version's updates aren't applied yet (first %s). Starting the app applies them.", len(missing), missing[0])
	case len(unknown) > 0:
		c.fail("Database: it was last used by a newer version of Foretrade (%s). Update the app, or restore the backup made before.", unknown[len(unknown)-1])
	default:
		c.ok("Database: reachable and up to date.")
		return pool
	}
	pool.Close()
	return nil
}

func (c *checkup) account(ctx context.Context, pool *pgxpool.Pool) {
	var n int
	if err := pool.QueryRow(ctx, "select count(*) from users where role = 'admin' and disabled_at is null").Scan(&n); err != nil {
		c.fail("Account: the list of accounts can't be read.")
	} else if n == 0 {
		c.fail("Account: no admin can sign in. Set ADMIN_EMAIL and ADMIN_PASSWORD in .env and restart.")
	} else {
		c.ok("Account: an admin can sign in, to the web app and to the admin console.")
	}
	if c.cfg.AIDailyCredits == 0 {
		c.warn("AI credits: AI_DAILY_CREDITS is 0, so AI is blocked for every account without a limit of its own.")
	}
}

func (c *checkup) ai(ctx context.Context, pool *pgxpool.Pool, ask bool) {
	client, err := llm.NewFromSettings(llm.Settings{})
	if err != nil {
		c.fail("AI: %s", err)
		return
	}
	view, st, err := aiconfig.New(pool, c.cfg, client, research.New(research.Config{}, nil, nil)).Inspect(ctx)
	if err != nil {
		c.fail("AI: its settings can't be read from the database.")
		return
	}
	if view.Search.Error != "" {
		c.warn("Web search: %s", view.Search.Error)
	}
	name, from := st.Provider, "chosen in the admin console"
	for _, p := range view.Providers {
		if p.ID == st.Provider {
			name = p.Label
		}
	}
	if view.AI.ReadOnly {
		from = "set by AI_PROVIDER"
	}
	if st.Provider == "codex" {
		if v := view.AI.Codex; v.Found {
			c.ok("Codex: found, version %s.", cmp.Or(v.Version, "unknown"))
		}
	}
	switch {
	case st.Provider == "":
		c.warn("AI: none chosen, so everything works but the AI features. Choose one in the admin console's Settings.")
		return
	case view.AI.Status != "ready":
		c.fail("AI: %s, %s: %s", name, from, view.AI.Error)
		return
	case !ask:
		c.ok("AI: %s, %s, model %s. Not tried; add --ai to ask it something.", name, from, client.Model())
		return
	}
	tctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	began := time.Now()
	if err := client.Test(tctx); err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			err = errors.New("no answer within 2 minutes")
		}
		c.fail("AI: %s, %s, did not answer: %s", name, from, err)
	} else {
		c.ok("AI: %s, %s, model %s, answered in %.1f s.", name, from, client.Model(), time.Since(began).Seconds())
	}
	if st.Provider == "codex" {
		c.plan(st.Codex.Limits(ctx))
	}
}

func (c *checkup) plan(l llm.CodexLimits) {
	if !l.Known {
		c.warn("Codex plan: how much is used is unknown. %s", l.Reason)
		return
	}
	var parts []string
	full := false
	for _, w := range l.Windows {
		s := fmt.Sprintf("%d%% used", w.UsedPercent)
		if w.Minutes > 0 {
			s += " of " + window(w.Minutes)
		}
		if w.Name != "" {
			s = w.Name + " " + s
		}
		if w.ResetsAt != nil {
			s += ", resets at " + w.ResetsAt.Format("2006-01-02 15:04 UTC")
		}
		parts, full = append(parts, s), full || w.UsedPercent >= 100
	}
	say := c.ok
	if full {
		say = c.warn
	}
	say("Codex plan: %s.", strings.Join(parts, "; "))
}

// window names a limit's length: "5 hours", "7 days".
func window(minutes int) string {
	switch {
	case minutes%1440 == 0:
		return fmt.Sprintf("%d days", minutes/1440)
	case minutes%60 == 0:
		return fmt.Sprintf("%d hours", minutes/60)
	}
	return fmt.Sprintf("%d minutes", minutes)
}

func (c *checkup) sources(ctx context.Context) {
	mkt := market.NewClient(c.cfg.BinanceBase)
	mkt.HyperliquidBase, mkt.PopdexBase = c.cfg.HyperliquidBase, c.cfg.PopdexBase
	if c.cfg.BinanceFuturesBase != "" {
		mkt.Futures = market.NewBinanceFutures(c.cfg.BinanceFuturesBase)
	}
	yh := yahoo.New(yahoo.Config{Base: c.cfg.YahooBase})
	checks := mkt.CheckSources(ctx, func(ctx context.Context) error { _, err := yh.Quote(ctx, "AAPL"); return err })
	for _, s := range checks {
		switch {
		case s.Err == nil:
			c.ok("%s: answers (%s).", s.Name, s.For)
		case s.Extra:
			c.warn("%s: %s. Only this is missing: %s.", s.Name, reason(s.Err), s.For)
		default:
			c.fail("%s: %s. Missing until it answers: %s.", s.Name, reason(s.Err), s.For)
		}
	}
	if !slices.ContainsFunc(checks, func(s market.SourceCheck) bool { return s.Err == nil }) {
		fmt.Fprintln(c.out, "      No source answers: this machine, or the container, probably has no way out to the internet.")
	}
}

// reason is a source's failure in plain words, without its address.
func reason(err error) string {
	var dns *net.DNSError
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		return "no answer in time"
	case errors.As(err, &dns):
		return "its address can't be found (DNS)"
	case errors.Is(err, market.ErrVenueUnavailable):
		return strings.TrimSuffix(strings.TrimPrefix(err.Error(), market.ErrVenueUnavailable.Error()+": "), ".")
	}
	var u *url.Error
	var y *yahoo.UnavailableError // its client keeps the reason and drops the address
	if errors.As(err, &u) || errors.As(err, &y) && y.Reason == "Yahoo unreachable" {
		return "it can't be reached"
	}
	msg := strings.TrimPrefix(err.Error(), market.ErrUpstream.Error()+": ")
	if len(msg) > 160 {
		msg = strings.ToValidUTF8(msg[:160], "") + "…"
	}
	return "it doesn't answer as it should (" + strings.TrimSuffix(msg, ".") + ")"
}

// addresses checks that APP_URL, ALLOWED_ORIGINS and COOKIE_SECURE fit
// together: the usual reasons a sign-in or a phone's notifications don't work.
func (c *checkup) addresses() {
	u, err := url.Parse(c.cfg.AppURL)
	if err != nil || u.Host == "" || u.Scheme != "http" && u.Scheme != "https" {
		c.fail("Address: APP_URL must be the web app's address, such as https://desk.example.ts.net.")
		return
	}
	origin, wrong := u.Scheme+"://"+u.Host, false
	if !slices.Contains(c.cfg.AllowedOrigins, origin) {
		c.fail("Address: ALLOWED_ORIGINS doesn't list %s (APP_URL), so signing in there is refused.", origin)
		wrong = true
	}
	if h := u.Hostname(); u.Scheme == "http" && h != "localhost" && h != "127.0.0.1" {
		c.warn("Address: %s is plain http, so a phone can't install the app or get notifications. They need https.", origin)
		wrong = true
	}
	switch {
	case u.Scheme == "https" && !c.cfg.CookieSecure:
		c.warn("Address: COOKIE_SECURE is false though the web app is on https. Set it to true.")
	case u.Scheme == "http" && c.cfg.CookieSecure:
		c.fail("Address: COOKIE_SECURE is true but %s is http, so a browser may not keep you signed in. Set it to false.", origin)
	case !wrong && u.Scheme == "http":
		c.ok("Address: %s, on this machine only. A phone needs an https address (README, \"On your phone\").", origin)
	case !wrong:
		c.ok("Address: %s, ready for a phone.", origin)
	}
}
