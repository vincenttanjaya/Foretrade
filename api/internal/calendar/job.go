package calendar

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/vincenttanjaya/Foretrade/api/internal/market"
	"github.com/vincenttanjaya/Foretrade/api/internal/value"
	"github.com/vincenttanjaya/Foretrade/api/internal/yahoo"
)

const (
	defaultPace = 2500 * time.Millisecond // between companies, as internal/value: the app allows itself two Yahoo requests a second in all
	perCompany  = 90 * time.Second
	jobTick     = 15 * time.Minute
	readEvery   = 3 * 24 * time.Hour
	readSoon    = 20 * time.Hour // when a report is near, or could be
	soon        = 14             // days
	failRetry   = 3 * time.Hour
	firstRetry  = 30 * time.Minute // never read at all: a server that starts before its network must not call them unknown for hours
	maxStrikes  = 10               // companies in a row that failed end a pass
	indexTicker = "^GSPC"
)

// interestSQL is every symbol with something of a user's riding on it; with
// a user's id, theirs. Held is what they have open, on paper or for real.
const (
	heldSQL = `select user_id, symbol from positions where qty <> 0
		union select user_id, symbol from live_manual where closed_at is null
		union select a.user_id, p->>'symbol' from live_accounts a, jsonb_array_elements(case jsonb_typeof(a.state->'positions') when 'array' then a.state->'positions' else '[]' end) p`
	watchedSQL = `select user_id, symbol from alerts where status = 'active'
		union select user_id, spec->>'symbol' from autopilots where status = 'running'
		union select user_id, spec->>'symbol' from strategy_watches
		union select user_id, symbol from value_saves
		union select l.user_id, i.symbol from watchlists l join watchlist_items i on i.list_id = l.id`
)

