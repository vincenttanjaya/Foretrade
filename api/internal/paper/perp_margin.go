package paper

import (
	"cmp"
	"math"
	"slices"

	"github.com/vincenttanjaya/Foretrade/api/internal/market"
)

// PerpTier is one tier of a contract's margin table.
type PerpTier = perpTier

// PerpMargin is what one venue asks of one contract: the terms code outside
// this package (the holding planner) computes liquidations with, so a second
// venue is another value and not another formula. PopdexMargin reads PopDEX's.
type PerpMargin struct {
	Venue           string     `json:"venue"`
	Contract        string     `json:"contract"` // "" when the venue lists none and the terms stand in
	AsOf            string     `json:"asOf"`     // when they were last read as the venue published them
	MaxLeverage     int        `json:"maxLeverage"`
	FeeRate         float64    `json:"feeRate"`         // taker, a fraction of the value
	LiquidationRate float64    `json:"liquidationRate"` // extra charge on a liquidated value
	Tiers           []PerpTier `json:"tiers"`
	BaseFunding     float64    `json:"baseFunding"` // hourly, what longs pay while the perp trades at its index
	FundingCap      float64    `json:"fundingCap"`  // hourly, either way; 0 = none known

	// Binance's way of applying a table (perpTerms); both false for PopDEX's.
	WholeTier    bool `json:"-"` // the initial margin is the whole value at the leverage its own tier allows
	NoClosingFee bool `json:"-"` // no taker fee on top of the maintenance rate
}

// popdexStockFunding is PopDEX's base rate on stock perpetuals, 0.005% per 8 hours (/trading/RWA-futures).
const popdexStockFunding = 0.00005 / 8

// PopdexMargin is PopDEX's terms for symbol. listed is false when it has no
// contract for it: the terms are then the ones it gives large US stocks (20x,
// 3% maintenance), a stand-in to say so of. A perp account is stricter with
// such a symbol (perpUnlisted): what it allows is not what another venue offers.
func PopdexMargin(symbol string) (m PerpMargin, listed bool) {
	info, _ := market.Lookup(symbol)
	book := InForce()
	t, listed := book.by[market.PopdexName(info.Symbol)]
	if !listed {
		t = book.by["AAPL"]
		t.Contract = ""
	}
	m = PerpMargin{Venue: "PopDEX", Contract: t.Contract, AsOf: t.AsOf, MaxLeverage: t.MaxLeverage, FeeRate: PerpFeeRate,
		Tiers: t.Tiers, BaseFunding: popdexStockFunding, FundingCap: t.fundingCap / 8}
	if info.Class == market.Crypto {
		m.BaseFunding = 0.0001 / 8
	}
	return m, listed
}

// Initial is the initial margin of a position worth value at a leverage setting.
func (m PerpMargin) Initial(value float64, leverage int) float64 {
	return perpTerms{Tiers: m.Tiers, WholeTier: m.WholeTier}.initial(value, leverage)
}

// Maintenance is the maintenance margin of a position worth value, the taker fee of closing it included where the venue adds it.
func (m PerpMargin) Maintenance(value float64) float64 {
	fee := m.FeeRate
	if m.NoClosingFee {
		fee = 0
	}
	return perpTerms{Tiers: m.Tiers}.tiered(value, func(x perpTier) float64 { return x.MaintenanceRate + fee })
}

// TradedMargin is the terms a paper account on perp exchange rules holds symbol
// under: PopDEX's, Binance's for a contract priced there, or the cautious
// stand-in for what neither lists. ok is false for what has no perp here.
func TradedMargin(symbol string) (m PerpMargin, ok bool) {
	info, _ := market.Lookup(symbol)
	t, ok := perpTermsOf(info)
	return t.margin(), ok
}

// Terms are the margin terms EstimateMargin works h out on; there as in TermsBook.EstimateMargin.
func (h PerpHolding) Terms(there bool) PerpMargin { return h.terms(InForce(), there).margin() }

func (t perpTerms) margin() PerpMargin {
	return PerpMargin{Venue: cmp.Or(t.Venue, "PopDEX"), Contract: t.Contract, AsOf: cmp.Or(t.AsOf, perpTermsAsOf), MaxLeverage: t.MaxLeverage,
		FeeRate: t.fee(), Tiers: t.Tiers, FundingCap: t.fundingBound(), WholeTier: t.WholeTier, NoClosingFee: t.NoClosingFee}
}

// Carries is the largest position whose initial margin at a leverage setting fits in margin.
func (m PerpMargin) Carries(margin float64, leverage int) float64 {
	from := 0.0
	for i, x := range m.Tiers {
		by := float64(max(min(leverage, x.MaxLeverage), 1))
		if need := (x.UpTo - from) / by; i < len(m.Tiers)-1 && margin > need {
			margin, from = margin-need, x.UpTo
			continue
		}
		return from + margin*by
	}
	return 0
}

// LiquidationPrice is the mark at which a position of qty (signed) that has
// equity behind it at mark meets its maintenance margin; nil when no price does.
func (m PerpMargin) LiquidationPrice(equity, qty, mark float64) *float64 {
	t := perpTerms{Tiers: m.Tiers, NoClosingFee: m.NoClosingFee}
	if !m.NoClosingFee && m.FeeRate != PerpFeeRate { // perp.go's formulas add PopDEX's fee
		t.Tiers = slices.Clone(m.Tiers)
		for i := range t.Tiers {
			t.Tiers[i].MaintenanceRate += m.FeeRate - PerpFeeRate
		}
	}
	return liquidationPrice(equity, t.maintenance(math.Abs(qty)*mark), qty, mark, t)
}
