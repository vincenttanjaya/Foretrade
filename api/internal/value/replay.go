package value

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/vincenttanjaya/Foretrade/api/internal/market"
	"github.com/vincenttanjaya/Foretrade/api/internal/yahoo"
)

// The rules on past dates. The same measuring and judging code runs as if on
// the last day of each month, seeing only closes up to that day and accounts
// public by then; what the stocks did next is read separately. The job makes
// it once a quarter, one price history a company, and stores the result.
//
// What it cannot undo is in biases: above all, only companies that still exist
// are tested.

const (
	replayYears = 5
	replayEvery = 90 * day
	replayStale = 14 * day // an unfinished run older than this starts over
	replayRange = "10y"    // five years of dates, each looking five years back
)

// replayDates are the last days of the months of the past replayYears whose
// first horizon is over, oldest first. Set by the calendar, not by the day the
// test happens to run.
func replayDates(now time.Time) []time.Time {
	var out []time.Time
	for i := 12 * replayYears; i > 0; i-- {
		on := time.Date(now.Year(), now.Month()-time.Month(i)+1, 0, 0, 0, 0, 0, time.UTC)
		if !on.AddDate(0, 0, horizons[0].Days).After(now) {
			out = append(out, on)
		}
	}
	return out
}

// timeline is everything held about one company now, from which a past day is
// cut out.
type timeline struct {
	info       market.AssetInfo
	yahoo, sec accounts
	splits     []yahoo.Split
	daily      yahoo.Chart // ten years
	index      []yahoo.Bar // the S&P 500, which the pressure check uses
	fx         []yahoo.Point
}

// asOf is what measure would have been given on the evening of a past day.
// Nothing later gets through: no close after it, no figure filed after it, no
// later exchange rate. Splits are the exception, on purpose: past closes come
// divided by them already, so the per-share figures have to be too. The SEC's
// notices are left out, since only the newest of each is held.
func (h timeline) asOf(on time.Time) inputs {
	end := on.AddDate(0, 0, 1)
	in := inputs{info: h.info, splits: h.splits, daily: h.daily, now: slotOn(on)}
	loc := h.daily.Meta.Location()
	in.daily.Bars = cut(h.daily.Bars, func(b yahoo.Bar) time.Time { return parse(b.T.In(loc).Format(time.DateOnly)) }, on.AddDate(-historyYears, 0, 0), end)
	newYork := yahoo.Meta{Timezone: "America/New_York"}.Location()
	in.index = cut(h.index, func(b yahoo.Bar) time.Time { return parse(b.T.In(newYork).Format(time.DateOnly)) }, on.AddDate(-historyYears, 0, 0), end)
	in.fx = cut(h.fx, func(p yahoo.Point) time.Time { return p.T }, time.Time{}, end)
	public := func(a accounts) accounts {
		var facts []Fact
		for _, f := range a.Facts {
			if f.Filed.Before(end) {
				facts = append(facts, f)
			}
		}
		a.Facts = facts
		return a
	}
	in.acc = prefer(public(h.sec), public(h.yahoo), in.now)
	return in
}

// cut is the part of a dated list from a day up to, and without, another.
func cut[T any](all []T, at func(T) time.Time, from, to time.Time) []T {
	lo := slices.IndexFunc(all, func(x T) bool { return !at(x).Before(from) })
	if lo < 0 {
		return nil
	}
	hi := len(all)
	for hi > lo && !at(all[hi-1]).Before(to) {
		hi--
	}
	return all[lo:hi:hi]
}

// slim is a record without the parts only a page draws.
func slim(r record) record {
	r.Prices, r.Dips, r.WorstDay = nil, nil, nil
	newest := slices.IndexFunc(r.Quarters, func(q quarter) bool { return q.EPS != nil })
	for i, q := range r.Quarters {
		if q.EPS != nil && q.To > r.Quarters[newest].To {
			newest = i
		}
	}
	if newest >= 0 {
		r.Quarters = []quarter{r.Quarters[newest]} // the trap check asks how old the newest accounts are
	} else {
		r.Quarters = nil
	}
	for _, h := range []**ratioHistory{&r.PEHistory, &r.EVHistory} {
		if *h != nil {
			c := **h
			c.Points = nil
			*h = &c
		}
	}
	return r
}

// pastRow is one company on one past day: what the rules saw, and what it did
// next over each horizon, nil where that is not over yet.
type pastRow struct {
	On    time.Time
	Rec   record
	Moves []*move
}

