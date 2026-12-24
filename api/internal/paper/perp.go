package paper

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"math"
	"net/http"
	"slices"

	"github.com/jackc/pgx/v5"

	"github.com/vincenttanjaya/Foretrade/api/internal/httpx"
	"github.com/vincenttanjaya/Foretrade/api/internal/market"
)

// An account's rule set (accounts.mode), chosen when it is reset so one
// history never mixes two. ModePerp is modelled on PopDEX's stock perpetuals:
// taker fee, leverage caps, cross margin, liquidation and hourly funding, all
// simulated. Nothing connects to the venue.
const (
	ModeStandard = "standard"
	ModePerp     = "perp"
)

// PERP TERMS: every venue number perp mode uses lives here, with where it came
// from. PopDEX's own pages (popdex.xyz/docs/product-docs/trading/fees,
// /margining, /listing-delisting) and API could not be opened when this was
// written, so nothing below was read on the venue itself. Replace a figure and
// its note together once the page can be read, and drop it from perpEstimates.
//
//	figure                         value   source
//	taker fee, VIP 0               0.032%  PopDEX docs /fees, as quoted by web search summaries, 2026-12-24
//	(maker fee, VIP 0              0.010%  same; unused: every paper fill takes)
//	cross margin only                      PopDEX docs /margining, same
//	liquidation at MM/equity 100%          PopDEX docs /margining, same
//	20x: perpReported symbols      20x     third-party trackers, 2026-12-24 (they list US500 and TECH100;
//	                                       SP500 and XYZ100 are the nearest contracts here)
//	other stocks and indices       10x     ESTIMATE: trackers say "up to 20x on selected markets", no figure
//	BTC and ETH                    20x     ESTIMATE
//	other coins                    5x      ESTIMATE, low because many are thin
//	maintenance margin             half the initial margin at maximum leverage: ESTIMATE, the usual perp rule
//	funding rate, price, interval  Hyperliquid's hourly rate for the same underlying: ESTIMATE (funding.go)
const (
	PerpFeeRate      = 0.00032
	perpTermsAsOf    = "2026-12-24"
	perpLevReported  = 20
	perpLevStock     = 10
	perpLevMajorCoin = 20
	perpLevCoin      = 5 // also the lowest cap: what buyingPower promises for any symbol
	perpMMRShare     = 0.5
)

var perpReported = map[string]bool{"NVDA": true, "TSLA": true, "GOOGL": true, "META": true, "COIN": true, "MSTR": true,
	"SP500": true, "XYZ100": true}

// perpEstimates tells the user which figures are ours. GET /api/portfolio/perp-rules serves it.
var perpEstimates = []string{
	"Maximum leverage is 20x where third-party trackers show it (NVDA, TSLA, GOOGL, META, COIN, MSTR and the two US indices). Every other cap is our estimate: 10x for other stocks and ETFs, 20x for BTC and ETH, 5x for other coins.",
	"Maintenance margin is our estimate: half the initial margin at maximum leverage, so 2.5% of the position at a 20x cap and 5% at a 10x cap.",
	"Funding uses Hyperliquid's hourly rate as an estimate. PopDEX's own rate and interval differ by contract.",
	"Prices are Hyperliquid's marks for the same stock, not PopDEX's, nights and weekends included.",
	"PopDEX lowers maximum leverage as a position grows. That is not simulated.",
}

// PerpRulesText is perp mode's rules for a model, in place of the standard ones.
func PerpRulesText() string {
	return fmt.Sprintf(`- It uses perp exchange rules modelled on PopDEX, not the standard ones. Still paper: nothing reaches a venue. For this user these rules replace any 2x exposure limit and 0.1%% fee.
- Fee %.3f%% taker on every fill, plus 0.02%% slippage. Maximum leverage: %dx on NVDA, TSLA, GOOGL, META, COIN, MSTR, SP500 and XYZ100; %dx on other stocks and ETFs; %dx on BTC and ETH; %dx on other coins. Listed stocks without a perp can't be traded.
- Margin is shared across every position (cross). An order that grows a position fills only while equity covers the initial margin of all positions (size / leverage). When total maintenance margin reaches equity, the server closes every position at market, checked every 15 seconds.
- Funding is charged hourly on open positions: longs pay when the rate is positive, shorts receive.
- get_portfolio returns perp.marginRatioPct (liquidation at 100), perp.freeMargin, and each position's perp.liquidationPrice and perp.funding. Read it before proposing a trade that grows exposure, and name the liquidation price when a stop sits beyond it. At 20x a 5%% move against a full-size position takes its whole margin, and liquidation comes before that.
- The caps other than the 20x stocks, the maintenance margin and the funding rate are Foretrade's estimates, not the venue's published figures. Say so when you quote them.`,
		PerpFeeRate*100, perpLevReported, perpLevStock, perpLevMajorCoin, perpLevCoin)
}

