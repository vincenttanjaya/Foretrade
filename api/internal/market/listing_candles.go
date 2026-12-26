package market

import "github.com/vincenttanjaya/Foretrade/api/internal/yahoo"

// ListingCandles are a Yahoo chart's bars as this package stamps and groups
// them for interval (1h, 4h, 1d), in the listing's own currency: for a reader
// of a listing's whole past that has no use for USD (internal/practice).
// The chart must hold daily bars for 1d and 60-minute bars for the others.
func ListingCandles(ch yahoo.Chart, interval string) []Candle {
	return feedCandles(ch.Bars, interval, ch.Meta.Location())
}
