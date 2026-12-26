package live

import (
	"context"
	"math"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/vincenttanjaya/Foretrade/api/internal/live/readonly"
)

// unified is bitget for a unified trading account (v3): the same key, other
// paths and names. From documentation, not seen live (www.bitget.com/api-doc/uta).
type unified struct{ bitget }

func futuresOnly() url.Values { return url.Values{"category": {bitgetProduct}} }

func (b *unified) Overview(ctx context.Context) (o overview, at time.Time, err error) {
	var d struct{ AccountEquity, MgnRatio string }
	if at, err = b.get(ctx, readonly.UnifiedAssets, nil, &d); err != nil {
		return o, at, err
	}
	n := numbers{true}
	// mgnRatio is maintenance and the fee of a liquidation against the equity. Nothing here is documented as the free margin.
	ratio := n.of(d.MgnRatio)
	o = overview{Equity: n.of(d.AccountEquity), MarginRatio: &ratio}
	if d.MgnRatio == "" {
		o.MarginRatio = nil
	}
	if !n.ok || d.AccountEquity == "" {
		return o, at, broken("bitget", "account")
	}
	return o, at, nil
}

func (b *unified) Positions(ctx context.Context) ([]held, error) {
	var d struct {
		List []struct {
			Symbol, HoldMode, PosSide, MarginMode, PositionBalance, Total, Leverage, AvgPrice string
			UnrealisedPnl, LiquidationPrice, MarkPrice, CreatedTime, UpdatedTime              string
			TotalFunding, OpenFeeTotal, CloseFeeTotal                                         string
		}
	}
	if _, err := b.get(ctx, readonly.UnifiedPositions, futuresOnly(), &d); err != nil {
		return nil, err
	}
	out := []held{}
	for _, r := range d.List {
		h, ok := bitgetHeld(bitgetPosition{r.Symbol, r.PosSide, r.HoldMode, r.MarginMode, r.Total, r.AvgPrice, r.MarkPrice, r.Leverage, r.PositionBalance, r.UnrealisedPnl, r.LiquidationPrice, r.CreatedTime, r.UpdatedTime})
		n := numbers{true}
		// "Less than or equal to 0 means liquidation will not occur" (Get Position Info). The classic account's page does not say.
		h.Never = r.LiquidationPrice != "" && h.Liquidation == nil
		if r.TotalFunding != "" { // signed as the fees beside it: < 0 = paid
			h.Funding = new(n.of(r.TotalFunding))
		}
		if r.OpenFeeTotal != "" {
			h.Fees = new(-n.of(r.OpenFeeTotal) - n.of(r.CloseFeeTotal))
		}
		if !ok || !n.ok {
			return nil, broken("bitget", "position")
		}
		if h.Qty > 0 {
			out = append(out, h)
		}
	}
	b.seen = out
	return out, nil
}

func (b *unified) Stops(ctx context.Context) ([]exit, error) {
	out := []exit{}
	if len(b.seen) == 0 {
		return out, nil
	}
	var rows []struct{ Symbol, Qty, Side, PosSide, Type, TakeProfit, StopLoss string }
	if _, err := b.get(ctx, readonly.UnifiedPlans, futuresOnly(), &rows); err != nil {
		return nil, err
	}
	for _, r := range rows {
		side := strings.ToLower(r.PosSide)
		h, ok := closing(b.seen, r.Symbol, side)
		if !ok {
			if side != Long && side != Short && slices.ContainsFunc(b.seen, func(h held) bool { return h.VenueSymbol == r.Symbol }) {
				out = append(out, exit{VenueSymbol: r.Symbol})
			}
			continue
		}
		n := numbers{true}
		x := against(h, n.of(r.Qty)) // none stated: for the whole position
		stop, target := n.of(r.StopLoss), n.of(r.TakeProfit)
		if !n.ok {
			return nil, broken("bitget", "strategy order")
		}
		if r.Type != "" && r.Type != "tpsl" || stop <= 0 && target <= 0 { // a trigger or trailing order: what it closes is not told
			out = append(out, exit{VenueSymbol: r.Symbol})
			continue
		}
		if stop > 0 {
			x.Price = stop
			out = append(out, x)
		}
		if target > 0 {
			x.Price, x.Target = target, true
			out = append(out, x)
		}
	}
	return out, nil
}