// perpTerms are one contract's margin terms.
// ponytail: one tier per symbol; PopDEX lowers the cap as the position grows, add tiers when its table can be read.
type perpTerms struct {
	MaxLeverage     int     `json:"maxLeverage"`
	MaintenanceRate float64 `json:"maintenanceRate"` // of the position's value
	Reported        bool    `json:"reported"`        // the cap was seen on third-party trackers; false = our estimate
}

// perpTermsOf is info's terms in a perp account; ok is false for what has no
// perp here (a listed stock priced from Yahoo).
func perpTermsOf(info market.AssetInfo) (perpTerms, bool) {
	t := perpTerms{MaxLeverage: perpLevCoin}
	switch {
	case info.Symbol == "" || info.QuoteFeed():
		return perpTerms{}, false
	case perpReported[info.Symbol]:
		t.MaxLeverage, t.Reported = perpLevReported, true
	case info.Perp():
		t.MaxLeverage = perpLevStock
	case info.Symbol == "BTC" || info.Symbol == "ETH":
		t.MaxLeverage = perpLevMajorCoin
	}
	t.MaintenanceRate = perpMMRShare / float64(t.MaxLeverage)
	return t, true
}

func perpTermsFor(symbol string) perpTerms {
	info, _ := market.Lookup(symbol)
	t, _ := perpTermsOf(info)
	return t
}

func noPerp(symbol string) error {
	return invalid("%s has no perpetual here, so an account on perp exchange rules can't trade it. Reset to standard rules to trade it", symbol)
}

// checkPerpOrder is the mode's own admission rule for an order, before any
// price: the instrument, and the leverage it asks for.
func (a account) checkPerpOrder(symbol string, leverage *int) error {
	info, _ := market.Lookup(symbol)
	if a.Mode != ModePerp {
		if leverage != nil {
			return invalid("leverage needs an account on perp exchange rules; this one uses standard rules")
		}
		return nil
	}
	terms, ok := perpTermsOf(info)
	switch {
	case !ok:
		return noPerp(info.Symbol)
	case leverage != nil && (*leverage < 1 || *leverage > terms.MaxLeverage):
		return invalid("leverage for %s must be a whole number from 1 to %d", info.Symbol, terms.MaxLeverage)
	}
	return nil
}

// Untradable is why the account's rules refuse symbol outright, "" when they don't.
func (p Portfolio) Untradable(symbol string) string {
	if err := (account{Mode: p.Mode}).checkPerpOrder(symbol, nil); err != nil {
		return err.Error()
	}
	return ""
}

func (a account) feeRate() float64 {
	if a.Mode == ModePerp {
		return PerpFeeRate
	}
	return FeeRate
}

// MarginError is ErrInsufficient in a perp account: the order would need more
// initial margin than the equity left after it.
type MarginError struct{ Need, Have float64 }

func (e *MarginError) Error() string {
	return fmt.Sprintf("Not enough margin: open positions would need %s of initial margin after this order and the account would have %s.",
		Money(e.Need), Money(max(e.Have, 0)))
}
func (e *MarginError) Is(target error) bool { return target == ErrInsufficient }

// Insufficient is the refusal of new exposure worth amount in any symbols,
// under the account's own rules.
func (p Portfolio) Insufficient(amount float64) error {
	if p.Perp == nil {
		return ErrInsufficient
	}
	return &MarginError{Need: p.Perp.MarginUsed + amount/perpLevCoin, Have: p.Perp.MarginEquity}
}

// InsufficientMessage explains an ErrInsufficient under the account's own rules.
func InsufficientMessage(err error) string {
	if m := (*MarginError)(nil); errors.As(err, &m) && finite(m.Need) && finite(m.Have) {
		return m.Error()
	}
	return "Not enough buying power: gross exposure may not exceed 2× equity."
}

func finite(x float64) bool { return !math.IsNaN(x) && !math.IsInf(x, 0) }

