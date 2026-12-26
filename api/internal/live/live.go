// Package live follows the trades a user really holds on an exchange (contract
// "My trades"), so Foretrade can speak about the real thing and not only about
// paper. It is read-only by design: it holds no key that could trade or
// withdraw (keys.go asks the exchange before it keeps one), has no code that
// places an order (readonly is all that can be sent with a key), and refuses a
// private key or a seed phrase instead of storing it.
//
// An account is read from a venue (venue.go: PopDEX by its public wallet
// address; binance.go and bitget.go: with a read-only API key), entered by hand (manual.go) or imported from a file of fills
// (importcsv.go). Fills and funding of all three end up in one place, for the
// journal and the chat; Snapshot is what the user holds now.
package live

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/vincenttanjaya/Foretrade/api/internal/app"
	"github.com/vincenttanjaya/Foretrade/api/internal/auth"
	"github.com/vincenttanjaya/Foretrade/api/internal/live/readonly"
)

const (
	VenuePopdex = "popdex"
	VenueManual = "manual" // positions the user enters
	VenueImport = "import" // positions worked out from an imported file of fills

	maxAccounts = 5
)

const (
	Long  = "long"
	Short = "short"
)

// Fill is one execution on a real account.
type Fill struct {
	AccountID    string    `json:"accountId"`
	ExtID        string    `json:"id"`     // unique within the account
	Symbol       string    `json:"symbol"` // Foretrade's, else the venue's name
	VenueSymbol  string    `json:"venueSymbol"`
	Side         string    `json:"side"`         // buy | sell
	PositionSide string    `json:"positionSide"` // long | short, "" when the source does not say
	Qty          float64   `json:"qty"`
	Price        float64   `json:"price"`
	Fee          float64   `json:"fee"` // in FeeAsset; < 0 = a rebate
	FeeAsset     string    `json:"feeAsset"`
	RealizedPnl  *float64  `json:"realizedPnl"` // before fees; nil when the source does not say
	OrderID      string    `json:"orderId"`
	Maker        *bool     `json:"maker"`
	Cause        string    `json:"cause"` // liquidation | adl | stop | delisting, "" for an ordinary order and where the source does not say
	At           time.Time `json:"at"`
}

// Funding is one funding payment on a real position.
type Funding struct {
	AccountID    string    `json:"accountId"`
	ExtID        string    `json:"id"`
	Symbol       string    `json:"symbol"`
	VenueSymbol  string    `json:"venueSymbol"`
	PositionSide string    `json:"positionSide"`
	Qty          float64   `json:"qty"`    // 0 when the source does not say
	Rate         float64   `json:"rate"`   // of that settlement, a fraction; 0 too
	Amount       float64   `json:"amount"` // < 0 = paid
	At           time.Time `json:"at"`
}

// Snapshot is what the user's real accounts held when each was last read.
type Snapshot struct {
	At       time.Time `json:"at"`
	Accounts []Account `json:"accounts"` // the one with the position closest to liquidation first
}

// Account is one account and what it holds. Nil numbers are unknown, never zero.
type Account struct {
	ID        string    `json:"id"`
	Venue     string    `json:"venue"`
	Label     string    `json:"label"`
	Address   string    `json:"address"` // public wallet address; "" for the others
	Key       *KeyInfo  `json:"key"`     // of an account read with an API key; nil without one, and once it was deleted
	CreatedAt time.Time `json:"createdAt"`

	// Estimated: equity, margin and liquidation prices are worked out here, not read from the venue.
	Estimated bool       `json:"estimated"`
	SyncedAt  *time.Time `json:"syncedAt"` // when the venue was last read whole; nil when it never was, and for manual and import
	Problem   string     `json:"problem"`  // why the last read failed: unreachable | no_account | restricted | key_refused | key_rights | key_unclear | key_unreadable, "" when it did not (ProblemText)

	Balance   *float64   `json:"balance"` // manual, import: stated by the user, realized results since then added
	BalanceAt *time.Time `json:"balanceAt"`

	Equity            *float64 `json:"equity"`
	FreeMargin        *float64 `json:"freeMargin"`
	MarginRatioPct    *float64 `json:"marginRatioPct"` // maintenance margin / equity of the shared (cross) margin; liquidation at 100
	Notional          float64  `json:"notional"`       // Σ |size| × mark
	EffectiveLeverage *float64 `json:"effectiveLeverage"`
	UnrealizedPnl     *float64 `json:"unrealizedPnl"`
	FundingPerDay     *float64 `json:"fundingPerDay"` // at the current rates; < 0 = pays

	Positions []Position `json:"positions"` // closest to liquidation first
	History   History    `json:"history"`
}

