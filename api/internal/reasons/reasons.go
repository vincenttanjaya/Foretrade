// Package reasons answers "is my reason still true?": the "My reasons" tab of
// the ideas (contract "My reasons"). A user writes why they hold or want a
// market; Foretrade keeps the figures of that moment (internal/value) and what
// the user said would prove them wrong, then holds both against today's. The
// answer comes from the rules in judge.go, never from a model. A daily check
// (job.go) tells the bell once when a condition breaks or the review date
// comes, and an AI paragraph on request (note.go) may only explain the change
// in the numbers worked out here. It never trades.
//
// Go API, for Today and the chat:
//
//	New(d *app.Deps) *Service                                  cheap: make one where it is needed
//	(*Service).List(ctx, userID, Query) (Page, error)          open or closed, each with its state
//	(*Service).Get(ctx, userID, id) (Reason, error)            one with every figure then and now
//	(*Service).Waiting(ctx, userID) (list []Waiting, open int, err error)
//	    broken or due and not looked at since; one cheap query, as of the last daily check
package reasons

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/vincenttanjaya/Foretrade/api/internal/app"
	"github.com/vincenttanjaya/Foretrade/api/internal/httpx"
	"github.com/vincenttanjaya/Foretrade/api/internal/market"
	"github.com/vincenttanjaya/Foretrade/api/internal/usage"
	"github.com/vincenttanjaya/Foretrade/api/internal/value"
)

const (
	maxOpen       = 50
	maxAll        = 1000
	maxWords      = 2000 // code points
	maxConditions = 8
	maxAhead      = 3 * 366 // days a date may lie ahead
	pageSize      = 50
)

type Service struct {
	d     *app.Deps
	clock func() time.Time // tests
	look  func(ctx context.Context, symbol string) (subject, error)
}

func New(d *app.Deps) *Service {
	s := &Service{d: d, clock: time.Now}
	s.look = s.subject
	return s
}

func (s *Service) now() time.Time { return s.clock().UTC() }

// Reason is one saved reason and how it stands. In a list, Check has its price
// only and Words may be all there is to read of it.
type Reason struct {
	ID         string     `json:"id"`
	Symbol     string     `json:"symbol"`
	Name       string     `json:"name"`
	Known      bool       `json:"known"` // Foretrade still has this market
	Company    bool       `json:"company"`
	Side       string     `json:"side"`
	Origin     string     `json:"origin"`
	Words      string     `json:"words"`
	SavedAt    time.Time  `json:"savedAt"`
	ReviewOn   string     `json:"reviewOn"`
	ReviewedAt *time.Time `json:"reviewedAt"`
	Due        bool       `json:"due"` // the review date has come
	ClosedAt   *time.Time `json:"closedAt"`
	Outcome    string     `json:"outcome"`
	Happened   string     `json:"happened"`
	Check      Result     `json:"check"` // of today; of the day it was closed once it is
	Note       *Note      `json:"note"`
	NoteCost   int        `json:"noteCost"`
	CanNote    bool       `json:"canNote"`
}

// row is a reason as stored.
type row struct {
	ID, UserID, Symbol, Side, Origin, Words string
	Kept                                    value.Basis
	Conditions                              []Condition
	SavedAt                                 time.Time
	ReviewOn                                time.Time
	ReviewedAt, CheckedAt, BrokenAt         *time.Time
	ReviewTold                              *time.Time
	ClosedAt                                *time.Time
	Outcome, Happened                       string
	Closing                                 *Result
	NoteStatus, NoteText                    string
	NoteAt                                  *time.Time
}

const columns = `id::text, user_id::text, symbol, side, origin, words, kept, conditions, saved_at, review_on, reviewed_at, checked_at, broken_at,
	review_told, closed_at, outcome, happened, closing, note_status, note_text, note_at`

func scan(r pgx.CollectableRow) (x row, err error) {
	err = r.Scan(&x.ID, &x.UserID, &x.Symbol, &x.Side, &x.Origin, &x.Words, &x.Kept, &x.Conditions, &x.SavedAt, &x.ReviewOn, &x.ReviewedAt, &x.CheckedAt,
		&x.BrokenAt, &x.ReviewTold, &x.ClosedAt, &x.Outcome, &x.Happened, &x.Closing, &x.NoteStatus, &x.NoteText, &x.NoteAt)
	return x, err
}