func (b *unified) Fills(ctx context.Context, from, to time.Time, cursor string) ([]Fill, string, error) {
	q := bitgetWindow(from, to, "cursor", cursor)
	q.Set("category", bitgetProduct)
	var d struct {
		List []struct {
			ExecID, OrderID, Symbol, Side, ExecPrice, ExecQty, ExecPnl, TradeSide, TradeScope, CreatedTime string
			FeeDetail                                                                                      []struct{ FeeCoin, Fee string }
		}
		Cursor string
	}
	if _, err := b.get(ctx, readonly.UnifiedFills, q, &d); err != nil {
		return nil, "", err
	}
	out := make([]Fill, 0, len(d.List))
	for _, r := range d.List {
		n := numbers{true}
		f := Fill{ExtID: r.ExecID, Symbol: bitgetSymbol(r.Symbol), VenueSymbol: r.Symbol, Side: strings.ToLower(r.Side), Qty: n.of(r.ExecQty), Price: n.of(r.ExecPrice),
			OrderID: r.OrderID, Cause: bitgetCause(r.TradeSide), At: n.at(r.CreatedTime)}
		switch buys := f.Side == "buy"; strings.ToLower(r.TradeSide) { // side is what was done; in one-way mode tradeSide says neither
		case "open":
			f.PositionSide = map[bool]string{true: Long, false: Short}[buys]
		case "close":
			f.PositionSide = map[bool]string{true: Short, false: Long}[buys]
		}
		if r.ExecPnl != "" {
			f.RealizedPnl = new(n.of(r.ExecPnl))
		}
		if r.TradeScope != "" {
			f.Maker = new(strings.EqualFold(r.TradeScope, "maker"))
		}
		for _, fee := range r.FeeDetail {
			if f.FeeAsset == "" || f.FeeAsset == fee.FeeCoin {
				f.FeeAsset = fee.FeeCoin
				f.Fee += n.of(fee.Fee) // positive when paid, unlike in v2
			}
		}
		if !n.ok || !f.whole() {
			return nil, "", broken("bitget", "trade")
		}
		out = append(out, f)
	}
	return out, further(d.Cursor, cursor, len(d.List)), nil
}

func (b *unified) Funding(ctx context.Context, from, to time.Time, cursor string) ([]Funding, string, error) {
	q := bitgetWindow(from, to, "cursor", cursor)
	q.Set("category", bitgetProduct)
	var d struct {
		List   []struct{ ID, Symbol, Coin, Type, Amount, Ts string }
		Cursor string
	}
	if _, err := b.get(ctx, readonly.UnifiedRecords, q, &d); err != nil {
		return nil, "", err
	}
	out := []Funding{}
	for _, r := range d.List {
		paid := strings.HasSuffix(r.Type, "SETTLE_FEE_USER_OUT")
		if !paid && !strings.HasSuffix(r.Type, "SETTLE_FEE_USER_IN") {
			continue // every other movement of the account
		}
		n := numbers{true}
		f := Funding{ExtID: r.ID, Symbol: bitgetSymbol(r.Symbol), VenueSymbol: r.Symbol, Amount: math.Abs(n.of(r.Amount)), At: n.at(r.Ts)}
		if paid { // the type tells the direction; whether the amount has a sign too is not documented
			f.Amount = -f.Amount
		}
		if !n.ok || r.ID == "" || r.Symbol == "" || r.Amount == "" {
			return nil, "", broken("bitget", "funding payment")
		}
		if slices.Contains(dollars, r.Coin) {
			out = append(out, f)
		}
	}
	return out, further(d.Cursor, cursor, len(d.List)), nil
}
