// Package journal is the trading journal: round trips rebuilt from fills, the
// user's notes on them, statistics that say when a sample is too small, and a
// weekly review. The numbers are plain Go over the fills; only the written
// review calls the model. It never places, changes or closes an order.
package journal

import (
	"cmp"
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"sync"
	"time"

	"github.com/vincenttanjaya/Foretrade/api/internal/app"
)

// Source is where an account's fills come from: every fill of the user at or
// after since (zero = all of them), oldest first, slices of one order
// included. It may also implement FundingSource and LevelSource. A venue that
// can't be reached is an error wrapping market.ErrUpstream, never fewer fills.
type Source interface {
	Fills(ctx context.Context, userID string, since time.Time) ([]Fill, error)
}

// FundingSource is a Source of perpetuals that knows the funding paid.
type FundingSource interface {
	Funding(ctx context.Context, userID string, since time.Time) ([]Funding, error)
}

// LevelSource is a Source that saw stops and targets move between fills.
type LevelSource interface {
	Levels(ctx context.Context, userID string, since time.Time) ([]Level, error)
}

// AccountSource is a Source that also knows what each account holds now, which tells an open round trip from one whose
// close is missing.
type AccountSource interface {
	Accounts(ctx context.Context, userID string) ([]Account, error)
}

// Service answers for the journal of every user.
type Service struct {
	d     *app.Deps
	paper Source
	real  []Source

	now       func() time.Time
	work      sync.WaitGroup // background work; tests wait for it
	mu        sync.Mutex
	measuring map[string]bool      // users whose excursions are being read
	resting   map[string]time.Time // users whose last read failed, until when
	reads     chan struct{}        // one candle read at a time, for every user together
}

// New is a journal of d's paper account and of the real accounts given.
func New(d *app.Deps, real ...Source) *Service {
	return &Service{d: d, paper: paperSource{d.DB}, real: real, now: time.Now, measuring: map[string]bool{}, resting: map[string]time.Time{}, reads: make(chan struct{}, 1)}
}

// Register mounts the endpoints of a journal of d and the real accounts given.
func Register(mux *http.ServeMux, d *app.Deps, real ...Source) { New(d, real...).Register(mux) }

// Filter picks round trips. Account is always one kind: the zero value is the paper account.
type Filter struct {
	Account    string // Paper (or "") | Real
	Status     string // "" = all | open | closed (which excludes what a reset cut off)
	Symbol     string
	Side       string // long | short
	Setup      string // the note's tag; NoSetup = trades without one
	Source     string // a sourceGroup key: hand, ai, autopilot, alert, portfolio, copy, exchange
	From, To   time.Time
	SinceReset bool           // paper: leave out what happened before the last reset
	Zone       *time.Location // days, weekdays and hours are read in it; nil = UTC
	Limit      int            // newest first; 0 = all
}

// NoSetup is Filter.Setup's and the setup group's key for trades without a tag.
const NoSetup = "none"

func (f Filter) account() string { return cmp.Or(f.Account, Paper) }

func (f Filter) zone() *time.Location {
	if f.Zone == nil {
		return time.UTC
	}
	return f.Zone
}

// when is the time a trade is filed under: its close, or its opening while it is open.
func (t *Trade) when() time.Time {
	if t.ClosedAt != nil {
		return *t.ClosedAt
	}
	return t.OpenedAt
}

func (f Filter) match(t *Trade) bool {
	setup := ""
	if t.Note != nil {
		setup = t.Note.Setup
	}
	return (f.Status == "" || f.Status == t.Status) &&
		(f.Symbol == "" || f.Symbol == t.Symbol) &&
		(f.Side == "" || f.Side == t.Side) &&
		(f.Setup == "" || f.Setup == cmp.Or(setup, NoSetup)) &&
		(f.Source == "" || f.Source == sourceGroup(t)) &&
		(f.From.IsZero() || !t.when().Before(f.From)) &&
		(f.To.IsZero() || t.when().Before(f.To)) &&
		!(f.SinceReset && t.BeforeReset)
}

// Trades are the round trips f picks, open ones first, then the last closed
// first, each with the user's note, its flags and what is known of its best
// and worst moment.
func (s *Service) Trades(ctx context.Context, userID string, f Filter) ([]Trade, error) {
	h, err := s.load(ctx, userID, f.account())
	if err != nil {
		return nil, err
	}
	return h.pick(f), nil
}

// history is every round trip of one account kind.
type history struct {
	account string
	trades  []Trade // as they opened
	skipped int     // fills that closed something older than the history (Rebuild)
	sources []Account
}

func (h *history) pick(f Filter) []Trade {
	out := []Trade{}
	for i := range h.trades {
		if f.match(&h.trades[i]) {
			out = append(out, h.trades[i])
		}
	}
	slices.SortStableFunc(out, func(a, b Trade) int {
		if ao, bo := a.Status == "open", b.Status == "open"; ao != bo {
			if ao {
				return -1
			}
			return 1
		}
		return cmp.Or(b.when().Compare(a.when()), b.OpenedAt.Compare(a.OpenedAt), cmp.Compare(b.ID, a.ID))
	})
	if f.Limit > 0 {
		out = out[:min(f.Limit, len(out))]
	}
	return out
}

// find is the trade called id. A real one that has since been found to be older than its first known fill is still
// found by the name it had.
func (h *history) find(id string) *Trade {
	if i := slices.IndexFunc(h.trades, func(t Trade) bool { return t.ID == id }); i >= 0 {
		return &h.trades[i]
	}
	if i := slices.IndexFunc(h.trades, func(t Trade) bool { return slices.Contains(t.formerIDs(), id) }); i >= 0 {
		return &h.trades[i]
	}
	return nil
}

