package value

import (
	"context"
	"errors"
	"log/slog"
	"math"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/vincenttanjaya/Foretrade/api/internal/market"
	"github.com/vincenttanjaya/Foretrade/api/internal/yahoo"
)

const (
	// Every weekday at 22:30 UTC, an hour and a half after New York's close in
	// winter time and long after Asia's.
	slotHour, slotMinute = 22, 30
	defaultPace          = 2500 * time.Millisecond // between companies: about one Yahoo request a second of the two the app allows itself
	perCompany           = 90 * time.Second        // every request for one, retries and the shared pacing included
	failRetry            = 3 * time.Hour
	maxStrikes           = 10 // companies in a row Yahoo failed on that end a run
	listedGroups         = 5  // listed index constituents are read once a week, a fifth each weekday
	splitsEvery          = 7 * day
	secEvery             = 7 * day
	accountsDaily        = 20 * time.Hour
	accountsWeekly       = 6 * day
	indexSymbol          = "^GSPC"
	followDays           = 365 // how long a pick is followed
)

// Run keeps the accounts and measurements fresh for the server's lifetime:
// at boot whatever is missing or older than the last weekday slot, then every
// slot. Each company is stored as it is read, so a restart carries on.
func (s *Service) Run(ctx context.Context) {
	s.Recover(ctx, time.Now())
	if s.o.Companies <= 0 {
		slog.Info("value: off (VALUE_COMPANIES)")
		return
	}
	for {
		start := time.Now()
		done, err := s.refresh(ctx)
		if ctx.Err() != nil {
			return
		}
		next := nextSlot(time.Now())
		if err != nil {
			slog.Warn("value: run ended early", "err", err, "companies", done)
			if retry := time.Now().Add(failRetry); retry.Before(next) {
				next = retry
			}
		} else if done > 0 {
			slog.Info("value: run", "companies", done, "seconds", int(time.Since(start).Seconds()))
		}
		t := time.NewTimer(time.Until(next))
		select {
		case <-ctx.Done():
			t.Stop()
			return
		case <-t.C:
		}
	}
}

func weekend(t time.Time) bool { return t.Weekday() == time.Saturday || t.Weekday() == time.Sunday }

func slotOn(t time.Time) time.Time {
	t = t.UTC()
	return time.Date(t.Year(), t.Month(), t.Day(), slotHour, slotMinute, 0, 0, time.UTC)
}

// nextSlot is the first weekday slot after now, lastSlot the latest at or before it.
func nextSlot(now time.Time) time.Time {
	d := slotOn(now)
	for !d.After(now) || weekend(d) {
		d = d.AddDate(0, 0, 1)
	}
	return d
}

func lastSlot(now time.Time) time.Time {
	d := slotOn(now)
	for d.After(now) || weekend(d) {
		d = d.AddDate(0, 0, -1)
	}
	return d
}

type attempt struct {
	status string
	at     time.Time
}

// due is what a run reads now, in covered's order: companies never read, those
// last read before the slot (listed ones only on their weekday, or after eight
// days), and those that failed over three hours ago.
func due(all []market.AssetInfo, last map[string]attempt, now time.Time) []market.AssetInfo {
	slot := lastSlot(now)
	group := int(slot.Weekday()) - 1
	var out []market.AssetInfo
	listed := 0
	for _, a := range all {
		mine := true
		if a.IsListed() {
			mine = listed%listedGroups == group
			listed++
		}
		was, ok := last[a.Symbol]
		switch {
		case !ok,
			was.status == statusFailed && now.Sub(was.at) >= failRetry,
			mine && was.at.Before(slot),
			was.at.Before(slot.Add(-8 * day)):
			out = append(out, a)
		}
	}
	return out
}

// run is what one refresh shares between companies.
type run struct {
	index []yahoo.Bar
	fx    map[string][]yahoo.Point // a currency's US-dollar rate, daily
}