func (s *Service) load(ctx context.Context, userID, id string) (row, error) {
	rows, _ := s.d.DB.Query(ctx, "select "+columns+" from reasons where user_id = $1 and id::text = $2", userID, strings.ToLower(id))
	return pgx.CollectExactlyOneRow(rows, scan)
}

// subject is what a reason is about, now.
type subject struct {
	symbol, name string
	gone         bool // Foretrade no longer has this market
	present
}

// company is the stock behind a symbol: a reason on NVDA@BINANCE is about NVDA.
func company(symbol string) (market.AssetInfo, bool) {
	a, ok := market.Lookup(symbol)
	if !ok {
		return a, false
	}
	if f, ok := market.FuturesOf(a.Symbol); ok && f.Of() != "" {
		return market.Lookup(f.Of())
	}
	return a, true
}

// subject reads a company from the ideas' measurements (its last close), and
// anything else, which reports no accounts, from its market's price.
// app.ErrNotFound for a symbol Foretrade does not know.
//
// ponytail: a fund's split is not known here, so its price then and its line
// stay on the old shares. Read its splits like a company's when that comes up.
func (s *Service) subject(ctx context.Context, symbol string) (subject, error) {
	a, ok := company(symbol)
	if !ok {
		return subject{symbol: symbol, name: symbol}, app.ErrNotFound
	}
	c, err := value.Of(s.d).Company(ctx, a.Symbol)
	if err == nil {
		return subject{symbol: c.Symbol, name: c.Name, present: present{true, c.Basis, c.Again, c.Split}}, nil
	}
	if !errors.Is(err, app.ErrNotFound) {
		return subject{symbol: a.Symbol, name: a.Name}, err
	}
	out := subject{symbol: a.Symbol, name: a.Name, present: present{basis: value.Basis{Currency: "USD", Trap: []value.Warning{}}}}
	f := value.Figure{Key: value.FigPrice, Label: "Price", Unit: "USD", Why: "Its market could not be read just now."}
	q, err := s.d.Market.Quote(ctx, a.Symbol)
	switch {
	case err != nil:
		if ctx.Err() != nil {
			return out, ctx.Err()
		}
	case q.Halted || !(q.Price > 0):
		f.Why = "It is not trading now, so its last price says little."
	default:
		v := q.Price
		f.To = day(s.now())
		if q.QuoteFeed != nil {
			v, f.Unit, f.To = q.QuoteFeed.LocalPrice, q.QuoteFeed.Currency, day(q.QuoteFeed.AsOf)
		}
		f.Value, f.Text, f.Source, f.Why = &v, value.Say(value.FigPrice, f.Unit, v), a.VenueName(), ""
		out.basis.PriceDate = f.To
	}
	out.basis.Currency, out.basis.Figures = f.Unit, []value.Figure{f}
	return out, nil
}

// view is a stored reason held against now. subjects saves reading one twice.
func (s *Service) view(ctx context.Context, x row, subjects map[string]subject) (Reason, error) {
	r := Reason{ID: x.ID, Symbol: x.Symbol, Name: x.Symbol, Known: true, Side: x.Side, Origin: x.Origin, Words: x.Words, SavedAt: x.SavedAt, ReviewOn: day(x.ReviewOn),
		ReviewedAt: x.ReviewedAt, ClosedAt: x.ClosedAt, Outcome: x.Outcome, Happened: x.Happened, Note: x.note(), NoteCost: usage.CostReason, CanNote: !s.noAI()}
	if x.Closing != nil {
		r.Check = *x.Closing
		a, ok := market.Lookup(x.Symbol)
		r.Known, r.Name, r.Company = ok, cmp.Or(a.Name, x.Symbol), len(r.Check.Answers) > 0
		return r, nil
	}
	sub, ok := subjects[x.Symbol]
	if !ok {
		var err error
		if sub, err = s.look(ctx, x.Symbol); err != nil && !errors.Is(err, app.ErrNotFound) {
			return r, err
		} else if err != nil {
			sub.company = len(x.Kept.Figures) > 1 // it had accounts: they are missing now, not "never had"
			sub.basis.Figures = []value.Figure{{Key: value.FigPrice, Label: "Price", Why: "Foretrade no longer has this market."}}
		}
		subjects[x.Symbol] = sub
	}
	_, r.Known = market.Lookup(x.Symbol)
	r.Name, r.Company = sub.name, sub.company
	r.Due = r.ReviewOn <= day(s.now())
	r.Check = judge(x.Kept, day(x.SavedAt), x.Side, x.Conditions, sub.present, s.now())
	return r, nil
}

