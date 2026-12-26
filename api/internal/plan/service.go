package plan

import (
	"cmp"
	"context"
	"log/slog"
	"math"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/vincenttanjaya/Foretrade/api/internal/market"
	"github.com/vincenttanjaya/Foretrade/api/internal/paper"
)

// Events tells when a company reports. NextEarnings answers nil when it
// doesn't know, and a zero At when it knows of no scheduled report.
type Events interface {
	NextEarnings(ctx context.Context, symbol string, now time.Time) (*Earnings, error)
}

// Service is the rules of every user and the paper engine's guard.
type Service struct {
	Events Events // set before serving; nil: every report date is unknown, and the check says so

	db     *pgxpool.Pool
	market *market.Client
	paper  *paper.Engine
	now    func() time.Time

	// What Prepare read from the network, for a check under the account lock.
	mu      sync.Mutex
	rho     map[[2]string]known[float64]
	reports map[string]known[*Earnings]
	resting map[string]time.Time // baselines that couldn't be worked out, until when they aren't tried
}

// baselineRest is how long a start-of-day equity that couldn't be worked out is left alone: the loss limits are looked at every few seconds.
const baselineRest = 30 * time.Second

type known[T any] struct {
	v  T
	ok bool
	at time.Time
}

// fresh is how long a correlation or a report date is used; a failed read is tried again sooner.
func (k known[T]) fresh(now time.Time) bool {
	return k.ok && now.Sub(k.at) < 6*time.Hour || !k.ok && now.Sub(k.at) < 5*time.Minute
}

// New is a service over the paper engine. The caller also sets it as the engine's Guard.
func New(db *pgxpool.Pool, m *market.Client, e *paper.Engine) *Service {
	return &Service{db: db, market: m, paper: e, now: func() time.Time { return time.Now().UTC().Truncate(time.Microsecond) },
		rho: map[[2]string]known[float64]{}, reports: map[string]known[*Earnings]{}, resting: map[string]time.Time{}}
}

// Rules are userID's rules in force now, in the order the check reports them.
func (s *Service) Rules(ctx context.Context, userID string) ([]Rule, error) {
	return rulesAt(ctx, s.db, userID, s.now())
}

// RiskFor is the share of the account a trade of userID may lose at its stop, in
// percent, and whose number that is: the one asked for, else their own rule, else 1.
func (s *Service) RiskFor(ctx context.Context, userID string, asked *float64) (pct float64, from string, err error) {
	if asked != nil {
		return *asked, "given", nil
	}
	rules, err := s.Rules(ctx, userID)
	if err != nil {
		return 0, "", err
	}
	if i := slices.IndexFunc(rules, func(r Rule) bool { return r.Key == RiskPerTrade }); i >= 0 {
		return rules[i].Value, "the user's own rule", nil
	}
	return 1, "assumed: 1% is a common starting point, not the user's own rule", nil
}

// Settings are userID's rules with the changes that wait and the suggestions.
func (s *Service) Settings(ctx context.Context, userID string) (Settings, error) {
	return settings(ctx, s.db, userID, s.now())
}

// Zone is where userID's day begins; UTC until they pick a time zone, or when that can't be read.
func (s *Service) Zone(ctx context.Context, userID string) *time.Location {
	name, _, err := zoneOf(ctx, s.db, userID, s.now(), "")
	if err != nil {
		return time.UTC
	}
	return location(name)
}

// Save replaces userID's rules and time zone (save has what counts when).
func (s *Service) Save(ctx context.Context, userID, timeZone string, rules []Rule) (Settings, error) {
	if _, err := zone(timeZone); err != nil {
		return Settings{}, err
	}
	rules, err := clean(rules)
	if err != nil {
		return Settings{}, err
	}
	now, out := s.now(), Settings{}
	err = pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		if err := save(ctx, tx, userID, timeZone, rules, now); err != nil {
			return err
		}
		out, err = settings(ctx, tx, userID, now)
		return err
	})
	return out, err
}

// State is userID's paper account as the check sees it.
func (s *Service) State(ctx context.Context, userID string) (AccountState, error) {
	st, _, err := s.read(ctx, userID)
	return st, err
}