// rows are the company's past days. One with neither accounts nor a sector is
// left out: it could be neither judged nor compared with.
func (h timeline) rows(dates []time.Time, today time.Time) []pastRow {
	all := closesOf(h.daily)
	var out []pastRow
	for _, on := range dates {
		rec, ok := measure(h.asOf(on))
		if !ok || rec.EPS == nil && companies[rec.Symbol].Sector == "" {
			continue
		}
		row := pastRow{On: on, Rec: slim(rec), Moves: make([]*move, len(horizons))}
		for i, hz := range horizons {
			row.Moves[i] = all.past(on, hz.Days, today)
		}
		out = append(out, row)
	}
	return out
}

// past is what a listing did after a day, nil when that is not over yet.
func (c closes) past(on time.Time, days int, today time.Time) *move {
	if today.Before(on.AddDate(0, 0, days)) {
		return nil
	}
	if m, ok := c.after(on, days, !today.Before(on.AddDate(0, 0, days+settleWait))); ok {
		return &m
	}
	return nil
}

// pastTest runs the rules over the days in order and collects the results.
type pastTest struct {
	index  map[string]closes // home indexes by ticker
	today  time.Time
	last   map[string]time.Time // each stock's newest pick
	by     map[int][]outcome
	tested map[string]bool
	r      pastResult
}

// pastResult is what a finished run stores.
type pastResult struct {
	From      string `json:"from"`
	To        string `json:"to"`
	Dates     int    `json:"dates"`     // month ends on which any company could be judged
	Companies int    `json:"companies"` // judged at least once
	Judged    int    `json:"judged"`    // companies judged, summed over the dates
	Thin      int    `json:"thin"`      // of those, without two years of the company's own P/E
	Dated     int    `json:"dated"`     // of those, with filing dates stated by the source
	Picks     int    `json:"picks"`
	Unread    int    `json:"unread"` // companies whose prices could not be read this time
	Lines     []Line `json:"lines"`
}

func newPastTest(index map[string]closes, today time.Time) *pastTest {
	return &pastTest{index: index, today: today, last: map[string]time.Time{}, by: map[int][]outcome{}, tested: map[string]bool{}}
}

// day judges every company on one past day, against that day's peers.
func (t *pastTest) day(on time.Time, rows []pastRow) {
	all := make([]record, len(rows))
	for i, r := range rows {
		all[i] = r.Rec
	}
	type member struct {
		pastRow
		snap Snapshot
	}
	regions := map[string][]member{}
	n := 0
	for _, r := range rows {
		a, ok := market.Lookup(r.Rec.Symbol)
		if !ok || a.Listing == nil {
			continue
		}
		snap := assess(r.Rec, a, peersOf(all, a.Symbol), time.Time{}, slotOn(on))
		if !judged(snap) {
			continue
		}
		n++
		t.tested[a.Symbol] = true
		if r.Rec.PEHistory == nil {
			t.r.Thin++
		}
		if r.Rec.Source == srcSEC {
			t.r.Dated++
		}
		regions[a.Listing.Region] = append(regions[a.Listing.Region], member{r, snap})
	}
	if n == 0 {
		return
	}
	t.r.Judged += n
	t.r.Dates++
	if t.r.From == "" {
		t.r.From = dstr(on)
	}
	t.r.To = dstr(on)
	for _, region := range []string{"us", "asia"} {
		lists := make([]field, len(horizons))
		for i := range horizons {
			var moves []move
			for _, m := range regions[region] {
				if m.Moves[i] != nil {
					moves = append(moves, *m.Moves[i])
				}
			}
			lists[i] = fieldOf(moves)
		}
		for _, m := range regions[region] {
			if last, ok := t.last[m.snap.Symbol]; !picked(m.snap) || ok && on.Sub(last) < pickAgain*day {
				continue
			}
			t.last[m.snap.Symbol] = on
			t.r.Picks++
			a, _ := market.Lookup(m.snap.Symbol)
			for i, h := range horizons {
				if m.Moves[i] == nil {
					continue
				}
				o := outcome{On: on, Move: *m.Moves[i], List: &lists[i]}
				if x := t.index[homeIndex(a)].past(on, h.Days, t.today); x != nil && !x.Gone {
					o.Index = &x.Price
				}
				t.by[h.Days] = append(t.by[h.Days], o)
			}
		}
	}
}

func (t *pastTest) result() pastResult {
	t.r.Companies = len(t.tested)
	for _, h := range horizons {
		t.r.Lines = append(t.r.Lines, lineOf(t.by[h.Days], h))
	}
	return t.r
}

// rules is the version of the rules and of the accounts they read: with the
// SEC's the past looks different, so the test runs again.
func (s *Service) rules() string {
	if s.sec != nil {
		return rulesVersion + " with SEC accounts"
	}
	return rulesVersion
}

