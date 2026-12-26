package today

import (
	"context"
	"errors"
	"fmt"
	"math"
	"net/url"
	"slices"
	"time"

	"github.com/vincenttanjaya/Foretrade/api/internal/stress"
)

// errUnplayed: a history was missing, so a quiet answer would read as safety.
var errUnplayed = errors.New("a price history could not be read")

// pastDays says when a day that has already happened would have liquidated what is held now.
func (s *Service) pastDays(ctx context.Context, userID string, _ time.Time) (Found, error) {
	books, err := stress.Of(s.d).Books(ctx, userID)
	if err != nil {
		return Found{}, err
	}
	var out Found
	for _, b := range books {
		if i, ok := pastItem(b, len(books) > 2); ok {
			out.Items = append(out.Items, i)
		}
		if unplayed(b) {
			err = errUnplayed
		}
	}
	return out, err
}

// unplayed reports that something b could be liquidated by is missing from its
// past days, for now: a history, or the paper account's prices.
func unplayed(b stress.Book) bool {
	return b.Liquidates && slices.ContainsFunc(b.Positions, func(p stress.Position) bool {
		return p.LeftOut == "unread" || p.LeftOut == "unpriced" && b.Account == stress.Paper
	})
}

// pastItem is the one line of an account; named when there is more than one real account.
func pastItem(b stress.Book, named bool) (Item, bool) {
	n := b.Past.Liquidated
	if n == 0 {
		return Item{}, false
	}
	whose := "your real positions"
	if b.Account == stress.Paper {
		whose = "your paper positions"
	}
	i := Item{Key: b.Account + ":" + b.ID + ":past", Kind: "past_day", Level: Danger, Account: b.Account, Rank: veryClose,
		Value: count(n, "day"), Action: &Action{"Open Risk", "/risk?book=" + url.QueryEscape(b.ID)}}
	i.Text = count(n, "past day") + " would have liquidated " + whose + "."
	i.Detail = fmt.Sprintf("Of the days since %s. %s more collateral would have outlasted them all.", stress.Day(b.Past.From), usd(math.Ceil(max(b.Past.Need, 0.01))))
	if named {
		i.Detail += " Account: " + b.Label + "."
	}
	return i, true
}
