package paper

import (
	"context"
	"math"
	"net/http"
	"strings"

	"github.com/jackc/pgx/v5"
)

// Guard holds the user's own trading rules (internal/plan). The engine asks it
// about every fill that adds risk, and about a stop that is taken off or moved
// away; a fill that only reduces or closes a position is never asked about. An
// Engine without one allows everything.
type Guard interface {
	// Prepare runs before the account is locked and reads what Check needs
	// from the network. Best effort: what it can't read, Check calls unknown.
	Prepare(ctx context.Context, userID string, symbols ...string)
	// Check runs in the fill's own transaction, under the account lock, so it
	// must not use the network. Its error refuses the fill (a *RuleError when a
	// rule does); record, when not nil, stores the rules the user went past
	// with the trade that did it.
	Check(ctx context.Context, tx pgx.Tx, g Growth) (record func(tradeID string) error, err error)
}

// Growth is a fill about to add risk to an account.
type Growth struct {
	UserID               string
	Before               Portfolio // the account just before the fill, at the fill's marks
	Symbol, Side, Source string
	ByHand               bool    // sent by the user to POST /api/orders: they can answer a reminder
	Qty, Price           float64 // what fills, and where
	StopLoss, TakeProfit *float64
	Leverage             *int
	Accept               []string // rules the user was reminded of and goes past
	StopMove             bool     // no fill: the position's stop moves away to StopLoss, or off (nil)
}

// RuleError refuses an order that breaks one of the user's own rules. With
// Remind the user may go on: the same order with Rules in its accept fills.
type RuleError struct {
	Msg    string // one sentence with the number, for the user
	Remind bool
	Rules  []string // the keys of the rules it breaks
}

func (e *RuleError) Error() string { return e.Msg }

// Unwrap makes it a ValidationError too, which every automation already
// reports as its reason (and ends with a full stop of its own).
func (e *RuleError) Unwrap() error { return &ValidationError{Msg: strings.TrimSuffix(e.Msg, ".")} }

// HTTP is the status and code of the refusal.
func (e *RuleError) HTTP() (status int, code string) {
	if e.Remind {
		return http.StatusConflict, "rule_reminder"
	}
	return http.StatusConflict, "rule_blocked"
}

// Prepare lets the user's rules read what they need before LockTx. Call it
// outside the transaction; the engine's own orders do.
func (e *Engine) Prepare(ctx context.Context, userID string, symbols ...string) {
	if e.Guard != nil {
		e.Guard.Prepare(ctx, userID, symbols...)
	}
}

// AddsRisk reports that a position going from one signed quantity to another
// opens or grows a side. A flip does too, unless what it leaves is under $10
// (the minimum order): "sell it all" by notional overshoots by the slippage.
func AddsRisk(from, to, price float64) bool {
	if math.Abs(to) > math.Abs(from) {
		return true
	}
	return from*to < 0 && math.Abs(to)*price >= 10
}
