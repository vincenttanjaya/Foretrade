// Package today answers what a trading partner says first in the morning and
// last at night (contract "Today"): what needs the user now, what happened,
// what is coming, and which ideas stand out. Everything is measured from what
// other packages already keep: no AI, no credits, no order.
//
// # Adding a source
//
// Each source is one Provider in the list in providers.go: a section, a name
// for the sentence that says it could not be read, and a function that returns
// its Items. Providers run at once, each with its own time limit, so one that
// fails, panics or is slow costs its own items and never the page. The order
// on the page is compare's, whatever order providers answer in.
//
// For a caller in Go, such as the chat:
//
//	New(d *app.Deps) *Service                                  cheap: make one where it is needed
//	(*Service).Section(ctx, userID, key string) (Section, error)
//	(*Service).All(ctx, userID string) ([]Section, error)
//	(*Service).Watchlists(ctx, userID string) ([]Watchlist, error)
//	(*Service).WatchRows(ctx, userID, listID string) (rows []WatchRow, more bool, err error)
//	(*Service).Watch(ctx, userID, listID, symbol string, note *string, target *float64) (Watchlist, error)
//	(*Service).Unwatch(ctx, userID, listID, symbol string) (Watchlist, error)
package today

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/vincenttanjaya/Foretrade/api/internal/app"
	"github.com/vincenttanjaya/Foretrade/api/internal/httpx"
	"github.com/vincenttanjaya/Foretrade/api/internal/market"
)

// Sections, in the page's order.
const (
	Now      = "now"      // danger, broken limits, alerts: what the user may have to act on
	Happened = "happened" // the last day
	Coming   = "coming"   // the next days
	Ideas    = "ideas"
)

// limits is how many items each section shows, most pressing first.
var limits = map[string]int{Now: 8, Happened: 8, Coming: 6, Ideas: 3}

// Keys lists the sections in the page's order.
var Keys = []string{Now, Happened, Coming, Ideas}

// Levels, most pressing first.
const (
	Danger  = "danger"  // money can be lost before the user next looks
	Careful = "careful" // it needs a decision, not this minute
	Info    = "info"
)

var levels = []string{Danger, Careful, Info}

// Whose money an item is about.
const (
	Real  = "real"
	Paper = "paper"
)

// Item is one thing to say: a plain sentence, the number behind it, and where
// to do something about it.
type Item struct {
	Key     string     `json:"key"`  // the same thing keeps its key between reads
	Kind    string     `json:"kind"` // liquidation | stop | margin | unknown | stale | rule | alert | alert_near | order_failed | schedule | earnings | macro | forecast | brief | result | idea | backup | reason_broken | reason_due, or a bell item's kind
	Level   string     `json:"level"`
	Account string     `json:"account"` // real | paper, "" when it is about neither
	Symbol  string     `json:"symbol"`  // "" when it is about none, or about one Foretrade has no page for
	Text    string     `json:"text"`    // read in five seconds, without the rest
	Detail  string     `json:"detail"`
	Value   string     `json:"value"` // "3.2%"
	At      *time.Time `json:"at"`    // when it happened, or will
	Action  *Action    `json:"action"`

	Rank float64 `json:"-"` // orders items of one level and account: the smaller, the closer
}

// ownWords are the kinds whose words are Foretrade's own. Any other can quote a headline, a note or a question.
var ownWords = []string{"liquidation", "stop", "margin", "unknown", "stale", "rule", "earnings", "macro"}

// Quotes says that i may hold words Foretrade did not write: whoever hands it to a model marks them as data.
func (i Item) Quotes() bool { return !slices.Contains(ownWords, i.Kind) }

// Action is the one link of an item.
type Action struct {
	Label string `json:"label"`
	To    string `json:"to"` // a path of the web app
}

// Note is a line under a section: what it cannot see.
type Note struct {
	Text   string  `json:"text"`
	Action *Action `json:"action"`
}

// Found is what a provider has to say.
type Found struct {
	Items   []Item
	Checked string // what it looked at, "3 real positions": a quiet day names it. "" when there was nothing to look at
	Note    *Note
	Markets []market.Hours // Coming only: the exchanges' sessions
}

// Section is one card of the page.
type Section struct {
	Key     string         `json:"key"`
	At      time.Time      `json:"at"`
	Items   []Item         `json:"items"`   // ranked
	More    int            `json:"more"`    // further items left out
	Checked []string       `json:"checked"` // what was looked at
	Skipped []string       `json:"skipped"` // what could not be read just now
	Notes   []Note         `json:"notes"`
	Markets []market.Hours `json:"markets"`
}

// Provider reads one source for one section.
type Provider struct {
	Section string
	Name    string // completes "Could not read …"
	// Read answers with what it found. With an error, what it did find is still shown.
	Read func(ctx context.Context, userID string, now time.Time) (Found, error)
}