// Query picks a page of reasons.
type Query struct {
	Closed bool
	Symbol string // "" any
	Offset int
}

// Page is a list of reasons: the open ones worst state first, the closed ones newest first.
type Page struct {
	Reasons []Reason       `json:"reasons"`
	Open    int            `json:"open"`   // of every symbol
	Closed  int            `json:"closed"` // the same
	More    bool           `json:"more"`
	Record  map[string]int `json:"record"` // closed ones by outcome
}

var order = map[string]int{Broken: 0, Weakening: 1, CantTell: 2, StillTrue: 3}

func (s *Service) List(ctx context.Context, userID string, q Query) (Page, error) {
	out := Page{Reasons: []Reason{}, Record: map[string]int{"right": 0, "partly": 0, "wrong": 0, "unclear": 0}}
	rows, err := s.d.DB.Query(ctx, "select outcome, count(*) from reasons where user_id = $1 group by outcome", userID)
	if err != nil {
		return out, err
	}
	var outcome string
	var n int
	if _, err := pgx.ForEachRow(rows, []any{&outcome, &n}, func() error {
		if outcome == "" {
			out.Open = n
			return nil
		}
		out.Record[outcome], out.Closed = n, out.Closed+n
		return nil
	}); err != nil {
		return out, err
	}
	if a, ok := company(q.Symbol); ok {
		q.Symbol = a.Symbol
	}
	// At most maxOpen are open, so those always fit one page.
	rows, _ = s.d.DB.Query(ctx, "select "+columns+` from reasons where user_id = $1 and (closed_at is not null) = $2 and ($3 = '' or symbol = $3)
		order by coalesce(closed_at, saved_at) desc, id limit $4 offset $5`, userID, q.Closed, q.Symbol, pageSize+1, q.Offset)
	list, err := pgx.CollectRows(rows, scan)
	if err != nil {
		return out, err
	}
	if out.More = len(list) > pageSize; out.More {
		list = list[:pageSize]
	}
	subjects := map[string]subject{}
	for _, x := range list {
		r, err := s.view(ctx, x, subjects)
		if err != nil {
			return out, err
		}
		r.Check.Facts = slices.DeleteFunc(r.Check.Facts, func(f Fact) bool { return f.Key != value.FigPrice })
		r.Check.Signs, r.Check.Answers = []Sign{}, []Answer{}
		out.Reasons = append(out.Reasons, r)
	}
	if !q.Closed {
		slices.SortStableFunc(out.Reasons, func(a, b Reason) int {
			due := func(r Reason) int {
				if r.Due {
					return 0
				}
				return 1
			}
			return cmp.Or(cmp.Compare(order[a.Check.State], order[b.Check.State]), cmp.Compare(due(a), due(b)))
		})
	}
	return out, nil
}

func (s *Service) Get(ctx context.Context, userID, id string) (Reason, error) {
	x, err := s.load(ctx, userID, id)
	if err != nil {
		return Reason{}, err
	}
	return s.view(ctx, x, map[string]subject{})
}

// Waiting is a reason that asks for the user: a condition broke or the review
// date came, and they have not looked at it since.
type Waiting struct {
	ID, Symbol string
	Broken     []string // what broke
	At         time.Time
	Due        bool
}

func (s *Service) Waiting(ctx context.Context, userID string) (list []Waiting, open int, err error) {
	rows, _ := s.d.DB.Query(ctx, "select "+columns+" from reasons where user_id = $1 and closed_at is null order by saved_at desc limit $2", userID, maxOpen)
	all, err := pgx.CollectRows(rows, scan)
	if err != nil {
		return nil, 0, err
	}
	today := day(s.now())
	for _, x := range all {
		w := Waiting{ID: x.ID, Symbol: x.Symbol, At: x.ReviewOn, Due: day(x.ReviewOn) <= today}
		if x.BrokenAt != nil && (x.ReviewedAt == nil || x.BrokenAt.After(*x.ReviewedAt)) {
			w.At = *x.BrokenAt
			for _, c := range x.Conditions {
				if c.BrokenOn != "" {
					w.Broken = append(w.Broken, c.Label)
				}
			}
		}
		if w.Due || len(w.Broken) > 0 {
			list = append(list, w)
		}
	}
	return list, len(all), nil
}

// Register mounts the routes behind the session check.
func Register(mux *http.ServeMux, d *app.Deps) { New(d).Register(mux) }