// margin is a perp account's collateral and requirements at the marks, cross
// margined over every position: equity = cash + Σ qty × mark. Open prediction
// stakes are left out: they are spent, not collateral.
func margin(cash float64, positions map[string]position, marks map[string]float64) (equity, initial, maintenance float64) {
	equity = cash
	for sym, p := range positions {
		value := p.Qty * markOf(marks, sym, p)
		terms := perpTermsFor(sym)
		equity += value
		initial += math.Abs(value) / float64(max(p.Leverage, 1))
		maintenance += math.Abs(value) * terms.MaintenanceRate
	}
	return equity, initial, maintenance
}

// liquidationPrice is the mark of one position at which the whole account is
// liquidated, every other mark unchanged: the p that solves
// equity + qty × (p − mark) = maintenance of the others + |qty| × p × rate.
// nil when no price of this position alone gets there.
func liquidationPrice(equity, maintenance, qty, mark, rate float64) *float64 {
	size := math.Abs(qty)
	others := maintenance - size*mark*rate
	p := (qty*mark - (equity - others)) / (qty - size*rate)
	if !(p > 0) || !finite(p) {
		return nil
	}
	return &p
}

// PerpAccount is a perp account's margin state (Portfolio.perp).
type PerpAccount struct {
	FeeRate           float64  `json:"feeRate"`
	MarginEquity      float64  `json:"marginEquity"`      // equity − open prediction stakes: the collateral
	MarginUsed        float64  `json:"marginUsed"`        // Σ initial margin
	FreeMargin        float64  `json:"freeMargin"`        // what new positions can use, floored at 0
	MaintenanceMargin float64  `json:"maintenanceMargin"` // Σ maintenance margin
	MarginRatioPct    *float64 `json:"marginRatioPct"`    // maintenance ÷ margin equity; liquidation at 100, null with nothing open
	Funding           float64  `json:"funding"`           // net funding since the reset, < 0 = paid
	FundingMissed     int      `json:"fundingMissedHours"`
	Unpriced          []string `json:"unpriced"` // positions without a live mark: liquidation waits for them
}

// PerpPosition is one position's margin state (Position.perp).
type PerpPosition struct {
	Leverage          int      `json:"leverage"`
	MaxLeverage       int      `json:"maxLeverage"`
	MarginUsed        float64  `json:"marginUsed"`
	MaintenanceMargin float64  `json:"maintenanceMargin"`
	LiquidationPrice  *float64 `json:"liquidationPrice"` // cross margin, every other mark unchanged
	Funding           float64  `json:"funding"`          // since it opened, < 0 = paid
}

// addMargin fills p's perp fields and its buying power: the notional any
// symbol can still take, so the lowest leverage cap times the free margin.
func (p *Portfolio) addMargin(a account, positions map[string]position, marks map[string]float64) {
	equity, initial, maintenance := margin(a.Cash, positions, marks)
	m := &PerpAccount{FeeRate: PerpFeeRate, MarginEquity: equity, MarginUsed: initial, FreeMargin: max(equity-initial, 0),
		MaintenanceMargin: maintenance, Funding: a.Funding, FundingMissed: a.FundingMissed, Unpriced: []string{}}
	if len(positions) > 0 {
		ratio := 1000.0 // equity gone: a cap JSON can carry
		if equity > 0 {
			ratio = min(maintenance/equity*100, ratio)
		}
		m.MarginRatioPct = &ratio
	}
	for i := range p.Positions {
		x := &p.Positions[i]
		pos, terms := positions[x.Symbol], perpTermsFor(x.Symbol)
		if _, ok := marks[x.Symbol]; !ok {
			m.Unpriced = append(m.Unpriced, x.Symbol)
		}
		value := math.Abs(x.MarketValue)
		x.Perp = &PerpPosition{Leverage: pos.Leverage, MaxLeverage: terms.MaxLeverage, MarginUsed: value / float64(max(pos.Leverage, 1)),
			MaintenanceMargin: value * terms.MaintenanceRate, Funding: pos.Funding,
			LiquidationPrice: liquidationPrice(equity, maintenance, x.Qty, x.MarkPrice, terms.MaintenanceRate)}
	}
	p.Perp, p.BuyingPower = m, m.FreeMargin*perpLevCoin
}

