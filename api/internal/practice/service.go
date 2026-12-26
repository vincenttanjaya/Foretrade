package practice

import (
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/vincenttanjaya/Foretrade/api/internal/app"
	"github.com/vincenttanjaya/Foretrade/api/internal/httpx"
	"github.com/vincenttanjaya/Foretrade/api/internal/market"
	"github.com/vincenttanjaya/Foretrade/api/internal/paper"
	"github.com/vincenttanjaya/Foretrade/api/internal/plan"
	"github.com/vincenttanjaya/Foretrade/api/internal/strategy"
)

// Kinds of market a user can ask for.
const (
	US       = "us"
	Asia     = "asia"
	Coin     = "coin"
	Surprise = "surprise"
)

const (
	maxRounds  = 5000 // finished ones an account keeps
	maxCharts  = 200  // of them, the newest, with their bars; the older ones keep their score
	perHour    = 60   // rounds started: each can read a market's past
	pageSize   = 20
	maxPage    = 100
	openStatus = "open"
)

var lengths = []int{30, 60, 120}

// Service plays rounds. Every call is one user's own.
type Service struct {
	d     *app.Deps
	rules *plan.Service
	now   func() time.Time
	pick  func(n int) int // a random number under n
}

func New(d *app.Deps) *Service {
	rules := d.Plan
	if rules == nil {
		rules = plan.New(d.DB, d.Market, d.Paper)
	}
	return &Service{d: d, rules: rules, now: time.Now, pick: rand.IntN}
}

// row is a stored round.
type row struct {
	id               string
	status           string
	version          int
	market, barSize  string
	scaled           bool
	symbol, name     string
	source, currency string
	factor           float64
	bars             []market.Candle
	start            int
	played, total    int
	actions          []Action
	terms            paper.PerpMargin
	riskRule         *float64
	result           *Result
	createdAt        time.Time
	finishedAt       *time.Time
}

const columns = `id::text, status, version, market, bar_size, scaled, symbol, name, source, currency, factor, bars, start_bar,
	bars_played, bars_total, actions, terms, risk_rule, result, created_at, finished_at`

func scan(x pgx.CollectableRow) (r row, err error) {
	return r, x.Scan(&r.id, &r.status, &r.version, &r.market, &r.barSize, &r.scaled, &r.symbol, &r.name, &r.source, &r.currency, &r.factor, &r.bars, &r.start,
		&r.played, &r.total, &r.actions, &r.terms, &r.riskRule, &r.result, &r.createdAt, &r.finishedAt)
}

func (r *row) setup() Setup {
	return Setup{Bars: r.bars, Sec: market.BarSeconds(r.barSize), Start: r.start, Terms: r.terms}
}

// errStale is the refusal of a step taken from an older view of the round.
var errStale = errors.New("practice: the round has moved on")

// Open is the round the user is in, nil without one.
func (s *Service) Open(ctx context.Context, userID string) (*View, error) {
	rows, _ := s.d.DB.Query(ctx, "select "+columns+" from practice_rounds where user_id = $1 and status = 'open'", userID)
	r, err := pgx.CollectExactlyOneRow(rows, scan)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return r.view(play(r.setup(), r.actions, r.start+r.played), 0), nil
}

// Round is one of the user's rounds.
func (s *Service) Round(ctx context.Context, userID, id string) (*View, error) {
	rows, _ := s.d.DB.Query(ctx, "select "+columns+" from practice_rounds where user_id = $1 and id = $2", userID, id)
	r, err := pgx.CollectExactlyOneRow(rows, scan)
	if err != nil {
		return nil, err
	}
	if r.status != openStatus {
		return r.view(nil, 0), nil
	}
	return r.view(play(r.setup(), r.actions, r.start+r.played), 0), nil
}

// NewRound is what a round is asked for with.
type NewRound struct {
	Market     string `json:"market"`
	BarSize    string `json:"barSize"`
	Bars       int    `json:"bars"`
	RealPrices bool   `json:"realPrices"`
}

