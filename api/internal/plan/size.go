package plan

import (
	"math"

	"github.com/vincenttanjaya/Foretrade/api/internal/market"
	"github.com/vincenttanjaya/Foretrade/api/internal/paper"
)

// SizeInput is what a position is sized from.
type SizeInput struct {
	Symbol, Side string
	Equity       float64 // what the risk is a share of
	RiskPct      float64 // % of the equity lost when the stop is hit, fees and slippage included
	Entry, Stop  float64
	FeeRate      float64 // on each fill, a share of the notional
	Slippage     float64 // on each fill, a share of the price
	Leverage     int     // 0: no leverage, so no margin or liquidation
	Isolated     bool    // the position's own margin stands behind it, not the whole equity

	// Book is the account the order joins: its margin and every other position
	// count then. Nil sizes the position on its own.
	Book *paper.Portfolio
}

// Sized is the size that loses the risk at the stop, and what holding it takes.
type Sized struct {
	Qty        float64 `json:"qty"`
	Notional   float64 `json:"notional"`   // at the entry, slippage included: the order's USD amount
	RiskUsd    float64 `json:"riskUsd"`    // the loss at the stop, costs included
	Costs      float64 `json:"costs"`      // of that, fees and slippage of both fills
	StopPct    float64 `json:"stopPct"`    // the stop's distance from the entry
	Leverage   int     `json:"leverage"`   // 0 without
	Margin     float64 `json:"margin"`     // initial margin it needs; 0 without leverage
	Fits       bool    `json:"fits"`       // the equity or the account's free margin covers it
	Liquidated bool    `json:"liquidated"` // liquidation comes before the stop
	// Liquidation is the estimated price; nil without leverage, or when no price gets there.
	Liquidation *float64 `json:"liquidation"`
	Warning     string   `json:"warning"` // one sentence when it doesn't fit or the stop would never be reached, else ""
}

// Size works the position out. The error is a BadRequest. Pure.
func Size(in SizeInput) (Sized, error) {
	info, ok := market.Lookup(in.Symbol)
	dir := 1.0
	if in.Side == "sell" {
		dir = -1
	}
	finite := func(xs ...float64) bool {
		for _, x := range xs {
			if math.IsNaN(x) || math.IsInf(x, 0) {
				return false
			}
		}
		return true
	}
	switch {
	case !ok:
		return Sized{}, bad("Unknown symbol %q.", in.Symbol)
	case in.Side != "buy" && in.Side != "sell":
		return Sized{}, bad("side must be buy or sell.")
	case !finite(in.Equity, in.RiskPct, in.Entry, in.Stop, in.FeeRate, in.Slippage):
		return Sized{}, bad("Every number must be finite.")
	case !(in.Equity > 0):
		return Sized{}, bad("The account has no equity to size from.")
	case !(in.RiskPct > 0 && in.RiskPct <= 100):
		return Sized{}, bad("Risk must be over 0%% and up to 100%% of your equity.")
	case !(in.Entry > 0) || !(in.Stop > 0):
		return Sized{}, bad("The entry and the stop must be positive prices.")
	case in.FeeRate < 0 || in.FeeRate > 0.01 || in.Slippage < 0 || in.Slippage > 0.05:
		return Sized{}, bad("The fee must be 0%% to 1%%.")
	case in.Leverage < 0 || in.Leverage > 125:
		return Sized{}, bad("Leverage must be 1 to 125.")
	case dir*(in.Entry-in.Stop) <= 0:
		return Sized{}, bad("For a %s, the stop must be %s the entry.", map[bool]string{true: "long", false: "short"}[dir > 0], map[bool]string{true: "below", false: "above"}[dir > 0])
	}
	fill := in.Entry * (1 + dir*in.Slippage)
	perUnit := lossAt(dir, fill, in.Stop, in.FeeRate, in.Slippage) + fill*in.FeeRate
	risk := in.Equity * in.RiskPct / 100
	out := Sized{Qty: risk / perUnit, RiskUsd: risk, StopPct: math.Abs(in.Stop/in.Entry-1) * 100, Leverage: in.Leverage, Fits: true}
	out.Notional = out.Qty * fill
	out.Costs = risk - out.Qty*math.Abs(in.Entry-in.Stop)

	held := dir * out.Qty
	switch {
	case in.Book != nil:
		var leverage *int
		if in.Book.Perp != nil && in.Leverage > 0 {
			leverage = &in.Leverage
		}
		p, err := in.Book.Preview(paper.PreviewOrder{Symbol: info.Symbol, Side: in.Side, Qty: out.Qty, Price: in.Entry, StopLoss: &in.Stop, Leverage: leverage})
		if err != nil {
			return Sized{}, err
		}
		out.Fits, out.Margin, held = p.Fits, max(p.Margin, 0), p.Position.Qty
		if p.Position.Perp != nil {
			out.Leverage, out.Liquidation = p.Position.Perp.Leverage, p.Position.Perp.LiquidationPrice
		}
	case in.Leverage > 0:
		collateral := in.Equity
		if in.Isolated {
			collateral = 0
		}
		est, ok := paper.EstimatePerp(info.Symbol, held, in.Entry, in.Leverage, collateral)
		if !ok {
			return Sized{}, bad("%s has no perpetual here, so its leverage can't be worked out.", info.Symbol)
		}
		out.Leverage, out.Margin, out.Liquidation = est.Leverage, est.Margin, est.Liquidation
		out.Fits = est.Margin <= in.Equity
	default:
		out.Fits = out.Notional <= in.Equity
	}
	out.Liquidated = out.Liquidation != nil && (*out.Liquidation-in.Stop)*held >= 0 && held*dir > 0
	switch {
	case !out.Fits && in.Leverage == 0 && in.Book != nil && in.Book.Perp == nil:
		out.Warning = "This size is more than your buying power (" + money(in.Book.BuyingPower) + "). Risk less or use a wider stop."
	case !out.Fits && in.Leverage == 0:
		out.Warning = "This size is worth more than your equity, so it needs leverage."
	case !out.Fits:
		out.Warning = "This size needs " + money(out.Margin) + " of margin at " + num(float64(out.Leverage)) + "×, more than you have free. Risk less, or use a wider stop."
	case out.Liquidated:
		out.Warning = Liquidated(held, in.Entry, *out.Liquidation, out.Leverage, in.Isolated) + " Your stop is " + pct(out.StopPct) + " away, so it would be liquidated first."
	}
	return out, nil
}

// StopIdea is a stop a number of daily ranges away from the price.
type StopIdea struct {
	Ranges float64 `json:"ranges"` // 1 = one average daily range (ATR 14)
	Price  float64 `json:"price"`
	Pct    float64 `json:"pct"` // its distance from the entry
}

// StopIdeas are stops 1, 1.5 and 2 average true ranges from entry, on the losing side of side.
func StopIdeas(side string, entry, atr float64) []StopIdea {
	out := []StopIdea{}
	if !(atr > 0) || !(entry > 0) {
		return out
	}
	dir := 1.0
	if side == "sell" {
		dir = -1
	}
	for _, n := range []float64{1, 1.5, 2} {
		if p := tidy(entry - dir*n*atr); p > 0 {
			out = append(out, StopIdea{Ranges: n, Price: p, Pct: math.Abs(p/entry-1) * 100})
		}
	}
	return out
}

// tidy rounds a price to what a ticket shows: five significant digits, cents from $1,000 up.
func tidy(x float64) float64 {
	if !(x > 0) {
		return x
	}
	digits := max(4-int(math.Floor(math.Log10(x))), 2)
	p := math.Pow(10, float64(digits))
	return math.Round(x*p) / p
}
