package paper

import (
	"context"
	"maps"
	"slices"

	"github.com/jackc/pgx/v5"
)

// Held is what an account holds, without a price: all there is to say of it
// while no market can be read. Equity is not known then, unless nothing is open.
type Held struct {
	Mode      string
	Cash      float64
	Positions []HeldPosition // by symbol
}

type HeldPosition struct {
	Symbol string
	Qty    float64 // < 0 = short
}

// Held reads the account and asks no market.
func (e *Engine) Held(ctx context.Context, userID string) (Held, error) {
	out := Held{Positions: []HeldPosition{}}
	err := pgx.BeginFunc(ctx, e.db, func(tx pgx.Tx) error {
		a, positions, err := load(ctx, tx, userID, false)
		if err != nil {
			return err
		}
		out.Mode, out.Cash = a.Mode, a.Cash
		for _, sym := range slices.Sorted(maps.Keys(positions)) {
			out.Positions = append(out.Positions, HeldPosition{sym, positions[sym].Qty})
		}
		return nil
	})
	return out, err
}
