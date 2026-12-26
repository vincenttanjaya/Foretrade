package paper

import "github.com/vincenttanjaya/Foretrade/api/internal/market"

// VenueTerms is what a perp's exchange asks of a position in it, in short.
type VenueTerms struct {
	Contract    string
	MaxLeverage int
	UpTo        float64 // the most, in dollars, a position may be worth at that leverage
	FeeRate     float64 // taker, a fraction of the value
	Estimated   bool    // the exchange's own steps for this contract aren't known here
	AsOf        string  // when they were read
}

// VenueTermsOf is symbol's terms on PopDEX, or on Binance for its own rows. ok
// is false for what neither lists.
func VenueTermsOf(symbol string) (v VenueTerms, ok bool) {
	info, _ := market.Lookup(symbol)
	t, ok := perpTermsOf(info)
	if !ok || t.Contract == "" || len(t.Tiers) == 0 {
		return VenueTerms{}, false
	}
	v = VenueTerms{Contract: t.Contract, MaxLeverage: t.MaxLeverage, UpTo: t.Tiers[0].UpTo, FeeRate: t.fee(), Estimated: t.Estimated, AsOf: t.AsOf}
	if v.AsOf == "" {
		v.AsOf = perpTermsAsOf
	}
	return v, true
}
