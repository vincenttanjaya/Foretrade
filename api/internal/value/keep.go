package value

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/vincenttanjaya/Foretrade/api/internal/app"
	"github.com/vincenttanjaya/Foretrade/api/internal/httpx"
	"github.com/vincenttanjaya/Foretrade/api/internal/market"
	"github.com/vincenttanjaya/Foretrade/api/internal/yahoo"
)

// The forward record. A pick is written the day the page first shows it, with
// what the page showed and who else was on the list that day, and the database
// refuses to change it. Its results are added as they fall due.

const (
	closesKept = 550 // days of closes held for each listing: the longest horizon, the wait, and an app left off for months
	settleWait = 30  // days past a horizon's end after which a listing without newer closes counts at its last price
	failedWait = 120 // the same while Yahoo fails on it: it may well still trade
	listedMost = 100 // picks the page lists; the counts and scores are over all of them
)

// saveCloses keeps a listing's daily closes as last read. They are replaced
// whole: a split or a dividend since changes the ones before it.
func saveCloses(ctx context.Context, d *app.Deps, symbol string, ch yahoo.Chart, now time.Time) error {
	c := closesOf(ch)
	i := c.next(now.AddDate(0, 0, -closesKept))
	_, err := d.DB.Exec(ctx, `insert into value_closes (symbol, days, closes, adjusted, read_at) values ($1, $2, $3, $4, $5)
		on conflict (symbol) do update set days = excluded.days, closes = excluded.closes, adjusted = excluded.adjusted, read_at = excluded.read_at`,
		symbol, c.Days[i:], c.C[i:], c.Adj[i:], now)
	return err
}

func closesOf(ch yahoo.Chart) closes {
	loc := ch.Meta.Location()
	c := closes{Days: []time.Time{}, C: []float64{}, Adj: []float64{}}
	for _, b := range ch.Bars {
		c.Days = append(c.Days, parse(b.T.In(loc).Format(time.DateOnly)))
		c.C, c.Adj = append(c.C, b.C), append(c.Adj, b.Adj)
	}
	return c
}

// loadCloses is every listing's closes, or only those named.
func loadCloses(ctx context.Context, d *app.Deps, symbols []string) (map[string]closes, error) {
	rows, err := d.DB.Query(ctx, "select symbol, days, closes, adjusted from value_closes where $1::text[] is null or symbol = any($1)", symbols)
	if err != nil {
		return nil, err
	}
	out := map[string]closes{}
	var sym string
	var c closes
	_, err = pgx.ForEachRow(rows, []any{&sym, &c.Days, &c.C, &c.Adj}, func() error {
		out[sym] = c
		c = closes{}
		return nil
	})
	return out, err
}

// homeIndex is the Yahoo ticker of a company's home index; "" when the app has
// none for its market, which is then said rather than another one used.
func homeIndex(a market.AssetInfo) string {
	key := market.HomeBenchmark(a)
	if key == "SPX" && a.Listing.Region == "asia" {
		return ""
	}
	return market.Benchmarks[key]
}

var indexNames = map[string]string{"^GSPC": "S&P 500", "^TWII": "TAIEX", "^N225": "Nikkei 225", "^HSI": "Hang Seng", "^KS11": "KOSPI",
	"^STI": "Straits Times", "^JKSE": "Jakarta Composite"}

// judged: the rules had the figures to answer all three questions, so not
// picking the company was a decision and not a gap.
func judged(s Snapshot) bool {
	return s.PriceDate != "" && s.Fit != NotEnough && s.Business.Verdict != unknown && s.Cheap.Verdict != unknown && s.Pressure.Verdict != unknown
}

func picked(s Snapshot) bool { return s.Fit == Fits || s.Fit == FitsWarnings }

// scores is what a pick is remembered by.
type scores struct {
	Business PartSum  `json:"business"`
	Cheap    PartSum  `json:"cheap"`
	Pressure PartSum  `json:"pressure"`
	Warnings []string `json:"warnings"`
	Serious  bool     `json:"serious"`
	PE       *float64 `json:"pe"`
	PEMedian *float64 `json:"peMedian"`
}

func scoresOf(s Snapshot) scores {
	i := idea(s)
	return scores{i.Business, i.Cheap, i.Pressure, i.Warnings, i.Serious, i.PE, i.PEMedian}
}

