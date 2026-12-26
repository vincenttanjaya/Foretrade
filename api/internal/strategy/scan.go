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
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/vincenttanjaya/Foretrade/api/internal/app"
	"github.com/vincenttanjaya/Foretrade/api/internal/httpx"
	"github.com/vincenttanjaya/Foretrade/api/internal/market"
)

// "Scan a strategy": where one strategy's rules stand now on every market of a
// group, and how the same rules did there. It runs in the background, since a
// group of stocks takes a minute of upstream budget, and what it has read so
// far is on the row.

const (
	scanWorkers = 4 // at once, over everyone's scans
	scanBudget  = 8 * time.Minute
	scanStale   = 2 * time.Minute // without a beat: interrupted
	scanTimeout = 30 * time.Second
	maxScanMine = 60
	maxScans    = 10  // kept per user
	maxScanBars = 150 // markets whose bars are kept
)

var scanGroups = []string{"us", "asia", "crypto", "mine"}

// Scan is a strategy's rules over a group of markets (contract StrategyScan).
type Scan struct {
	ID         string       `json:"id"`
	StrategyID string       `json:"strategyId"`
	Name       string       `json:"name"`
	Interval   string       `json:"interval"`
	Group      string       `json:"group"`
	Status     string       `json:"status"` // running | done | stopped (cancelled, or interrupted by a restart)
	Total      int          `json:"total"`
	Rows       []ScanRow    `json:"rows"` // long, short, then flat; the newest signal first
	Failed     []ScanFailed `json:"failed"`
	Chance     *ScanChance  `json:"chance"` // nil while it runs, with too few trades to tell, and for scans from before it was measured
	Read       []string     `json:"read"`   // what it comes to, in plain sentences; empty while it runs
	CreatedAt  time.Time    `json:"createdAt"`
	FinishedAt *time.Time   `json:"finishedAt"`
}

// ScanRow is one market: where the rules stand on its last closed bar, and
// what they did there over the spec's bars.
type ScanRow struct {
	Symbol string  `json:"symbol"`
	Name   string  `json:"name"`
	Signal         // side, since, asOf
	Price  float64 `json:"price"` // that bar's close
	// MovePct is how far price went the signal's way since it was given; nil when flat, or given on the last bar.
	MovePct          *float64 `json:"movePct"`
	TotalReturnPct   float64  `json:"totalReturnPct"`
	BuyHoldReturnPct float64  `json:"buyHoldReturnPct"`
	MaxDrawdownPct   float64  `json:"maxDrawdownPct"`
	WinRatePct       *float64 `json:"winRatePct"`
	Trades           int      `json:"trades"`
	ShortSample      bool     `json:"shortSample"`
	// BetterThanPct is the share of the same trades at random dates it did better than; nil when they are too few to tell.
	BetterThanPct *float64 `json:"betterThanPct"`
	Watching      bool     `json:"watching"` // the user hears when this one changes
}

// ScanFailed is a market that could not be read, and why.
type ScanFailed struct {
	Symbol string `json:"symbol"`
	Reason string `json:"reason"`
}

// scanner is what the scans of this process share.
type scanner struct {
	once  sync.Once
	slots chan struct{}
	pace  *bucket // of Hyperliquid's weight
	mu    sync.Mutex
	bars  map[string]keptBars
}

type keptBars struct {
	closed []market.Candle
	asked  int       // how many were asked for
	until  time.Time // the close of the bar after them
}

func (s *scanner) init() {
	s.once.Do(func() {
		s.slots, s.bars = make(chan struct{}, scanWorkers), map[string]keptBars{}
		// Hyperliquid allows 1,200 weight a minute from one address, and the rest of the app
		// lives on it too. The other venues' candles cost next to nothing.
		s.pace = newBucket(400, 500)
	})
}

// bucket paces upstream weight: burst at once, then perMinute.
type bucket struct {
	mu        sync.Mutex
	have      float64
	burst     float64
	perMinute float64
	at        time.Time
}

func newBucket(burst, perMinute float64) *bucket {
	return &bucket{have: burst, burst: burst, perMinute: perMinute, at: time.Now()}
}