// Start picks a stretch and opens a round on it. A user has one open round at
// a time, so a bad start can't be thrown away unseen: it has to be ended, and counts.
func (s *Service) Start(ctx context.Context, userID string, q NewRound) (*View, error) {
	switch {
	case !slices.Contains([]string{US, Asia, Coin, Surprise}, q.Market):
		return nil, bad("market must be us, asia, coin or surprise.")
	case !slices.Contains([]string{"1h", "4h", "1d"}, q.BarSize):
		return nil, bad("barSize must be 1h, 4h or 1d.")
	case !slices.Contains(lengths, q.Bars):
		return nil, bad("bars must be 30, 60 or 120.")
	}
	now := s.now()
	var open bool
	var lately, kept int
	if err := s.d.DB.QueryRow(ctx, `select coalesce(bool_or(status = 'open'), false), count(*) filter (where created_at > $2), count(*)
		from practice_rounds where user_id = $1`, userID, now.Add(-time.Hour)).Scan(&open, &lately, &kept); err != nil {
		return nil, err
	}
	switch {
	case open:
		return nil, errOpen
	case lately >= perHour:
		return nil, &app.Conflict{Msg: fmt.Sprintf("That is %d rounds within an hour. Take a break, then start the next one.", perHour)}
	case kept >= maxRounds:
		return nil, &app.Conflict{Msg: fmt.Sprintf("You have %d rounds, the most an account keeps.", maxRounds)}
	}
	rules, err := s.rules.Rules(ctx, userID)
	if err != nil {
		return nil, err
	}
	var riskRule *float64
	if i := slices.IndexFunc(rules, func(r plan.Rule) bool { return r.Key == plan.RiskPerTrade }); i >= 0 {
		riskRule = &rules[i].Value
	}
	st, err := draw(ctx, s.d, q.Market, q.BarSize, before+q.Bars, now, s.pick)
	if err != nil {
		return nil, err
	}
	bars, factor := show(st.bars, before-1, !q.RealPrices)

	var r row
	err = pgx.BeginFunc(ctx, s.d.DB, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `update practice_rounds set bars = '[]' where user_id = $1 and status = 'finished' and bars <> '[]'
			and id not in (select id from practice_rounds where user_id = $1 and status = 'finished' order by finished_at desc, id desc limit $2)`,
			userID, maxCharts); err != nil {
			return err
		}
		rows, _ := tx.Query(ctx, `insert into practice_rounds (user_id, market, bar_size, scaled, symbol, name, source, currency, factor, bars, start_bar, bars_total, terms, risk_rule)
			values ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14) returning `+columns,
			userID, q.Market, q.BarSize, !q.RealPrices, st.info.Symbol, st.info.Name, st.source, st.currency, factor, bars, before-1, q.Bars, termsFor(st.info), riskRule)
		r, err = pgx.CollectExactlyOneRow(rows, scan)
		return err
	})
	if pg := (*pgconn.PgError)(nil); errors.As(err, &pg) && pg.Code == "23505" { // another tab was quicker
		return nil, errOpen
	}
	if err != nil {
		return nil, err
	}
	return r.view(newGame(r.setup()), 0), nil
}

var errOpen = &app.Conflict{Msg: "You are in a round already. Finish it first."}

// Step is one thing the user does in a round.
type Step struct {
	Version   int      `json:"version"`
	Action    string   `json:"action"` // next | buy | sell | close | levels | finish
	Leverage  int      `json:"leverage"`
	MarginPct float64  `json:"marginPct"`
	RiskPct   float64  `json:"riskPct"`
	Stop      *float64 `json:"stop"` // null = none
	Target    *float64 `json:"target"`
}