func (s *Service) keep(ctx context.Context) error {
	now := s.now()
	if err := s.pick(ctx, now); err != nil {
		return err
	}
	return s.settle(ctx, now)
}

// pick records every stock that fits today and was not picked within a year,
// and beside them every company of that region the rules could judge.
func (s *Service) pick(ctx context.Context, now time.Time) error {
	b, err := s.board(ctx)
	if err != nil {
		return err
	}
	on := parse(dstr(now))
	rows, err := s.d.DB.Query(ctx, "select symbol from value_picks where picked_on > $1", on.AddDate(0, 0, -pickAgain))
	if err != nil {
		return err
	}
	recent, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return err
	}
	var fresh []Snapshot
	regions := map[string][]string{}
	for sym, snap := range b.full {
		if judged(snap) {
			regions[snap.Region] = append(regions[snap.Region], sym)
		}
		if picked(snap) && !slices.Contains(recent, sym) {
			fresh = append(fresh, snap)
		}
	}
	if len(fresh) == 0 {
		return nil
	}
	tx, err := s.d.DB.Begin(ctx)
	if err != nil {
		return err
	}
	defer app.Rollback(ctx, tx)
	for _, x := range fresh {
		a, ok := market.Lookup(x.Symbol)
		if !ok {
			continue
		}
		if _, err := tx.Exec(ctx, `insert into value_picks (symbol, fit, picked_on, price, price_on, currency, region, benchmark, rules, scores, summary)
			values ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11) on conflict do nothing`,
			x.Symbol, x.Fit, on, x.Price, parse(x.PriceDate), x.Currency, x.Region, homeIndex(a), rulesVersion, scoresOf(x), x.Summary); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, "insert into value_cohorts (picked_on, region, symbols) values ($1, $2, $3) on conflict do nothing",
			on, x.Region, slices.Sorted(slices.Values(regions[x.Region]))); err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}

// kept is a pick as stored.
type kept struct {
	ID        int64
	Symbol    string
	Fit       string
	On        time.Time
	Price     *float64
	PriceOn   *time.Time
	Currency  string
	Region    string
	Benchmark string
	Days      []int // the horizons that have a result
}

func (s *Service) picks(ctx context.Context) ([]kept, error) {
	rows, err := s.d.DB.Query(ctx, `select id, symbol, fit, picked_on, price, price_on, currency, region, benchmark,
			array(select days from value_pick_outcomes where pick_id = p.id) from value_picks p order by picked_on desc, symbol`)
	if err != nil {
		return nil, err
	}
	all, err := pgx.CollectRows(rows, pgx.RowToStructByPos[kept])
	for i, p := range all {
		if a, ok := market.Lookup(p.Symbol); ok && p.Region == "" { // from before its home was stored with it
			all[i].Region, all[i].Benchmark = a.Listing.Region, homeIndex(a)
		}
	}
	return all, err
}

// patience tells when to stop waiting for a listing's closes.
type patience struct {
	today   time.Time
	failing map[string]bool // Yahoo failed on it last time, which is not the same as not knowing it
}

func (p patience) over(symbol string, on time.Time, days int) bool {
	wait := settleWait
	if p.failing[symbol] {
		wait = failedWait
	}
	return !p.today.Before(on.AddDate(0, 0, days+wait))
}

func (s *Service) patience(ctx context.Context, today time.Time) (patience, error) {
	p := patience{today, map[string]bool{}}
	rows, err := s.d.DB.Query(ctx, "select symbol from value_companies where status = $1", statusFailed)
	if err != nil {
		return p, err
	}
	var sym string
	_, err = pgx.ForEachRow(rows, []any{&sym}, func() error { p.failing[sym] = true; return nil })
	return p, err
}