func (s *Service) Register(mux *http.ServeMux) {
	auth := func(f http.HandlerFunc) http.Handler { return s.d.Auth.Require(f) }
	mux.Handle("GET /api/reasons", auth(s.handleList))
	mux.Handle("POST /api/reasons", auth(s.handleSave))
	mux.Handle("GET /api/reasons/choices", auth(s.handleChoices))
	mux.Handle("GET /api/reasons/{id}", auth(s.handleGet))
	mux.Handle("DELETE /api/reasons/{id}", auth(s.handleDelete))
	mux.Handle("POST /api/reasons/{id}/review", auth(s.handleReview))
	mux.Handle("POST /api/reasons/{id}/close", auth(s.handleClose))
	mux.Handle("POST /api/reasons/{id}/note", auth(s.handleNote))
}

func (s *Service) handleList(w http.ResponseWriter, r *http.Request) {
	q := Query{Symbol: strings.TrimSpace(r.URL.Query().Get("symbol"))}
	switch r.URL.Query().Get("show") {
	case "", "open":
	case "closed":
		q.Closed = true
	default:
		app.WriteError(w, &app.BadRequest{Msg: "show must be open or closed."})
		return
	}
	if v := r.URL.Query().Get("offset"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 0 || n > maxAll {
			app.WriteError(w, &app.BadRequest{Msg: "offset must be a whole number from 0."})
			return
		}
		q.Offset = n
	}
	p, err := s.List(r.Context(), httpx.UserID(r.Context()), q)
	if err != nil {
		app.WriteError(w, err)
		return
	}
	httpx.JSON(w, http.StatusOK, p)
}

func (s *Service) handleGet(w http.ResponseWriter, r *http.Request) {
	s.answer(w, r, http.StatusOK, r.PathValue("id"))
}

func (s *Service) answer(w http.ResponseWriter, r *http.Request, status int, id string) {
	v, err := s.Get(r.Context(), httpx.UserID(r.Context()), id)
	if err != nil {
		app.WriteError(w, err)
		return
	}
	httpx.JSON(w, status, map[string]any{"reason": v})
}

// Draft is a reason as it is sent.
type Draft struct {
	Symbol     string      `json:"symbol"`
	Side       string      `json:"side"`   // "" → long
	Origin     string      `json:"origin"` // "" → free
	Words      string      `json:"words"`
	ReviewOn   string      `json:"reviewOn"`
	Conditions []Condition `json:"conditions"` // kind and value, key or date
}

func (s *Service) handleSave(w http.ResponseWriter, r *http.Request) {
	var in Draft
	if err := httpx.Decode(w, r, &in); err != nil {
		httpx.Error(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	id, err := s.save(r.Context(), httpx.UserID(r.Context()), in)
	if err != nil {
		app.WriteError(w, err)
		return
	}
	s.answer(w, r, http.StatusCreated, id)
}

func bad(format string, a ...any) error { return &app.BadRequest{Msg: fmt.Sprintf(format, a...)} }

// words trims a text the user wrote and holds it to its limit.
func words(text, name string) (string, error) {
	text = strings.TrimSpace(text)
	if len([]rune(text)) > maxWords {
		return "", bad("%s can have at most %d characters.", name, maxWords)
	}
	return text, nil
}

// ahead reads a date that must lie after today.
func (s *Service) ahead(date, name string) (time.Time, error) {
	t, err := time.Parse(time.DateOnly, date)
	if err != nil {
		return t, bad("%s must be a date like 2027-06-30.", name)
	}
	if d := day(t); d <= day(s.now()) || d > day(s.now().AddDate(0, 0, maxAhead)) {
		return t, bad("%s must be after today, and within three years.", name)
	}
	return t, nil
}

func (s *Service) save(ctx context.Context, userID string, in Draft) (string, error) {
	in.Side, in.Origin = cmp.Or(in.Side, Long), cmp.Or(in.Origin, "free")
	if in.Side != Long && in.Side != Short {
		return "", bad("side must be long or short.")
	}
	if !slices.Contains([]string{"idea", "paper", "real", "free"}, in.Origin) {
		return "", bad("origin must be idea, paper, real or free.")
	}
	text, err := words(in.Words, "Your reason")
	if err != nil {
		return "", err
	}
	if text == "" {
		return "", bad("Write your reason first.")
	}
	review, err := s.ahead(in.ReviewOn, "The review date")
	if err != nil {
		return "", err
	}
	sub, err := s.look(ctx, in.Symbol)
	if errors.Is(err, app.ErrNotFound) {
		return "", bad("Foretrade does not know %q.", clip(strings.TrimSpace(in.Symbol), 40))
	}
	if err != nil {
		return "", err
	}
	conds, err := s.conditions(in, sub)
	if err != nil {
		return "", err
	}
	// The user's row is locked, so two saves at once cannot pass the limits together.
	var id string
	err = pgx.BeginFunc(ctx, s.d.DB, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, "select 1 from users where id = $1 for update", userID); err != nil {
			return err
		}
		var open, all int
		if err := tx.QueryRow(ctx, "select count(*) filter (where closed_at is null), count(*) from reasons where user_id = $1", userID).Scan(&open, &all); err != nil {
			return err
		}
		if open >= maxOpen {
			return &app.Conflict{Msg: fmt.Sprintf("You have %d open reasons, the most Foretrade keeps. Close one first.", maxOpen)}
		}
		if all >= maxAll {
			return &app.Conflict{Msg: fmt.Sprintf("You have %d reasons, the most Foretrade keeps. Delete an old one first.", maxAll)}
		}
		return tx.QueryRow(ctx, `insert into reasons (user_id, symbol, side, origin, words, kept, conditions, saved_at, review_on)
			values ($1, $2, $3, $4, $5, $6, $7, $8, $9) returning id::text`,
			userID, sub.symbol, in.Side, in.Origin, text, sub.basis, conds, s.now(), review).Scan(&id)
	})
	return id, err
}

