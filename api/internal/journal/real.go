package journal

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/vincenttanjaya/Foretrade/api/internal/live"
)

// Live is the journal's reading of the user's real accounts (package live): what was read of an exchange, entered by
// hand or imported. It only reads.
type Live struct{ *live.Service }

var _ interface {
	FundingSource
	AccountSource
} = Live{}

// Account is a real account as the journal reads it: how far its history goes, and what it holds.
type Account struct {
	Name     string     `json:"name"`
	Venue    string     `json:"venue"`   // popdex | binance | bitget | manual | import
	Since    *time.Time `json:"since"`   // its first known fill
	Reading  bool       `json:"reading"` // its past is still being read: the newest fills may be missing
	Limited  bool       `json:"limited"` // more fills than are kept
	Problem  string     `json:"problem"` // why the last read failed, "" when it did not
	SyncedAt *time.Time `json:"syncedAt"`

	book string
	held []live.Position
	asOf *time.Time // when held was true; nil = not known
}

// causes are what live.Fill.Cause is called as a Fill.Source. A triggered order can be a stop or a target: the exchange
// doesn't say which.
var causes = map[string]string{"": "exchange", "stop": "stop_order", "liquidation": "liquidation", "adl": "adl", "delisting": "delisting"}

func (l Live) Fills(ctx context.Context, userID string, since time.Time) ([]Fill, error) {
	accounts, err := l.accounts(ctx, userID)
	if err != nil {
		return nil, err
	}
	rows, err := l.Service.Fills(ctx, userID, since)
	if err != nil {
		return nil, err
	}
	leverage, err := l.ManualLeverage(ctx, userID)
	if err != nil {
		return nil, err
	}
	// A hand-entered time can be the same for both ends of a position: it opened first. Anything else is in order already
	// (live.Fills), and putting what opens first would break an order that turned a position around.
	rank := func(f live.Fill) int {
		if accounts[f.AccountID].Venue == live.VenueManual && strings.Contains(f.ExtID, ":close:") {
			return 1
		}
		return 0
	}
	slices.SortStableFunc(rows, func(a, b live.Fill) int { return cmp.Or(a.At.Compare(b.At), cmp.Compare(rank(a), rank(b))) })
	out := make([]Fill, 0, len(rows))
	used := map[string]int{}
	for _, f := range rows {
		a, ok := accounts[f.AccountID]
		if !ok { // removed, or added, since the accounts were read
			continue
		}
		x := Fill{ID: fillID(a, f.ExtID), Symbol: f.Symbol, Side: f.Side, PositionSide: f.PositionSide, Qty: f.Qty, Price: f.Price, Fee: f.Fee,
			RealizedPnL: f.RealizedPnl, At: f.At, Source: cmp.Or(causes[f.Cause], f.Cause), Book: a.ID, Contract: f.VenueSymbol, Venue: a.Label,
			NoFunding: !a.Synced()}
		// ponytail: one file imported into two accounts gives the same names; the second copy's notes move if the first
		// account is removed.
		if used[x.ID]++; used[x.ID] > 1 {
			x.ID += ":" + strconv.Itoa(used[x.ID])
		}
		if !live.Dollar(f.FeeAsset) {
			if x.Fee = 0; f.Fee != 0 {
				x.FeeOther = strconv.FormatFloat(f.Fee, 'g', 6, 64) + " " + f.FeeAsset
			}
		}
		if a.Venue == live.VenueManual { // each is a position of its own, even two of one symbol
			x.Contract, x.Leverage = f.OrderID, leverage[f.OrderID]
			if f.Cause == "" {
				x.Source = "manual"
			}
		}
		out = append(out, x)
	}
	return out, nil
}

func (l Live) Funding(ctx context.Context, userID string, since time.Time) ([]Funding, error) {
	rows, err := l.Service.Funding(ctx, userID, since)
	if err != nil {
		return nil, err
	}
	out := make([]Funding, len(rows))
	for i, f := range rows {
		out[i] = Funding{Symbol: f.Symbol, PositionSide: f.PositionSide, Book: f.AccountID, Contract: f.VenueSymbol, At: f.At, Amount: f.Amount}
	}
	return out, nil
}

func (l Live) Accounts(ctx context.Context, userID string) ([]Account, error) {
	snap, err := l.Snapshot(ctx, userID)
	if err != nil {
		return nil, err
	}
	out := make([]Account, len(snap.Accounts))
	for i, a := range snap.Accounts {
		out[i] = Account{Name: a.Label, Venue: a.Venue, Since: a.History.First, Reading: !a.History.Complete, Limited: a.History.Limited, Problem: a.Problem,
			SyncedAt: a.SyncedAt, book: a.ID, held: a.Positions, asOf: a.SyncedAt}
		if !a.Synced() {
			out[i].asOf = &snap.At
		}
	}
	return out, nil
}

func (l Live) accounts(ctx context.Context, userID string) (map[string]live.Named, error) {
	list, err := l.Named(ctx, userID)
	out := map[string]live.Named{}
	for _, a := range list {
		out[a.ID] = a
	}
	return out, err
}

var plainID = regexp.MustCompile(`^[A-Za-z0-9._:-]{1,60}$`)

// fillID names a fill so that the same one gets the same name again after a new sync, a new import, or removing an
// account and adding it back: from what the exchange or the file says, never from a row of ours. The wallet's address
// is hashed: a trade's page has the name in its address.
func fillID(a live.Named, ext string) string {
	if !plainID.MatchString(ext) {
		sum := sha256.Sum256([]byte(ext))
		ext = hex.EncodeToString(sum[:12])
	}
	if a.Address == "" {
		return a.Venue + ":" + ext
	}
	sum := sha256.Sum256([]byte(a.Address))
	return fmt.Sprintf("%s:%s:%s", a.Venue, hex.EncodeToString(sum[:6]), ext)
}

// Entries are when t was opened and later added to, slices of one order counted once.
func (t *Trade) Entries() (out []time.Time) {
	for _, f := range t.fills {
		if (f.Side == "buy") != (t.Side == "long") {
			continue
		}
		if len(out) == 0 || f.At.Sub(out[len(out)-1]) > sliceGap {
			out = append(out, f.At)
		}
	}
	return out
}

// Holds reports that t is a round trip of the account called id in package live, in what the account calls contract
// (a position entered by hand: its own id).
func (t *Trade) Holds(id, contract string) bool {
	return t.book == id && (contract == "" || t.contract == contract)
}

// settle holds the open round trips against what the accounts hold: one that is not held any more has a close the
// journal doesn't know, and one of another size is only partly known.
func settle(trades []Trade, accounts []Account) {
	for i := range trades {
		t := &trades[i]
		at := slices.IndexFunc(accounts, func(a Account) bool { return a.book == t.book })
		if t.Status != "open" || at < 0 {
			continue
		}
		a := accounts[at]
		last := t.fills[len(t.fills)-1].At
		if a.asOf == nil || a.asOf.Before(last) { // what it holds was read before this
			continue
		}
		held := slices.IndexFunc(a.held, func(p live.Position) bool {
			return p.Side == t.Side && (p.VenueSymbol == t.contract || p.ID != "" && p.ID == t.contract)
		})
		if held < 0 {
			t.Partial, t.Status, t.HoldSec = true, "partial", 0
			continue
		}
		p := a.held[held]
		t.Partial = t.Partial || p.Partial || math.Abs(p.Qty-t.OpenQty) > .005*p.Qty
		if t.Leverage == nil {
			t.Leverage = p.Leverage
		}
	}
}
