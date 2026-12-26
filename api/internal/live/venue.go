package live

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"math"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/vincenttanjaya/Foretrade/api/internal/market"
)

// reader is one account at one venue, read-only. A venue joins by
// implementing it and adding itself to New's readers. One reader serves one
// read of the account: it may remember its positions for what is asked next.
type reader interface {
	// Overview is the account's margin; at is the venue's clock. errNoAccount when there is no such account.
	Overview(ctx context.Context) (o overview, at time.Time, err error)
	Positions(ctx context.Context) ([]held, error)
	// Stops are the resting orders that would close a position: stops and targets.
	Stops(ctx context.Context) ([]exit, error)
	// Fills and Funding are one page of what happened from from through to, and
	// the cursor of the next page, "" after the last. Their order does not matter.
	Fills(ctx context.Context, from, to time.Time, cursor string) (page []Fill, next string, err error)
	Funding(ctx context.Context, from, to time.Time, cursor string) (page []Funding, next string, err error)
	// span is the longest from..to of the two.
	span() time.Duration
}

// errNoAccount: the venue knows no account like this one.
var errNoAccount = errors.New("no such account at the venue")

// venueNames are the venues a reader exists for, as a user knows them.
var venueNames = map[string]string{VenuePopdex: "PopDEX", VenueBinance: "Binance", VenueBitget: "Bitget"}

// Synced reports that accounts of venue are read from an exchange: what one
// holds was true at SyncedAt, its fills come in the exchange's order, and its
// funding is known. One entered by hand or imported from a file has none of
// that. It is the only question to ask about where an account comes from,
// unless something is true of one exchange alone.
func Synced(venue string) bool { _, ok := venueNames[venue]; return ok }

// Synced is Synced of a's venue.
func (a Account) Synced() bool { return Synced(a.Venue) }

// Synced is Synced of n's venue.
func (n Named) Synced() bool { return Synced(n.Venue) }

// popdex reads the public account data of a wallet address on PopDEX
// (popdex.xyz/docs, "Account API"): no key and no sign-in exist for it.
// Checked against the live API on 2026-12-25, on the exchange's own system
// accounts. Not seen live, so taken from the documentation alone: the shape
// of a resting stop order, isolated positions and hedge mode.
type popdex struct {
	market *market.Client
	wallet string
}

// The weights are those of PopDEX's rate-limit page.
const (
	popdexNow     = 5
	popdexHistory = 20
	popdexPage    = 100 // rows a page, its maximum
)

func (p popdex) span() time.Duration { return 30 * 24 * time.Hour }

func (p popdex) read(ctx context.Context, path string, q url.Values, weight int, out any) (cursor string, at time.Time, err error) {
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	cursor, at, err = p.market.PopdexAccount(ctx, p.wallet, path, q, weight, out)
	if errors.Is(err, market.ErrPopdexNoAccount) {
		err = errNoAccount
	}
	return cursor, at, err
}

func malformed(what string) error {
	return fmt.Errorf("%w: popdex: malformed %s", market.ErrUpstream, what)
}

// numbers parses decimal strings; ok is false when one is no finite number.
// An empty one is 0.
type numbers struct{ ok bool }

func (n *numbers) of(s string) float64 {
	if s == "" {
		return 0
	}
	v, err := strconv.ParseFloat(s, 64)
	if err != nil || !finite(v) || math.Abs(v) > 1e18 {
		n.ok = false
	}
	return v
}

func (n *numbers) at(ms string) time.Time {
	v, err := strconv.ParseInt(ms, 10, 64)
	if err != nil || v <= 0 {
		n.ok = false
	}
	return time.UnixMilli(v).UTC()
}

// contract is Foretrade's symbol for a PopDEX contract, else the contract.
func contract(name string) string { return cmp.Or(market.PopdexSymbol(name), name) }

func (p popdex) Overview(ctx context.Context) (overview, time.Time, error) {
	var d struct{ AccountEquity, AvailableMargin, Mmr string }
	_, at, err := p.read(ctx, "overview", nil, popdexNow, &d)
	if err != nil {
		return overview{}, at, err
	}
	n := numbers{true}
	free, ratio := n.of(d.AvailableMargin), n.of(d.Mmr) // mmr is a fraction: "0.045917" with 4.6% used
	o := overview{Equity: n.of(d.AccountEquity), FreeMargin: &free, MarginRatio: &ratio}
	if !n.ok || d.AccountEquity == "" {
		return o, at, malformed("overview")
	}
	if at.IsZero() {
		at = time.Now().UTC()
	}
	return o, at, nil
}