// replay carries on the run in progress, or starts one when the last is a
// quarter old or was made by other rules. It asks Yahoo for one price history
// a company, at the job's own pace and through the client's shared gate, and
// for no accounts: those the job holds are used.
func (s *Service) replay(ctx context.Context) error {
	now := s.now()
	today := parse(dstr(now))
	var id int64
	var dates []time.Time
	var done []string
	err := s.d.DB.QueryRow(ctx, `select id, dates, done from value_replays where finished_at is null and rules = $1 and started_at > $2 order by id desc limit 1`,
		s.rules(), now.Add(-replayStale)).Scan(&id, &dates, &done)
	if errors.Is(err, pgx.ErrNoRows) {
		var fresh bool
		if err := s.d.DB.QueryRow(ctx, "select exists (select 1 from value_replays where rules = $1 and finished_at > $2)", s.rules(), now.Add(-replayEvery)).Scan(&fresh); err != nil || fresh {
			return err
		}
		if _, err := s.d.DB.Exec(ctx, "delete from value_replays where finished_at is null"); err != nil {
			return err
		}
		dates = replayDates(now)
		err = s.d.DB.QueryRow(ctx, "insert into value_replays (rules, dates, started_at) values ($1, $2, $3) returning id", s.rules(), dates, now).Scan(&id)
	}
	if err != nil {
		return err
	}
	rows, err := s.d.DB.Query(ctx, "select symbol from value_companies where status = $1", statusReady)
	if err != nil {
		return err
	}
	ready, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return err
	}
	y, fresh := s.d.YahooSource(), yahoo.NoCache(ctx)
	r := &run{fx: map[string][]yahoo.Point{}, fxRange: replayRange}
	index := map[string]closes{}
	unread, strikes, started := 0, 0, false
	for _, a := range covered() {
		if !slices.Contains(ready, a.Symbol) || slices.Contains(done, a.Symbol) {
			continue
		}
		if !started {
			started = true
			ch, err := y.Chart(fresh, indexSymbol, replayRange, "1d")
			if err != nil {
				return fmt.Errorf("the past test needs the S&P 500: %w", err)
			}
			r.index = closed(ch, now).Bars
		} else if err := pause(ctx, s.o.Pace); err != nil {
			return err
		}
		cctx, cancel := context.WithTimeout(ctx, perCompany)
		ch, err := y.Chart(yahoo.NoCache(cctx), a.Listing.Yahoo, replayRange, "1d")
		if err == nil {
			err = s.replayOne(cctx, r, id, a, closed(ch, now), dates, today)
		}
		cancel()
		switch {
		case ctx.Err() != nil:
			return ctx.Err()
		case err != nil:
			slog.Warn("value: past test", "symbol", a.Symbol, "err", err)
			unread++
			if strikes++; strikes >= maxStrikes {
				return errors.New("the past test failed on ten companies in a row")
			}
		default:
			strikes = 0
		}
	}
	for _, a := range covered() { // the home indexes, for what came next
		ticker := homeIndex(a)
		if _, ok := index[ticker]; ok || ticker == "" {
			continue
		}
		ch, err := y.Chart(fresh, ticker, replayRange, "1d")
		if err != nil {
			return fmt.Errorf("the past test needs its indexes: %w", err)
		}
		index[ticker] = closesOf(closed(ch, now))
	}
	t := newPastTest(index, today)
	for _, on := range dates {
		day, err := s.replayDay(ctx, id, on)
		if err != nil {
			return err
		}
		t.day(on, day)
	}
	t.r.Unread = unread
	return pgx.BeginFunc(ctx, s.d.DB, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, "update value_replays set result = $2, finished_at = $3 where id = $1", id, t.result(), now); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, "delete from value_replay_rows where replay_id = $1", id)
		return err
	})
}

func pause(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

// replayOne measures one company on every date and stores it, with a mark that
// it is done, so that a restart carries on after it.
func (s *Service) replayOne(ctx context.Context, r *run, id int64, a market.AssetInfo, ch yahoo.Chart, dates []time.Time, today time.Time) error {
	c, err := loadRow(ctx, s.d, a.Symbol)
	if err != nil {
		return err
	}
	h := timeline{info: a, splits: c.Splits, daily: ch, index: r.index, yahoo: accounts{Source: srcYahoo, Currency: c.Currency}, sec: accounts{Source: srcSEC, Currency: c.SECCurrency}}
	if h.yahoo.Facts, err = loadFacts(ctx, s.d, a.Symbol, srcYahoo); err != nil {
		return err
	}
	if s.sec != nil {
		if h.sec.Facts, err = loadFacts(ctx, s.d, a.Symbol, srcSEC); err != nil {
			return err
		}
	}
	if c.Currency != "" && c.Currency != ch.Meta.Currency {
		h.fx = r.cross(ctx, s.d.YahooSource(), c.Currency, ch.Meta.Currency)
	}
	rows := h.rows(dates, today)
	return pgx.BeginFunc(ctx, s.d.DB, func(tx pgx.Tx) error {
		if _, err := tx.CopyFrom(ctx, pgx.Identifier{"value_replay_rows"}, []string{"replay_id", "on_date", "symbol", "measured", "moves"},
			pgx.CopyFromSlice(len(rows), func(i int) ([]any, error) {
				return []any{id, rows[i].On, a.Symbol, rows[i].Rec, rows[i].Moves}, nil
			})); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, "update value_replays set done = done || $2::text where id = $1", id, a.Symbol)
		return err
	})
}

