// Package paper is the simulated trading ledger. Market orders fill at the
// latest market price (Binance, Hyperliquid or the stock quote feed, in USD)
// ± 2 bps, pay a 0.1% fee, and update signed, average-cost positions in
// Postgres. Nothing ever reaches a real venue.
package paper

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"strings"
	"sync"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/vincenttanjaya/Foretrade/api/internal/market"
)

type OrderRequest struct {
	Symbol     string    `json:"symbol"`
	Side       string    `json:"side"`
	Notional   *float64  `json:"notional"`
	Qty        *float64  `json:"qty"`
	StopLoss   *float64  `json:"stopLoss"`
	TakeProfit *float64  `json:"takeProfit"`
	Leverage   *int      `json:"leverage"` // perp accounts only: the position's margin setting after an order that grows it (perp.go)
	Exits      *ExitPlan `json:"exits"`    // replaces the resulting position's exits (exits.go); nil keeps them
	Source     string    `json:"source"`
	Note       string    `json:"note"`
	ProposalID *string   `json:"proposalId"` // the agent card being confirmed: a second fill is ErrProposalFilled
	RefID      *string   `json:"-"`          // server-only: the AI portfolio of an invest leg, the alert that fired, or the copy plan
	ReduceOnly bool      `json:"-"`          // server-only: refuse (ErrPositionChanged) unless the locked position still covers qty
	Accept     []string  `json:"accept"`     // the user's own rules (guard.go) they were reminded of and go past
	ByHand     bool      `json:"-"`          // server-only: from POST /api/orders, whatever source it names
	Sure       *int      `json:"sure"`       // how sure the user is that the trade works, in percent (sure.go); kept only by the order that opens it
}

type Trade struct {
	ID          string    `json:"id"`
	Symbol      string    `json:"symbol"`
	Side        string    `json:"side"`
	Qty         float64   `json:"qty"`
	Price       float64   `json:"price"`
	Notional    float64   `json:"notional"`
	Fee         float64   `json:"fee"`
	RealizedPnl float64   `json:"realizedPnl"` // net of fee; an opening trade shows −fee
	Source      string    `json:"source"`
	Note        string    `json:"note"`
	CreatedAt   time.Time `json:"createdAt"`
	Ref         *TradeRef `json:"ref" db:"-"` // where the trade came from; only GET /api/portfolio/trades fills it

	refID string // trades.ref_id, read by history for per-portfolio P&L
}

// TradeRef links a trade back to the chat, AI portfolio, autopilot, alert or copy plan that placed it.
type TradeRef struct {
	Kind  string `json:"kind"` // chat | portfolio | autopilot | alert | copy
	ID    string `json:"id"`
	Label string `json:"label"`
}

type Position struct {
	Symbol           string   `json:"symbol"`
	Qty              float64  `json:"qty"`
	AvgPrice         float64  `json:"avgPrice"`
	MarkPrice        float64  `json:"markPrice"`
	Stopped          bool     `json:"stopped,omitempty"` // read alone: MarkPrice no longer moves, its market is halted or its feed late
	MarketValue      float64  `json:"marketValue"`
	UnrealizedPnl    float64  `json:"unrealizedPnl"`
	UnrealizedPnlPct float64  `json:"unrealizedPnlPct"`
	StopLoss         *float64 `json:"stopLoss"`
	TakeProfit       *float64 `json:"takeProfit"`

	Exits *PositionExits `json:"exits,omitempty"` // targets, break-even move and trailing stop (exits.go)
	Perp  *PerpPosition  `json:"perp,omitempty"`  // perp accounts only
}

type Portfolio struct {
	missingMarks     map[string]bool
	halted           map[string]bool // captured alongside marks for private review facts
	Revision         int64           `json:"revision"` // the account's mutation count; a higher one is a later state
	Cash             float64         `json:"cash"`
	Equity           float64         `json:"equity"`
	StartingBalance  float64         `json:"startingBalance"`
	UnrealizedPnl    float64         `json:"unrealizedPnl"`
	RealizedPnl      float64         `json:"realizedPnl"`
	TotalPnl         float64         `json:"totalPnl"`
	TotalPnlPct      float64         `json:"totalPnlPct"`
	GrossExposure    float64         `json:"grossExposure"`
	BuyingPower      float64         `json:"buyingPower"`
	Positions        []Position      `json:"positions"`
	PredictionStakes float64         `json:"predictionStakes"` // Σ cost of the open prediction-market positions (predictions.go); in equity at cost
	Mode             string          `json:"mode"`             // "standard" or "perp" (perp.go): the rules it trades under since its last reset
	Perp             *PerpAccount    `json:"perp,omitempty"`   // margin and funding; perp accounts only
}