// take waits until weight may be spent. Spending ahead keeps the callers in
// order; one that gives up gets its weight back, or a stopped scan would leave
// the next one waiting for reads that never happened.
func (b *bucket) take(ctx context.Context, weight float64) error {
	b.mu.Lock()
	now := time.Now()
	b.have = min(b.have+now.Sub(b.at).Minutes()*b.perMinute, b.burst) - weight
	b.at = now
	wait := time.Duration(-b.have / b.perMinute * float64(time.Minute))
	b.mu.Unlock()
	if wait <= 0 {
		return nil
	}
	t := time.NewTimer(wait)
	defer t.Stop()
	select {
	case <-t.C:
		return nil
	case <-ctx.Done():
		b.mu.Lock()
		b.have = min(b.have+weight, b.burst)
		b.mu.Unlock()
		return ctx.Err()
	}
}

// weight is what reading bars of a market costs there: 20 a page of 1,000 and 1
// per 60 of its bars. One bar more than asked for is read, the one still open.
func weight(bars int) float64 { return float64((bars+1000)/1000) * 40 }

// admit waits for a turn to read bars of symbol from a venue that counts weight.
func (s *scanner) admit(ctx context.Context, symbol string, bars int) error {
	if info, _ := market.Lookup(symbol); info.Venue != "hyperliquid" {
		return nil
	}
	return s.pace.take(ctx, weight(bars))
}

// scanBars is h.closed for a scan: bars it has read stay good until the next
// one closes, and a venue that counts weight is asked slowly.
func (h *handler) scanBars(ctx context.Context, s Spec) ([]market.Candle, error) {
	key := s.Symbol + "/" + s.Interval
	h.scans.mu.Lock()
	k, ok := h.scans.bars[key]
	h.scans.mu.Unlock()
	if ok && time.Now().Before(k.until) && (len(k.closed) >= s.Bars || k.asked >= s.Bars) { // asked: a young market has no more
		return k.closed[max(0, len(k.closed)-s.Bars):], nil
	}
	if err := h.scans.admit(ctx, s.Symbol, s.Bars); err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, scanTimeout)
	defer cancel()
	closed, err := h.closed(ctx, s)
	if err != nil {
		return nil, err
	}
	sec := market.BarSeconds(s.Interval)
	h.scans.mu.Lock()
	defer h.scans.mu.Unlock()
	if len(h.scans.bars) >= maxScanBars { // ponytail: drops the one that ends first, a linear look per read
		oldest := ""
		for k, v := range h.scans.bars {
			if oldest == "" || v.until.Before(h.scans.bars[oldest].until) {
				oldest = k
			}
		}
		delete(h.scans.bars, oldest)
	}
	h.scans.bars[key] = keptBars{closed, s.Bars, time.Unix((time.Now().Unix()/sec+1)*sec, 0).Add(watchLate)}
	return closed, nil
}

// scanOthers is LoadOthers at a scan's pace. A market every row reads, such as
// a benchmark, is paid for once: the market client keeps its bars.
func (h *handler) scanOthers(ctx context.Context, s Spec, closed []market.Candle, shared *sync.Map) (Others, error) {
	return loadOthers(ctx, h.d, s, closed, func(symbol string, bars int) error {
		if _, paid := shared.LoadOrStore(symbol, true); paid && symbol != s.Symbol {
			return nil
		}
		return h.scans.admit(ctx, symbol, bars)
	})
}

// scanRow reads s on its market's last closed bar.
func scanRow(s Spec, closed []market.Candle, o Others) (ScanRow, error) {
	res, err := BacktestWith(s, closed, o)
	if err != nil {
		return ScanRow{}, err
	}
	info, _ := market.Lookup(s.Symbol)
	m, last := res.Metrics, closed[len(closed)-1]
	row := ScanRow{Symbol: s.Symbol, Name: info.Name, Signal: *signalFrom(res, s, closed, o), Price: last.C,
		TotalReturnPct: m.TotalReturnPct, BuyHoldReturnPct: m.BuyHoldReturnPct, MaxDrawdownPct: m.MaxDrawdownPct,
		WinRatePct: m.WinRatePct, Trades: m.Trades, ShortSample: shortSample(m)}
	if n := len(res.Trades); n > 0 && res.Trades[n-1].Reason == "end" && res.Trades[n-1].Side == row.Side {
		move := (last.C/res.Trades[n-1].Entry - 1) * 100
		if row.Side == "short" {
			move = -move
		}
		row.MovePct = num(round2(move))
	}
	return row, nil
}