func (s *Service) replayDay(ctx context.Context, id int64, on time.Time) ([]pastRow, error) {
	rows, err := s.d.DB.Query(ctx, "select measured, moves from value_replay_rows where replay_id = $1 and on_date = $2 order by symbol", id, on)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (p pastRow, err error) {
		p.On = on
		return p, r.Scan(&p.Rec, &p.Moves)
	})
}

// States of the past test.
const (
	pastOff     = "off"     // the job is switched off and there is no result
	pastWaiting = "waiting" // it runs after the companies have been read
	pastRunning = "running"
	pastDone    = "done"
)

// Past is the test on past dates.
type Past struct {
	State      string     `json:"state"`
	Read       int        `json:"read"` // companies done, while it runs
	Of         int        `json:"of"`
	FinishedAt *time.Time `json:"finishedAt"`
	pastResult
	Status string `json:"status"` // the headline's
	Text   string `json:"text"`
	Biases []Bias `json:"biases"`
}

// Bias is one way the test differs from having been there.
type Bias struct {
	Text  string `json:"text"`
	Leans string `json:"leans"` // flatters, harms or either: what it does to the result
}

func (s *Service) past(ctx context.Context) (Past, error) {
	p := Past{State: pastWaiting, pastResult: pastResult{Lines: []Line{}}, Biases: []Bias{}}
	if s.o.Companies <= 0 {
		p.State = pastOff
	}
	var result []byte
	err := s.d.DB.QueryRow(ctx, "select finished_at, result from value_replays where finished_at is not null order by finished_at desc limit 1").Scan(&p.FinishedAt, &result)
	if err == nil {
		p.State = pastDone
		if err := json.Unmarshal(result, &p.pastResult); err != nil {
			return p, err
		}
		p.Status, p.Text = headline(p.Lines)
		switch p.Status {
		case better:
			p.Text += " The test flatters the rules, so this is not proof."
		case worse:
			p.Text += " That is in a test that flatters them."
		}
		p.Biases = biases(p.pastResult)
		return p, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return p, err
	}
	p.Status, p.Text = tooFew, said(tooFew, 0, 0, horizon{Months: mainMonths}, "")
	err = s.d.DB.QueryRow(ctx, `select cardinality(done), (select count(*) from value_companies where status = $1) from value_replays
		where finished_at is null order by id desc limit 1`, statusReady).Scan(&p.Read, &p.Of)
	if errors.Is(err, pgx.ErrNoRows) {
		return p, nil
	}
	if p.State == pastWaiting {
		p.State = pastRunning
	}
	return p, err
}

// biases are what the test cannot undo, the worst first.
func biases(r pastResult) []Bias {
	out := []Bias{
		{"Only companies that still exist today are tested. Those that went bankrupt or were taken off the market are missing, and a cheap stock in trouble is exactly the kind that does. How many are missing is unknown.", "flatters"},
		{"The list of companies is today's. Many are on it because they grew large or popular since. That lifts the picks and the rest of the list alike, so it distorts the comparison with an index most.", "flatters"},
		{"The rules were written in December 2026 by someone who knew how these years went.", "flatters"},
		{"Yahoo Finance shows accounts as they stand today. Where a company corrected its figures later, the test may see the corrected ones early.", "either"},
	}
	if r.Judged > 0 {
		out = append(out, Bias{fmt.Sprintf("When accounts were published is known for %s of the %s checks. For the rest a late date is assumed, so the test learns of results later than you would have.", thousands(r.Dated), thousands(r.Judged)), "harms"},
			Bias{fmt.Sprintf("In %s of the %s checks the source did not reach back far enough for the company's own usual P/E, so fewer rules decided than do today.", thousands(r.Thin), thousands(r.Judged)), "either"})
	}
	return append(out, Bias{"Late or corrected accounts, which the trap check looks for today, are not part of the test.", "harms"},
		Bias{"No fees, funding, tax or price slippage.", "flatters"})
}

func thousands(n int) string {
	if n < 1000 {
		return fmt.Sprint(n)
	}
	return fmt.Sprintf("%s,%03d", thousands(n/1000), n%1000)
}