// formerIDs are the names a real trade had while the history began later: an exchange's past arrives in pieces, and a
// second file can hold the first half of a trade. A flip's fill is in two trades, and names the second one.
func (t *Trade) formerIDs() (out []string) {
	if t.Account != Real {
		return nil
	}
	for _, f := range t.fills {
		if id := tradeID(f); id != t.ID && (f.Side == "buy") == (t.Side == "long") {
			out = append(out, id)
		}
	}
	return out
}

// load reads and rebuilds one account kind's whole history.
// ponytail: every read rebuilds from every fill (a few ms for thousands); keep finished round trips in a table once
// one account's fills run to six figures.
func (s *Service) load(ctx context.Context, userID, account string) (*history, error) {
	h := &history{account: account}
	sources := s.real
	if account == Paper {
		sources = []Source{s.paper}
	}
	for _, src := range sources {
		trades, skipped, err := rebuildSource(ctx, src, userID, account)
		if err != nil {
			return nil, fmt.Errorf("journal: %s fills: %w", account, err)
		}
		if as, ok := src.(AccountSource); ok {
			accounts, err := as.Accounts(ctx, userID)
			if err != nil {
				return nil, fmt.Errorf("journal: %s accounts: %w", account, err)
			}
			settle(trades, accounts)
			h.sources = append(h.sources, accounts...)
		}
		h.trades, h.skipped = append(h.trades, trades...), h.skipped+skipped
	}
	slices.SortStableFunc(h.trades, func(a, b Trade) int { return cmp.Or(a.OpenedAt.Compare(b.OpenedAt), cmp.Compare(a.ID, b.ID)) })
	notes, err := readNotes(ctx, s.d.DB, userID)
	if err != nil {
		return nil, err
	}
	seen, err := readExcursions(ctx, s.d.DB, userID)
	if err != nil {
		return nil, err
	}
	sure, err := readSure(ctx, s.d.DB, userID)
	if err != nil {
		return nil, err
	}
	now := time.Now()
	for i := range h.trades {
		t := &h.trades[i]
		if t.Status == "open" {
			t.HoldSec = int64(now.Sub(t.OpenedAt) / time.Second)
		}
		t.noteID = t.ID
		if notes[t.ID] == nil {
			for _, id := range t.formerIDs() {
				if notes[id] != nil {
					t.noteID = id
					break
				}
			}
		}
		t.Note = notes[t.noteID]
		t.setSure(sure, now)
		t.planRisk()
		t.setExcursion(seen[t.ID])
	}
	flag(h.trades)
	return h, nil
}

// rebuildSource reads one source. The account kind is stamped here, so no source can file real trades as paper ones.
func rebuildSource(ctx context.Context, src Source, userID, account string) ([]Trade, int, error) {
	fills, err := src.Fills(ctx, userID, time.Time{})
	if err != nil || len(fills) == 0 {
		return nil, 0, err
	}
	for i := range fills {
		fills[i].Account = account
	}
	var funding []Funding
	if fs, ok := src.(FundingSource); ok {
		if funding, err = fs.Funding(ctx, userID, time.Time{}); err != nil {
			return nil, 0, err
		}
	}
	var levels []Level
	if ls, ok := src.(LevelSource); ok {
		if levels, err = ls.Levels(ctx, userID, time.Time{}); err != nil {
			return nil, 0, err
		}
	}
	trades, skipped := Rebuild(fills, funding, levels)
	for i := range trades {
		t := &trades[i]
		if account == Real {
			t.Venue = cmp.Or(t.fills[0].Venue, t.book)
			continue
		}
		if t.book == "" {
			continue
		}
		t.BeforeReset = true
		if at, err := time.Parse(time.RFC3339Nano, t.book); err == nil && t.Status == "open" {
			t.Status, t.ClosedAt, t.HoldSec = "reset", &at, max(int64(at.Sub(t.OpenedAt)/time.Second), 0)
		}
	}
	return trades, skipped, nil
}

// planRisk takes the note's stop for the first risk when the account shows none, if it was written before the close:
// one written afterwards is hindsight.
func (t *Trade) planRisk() {
	n := t.Note
	if n == nil || n.PlanStop == nil {
		return
	}
	n.PlanStopLate = t.ClosedAt != nil && n.planStopAt != nil && n.planStopAt.After(*t.ClosedAt)
	if t.Stop == nil && !n.PlanStopLate {
		t.Stop, t.StopFrom = n.PlanStop, "plan"
		t.setRisk(t.Stop)
	}
}

// count is how many round trips an account kind has, for the switch between them.
type count struct {
	Closed int `json:"closed"`
	Open   int `json:"open"`
}

// counts covers both account kinds; one that can't be read is null, and hides nothing of the other.
func (s *Service) counts(ctx context.Context, userID string, h *history) map[string]*count {
	out := map[string]*count{Paper: nil, Real: nil}
	for account := range out {
		x := h
		if account != h.account {
			if account == Real && len(s.real) == 0 {
				out[account] = &count{}
				continue
			}
			var err error
			if x, err = s.load(ctx, userID, account); err != nil {
				slog.Warn("journal: other account", "account", account, "err", err)
				continue
			}
		}
		c := &count{}
		for _, t := range x.trades {
			switch t.Status {
			case "closed":
				c.Closed++
			case "open":
				c.Open++
			}
		}
		out[account] = c
	}
	return out
}
