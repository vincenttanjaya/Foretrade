package today

import (
	"context"
	"fmt"
	"time"

	"github.com/vincenttanjaya/Foretrade/api/internal/guardian"
)

// watched is what only the position watch knows: a closure ahead of a
// leveraged position, and what funding takes. The rest of what it sees is said
// by the positions themselves and by the calendar.
func (s *Service) watched(ctx context.Context, userID string, _ time.Time) (Found, error) {
	positions, err := guardian.New(s.d).Watched(ctx, userID)
	return Found{Items: watchItems(positions)}, err
}

func watchItems(positions []guardian.Position) []Item {
	var out []Item
	ahead := map[string][]guardian.Position{} // by account
	closing := map[string]guardian.Note{}
	for _, p := range positions {
		if p.SnoozedUntil != nil {
			continue
		}
		for _, n := range p.Notes {
			switch n.Check {
			case guardian.Break:
				if len(ahead[p.Account]) == 0 {
					closing[p.Account] = n
				}
				ahead[p.Account] = append(ahead[p.Account], p)
			case guardian.Paid, guardian.Dear:
				out = append(out, watchItem(p, n, "funding", closeBy+2))
			}
		}
	}
	for _, account := range []string{Real, Paper} {
		held := ahead[account]
		if len(held) == 0 {
			continue
		}
		i := watchItem(held[0], closing[account], "break", closeBy-1)
		if len(held) > 1 { // one line for all of them
			var names []string
			for _, p := range held {
				names = append(names, p.Name())
			}
			i.Key, i.Symbol = "watch:break:"+account, ""
			i.Text = fmt.Sprintf("Markets close for a while soon, and you hold %d leveraged positions: %s.", len(held), list(names, 4))
			i.Detail = "The price can jump when they open again. If you can't watch, make them smaller before the close."
		}
		out = append(out, i)
	}
	return out
}

func watchItem(p guardian.Position, n guardian.Note, kind string, rank float64) Item {
	i := Item{Key: "watch:" + n.Check + ":" + p.ID, Kind: kind, Level: Careful, Account: p.Account, Text: n.Text, Detail: n.About, Rank: rank, Action: &Action{"Open My trades", "/live"}}
	if p.Account == Paper {
		i.Action = &Action{"Open the paper account", "/account"}
	}
	if p.Known() {
		i.Symbol = p.Symbol
	}
	return i
}