func (p popdex) Positions(ctx context.Context) ([]held, error) {
	var rows []struct {
		Category, Symbol, PositionSide, PositionMode, MarginMode, SymbolLeverage string
		HoldQty, AvgOpenPrice, MarkPrice, LiquidationPrice                       string
		UnPnl, InitialMargin, FundingFee, OpenFee, CloseFee                      string
		CreatedAt, UpdatedAt                                                     string
	}
	if _, _, err := p.read(ctx, "positions", nil, popdexNow, &rows); err != nil {
		return nil, err
	}
	out := []held{}
	for _, r := range rows {
		n := numbers{true}
		h := held{VenueSymbol: r.Symbol, Symbol: contract(r.Symbol), Side: strings.ToLower(r.PositionSide), Hedged: r.PositionMode == "Hedge",
			Qty: n.of(r.HoldQty), Entry: n.of(r.AvgOpenPrice), MarginMode: strings.ToLower(r.MarginMode)}
		mark, leverage, margin, unrealized, funding := n.of(r.MarkPrice), n.of(r.SymbolLeverage), n.of(r.InitialMargin), n.of(r.UnPnl), n.of(r.FundingFee)
		// Unlike a fill's fee, a position's fees are signed as a result: netProfit = realizedPnl + openFee + closeFee + fundingFee.
		fees := -(n.of(r.OpenFee) + n.of(r.CloseFee))
		opened, updated := n.at(r.CreatedAt), n.at(r.UpdatedAt)
		if h.Qty == 0 && n.ok {
			continue // closed in the same moment
		}
		liquidation := n.of(r.LiquidationPrice)
		if !n.ok || h.Qty < 0 || h.Entry <= 0 || mark <= 0 || h.Side != Long && h.Side != Short || r.Symbol == "" {
			return nil, malformed("position")
		}
		h.Mark, h.Unrealized, h.Funding, h.Fees, h.OpenedAt, h.UpdatedAt = &mark, &unrealized, &funding, &fees, &opened, &updated
		if leverage > 0 {
			h.Leverage = &leverage
		}
		if margin > 0 {
			h.Margin = &margin
		}
		if liquidation > 0 { // "0" when it cannot be estimated
			h.Liquidation = &liquidation
		}
		if _, rate, ok, err := p.market.PopdexContract(ctx, r.Symbol); err == nil && ok {
			h.Rate = &rate // of the next hourly settlement
		}
		out = append(out, h)
	}
	return out, nil
}

func (p popdex) Stops(ctx context.Context) ([]exit, error) {
	var rows []struct {
		Category, Symbol, Side, PositionSide, OrderType, Status, Qty string
		IsReduceOnly                                                 bool
		Plan                                                         *struct{ TriggerCondition, TriggerPrice string }
		Tpsl                                                         *struct {
			TakeProfitPrice, StopLossPrice string
			IsFullPositionTpsl             bool
		}
	}
	if _, _, err := p.read(ctx, "plan-orders", nil, popdexNow, &rows); err != nil {
		return nil, err
	}
	out := []exit{}
	for _, r := range rows {
		if r.Category != "" && r.Category != "Futures" {
			continue
		}
		n := numbers{true}
		x := exit{VenueSymbol: r.Symbol, OrderSide: strings.ToLower(r.Side), Qty: n.of(r.Qty)}
		if side := strings.ToLower(r.PositionSide); side == Long || side == Short {
			x.PositionSide = side
		}
		understood := false
		add := func(price float64, target bool) {
			if price > 0 {
				x.Price, x.Target, understood = price, target, true
				out = append(out, x)
			}
		}
		waiting := (r.Status == "" || r.Status == "WaitToTrigger") && (x.OrderSide == "buy" || x.OrderSide == "sell")
		if t := r.Tpsl; t != nil && waiting {
			if t.IsFullPositionTpsl {
				x.Qty = 0
			}
			add(n.of(t.StopLossPrice), false)
			add(n.of(t.TakeProfitPrice), true)
		}
		if t := r.Plan; t != nil && waiting && r.OrderType != "Tpsl" {
			switch above := t.TriggerCondition == "GreaterEqual"; {
			case !r.IsReduceOnly:
				understood = true // it opens or adds
			case above || t.TriggerCondition == "LessEqual":
				// A sell below the market or a buy above it cuts a loss; the other way round it takes a profit.
				add(n.of(t.TriggerPrice), (x.OrderSide == "sell") == above)
			}
		}
		if !understood { // the documentation, or this reading of it, may be wrong
			out = append(out, exit{VenueSymbol: r.Symbol})
		}
		if !n.ok {
			return nil, malformed("stop order")
		}
	}
	return out, nil
}

