package paper

import (
	"cmp"
	"maps"
	"math"

	"github.com/vincenttanjaya/Foretrade/api/internal/market"
)

// Preview is what an order would do to an account: the numbers fillOrder would
// book, worked out from a Portfolio and stored nowhere.
type Preview struct {
	Position Position // after the order, valued at its price; Qty 0 when nothing is left
	Qty      float64  // what the order trades, unsigned
	Fill     float64  // the price it fills at, slippage included
	Fee      float64
	Margin   float64 // perp accounts: the initial margin it adds, < 0 when it frees some
	Fits     bool    // the account's buying power or margin covers it
	Adds     bool    // it opens or adds risk (AddsRisk)
}

// PreviewOrder is an order to preview. Notional counts when Qty is 0.
type PreviewOrder struct {
	Symbol, Side         string
	Qty, Notional        float64
	Price                float64 // the mark it would fill around
	StopLoss, TakeProfit *float64
	Leverage             *int
}

// Preview works o out against p, with this symbol valued at o.Price and every
// other mark as it is. The error is a ValidationError.
func (p Portfolio) Preview(o PreviewOrder) (Preview, error) {
	info, ok := market.Lookup(o.Symbol)
	switch {
	case !ok:
		return Preview{}, invalid("unknown symbol %q", o.Symbol)
	case o.Side != "buy" && o.Side != "sell":
		return Preview{}, invalid("side must be buy or sell")
	case !(o.Price > 0) || math.IsInf(o.Price, 0) || !(o.Qty > 0 || o.Notional > 0) || !finite(o.Qty) || !finite(o.Notional):
		return Preview{}, invalid("price and size must be positive")
	}
	acct := account{Cash: p.Cash, Staked: p.PredictionStakes, Mode: p.Mode}
	if err := acct.checkPerpOrder(info.Symbol, o.Leverage); err != nil {
		return Preview{}, err
	}
	positions, marks := map[string]position{}, map[string]float64{}
	for _, x := range p.Positions {
		q := position{Qty: x.Qty, AvgPrice: x.AvgPrice, StopLoss: x.StopLoss, TakeProfit: x.TakeProfit}
		if x.Perp != nil {
			q.Leverage, q.Funding = x.Perp.Leverage, x.Perp.Funding
		}
		positions[x.Symbol], marks[x.Symbol] = q, x.MarkPrice
	}
	marks[info.Symbol] = o.Price
	_, before, _ := margin(acct.Cash, positions, marks)

	out := Preview{Fill: FillPrice(o.Price, o.Side == "buy")}
	out.Qty = o.Qty
	if out.Qty == 0 {
		out.Qty = o.Notional / out.Fill
	}
	signed := out.Qty
	if o.Side == "sell" {
		signed = -signed
	}
	pos := positions[info.Symbol]
	f := BookAt(pos.Qty, pos.AvgPrice, signed, out.Fill, acct.feeRateOn(info.Symbol))
	out.Fee, out.Adds = f.Fee, AddsRisk(pos.Qty, f.Qty, o.Price)
	next := position{Qty: f.Qty, AvgPrice: f.AvgPrice, StopLoss: o.StopLoss, TakeProfit: o.TakeProfit}
	if f.Qty*pos.Qty > 0 {
		next.StopLoss, next.TakeProfit = cmp.Or(o.StopLoss, pos.StopLoss), cmp.Or(o.TakeProfit, pos.TakeProfit)
	}
	grows := math.Abs(f.Qty) > math.Abs(pos.Qty)
	if acct.Mode == ModePerp {
		next.Leverage = cmp.Or(pos.Leverage, min(perpDefaultLeverage, perpTermsFor(info.Symbol).MaxLeverage))
		if o.Leverage != nil && grows {
			next.Leverage = *o.Leverage
		}
	}
	after := maps.Clone(positions)
	if f.Qty == 0 {
		delete(after, info.Symbol)
	} else {
		after[info.Symbol] = next
	}
	acct.Cash += f.CashDelta
	if acct.Mode == ModePerp {
		equity, initial, _ := margin(acct.Cash, after, marks)
		out.Margin, out.Fits = initial-before, !grows || equity > 0 && equity >= initial
	} else {
		equity, gross := exposure(acct.Cash+acct.Staked, after, marks)
		out.Fits = !grows || equity > 0 && gross <= maxGross*equity
	}
	for _, x := range buildPortfolio(acct, after, marks, nil).Positions {
		if x.Symbol == info.Symbol {
			out.Position = x
		}
	}
	return out, nil
}

// PerpEstimate is the margin of one perp position and where it is liquidated,
// on the symbol's own terms (perp_terms.go).
type PerpEstimate struct {
	Leverage    int      // as asked for, or the symbol's cap where that is lower
	MaxLeverage int      // the cap of the first tier
	Contract    string   // whose terms they are, "" where they are our estimate
	Margin      float64  // initial margin
	Liquidation *float64 // nil when no price above zero gets there
}

// EstimatePerp works out a position of signed qty held at price with
// collateral behind it: the whole account's equity where margin is shared,
// or 0 for the position's own margin alone (isolated). It counts no other
// position. ok is false for what has no perp.
func EstimatePerp(symbol string, qty, price float64, leverage int, collateral float64) (est PerpEstimate, ok bool) {
	info, _ := market.Lookup(symbol)
	terms, ok := perpTermsOf(info)
	if !ok || !(price > 0) || qty == 0 || !finite(qty) || !finite(price) {
		return PerpEstimate{}, false
	}
	value := math.Abs(qty) * price
	est = PerpEstimate{Leverage: max(min(leverage, terms.MaxLeverage), 1), MaxLeverage: terms.MaxLeverage, Contract: terms.Contract}
	est.Margin = terms.initial(value, est.Leverage)
	if collateral == 0 {
		collateral = est.Margin
	}
	est.Liquidation = liquidationPrice(collateral, terms.maintenance(value), qty, price, terms)
	return est, true
}
