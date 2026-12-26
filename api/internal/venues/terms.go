package venues

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"math/rand/v2"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/vincenttanjaya/Foretrade/api/internal/app"
	"github.com/vincenttanjaya/Foretrade/api/internal/market"
	"github.com/vincenttanjaya/Foretrade/api/internal/paper"
)

// THE TERMS WATCH reads PopDEX's margin steps, funding caps and list of
// contracts once a day, keeps what changed, puts the new terms in force
// (paper.SetTerms) and tells whom it concerns (tell.go).
//
// What it reads can be wrong, and a wrong step moves every liquidation price,
// so nothing is believed at once:
//   - a list that is missing a page, is unreadable or is much shorter than the
//     last one changes nothing (sound);
//   - a contract whose steps make no sense keeps its last good ones (paper.CheckTerms);
//   - a change counts when two reads in a row, confirmAfter apart, say the same.

// PopDEX and Binance are the venues of venue_terms and venue_changes, as a user knows them.
const (
	PopDEX  = "PopDEX"
	Binance = "Binance"
)

const (
	termsEvery   = 24 * time.Hour
	confirmAfter = 10 * time.Minute
	retryFirst   = 15 * time.Minute // after a failed read, doubling
	retryMost    = 6 * time.Hour
	tellEvery    = time.Minute // how often untold changes are looked for
	bootWait     = time.Minute // the first read lets the server start first
)

// Kinds of a Change.
const (
	KindTerms    = "terms"
	KindListed   = "listed"
	KindDelisted = "delisted"
	KindHalted   = "halted"
	KindResumed  = "resumed"
)

const trading = "trading" // a contract's status; the others are paper.Halted and paper.Delisted

// Change is one thing an exchange changed, a row of venue_changes.
type Change struct {
	ID       string
	Venue    string
	Contract string
	Symbol   string // Foretrade's, "" when it has none
	Kind     string
	Before   *paper.ContractTerms
	After    *paper.ContractTerms
	BeforeAt time.Time // when the old state was last seen
	At       time.Time
}

// known is a contract as last seen.
type known struct {
	Status      string // "" = never read
	Terms       *paper.ContractTerms
	Since, Seen time.Time // of Terms
}

// reading is what one read says that can be believed so far. A nil map: that list was not read.
type reading struct {
	Status map[string]string // trading or paper.Halted, by contract
	Terms  map[string]paper.ContractTerms
}

// compare is what got changes in old: the contracts to store, the changes
// among them, and the ones to believe only when the next read says the same.
// doubtful is that list from the read before. first: PopDEX's list of
// contracts was never read, so a contract not seen before is no news.
func compare(old map[string]known, got reading, doubtful map[string]string, first bool, now time.Time) (next map[string]known, changes []Change, waiting map[string]string) {
	next, waiting = map[string]known{}, map[string]string{}
	names := maps.Clone(got.Status)
	if names == nil {
		names = map[string]string{}
	}
	for c := range got.Terms {
		names[c] = ""
	}
	if got.Status != nil {
		for c := range old {
			names[c] = "" // it may be gone
		}
	}
	// sure reports that the last read said the same of c, else keeps it for the next one.
	sure := func(c, what string, value any) bool {
		v, _ := json.Marshal(value)
		key := c + " " + what
		if doubtful[key] == string(v) {
			return true
		}
		waiting[key] = string(v)
		return false
	}
	for _, c := range slices.Sorted(maps.Keys(names)) {
		was, seen := old[c]
		is := was
		change := Change{Venue: PopDEX, Contract: c, Symbol: market.PopdexSymbol(c), BeforeAt: cmp.Or(was.Seen, now), At: now}
		if got.Status != nil {
			status, listed := got.Status[c]
			_, hasTerms := got.Terms[c]
			switch {
			case listed:
			case hasTerms:
				status = paper.Halted // it still has terms, so it is not gone
			default:
				status = paper.Delisted
			}
			kind := ""
			switch {
			case status == was.Status:
			case status == paper.Delisted:
				kind = KindDelisted
			case status == paper.Halted:
				kind = KindHalted
			case !seen || was.Status == paper.Delisted:
				kind = KindListed
			case was.Status == paper.Halted:
				kind = KindResumed
			}
			switch quiet := kind == "" || kind == KindListed && first; {
			case quiet:
				is.Status = status
			case sure(c, "status", status):
				is.Status = status
				change.Kind = kind
				if kind == KindListed {
					if t, ok := got.Terms[c]; ok {
						change.After = &t
					}
				}
				changes = append(changes, change)
			}
		}
		if t, ok := got.Terms[c]; ok {
			switch {
			case was.Terms != nil && was.Terms.Equal(t):
				is.Seen = now
			case was.Terms == nil:
				if !seen && !first && is.Status == "" {
					break // the listing itself is not believed yet
				}
				is.Terms, is.Since, is.Seen = &t, now, now // nothing was known, so nothing is known to have changed
			case sure(c, "terms", t):
				is.Terms, is.Since, is.Seen = &t, now, now
				change.Kind, change.Before, change.After = KindTerms, was.Terms, &t
				changes = append(changes, change)
			}
		}
		if is != was {
			if is.Since.IsZero() {
				is.Since, is.Seen = now, now
			}
			next[c] = is
		}
	}
	return next, changes, waiting
}