func (s *Service) read(ctx context.Context, userID string) (AccountState, paper.Portfolio, error) {
	p, err := s.paper.Portfolio(ctx, userID)
	if err != nil {
		return AccountState{}, p, err
	}
	now := s.now()
	name, _, err := zoneOf(ctx, s.db, userID, now, "")
	if err != nil {
		return AccountState{}, p, err
	}
	loc := location(name)
	s.baselines(ctx, userID, dayStart(now, loc), weekStart(now, loc))
	st, err := s.state(ctx, s.db, userID, p, loc, now, nil)
	if err != nil {
		return st, p, err
	}
	rules, err := rulesAt(ctx, s.db, userID, now)
	if err != nil {
		return st, p, err
	}
	if err := s.latch(ctx, userID, &st, rules, p.Revision); err != nil && ctx.Err() == nil { // where it stands now is known all the same
		slog.Warn("plan: a loss limit that was reached isn't stored", "user", userID, "err", err)
	}
	return st, p, nil
}

// state reads what the check needs of userID beside p from the database only.
// rules, when given, leaves out what none of them asks for.
func (s *Service) state(ctx context.Context, q querier, userID string, p paper.Portfolio, loc *time.Location, now time.Time, rules []Rule) (AccountState, error) {
	st := AccountState{Account: "paper", At: now, Zone: loc, Equity: p.Equity, FeeRate: p.FeeRate(), Slippage: paper.Slippage, Positions: []Position{}}
	for _, x := range p.Positions {
		q := Position{Symbol: x.Symbol, Qty: x.Qty, Entry: x.AvgPrice, Mark: x.MarkPrice, Stop: x.StopLoss, FeeRate: p.FeeRateOn(x.Symbol)}
		if x.Perp != nil {
			q.Leverage, q.Liquidation = x.Perp.Leverage, x.Perp.LiquidationPrice
		}
		st.Positions = append(st.Positions, q)
	}
	for _, x := range []struct {
		key Key
		at  time.Time
		out **Pnl
		hit **Reached
	}{{DayLoss, dayStart(now, loc), &st.Day, &st.DayReached}, {WeekLoss, weekStart(now, loc), &st.Week, &st.WeekReached}} {
		if rules != nil && find(rules, x.key) == nil {
			continue
		}
		from, err := baseline(ctx, q, userID, x.at, p.StartingBalance)
		if err != nil {
			return st, err
		}
		if from != nil {
			*x.out = &Pnl{From: *from, Change: p.Equity - *from}
		}
		if *x.hit, err = reachedAt(ctx, q, userID, x.key, now); err != nil {
			return st, err
		}
	}
	if rules == nil || find(rules, CoolDown) != nil {
		trades, err := ledger(ctx, q, userID)
		if err != nil {
			return st, err
		}
		st.Losses, st.LastLoss = streak(paper.Rounds(trades))
	}
	return st, nil
}

// streak counts the losing round trips since the last winning one, and when
// the newest closed. What an autopilot or a copy plan opened is left out: the
// cool-down is for the person.
func streak(rounds []paper.Round) (n int, last time.Time) {
	closed := slices.DeleteFunc(slices.Clone(rounds), func(r paper.Round) bool {
		return r.ClosedAt == nil || r.Source == "autopilot" || r.Source == "copy"
	})
	slices.SortStableFunc(closed, func(a, b paper.Round) int { return b.ClosedAt.Compare(*a.ClosedAt) })
	for _, r := range closed {
		if r.Pnl >= 0 {
			break
		}
		if n == 0 {
			last = *r.ClosedAt
		}
		n++
	}
	return n, last
}

// baselines works out and stores the equity the account had at each time, where
// that isn't done yet. A failure only leaves it unknown until the next call.
func (s *Service) baselines(ctx context.Context, userID string, times ...time.Time) {
	type miss struct {
		at    time.Time
		first string
	}
	var missing []miss
	for _, at := range times {
		first, err := firstBefore(ctx, s.db, userID, at)
		if err != nil || first == "" {
			continue
		}
		if have, err := baseline(ctx, s.db, userID, at, 0); err != nil || have != nil {
			continue
		}
		s.mu.Lock()
		rests := s.now().Before(s.resting[userID+first+at.String()])
		s.mu.Unlock()
		if !rests {
			missing = append(missing, miss{at, first})
		}
	}
	for _, m := range missing { // one at a time: the week may reach further back than the candles do
		equity, err := s.paper.EquityAt(ctx, userID, m.at)
		if err == nil {
			_, err = s.db.Exec(ctx, `insert into plan_baselines (user_id, at, first_id, equity) values ($1, $2, $3, $4)
				on conflict (user_id, at) do update set first_id = excluded.first_id, equity = excluded.equity`, userID, m.at, m.first, equity[0])
		}
		if err == nil {
			_, err = s.db.Exec(ctx, "delete from plan_baselines where user_id = $1 and at < $2", userID, s.now().AddDate(0, 0, -30))
		}
		if err != nil && ctx.Err() == nil {
			s.mu.Lock()
			if len(s.resting) > 1000 { // ponytail: emptied when it gets large, rather than one by one
				clear(s.resting)
			}
			s.resting[userID+m.first+m.at.String()] = s.now().Add(baselineRest)
			s.mu.Unlock()
			slog.Warn("plan: equity at the start of the day or week is unknown", "user", userID, "at", m.at, "err", err)
		}
	}
}