// History is how much of the account's past is stored.
type History struct {
	Fills    int        `json:"fills"`
	First    *time.Time `json:"first"`
	Last     *time.Time `json:"last"`
	Complete bool       `json:"complete"` // false while the venue's past is still being read
	Limited  bool       `json:"limited"`  // more fills than are kept: the newest are missing
}

// Position is one open position.
type Position struct {
	ID          string `json:"id"` // of a position entered by hand, else ""
	AccountID   string `json:"accountId"`
	Symbol      string `json:"symbol"`
	Known       bool   `json:"known"` // Foretrade has a page for Symbol
	VenueSymbol string `json:"venueSymbol"`
	Side        string `json:"side"` // long | short

	Qty        float64  `json:"qty"`
	Entry      float64  `json:"entry"`
	Mark       *float64 `json:"mark"`
	MarkSource string   `json:"markSource"` // whose price Mark is
	Stopped    bool     `json:"stopped"`    // Mark no longer moves: the market is halted, or its feed is late
	Notional   *float64 `json:"notional"`
	Leverage   *float64 `json:"leverage"`   // the setting, not the account's effective one
	MarginMode string   `json:"marginMode"` // cross | isolated, "" when unknown
	Margin     *float64 `json:"margin"`

	UnrealizedPnl       *float64 `json:"unrealizedPnl"`
	UnrealizedPctMargin *float64 `json:"unrealizedPctMargin"`
	UnrealizedPctEquity *float64 `json:"unrealizedPctEquity"`

	LiquidationPrice     *float64 `json:"liquidationPrice"`
	LiquidationMovePct   *float64 `json:"liquidationMovePct"` // from the mark; < 0 = a fall
	LiquidationEstimated bool     `json:"liquidationEstimated"`
	LiquidationUnknown   string   `json:"liquidationUnknown"` // price | leverage | others | exchange: what is missing to tell; "" with no LiquidationPrice: no price does

	Stops  string `json:"stops"` // set | none | unknown: whether a stop is set
	Stop   *Exit  `json:"stop"`
	Target *Exit  `json:"target"`

	FundingPaid    *float64 `json:"fundingPaid"`    // since it opened; < 0 = paid
	FundingRatePct *float64 `json:"fundingRatePct"` // the current hourly rate × 100; longs pay when positive
	FundingPerDay  *float64 `json:"fundingPerDay"`  // at that rate; < 0 = pays
	Fees           *float64 `json:"fees"`           // paid so far

	OpenedAt *time.Time `json:"openedAt"`
	// Partial: the imported file starts after this position was opened, so its size and entry may be wrong.
	Partial bool `json:"partial"`
}

// What is missing to tell where a position is liquidated.
const (
	UnknownPrice    = "price"    // the position's own price
	UnknownLeverage = "leverage" // its leverage, and the account's balance is not stated
	UnknownOthers   = "others"   // the price of another position on the same balance
	UnknownExchange = "exchange" // the exchange gives none, and its margin steps are not known here
)

// NoLiquidation says why p has no liquidation price.
func (p Position) NoLiquidation() string {
	switch p.LiquidationUnknown {
	case UnknownPrice:
		return "Unknown: there is no price for this symbol here."
	case UnknownLeverage:
		return "Unknown: its leverage is not known, and the account's balance is not stated."
	case UnknownOthers:
		return "Unknown: another position on the same balance has no price."
	case UnknownExchange:
		return "Unknown: the exchange gives no liquidation price for it now."
	}
	return "By the estimate, no price of this market alone would liquidate it."
}

// Exit is a stop or a target on a position, before fees and slippage.
type Exit struct {
	Price           float64  `json:"price"`
	MovePct         *float64 `json:"movePct"`   // from the mark; < 0 = a fall
	Change          *float64 `json:"change"`    // the equity won or lost from here to there
	Pnl             float64  `json:"pnl"`       // the position's result there, from its entry
	CoversPct       float64  `json:"coversPct"` // the part of the position it closes
	PastLiquidation bool     `json:"pastLiquidation"`
}

