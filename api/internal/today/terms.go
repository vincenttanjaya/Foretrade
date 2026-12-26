package today

import (
	"context"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/vincenttanjaya/Foretrade/api/internal/market"
	"github.com/vincenttanjaya/Foretrade/api/internal/paper"
	exchanges "github.com/vincenttanjaya/Foretrade/api/internal/venues"
)

// terms says when the margin terms behind the liquidation prices above are
// old, to someone who has a position they are computed for. A real position
// PopDEX itself gives a liquidation price for needs none of them.
func (s *Service) terms(ctx context.Context, userID string, now time.Time) (Found, error) {
	t := exchanges.PopdexTerms(now)
	if !t.Old {
		return Found{}, nil
	}
	rows, err := s.d.DB.Query(ctx, `select p.symbol from positions p join accounts a using (user_id) where p.user_id = $1 and a.mode = $2
		union select symbol from live_manual where user_id = $1 and closed_at is null`, userID, paper.ModePerp)
	if err != nil {
		return Found{}, err
	}
	held, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil || !slices.ContainsFunc(held, func(symbol string) bool {
		info, _ := market.Lookup(symbol)
		return info.Venue != market.BinanceFuturesVenue
	}) {
		return Found{}, err
	}
	return Found{Items: []Item{{Key: "terms:" + t.Venue, Kind: "stale", Level: Careful, Rank: 100,
		Text:   "PopDEX's margin terms here are of " + shortDay(t.AsOf) + ".",
		Detail: "It could not be read since. If it changed them, the liquidation prices here are off: check yours on PopDEX.",
		Action: &Action{"See the terms' dates", "/calendar#exchanges"}}}}, nil
}

func shortDay(date string) string {
	d, err := time.Parse(time.DateOnly, date)
	if err != nil {
		return date
	}
	return d.Format("Jan 2, 2006")
}
