package plan

// LossAt is what a position of signed qty loses when it goes from one price to
// a close at level, with the exit's fee and slippage: how every risk here is
// counted, for a book that is not the paper account (internal/practice).
func LossAt(qty, from, level, fee, slip float64) float64 { return lossAt(qty, from, level, fee, slip) }