// Service reads and keeps real accounts. New is cheap: a reader such as the
// chat can make its own.
type Service struct {
	d       *app.Deps
	adding  func(key string) bool // rate limit of what calls a venue on request, by user
	readers map[string]func(row) reader
	// exchange asks Binance and Bitget; every Service shares one, for the limits.
	exchange *readonly.Client
}

func New(d *app.Deps) *Service {
	s := &Service{d: d, adding: auth.NewLimiter(10, time.Minute), exchange: readonly.Default}
	s.readers = map[string]func(row) reader{
		VenuePopdex: func(a row) reader { return popdex{d.Market, a.Address} },
		VenueBinance: func(a row) reader {
			b := &binance{ask: s.exchange, market: d.Market, key: a.key.Key}
			if a.State != nil {
				b.before = a.State.Positions
			}
			return b
		},
		VenueBitget: func(a row) reader {
			if b := (bitget{ask: s.exchange, key: a.key.Key}); a.key.unified {
				return &unified{b}
			} else {
				return &b
			}
		},
	}
	return s
}

// Register mounts the feature's routes behind the session check.
func (s *Service) Register(mux *http.ServeMux) {
	for pattern, f := range map[string]http.HandlerFunc{
		"GET /api/live":                       s.handleSnapshot,
		"GET /api/live/fills":                 s.handleFills,
		"POST /api/live/accounts":             s.handleAdd,
		"PATCH /api/live/accounts/{id}":       s.handleUpdate,
		"DELETE /api/live/accounts/{id}":      s.handleRemove,
		"PUT /api/live/accounts/{id}/key":     s.handleKey,
		"POST /api/live/positions":            s.handleOpen,
		"PUT /api/live/positions/{id}":        s.handleEdit,
		"POST /api/live/positions/{id}/close": s.handleClose,
		"DELETE /api/live/positions/{id}":     s.handleDelete,
		"POST /api/live/import/preview":       s.handlePreview,
		"POST /api/live/import":               s.handleImport,
	} {
		mux.Handle(pattern, s.d.Auth.Require(f))
	}
}

// OldPrice is what is said beside a position whose price no longer moves (Position.Stopped).
const OldPrice = "Its price has stopped moving, so it may be wrong."

const fillColumns = `account_id::text, ext_id, symbol, venue_symbol, side, position_side, qty, price, fee, fee_asset, realized_pnl, order_id, maker, cause, at`

// Fills are the user's real executions since since, oldest first, over every
// account. The slices of an order share a moment: there an exchange's ids count
// up, so a longer one is later (NVDAUSDT:9, then NVDAUSDT:10).
func (s *Service) Fills(ctx context.Context, userID string, since time.Time) ([]Fill, error) {
	rows, err := s.d.DB.Query(ctx, "select "+fillColumns+" from live_fills where user_id = $1 and at >= $2 order by at, length(ext_id), ext_id", userID, since)
	if err != nil {
		return nil, err
	}
	fills, err := pgx.CollectRows(rows, pgx.RowToStructByPos[Fill])
	return inOrder(fills), err
}

// Net is what the user's executions before before come to, signed, by account and contract.
func (s *Service) Net(ctx context.Context, userID string, before time.Time) (map[string]map[string]float64, error) {
	rows, err := s.d.DB.Query(ctx, `select account_id::text, venue_symbol, sum(case when side = 'sell' then -qty else qty end) from live_fills
		where user_id = $1 and at < $2 group by 1, 2`, userID, before)
	if err != nil {
		return nil, err
	}
	out := map[string]map[string]float64{}
	var id, contract string
	var qty float64
	_, err = pgx.ForEachRow(rows, []any{&id, &contract, &qty}, func() error {
		if out[id] == nil {
			out[id] = map[string]float64{}
		}
		out[id][contract] = qty
		return nil
	})
	return out, err
}

// Funding is the user's real funding payments since since, oldest first, over
// every account. Manual and imported accounts have none.
func (s *Service) Funding(ctx context.Context, userID string, since time.Time) ([]Funding, error) {
	rows, err := s.d.DB.Query(ctx, `select account_id::text, ext_id, symbol, venue_symbol, position_side, qty, rate, amount, at
		from live_funding where user_id = $1 and at >= $2 order by at, ext_id`, userID, since)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[Funding])
}

// row is a live_accounts row.
type row struct {
	ID, UserID, Venue, Label, Address string
	Balance                           *float64
	BalanceAt                         *time.Time
	CreatedAt                         time.Time
	SyncedAt                          *time.Time
	Failures                          int
	Problem                           string
	State                             *state
	History                           history

	key *stored // set for a read, never scanned with the row
}