func (s *Service) Step(ctx context.Context, userID, id string, q Step) (*View, error) {
	var out *View
	err := pgx.BeginFunc(ctx, s.d.DB, func(tx pgx.Tx) error {
		rows, _ := tx.Query(ctx, "select "+columns+" from practice_rounds where user_id = $1 and id = $2 for update", userID, id)
		r, err := pgx.CollectExactlyOneRow(rows, scan)
		if err != nil {
			return err
		}
		if r.status != openStatus || r.version != q.Version {
			return errStale
		}
		g := play(r.setup(), r.actions, r.start+r.played)
		done := false
		switch q.Action {
		case "next":
			g.next()
		case "finish":
			done = true
		default:
			o := Order{Kind: q.Action, Leverage: q.Leverage, MarginPct: q.MarginPct, RiskPct: q.RiskPct}
			for from, to := range map[*float64]*float64{q.Stop: &o.Stop, q.Target: &o.Target} {
				if from != nil {
					if *from <= 0 {
						return bad("A stop or a target must be a price above zero.")
					}
					*to = *from
				}
			}
			a, err := g.act(o)
			if err != nil {
				return err
			}
			if r.actions = append(r.actions, a); len(r.actions) > maxActions {
				return &app.Conflict{Msg: fmt.Sprintf("That is %d orders in one round, the most it takes. Go on to the next bar, or finish.", maxActions)}
			}
		}
		r.version, r.played = r.version+1, g.now-r.start
		first := g.now
		if done || g.Over() {
			res, now := score(g, r.actions, r.riskRule), s.now().UTC()
			r.status, r.result, r.finishedAt = "finished", &res, &now
			g, first = nil, 0
			var disciplined *bool
			if d := res.Discipline; d != nil {
				disciplined = &d.Held
			}
			_, err = tx.Exec(ctx, `update practice_rounds set status = 'finished', version = $2, bars_played = $3, actions = $4, result = $5, return_pct = $6, hold_pct = $7,
				one_pct = $8, worst_pct = $9, trades = $10, liquidations = $11, disciplined = $12, updated_at = $13, finished_at = $13 where id = $1`,
				r.id, r.version, r.played, r.actions, res, res.ReturnPct, res.HoldPct, res.OnePct, res.WorstPct, len(res.Trades), res.Liquidations, disciplined, now)
		} else {
			_, err = tx.Exec(ctx, "update practice_rounds set version = $2, bars_played = $3, actions = $4, updated_at = $5 where id = $1", r.id, r.version, r.played, r.actions, s.now())
		}
		out = r.view(g, first)
		return err
	})
	return out, err
}

const maxActions = 500

// Done is a finished round in the history.
type Done struct {
	ID           string    `json:"id"`
	Market       string    `json:"market"`
	BarSize      string    `json:"barSize"`
	Symbol       string    `json:"symbol"`
	Name         string    `json:"name"`
	From         string    `json:"from"` // YYYY-MM-DD; "" once its bars are gone
	To           string    `json:"to"`
	Bars         int       `json:"bars"`
	BarsTotal    int       `json:"barsTotal"`
	ReturnPct    float64   `json:"returnPct"`
	HoldPct      float64   `json:"holdPct"`
	OnePct       float64   `json:"onePct"`
	WorstPct     float64   `json:"worstPct"`
	Trades       int       `json:"trades"`
	Liquidations int       `json:"liquidations"`
	Disciplined  *bool     `json:"disciplined"`
	FinishedAt   time.Time `json:"finishedAt"`
}

// History is the user's finished rounds, newest first.
func (s *Service) History(ctx context.Context, userID string, limit int, from *httpx.Cursor) (out []Done, next *httpx.Cursor, err error) {
	sql, args := "", []any{userID, limit + 1}
	if from != nil {
		sql, args = " and (finished_at, id) < ($3, $4)", append(args, from.At, from.ID)
	}
	rows, _ := s.d.DB.Query(ctx, `select id::text, market, bar_size, symbol, name, coalesce((bars->start_bar->>'t')::bigint, 0), coalesce((bars->(start_bar + bars_played)->>'t')::bigint, 0),
		bars_played, bars_total, return_pct, hold_pct, one_pct, worst_pct, trades, liquidations, disciplined, finished_at
		from practice_rounds where user_id = $1 and status = 'finished'`+sql+" order by finished_at desc, id desc limit $2", args...)
	out, err = pgx.AppendRows([]Done{}, rows, func(x pgx.CollectableRow) (d Done, err error) {
		var a, b int64
		err = x.Scan(&d.ID, &d.Market, &d.BarSize, &d.Symbol, &d.Name, &a, &b, &d.Bars, &d.BarsTotal, &d.ReturnPct, &d.HoldPct, &d.OnePct, &d.WorstPct, &d.Trades,
			&d.Liquidations, &d.Disciplined, &d.FinishedAt)
		if a > 0 {
			d.From, d.To = date(a), date(b)
		}
		return d, err
	})
	if err == nil && len(out) > limit {
		out = out[:limit]
		next = &httpx.Cursor{At: out[limit-1].FinishedAt, ID: out[limit-1].ID}
	}
	return out, next, err
}

