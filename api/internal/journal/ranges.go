package journal

// The ranges the journal's statistics carry, for other records of results.

// WinRate is wins of n > 0 in percent with its 95% range.
func WinRate(wins, n int) Range { return winRate(wins, n) }

// MeanRange is the mean of at least one value with its 95% range; under five values it has none.
func MeanRange(xs []float64) Range { return meanRange(xs, resamples) }