// Run keeps the report dates and past moves fresh until ctx ends.
//
// ponytail: two processes would read the same companies twice; the app runs
// as one. Claim each symbol first if that changes.
func (s *Service) Run(ctx context.Context) {
	if !s.d.EarningsDates {
		slog.Info("calendar: earnings dates are off (EARNINGS_DATES)")
		return
	}
	t := time.NewTicker(jobTick)
	defer t.Stop()
	for {
		n, err := s.refresh(ctx)
		switch {
		case ctx.Err() != nil:
			return
		case err != nil:
			slog.Warn("calendar: pass ended early", "err", err, "companies", n)
		case n > 0:
			slog.Info("calendar: earnings dates read", "companies", n)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// followed are the companies the job reads: every one with a perpetual or a
// place in the named universe, and listed ones somebody holds or watches.
func (s *Service) followed(ctx context.Context) ([]market.AssetInfo, error) {
	rows, err := s.d.DB.Query(ctx, "select distinct symbol from ("+heldSQL+" union "+watchedSQL+") x where symbol is not null")
	if err != nil {
		return nil, err
	}
	wanted, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return nil, err
	}
	var first, rest []market.AssetInfo
	for _, a := range value.Companies() {
		switch {
		case slices.Contains(wanted, a.Symbol):
			first = append(first, a)
		case !a.IsListed():
			rest = append(rest, a)
		}
	}
	return append(first, rest...), nil
}

// refresh reads what is due and reports how many companies it read.
func (s *Service) refresh(ctx context.Context) (int, error) {
	if err := s.readIndex(ctx); err != nil {
		if ctx.Err() != nil || !errors.Is(err, yahoo.ErrUnavailable) {
			return 0, err
		}
		slog.Warn("calendar: S&P 500 closes", "err", err)
	}
	all, err := s.followed(ctx)
	if err != nil {
		return 0, err
	}
	rows, err := s.d.DB.Query(ctx, "select symbol, tried_at, read_at, problem from earnings_reads")
	if err != nil {
		return 0, err
	}
	type attempt struct {
		tried   time.Time
		read    *time.Time
		problem string
	}
	last := map[string]attempt{}
	var sym string
	var a attempt
	if _, err := pgx.ForEachRow(rows, []any{&sym, &a.tried, &a.read, &a.problem}, func() error { last[sym] = a; return nil }); err != nil {
		return 0, err
	}
	k, err := s.known(ctx)
	if err != nil {
		return 0, err
	}
	done, strikes := 0, 0
	for _, info := range all {
		now := s.now()
		if was, ok := last[info.Symbol]; ok {
			every := readEvery
			if was.problem != "" {
				if every = failRetry; was.read == nil {
					every = firstRetry
				}
			} else if r := k.next(info, nil, now); r.Event != nil && r.Event.start().Before(now.AddDate(0, 0, soon)) {
				every = readSoon
			}
			if now.Sub(was.tried) < every {
				continue
			}
		}
		if done > 0 {
			t := time.NewTimer(s.pace)
			select {
			case <-ctx.Done():
				t.Stop()
				return done, ctx.Err()
			case <-t.C:
			}
		}
		failed, err := s.read(ctx, info)
		if ctx.Err() != nil {
			return done, ctx.Err()
		}
		if err != nil {
			return done, err
		}
		done++
		s.forget()
		if strikes++; !failed {
			strikes = 0
		}
		if strikes == maxStrikes {
			return done, errors.New("Yahoo Finance and the SEC failed for ten companies in a row")
		}
	}
	return done, nil
}

// read asks every source for one company's dates and stores what came back.
// failed says no source answered; an error is the database's.
func (s *Service) read(ctx context.Context, info market.AssetInfo) (failed bool, err error) {
	now, stored := s.now(), ctx
	ctx, cancel := context.WithTimeout(ctx, perCompany) // the requests only
	defer cancel()
	p := venueOf(info)
	today := now.In(p.loc).Format(time.DateOnly)
	got := map[string][]dated{} // by source that answered
	var problem string

	var closes []closing
	if src, ok := s.d.YahooSource().(yahoo.EarningsSource); !ok {
		problem = "Yahoo Finance is not configured."
	} else if ch, err := src.Earnings(yahoo.NoCache(ctx), info.Listing.Yahoo); err != nil && !yahoo.IsNotFound(err) {
		problem = "Yahoo Finance could not be read."
		slog.Warn("calendar: earnings dates", "symbol", info.Symbol, "err", err)
	} else {
		got[fromYahoo] = fromReports(ch.Reports, p)
		closes = closings(ch.Chart, now)
	}
	if v := value.Of(s.d); v.SEC() && info.Listing.Region == "us" {
		switch filed, loose, err := v.Results(ctx, info.Listing.Yahoo); {
		case err == nil:
			got[fromSEC] = fromFilings(filed, loose)
		case !errors.Is(err, value.ErrNoResults):
			problem = "The SEC could not be read."
			slog.Warn("calendar: SEC filings", "symbol", info.Symbol, "err", err)
		}
	}
	if err := stored.Err(); err != nil {
		return true, err
	}
	return len(got) == 0, s.store(stored, info, got, closes, problem, today, now)
}

func (s *Service) store(ctx context.Context, info market.AssetInfo, got map[string][]dated, closes []closing, problem, today string, now time.Time) error {
	return pgx.BeginFunc(ctx, s.d.DB, func(tx pgx.Tx) error {
		var read *time.Time
		if len(got) > 0 {
			read = &now
		}
		if _, err := tx.Exec(ctx, `insert into earnings_reads (symbol, tried_at, read_at, problem) values ($1, $2, $3, $4)
			on conflict (symbol) do update set tried_at = excluded.tried_at, read_at = coalesce(excluded.read_at, earnings_reads.read_at), problem = excluded.problem`,
			info.Symbol, now, read, problem); err != nil {
			return err
		}
		for source, days := range got {
			// An answer without dates says nothing about the past, but a date it no longer lists is off.
			from := today
			if len(days) > 0 {
				from = min(days[0].Day, today)
			}
			if _, err := tx.Exec(ctx, "delete from earnings_dates where symbol = $1 and source = $2 and day >= $3", info.Symbol, source, from); err != nil {
				return err
			}
			for _, d := range days {
				if _, err := tx.Exec(ctx, `insert into earnings_dates (symbol, source, day, session) values ($1, $2, $3, $4)
					on conflict (symbol, source, day) do update set session = excluded.session`, info.Symbol, source, d.Day, d.Session); err != nil {
					return err
				}
			}
		}
		if len(closes) == 0 {
			return nil
		}
		rows, err := tx.Query(ctx, "select to_char(day, 'YYYY-MM-DD'), session, source from earnings_dates where symbol = $1 order by day", info.Symbol)
		if err != nil {
			return err
		}
		all, err := pgx.CollectRows(rows, pgx.RowToStructByPos[dated])
		if err != nil {
			return err
		}
		bySource := map[string][]dated{}
		for _, d := range all {
			bySource[d.Source] = append(bySource[d.Source], d)
		}
		m := earningsMoves(info.Symbol, closes, merge(bySource[fromSEC], bySource[fromYahoo]), today)
		if m == nil {
			_, err = tx.Exec(ctx, "delete from calendar_moves where key = $1", info.Symbol)
			return err
		}
		return saveMoves(ctx, tx, info.Symbol, m)
	})
}

func saveMoves(ctx context.Context, tx pgx.Tx, key string, m *Moves) error {
	raw, err := json.Marshal(m)
	if err == nil {
		_, err = tx.Exec(ctx, `insert into calendar_moves (key, moves) values ($1, $2)
			on conflict (key) do update set moves = excluded.moves, computed_at = now()`, key, raw)
	}
	return err
}

// readIndex works out the S&P 500's past moves on macro days, once a day.
func (s *Service) readIndex(ctx context.Context) error {
	now := s.now()
	var at *time.Time
	if err := s.d.DB.QueryRow(ctx, "select max(computed_at) from calendar_moves where key like 'macro:%'").Scan(&at); err != nil {
		return err
	}
	if at != nil && now.Sub(*at) < readSoon {
		return nil
	}
	ch, err := s.d.YahooSource().Chart(ctx, indexTicker, "2y", "1d")
	if err != nil {
		return err
	}
	moves := macroMoves(closings(ch, now), now)
	if len(moves) == 0 {
		return nil
	}
	defer s.forget()
	return pgx.BeginFunc(ctx, s.d.DB, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, "delete from calendar_moves where key like 'macro:%'"); err != nil {
			return err
		}
		for key, m := range moves {
			if err := saveMoves(ctx, tx, key, m); err != nil {
				return err
			}
		}
		return nil
	})
}

