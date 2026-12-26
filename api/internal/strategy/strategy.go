// Package strategy serves the strategy studio: /api/strategies*. A strategy
// is a JSON rule spec (never generated code) that Backtest runs on Binance
// candles. Sonnet only writes the spec and, after the fact, explains the
// numbers Go computed.
package strategy

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/vincenttanjaya/Foretrade/api/internal/app"
	"github.com/vincenttanjaya/Foretrade/api/internal/httpx"
	"github.com/vincenttanjaya/Foretrade/api/internal/llm"
	"github.com/vincenttanjaya/Foretrade/api/internal/market"
	"github.com/vincenttanjaya/Foretrade/api/internal/usage"
)

type Strategy struct {
	ID          string         `json:"id"`
	Name        string         `json:"name"`
	Description string         `json:"description"`
	Author      string         `json:"author"`
	Prompt      string         `json:"prompt"`
	Spec        Spec           `json:"spec"`
	Result                     // metrics, equity, benchmark, trades
	Explanation string         `json:"explanation"`
	ShortSample bool           `json:"shortSample"` // see shortSample
	CreatedAt   time.Time      `json:"createdAt"`
	Community   *CommunityInfo `json:"community"`         // nil for built-in Labs
	Forward     *Forward       `json:"forward"`           // the saved rules' forward result or explicit availability state
	Imported    *Imported      `json:"imported"`          // read from a pasted script; nil otherwise and for other users
	Signal      *Signal        `json:"signal"`            // where the rules stand now; nil in lists and while market data is unavailable
	Watching    bool           `json:"watching"`          // the user hears when Signal changes (watch.go); false in lists
	Follows     []string       `json:"follows,omitempty"` // the other markets they follow these rules on; absent in lists
}

type Summary struct {
	ID          string          `json:"id"`
	Name        string          `json:"name"`
	Author      string          `json:"author"`
	Symbol      string          `json:"symbol"`
	Interval    string          `json:"interval"`
	Metrics     Metrics         `json:"metrics"`
	Sparkline   []float64       `json:"sparkline"`
	ShortSample bool            `json:"shortSample"`
	CreatedAt   time.Time       `json:"createdAt"`
	Community   *CommunityInfo  `json:"community"`
	Forward     *ForwardSummary `json:"forward"`
}

const sparkPoints = 60

// A backtest over fewer than 180 days or with fewer than 10 trades is a short
// sample: its Sharpe says little, so Top strategies ranks it after the rest.
const (
	minSampleDays   = 180
	minSampleTrades = 10
)

func shortSample(m Metrics) bool {
	return m.EndT-m.StartT < minSampleDays*86400 || m.Trades < minSampleTrades
}

// barsFloor is the history a generated spec gets at least: 90+ days, so its
// annualized return and Calmar are numbers, except on 15m where the 3000-bar
// cap is about 31 days. Built-in Labs keep their own.
var barsFloor = map[string]int{"15m": 3000, "1h": 2500, "4h": 1000, "1d": 1500}

func summarize(s Strategy) Summary {
	idx := sample(len(s.Equity), sparkPoints)
	spark := make([]float64, len(idx))
	for i, j := range idx {
		spark[i] = s.Equity[j].V
	}
	sum := Summary{ID: s.ID, Name: s.Name, Author: s.Author, Symbol: s.Spec.Symbol, Interval: s.Spec.Interval,
		Metrics: s.Metrics, Sparkline: spark, ShortSample: s.ShortSample, CreatedAt: s.CreatedAt, Community: s.Community}
	if s.Forward != nil {
		sum.Forward = &s.Forward.ForwardSummary
	}
	return sum
}

type handler struct {
	d       *app.Deps
	labs    labsCache
	fwd     forwardCache
	funding fundingCache
	scans   scanner
	checks  checker
}

// Register mounts /api/strategies* and /api/strategy-scans* behind the session check.
func Register(mux *http.ServeMux, d *app.Deps) { register(mux, &handler{d: d}) }