// FeeRate is what the account pays on every fill, as a share of notional.
func (p Portfolio) FeeRate() float64 { return account{Mode: p.Mode}.feeRate() }

// FeeRateOn is FeeRate for a fill of symbol: a perp account pays its venue's own.
func (p Portfolio) FeeRateOn(symbol string) float64 { return account{Mode: p.Mode}.feeRateOn(symbol) }

type ValidationError struct{ Msg string }

func (e *ValidationError) Error() string { return e.Msg }

func invalid(format string, args ...any) error {
	return &ValidationError{Msg: fmt.Sprintf(format, args...)}
}

// HaltedError refuses an order that opens, adds to or flips a position in a
// pair Binance has halted (market.Asset.Halted): it would fill at a frozen
// price. Reducing and closing still fill at the last price, so no one is stuck.
// A quote-feed stock whose latest quote is stale refuses every order: its last
// price is days old (market.QuoteStaleAfter), or the feed has not answered
// while its market is open (market.QuoteSilentAfter).
type HaltedError struct{ Symbol string }

func (e *HaltedError) Error() string {
	a, _ := market.Lookup(e.Symbol)
	if a.QuoteFeed() {
		return e.Symbol + " has no fresh quote (none from the last 4 days, or none for 20 minutes while its market is open), " +
			"so paper orders in it are paused until a fresh quote arrives."
	}
	return e.Symbol + " is halted on " + a.VenueName() + ", so new orders are paused; reducing or closing a position still fills at its last price."
}

var (
	ErrInsufficient    = errors.New("insufficient buying power")
	ErrNoPosition      = errors.New("no open position")
	ErrProposalFilled  = errors.New("proposal already filled")
	ErrLevelsChanged   = errors.New("position levels changed")
	ErrPositionChanged = errors.New("position no longer covers the order") // a ReduceOnly order
	ErrCommit          = errors.New("commit failed")                       // the fills may or may not have been stored
)

// account and position are the stored rows.
type account struct {
	Cash, StartingBalance, RealizedPnl float64
	Revision                           int64
	Staked                             float64 // Σ cost of the open market_positions
	Mode                               string  // ModeStandard or ModePerp
	Funding                            float64 // perp: net funding since the reset
	FundingMissed                      int
	PausedAt                           *time.Time // perp: since when the liquidation check waits for a price
}

type position struct {
	Qty, AvgPrice        float64
	StopLoss, TakeProfit *float64
	Exits                *exits
	Leverage             int     // perp: 1 and up; 0 in a standard account
	Funding              float64 // perp: net funding since the position opened
}

type Engine struct {
	Guard  Guard             // the user's own rules; set before the engine serves, nil = none
	Worked func(what string) // told after each whole pass of the watcher; set before it runs, nil = nobody

	db     *pgxpool.Pool
	market *market.Client

	fundingMu sync.Mutex // one funding pass at a time (funding.go)
	funding   map[string]*fundingSeries
}

func NewEngine(db *pgxpool.Pool, m *market.Client) *Engine {
	return &Engine{db: db, market: m}
}

// order is a validated instruction for execute.
type order struct {
	symbol, side         string
	qty, notional        float64  // qty when > 0, else notional in USD
	closeAll             bool     // trade the whole position; side and qty come from it
	expectQty            *float64 // refuse a close (ErrPositionChanged) of a position that is another size by now
	closePct, closeQty   float64  // closeAll for a part of it: this share, or this much and at most all of it
	target               int      // the scale-out target this fills, from 1
	reduceOnly           bool     // qty orders: only take off what the position still has
	stopLoss, takeProfit *float64
	exits                *ExitPlan
	leverage             *int
	source, note         string
	proposalID, refID    *string
	accept               []string
	byHand               bool
	guard                Guard
	sure                 *int
}

// Order validates and fills a market order, returning the trade and the
// updated portfolio. Callers outside HTTP (aipf, chat) go through the same checks.
func (e *Engine) Order(ctx context.Context, userID string, req OrderRequest) (Trade, Portfolio, error) {
	trades, p, err := e.Orders(ctx, userID, []OrderRequest{req})
	if err != nil {
		return Trade{}, Portfolio{}, err
	}
	return trades[0], p, nil
}