func (s *Service) handleDelete(w http.ResponseWriter, r *http.Request) {
	// A note being written keeps its row until it has settled its credits.
	tag, err := s.d.DB.Exec(r.Context(), "delete from reasons where user_id = $1 and id::text = $2 and note_status <> 'running'",
		httpx.UserID(r.Context()), strings.ToLower(r.PathValue("id")))
	if err == nil && tag.RowsAffected() == 0 {
		if _, err = s.load(r.Context(), httpx.UserID(r.Context()), r.PathValue("id")); err == nil {
			err = &app.Conflict{Msg: "The AI is writing about this one. Try again in a minute."}
		}
	}
	if err != nil {
		app.WriteError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// handleReview says "I looked at it, ask me again on …". It changes nothing
// about the reason: what broke stays broken.
func (s *Service) handleReview(w http.ResponseWriter, r *http.Request) {
	var in struct {
		ReviewOn string `json:"reviewOn"`
	}
	if err := httpx.Decode(w, r, &in); err != nil {
		httpx.Error(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	on, err := s.ahead(in.ReviewOn, "The next review date")
	if err != nil {
		app.WriteError(w, err)
		return
	}
	if err := s.change(r, "update reasons set review_on = $3, reviewed_at = $4 where user_id = $1 and id::text = $2 and closed_at is null", on, s.now()); err != nil {
		app.WriteError(w, err)
		return
	}
	s.answer(w, r, http.StatusOK, r.PathValue("id"))
}

// change runs one update of the caller's open reason: $1 the user, $2 the id.
func (s *Service) change(r *http.Request, sql string, args ...any) error {
	user, id := httpx.UserID(r.Context()), strings.ToLower(r.PathValue("id"))
	tag, err := s.d.DB.Exec(r.Context(), sql, append([]any{user, id}, args...)...)
	if err != nil || tag.RowsAffected() > 0 {
		return err
	}
	if _, err := s.load(r.Context(), user, id); err != nil {
		return err
	}
	return &app.Conflict{Msg: "This reason is closed."}
}

func (s *Service) handleClose(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Outcome  string `json:"outcome"`
		Happened string `json:"happened"`
	}
	if err := httpx.Decode(w, r, &in); err != nil {
		httpx.Error(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	text, err := words(in.Happened, "What happened")
	if err == nil && !slices.Contains([]string{"right", "partly", "wrong", "unclear"}, in.Outcome) {
		err = bad("outcome must be right, partly, wrong or unclear.")
	}
	var v Reason
	if err == nil {
		v, err = s.Get(r.Context(), httpx.UserID(r.Context()), r.PathValue("id"))
	}
	if err == nil {
		err = s.change(r, `update reasons set closed_at = $3, outcome = $4, happened = $5, closing = $6
			where user_id = $1 and id::text = $2 and closed_at is null`, s.now(), in.Outcome, text, v.Check)
	}
	if err != nil {
		app.WriteError(w, err)
		return
	}
	s.answer(w, r, http.StatusOK, r.PathValue("id"))
}

func clip(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n-1]) + "…"
	}
	return s
}
