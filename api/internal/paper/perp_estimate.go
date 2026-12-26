package paper

import (
	"math"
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

// terms are PopDEX's published margin tiers where they can apply to h. The
// position may be at another exchange, and at more leverage than PopDEX allows
// on the contract; then a flat maintenance rate stands in, taken from the
// leverage, or its 20x stocks' when that is unknown too. ESTIMATE either way.
// there says that it is at PopDEX, so its table holds whatever the leverage.
func (h PerpHolding) terms(b *TermsBook, there bool) perpTerms {
	name, _ := strings.CutSuffix(strings.ToUpper(h.Symbol), "USDT")
	if info, ok := market.Lookup(h.Symbol); ok {
		name = market.PopdexName(info.Symbol)
	}
	if t, ok := b.by[name]; ok && (there || h.Leverage <= float64(t.MaxLeverage)) {
		return t
	}
	rate := 0.03
	if h.Leverage > 0 {
		rate = maintenanceShare / max(h.Leverage, 1)
	}
	return perpTerms{MaxLeverage: 1, Tiers: []perpTier{{UpTo: math.MaxFloat64, MaxLeverage: 1, MaintenanceRate: rate}}}
}

// EstimateMargin is the maintenance margin of holdings that share equity, and
// the mark at which each alone would have the account liquidated, the others'
// unchanged (nil: no price does). For isolated margin, pass one holding and
// the position's own margin plus its open profit. On PopDEX's tables: an
// estimate for a position anywhere else.
func EstimateMargin(equity float64, holdings []PerpHolding) (maintenance float64, liquidation []*float64) {
	return InForce().EstimateMargin(equity, holdings, false)
}

// EstimateMargin is the same on the terms of b; there says that the positions are at PopDEX.
func (b *TermsBook) EstimateMargin(equity float64, holdings []PerpHolding, there bool) (maintenance float64, liquidation []*float64) {
	for _, h := range holdings {
		maintenance += h.terms(b, there).maintenance(math.Abs(h.Qty) * h.Mark)
	}
	liquidation = make([]*float64, len(holdings))
	for i, h := range holdings {
		liquidation[i] = liquidationPrice(equity, maintenance, h.Qty, h.Mark, h.terms(b, there))
	}
	return maintenance, liquidation
}
