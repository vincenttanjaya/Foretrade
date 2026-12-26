package paper

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"math"
	"net/http"
	"slices"
	"strings"
	"time"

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

// perpEstimates tells the user where the mode departs from the venue, after
// the date of the terms (InForce().Says). GET /api/portfolio/perp-rules serves it.
var perpEstimates = []string{
	"PopDEX has no contract for some symbols here, such as PLTR and TSM. They use its most cautious table: 5x, and 12% maintenance margin.",
	"Funding is the hourly rate PopDEX settled for its contract. For symbols it doesn't list, and while its rate can't be read, Hyperliquid's rate within PopDEX's cap stands in.",
	"Coins are priced at Binance and the stocks Hyperliquid lists at Hyperliquid's marks, not PopDEX's, nights and weekends included. The stocks only PopDEX lists, such as AVGO and QQQ, are priced at its own marks.",
	"At a margin ratio of 100% everything is closed at market here. PopDEX closes only as much as it must while the ratio is below 160%, and from 160% takes over the whole account with nothing left for you.",
	"Only cross margin and the taker fee of the lowest VIP level are simulated. PopDEX also has isolated margin and maker orders.",
}

// PerpRulesText is perp mode's rules for a model, in place of the standard ones.
func PerpRulesText() string {
	text := perpRulesText()
	if len(market.FuturesInstruments()) > 0 {
		text += "\n" + binanceRules
	}
	return text
}

func perpRulesText() string {
	caps, rates := laddersText("AAPL")
	first := perpTermsFor("AAPL").Tiers[0]
	whole := math.Round(1000/float64(first.MaxLeverage)) / 1000
	return fmt.Sprintf(`- It uses perp exchange rules modelled on PopDEX, not the standard ones. Still paper: nothing reaches a venue. For this user these rules replace any 2x exposure limit and 0.1%% fee.
- Fee %.3f%% taker on every fill, plus 0.02%% slippage. Maximum leverage: %s; 5x on everything else. An order that names none opens at %dx, or at the cap where that is lower. Listed stocks without a perp can't be traded.
- The cap falls as a position grows. A large US stock such as AAPL takes %s and less above; its maintenance margin is %s of those parts, plus the fee.
- Margin is shared across every position (cross). An order that grows a position fills only while equity covers the initial margin of all positions. When total maintenance margin reaches equity, the server closes every position at market, checked every 15 seconds.
- Funding is charged hourly on open positions: longs pay when the rate is positive, shorts receive.
- get_portfolio returns perp.marginRatioPct (liquidation at 100), perp.freeMargin, and each position's perp.liquidationPrice and perp.funding. Read it before proposing a trade that grows exposure, and name the liquidation price when a stop sits beyond it. At %dx a %s move against a full-size position in a large US stock takes its whole margin, and liquidation comes after about %s.
- The caps and tiers are PopDEX's published figures as last read on %s, the fee as of %s. Funding is the rate PopDEX settled for its contract. For symbols PopDEX doesn't list, the terms and the funding rate are Foretrade's estimates: say so when you quote them.`,
		PerpFeeRate*100, perpCapsText(), perpDefaultLeverage, caps, rates, first.MaxLeverage, percentText(whole), percentText(max(whole-first.MaintenanceRate, 0)), InForce().AsOf(), perpTermsAsOf)
}

// laddersText is the first three steps of symbol: "20x up to $200,000, 10x on
// the part up to $500,000, 5x up to $1,000,000", and "3%, 6% and 12%".
func laddersText(symbol string) (caps, rates string) {
	var cs, rs []string
	tiers := perpTermsFor(symbol).Tiers
	for i, t := range tiers[:min(3, len(tiers))] {
		cs = append(cs, fmt.Sprintf("%dx %s %s", t.MaxLeverage, []string{"up to", "on the part up to", "up to"}[i], Money(t.UpTo)))
		rs = append(rs, percentText(t.MaintenanceRate))
	}
	if n := len(rs); n > 1 {
		rs = append(rs[:n-2], rs[n-2]+" and "+rs[n-1])
	}
	return strings.Join(cs, ", "), strings.Join(rs, ", ")
}