// Prepare reads what userID's rules need from the network before an order in
// symbols locks the account (paper.Guard).
func (s *Service) Prepare(ctx context.Context, userID string, symbols ...string) {
	now := s.now()
	rules, err := rulesAt(ctx, s.db, userID, now)
	if err != nil || len(rules) == 0 {
		return // no rules, or Check meets the same error
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second) // a slow feed must not hold up the order
	defer cancel()
	// The refusal of an order rolls back with it, so a limit it runs into is written down here.
	if err := s.losses(ctx, userID, rules, now); err != nil && ctx.Err() == nil {
		slog.Warn("plan: loss limits before an order", "user", userID, "err", err)
	}
	for _, sym := range symbols {
		if find(rules, Correlated) != nil {
			s.correlate(ctx, userID, sym, now)
		}
		if find(rules, EarningsGap) != nil {
			s.report(ctx, sym, now)
		}
	}
}

func pair(a, b string) [2]string { return [2]string{min(a, b), max(a, b)} }

// correlate remembers how symbol moves with every position userID holds.
func (s *Service) correlate(ctx context.Context, userID, symbol string, now time.Time) {
	rows, err := s.db.Query(ctx, "select symbol from positions where user_id = $1 and symbol <> $2 order by symbol", userID, symbol)
	if err != nil {
		return
	}
	held, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return
	}
	s.mu.Lock()
	held = slices.DeleteFunc(held, func(o string) bool { return s.rho[pair(symbol, o)].fresh(now) })
	s.mu.Unlock()
	if len(held) == 0 {
		return
	}
	s.moves(ctx, symbol, held, now)
}

// moves reads and remembers how symbol moves with each of held.
func (s *Service) moves(ctx context.Context, symbol string, held []string, now time.Time) {
	got := s.paper.DailyCorrelations(ctx, symbol, held)
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.rho) > 20_000 { // ponytail: emptied when it gets large, rather than one by one
		clear(s.rho)
	}
	for _, o := range held {
		rho, ok := got[o]
		s.rho[pair(symbol, o)] = known[float64]{rho, ok, now}
	}
}