func register(mux *http.ServeMux, h *handler) {
	d := h.d
	auth := func(f http.HandlerFunc) http.Handler { return d.Auth.Require(f) }
	mux.Handle("POST /api/strategies/generate", auth(h.generate))
	mux.Handle("POST /api/strategies/backtest", auth(h.backtest))
	mux.Handle("POST /api/strategies/optimize", auth(h.optimize))
	mux.Handle("POST /api/strategies/check", auth(h.checkRun))
	mux.Handle("GET /api/strategies", auth(h.list))
	mux.Handle("GET /api/strategies/{id}", auth(h.get))
	mux.Handle("DELETE /api/strategies/{id}", auth(h.delete))
	mux.Handle("POST /api/strategies/{id}/publish", auth(h.publish))
	mux.Handle("POST /api/strategies/{id}/star", auth(h.star))
	mux.Handle("POST /api/strategies/{id}/copy", auth(h.copy))
	mux.Handle("PUT /api/strategies/{id}/watch", auth(h.watch))
	mux.Handle("DELETE /api/strategies/{id}/watch", auth(h.unwatch))
	mux.Handle("POST /api/strategy-scans", auth(h.startScan))
	mux.Handle("GET /api/strategy-scans", auth(h.latestScan))
	mux.Handle("GET /api/strategy-scans/{id}", auth(h.getScan))
	mux.Handle("DELETE /api/strategy-scans/{id}", auth(h.stopScan))
}

// closed fetches the spec's last Bars closed candles: signals never read the
// bar still open. The last one returned has often closed already (a stock out
// of hours, a halted pair), and then it counts.
func (h *handler) closed(ctx context.Context, s Spec) ([]market.Candle, error) {
	candles, err := h.d.Market.Candles(ctx, s.Symbol, s.Interval, min(s.Bars+1, 3000))
	if err != nil {
		return nil, err
	}
	now, sec := time.Now().Unix(), market.BarSeconds(s.Interval)
	for len(candles) > 0 && candles[len(candles)-1].T+sec > now {
		candles = candles[:len(candles)-1]
	}
	return candles[max(0, len(candles)-s.Bars):], nil
}

// bars are the spec's closed candles, and the other bars its rules read.
func (h *handler) bars(ctx context.Context, s Spec) ([]market.Candle, Others, error) {
	closed, err := h.closed(ctx, s)
	if err != nil {
		return nil, nil, err
	}
	others, err := LoadOthers(ctx, h.d, s, closed)
	return closed, others, err
}

// run fetches the spec's closed candles and backtests them; perp is nil for the plain engine.
func (h *handler) run(ctx context.Context, s Spec, perp *PerpOptions) (Result, error) {
	candles, others, err := h.bars(ctx, s)
	if err != nil {
		return Result{}, err
	}
	engine := func(s Spec, _ []int) (Result, error) { return BacktestWith(s, candles, others) }
	if perp != nil {
		if engine, err = h.perpEngine(ctx, s.Symbol, s.Interval, candles, others, *perp); err != nil {
			return Result{}, err
		}
	}
	res, err := engine(s, leverageLevels)
	if err != nil {
		return Result{}, &app.BadRequest{Msg: err.Error()}
	}
	return res, nil
}

// runBefore is run on the spec's bars that opened before end, an in-sample
// window that never overlaps the live forward from end (the built-ins). A
// built-in is served from its commit, which can be hours before its date: until
// then its window ends with the last closed bar.
func (h *handler) runBefore(ctx context.Context, s Spec, end time.Time) (Result, error) {
	sec := market.BarSeconds(s.Interval)
	if open := time.Unix(time.Now().Unix()/sec*sec, 0); open.Before(end) {
		end = open
	}
	candles, err := h.d.Market.CandlesBefore(ctx, s.Symbol, s.Interval, end, s.Bars)
	if err != nil {
		return Result{}, err
	}
	others, err := LoadOthers(ctx, h.d, s, candles)
	if err != nil {
		return Result{}, err
	}
	res, err := BacktestWith(s, candles, others)
	if err != nil {
		return Result{}, &app.BadRequest{Msg: err.Error()}
	}
	return res, nil
}

