package plan

import (
	"context"
	"slices"
	"time"
)

// Change is what saving one rule would do, nil Rules being off.
type Change struct {
	Now  *Rule // in force
	Wish *Rule // what the user asked for last: a change that waits, else Now
	Next *Rule // as asked for
	Same bool  // it is that already, or will be from tomorrow
	// From is the start of the user's next day when the change has to wait for
	// it; nil when it counts at once.
	From *time.Time
}

// Preview says what turning the rule key into next (nil = off) would do, by
// the rules of Save, and stores nothing. A next that Save would refuse is a
// BadRequest.
func (s *Service) Preview(ctx context.Context, userID string, key Key, next *Rule) (Change, error) {
	if !slices.Contains(Keys, key) {
		return Change{}, bad("Unknown rule.")
	}
	if next != nil {
		r := *next
		r.Key = key
		out, err := clean([]Rule{r})
		if err != nil {
			return Change{}, err
		}
		next = &out[0]
	}
	now := s.now()
	set, err := settings(ctx, s.db, userID, now)
	if err != nil {
		return Change{}, err
	}
	c := Change{Now: find(set.Rules, key), Next: next}
	wish := c.Now
	if i := slices.IndexFunc(set.Pending, func(p Pending) bool { return p.Key == key }); i >= 0 {
		wish = set.Pending[i].Rule
	}
	c.Wish, c.Same = wish, same(wish, next)
	if !same(c.Now, next) && waits(c.Now, next) {
		c.From = new(nextDay(now, location(set.TimeZone)))
	}
	return c, nil
}