// settle writes the results that fell due. A stock that no longer trades, or
// that Yahoo no longer knows under its name, is not dropped: a month after the
// horizon's end it counts at its last price, and so does every company it is
// compared with.
func (s *Service) settle(ctx context.Context, now time.Time) error {
	today := parse(dstr(now))
	all, err := s.picks(ctx)
	if err != nil {
		return err
	}
	wait, err := s.patience(ctx, today)
	if err != nil {
		return err
	}
	type task struct {
		pick kept
		h    horizon
	}
	var tasks []task
	follow := map[string]bool{}
	for _, p := range all {
		if p.On.Before(today.AddDate(0, 0, -closesKept)) {
			continue
		}
		if p.Benchmark != "" && len(p.Days) < len(horizons) {
			follow[p.Benchmark] = true
		}
		for _, h := range horizons {
			if !slices.Contains(p.Days, h.Days) && !today.Before(p.On.AddDate(0, 0, h.Days)) {
				tasks = append(tasks, task{p, h})
			}
		}
	}
	for ticker := range follow {
		ch, err := s.d.YahooSource().Chart(yahoo.NoCache(ctx), ticker, "2y", "1d")
		if err != nil {
			slog.Warn("value: no index closes this run", "index", ticker, "err", err) // what depends on it waits
			continue
		}
		if err := saveCloses(ctx, s.d, ticker, closed(ch, now), now); err != nil {
			return err
		}
	}
	if len(tasks) > 0 {
		have, err := loadCloses(ctx, s.d, nil)
		if err != nil {
			return err
		}
		type list struct {
			f     field
			ready bool
			none  bool
		}
		lists := map[string]list{}
		for _, t := range tasks {
			m, ok := have[t.pick.Symbol].after(t.pick.On, t.h.Days, wait.over(t.pick.Symbol, t.pick.On, t.h.Days))
			if !ok {
				continue
			}
			key := fmt.Sprint(dstr(t.pick.On), t.pick.Region, t.h.Days)
			l, seen := lists[key]
			if !seen {
				members, err := s.cohort(ctx, t.pick.On, t.pick.Region)
				if err != nil {
					return err
				}
				l.f, l.ready = together(have, members, t.pick.On, t.h.Days, wait)
				l.none = len(members) == 0
				lists[key] = l
			}
			var index *float64
			if x, ok := have[t.pick.Benchmark].after(t.pick.On, t.h.Days, false); ok {
				index = &x.Price
			}
			if !l.ready || index == nil && t.pick.Benchmark != "" && !wait.over("", t.pick.On, t.h.Days) {
				continue // something it is compared with is still to be read
			}
			var avg, mid *float64
			if !l.none && l.f.N > 0 {
				avg, mid = &l.f.Avg, &l.f.Mid
			}
			if _, err := s.d.DB.Exec(ctx, `insert into value_pick_outcomes (pick_id, days, from_on, to_on, price_pct, total_pct, index_pct,
					list_avg_pct, list_mid_pct, list_n, list_gone, gone) values ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12) on conflict do nothing`,
				t.pick.ID, t.h.Days, m.From, m.To, m.Price, m.Total, index, avg, mid, l.f.N, l.f.Gone, m.Gone); err != nil {
				return err
			}
		}
	}
	return s.settleVerdicts(ctx, today, wait)
}

func (s *Service) cohort(ctx context.Context, on time.Time, region string) ([]string, error) {
	var out []string
	err := s.d.DB.QueryRow(ctx, "select symbols from value_cohorts where picked_on = $1 and region = $2", on, region).Scan(&out)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil // picked before the list was kept
	}
	return out, err
}

// together is what a day's whole list did next; ready once all of them have
// closes to the end, or the wait for the others is over.
func together(have map[string]closes, symbols []string, on time.Time, days int, wait patience) (field, bool) {
	var moves []move
	for _, sym := range symbols {
		over := wait.over(sym, on, days)
		m, ok := have[sym].after(on, days, over)
		if !ok && !over {
			return field{}, false
		}
		if ok {
			moves = append(moves, m)
		}
	}
	return fieldOf(moves), true
}

// keepVerdictSQL copies a note's verdict into the record as it is finished:
// the first on a stock in a year, so that asking again cannot improve the score.
const keepVerdictSQL = `insert into value_verdicts (symbol, verdict, judged_on, fall_pct)
	select n.symbol, n.note->>'verdict', (n.measured->>'priceDate')::date,
		(select (m->>'value')::float8 from jsonb_array_elements(n.measured->'measures') m where m->>'key' = 'from52w' limit 1)
	from value_notes n where n.id = $1 and n.status = 'done' and n.measured->>'priceDate' <> ''
		and not exists (select 1 from value_verdicts v where v.symbol = n.symbol and v.judged_on > (n.measured->>'priceDate')::date - $2::int)
	on conflict do nothing`

