package reasons

import (
	"context"
	"errors"
	"log/slog"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/vincenttanjaya/Foretrade/api/internal/app"
	"github.com/vincenttanjaya/Foretrade/api/internal/bell"
)

const (
	tick  = 15 * time.Minute
	batch = 200 // reasons checked in one pass; the next takes the rest
)

// The bell's kinds. Their topics and urgency are in package bell.
const (
	KindBroken = "reason_broken"
	KindDue    = "reason_due"
)

// Run checks every open reason once a day, and once more after the ideas' job
// has read its company again, until ctx ends.
//
// ponytail: two processes would do the work twice, though the bell would still
// ring once. The app runs as one.
func (s *Service) Run(ctx context.Context) {
	s.Recover(ctx, s.now())
	t := time.NewTicker(tick)
	defer t.Stop()
	for {
		if n, err := s.pass(ctx); ctx.Err() != nil {
			return
		} else if err != nil {
			slog.Warn("reasons: check ended early", "err", err, "checked", n)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// pass checks what is due and says how many it could check in full. A reason
// whose market cannot be read is left for the next pass.
func (s *Service) pass(ctx context.Context) (int, error) {
	rows, _ := s.d.DB.Query(ctx, "select "+columns+` from reasons r where closed_at is null
		and (checked_at is null or checked_at < $1 or checked_at < (select measured_at from value_companies c where c.symbol = r.symbol))
		order by checked_at nulls first, id limit $2`, s.now().Truncate(24*time.Hour), batch)
	list, err := pgx.CollectRows(rows, scan)
	if err != nil {
		return 0, err
	}
	done := 0
	subjects := map[string]subject{}
	for _, x := range list {
		ok, err := s.check(ctx, x, subjects)
		if ctx.Err() != nil {
			return done, ctx.Err()
		}
		if err != nil {
			slog.Warn("reasons: one was not checked", "id", x.ID, "symbol", x.Symbol, "err", err)
			continue
		}
		if ok {
			done++
		}
	}
	return done, nil
}

// check holds one reason against now, keeps what broke for good, and tells the
// bell in the same transaction, so neither happens without the other.
func (s *Service) check(ctx context.Context, x row, subjects map[string]subject) (complete bool, err error) {
	sub, ok := subjects[x.Symbol]
	if !ok {
		if sub, err = s.look(ctx, x.Symbol); err != nil && !errors.Is(err, app.ErrNotFound) {
			return false, err
		}
		sub.gone = err != nil
		subjects[x.Symbol] = sub
	}
	now := s.now()
	price, _ := sub.basis.Figure("price")
	complete = sub.company || sub.gone || price.Value != nil
	r := judge(x.Kept, day(x.SavedAt), x.Side, x.Conditions, sub.present, now)
	var news []string
	var ids []string
	for i, c := range r.Conditions {
		if c.State == Broken && c.BrokenOn == "" {
			x.Conditions[i].BrokenOn, x.Conditions[i].BrokenAs = day(now), c.Text
			news, ids = append(news, c.Label+". "+c.Text), append(ids, c.ID)
		}
	}
	due := day(x.ReviewOn) <= day(now) && (x.ReviewTold == nil || !x.ReviewTold.Equal(x.ReviewOn))
	checked, broke := x.CheckedAt, x.BrokenAt
	if complete {
		checked = &now
	}
	if len(news) > 0 {
		broke = &now
	}
	told := x.ReviewTold
	if due {
		told = &x.ReviewOn
	}
	err = pgx.BeginFunc(ctx, s.d.DB, func(tx pgx.Tx) error {
		// Closed or looked at since it was read: the next pass sees it as it is.
		tag, err := tx.Exec(ctx, `update reasons set conditions = $2, checked_at = $3, broken_at = $4, review_told = $5
			where id = $1 and closed_at is null and review_on = $6 and checked_at is not distinct from $7`,
			x.ID, x.Conditions, checked, broke, told, x.ReviewOn, x.CheckedAt)
		if err != nil || tag.RowsAffected() == 0 {
			return err
		}
		link := "/ideas/reasons/" + x.ID
		if len(news) > 0 {
			if _, err := bell.Post(ctx, tx, bell.Item{UserID: x.UserID, Kind: KindBroken, Key: x.ID + ":" + strings.Join(ids, ","), Symbol: x.Symbol, Link: link,
				Title: x.Symbol + ": what you said would prove you wrong happened", Body: strings.Join(news, " ")}); err != nil {
				return err
			}
		}
		if due {
			_, err = bell.Post(ctx, tx, bell.Item{UserID: x.UserID, Kind: KindDue, Key: x.ID + ":" + day(x.ReviewOn), Symbol: x.Symbol, Link: link,
				Title: "Time to look at your reason for " + x.Symbol, Body: "You wrote: “" + clip(x.Words, 200) + "”"})
		}
		return err
	})
	return complete, err
}