// scanSymbols are the group's markets: perps only for the stock groups, which
// is what can be traded both ways and around the clock.
func (h *handler) scanSymbols(ctx context.Context, uid, group string) ([]string, error) {
	var out []string
	if group != "mine" {
		for _, a := range market.Universe {
			stock := a.Perp() && !a.QuoteFeed() && a.Listing != nil && a.Listing.Region == group
			if stock || group == "crypto" && a.Class == market.Crypto {
				out = append(out, a.Symbol)
			}
		}
		return out, nil
	}
	rows, _ := h.d.DB.Query(ctx, `select symbol from (
			select symbol, 0 o from positions where user_id = $1
			union all select spec->>'symbol', 1 from autopilots where user_id = $1 and status = 'running'
			union all select coalesce(nullif(symbol, ''), spec->>'symbol'), 2 from strategy_watches where user_id = $1
			union all select symbol, 3 from alerts where user_id = $1 and status = 'active'
			union all select spec->>'symbol', 4 from strategies where user_id = $1) x
		where symbol is not null group by symbol order by min(o), symbol`, uid)
	mine, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return nil, err
	}
	for _, symbol := range mine {
		if a, ok := market.Lookup(symbol); ok && !slices.Contains(out, a.Symbol) && len(out) < maxScanMine {
			out = append(out, a.Symbol)
		}
	}
	return out, nil
}

// openable is a strategy the user may read: their own, a built-in, or a published one.
func (h *handler) openable(ctx context.Context, uid, id string) (Strategy, error) {
	s, err := Find(ctx, h.d, uid, id)
	if errors.Is(err, app.ErrNotFound) && isUUID(id) {
		s, err = h.load(ctx, uid, id, visible("s", "u"))
	}
	return s, err
}

// startScan is POST /api/strategy-scans.
func (h *handler) startScan(w http.ResponseWriter, r *http.Request) {
	ctx, uid := r.Context(), httpx.UserID(r.Context())
	var req struct {
		StrategyID string `json:"strategyId"`
		Group      string `json:"group"`
	}
	if err := httpx.Decode(w, r, &req); err != nil {
		httpx.Error(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	if !slices.Contains(scanGroups, req.Group) {
		httpx.Error(w, http.StatusBadRequest, "bad_request", "group must be us, asia, crypto or mine.")
		return
	}
	s, err := h.openable(ctx, uid, req.StrategyID)
	if err != nil {
		app.WriteError(w, err)
		return
	}
	symbols, err := h.scanSymbols(ctx, uid, req.Group)
	if err == nil && len(symbols) == 0 {
		err = &app.BadRequest{Msg: "You have no symbols yet: open a position, set an alert or save a strategy first."}
	}
	if err != nil {
		app.WriteError(w, err)
		return
	}
	// Registered before the row exists: a server that is stopping leaves none behind.
	work, done, ok := h.d.Tasks.Begin("strategy_scan", ctx)
	if !ok {
		httpx.Error(w, http.StatusServiceUnavailable, "unavailable", "Server is stopping.")
		return
	}
	id, err := h.newScan(ctx, uid, s, req.Group, len(symbols))
	if err != nil {
		done()
		app.WriteError(w, err)
		return
	}
	go func() { defer done(); h.scan(work, id, s.Spec, symbols) }()
	scan, err := h.readScan(ctx, uid, "s.id = $2", id)
	if err != nil {
		app.WriteError(w, err)
		return
	}
	httpx.JSON(w, http.StatusAccepted, map[string]any{"scan": scan})
}

// newScan records a scan that is about to run: one at a time per user, and
// only their newest are kept.
func (h *handler) newScan(ctx context.Context, uid string, s Strategy, group string, total int) (id string, err error) {
	err = pgx.BeginFunc(ctx, h.d.DB, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `update strategy_scans set status = 'stopped', finished_at = now()
			where user_id = $1 and status = 'running' and beat_at < now() - make_interval(secs => $2)`, uid, scanStale.Seconds()); err != nil {
			return err
		}
		if err := tx.QueryRow(ctx, `insert into strategy_scans (user_id, strategy_id, name, spec, market_group, total) values ($1, $2, $3, $4, $5, $6) returning id`,
			uid, s.ID, clip(s.Name, 80), s.Spec, group, total).Scan(&id); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `delete from strategy_scans where user_id = $1 and id not in
			(select id from strategy_scans where user_id = $1 order by created_at desc, id limit $2)`, uid, maxScans)
		return err
	})
	var pg *pgconn.PgError
	if errors.As(err, &pg) && pg.ConstraintName == "strategy_scans_running" {
		err = &app.Conflict{Msg: "A scan is still running. Wait for it, or stop it first."}
	}
	return id, err
}