// perpCapsText lists the symbols whose cap is not the unlisted ones': "100x on BTC, ETH and SOL; 50x on …".
func perpCapsText() string {
	by := map[int][]string{}
	for _, a := range market.Universe {
		if t, ok := perpTermsOf(a); ok && t.MaxLeverage != perpUnlisted.MaxLeverage {
			by[t.MaxLeverage] = append(by[t.MaxLeverage], a.Symbol)
		}
	}
	var caps []string
	for _, x := range slices.Backward(slices.Sorted(maps.Keys(by))) {
		caps = append(caps, fmt.Sprintf("%dx on %s", x, strings.Join(by[x], ", ")))
	}
	return strings.Join(caps, "; ")
}

// perpTerms are one contract's margin terms (perp_terms.go).
type perpTerms struct {
	MaxLeverage int        `json:"maxLeverage"` // of the first tier
	Tiers       []perpTier `json:"tiers"`
	Contract    string     `json:"contract"` // PopDEX's or Venue's, "" where there is none and the terms are our estimate
	fundingCap  float64    // on the 8-hour rate

	AsOf   string `json:"asOf,omitempty"`   // the day the venue was last seen to publish them
	Since  string `json:"since,omitempty"`  // the day these figures were first seen: PopDEX's only
	Status string `json:"status,omitempty"` // Halted or Delisted at PopDEX, "" while it trades or is not known not to

	// Another venue's terms (perp_binance.go); all zero for PopDEX's.
	Venue        string  `json:"venue,omitempty"`        // "Binance": Contract is its, and so are the rules below
	FeeRate      float64 `json:"feeRate,omitempty"`      // its taker fee, in place of PerpFeeRate
	Estimated    bool    `json:"estimated,omitempty"`    // no tiers are recorded for the contract: the most cautious ones stand in
	WholeTier    bool    `json:"wholeTier,omitempty"`    // the initial margin is the whole position's value ÷ the leverage its own tier allows
	NoClosingFee bool    `json:"noClosingFee,omitempty"` // no taker fee on top of the maintenance rate
}

// fee is what a fill of the contract pays.
func (t perpTerms) fee() float64 { return cmp.Or(t.FeeRate, PerpFeeRate) }

// fundingBound is the most one hour's settlement can charge, either way.
func (t perpTerms) fundingBound() float64 {
	if t.Venue != "" {
		return binanceFundingBound
	}
	return t.fundingCap / 8
}

// closing is the taker fee the venue adds to a tier's maintenance rate.
func (t perpTerms) closing() float64 {
	if t.NoClosingFee {
		return 0
	}
	return PerpFeeRate
}

// perpTermsOf is info's terms in a perp account; ok is false for what has no
// perp here (a listed stock priced from Yahoo).
func perpTermsOf(info market.AssetInfo) (perpTerms, bool) { return InForce().of(info) }

func (b *TermsBook) of(info market.AssetInfo) (perpTerms, bool) {
	if info.Symbol == "" || info.QuoteFeed() {
		return perpTerms{}, false
	}
	if info.Venue == market.BinanceFuturesVenue {
		return binanceTerms(info), true
	}
	if t, ok := b.by[market.PopdexName(info.Symbol)]; ok {
		return t, true
	}
	return perpUnlisted, true
}

// tiered adds up rate over value, each tier's on the part of value inside it.
// ponytail: the venue takes no position past the last tier; here its rate goes on.
func (t perpTerms) tiered(value float64, rate func(perpTier) float64) float64 {
	total, from := 0.0, 0.0
	for i, x := range t.Tiers {
		if i == len(t.Tiers)-1 || value <= x.UpTo {
			return total + (value-from)*rate(x)
		}
		total, from = total+(x.UpTo-from)*rate(x), x.UpTo
	}
	return total
}

// initial is the initial margin of a position worth value at the leverage the user set.
func (t perpTerms) initial(value float64, leverage int) float64 {
	if t.WholeTier {
		i := 0
		for i < len(t.Tiers)-1 && value > t.Tiers[i].UpTo {
			i++
		}
		return value / float64(max(min(leverage, t.Tiers[i].MaxLeverage), 1))
	}
	return t.tiered(value, func(x perpTier) float64 { return 1 / float64(max(min(leverage, x.MaxLeverage), 1)) })
}