// sound drops from what PopDEX answered all that cannot be right, and says why.
func sound(old map[string]known, raw market.PopdexTerms) (got reading, problems []error) {
	listed, termed := 0, 0
	for _, k := range old {
		if k.Status != paper.Delisted {
			listed++
			if k.Terms != nil {
				termed++
			}
		}
	}
	if err := raw.StatusErr; err != nil {
		problems = append(problems, err)
	} else {
		got.Status = map[string]string{}
		for c, s := range raw.Status {
			if ourContract(c) {
				got.Status[c] = trading
				if s != market.PopdexTrading {
					got.Status[c] = paper.Halted
				}
			}
		}
		if len(got.Status)*4 < listed*3 {
			problems = append(problems, fmt.Errorf("popdex lists %d contracts, %d before: not believed", len(got.Status), listed))
			got.Status = nil
		}
	}
	if err := raw.TiersErr; err != nil {
		return got, append(problems, err)
	}
	if raw.FundingCapsErr != nil {
		problems = append(problems, raw.FundingCapsErr)
	}
	got.Terms = map[string]paper.ContractTerms{}
	refused, caps := len(raw.Bad), 0
	for c, tiers := range raw.Tiers {
		if !ourContract(c) {
			continue
		}
		t := paper.ContractTerms{FundingCap: raw.FundingCaps[c]}
		for _, x := range tiers {
			t.Tiers = append(t.Tiers, paper.PerpTier{UpTo: x.UpTo, MaxLeverage: x.MaxLeverage, MaintenanceRate: x.MaintenanceRate})
		}
		was := old[c].Terms
		if !(t.FundingCap > 0) && was != nil {
			t.FundingCap = was.FundingCap // that list was not read, or lacks it: the last one stays
		}
		if err := paper.CheckTerms(t); err != nil {
			slog.Warn("venues: popdex terms refused", "contract", c, "why", err)
			refused++
			continue
		}
		if was != nil && was.FundingCap != t.FundingCap {
			caps++
		}
		got.Terms[c] = t
	}
	if len(got.Terms)*4 < termed*3 || refused > len(got.Terms)/4 {
		problems = append(problems, fmt.Errorf("popdex margin steps: %d contracts, %d before, %d make no sense: not believed", len(got.Terms), termed, refused))
		got.Terms = nil
	} else if caps > termed/2 && termed > 10 { // another unit, not another cap for most contracts at once
		problems = append(problems, fmt.Errorf("popdex funding caps: %d of %d differ: not believed", caps, termed))
		for c, t := range got.Terms {
			if was := old[c].Terms; was != nil {
				t.FundingCap = was.FundingCap
				got.Terms[c] = t
			}
		}
	}
	return got, problems
}

// ourContract: only what settles in USDT has terms here.
func ourContract(c string) bool {
	name, ok := strings.CutSuffix(c, "USDT")
	return ok && name != "" && len(c) <= 40
}

// termsWatch is the running watch.
type termsWatch struct {
	d        *app.Deps
	clock    func() time.Time
	doubtful map[string]string // what the last read said and the next must repeat
	failures int
}

// RunTerms keeps PopDEX's terms in force and tells of changes until ctx ends.
func RunTerms(ctx context.Context, d *app.Deps) {
	w := &termsWatch{d: d, clock: time.Now}
	next := time.Now().Add(bootWait + rand.N(bootWait))
	if at := paper.InForce().ReadAt(); !at.IsZero() { // a restart is no reason to ask again
		if due := at.Add(termsEvery); due.After(next) {
			next = due
		}
	}
	t := time.NewTicker(tellEvery)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		if !time.Now().Before(next) {
			next = time.Now().Add(w.read(ctx))
		}
		if err := w.tell(ctx); err != nil && ctx.Err() == nil {
			slog.Error("venues: users not told of a change yet", "err", err)
		}
	}
}

// read reads PopDEX's lists once, stores and puts in force what can be
// believed, and says how long to wait for the next time.
func (w *termsWatch) read(ctx context.Context) (wait time.Duration) {
	raw := w.d.Market.ReadPopdexTerms(ctx)
	if ctx.Err() != nil {
		return retryFirst
	}
	now := w.clock().UTC().Truncate(time.Microsecond)
	changes, waiting, problems, err := w.apply(ctx, raw, now)
	if err != nil {
		problems = append(problems, err)
	} else {
		w.doubtful = waiting
	}
	for _, c := range changes {
		slog.Info("venues: an exchange changed something", "venue", c.Venue, "contract", c.Contract, "kind", c.Kind, "says", strings.Join(c.Says(), "; "))
	}
	if len(problems) > 0 {
		wait = min(retryFirst<<min(w.failures, 10), retryMost)
		w.failures++
		err := errors.Join(problems...)
		slog.Warn("venues: popdex terms not read in full; the last good ones stay", "of", paper.InForce().AsOf(), "again", wait, "err", err)
		return wait
	}
	w.failures = 0
	if len(waiting) > 0 {
		return confirmAfter
	}
	return termsEvery + rand.N(10*time.Minute)
}