// breached reports that the account must be liquidated: maintenance margin has
// reached its equity, on live marks only.
// ponytail: one position without a live mark (halted, delisted) pauses the check for the whole
// cross-margined account, since its equity is unknown; value it at an index price if one is ever read.
func breached(a account, positions map[string]position, marks map[string]float64, halted map[string]bool) bool {
	if a.Mode != ModePerp || len(positions) == 0 {
		return false
	}
	for sym := range positions {
		if !(marks[sym] > 0) || halted[sym] {
			return false
		}
	}
	equity, _, maintenance := margin(a.Cash, positions, marks)
	return maintenance >= equity
}

// checkLiquidations liquidates every perp account whose maintenance margin has
// reached its equity, on the watcher's loop and marks.
func (e *Engine) checkLiquidations(ctx context.Context) error {
	rows, err := e.db.Query(ctx, `select user_id::text from accounts a where mode = 'perp'
		and exists (select 1 from positions p where p.user_id = a.user_id) order by user_id`)
	if err != nil {
		return err
	}
	users, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil || len(users) == 0 {
		return err // no perp position: no market call
	}
	marks, halted, err := e.marks(ctx)
	if err != nil {
		return err
	}
	for _, user := range users {
		if err := e.liquidate(ctx, user, marks, halted); err != nil && ctx.Err() == nil {
			slog.Error("paper liquidation", "user", user, "err", err)
		}
	}
	return nil
}

// liquidate closes every position at the marks, with slippage and the taker
// fee, if the account is still in breach under its lock. What a price gap took
// beyond the collateral is written off (coverShortfall), as the venue's
// insurance fund would, so the account ends at zero, never below.
func (e *Engine) liquidate(ctx context.Context, userID string, marks map[string]float64, halted map[string]bool) error {
	return pgx.BeginFunc(ctx, e.db, func(tx pgx.Tx) error {
		acct, positions, err := load(ctx, tx, userID, true)
		if err != nil || !breached(acct, positions, marks, halted) {
			return err
		}
		equity, _, maintenance := margin(acct.Cash, positions, marks)
		note := fmt.Sprintf("Liquidated: maintenance margin %s reached the account's equity %s", Money(maintenance), signedMoney(equity))
		for _, sym := range slices.Sorted(maps.Keys(positions)) {
			if _, err := fillOrder(ctx, tx, userID, order{symbol: sym, closeAll: true, source: "liquidation", note: note},
				&acct, positions, marks, halted); err != nil {
				return err
			}
		}
		return nil // the last fill wrote off what the collateral could not pay (coverShortfall)
	})
}

// signedMoney is Money for an amount that can be negative: "-$12.50".
func signedMoney(x float64) string {
	if x < 0 {
		return "-" + Money(-x)
	}
	return Money(x)
}

// addCash books a realized cash movement that is not a trade.
func addCash(ctx context.Context, tx pgx.Tx, userID string, acct *account, amount float64) error {
	_, err := tx.Exec(ctx, `update accounts set cash = cash + $2, realized_pnl = realized_pnl + $2, revision = revision + 1,
		updated_at = now() where user_id = $1`, userID, amount)
	acct.Cash += amount
	acct.RealizedPnl += amount
	acct.Revision++
	return err
}

// Mode is the user's account mode; an account not created yet is standard.
func (e *Engine) Mode(ctx context.Context, userID string) (string, error) {
	mode := ModeStandard
	err := e.db.QueryRow(ctx, "select mode from accounts where user_id = $1", userID).Scan(&mode)
	if errors.Is(err, pgx.ErrNoRows) {
		err = nil
	}
	return mode, err
}

// CheckAutomation refuses, when it is created, an automated order the
// account's rules could never fill: an instrument without a perp, or leverage
// outside the symbol's cap or in a standard account. The engine checks again
// at every fill, since a reset can change the mode.
func (e *Engine) CheckAutomation(ctx context.Context, userID, symbol string, leverage *int) error {
	mode, err := e.Mode(ctx, userID)
	if err != nil {
		return err
	}
	return account{Mode: mode}.checkPerpOrder(symbol, leverage)
}

// handlePerpRules is GET /api/portfolio/perp-rules: the terms a perp account
// trades under and which of them are estimates.
func (e *Engine) handlePerpRules(w http.ResponseWriter, _ *http.Request) {
	symbols := map[string]perpTerms{}
	for _, a := range market.Universe {
		if t, ok := perpTermsOf(a); ok {
			symbols[a.Symbol] = t
		}
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"asOf": perpTermsAsOf, "feeRate": PerpFeeRate, "slippage": Slippage,
		"symbols": symbols, "estimates": perpEstimates})
}