func (s *Service) settleVerdicts(ctx context.Context, today time.Time, wait patience) error {
	rows, err := s.d.DB.Query(ctx, `select id, symbol, judged_on, fall_pct, array(select days from value_verdict_outcomes where verdict_id = v.id) from value_verdicts v
		where verdict in ('temporary', 'structural') and fall_pct <= $1 and judged_on > $2`, verdictFall, today.AddDate(0, 0, -closesKept))
	if err != nil {
		return err
	}
	type given struct {
		ID     int64
		Symbol string
		On     time.Time
		Fall   float64
		Days   []int
	}
	all, err := pgx.CollectRows(rows, pgx.RowToStructByPos[given])
	if err != nil {
		return err
	}
	for _, v := range all {
		for _, h := range verdictHorizons {
			if slices.Contains(v.Days, h.Days) || today.Before(v.On.AddDate(0, 0, h.Days)) {
				continue
			}
			have, err := loadCloses(ctx, s.d, []string{v.Symbol})
			if err != nil {
				return err
			}
			m, ok := have[v.Symbol].since(v.On, h.Days, wait.over(v.Symbol, v.On, h.Days))
			if !ok {
				continue
			}
			if _, err := s.d.DB.Exec(ctx, `insert into value_verdict_outcomes (verdict_id, days, to_on, price_pct, recovered, gone)
				values ($1, $2, $3, $4, $5, $6) on conflict do nothing`, v.ID, h.Days, m.To, m.Price, recovered(v.Fall, m.Price), m.Gone); err != nil {
				return err
			}
		}
	}
	return nil
}

// Proof answers "Has this worked?".
type Proof struct {
	Rule     string   `json:"rule"` // when anything is claimed
	Forward  Forward  `json:"forward"`
	Past     Past     `json:"past"`
	Verdicts Verdicts `json:"verdicts"`
}

// Forward is the record from the day it was first kept.
type Forward struct {
	Since  string `json:"since"` // the first pick's day, "" without one
	Count  int    `json:"count"`
	Status string `json:"status"` // the headline's
	Text   string `json:"text"`
	Lines  []Line `json:"lines"`
	Picks  []Pick `json:"picks"` // newest first, at most 100
}

// Pick is one stock as the page first showed it, and what it did since.
type Pick struct {
	Symbol   string   `json:"symbol"`
	Name     string   `json:"name"`
	Fit      string   `json:"fit"`
	PickedOn string   `json:"pickedOn"`
	Price    *float64 `json:"price"` // the close the page showed; null for picks from before it was kept
	Currency string   `json:"currency"`
	To       string   `json:"to"` // the last close counted, "" until there is one
	Change   *float64 `json:"changePct"`
	Index    *float64 `json:"indexPct"`
	IndexOf  string   `json:"index"` // its home index, "" when we have none
	Gone     bool     `json:"gone"`  // no close for a month: delisted, renamed or no longer served
}

// Verdicts is the score of "Why is it down?".
type Verdicts struct {
	Rule    string        `json:"rule"`
	Count   int           `json:"count"`   // given so far
	Waiting int           `json:"waiting"` // of them, too young to test
	Other   int           `json:"other"`   // mixed or unclear, or the stock was not far enough down: never scored
	Lines   []VerdictLine `json:"lines"`
}

type proofCache struct {
	key  string
	view Proof
}

// Record reads the record. It changes only when the job adds to it, so it is
// worked out once and kept until then.
func (s *Service) Record(ctx context.Context) (Proof, error) {
	var key string
	if err := s.d.DB.QueryRow(ctx, `select concat_ws(' ', (select count(*) from value_picks), (select count(*) from value_pick_outcomes),
		(select count(*) from value_verdicts), (select count(*) from value_verdict_outcomes), (select max(read_at) from value_closes),
		(select max(finished_at) from value_replays), (select sum(cardinality(done)) from value_replays where finished_at is null))`).Scan(&key); err != nil {
		return Proof{}, err
	}
	key += dstr(s.now())
	s.proofMu.Lock()
	defer s.proofMu.Unlock()
	if s.proof != nil && s.proof.key == key {
		return s.proof.view, nil
	}
	v := Proof{Rule: claimRule}
	var err error
	if v.Forward, err = s.forward(ctx); err != nil {
		return v, err
	}
	if v.Past, err = s.past(ctx); err != nil {
		return v, err
	}
	if v.Verdicts, err = s.verdicts(ctx); err != nil {
		return v, err
	}
	s.proof = &proofCache{key, v}
	return v, nil
}

