package paper

import (
	"math"
	"slices"
	"strings"

	"github.com/vincenttanjaya/Foretrade/api/internal/market"
)

// PerpHolding is a perp position held somewhere else, for EstimateMargin.
type PerpHolding struct {
	Symbol   string  // Foretrade's, or the exchange's name for the contract
	Qty      float64 // signed
	Mark     float64
	Leverage float64 // the setting, 0 = unknown
}

// maintenanceShare is what a venue keeps of the initial margin at a tier's
// maximum leverage: 60% in PopDEX's stock tables (3% at 20x, 12% at 5x).
const maintenanceShare = 0.6

// contract is PopDEX's name for what h holds, however the exchange writes it.
func (h PerpHolding) contract() string {
	if info, ok := market.Lookup(h.Symbol); ok {
		return market.PopdexName(info.Symbol)
	}
	name, _ := strings.CutSuffix(strings.ToUpper(h.Symbol), "USDT")
	return name
}

// terms are PopDEX's published margin tiers where they can apply to h. The
// position may be at another exchange, and at more leverage than PopDEX allows
// on the contract; then a flat maintenance rate stands in, taken from the
// leverage, or its 20x stocks' when that is unknown too. ESTIMATE either way.
// there says that it is at PopDEX, so its table holds whatever the leverage.
func (h PerpHolding) terms(b *TermsBook, there bool) perpTerms {
	if t, ok := b.by[h.contract()]; ok && (there || h.Leverage <= float64(t.MaxLeverage)) {
		return t
	}
	rate := 0.03
	if h.Leverage > 0 {
		rate = maintenanceShare / max(h.Leverage, 1)
	}
	return perpTerms{MaxLeverage: 1, Tiers: []perpTier{{UpTo: math.MaxFloat64, MaxLeverage: 1, MaintenanceRate: rate}}}
}

// EstimateMargin is the maintenance margin of holdings that share equity, and
// the mark at which each would have the account liquidated, other symbols
// unchanged (nil: no price does). Holdings of one symbol move together: those
// on one side are one position, as at the exchange, and a long and a short of
// it (hedge mode) pay for each other. For isolated margin, pass one holding and
// the position's own margin plus its open profit. On PopDEX's tables: an
// estimate for a position anywhere else.
func EstimateMargin(equity float64, holdings []PerpHolding) (maintenance float64, liquidation []*float64) {
	return InForce().EstimateMargin(equity, holdings, false)
}

// EstimateMargin is the same on the terms of b; there says that the positions are at PopDEX.
func (b *TermsBook) EstimateMargin(equity float64, holdings []PerpHolding, there bool) (maintenance float64, liquidation []*float64) {
	sides, of := Sides(holdings)
	for _, h := range sides {
		maintenance += h.terms(b, there).maintenance(math.Abs(h.Qty) * h.Mark)
	}
	each := make([]*float64, len(sides))
	for i, own := range sides {
		terms := own.terms(b, there)
		if j := opposite(sides, i); j >= 0 {
			each[i] = hedgedLiquidation(equity, maintenance, own, sides[j], terms, sides[j].terms(b, there))
		} else {
			each[i] = liquidationPrice(equity, maintenance, own.Qty, own.Mark, terms)
		}
	}
	liquidation = make([]*float64, len(holdings))
	for i := range holdings {
		liquidation[i] = each[of[i]]
	}
	return maintenance, liquidation
}

// Sides are holdings as an exchange counts them on shared margin: all of one
// contract on one side are one position, so its steps go by their sum. of is
// each holding's place among them.
func Sides(holdings []PerpHolding) (sides []PerpHolding, of []int) {
	type side struct {
		contract string
		long     bool
	}
	at := map[side]int{}
	of = make([]int, len(holdings))
	for i, h := range holdings {
		k := side{h.contract(), h.Qty > 0}
		j, ok := at[k]
		if !ok {
			j = len(sides)
			at[k], sides = j, append(sides, h)
		} else {
			one := sides[j]
			h.Qty, h.Leverage = h.Qty+one.Qty, max(h.Leverage, one.Leverage)
			sides[j] = h
		}
		of[i] = j
	}
	return sides, of
}

// opposite is the other side of i's contract among sides, -1 without one.
func opposite(sides []PerpHolding, i int) int {
	return slices.IndexFunc(sides, func(h PerpHolding) bool {
		return h.contract() == sides[i].contract() && (h.Qty > 0) != (sides[i].Qty > 0)
	})
}

// hedgedLiquidation is the price on own's losing side at which an account that
// also holds other, the opposite side of the same symbol, is liquidated; nil
// when none is. What is left over the maintenance margin bends one way only, so
// there is one such price at most.
func hedgedLiquidation(equity, maintenance float64, own, other PerpHolding, a, b perpTerms) *float64 {
	needs := func(x float64) float64 {
		return a.maintenance(math.Abs(own.Qty)*x) + b.maintenance(math.Abs(other.Qty)*x)
	}
	others := maintenance - needs(own.Mark)
	safe := func(x float64) bool { return equity+(own.Qty+other.Qty)*(x-own.Mark)-others > needs(x) }
	good, bad := own.Mark, 0.0
	if !safe(good) {
		return &good // it is due already
	}
	if own.Qty < 0 {
		for bad = 2 * good; safe(bad); bad *= 2 {
			if bad > 1e6*own.Mark {
				return nil
			}
		}
	} else if safe(bad) {
		return nil
	}
	for range 100 {
		if x := (good + bad) / 2; safe(x) {
			good = x
		} else {
			bad = x
		}
	}
	return &bad
}