func validateOrder(req OrderRequest) (order, error) {
	info, ok := market.Lookup(req.Symbol)
	if !ok {
		return order{}, invalid("unknown symbol %q", req.Symbol)
	}
	o := order{symbol: info.Symbol, side: req.Side, stopLoss: req.StopLoss, takeProfit: req.TakeProfit, leverage: req.Leverage,
		source: cmp.Or(req.Source, "manual"), note: strings.TrimSpace(req.Note), refID: req.RefID, reduceOnly: req.ReduceOnly, proposalID: req.ProposalID,
		accept: req.Accept, byHand: req.ByHand, sure: req.Sure}
	if !req.Exits.empty() {
		o.exits = new(*req.Exits)
	}
	switch {
	case o.side != "buy" && o.side != "sell":
		return order{}, invalid("side must be buy or sell")
	case (req.Notional == nil) == (req.Qty == nil):
		return order{}, invalid("give exactly one of notional or qty")
	case req.Notional != nil && !(*req.Notional >= 10):
		return order{}, invalid("notional must be at least $10")
	case req.Qty != nil && !(*req.Qty > 0):
		return order{}, invalid("qty must be positive")
	case req.StopLoss != nil && !(*req.StopLoss > 0), req.TakeProfit != nil && !(*req.TakeProfit > 0):
		return order{}, invalid("stopLoss and takeProfit must be positive prices")
	case len(o.note) > 500:
		return order{}, invalid("note is too long")
	case strings.ContainsRune(o.note, 0): // Postgres rejects NUL
		return order{}, invalid("note has an invalid character")
	case len(req.Accept) > 20:
		return order{}, invalid("accept names too many rules")
	}
	switch o.source {
	case "manual", "copilot", "agent", "portfolio", "autopilot", "alert", "copy":
	default:
		return order{}, invalid("source must be manual, copilot, agent, portfolio, autopilot, alert or copy")
	}
	if req.Qty != nil {
		o.qty = *req.Qty
	} else {
		o.notional = *req.Notional
	}
	if err := CheckSure(req.Sure); err != nil {
		return order{}, err
	}
	return o, checkProposal(req.ProposalID)
}

func checkProposal(id *string) error {
	if id != nil {
		if _, err := uuid.Parse(*id); err != nil || len(*id) != 36 { // canonical 8-4-4-4-12 only
			return invalid("proposalId must be a UUID.")
		}
	}
	return nil
}

// Orders fills a basket atomically under one account lock and one price
// snapshot. A failed leg rolls back all positions, cash and trade records.
func (e *Engine) Orders(ctx context.Context, userID string, reqs []OrderRequest) ([]Trade, Portfolio, error) {
	return e.OrdersTx(ctx, userID, reqs, nil)
}

// OrdersTx is Orders with book run on the fills, and the portfolio they leave,
// just before the commit: what it writes on tx is stored with the fills, and
// its error undoes them.
func (e *Engine) OrdersTx(ctx context.Context, userID string, reqs []OrderRequest, book func(tx pgx.Tx, trades []Trade, p Portfolio) error) ([]Trade, Portfolio, error) {
	orders := make([]order, len(reqs))
	for i, req := range reqs {
		o, err := validateOrder(req)
		if err != nil {
			return nil, Portfolio{}, err
		}
		if err := e.measure(ctx, o.symbol, o.exits); err != nil { // before the transaction: it may read candles
			return nil, Portfolio{}, err
		}
		orders[i] = o
	}
	return e.executeTx(ctx, userID, book, orders...)
}

// Close flattens the whole position at market. source is "manual" from the
// API, or "stop_loss"/"take_profit" from the watcher.
func (e *Engine) Close(ctx context.Context, userID, symbol, source string) (Trade, Portfolio, error) {
	info, ok := market.Lookup(symbol)
	if !ok {
		return Trade{}, Portfolio{}, invalid("unknown symbol %q", symbol)
	}
	trades, p, err := e.execute(ctx, userID, order{symbol: info.Symbol, closeAll: true, source: cmp.Or(source, "manual")})
	if err != nil {
		return Trade{}, Portfolio{}, err
	}
	return trades[0], p, nil
}

// execute fills orders atomically under one price snapshot, inside a
// transaction that locks the user's account row, so a user's orders are
// serialized. The portfolio is the state it commits.
func (e *Engine) execute(ctx context.Context, userID string, orders ...order) ([]Trade, Portfolio, error) {
	return e.executeTx(ctx, userID, nil, orders...)
}