func (s *Service) forward(ctx context.Context) (Forward, error) {
	f := Forward{Picks: []Pick{}, Lines: []Line{}}
	all, err := s.picks(ctx)
	if err != nil {
		return f, err
	}
	f.Count = len(all)
	if f.Count > 0 {
		f.Since = dstr(all[f.Count-1].On)
	}
	rows, err := s.d.DB.Query(ctx, `select o.days, p.picked_on, o.price_pct, o.total_pct, o.gone, o.index_pct, o.list_avg_pct, o.list_mid_pct, o.list_n
		from value_pick_outcomes o join value_picks p on p.id = o.pick_id order by p.picked_on, p.symbol`)
	if err != nil {
		return f, err
	}
	by := map[int][]outcome{}
	var days, n int
	var o outcome
	var avg, mid *float64
	if _, err := pgx.ForEachRow(rows, []any{&days, &o.On, &o.Move.Price, &o.Move.Total, &o.Move.Gone, &o.Index, &avg, &mid, &n}, func() error {
		x := o
		if avg != nil && mid != nil {
			x.List = &field{Avg: *avg, Mid: *mid, N: n}
		}
		by[days] = append(by[days], x)
		return nil
	}); err != nil {
		return f, err
	}
	for _, h := range horizons {
		f.Lines = append(f.Lines, lineOf(by[h.Days], h))
	}
	f.Status, f.Text = headline(f.Lines)

	shown := all[:min(len(all), listedMost)]
	symbols := []string{}
	for _, p := range shown {
		symbols = append(symbols, p.Symbol, p.Benchmark)
	}
	have, err := loadCloses(ctx, s.d, symbols)
	if err != nil {
		return f, err
	}
	now := s.now()
	for _, p := range shown {
		q := Pick{Symbol: p.Symbol, Name: p.Symbol, Fit: p.Fit, PickedOn: dstr(p.On), Price: p.Price, Currency: p.Currency, IndexOf: indexNames[p.Benchmark]}
		if a, ok := market.Lookup(p.Symbol); ok {
			q.Name = a.Name
		}
		c := have[p.Symbol]
		if n := len(c.Days); n > 0 {
			last := c.Days[n-1]
			q.Gone = now.Sub(last) > settleWait*day
			if m, ok := c.after(p.On, int(last.Sub(p.On)/day), true); ok && last.After(p.On) {
				q.To, q.Change = dstr(m.To), ptr(tenth(m.Price))
				if x, ok := have[p.Benchmark].after(p.On, int(last.Sub(p.On)/day), false); ok {
					q.Index = ptr(tenth(x.Price))
				}
			}
		}
		f.Picks = append(f.Picks, q)
	}
	return f, nil
}

func (s *Service) verdicts(ctx context.Context) (Verdicts, error) {
	v := Verdicts{Rule: verdictRule, Lines: []VerdictLine{}}
	if err := s.d.DB.QueryRow(ctx, `select count(*), count(*) filter (where scored and not tested), count(*) filter (where not scored) from (
			select verdict in ('temporary', 'structural') and coalesce(fall_pct <= $1, false) as scored,
				exists (select 1 from value_verdict_outcomes o where o.verdict_id = v.id) as tested from value_verdicts v) x`, verdictFall).
		Scan(&v.Count, &v.Waiting, &v.Other); err != nil {
		return v, err
	}
	rows, err := s.d.DB.Query(ctx, `select o.days, v.judged_on, v.verdict = 'temporary', case when o.recovered then 1.0 else 0.0 end::float8
		from value_verdict_outcomes o join value_verdicts v on v.id = o.verdict_id order by v.judged_on, v.symbol`)
	if err != nil {
		return v, err
	}
	by := map[int][]seen{}
	var days int
	var x seen
	if _, err := pgx.ForEachRow(rows, []any{&days, &x.on, &x.group, &x.v}, func() error { by[days] = append(by[days], x); return nil }); err != nil {
		return v, err
	}
	for _, h := range verdictHorizons {
		v.Lines = append(v.Lines, verdictLine(by[h.Days], h))
	}
	return v, nil
}

func (s *Service) handleRecord(w http.ResponseWriter, r *http.Request) {
	v, err := s.Record(r.Context())
	if err != nil {
		app.WriteError(w, err)
		return
	}
	httpx.JSON(w, http.StatusOK, v)
}