func (s *Service) refresh(ctx context.Context) (int, error) {
	all := covered()
	all = all[:min(len(all), s.o.Companies)]
	last := map[string]attempt{}
	rows, err := s.d.DB.Query(ctx, "select symbol, status, attempted_at from value_companies")
	if err != nil {
		return 0, err
	}
	var sym string
	var a attempt
	if _, err := pgx.ForEachRow(rows, []any{&sym, &a.status, &a.at}, func() error { last[sym] = a; return nil }); err != nil {
		return 0, err
	}
	todo := due(all, last, s.now())
	if len(todo) == 0 {
		return 0, nil
	}
	r := &run{fx: map[string][]yahoo.Point{}}
	if ch, err := s.d.YahooSource().Chart(ctx, indexSymbol, "5y", "1d"); err == nil {
		r.index = closed(ch, s.now()).Bars
	} else {
		slog.Warn("value: no S&P 500 history this run", "err", err)
	}
	done, strikes := 0, 0
	for i, a := range todo {
		start := time.Now()
		cctx, cancel := context.WithTimeout(ctx, perCompany)
		status, err := s.read(cctx, r, a)
		cancel()
		if ctx.Err() != nil {
			return done, ctx.Err()
		}
		if err != nil {
			return done, err // the database: nothing can be kept
		}
		done++
		if status == statusFailed {
			if strikes++; strikes >= maxStrikes {
				return done, errors.New("Yahoo failed on ten companies in a row")
			}
		} else {
			strikes = 0
		}
		if i+1 < len(todo) {
			t := time.NewTimer(max(0, s.o.Pace-time.Since(start)))
			select {
			case <-ctx.Done():
				t.Stop()
				return done, ctx.Err()
			case <-t.C:
			}
		}
	}
	return done, s.pick(ctx)
}

// read fetches, measures and stores one company. An error is the database's;
// a source that failed is a status.
//
// ponytail: two processes would read the same companies twice; the app runs
// as one. Claim each symbol first if that changes.
func (s *Service) read(ctx context.Context, r *run, a market.AssetInfo) (string, error) {
	now := s.now()
	c, err := loadRow(ctx, s.d, a.Symbol)
	if err != nil {
		return "", err
	}
	store := func(status, reason string, m *record, facts map[string][]Fact) (string, error) {
		c.Status, c.Reason = status, nil
		if reason != "" {
			c.Reason = &reason
		}
		return status, save(ctx, s.d, c, m, facts, now)
	}
	y := s.d.YahooSource()
	fresh := yahoo.NoCache(ctx)
	ch, err := y.Chart(fresh, a.Listing.Yahoo, "5y", "1d")
	if yahoo.IsNotFound(err) {
		return store(statusUnavailable, "Yahoo Finance serves no prices for this listing.", nil, nil)
	}
	if err != nil {
		return store(statusFailed, upstream(err), nil, nil)
	}
	ch = closed(ch, now)
	rebased := c.rebased(ch)
	facts := map[string][]Fact{}
	acc := accounts{Source: srcYahoo, Currency: c.Currency}
	if acc.Facts, err = loadFacts(ctx, s.d, a.Symbol, srcYahoo); err != nil {
		return "", err
	}
	if fs, ok := y.(yahoo.FundamentalsSource); ok {
		if rebased || c.SplitsAt == nil || now.Sub(*c.SplitsAt) >= splitsEvery {
			sp, err := fs.Splits(fresh, a.Listing.Yahoo)
			switch {
			case err == nil || yahoo.IsNotFound(err):
				c.Splits, c.SplitsAt = sp, &now
			case c.SplitsAt == nil: // an unknown split would falsify every per-share figure
				return store(statusFailed, upstream(err), nil, nil)
			}
		}
		every := accountsDaily
		if a.IsListed() {
			every = accountsWeekly
		}
		if c.AccountsAt == nil || now.Sub(*c.AccountsAt) >= every {
			pts, err := fs.Fundamentals(fresh, a.Listing.Yahoo)
			switch {
			case err == nil:
				got, ccy := fromYahoo(pts, now)
				if c.Currency != "" && ccy != "" && ccy != c.Currency {
					acc.Facts = nil // it changed its reporting currency: old and new figures do not mix
				}
				if len(got) > 0 {
					acc.Currency = ccy
					acc.Facts = mergeYahoo(acc.Facts, got)
					facts[srcYahoo] = acc.Facts
				}
				c.Currency, c.AccountsAt, c.AccountsErr = acc.Currency, &now, nil
			case yahoo.IsNotFound(err):
				c.AccountsAt, c.AccountsErr = &now, ptr("Yahoo Finance has no accounts for this listing.")
			default:
				c.AccountsErr = ptr(upstream(err)) // measured on the accounts held; tried again next time
			}
		}
	}
	if rebased && now.Sub(*c.MeasuredAt) < splitWait && !slices.ContainsFunc(c.Splits, func(x yahoo.Split) bool { return x.At.After(c.PriceDate) }) {
		// Prices were divided and no split says by how much: a P/E now would be off by that factor.
		return store(statusFailed, "Yahoo Finance changed this listing's past prices without a split on record yet.", nil, facts)
	}
	if s.sec != nil && a.Listing.Region == "us" && ch.Meta.Currency == "USD" {
		best, err := s.readSEC(ctx, &c, a, acc, facts, now)
		if err != nil {
			return "", err
		}
		acc = best
	}
	in := inputs{info: a, acc: acc, splits: c.Splits, daily: ch, index: r.index, filings: c.Filings, now: now}
	if acc.Source == srcSEC {
		in.cik = c.CIK
	}
	if acc.Currency != "" && acc.Currency != ch.Meta.Currency {
		in.fx = r.cross(ctx, y, acc.Currency, ch.Meta.Currency)
	}
	m, ok := measure(in)
	if !ok {
		return store(statusUnavailable, "Yahoo Finance has no price for this listing from the last ten days.", nil, facts)
	}
	if m.Cap != nil {
		if usd := r.usd(ctx, y, ch.Meta.Currency); len(usd) > 0 {
			m.CapUSD = ptr(*m.Cap * usd[len(usd)-1].V)
		} else if ch.Meta.Currency == "USD" {
			m.CapUSD = m.Cap
		}
	}
	status, err := store(statusReady, "", &m, facts)
	if err != nil {
		return "", err
	}
	return status, s.follow(ctx, a.Symbol, ch, r.index, now)
}