func (t perpTerms) maintenance(value float64) float64 {
	return t.tiered(value, func(x perpTier) float64 { return x.MaintenanceRate + t.closing() })
}

// carries is the largest position whose initial margin at the cap fits in margin.
func (t perpTerms) carries(margin float64) float64 {
	from := 0.0
	for i, x := range t.Tiers {
		need := (x.UpTo - from) / float64(x.MaxLeverage)
		if i == len(t.Tiers)-1 || margin <= need {
			return from + margin*float64(x.MaxLeverage)
		}
		margin, from = margin-need, x.UpTo
	}
	return from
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

// feeRateOn is what a fill of symbol pays: its venue's own fee in a perp account.
func (a account) feeRateOn(symbol string) float64 {
	if a.Mode == ModePerp {
		return perpTermsFor(symbol).fee()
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
	return &MarginError{Need: p.Perp.MarginUsed + perpUnlisted.initial(amount, perpUnlisted.MaxLeverage), Have: p.Perp.MarginEquity}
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
		initial += terms.initial(math.Abs(value), p.Leverage)
		maintenance += terms.maintenance(math.Abs(value))
	}
	return equity, initial, maintenance
}

// liquidationPrice is the mark of one position at which the whole account is
// liquidated, every other mark unchanged: the p that solves
// equity + qty × (p − mark) = maintenance of the others + of |qty| × p.
// nil when no price of this position alone gets there. Rates rise from tier to
// tier, so the first tier whose own solution lies inside it holds the answer.
func liquidationPrice(equity, maintenance, qty, mark float64, terms perpTerms) *float64 {
	size := math.Abs(qty)
	others := maintenance - terms.maintenance(size*mark)
	below, from := 0.0, 0.0 // maintenance of the tiers before
	for i, x := range terms.Tiers {
		rate := x.MaintenanceRate + terms.closing()
		p := (qty*mark - (equity - others) + below - from*rate) / (qty - size*rate)
		if i == len(terms.Tiers)-1 || size*p <= x.UpTo {
			if !(p > 0) || !finite(p) {
				return nil
			}
			return &p
		}
		below, from = below+(x.UpTo-from)*rate, x.UpTo
	}
	return nil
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
	Unpriced          []string `json:"unpriced"` // positions without any mark: valued at their entry
	// Set while the account can't be liquidated, though a real exchange might do it.
	Paused *LiquidationPause `json:"liquidationPaused"`
}

// LiquidationPause is why a perp account isn't checked for liquidation now.
type LiquidationPause struct {
	Symbols []string   `json:"symbols"` // the positions without a live price; one that isn't in PerpAccount.Unpriced is halted
	Since   *time.Time `json:"since"`   // null until the next check notes it, within 15 s
}

// Waiting says why a is not checked for liquidation now, "" when it is.
func (a *PerpAccount) Waiting() string {
	if a == nil || a.Paused == nil {
		return ""
	}
	var gone, halted []string
	for _, sym := range a.Paused.Symbols {
		if slices.Contains(a.Unpriced, sym) {
			gone = append(gone, sym)
		} else {
			halted = append(halted, sym)
		}
	}
	var why []string
	if len(gone) > 0 {
		why = append(why, "There is no live price for "+list(gone)+".")
	}
	switch len(halted) {
	case 0:
	case 1:
		why = append(why, halted[0]+" is halted, so its price is old.")
	default:
		why = append(why, list(halted)+" are halted, so their prices are old.")
	}
	return strings.Join(why, " ")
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
// symbol not held yet can still take, so what the free margin carries on the most cautious terms.
// ponytail: PopDEX's. A thin Binance contract takes less past $50,000 (4x, then 3x and 2x); such an order is refused
// with the margin it needs. Carry its table too if that turns up often.
func (p *Portfolio) addMargin(a account, positions map[string]position, marks map[string]float64, halted map[string]bool) {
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
	if waits := waitsFor(positions, marks, halted); len(waits) > 0 {
		m.Paused = &LiquidationPause{waits, a.PausedAt}
	}
	for i := range p.Positions {
		x := &p.Positions[i]
		pos, terms := positions[x.Symbol], perpTermsFor(x.Symbol)
		if !(marks[x.Symbol] > 0) {
			m.Unpriced = append(m.Unpriced, x.Symbol)
		}
		value := math.Abs(x.MarketValue)
		x.Perp = &PerpPosition{Leverage: min(pos.Leverage, terms.MaxLeverage), MaxLeverage: terms.MaxLeverage, MarginUsed: terms.initial(value, pos.Leverage),
			MaintenanceMargin: terms.maintenance(value), Funding: pos.Funding,
			LiquidationPrice: liquidationPrice(equity, maintenance, x.Qty, x.MarkPrice, terms)}
	}
	p.Perp, p.BuyingPower = m, perpUnlisted.carries(m.FreeMargin)
}

// waitsFor are the positions without a live mark (halted, delisted), sorted.
// One of them pauses the liquidation check of the whole cross-margined
// account: its equity is unknown then. The others can't prove a breach by
// themselves, since a long could be worth any price above what is known, and
// closing at a price nobody quotes would be a guess. So the account waits and
// says so (PerpAccount.Paused).
// ponytail: value it at an index price if one is ever read.
func waitsFor(positions map[string]position, marks map[string]float64, halted map[string]bool) []string {
	var out []string
	for sym := range positions {
		if !(marks[sym] > 0) || halted[sym] {
			out = append(out, sym)
		}
	}
	slices.Sort(out)
	return out
}

// breached reports that the account must be liquidated: maintenance margin has
// reached its equity, on live marks only.
func breached(a account, positions map[string]position, marks map[string]float64, halted map[string]bool) bool {
	if a.Mode != ModePerp || len(positions) == 0 || len(waitsFor(positions, marks, halted)) > 0 {
		return false
	}
	equity, _, maintenance := margin(a.Cash, positions, marks)
	return maintenance >= equity
}

// checkLiquidations liquidates every perp account whose maintenance margin has
// reached its equity, on the watcher's loop and marks.
func (e *Engine) checkLiquidations(ctx context.Context) error {
	rows, err := e.db.Query(ctx, `select user_id::text from accounts a where mode = 'perp'
		and (liquidation_paused_at is not null or exists (select 1 from positions p where p.user_id = a.user_id)) order by user_id`)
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
// fee, if the account is still in breach under its lock, and notes when the
// check of an account begins to wait for a price and when it ends. What a price gap took
// beyond the collateral is written off (coverShortfall), as the venue's
// insurance fund would, so the account ends at zero, never below.
// ponytail: the venue closes only part of a position while the ratio is under 160%, and from there takes the whole
// account; here 100% closes everything at once, one set of fills instead of one every few seconds. perpEstimates says so.
func (e *Engine) liquidate(ctx context.Context, userID string, marks map[string]float64, halted map[string]bool) error {
	return pgx.BeginFunc(ctx, e.db, func(tx pgx.Tx) error {
		acct, positions, err := load(ctx, tx, userID, true)
		if err != nil {
			return err
		}
		if waits := len(waitsFor(positions, marks, halted)) > 0; waits != (acct.PausedAt != nil) {
			if _, err := tx.Exec(ctx, "update accounts set liquidation_paused_at = case when $2 then clock_timestamp() end where user_id = $1", userID, waits); err != nil {
				return err
			}
		}
		if !breached(acct, positions, marks, halted) {
			return nil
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
	estimates := slices.Concat([]string{InForce().Says()}, perpEstimates)
	if at := market.FuturesInstruments(); len(at) > 0 {
		estimates = slices.Concat(estimates, binanceEstimates)
		for _, f := range at {
			symbols[f.Symbol] = binanceTerms(f.AssetInfo)
		}
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"asOf": InForce().AsOf(), "feeRate": PerpFeeRate, "slippage": Slippage,
		"symbols": symbols, "estimates": estimates})
}