// Stats measures all of the user's finished rounds.
func (s *Service) Stats(ctx context.Context, userID string) (Stats, error) {
	rows, _ := s.d.DB.Query(ctx, `select return_pct, hold_pct, one_pct, worst_pct, trades, liquidations, disciplined, (result->>'early')::bool
		from practice_rounds where user_id = $1 and status = 'finished' order by finished_at, id limit $2`, userID, maxRounds)
	all, err := pgx.CollectRows(rows, func(x pgx.CollectableRow) (l line, err error) {
		return l, x.Scan(&l.ret, &l.hold, &l.one, &l.worst, &l.trades, &l.liquidations, &l.disciplined, &l.early)
	})
	if err != nil {
		return Stats{}, err
	}
	return statsOf(all), nil
}

func date(t int64) string { return time.Unix(t, 0).UTC().Format(time.DateOnly) }

// ---- What the browser gets

// View is a round as its user may see it: while it is open, the bars up to
// now and nothing about which market or time they are from.
type View struct {
	ID       string    `json:"id"`
	Status   string    `json:"status"` // open | finished
	Version  int       `json:"version"`
	Market   string    `json:"market"` // as asked: "surprise" stays "surprise"
	BarSize  string    `json:"barSize"`
	Scaled   bool      `json:"scaled"`
	Start    int       `json:"start"`     // the index of the last bar known before the first step
	Bar      int       `json:"bar"`       // steps taken
	Bars     int       `json:"bars"`      // steps in the round
	First    int       `json:"first"`     // the index of candles[0]: a step answers with what is new
	Candles  []Candle  `json:"candles"`   // finished: all of them, those after the last step too
	StartUSD float64   `json:"startUsd"`  // what the account began with
	RiskRule *float64  `json:"riskRule"`  // My rules when the round began, percent of the account
	Terms    Terms     `json:"terms"`     // the same in every round
	Account  *Account  `json:"account"`   // null when finished
	Position *Position `json:"position"`  // null without one
	Fills    []Fill    `json:"fills"`     // so far
	Reveal   *Reveal   `json:"reveal"`    // null while open
	Result   *Result   `json:"result"`    // null while open
	Created  time.Time `json:"createdAt"` // when the round was started, not when the market was
}

// Candle is a bar with its day instead of its date: day 0 is the day of the last bar before the first step.
type Candle struct {
	Day int     `json:"day"`
	O   float64 `json:"o"`
	H   float64 `json:"h"`
	L   float64 `json:"l"`
	C   float64 `json:"c"`
}

// Terms are what a round is traded under.
type Terms struct {
	Venue       string           `json:"venue"`
	AsOf        string           `json:"asOf"`
	MaxLeverage int              `json:"maxLeverage"`
	FeeRate     float64          `json:"feeRate"`
	Slippage    float64          `json:"slippage"`
	Tiers       []paper.PerpTier `json:"tiers"`
	FundingPct  float64          `json:"fundingPct"` // per 8 hours, what longs pay: an estimate, the venue's base rate
	MinOrderUSD float64          `json:"minOrderUsd"`
}

// Account is the round's own money.
type Account struct {
	Equity       float64 `json:"equity"`
	ReturnPct    float64 `json:"returnPct"`
	FreeMargin   float64 `json:"freeMargin"`
	WorstPct     float64 `json:"worstPct"`
	Fees         float64 `json:"fees"`
	Funding      float64 `json:"funding"` // < 0 = paid
	Liquidations int     `json:"liquidations"`
}