// report remembers when symbol's company reports next.
func (s *Service) report(ctx context.Context, symbol string, now time.Time) {
	if s.Events == nil || !reports(symbol) {
		return
	}
	s.mu.Lock()
	have := s.reports[symbol].fresh(now)
	s.mu.Unlock()
	if have {
		return
	}
	e, err := s.Events.NextEarnings(ctx, symbol, now)
	if err != nil && ctx.Err() == nil {
		slog.Warn("plan: next earnings date", "symbol", symbol, "err", err)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.reports[symbol] = known[*Earnings]{e, err == nil && e != nil, now}
}

// reports is whether symbol is a company, which reports earnings: not a coin, an index or a fund.
func reports(symbol string) bool {
	info, _ := market.Lookup(symbol)
	if info.Class != market.Stock {
		return false
	}
	about := info.Name
	if info.Listing != nil {
		about += " " + info.Listing.Underlying
	}
	return !strings.Contains(about, "ETF") && !strings.Contains(about, "times ")
}

// facts adds what Prepare remembered of in's symbol.
func (s *Service) facts(in *Intent, positions []Position) {
	s.mu.Lock()
	defer s.mu.Unlock()
	in.MovesWith = map[string]float64{}
	for _, p := range positions {
		if k := s.rho[pair(in.Symbol, p.Symbol)]; k.ok {
			in.MovesWith[p.Symbol] = k.v
		}
	}
	in.NoEarnings = !reports(in.Symbol)
	in.Earnings = s.reports[in.Symbol].v
}

// Check is the paper engine's question about a fill that adds risk
// (paper.Guard): userID's rules against the locked account. Autopilots and copy
// plans, which the user set up beforehand, answer to the daily loss limit
// only. A reminder is a question to the person: an order sent by hand waits for
// their tick, and one that an alert, a schedule or a basket places goes
// through and is stored as unticked.
func (s *Service) Check(ctx context.Context, tx pgx.Tx, g paper.Growth) (func(string) error, error) {
	now := s.now()
	rules, err := rulesAt(ctx, tx, g.UserID, now)
	if err != nil {
		return nil, err
	}
	if !g.ByHand && (g.Source == "autopilot" || g.Source == "copy") {
		rules = slices.DeleteFunc(rules, func(r Rule) bool { return r.Key != DayLoss || r.Mode != Stop })
	}
	if len(rules) == 0 {
		return nil, nil
	}
	name, _, err := zoneOf(ctx, tx, g.UserID, now, "")
	if err != nil {
		return nil, err
	}
	st, err := s.state(ctx, tx, g.UserID, g.Before, location(name), now, rules)
	if err != nil {
		return nil, err
	}
	in := Intent{Symbol: g.Symbol, StopMove: true, Stop: g.StopLoss}
	if !g.StopMove {
		o := paper.PreviewOrder{Symbol: g.Symbol, Side: g.Side, Qty: g.Qty, Price: g.Price, StopLoss: g.StopLoss, TakeProfit: g.TakeProfit, Leverage: g.Leverage}
		if in, _, err = intent(g.Before, o); err != nil {
			return nil, err
		}
		s.facts(&in, st.Positions)
	}
	v := Check(rules, st, in)
	if blocked := v.Broken(Blocked); len(blocked) > 0 {
		return nil, &paper.RuleError{Msg: blocked[0].Text, Rules: keys(blocked)}
	}
	reminders := v.Broken(Careful)
	if len(reminders) == 0 || g.StopMove {
		return nil, nil
	}
	open := slices.DeleteFunc(slices.Clone(reminders), func(l Line) bool { return slices.Contains(g.Accept, string(l.Key)) })
	if g.ByHand && len(open) > 0 {
		return nil, &paper.RuleError{Msg: open[0].Text + " Tick the reminder to go on.", Remind: true, Rules: keys(open)}
	}
	return func(tradeID string) error {
		for _, l := range reminders {
			if _, err := tx.Exec(ctx, "insert into plan_overrides (user_id, trade_id, key, message, ticked) values ($1, $2, $3, $4, $5)",
				g.UserID, tradeID, l.Key, l.Text, g.ByHand); err != nil {
				return err
			}
		}
		return nil
	}, nil
}

func keys(lines []Line) []string {
	out := make([]string, len(lines))
	for i, l := range lines {
		out[i] = string(l.Key)
	}
	return out
}

// intent is o as the check sees it on paper account p.
func intent(p paper.Portfolio, o paper.PreviewOrder) (Intent, paper.Preview, error) {
	v, err := p.Preview(o)
	if err != nil {
		return Intent{}, v, err
	}
	info, _ := market.Lookup(o.Symbol)
	in := Intent{Symbol: info.Symbol, Side: o.Side, Qty: v.Qty, Price: o.Price, Stop: o.StopLoss, Target: o.TakeProfit, FeeRate: p.FeeRateOn(info.Symbol)}
	if x := v.Position.Perp; x != nil {
		in.Leverage, in.Liquidation = x.Leverage, x.LiquidationPrice
	}
	return in, v, nil
}

// OrderCheck is an order to check before it is sent. Price is a limit order's;
// 0 is the mark now.
type OrderCheck struct {
	Symbol     string   `json:"symbol"`
	Side       string   `json:"side"`
	Notional   *float64 `json:"notional"`
	Qty        *float64 `json:"qty"`
	Price      *float64 `json:"price"`
	StopLoss   *float64 `json:"stopLoss"`
	TakeProfit *float64 `json:"takeProfit"`
	Leverage   *int     `json:"leverage"`
}

// Answer is the check's verdict with the rules it held the order against.
type Answer struct {
	Verdict
	Rules int     `json:"rules"` // how many rules are on
	Fits  bool    `json:"fits"`  // the account's buying power or margin covers the order
	Price float64 `json:"price"` // the one it was checked at
}

// CheckOrder is the pre-trade check of an order in userID's paper account. It
// places nothing; the engine asks the same again under the lock when it fills.
func (s *Service) CheckOrder(ctx context.Context, userID string, req OrderCheck) (Answer, error) {
	info, ok := market.Lookup(req.Symbol)
	switch {
	case !ok:
		return Answer{}, bad("Unknown symbol %q.", req.Symbol)
	case (req.Notional == nil) == (req.Qty == nil):
		return Answer{}, bad("Give exactly one of notional or qty.")
	}
	for _, x := range []*float64{req.Notional, req.Qty, req.Price, req.StopLoss, req.TakeProfit} {
		if x != nil && !(*x > 0 && !math.IsInf(*x, 0)) {
			return Answer{}, bad("Sizes and prices must be positive.")
		}
	}
	s.Prepare(ctx, userID, info.Symbol)
	st, p, err := s.read(ctx, userID)
	if err != nil {
		return Answer{}, err
	}
	o := paper.PreviewOrder{Symbol: info.Symbol, Side: req.Side, StopLoss: req.StopLoss, TakeProfit: req.TakeProfit, Leverage: req.Leverage}
	if req.Qty != nil {
		o.Qty = *req.Qty
	} else {
		o.Notional = *req.Notional
	}
	if req.Price != nil {
		o.Price = *req.Price
	} else if o.Price, err = s.market.Price(ctx, info.Symbol); err != nil {
		return Answer{}, err
	}
	in, v, err := intent(p, o)
	if err != nil {
		return Answer{}, err
	}
	for _, held := range p.Positions { // an order that names no target keeps the position's, as the engine does
		if held.Symbol == info.Symbol && in.Target == nil && held.Qty*v.Position.Qty > 0 {
			in.Target = held.PlanTarget()
		}
	}
	s.facts(&in, st.Positions)
	rules, err := rulesAt(ctx, s.db, userID, st.At)
	if err != nil {
		return Answer{}, err
	}
	return Answer{Verdict: Check(rules, st, in), Rules: len(rules), Fits: v.Fits, Price: o.Price}, nil
}

// SizeRequest asks for a size. Without Equity it is for userID's paper
// account as it stands. With it, it is a calculation on its own, for an account
// Foretrade doesn't see: FeePct and Margin count then.
type SizeRequest struct {
	Symbol   string   `json:"symbol"`
	Side     string   `json:"side"`
	RiskPct  float64  `json:"riskPct"`
	Entry    *float64 `json:"entry"` // null: the mark now
	StopLoss *float64 `json:"stopLoss"`
	Leverage int      `json:"leverage"`
	Equity   *float64 `json:"equity"`
	FeePct   *float64 `json:"feePct"` // taker fee of each fill in percent; null: 0.05
	Margin   string   `json:"margin"` // isolated | shared
}

// defaultFeePct is a common taker fee on perpetuals, for a calculation that names none.
const defaultFeePct = 0.05

// SizeAnswer is the size, or no size without a stop, and stops to pick from.
type SizeAnswer struct {
	Equity float64    `json:"equity"`
	Entry  float64    `json:"entry"`
	Size   *Sized     `json:"size"`
	Range  *DayRange  `json:"range"` // null when the daily candles can't be read
	Stops  []StopIdea `json:"stops"`
}

// DayRange is how far the symbol moves on an average day: ATR 14 of closed daily candles.
type DayRange struct {
	Usd float64 `json:"usd"`
	Pct float64 `json:"pct"`
}

// SizeOrder sizes a position for userID.
func (s *Service) SizeOrder(ctx context.Context, userID string, req SizeRequest) (SizeAnswer, error) {
	info, ok := market.Lookup(req.Symbol)
	if !ok {
		return SizeAnswer{}, bad("Unknown symbol %q.", req.Symbol)
	}
	if req.Side != "buy" && req.Side != "sell" {
		return SizeAnswer{}, bad("side must be buy or sell.")
	}
	in := SizeInput{Symbol: info.Symbol, Side: req.Side, RiskPct: req.RiskPct, Leverage: req.Leverage, Slippage: paper.Slippage}
	if req.Equity != nil {
		in.Equity, in.FeeRate, in.Isolated = *req.Equity, defaultFeePct/100, req.Margin == "isolated"
		if req.FeePct != nil {
			in.FeeRate = *req.FeePct / 100
		}
	} else {
		p, err := s.paper.Portfolio(ctx, userID)
		if err != nil {
			return SizeAnswer{}, err
		}
		in.Equity, in.FeeRate, in.Book = p.Equity, p.FeeRateOn(info.Symbol), &p
	}
	if req.Entry != nil {
		in.Entry = *req.Entry
	} else {
		var err error
		if in.Entry, err = s.market.Price(ctx, info.Symbol); err != nil {
			return SizeAnswer{}, err
		}
	}
	out := SizeAnswer{Equity: in.Equity, Entry: in.Entry, Stops: []StopIdea{}}
	if atr, err := s.dayRange(ctx, info.Symbol); err != nil {
		slog.Warn("plan: daily range", "symbol", info.Symbol, "err", err)
	} else if atr > 0 && in.Entry > 0 {
		out.Range, out.Stops = &DayRange{Usd: atr, Pct: atr / in.Entry * 100}, StopIdeas(req.Side, in.Entry, atr)
	}
	if req.StopLoss == nil {
		return out, nil
	}
	in.Stop = *req.StopLoss
	size, err := Size(in)
	if err != nil {
		return SizeAnswer{}, err
	}
	out.Size = &size
	return out, nil
}

// dayRange is the ATR 14 of symbol's closed daily candles, 0 with too few.
func (s *Service) dayRange(ctx context.Context, symbol string) (float64, error) {
	bars, err := s.market.Candles(ctx, symbol, "1d", 60)
	if err != nil {
		return 0, err
	}
	for len(bars) > 0 && bars[len(bars)-1].T+86400 > s.now().Unix() {
		bars = bars[:len(bars)-1]
	}
	atr := market.ATR(bars, 14)
	if len(atr) == 0 || math.IsNaN(atr[len(atr)-1]) {
		return 0, nil
	}
	return atr[len(atr)-1], nil
}

// Override is a rule a paper trade went past.
type Override struct {
	TradeID string    `json:"tradeId"`
	Symbol  string    `json:"symbol"`
	Side    string    `json:"side"`
	Key     Key       `json:"key"`
	Text    string    `json:"text"`   // what the user was told
	Ticked  bool      `json:"ticked"` // false: an alert, a schedule or a basket placed it with nobody there to ask
	At      time.Time `json:"at"`
	Pnl     *float64  `json:"pnl"` // what the position it belongs to made in the end, fees included; null while it is open
}

// Overrides are the rules userID's paper trades went past since then, newest first.
func (s *Service) Overrides(ctx context.Context, userID string, since time.Time) ([]Override, error) {
	out, _, err := s.broken(ctx, userID, since)
	return out, err
}

// Worst says how many of the worst losing trades closed since a time broke a rule.
type Worst struct {
	Trades int `json:"trades"` // losing round trips counted, at most worstOf
	Broke  int `json:"broke"`  // of them, how many went past a rule
}

const worstOf = 7

func (s *Service) broken(ctx context.Context, userID string, since time.Time) ([]Override, Worst, error) {
	rows, err := s.db.Query(ctx, `select o.trade_id::text, t.symbol, t.side, o.key, o.message, o.ticked, o.created_at, null::double precision
		from plan_overrides o join trades t on t.id = o.trade_id
		where o.user_id = $1 order by o.created_at desc, o.id`, userID)
	if err != nil {
		return nil, Worst{}, err
	}
	all, err := pgx.CollectRows(rows, pgx.RowToStructByPos[Override])
	if err != nil {
		return nil, Worst{}, err
	}
	trades, err := ledger(ctx, s.db, userID)
	if err != nil {
		return nil, Worst{}, err
	}
	byTrade, brokeRule := map[string]int{}, map[string]bool{}
	for _, o := range all {
		brokeRule[o.TradeID] = true
	}
	rounds := paper.Rounds(trades)
	losers := []int{}
	for i, r := range rounds {
		for _, id := range r.TradeIDs { // a flip belongs to the round it opened
			byTrade[id] = i
		}
		if r.ClosedAt != nil && !r.ClosedAt.Before(since) && r.Pnl < 0 {
			losers = append(losers, i)
		}
	}
	slices.SortStableFunc(losers, func(a, b int) int { return cmp.Compare(rounds[a].Pnl, rounds[b].Pnl) })
	worst := Worst{Trades: min(len(losers), worstOf)}
	for _, i := range losers[:worst.Trades] {
		if slices.ContainsFunc(rounds[i].TradeIDs, func(id string) bool { return brokeRule[id] && byTrade[id] == i }) {
			worst.Broke++
		}
	}
	out := []Override{}
	for _, o := range all {
		if o.At.Before(since) {
			continue
		}
		if i, ok := byTrade[o.TradeID]; ok && rounds[i].ClosedAt != nil {
			o.Pnl = &rounds[i].Pnl
		}
		out = append(out, o)
	}
	return out, worst, nil
}

var _ paper.Guard = (*Service)(nil)