// apply compares raw with what is stored, in one transaction, and puts the result in force.
func (w *termsWatch) apply(ctx context.Context, raw market.PopdexTerms, now time.Time) (changes []Change, waiting map[string]string, problems []error, err error) {
	err = pgx.BeginFunc(ctx, w.d.DB, func(tx pgx.Tx) error {
		stored, err := storedTerms(ctx, tx, true)
		if err != nil {
			return err
		}
		old, first := withRecorded(stored), !slices.ContainsFunc(slices.Collect(maps.Values(stored)), func(k known) bool { return k.Status != "" })
		var got reading
		got, problems = sound(old, raw)
		var next map[string]known
		next, changes, waiting = compare(old, got, w.doubtful, first, now)
		for _, c := range slices.Sorted(maps.Keys(next)) {
			k := next[c]
			if _, err := tx.Exec(ctx, `insert into venue_terms (venue, contract, status, terms, since, seen_at) values ($1, $2, $3, $4, $5, $6)
				on conflict (venue, contract) do update set status = excluded.status, terms = excluded.terms, since = excluded.since, seen_at = excluded.seen_at`,
				PopDEX, c, k.Status, asJSON(k.Terms), k.Since, k.Seen); err != nil {
				return err
			}
		}
		return record(ctx, tx, changes)
	})
	if err != nil {
		return nil, nil, problems, err
	}
	return changes, waiting, problems, restoreTerms(ctx, w.d.DB)
}

// record stores changes.
func record(ctx context.Context, tx pgx.Tx, changes []Change) error {
	for _, c := range changes {
		if _, err := tx.Exec(ctx, `insert into venue_changes (venue, contract, symbol, kind, before, after, before_at, at) values ($1, $2, $3, $4, $5, $6, $7, $8)`,
			c.Venue, c.Contract, c.Symbol, c.Kind, asJSON(c.Before), asJSON(c.After), c.BeforeAt, c.At); err != nil {
			return err
		}
	}
	return nil
}

// asJSON is a jsonb parameter, SQL's null for nil.
func asJSON(t *paper.ContractTerms) []byte {
	if t == nil {
		return nil
	}
	b, _ := json.Marshal(t)
	return b
}

type querier interface {
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
}

// storedTerms is every contract of venue_terms. One whose stored terms are
// unusable has none.
func storedTerms(ctx context.Context, db querier, lock bool) (map[string]known, error) {
	sql := "select contract, status, terms, since, seen_at from venue_terms where venue = $1 order by contract"
	if lock {
		sql += " for update"
	}
	rows, err := db.Query(ctx, sql, PopDEX)
	if err != nil {
		return nil, err
	}
	out := map[string]known{}
	var c string
	var k known
	var raw []byte
	_, err = pgx.ForEachRow(rows, []any{&c, &k.Status, &raw, &k.Since, &k.Seen}, func() error {
		if k.Terms = nil; raw != nil {
			var t paper.ContractTerms
			if err := errors.Join(json.Unmarshal(raw, &t), paper.CheckTerms(t)); err != nil {
				slog.Error("venues: stored popdex terms skipped", "contract", c, "err", err) // the next read replaces them
			} else {
				k.Terms = &t
			}
		}
		out[c] = k
		return nil
	})
	return out, err
}

// withRecorded fills stored up from the table in the code, which is where a
// new server starts, and which a newer release can have brought up to date
// after the last read.
func withRecorded(stored map[string]known) map[string]known {
	out := maps.Clone(stored)
	recorded, on := paper.Recorded()
	for c, t := range recorded {
		k, ok := out[c]
		if ok && k.Terms != nil && !k.Seen.Before(on) {
			continue
		}
		k.Terms, k.Since, k.Seen = &t, on, on
		out[c] = k
	}
	return out
}

// restoreTerms puts the stored terms in force.
func restoreTerms(ctx context.Context, db *pgxpool.Pool) error {
	stored, err := storedTerms(ctx, db, false)
	if err != nil {
		return err
	}
	_, on := paper.Recorded()
	var read time.Time
	for _, k := range stored {
		if k.Terms != nil && k.Seen.After(read) && k.Seen.After(on) { // a contract only its listing was read of keeps the recorded day
			read = k.Seen
		}
	}
	paper.SetTerms(paper.RecordedBook().With(entries(withRecorded(stored)), read))
	return nil
}

func entries(by map[string]known) map[string]*paper.Entry {
	out := map[string]*paper.Entry{}
	for c, k := range by {
		if k.Terms == nil {
			continue
		}
		e := &paper.Entry{ContractTerms: *k.Terms, AsOf: k.Seen, Since: k.Since}
		if k.Status != trading {
			e.Status = k.Status
		}
		out[c] = e
	}
	return out
}