// Position is what is open.
type Position struct {
	Side        string   `json:"side"`
	Qty         float64  `json:"qty"`
	Value       float64  `json:"value"`
	Entry       float64  `json:"entry"`
	Leverage    int      `json:"leverage"`
	Margin      float64  `json:"margin"`
	Pnl         float64  `json:"pnl"`    // open, before the cost of closing
	PnlPct      float64  `json:"pnlPct"` // of the account
	Stop        *float64 `json:"stop"`
	Target      *float64 `json:"target"`
	Liquidation *float64 `json:"liquidation"`
	RiskPct     float64  `json:"riskPct"` // of the account, lost from the entry at the stop or the liquidation, whichever comes first
	OpenBar     int      `json:"openBar"`
}

// Reveal is what the round was.
type Reveal struct {
	Symbol      string  `json:"symbol"`
	Name        string  `json:"name"`
	Source      string  `json:"source"`
	Currency    string  `json:"currency"`
	From        string  `json:"from"` // the day of the last bar before the first step
	To          string  `json:"to"`   // the day of the last step
	Factor      float64 `json:"factor"`
	Tradable    bool    `json:"tradable"`    // Foretrade has a page for it
	OwnLeverage int     `json:"ownLeverage"` // the most the venue allows on it; 0 when it has no contract
	OwnListed   bool    `json:"ownListed"`
}

func (r *row) view(g *Game, first int) *View {
	v := &View{ID: r.id, Status: r.status, Version: r.version, Market: r.market, BarSize: r.barSize, Scaled: r.scaled, Start: r.start, Bar: r.played, Bars: r.total,
		First: first, Candles: []Candle{}, StartUSD: StartUSD, RiskRule: r.riskRule, Fills: []Fill{}, Created: r.createdAt,
		Terms: Terms{Venue: r.terms.Venue, AsOf: r.terms.AsOf, MaxLeverage: r.terms.MaxLeverage, FeeRate: r.terms.FeeRate, Slippage: paper.Slippage, Tiers: r.terms.Tiers,
			FundingPct: fig(r.terms.BaseFunding * 8 * 100), MinOrderUSD: strategy.MinOrderUSD}}
	last := len(r.bars) - 1
	if g != nil {
		last = g.now // never a bar the user has not come to
	}
	for i := first; i <= last; i++ {
		c := r.bars[i]
		v.Candles = append(v.Candles, Candle{Day: int(c.T/86400 - r.bars[r.start].T/86400), O: c.O, H: c.H, L: c.L, C: c.C})
	}
	if g == nil {
		v.Result = r.result
		v.Fills = r.result.Fills
		info, ok := market.Lookup(r.symbol)
		own, listed := paper.PopdexMargin(r.symbol)
		v.Reveal = &Reveal{Symbol: r.symbol, Name: r.name, Source: r.source, Currency: r.currency, Factor: r.factor, Tradable: ok && info.Symbol == r.symbol, OwnListed: listed}
		if listed {
			v.Reveal.OwnLeverage = own.MaxLeverage
		}
		if len(r.bars) > 0 {
			v.Reveal.From, v.Reveal.To = date(r.bars[r.start].T), date(r.bars[r.start+r.played].T)
		}
		return v
	}
	v.Fills = shownFills(g.fills)
	equity := g.equity()
	v.Account = &Account{Equity: round2(equity), ReturnPct: round2((equity/StartUSD - 1) * 100), FreeMargin: round2(max(equity, 0)), WorstPct: round2(g.worst),
		Fees: round2(g.fees), Funding: round2(g.funding), Liquidations: g.liquidations}
	if p := g.pos; p != nil {
		margin := g.Terms.Initial(g.value(), p.leverage)
		v.Account.FreeMargin = round2(max(equity-margin, 0))
		pnl := float64(p.side) * p.qty * (g.price() - p.entry)
		opt := func(x float64) *float64 {
			if x == 0 {
				return nil
			}
			return new(fig(x))
		}
		v.Position = &Position{Side: p.trade.Side, Qty: p.qty, Value: round2(g.value()), Entry: fig(p.entry), Leverage: p.leverage, Margin: round2(margin), Pnl: round2(pnl),
			PnlPct: round2(pnl / equity * 100), Stop: opt(p.stop), Target: opt(p.target), Liquidation: opt(g.liquidation()), RiskPct: round2(g.risk(equity, 0)), OpenBar: p.trade.OpenBar}
	}
	return v
}