const rowColumns = `id::text, user_id::text, venue, label, address, balance, balance_at, created_at, synced_at, failures, problem, state, history`

func scanRow(r pgx.CollectableRow) (a row, err error) {
	var st, hist []byte
	err = r.Scan(&a.ID, &a.UserID, &a.Venue, &a.Label, &a.Address, &a.Balance, &a.BalanceAt, &a.CreatedAt, &a.SyncedAt, &a.Failures, &a.Problem, &st, &hist)
	if err == nil && st != nil {
		err = json.Unmarshal(st, &a.State)
	}
	if err == nil {
		err = json.Unmarshal(hist, &a.History)
	}
	return a, err
}

// Snapshot is every real account of the user with its open positions, as last
// read. It never waits for a venue: manual and imported positions are priced
// from the market data Foretrade already keeps.
func (s *Service) Snapshot(ctx context.Context, userID string) (Snapshot, error) {
	return s.snapshot(ctx, userID, "")
}

// snapshot is Snapshot of all accounts, or of only.
func (s *Service) snapshot(ctx context.Context, userID, only string) (Snapshot, error) {
	now := time.Now().UTC()
	out := Snapshot{At: now, Accounts: []Account{}}
	rows, err := s.d.DB.Query(ctx, "select "+rowColumns+" from live_accounts where user_id = $1 and ($2 = '' or id::text = $2) order by created_at, id", userID, only)
	if err != nil {
		return out, err
	}
	accounts, err := pgx.CollectRows(rows, scanRow)
	if err != nil || len(accounts) == 0 {
		return out, err
	}
	stats, err := s.stats(ctx, userID)
	if err != nil {
		return out, err
	}
	keys, err := s.keyInfos(ctx, userID)
	if err != nil {
		return out, err
	}
	prices := &pricer{market: s.d.Market, by: map[string]quote{}}
	for _, a := range accounts {
		view := Account{ID: a.ID, Venue: a.Venue, Label: a.Label, Address: a.Address, CreatedAt: a.CreatedAt, SyncedAt: a.SyncedAt,
			Problem: a.Problem, Key: keys[a.ID], Positions: []Position{}, History: stats[a.ID]}
		if _, read := s.readers[a.Venue]; read {
			view.History.Complete, view.History.Limited = a.History.complete(a.SyncedAt), a.History.Limited
			if a.State != nil {
				view.fromVenue(*a.State)
			}
		} else {
			view.History.Complete = true
			held, realized, err := s.entered(ctx, a)
			if err != nil {
				return out, err
			}
			view.estimate(ctx, a, held, realized, prices)
		}
		view.sum()
		out.Accounts = append(out.Accounts, view)
	}
	slices.SortStableFunc(out.Accounts, func(a, b Account) int { return compareDanger(a.nearest(), b.nearest()) })
	return out, ctx.Err()
}

func (s *Service) stats(ctx context.Context, userID string) (map[string]History, error) {
	rows, err := s.d.DB.Query(ctx, "select account_id::text, count(*), min(at), max(at) from live_fills where user_id = $1 group by 1", userID)
	if err != nil {
		return nil, err
	}
	out := map[string]History{}
	var id string
	var h History
	_, err = pgx.ForEachRow(rows, []any{&id, &h.Fills, &h.First, &h.Last}, func() error {
		out[id] = h
		h = History{}
		return nil
	})
	return out, err
}

// Named is an account's name and origin, without what it holds.
type Named struct{ ID, Venue, Label, Address string }

// Named lists the user's real accounts, the first added first.
func (s *Service) Named(ctx context.Context, userID string) ([]Named, error) {
	rows, err := s.d.DB.Query(ctx, "select id::text, venue, label, address from live_accounts where user_id = $1 order by created_at, id", userID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[Named])
}

// ManualLeverage is the leverage of the user's positions entered by hand, by position.
func (s *Service) ManualLeverage(ctx context.Context, userID string) (map[string]*float64, error) {
	rows, err := s.d.DB.Query(ctx, "select id::text, leverage from live_manual where user_id = $1", userID)
	if err != nil {
		return nil, err
	}
	out := map[string]*float64{}
	var id string
	var x float64
	_, err = pgx.ForEachRow(rows, []any{&id, &x}, func() error { out[id] = new(x); return nil })
	return out, err
}