// scan reads every market and writes each to the row as it comes. It ends
// early when the row is no longer running: the user stopped it or it is gone.
func (h *handler) scan(ctx context.Context, id string, s Spec, symbols []string) {
	h.scans.init()
	work, cancel := context.WithTimeout(ctx, scanBudget)
	defer cancel()
	add := func(column string, value any) {
		b, err := json.Marshal([]any{value})
		if err == nil {
			tag, e := h.d.DB.Exec(ctx, "update strategy_scans set "+column+" = "+column+" || $2::jsonb, beat_at = now() where id = $1 and status = 'running'", id, string(b))
			if err = e; e == nil && tag.RowsAffected() == 0 {
				cancel()
			}
		}
		if err != nil && ctx.Err() == nil {
			slog.Error("strategy scan", "scan", id, "err", err)
			cancel() // the row can't be written: nobody would see the rest
		}
	}
	go func() { // waiting for its turn is not being interrupted
		t := time.NewTicker(scanStale / 4)
		defer t.Stop()
		for {
			select {
			case <-work.Done():
				return
			case <-t.C:
				if tag, err := h.d.DB.Exec(work, "update strategy_scans set beat_at = now() where id = $1 and status = 'running'", id); err == nil && tag.RowsAffected() == 0 {
					cancel()
				}
			}
		}
	}()
	var wg sync.WaitGroup
	var shared sync.Map
	var luck scanLuck
	for _, symbol := range symbols {
		s := s
		s.Symbol = symbol
		wg.Go(func() {
			select {
			case h.scans.slots <- struct{}{}:
				defer func() { <-h.scans.slots }()
			case <-work.Done():
			}
			var row ScanRow
			closed, err := []market.Candle(nil), work.Err()
			if err == nil {
				closed, err = h.scanBars(work, s)
			}
			var others Others
			if err == nil {
				others, err = h.scanOthers(work, s, closed, &shared)
			}
			if err == nil {
				if row, err = scanRow(s, closed, others); err != nil {
					add("failed", ScanFailed{symbol, "Too little price history for these rules."})
					return
				}
				if done, err := h.checks.turn(work); err == nil { // else the scan was stopped: the row stands without it
					row.BetterThanPct, _ = luck.add(work, s, closed, others)
					done()
				}
				add("rows", row)
				return
			}
			if ctx.Err() != nil || errors.Is(work.Err(), context.Canceled) {
				return // stopped: what was not read is not a failure
			}
			slog.Warn("strategy scan", "symbol", symbol, "interval", s.Interval, "err", err)
			reason := "Its prices could not be read."
			if work.Err() != nil {
				reason = "Not reached: the scan ran out of time."
			}
			add("failed", ScanFailed{symbol, reason})
		})
	}
	wg.Wait()
	status := "done"
	if ctx.Err() != nil || errors.Is(work.Err(), context.Canceled) { // the server is going down, or the row could not be written
		status = "stopped"
	}
	end, stop := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer stop()
	if _, err := h.d.DB.Exec(end, "update strategy_scans set status = case when status = 'running' then $2 else status end, finished_at = coalesce(finished_at, now()), chance = $3 where id = $1", id, status, luck.chance()); err != nil {
		slog.Error("strategy scan", "scan", id, "err", err)
	}
}