// closed leaves out the bar of a session still trading: a run at boot can fall
// inside one, and everything here is measured on closes.
func closed(ch yahoo.Chart, now time.Time) yahoo.Chart {
	if n, m := len(ch.Bars), ch.Meta; n > 0 && m.RegularStart != nil && m.RegularEnd != nil &&
		now.Before(*m.RegularEnd) && !ch.Bars[n-1].T.Before(*m.RegularStart) {
		ch.Bars = ch.Bars[:n-1]
	}
	return ch
}

// rebased reports that the chart's close on the day last measured is no longer
// what it was: a split since, which Yahoo works into past prices at once but
// into its accounts only days later.
func (c row) rebased(ch yahoo.Chart) bool {
	if c.Price <= 0 || c.MeasuredAt == nil {
		return false
	}
	loc := ch.Meta.Location()
	for i := len(ch.Bars) - 1; i >= 0; i-- {
		switch d := parse(ch.Bars[i].T.In(loc).Format(time.DateOnly)); {
		case d.Equal(c.PriceDate):
			return math.Abs(ch.Bars[i].C/c.Price-1) > 0.15 // the smallest usual split is 5 for 4
		case d.Before(c.PriceDate):
			return false
		}
	}
	return false
}

// upstream is a safe sentence about why Yahoo gave nothing.
func upstream(err error) string {
	var u *yahoo.UnavailableError
	if errors.As(err, &u) {
		return "Yahoo Finance: " + u.Reason + "."
	}
	return "Yahoo Finance could not be read."
}

// readSEC refreshes the SEC's accounts weekly and prefers them when they are
// at least as recent as Yahoo's: they carry real filing dates and restatements.
// Only companies that file 10-K and 10-Q reports count: a foreign filer's
// figures are per ordinary share, not per the ADS that trades here.
func (s *Service) readSEC(ctx context.Context, c *row, a market.AssetInfo, have accounts, facts map[string][]Fact, now time.Time) (accounts, error) {
	stale := c.SECAt == nil || now.Sub(*c.SECAt) >= secEvery
	var acc accounts
	if stale {
		cik, err := s.sec.cik(ctx, a.Listing.Yahoo)
		if err == nil {
			c.CIK = cik
			if acc, err = s.sec.facts(ctx, cik, now); err == nil && domestic(acc.Facts) {
				facts[srcSEC], c.SECCurrency = acc.Facts, acc.Currency
				if f, ferr := s.sec.filings(ctx, cik, now); ferr == nil {
					c.Filings = &f
				}
			}
		}
		if err == nil || errors.Is(err, errNoFiler) {
			c.SECAt = &now
		} else {
			slog.Warn("value: SEC accounts", "symbol", a.Symbol, "err", err)
		}
	}
	if facts[srcSEC] == nil {
		stored, err := loadFacts(ctx, s.d, a.Symbol, srcSEC)
		if err != nil {
			return have, err
		}
		acc = accounts{Source: srcSEC, Currency: c.SECCurrency, Facts: stored}
	}
	if len(acc.Facts) == 0 || newestYear(acc, now).Before(newestYear(have, now).Add(-slack*day)) {
		return have, nil
	}
	return acc, nil
}