// specOf reads the {spec, perp?} body of /backtest and /optimize and
// validates both; on false it has written the 400.
func specOf(w http.ResponseWriter, r *http.Request) (Spec, *PerpOptions, bool) {
	var req struct {
		Spec *Spec        `json:"spec"`
		Perp *PerpOptions `json:"perp"`
	}
	err := httpx.Decode(w, r, &req)
	return validSpec(w, err, req.Spec, req.Perp)
}

// validSpec validates a decoded body's spec and perp; on false it has written the 400.
func validSpec(w http.ResponseWriter, err error, s *Spec, perp *PerpOptions) (Spec, *PerpOptions, bool) {
	if err == nil && s == nil {
		err = errors.New("spec is required.")
	}
	if err == nil {
		err = s.Validate()
	}
	if err == nil && perp != nil {
		err = perp.on(s.Symbol)
	}
	if err != nil {
		httpx.Error(w, http.StatusBadRequest, "bad_request", err.Error())
		return Spec{}, nil, false
	}
	return *s, perp, true
}

func (h *handler) backtest(w http.ResponseWriter, r *http.Request) {
	s, perp, ok := specOf(w, r)
	if !ok {
		return
	}
	res, err := h.run(r.Context(), s, perp)
	if err != nil {
		app.WriteError(w, err)
		return
	}
	httpx.JSON(w, http.StatusOK, res)
}

// OptimizeCell is one stop/target pair's backtest (contract OptimizeCell).
type OptimizeCell struct {
	StopLossPct    *float64 `json:"stopLossPct"` // nil = none
	TakeProfitPct  *float64 `json:"takeProfitPct"`
	Sharpe         float64  `json:"sharpe"`
	TotalReturnPct float64  `json:"totalReturnPct"`
	MaxDrawdownPct float64  `json:"maxDrawdownPct"`
	Trades         int      `json:"trades"`
	Liquidations   int      `json:"liquidations,omitempty"` // under perp rules
}

var (
	gridStops   = []float64{1, 2, 3, 5, 8}
	gridTargets = []float64{2, 4, 6, 10, 15}
)

const (
	maxBest       = 3
	minBestTrades = 5
)

// optimize backtests the spec as sent and over the 5×5 stop × target grid,
// all on one candle fetch and under perp's rules when it names some: free, not saved.
func (h *handler) optimize(w http.ResponseWriter, r *http.Request) {
	s, perp, ok := specOf(w, r)
	if !ok {
		return
	}
	candles, others, err := h.bars(r.Context(), s)
	engine := func(s Spec, _ []int) (Result, error) { return BacktestWith(s, candles, others) }
	if err == nil && perp != nil {
		engine, err = h.perpEngine(r.Context(), s.Symbol, s.Interval, candles, others, *perp)
	}
	if err != nil {
		app.WriteError(w, err)
		return
	}
	cell := func(s Spec) (OptimizeCell, error) {
		res, err := engine(s, nil)
		m := res.Metrics
		c := OptimizeCell{Sharpe: m.Sharpe, TotalReturnPct: m.TotalReturnPct, MaxDrawdownPct: m.MaxDrawdownPct, Trades: m.Trades}
		if res.Perp != nil {
			c.MaxDrawdownPct, c.Liquidations = res.Perp.WorstDrawdownPct, res.Perp.Liquidations
		}
		if s.StopLossPct > 0 {
			c.StopLossPct = num(s.StopLossPct)
		}
		if s.TakeProfitPct > 0 {
			c.TakeProfitPct = num(s.TakeProfitPct)
		}
		return c, err
	}
	current, err := cell(s)
	if err != nil { // not enough history; the grid shares the warm-up, so it would fail too
		app.WriteError(w, &app.BadRequest{Msg: err.Error()})
		return
	}
	grid := make([]OptimizeCell, 0, len(gridStops)*len(gridTargets))
	for _, stop := range gridStops {
		for _, target := range gridTargets {
			t := s
			t.StopLossPct, t.TakeProfitPct = stop, target
			c, _ := cell(t)
			grid = append(grid, c)
		}
	}
	// ponytail: best of 25 tries on the same history is in-sample; the UI says so.
	best := slices.DeleteFunc(slices.Clone(grid), func(c OptimizeCell) bool { return c.Trades < minBestTrades })
	slices.SortStableFunc(best, func(a, b OptimizeCell) int { return cmp.Compare(b.Sharpe, a.Sharpe) })
	httpx.JSON(w, http.StatusOK, map[string]any{"grid": grid, "best": best[:min(len(best), maxBest)], "current": current})
}