// Service assembles the page.
type Service struct {
	d         *app.Deps
	providers []Provider
	timeout   time.Duration // for each provider
	clock     func() time.Time

	mu   sync.Mutex
	past map[string]history // of watched markets, by symbol
}

// New is a service over the providers of providers.go.
func New(d *app.Deps) *Service {
	s := &Service{d: d, timeout: 4 * time.Second, clock: time.Now}
	s.providers = s.sources()
	return s
}

// Section reads one section. A provider that cannot answer is named in
// Skipped; the error is app.ErrNotFound for a key that is none, or ctx's.
func (s *Service) Section(ctx context.Context, userID, key string) (Section, error) {
	if limits[key] == 0 {
		return Section{}, app.ErrNotFound
	}
	now := s.clock().UTC()
	out := Section{Key: key, At: now, Items: []Item{}, Checked: []string{}, Skipped: []string{}, Notes: []Note{}, Markets: []market.Hours{}}
	type answer struct {
		found Found
		err   error
	}
	var asked []Provider
	var answers []chan answer
	reading, cancel := context.WithTimeout(ctx, s.timeout)
	defer cancel()
	for _, p := range s.providers {
		if p.Section != key {
			continue
		}
		c := make(chan answer, 1) // a provider that ignores its context answers nobody, and ends on its own
		asked, answers = append(asked, p), append(answers, c)
		go func() {
			var a answer
			defer func() {
				if v := recover(); v != nil {
					a = answer{err: fmt.Errorf("panic: %v", v)}
				}
				c <- a
			}()
			a.found, a.err = p.Read(reading, userID, now)
		}()
	}
	for i, c := range answers {
		var a answer
		select {
		case a = <-c:
		case <-reading.Done():
			select {
			case a = <-c: // it had answered by then
			default:
				a.err = reading.Err()
			}
		}
		if a.err != nil {
			if ctx.Err() == nil {
				slog.Warn("today: a source was skipped", "section", key, "source", asked[i].Name, "err", a.err)
			}
			out.Skipped = append(out.Skipped, asked[i].Name)
			a.found.Checked = "" // not all of it
		}
		out.Items = append(out.Items, a.found.Items...)
		out.Markets = append(out.Markets, a.found.Markets...)
		if a.found.Checked != "" {
			out.Checked = append(out.Checked, a.found.Checked)
		}
		if a.found.Note != nil {
			out.Notes = append(out.Notes, *a.found.Note)
		}
	}
	slices.SortStableFunc(out.Items, compare)
	if n := limits[key]; len(out.Items) > n {
		out.Items, out.More = out.Items[:n], len(out.Items)-n
	}
	return out, ctx.Err()
}

// All reads every section, at once, and answers in the page's order.
func (s *Service) All(ctx context.Context, userID string) ([]Section, error) {
	out, errs := make([]Section, len(Keys)), make([]error, len(Keys))
	var wg sync.WaitGroup
	for i, key := range Keys {
		wg.Go(func() { out[i], errs[i] = s.Section(ctx, userID, key) })
	}
	wg.Wait()
	if err := errors.Join(errs...); err != nil {
		return nil, err
	}
	return out, nil
}

// compare is the page's one order: danger, then careful, then the rest; real
// money before paper; what is closest to happening (Rank); then the newest.
func compare(a, b Item) int {
	level := func(i Item) int {
		if n := slices.Index(levels, i.Level); n >= 0 {
			return n
		}
		return len(levels)
	}
	money := func(i Item) int { return map[string]int{Real: 0, Paper: 1}[i.Account] }
	at := func(i Item) time.Time {
		if i.At == nil {
			return time.Time{}
		}
		return *i.At
	}
	return cmp.Or(cmp.Compare(level(a), level(b)), cmp.Compare(money(a), money(b)), cmp.Compare(a.Rank, b.Rank),
		at(b).Compare(at(a)), strings.Compare(a.Key, b.Key))
}

// Register mounts the page's reads behind the session check.
func Register(mux *http.ServeMux, d *app.Deps) {
	s := New(d)
	s.register(mux)
	s.registerWatch(mux)
}

func (s *Service) register(mux *http.ServeMux) {
	mux.Handle("GET /api/today", s.d.Auth.Require(http.HandlerFunc(s.all)))
	mux.Handle("GET /api/today/{section}", s.d.Auth.Require(http.HandlerFunc(s.one)))
}

func (s *Service) all(w http.ResponseWriter, r *http.Request) {
	list, err := s.All(r.Context(), httpx.UserID(r.Context()))
	if err != nil {
		app.WriteError(w, err)
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"sections": list})
}

func (s *Service) one(w http.ResponseWriter, r *http.Request) {
	section, err := s.Section(r.Context(), httpx.UserID(r.Context()), r.PathValue("section"))
	if err != nil {
		app.WriteError(w, err)
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"section": section})
}