// window is the query of one page of history.
func window(from, to time.Time, cursor string) url.Values {
	q := url.Values{"startTime": {strconv.FormatInt(from.UnixMilli(), 10)}, "endTime": {strconv.FormatInt(to.UnixMilli(), 10)}, "limit": {strconv.Itoa(popdexPage)}}
	if cursor != "" {
		q.Set("cursor", cursor)
	}
	return q
}

// causes are the fills the user did not order in that moment, by cmdSource.
var causes = map[string]string{"Liquidation": "liquidation", "Adl": "adl", "TriggerTpsl": "stop", "TriggerPlan": "stop", "DelistSymbol": "delisting"}

func (p popdex) Fills(ctx context.Context, from, to time.Time, cursor string) ([]Fill, string, error) {
	var rows []struct {
		ExecID, OrderID, Symbol, Side, PositionSide, ExecPrice, ExecQty, ExecPnl, TradeScope, CmdSource, CreatedAt string
		FeeDetail                                                                                                  []struct{ FeeToken, Fee string }
	}
	q := window(from, to, cursor)
	q.Set("category", "Futures")
	next, _, err := p.read(ctx, "trade/fills", q, popdexHistory, &rows)
	if err != nil {
		return nil, "", err
	}
	out := make([]Fill, 0, len(rows))
	for _, r := range rows {
		n := numbers{true}
		f := Fill{ExtID: r.ExecID, Symbol: contract(r.Symbol), VenueSymbol: r.Symbol, Side: strings.ToLower(r.Side), PositionSide: strings.ToLower(r.PositionSide),
			Qty: n.of(r.ExecQty), Price: n.of(r.ExecPrice), OrderID: r.OrderID, Cause: causes[r.CmdSource], At: n.at(r.CreatedAt)}
		if f.PositionSide != Long && f.PositionSide != Short {
			f.PositionSide = ""
		}
		if r.ExecPnl != "" {
			f.RealizedPnl = new(n.of(r.ExecPnl))
		}
		if r.TradeScope != "" {
			f.Maker = new(r.TradeScope == "Maker")
		}
		for _, fee := range r.FeeDetail {
			if f.FeeAsset == "" || f.FeeAsset == fee.FeeToken { // one token pays; a second one could not be added to it
				f.FeeAsset = fee.FeeToken
				f.Fee += n.of(fee.Fee)
			}
		}
		if !n.ok || r.ExecID == "" || r.Symbol == "" || f.Qty <= 0 || f.Price <= 0 || f.Side != "buy" && f.Side != "sell" {
			return nil, "", malformed("fill")
		}
		out = append(out, f)
	}
	return out, more(next, cursor, len(rows)), nil
}

func (p popdex) Funding(ctx context.Context, from, to time.Time, cursor string) ([]Funding, string, error) {
	var rows []struct{ Symbol, PositionSide, MarginMode, CreatedAt, HoldQty, FundingFee, FundingRate string }
	next, _, err := p.read(ctx, "history/funding-rate", window(from, to, cursor), popdexHistory, &rows)
	if err != nil {
		return nil, "", err
	}
	out := make([]Funding, 0, len(rows))
	for _, r := range rows {
		n := numbers{true}
		f := Funding{Symbol: contract(r.Symbol), VenueSymbol: r.Symbol, PositionSide: strings.ToLower(r.PositionSide),
			ExtID: strings.Join([]string{r.Symbol, r.PositionSide, r.MarginMode, r.CreatedAt}, ":"), // it has no id of its own
			Qty:   n.of(r.HoldQty), Rate: n.of(r.FundingRate), Amount: n.of(r.FundingFee), At: n.at(r.CreatedAt)}
		if f.PositionSide != Long && f.PositionSide != Short {
			f.PositionSide = ""
		}
		if !n.ok || r.Symbol == "" {
			return nil, "", malformed("funding payment")
		}
		out = append(out, f)
	}
	return out, more(next, cursor, len(rows)), nil
}

// more is the cursor to go on with, "" after the last page.
func more(next, cursor string, rows int) string {
	if rows < popdexPage || next == cursor {
		return ""
	}
	return next
}