// generated is what the model returns for a strategy idea, and for a pasted
// script with what it found in it.
type generated struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	Spec        Spec   `json:"spec"`

	Signals     []scriptSignal `json:"signals,omitempty"`
	Left        []string       `json:"left,omitempty"`
	Unsupported string         `json:"unsupported,omitempty"` // why the script has no rules here
}

func (h *handler) generate(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Prompt   string `json:"prompt"`
		Script   string `json:"script"` // a chart script's source, instead of prompt
		Symbol   string `json:"symbol"`
		Interval string `json:"interval"`
	}
	if err := httpx.DecodeLimit(w, r, &req, maxScriptBody); err != nil {
		httpx.Error(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	prompt := strings.TrimSpace(req.Prompt)
	var script string
	var src *Imported // nil when the trader described an idea
	if strings.TrimSpace(req.Script) != "" {
		var err error
		if prompt != "" {
			err = errors.New("Send an idea or a script, not both.")
		} else {
			script, src, err = readScript(req.Script)
		}
		if err != nil {
			httpx.Error(w, http.StatusBadRequest, "bad_request", err.Error())
			return
		}
		prompt = src.line()
	} else if n := utf8.RuneCountInString(prompt); n < 5 || n > 1000 || strings.ContainsRune(prompt, 0) { // Postgres rejects NUL
		httpx.Error(w, http.StatusBadRequest, "bad_request", "prompt must be 5..1000 characters.")
		return
	}
	symbol, interval := "BTC", "4h"
	if req.Symbol != "" {
		info, ok := market.Lookup(req.Symbol)
		if !ok {
			httpx.Error(w, http.StatusBadRequest, "bad_request", "Unknown symbol.")
			return
		}
		symbol = info.Symbol
	}
	if req.Interval != "" {
		if !market.ValidInterval(req.Interval) {
			httpx.Error(w, http.StatusBadRequest, "bad_request", "interval must be one of 15m, 1h, 4h, 1d.")
			return
		}
		interval = req.Interval
	}

	ctx, uid := r.Context(), httpx.UserID(r.Context())
	credits, err := h.d.Usage.Spend(ctx, uid, usage.CostStrategy)
	if err != nil {
		app.WriteError(w, err)
		return
	}
	system, ask := designSystem, designPrompt(prompt, symbol, interval)
	if src != nil {
		system, ask = importSystem[src.Language], importPrompt(src, script, symbol, interval)
	}
	var g generated
	if err := h.d.LLM.CompleteJSON(ctx, system, ask, llm.Medium, &g); err != nil {
		if ctx.Err() == nil { // nothing usable came back; a client that hung up still pays
			h.d.Usage.Refund(ctx, uid, usage.CostStrategy)
		}
		app.WriteError(w, err)
		return
	}
	res, err := h.check(ctx, &g, symbol, interval, script)
	var bad *app.BadRequest
	var stop *unusable
	if errors.As(err, &bad) && !errors.As(err, &stop) {
		// One repair round: show the model its spec and the validation error.
		prev, _ := json.Marshal(g)
		ask += fmt.Sprintf("\n\nYour previous reply was:\n%s\nIt was rejected: %s\nReply with the corrected JSON object only.", prev, bad.Msg)
		g = generated{}
		if err := h.d.LLM.CompleteJSON(ctx, system, ask, llm.Medium, &g); err != nil {
			app.WriteError(w, err)
			return
		}
		if res, err = h.check(ctx, &g, symbol, interval, script); errors.As(err, &bad) && !errors.As(err, &stop) {
			err = fmt.Errorf("%w: strategy spec still invalid after retry: %s", llm.ErrUpstream, bad.Msg)
		}
	}
	if err != nil {
		if stop != nil && ctx.Err() == nil { // a script with no strategy in it: nothing usable came back either
			h.d.Usage.Refund(ctx, uid, usage.CostStrategy)
		}
		app.WriteError(w, err)
		return
	}

	if src != nil {
		src.notes(g, script)
	}
	s := Strategy{Name: g.Name, Description: g.Description, Prompt: prompt, Spec: g.Spec, Result: res, ShortSample: shortSample(res.Metrics), Imported: src}
	s.Explanation = h.explain(ctx, s)
	err = h.d.DB.QueryRow(ctx, `
		insert into strategies (user_id, name, description, prompt, spec, metrics, equity, benchmark, trades, explanation, imported)
		values ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11)
		returning id, created_at, (select name from users where id = $1)`,
		uid, s.Name, s.Description, s.Prompt, s.Spec, s.Metrics, s.Equity, s.Benchmark, s.Trades, s.Explanation, s.Imported,
	).Scan(&s.ID, &s.CreatedAt, &s.Author)
	if err != nil {
		app.WriteError(w, err)
		return
	}
	s.Community = &CommunityInfo{Owner: s.Author, Mine: true}
	s.Forward = h.forward(ctx, s) // saved just now: nothing to run or fetch yet
	s.Signal = h.signal(ctx, s.Spec)
	httpx.JSON(w, http.StatusCreated, map[string]any{"strategy": s, "credits": credits})
}

// check fills what the model left out from the user's selected market,
// validates, and backtests. Spec problems come back as *app.BadRequest; for a
// pasted script (script != ""), what no second try can fix as *unusable.
func (h *handler) check(ctx context.Context, g *generated, symbol, interval, script string) (Result, error) {
	if script != "" {
		if strings.TrimSpace(g.Unsupported) != "" {
			return Result{}, refused(g.Unsupported)
		}
		g.Spec.Symbol, g.Spec.Interval = symbol, interval // the trader's market, whatever the script or an example names
	}
	g.Name = clip(cmp.Or(strings.TrimSpace(plain(g.Name)), strings.TrimSpace(plain(g.Spec.Name)), "AI strategy"), 80)
	g.Description = clip(strings.TrimSpace(plain(g.Description)), 500)
	if script != "" && quotes(g.Description, script) {
		g.Description = "Rules read from a pasted script."
	}
	if script != "" && quotes(g.Name, script) {
		g.Name = "Imported strategy"
	}
	g.Spec.Name = g.Name
	g.Spec.Symbol = cmp.Or(g.Spec.Symbol, symbol)
	g.Spec.Interval = cmp.Or(g.Spec.Interval, interval)
	g.Spec.Bars = max(g.Spec.Bars, barsFloor[g.Spec.Interval])
	err := g.Spec.Validate()
	if err == nil && script != "" {
		err = g.checkSignals()
	}
	if err != nil {
		return Result{}, &app.BadRequest{Msg: err.Error()}
	}
	res, err := h.run(ctx, g.Spec, nil)
	var short *app.BadRequest
	if script != "" && errors.As(err, &short) {
		// A valid spec the market is too young for. Asking the model again
		// would only change the script's own periods.
		err = &unusable{fmt.Sprintf("The script reads fine, but %s has too little %s history for it (%s). Pick a shorter interval or another market.", symbol, interval, short.Msg)}
	}
	return res, err
}

// explain asks for a short reading of the computed metrics; a failure falls
// back to a plain Go summary rather than failing the request.
func (h *handler) explain(ctx context.Context, s Strategy) string {
	facts, _ := json.Marshal(map[string]any{"name": s.Name, "description": s.Description, "spec": s.Spec,
		"metrics": s.Metrics, "windowDays": (s.Metrics.EndT - s.Metrics.StartT) / 86400})
	text, err := h.d.LLM.Complete(ctx, explainSystem, string(facts), llm.Low)
	if text = strings.TrimSpace(text); err != nil || text == "" {
		slog.Warn("strategy explanation failed", "err", err)
		return fallbackExplanation(s)
	}
	return text
}

func fallbackExplanation(s Strategy) string {
	m := s.Metrics
	days := (m.EndT - m.StartT) / 86400
	text := fmt.Sprintf("Over the last %d days of %s %s bars this strategy returned %+.1f%% against %+.1f%% for buy-and-hold, "+
		"with a %.1f%% maximum drawdown and a Sharpe ratio of %.2f across %d trades.",
		days, s.Spec.Symbol, s.Spec.Interval, m.TotalReturnPct, m.BuyHoldReturnPct, m.MaxDrawdownPct, m.Sharpe, m.Trades)
	if m.Trades < 30 {
		text += " That is a small sample, so treat the result as anecdotal."
	}
	return text + " It is one historical window; past results do not predict future ones."
}

func (h *handler) list(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	var list []Strategy
	var err error
	switch r.URL.Query().Get("scope") {
	case "top":
		list, err = h.labs.get(ctx, h.runBefore)
		list = slices.Clone(list) // the cache's own rows stay without a forward
	case "", "mine":
		list, err = h.mine(ctx, httpx.UserID(ctx))
	case "community":
		list, err = h.community(ctx, httpx.UserID(ctx))
	default:
		httpx.Error(w, http.StatusBadRequest, "bad_request", "scope must be mine, top or community.")
		return
	}
	if err != nil {
		app.WriteError(w, err)
		return
	}
	_, done, accepted := h.d.Tasks.Begin("strategy_forward", ctx)
	if !accepted {
		httpx.Error(w, http.StatusServiceUnavailable, "unavailable", "Server is stopping.")
		return
	}
	workersDone := h.forwards(ctx, list)
	go func() { defer done(); <-workersDone }()
	out := make([]Summary, len(list))
	for i, s := range list {
		out[i] = summarize(s)
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"strategies": out})
}

