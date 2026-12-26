package live

import (
	"cmp"
	"math"
	"slices"
)

// bookKey is what never nets against anything else: an account's contract, or one side of it where it can hold both.
type bookKey struct{ account, symbol, side string }

func (f Fill) book() bookKey { return bookKey{f.AccountID, f.VenueSymbol, f.PositionSide} }

// signed is the size f adds to a position, < 0 for a sale.
func (f Fill) signed() float64 {
	if f.Side == "sell" {
		return -f.Qty
	}
	return f.Qty
}

// inOrder is fills by time. An export knows whole seconds, and the slices of
// one order share one: there the profit a fill states tells its place. One
// with a profit closes, one with none opens, so each comes when the position
// is on the side it needs. Read the wrong way round, an order that turned a
// long into a short would close the long twice and lose the short.
func inOrder(fills []Fill) []Fill {
	fills = slices.Clone(fills)
	slices.SortStableFunc(fills, func(a, b Fill) int {
		return cmp.Or(a.At.Compare(b.At), cmp.Compare(a.AccountID, b.AccountID), cmp.Compare(a.VenueSymbol, b.VenueSymbol), cmp.Compare(a.PositionSide, b.PositionSide))
	})
	sizes := map[bookKey]float64{}
	for i := 0; i < len(fills); {
		j, k := i+1, fills[i].book()
		for j < len(fills) && fills[j].At.Equal(fills[i].At) && fills[j].book() == k {
			j++
		}
		sizes[k] = settle(fills[i:j], sizes[k])
		i = j
	}
	return fills
}

// settle puts one book's fills of one moment in order and returns the size after them.
func settle(fills []Fill, size float64) float64 {
	const (
		opens   = iota // states no profit
		unknown        // states nothing: the order it came in
		closes         // states a profit
		kinds
	)
	silent := !slices.ContainsFunc(fills, func(f Fill) bool { return value(f.RealizedPnl) != 0 }) // else a blank is a file's way to write 0
	var queues [kinds][2][]Fill                                                                   // by whether it buys
	for _, f := range fills {
		kind := opens
		if value(f.RealizedPnl) != 0 {
			kind = closes
		} else if f.RealizedPnl == nil && silent {
			kind = unknown
		}
		buys := 1
		if f.Side == "sell" || kind == unknown {
			buys = 0
		}
		queues[kind][buys] = append(queues[kind][buys], f)
	}
	largest := math.Abs(size)
	for i := range fills {
		var from *[]Fill
		fits := func(kind, side int) bool {
			if from == nil && len(queues[kind][side]) > 0 {
				from = &queues[kind][side]
			}
			return from != nil
		}
		long, short := size > largest*1e-9, size < -largest*1e-9
		_ = !short && fits(opens, 1) || !long && fits(opens, 0) || fits(unknown, 0) ||
			short && fits(closes, 1) || long && fits(closes, 0) || // what is left contradicts the size known here
			fits(opens, 1) || fits(opens, 0) || fits(closes, 1) || fits(closes, 0)
		f := (*from)[0]
		*from = (*from)[1:]
		fills[i] = f
		if q := f.signed(); value(f.RealizedPnl) == 0 || size*q < 0 { // else it closed what was opened before the first fill at hand
			size += q
			largest = max(largest, math.Abs(size))
		}
	}
	if math.Abs(size) <= largest*1e-9 {
		return 0
	}
	return size
}