// closings are a daily chart's closes by the exchange's date, without the bar of a session still open.
func closings(ch yahoo.Chart, now time.Time) []closing {
	loc := ch.Meta.Location()
	bars := ch.Bars
	if n, m := len(bars), ch.Meta; n > 0 && m.RegularStart != nil && m.RegularEnd != nil && now.Before(*m.RegularEnd) && !bars[n-1].T.Before(*m.RegularStart) {
		bars = bars[:n-1]
	}
	out := make([]closing, 0, len(bars))
	for _, b := range bars {
		if day := b.T.In(loc).Format(time.DateOnly); len(out) == 0 || out[len(out)-1].Day < day {
			out = append(out, closing{day, b.C})
		} else {
			out[len(out)-1].C = b.C // the same session twice: the later
		}
	}
	return out
}

// fromReports turns Yahoo's times into days and sides of the trading day. A
// time at midnight or inside trading hours says only the date.
func fromReports(rs []yahoo.Report, p place) []dated {
	out := make([]dated, 0, len(rs))
	for _, r := range rs {
		local := r.At.In(p.loc)
		d := dated{Day: local.Format(time.DateOnly), Source: fromYahoo}
		if open, end, ok := market.VenueHours(p.code); ok {
			switch at := time.Duration(local.Hour())*time.Hour + time.Duration(local.Minute())*time.Minute; {
			case at >= 4*time.Hour && at < open: // earlier is a stand-in for "no time"
				d.Session = Before
			case at >= end:
				d.Session = After
			}
		}
		if n := len(out); n > 0 && daysBetween(out[n-1].Day, d.Day) < 10 { // one report under two dates: the later was the correction
			out[n-1] = d
			continue
		}
		out = append(out, d)
	}
	return out
}

// fromFilings are the reports a US company filed. A filing whose accounts are
// not in yet (loose) counts when it comes within two weeks of a year after an
// earlier report; an early sales figure doesn't.
func fromFilings(filed, loose []time.Time) []dated {
	out := make([]dated, 0, len(filed)+1)
	for _, at := range filed {
		out = append(out, filing(at))
	}
	for _, at := range loose {
		d := filing(at)
		if slices.ContainsFunc(out, func(o dated) bool { return abs(daysBetween(o.Day, d.Day)-year) <= 14 }) {
			out = append(out, d)
		}
	}
	return out
}

// filing reads the clock no closer than value.Results allows: whichever of New
// York or UTC it is, an hour from 6 to 14 was before the open and one from 16 on after the close.
func filing(at time.Time) dated {
	d := dated{Day: at.Format(time.DateOnly), Source: fromSEC}
	switch h := at.Hour(); {
	case h < 3: // after 7 pm in New York, in UTC: the day before
		d.Day, d.Session = addDays(d.Day, -1), After
	case h < 15:
		d.Session = Before
	case h >= 16:
		d.Session = After
	}
	return d
}