// selectStrategy reads saved strategies as user $1 sees them: with their
// community counts, and copiedFrom only while its source is visible to $1.
// ponytail: counts are correlated subqueries per row (≤ 100 rows a page; autopilots has no strategy_id index).
var selectStrategy = `
	select s.id, s.name, s.description, u.name, s.prompt, s.spec, s.metrics, s.equity, s.benchmark, s.trades,
		s.explanation, s.created_at, s.published_at, s.user_id = $1, k.stars, k.starred, k.copies, k.deploys, src.id, src.name, src.owner, s.imported
	from strategies s join users u on u.id = s.user_id
	cross join lateral (select
		(select count(*) from strategy_stars where strategy_id = s.id) stars,
		exists (select 1 from strategy_stars where strategy_id = s.id and user_id = $1) starred,
		(select count(*) from strategies where copied_from = s.id) copies,
		(select count(distinct a.user_id) from autopilots a
		 where a.strategy_id = s.id::text or a.strategy_id in (select id::text from strategies where copied_from = s.id)) deploys) k
	left join lateral (select c.id, c.name, cu.name owner from strategies c join users cu on cu.id = c.user_id
		where c.id = s.copied_from and ` + visible("c", "cu") + `) src on true`

// ponytail: "mine" loads full rows (≤ 400-point curves) to build sparklines; cap at 100.
func (h *handler) mine(ctx context.Context, uid string) ([]Strategy, error) {
	rows, err := h.d.DB.Query(ctx, selectStrategy+" where s.user_id = $1 order by s.created_at desc limit 100", uid)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Strategy
	for rows.Next() {
		var s Strategy
		if err := scan(rows, &s); err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

func scan(row interface{ Scan(...any) error }, s *Strategy) error {
	c := &CommunityInfo{}
	var srcID, srcName, srcOwner *string
	err := row.Scan(&s.ID, &s.Name, &s.Description, &s.Author, &s.Prompt, &s.Spec, &s.Metrics, &s.Equity,
		&s.Benchmark, &s.Trades, &s.Explanation, &s.CreatedAt, &c.PublishedAt, &c.Mine, &c.Stars, &c.Starred, &c.Copies, &c.Deploys,
		&srcID, &srcName, &srcOwner, &s.Imported)
	c.Published, c.Owner = c.PublishedAt != nil, s.Author
	if c.CopiedFrom = labsSource(*s); srcID != nil {
		c.CopiedFrom = &Source{ID: *srcID, Name: *srcName, Owner: *srcOwner}
	}
	s.Community = c
	if !c.Mine {
		s.Prompt, s.Imported = "", nil // another user's own words stay private; copies carry the rules, not the ask
	}
	// ponytail: rows saved before the 90-day rule annualized short windows, and
	// before the null win rate stored 0 for no trades (older ones also lack
	// sortino, volatilityAnnPct, calmar, feesPct: absent / null on read);
	// fixed on read, no backfill.
	// A quote-feed row saved before its session annualization is re-annualized
	// (sessionMetrics); its annualized return then already follows the rule.
	sessionMetrics(&s.Metrics, s.Spec.Interval, s.Spec.Symbol)
	if s.Metrics.BarsPerYear == nil && windowDays(s.Metrics.Bars, s.Spec.Interval) < market.MinAnnualizeDays {
		s.Metrics.AnnualizedReturnPct, s.Metrics.Calmar = nil, nil
	}
	if s.Metrics.Trades == 0 {
		s.Metrics.WinRatePct = nil
	}
	s.ShortSample = shortSample(s.Metrics)
	return err
}

func (h *handler) get(w http.ResponseWriter, r *http.Request) {
	ctx, id := r.Context(), r.PathValue("id")
	if !isUUID(id) {
		app.WriteError(w, app.ErrNotFound)
		return
	}
	if slices.ContainsFunc(labs, func(l labsStrategy) bool { return nameID(l.spec.Name) == id }) {
		list, err := h.labs.get(ctx, h.runBefore)
		if err != nil {
			app.WriteError(w, err)
			return
		}
		i := slices.IndexFunc(list, func(s Strategy) bool { return s.ID == id })
		if i < 0 { // left out: its own market is down
			app.WriteError(w, market.ErrUpstream)
			return
		}
		s := list[i]
		s.Forward = h.forward(ctx, s)
		h.stands(ctx, httpx.UserID(ctx), &s)
		httpx.JSON(w, http.StatusOK, map[string]any{"strategy": s})
		return
	}
	s, err := h.load(ctx, httpx.UserID(ctx), id, visible("s", "u")) // own, or published (read-only for others)
	if err != nil {
		app.WriteError(w, err)
		return
	}
	s.Forward = h.forward(ctx, s)
	h.stands(ctx, httpx.UserID(ctx), &s)
	httpx.JSON(w, http.StatusOK, map[string]any{"strategy": s})
}

// Find returns the user's saved strategy id or the built-in with that id
// (its definition only: Result is left empty, the backtest lives in the
// labs cache); anything else is app.ErrNotFound.
func Find(ctx context.Context, d *app.Deps, userID, id string) (Strategy, error) {
	if !isUUID(id) {
		return Strategy{}, app.ErrNotFound
	}
	if i := slices.IndexFunc(labs, func(l labsStrategy) bool { return nameID(l.spec.Name) == id }); i >= 0 {
		l := labs[i]
		return Strategy{ID: id, Name: l.spec.Name, Description: l.description, Author: labsAuthor, Prompt: l.description,
			Spec: l.spec, CreatedAt: labsSince(l.spec.Name)}, nil
	}
	var s Strategy
	err := scan(d.DB.QueryRow(ctx, selectStrategy+" where s.id = $2 and s.user_id = $1", userID, id), &s)
	if errors.Is(err, pgx.ErrNoRows) {
		return Strategy{}, app.ErrNotFound
	}
	return s, err
}

func (h *handler) delete(w http.ResponseWriter, r *http.Request) {
	ctx, id := r.Context(), r.PathValue("id")
	if !isUUID(id) {
		app.WriteError(w, app.ErrNotFound)
		return
	}
	tag, err := h.d.DB.Exec(ctx, "delete from strategies where id = $1 and user_id = $2", id, httpx.UserID(ctx))
	if err != nil {
		app.WriteError(w, err)
		return
	}
	if tag.RowsAffected() == 0 {
		app.WriteError(w, app.ErrNotFound)
		return
	}
	if _, err := h.d.DB.Exec(ctx, "delete from strategy_watches where strategy_id = $1", id); err != nil { // anyone's: its page is gone
		app.WriteError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// isUUID keeps malformed ids from reaching Postgres as a 500.
func isUUID(s string) bool {
	var u pgtype.UUID
	return len(s) == 36 && u.Scan(s) == nil
}

func clip(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	return string([]rune(s)[:n])
}