func domestic(facts []Fact) bool {
	for _, f := range facts {
		if f.Form == "10-Q" || f.Form == "10-K" {
			return true
		}
	}
	return false
}

func newestYear(a accounts, now time.Time) time.Time {
	y, _ := latestYear(newBook(a.Facts, nil).flows(cEPS, now))
	return y.End
}

// usd is a currency's daily US-dollar rate over five years, read once a run;
// nil for the dollar itself and when it cannot be read.
func (r *run) usd(ctx context.Context, y yahoo.Source, ccy string) []yahoo.Point {
	if p, ok := r.fx[ccy]; ok || ccy == "USD" || ccy == "" {
		return p
	}
	p, err := y.FXHistory(ctx, ccy, "5y")
	if err != nil {
		slog.Warn("value: FX history", "ccy", ccy, "err", err)
		if ctx.Err() == nil {
			r.fx[ccy] = nil
		}
		return nil
	}
	r.fx[ccy] = p
	return p
}

// cross is the price currency per unit of the accounts' currency.
func (r *run) cross(ctx context.Context, y yahoo.Source, accounts, price string) []yahoo.Point {
	from, to := r.usd(ctx, y, accounts), r.usd(ctx, y, price)
	if from == nil && accounts != "USD" || to == nil && price != "USD" {
		return nil
	}
	if from == nil { // US-dollar accounts, a price in something else
		out := make([]yahoo.Point, len(to))
		for i, p := range to {
			out[i] = yahoo.Point{T: p.T, V: 1 / p.V}
		}
		return out
	}
	if to == nil {
		return from
	}
	var out []yahoo.Point
	j := 0
	for _, p := range from {
		for j < len(to) && !to[j].T.After(p.T.Add(12*time.Hour)) {
			j++
		}
		if j > 0 {
			out = append(out, yahoo.Point{T: p.T, V: p.V / to[j-1].V})
		}
	}
	return out
}

// follow brings a company's open picks up to date from its own daily bars,
// which Yahoo keeps adjusted for splits.
func (s *Service) follow(ctx context.Context, symbol string, ch yahoo.Chart, index []yahoo.Bar, now time.Time) error {
	rows, err := s.d.DB.Query(ctx, "select id, picked_on from value_picks where symbol = $1 and picked_on > $2", symbol, now.AddDate(0, 0, -followDays))
	if err != nil {
		return err
	}
	type open struct {
		id int64
		on time.Time
	}
	picks, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (o open, err error) { return o, r.Scan(&o.id, &o.on) })
	if err != nil {
		return err
	}
	for _, p := range picks {
		change, low, last, ok := since(ch, p.on)
		if !ok {
			continue
		}
		var idx *float64
		if c, _, _, ok := since(yahoo.Chart{Meta: yahoo.Meta{Timezone: "America/New_York"}, Bars: index}, p.on); ok {
			idx = &c
		}
		if _, err := s.d.DB.Exec(ctx, "update value_picks set change_pct = $2, low_pct = $3, index_pct = coalesce($4, index_pct), last_on = $5 where id = $1",
			p.id, change, low, idx, last); err != nil {
			return err
		}
	}
	return nil
}

// since is the change and the deepest fall from a day's close to the last bar.
func since(ch yahoo.Chart, on time.Time) (change, low float64, last time.Time, ok bool) {
	loc := ch.Meta.Location()
	var base float64
	for _, b := range ch.Bars {
		d := parse(b.T.In(loc).Format(time.DateOnly))
		if !d.After(on) {
			base = b.C
			last = d
			continue
		}
		if base <= 0 {
			return 0, 0, last, false
		}
		low, change, last = min(low, (b.L/base-1)*100), (b.C/base-1)*100, d
	}
	return change, low, last, base > 0
}

// pick records every stock that fits and is not being followed already.
func (s *Service) pick(ctx context.Context) error {
	b, err := s.board(ctx)
	if err != nil {
		return err
	}
	for _, i := range b.ideas {
		if i.Fit != Fits && i.Fit != FitsWarnings {
			continue
		}
		if _, err := s.d.DB.Exec(ctx, `insert into value_picks (symbol, fit, picked_on, last_on) select $1::text, $2::text, $3::date, $3::date
			where not exists (select 1 from value_picks where symbol = $1::text and picked_on > $3::date - $4::int) on conflict do nothing`,
			i.Symbol, i.Fit, parse(i.PriceDate), followDays); err != nil {
			return err
		}
	}
	return nil
}