// readScan is the user's newest scan that where picks; app.ErrNotFound without one.
func (h *handler) readScan(ctx context.Context, uid, where string, arg any) (*Scan, error) {
	var s Scan
	var spec Spec
	var watching []string
	var beat time.Time
	err := h.d.DB.QueryRow(ctx, `select s.id::text, s.strategy_id::text, s.name, s.spec, s.market_group, s.status, s.total, s.rows, s.failed, s.chance, s.created_at, s.finished_at, s.beat_at,
			array(select coalesce(nullif(w.symbol, ''), w.spec->>'symbol') from strategy_watches w where w.user_id = $1 and w.strategy_id = s.strategy_id)
		from strategy_scans s where s.user_id = $1 and `+where+` order by s.created_at desc limit 1`, uid, arg).
		Scan(&s.ID, &s.StrategyID, &s.Name, &spec, &s.Group, &s.Status, &s.Total, &s.Rows, &s.Failed, &s.Chance, &s.CreatedAt, &s.FinishedAt, &beat, &watching)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, app.ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	s.Interval = spec.Interval
	if s.Status == "running" && time.Since(beat) > scanStale {
		s.Status = "stopped"
	}
	for i := range s.Rows {
		s.Rows[i].Watching = slices.Contains(watching, s.Rows[i].Symbol)
	}
	order := map[string]int{"long": 0, "short": 1, "flat": 2}
	since := func(r ScanRow) int64 {
		if r.Since == nil {
			return 0
		}
		return r.Since.Unix()
	}
	slices.SortFunc(s.Rows, func(a, b ScanRow) int {
		return cmp.Or(cmp.Compare(order[a.Side], order[b.Side]), cmp.Compare(since(b), since(a)), cmp.Compare(a.Symbol, b.Symbol))
	})
	slices.SortFunc(s.Failed, func(a, b ScanFailed) int { return cmp.Compare(a.Symbol, b.Symbol) })
	s.Read = []string{}
	if s.Status != "running" {
		s.Read = s.read()
	}
	return &s, nil
}

// read says what a finished scan comes to: figures, and the caution they need.
func (s *Scan) read() []string {
	n := len(s.Rows)
	if n == 0 {
		return []string{"No market could be read."}
	}
	long, short, beat, traded, thin := 0, 0, 0, 0, 0
	for _, r := range s.Rows {
		switch r.Side {
		case "long":
			long++
		case "short":
			short++
		}
		if r.Trades == 0 {
			continue
		}
		traded++
		if r.TotalReturnPct > r.BuyHoldReturnPct {
			beat++
		}
		if r.ShortSample {
			thin++
		}
	}
	out := []string{fmt.Sprintf("Of %s, the rules are long on %d, short on %d and out of %d.", plural(n, "market"), long, short, n-long-short)}
	if traded > 0 {
		line := fmt.Sprintf("Over their past they beat buying and holding on %d of the %d they traded", beat, traded)
		if thin > 0 {
			line += fmt.Sprintf(", with a short record on %d", thin)
		}
		out = append(out, line+".")
	}
	if s.Chance != nil {
		return append(out, s.Chance.read()...)
	}
	if traded > 1 {
		out = append(out, fmt.Sprintf("With %d markets tried, the best one can look good by luck alone: expect less from it than its past shows.", traded))
	}
	return out
}

// getScan is GET /api/strategy-scans/{id}.
func (h *handler) getScan(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if !isUUID(id) {
		app.WriteError(w, app.ErrNotFound)
		return
	}
	scan, err := h.readScan(r.Context(), httpx.UserID(r.Context()), "s.id = $2", id)
	if err != nil {
		app.WriteError(w, err)
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"scan": scan})
}

// latestScan is GET /api/strategy-scans?strategyId=: the newest of that strategy, null without one.
func (h *handler) latestScan(w http.ResponseWriter, r *http.Request) {
	id := r.URL.Query().Get("strategyId")
	if !isUUID(id) {
		httpx.Error(w, http.StatusBadRequest, "bad_request", "strategyId is required.")
		return
	}
	scan, err := h.readScan(r.Context(), httpx.UserID(r.Context()), "s.strategy_id = $2", id)
	if err != nil && !errors.Is(err, app.ErrNotFound) {
		app.WriteError(w, err)
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"scan": scan})
}

// stopScan is DELETE /api/strategy-scans/{id}: what was read stays. Idempotent.
func (h *handler) stopScan(w http.ResponseWriter, r *http.Request) {
	ctx, id := r.Context(), r.PathValue("id")
	if !isUUID(id) {
		app.WriteError(w, app.ErrNotFound)
		return
	}
	if _, err := h.d.DB.Exec(ctx, "update strategy_scans set status = 'stopped', finished_at = now() where id = $1 and user_id = $2 and status = 'running'", id, httpx.UserID(ctx)); err != nil {
		app.WriteError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
