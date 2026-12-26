package calendar

import (
	"context"
	"time"

	"github.com/vincenttanjaya/Foretrade/api/internal/market"
)

// Reports is the next results of each of symbols that Foretrade knows, by its
// symbol, with userID's own dates in place; and whether the calendar reminds
// this user of them itself, a day and an hour before (remind.go).
func (s *Service) Reports(ctx context.Context, userID string, symbols []string) (reports map[string]Report, reminds bool, err error) {
	k, err := s.known(ctx)
	if err != nil {
		return nil, false, err
	}
	own, err := s.own(ctx, userID)
	if err != nil {
		return nil, false, err
	}
	if err := s.d.DB.QueryRow(ctx, "select exists (select from calendar_reminders where user_id = $1)", userID).Scan(&reminds); err != nil {
		return nil, false, err
	}
	reports, now := map[string]Report{}, s.now()
	for _, sym := range symbols {
		info, ok := market.Lookup(sym)
		if !ok {
			continue
		}
		var o *dated
		if d, ok := own[info.Symbol]; ok {
			o = &d
		}
		reports[info.Symbol] = k.next(info, o, now)
	}
	return reports, reminds, nil
}

// Start is the earliest moment e can happen: what a reminder counts back from.
func (e Event) Start() time.Time { return e.start() }