// executeTx is execute with book run before the commit (nil: nothing).
func (e *Engine) executeTx(ctx context.Context, userID string, book func(pgx.Tx, []Trade, Portfolio) error, orders ...order) ([]Trade, Portfolio, error) {
	symbols := make([]string, len(orders))
	for i, o := range orders {
		symbols[i] = o.symbol
	}
	marks, halted, err := e.marks(ctx, symbols...)
	if err != nil {
		return nil, Portfolio{}, err
	}
	if len(orders) > 0 && !orders[0].closeAll {
		e.Prepare(ctx, userID, symbols...)
	}
	tx, err := e.db.Begin(ctx)
	if err != nil {
		return nil, Portfolio{}, err
	}
	defer tx.Rollback(ctx)
	acct, positions, err := load(ctx, tx, userID, true)
	if err != nil {
		return nil, Portfolio{}, err
	}
	trades := make([]Trade, 0, len(orders))
	for _, o := range orders {
		o.guard = e.Guard
		t, err := fillOrder(ctx, tx, userID, o, &acct, positions, marks, halted)
		if err != nil {
			return nil, Portfolio{}, err
		}
		trades = append(trades, t)
	}
	p := buildPortfolio(acct, positions, marks, halted)
	if book != nil {
		if err := book(tx, trades, p); err != nil {
			return nil, Portfolio{}, err
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, Portfolio{}, fmt.Errorf("%w: %w", ErrCommit, err)
	}
	return trades, p, nil
}

// leg is an order worked out against a snapshot of the account and not booked yet.
type leg struct {
	order // side and qty are the ones that fill
	price float64
	fill  Fill
	next  position // Qty 0 = flat
}

// apply books l on the snapshot.
func (l leg) apply(acct *account, positions map[string]position) {
	acct.Cash += l.fill.CashDelta
	acct.RealizedPnl += l.fill.Realized
	acct.Revision++
	if l.next.Qty == 0 {
		delete(positions, l.symbol)
	} else {
		positions[l.symbol] = l.next
	}
}

// decide validates one order and works out its fill, changing nothing.
func decide(o order, acct account, positions map[string]position, marks map[string]float64, halted map[string]bool) (leg, error) {
	if err := acct.checkPerpOrder(o.symbol, o.leverage); err != nil {
		return leg{}, err
	}
	mark, ok := marks[o.symbol]
	if !ok { // Binance stopped quoting the pair (market.Assets dropped it)
		return leg{}, fmt.Errorf("%w: no live price for %s", market.ErrUpstream, o.symbol)
	}
	pos := positions[o.symbol]
	if o.closeAll || o.closePct > 0 || o.closeQty > 0 {
		if pos.Qty == 0 {
			return leg{}, ErrNoPosition
		}
		if otherSize(pos.Qty, o.expectQty) {
			return leg{}, ErrPositionChanged
		}
		switch o.qty, o.side = math.Abs(pos.Qty), "buy"; {
		case o.closeAll:
		case o.closeQty > 0:
			o.qty = min(o.closeQty, o.qty)
		default:
			o.qty *= o.closePct / 100
		}
		if pos.Qty > 0 {
			o.side = "sell"
		}
	}
	price := FillPrice(mark, o.side == "buy")
	qty := o.qty
	if qty == 0 {
		qty = o.notional / price
	}
	signed := qty
	if o.side == "sell" {
		signed = -qty
	}
	if o.source == "manual" && (o.closePct > 0 || o.closeQty > 0) && qty < math.Abs(pos.Qty) && qty*price < minClose {
		return leg{}, invalid("Close at least $%d of the position, or all of it.", minClose)
	}
	if o.reduceOnly {
		if signed*pos.Qty >= 0 || qty > math.Abs(pos.Qty)*(1+1e-9) {
			return leg{}, ErrPositionChanged
		}
		if qty > math.Abs(pos.Qty) { // float rounding of the caller's own sum
			qty, signed = math.Abs(pos.Qty), -pos.Qty
		}
	}
	f := BookAt(pos.Qty, pos.AvgPrice, signed, price, acct.feeRateOn(o.symbol))
	if pos.Qty == 0 && f.Qty == 0 {
		return leg{}, invalid("qty is too small to trade")
	}
	// A halted pair fills only what shrinks the position on its side. A flip
	// that leaves under $10 (the minimum order) counts: "sell it all" by
	// notional overshoots by the slippage. A stale quote feed fills nothing.
	if info, _ := market.Lookup(o.symbol); halted[o.symbol] && info.QuoteFeed() {
		return leg{}, &HaltedError{Symbol: o.symbol}
	}
	if halted[o.symbol] && !(math.Abs(f.Qty) <= math.Abs(pos.Qty) && (f.Qty*pos.Qty >= 0 || math.Abs(f.Qty)*price < 10)) {
		return leg{}, &HaltedError{Symbol: o.symbol}
	}

	// Protective orders: keep the existing ones unless the side changed, then
	// apply the new ones, checked against the resulting side.
	next := position{Qty: f.Qty, AvgPrice: f.AvgPrice}
	if f.Qty != 0 && (f.Qty > 0) == (pos.Qty > 0) {
		next.StopLoss, next.TakeProfit = pos.StopLoss, pos.TakeProfit
		next.Funding, next.Exits = pos.Funding, pos.Exits
	}
	grows := math.Abs(f.Qty) > math.Abs(pos.Qty)
	if acct.Mode == ModePerp {
		next.Leverage = cmp.Or(pos.Leverage, min(perpDefaultLeverage, perpTermsFor(o.symbol).MaxLeverage))
		if o.leverage != nil && grows {
			next.Leverage = *o.leverage
		}
	}
	if o.stopLoss != nil || o.takeProfit != nil {
		long := f.Qty > 0
		switch {
		case f.Qty == 0:
			return leg{}, invalid("this order leaves no position to attach a stop or target to")
		case o.stopLoss != nil && long && *o.stopLoss >= price:
			return leg{}, invalid("stopLoss must be below the price for a long")
		case o.stopLoss != nil && !long && *o.stopLoss <= price:
			return leg{}, invalid("stopLoss must be above the price for a short")
		case o.takeProfit != nil && long && *o.takeProfit <= price:
			return leg{}, invalid("takeProfit must be above the price for a long")
		case o.takeProfit != nil && !long && *o.takeProfit >= price:
			return leg{}, invalid("takeProfit must be below the price for a short")
		}
		next.StopLoss = cmp.Or(o.stopLoss, next.StopLoss)
		next.TakeProfit = cmp.Or(o.takeProfit, next.TakeProfit)
	}
	if o.exits != nil {
		if f.Qty == 0 {
			return leg{}, invalid("this order leaves no position to attach exits to")
		}
		x, err := o.exits.resolve(next, price, next.Exits)
		if err != nil {
			return leg{}, err
		}
		next.Exits = x
	}
	if o.target > 0 && next.Exits != nil {
		next.Exits = next.Exits.clone()
		next.Exits.Targets[o.target-1].Fill = &targetFill{At: time.Now().UTC(), Qty: qty, Price: price, Realized: f.Realized}
	}
	if !halted[o.symbol] { // a frozen price moves no stop
		next.advance(mark, acct.feeRateOn(o.symbol))
	}

	// Risk: trades that grow exposure must leave gross ≤ 2 × equity and
	// equity > 0. Reducing and closing are always allowed, so stops can fire.
	// Written to fail closed: a qty that overflows makes equity NaN.
	// A perp account's rule is margin instead: equity ≥ Σ initial margin.
	if grows {
		after := make(map[string]position, len(positions)+1)
		for sym, p := range positions {
			after[sym] = p
		}
		after[o.symbol] = next
		if acct.Mode == ModePerp {
			if equity, initial, _ := margin(acct.Cash+f.CashDelta, after, marks); !(equity > 0 && equity >= initial) {
				return leg{}, &MarginError{Need: initial, Have: equity}
			}
		} else if equity, gross := exposure(acct.Cash+acct.Staked+f.CashDelta, after, marks); !(equity > 0 && gross <= maxGross*equity) {
			return leg{}, ErrInsufficient
		}
	}
	o.qty = qty
	return leg{o, price, f, next}, nil
}

// fillOrder books one leg in the caller's transaction and updates its in-memory
// snapshot, so subsequent legs use the resulting exposure and buying power.
func fillOrder(ctx context.Context, tx pgx.Tx, userID string, o order, acct *account, positions map[string]position,
	marks map[string]float64, halted map[string]bool) (Trade, error) {
	was := positions[o.symbol].Qty
	l, err := decide(o, *acct, positions, marks, halted)
	if err != nil {
		return Trade{}, err
	}
	o, f, next := l.order, l.fill, l.next
	// The user's own rules come last: they only ever see an order that would fill.
	var record func(tradeID string) error
	if mark := marks[o.symbol]; o.guard != nil && AddsRisk(was, f.Qty, mark) {
		record, err = o.guard.Check(ctx, tx, Growth{UserID: userID, Before: buildPortfolio(*acct, positions, marks, halted), Symbol: o.symbol, Side: o.side, Source: o.source,
			ByHand: o.byHand, Qty: o.qty, Price: mark, StopLoss: next.StopLoss, TakeProfit: next.planTarget(), Leverage: o.leverage, Accept: o.accept})
		if err != nil {
			return Trade{}, err
		}
	}
	if f.Qty == 0 {
		_, err = tx.Exec(ctx, "delete from positions where user_id = $1 and symbol = $2", userID, o.symbol)
	} else {
		_, err = tx.Exec(ctx, `
			insert into positions (user_id, symbol, qty, avg_price, stop_loss, take_profit, leverage, funding, exits)
			values ($1, $2, $3, $4, $5, $6, nullif($7::int, 0), $8, $9)
			on conflict (user_id, symbol) do update set qty = excluded.qty, avg_price = excluded.avg_price,
				stop_loss = excluded.stop_loss, take_profit = excluded.take_profit, leverage = excluded.leverage,
				funding = excluded.funding, exits = excluded.exits, updated_at = now()`,
			userID, o.symbol, next.Qty, next.AvgPrice, next.StopLoss, next.TakeProfit, next.Leverage, next.Funding, next.Exits)
	}
	if err != nil {
		return Trade{}, err
	}
	if f.Qty*was <= 0 && was != 0 { // the position ended: closed, or the other way now
		if err := cancelSteps(ctx, tx, userID, o.symbol); err != nil {
			return Trade{}, err
		}
	}
	if _, err := tx.Exec(ctx, `update accounts set cash = cash + $2, realized_pnl = realized_pnl + $3, revision = revision + 1,
		updated_at = now() where user_id = $1`, userID, f.CashDelta, f.Realized); err != nil {
		return Trade{}, err
	}
	t := Trade{Symbol: o.symbol, Side: o.side, Qty: o.qty, Price: l.price, Notional: o.qty * l.price, Fee: f.Fee,
		RealizedPnl: f.Realized, Source: o.source, Note: o.note}
	// Stamped now, under the account lock: now() is when the transaction began,
	// which can predate a request that took the lock first. seq breaks ties.
	if err := tx.QueryRow(ctx, `
		insert into trades (user_id, symbol, side, qty, price, notional, fee, realized_pnl, source, note, proposal_id, ref_id, created_at,
			stop_loss, take_profit, leverage, levels_recorded, stop_auto)
		values ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, clock_timestamp(), $13, $14, nullif($15::int, 0), true, $16) returning id, created_at`,
		userID, t.Symbol, t.Side, t.Qty, t.Price, t.Notional, t.Fee, t.RealizedPnl, t.Source, t.Note, o.proposalID, o.refID,
		next.StopLoss, next.planTarget(), next.Leverage, next.Exits != nil && next.stopKind() != "" && next.stopKind() != "fixed",
	).Scan(&t.ID, &t.CreatedAt); err != nil {
		if pg := (*pgconn.PgError)(nil); errors.As(err, &pg) && pg.Code == "23505" && pg.ConstraintName == "trades_proposal" {
			return Trade{}, ErrProposalFilled
		}
		return Trade{}, err
	}
	if err := keepSure(ctx, tx, userID, o.sure, t, was, f.Qty); err != nil {
		return Trade{}, err
	}
	if record != nil {
		if err := record(t.ID); err != nil {
			return Trade{}, err
		}
	}
	l.apply(acct, positions)
	if err := coverShortfall(ctx, tx, userID, acct, positions); err != nil {
		return Trade{}, err
	}
	return t, nil
}

// load creates the account on first use and reads it with its positions;
// writers take an exclusive lock and readers take a shared lock. Both retain
// the lock through the positions read, so cash and holdings cannot be mixed.
func load(ctx context.Context, q pgx.Tx, userID string, forUpdate bool) (account, map[string]position, error) {
	if _, err := q.Exec(ctx, "insert into accounts (user_id) values ($1) on conflict do nothing", userID); err != nil {
		return account{}, nil, err
	}
	lock := " for share"
	if forUpdate {
		lock = " for update"
	}
	return loadAccount(ctx, q, userID, lock)
}

// loadAccount also supports a read-only repeatable snapshot (lock=""). An
// absent account is its default empty view, never a lazy write on that path.
func loadAccount(ctx context.Context, q pgx.Tx, userID, lock string) (account, map[string]position, error) {
	var a account
	err := q.QueryRow(ctx, "select cash, starting_balance, realized_pnl, revision, mode, funding, funding_missed, liquidation_paused_at from accounts where user_id = $1"+lock, userID).
		Scan(&a.Cash, &a.StartingBalance, &a.RealizedPnl, &a.Revision, &a.Mode, &a.Funding, &a.FundingMissed, &a.PausedAt)
	if errors.Is(err, pgx.ErrNoRows) && lock == "" {
		return account{Cash: StartingBalance, StartingBalance: StartingBalance, Mode: ModeStandard}, map[string]position{}, nil
	}
	if err != nil {
		return a, nil, err
	}
	// Read stakes in the same transaction as cash: writer locks or the read-only
	// repeatable snapshot keep settlement and reset changes consistent.
	if err := q.QueryRow(ctx, "select coalesce(sum(cost), 0) from market_positions where user_id = $1 and status = 'open'", userID).Scan(&a.Staked); err != nil {
		return a, nil, err
	}
	rows, err := q.Query(ctx, "select symbol, qty, avg_price, stop_loss, take_profit, coalesce(leverage, 0), funding, exits from positions where user_id = $1", userID)
	if err != nil {
		return a, nil, err
	}
	defer rows.Close()
	positions := map[string]position{}
	for rows.Next() {
		var sym string
		var p position
		if err := rows.Scan(&sym, &p.Qty, &p.AvgPrice, &p.StopLoss, &p.TakeProfit, &p.Leverage, &p.Funding, &p.Exits); err != nil {
			return a, nil, err
		}
		positions[sym] = p
	}
	return a, positions, rows.Err()
}

// marks are the last prices by symbol, a halted pair's included (it is valued
// at its last trade), and the halted symbols: one Assets snapshot, with the
// quote-feed rows among fill (the symbols about to fill) read fresh
// (market.FillAssets), so a fill never uses a Yahoo read over a minute old
// when a newer one can be had.
func (e *Engine) marks(ctx context.Context, fill ...string) (map[string]float64, map[string]bool, error) {
	assets, err := e.market.Assets(ctx)
	if err != nil {
		return nil, nil, err
	}
	marks, halted := make(map[string]float64, len(assets)), map[string]bool{}
	for _, a := range assets {
		marks[a.Symbol] = a.Price
		if a.Halted {
			halted[a.Symbol] = true
		}
	}
	if len(fill) > 0 {
		fresh, err := e.market.FillAssets(ctx, fill)
		if err != nil && ctx.Err() == nil {
			slog.Warn("paper: fresh quote unavailable; filling at the last one", "err", err)
		}
		for sym, a := range fresh {
			marks[sym] = a.Price
			if a.Halted {
				halted[sym] = true
			} else {
				delete(halted, sym)
			}
		}
	}
	return marks, halted, nil
}

func (e *Engine) Portfolio(ctx context.Context, userID string) (Portfolio, error) {
	p, _, err := e.snapshot(ctx, userID)
	return p, err
}

// Trades returns the newest trades first, each with its ref (see refs);
// limit is clamped to 1..200 (default 50).
func (e *Engine) Trades(ctx context.Context, userID string, limit int) ([]Trade, error) {
	return e.TradesFiltered(ctx, userID, TradeFilter{Limit: limit})
}

// TradesFiltered applies ownership and the optional configured symbol before
// limiting newest booked fills. Existing HTTP defaults and the 200-row cap stay.
func (e *Engine) TradesFiltered(ctx context.Context, userID string, filter TradeFilter) ([]Trade, error) {
	limit := filter.Limit
	if limit <= 0 {
		limit = 50
	}
	symbol := ""
	if filter.Symbol != "" {
		info, ok := market.Lookup(filter.Symbol)
		if !ok {
			return nil, invalid("unknown symbol %q", filter.Symbol)
		}
		symbol = info.Symbol
	}
	trades, _, err := e.tradesPage(ctx, userID, symbol, min(limit, 200), nil)
	return trades, err
}

// Reset restores the starting balance and deletes positions, trades and
// prediction-market positions. It needs no prices: with no positions left,
// equity is the cash. The account keeps its mode. The trading journal keeps a
// copy of the fills (journal_fills), so its round trips and notes outlive it.
func (e *Engine) Reset(ctx context.Context, userID string) (Portfolio, error) {
	return e.ResetTo(ctx, userID, "")
}

// ResetTo is Reset into mode, the only way an account changes its rules;
// "" keeps the current one.
func (e *Engine) ResetTo(ctx context.Context, userID, mode string) (Portfolio, error) {
	if mode != "" && mode != ModeStandard && mode != ModePerp {
		return Portfolio{}, invalid("mode must be standard or perp")
	}
	var a account
	if err := pgx.BeginFunc(ctx, e.db, func(tx pgx.Tx) (err error) {
		a, err = resetTo(ctx, tx, userID, mode)
		return err
	}); err != nil {
		return Portfolio{}, err
	}
	return buildPortfolio(a, nil, nil, nil), nil
}

// ResetTx is Reset inside the caller's transaction (the admin console commits
// it together with its audit row).
func ResetTx(ctx context.Context, tx pgx.Tx, userID string) error {
	_, err := reset(ctx, tx, userID)
	return err
}

func reset(ctx context.Context, tx pgx.Tx, userID string) (account, error) {
	return resetTo(ctx, tx, userID, "")
}

// resetTo does the work under the account lock and returns the reset account,
// its revision bumped like every other account mutation.
func resetTo(ctx context.Context, tx pgx.Tx, userID, mode string) (account, error) {
	var a account
	if _, _, err := load(ctx, tx, userID, true); err != nil {
		return a, err
	}
	for _, sql := range []string{
		`with reset as materialized (select clock_timestamp() as t), fills as (
			insert into journal_fills (id, user_id, reset_at, symbol, side, qty, price, fee, source, note, stop_loss, take_profit, leverage, levels_recorded, stop_auto, created_at, seq)
			select id, user_id, reset.t, symbol, side, qty, price, fee, source, note, stop_loss, take_profit, leverage, levels_recorded, stop_auto, created_at, seq from trades, reset where user_id = $1)
		insert into journal_funding (user_id, reset_at, symbol, at, amount)
			select user_id, reset.t, symbol, at, amount from perp_cash, reset where user_id = $1 and kind = 'funding'`,
		"delete from positions where user_id = $1", "delete from trades where user_id = $1",
		"delete from market_positions where user_id = $1", "delete from perp_cash where user_id = $1",
		"delete from plan_latches where user_id = $1"} { // a new account has not reached the loss limits yet
		if _, err := tx.Exec(ctx, sql, userID); err != nil {
			return a, err
		}
	}
	if err := cancelSteps(ctx, tx, userID, ""); err != nil {
		return a, err
	}
	err := tx.QueryRow(ctx, `update accounts set cash = starting_balance, realized_pnl = 0, revision = revision + 1,
		mode = coalesce(nullif($2, ''), mode), funding = 0, funding_missed = 0, liquidation_paused_at = null, funded_to = date_trunc('hour', clock_timestamp(), 'UTC'),
		updated_at = now() where user_id = $1 returning cash, starting_balance, realized_pnl, revision, mode`, userID, mode,
	).Scan(&a.Cash, &a.StartingBalance, &a.RealizedPnl, &a.Revision, &a.Mode)
	return a, err
}

// RunWatcher works the exits of every position at the mark (stops, targets,
// trailing stops: checkStops in exits.go), then liquidates the perp accounts in breach of their margin (perp.go), every
// 15 s, until ctx ends. Marks come from the market cache. Beside it, funding
// is settled every minute, where a slow rate read cannot hold up a stop.
// ponytail: checks the last price only, so a wick between ticks is missed.
func (e *Engine) RunWatcher(ctx context.Context) {
	var wg sync.WaitGroup
	defer wg.Wait()
	wg.Go(func() { e.runFunding(ctx) })
	t := time.NewTicker(15 * time.Second)
	defer t.Stop()
	e.watch(ctx, t.C)
}

// watch checks stops on every tick until ctx ends; a failed check is logged
// and the next tick tries again.
func (e *Engine) watch(ctx context.Context, tick <-chan time.Time) {
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick:
			if err := e.checkStops(ctx); err == nil {
				e.worked("paper stops")
			} else if ctx.Err() == nil {
				slog.Error("paper watcher", "err", err)
			}
			// After the stops: one short of the liquidation price would have closed first.
			if err := e.checkLiquidations(ctx); err == nil {
				e.worked("paper liquidations")
			} else if ctx.Err() == nil {
				slog.Error("paper liquidation check", "err", err)
			}
		}
	}
}

func (e *Engine) worked(what string) {
	if e.Worked != nil {
		e.Worked(what)
	}
}
