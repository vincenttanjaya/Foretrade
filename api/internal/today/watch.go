package today

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/vincenttanjaya/Foretrade/api/internal/app"
	"github.com/vincenttanjaya/Foretrade/api/internal/httpx"
	"github.com/vincenttanjaya/Foretrade/api/internal/market"
)

// Caps on what one user can keep.
const (
	maxLists = 10
	maxItems = 40
)

// firstList is the id that stands for the user's first list, made when there is none: the star needs no list to exist.
const firstList = "default"

// Watchlist is one named list, in the user's own order.
type Watchlist struct {
	ID    string      `json:"id"`
	Name  string      `json:"name"`
	Items []WatchItem `json:"items"`
}

// WatchItem is one followed market.
type WatchItem struct {
	Symbol string   `json:"symbol"`
	Name   string   `json:"name"`
	Note   string   `json:"note"`
	Target *float64 `json:"target"`
	// Currency is Target's, and that of a row's prices: a quote-feed stock's own, else USD.
	Currency string `json:"currency"`
}

// WatchRow is an item with its measured figures. Each is nil when it is not known.
type WatchRow struct {
	WatchItem
	Known        bool     `json:"known"` // Foretrade still has a page for the symbol
	Price        *float64 `json:"price"`
	Freshness    string   `json:"freshness"` // "" as live as the market is here | delayed | old
	Change24hPct *float64 `json:"change24hPct"`
	Change7dPct  *float64 `json:"change7dPct"`
	// FromHighPct is how far the price is from the highest daily close of 52
	// weeks, ≤ 0; HighSince is set when the history here is shorter than that.
	FromHighPct *float64  `json:"fromHighPct"`
	HighSince   *string   `json:"highSince"`
	Spark       []float64 `json:"spark"`     // the last 30 daily closes and the price
	TargetPct   *float64  `json:"targetPct"` // the move from the price to Target
}

// Watchlists is the user's lists, without prices.
func (s *Service) Watchlists(ctx context.Context, userID string) ([]Watchlist, error) {
	return readLists(ctx, s.d.DB, userID, "")
}

type querier interface {
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
}

// readLists is the user's lists, or only the one called id.
func readLists(ctx context.Context, db querier, userID, id string) ([]Watchlist, error) {
	rows, err := db.Query(ctx, `select l.id::text, l.name, i.symbol, i.note, i.target from watchlists l left join watchlist_items i on i.list_id = l.id
		where l.user_id = $1 and ($2 = '' or l.id::text = $2) order by l.place, l.id, i.place, i.symbol`, userID, id)
	if err != nil {
		return nil, err
	}
	out := []Watchlist{}
	var listID, name string
	var symbol, note *string
	var target *float64
	_, err = pgx.ForEachRow(rows, []any{&listID, &name, &symbol, &note, &target}, func() error {
		if len(out) == 0 || out[len(out)-1].ID != listID {
			out = append(out, Watchlist{ID: listID, Name: name, Items: []WatchItem{}})
		}
		if symbol != nil {
			i := WatchItem{Symbol: *symbol, Name: *symbol, Note: *note, Target: target, Currency: "USD"}
			if info, ok := market.Lookup(*symbol); ok {
				i.Name, i.Currency = info.Name, CurrencyOf(info)
			}
			l := &out[len(out)-1]
			l.Items = append(l.Items, i)
		}
		return nil
	})
	return out, err
}

// CurrencyOf is what a market's price is shown in.
func CurrencyOf(info market.AssetInfo) string {
	if info.QuoteFeed() && info.Listing != nil && info.Listing.LocalCurrency != "" {
		return info.Listing.LocalCurrency
	}
	return "USD"
}

// change runs f on one of the user's lists, one change of a user at a time, and answers with the list as it is then.
func (s *Service) change(ctx context.Context, userID, id string, f func(tx pgx.Tx, id string) error) (Watchlist, error) {
	var out Watchlist
	err := pgx.BeginFunc(ctx, s.d.DB, func(tx pgx.Tx) error {
		if err := lockUser(ctx, tx, userID); err != nil {
			return err
		}
		q := "select id::text from watchlists where user_id = $1 and id::text = $2"
		if id == firstList {
			q = "select id::text from watchlists where user_id = $1 and $2 <> '' order by place, id limit 1"
		}
		var found string
		err := tx.QueryRow(ctx, q, userID, strings.ToLower(id)).Scan(&found)
		if errors.Is(err, pgx.ErrNoRows) && id == firstList {
			found, err = addList(ctx, tx, userID, "Watchlist")
		}
		if err != nil {
			return err // ErrNoRows: none of the user's, 404
		}
		if err := f(tx, found); err != nil {
			return err
		}
		lists, err := readLists(ctx, tx, userID, found)
		if err == nil {
			out = lists[0]
		}
		return err
	})
	return out, err
}

// lockUser makes the caps hold, and places unique, when two changes come at once.
func lockUser(ctx context.Context, tx pgx.Tx, userID string) error {
	var one int
	return tx.QueryRow(ctx, "select 1 from users where id = $1 for no key update", userID).Scan(&one)
}

func addList(ctx context.Context, tx pgx.Tx, userID, name string) (id string, err error) {
	var n int
	if err := tx.QueryRow(ctx, "select count(*) from watchlists where user_id = $1", userID).Scan(&n); err != nil {
		return "", err
	}
	if n >= maxLists {
		return "", conflict("You can keep %d lists. Delete one first.", maxLists)
	}
	err = tx.QueryRow(ctx, `insert into watchlists (user_id, name, place)
		values ($1, $2, (select coalesce(max(place), 0) + 1 from watchlists where user_id = $1)) returning id::text`, userID, name).Scan(&id)
	return id, taken(err)
}

func bad(format string, args ...any) error { return &app.BadRequest{Msg: fmt.Sprintf(format, args...)} }
func conflict(format string, args ...any) error {
	return &app.Conflict{Msg: fmt.Sprintf(format, args...)}
}

// taken words a second list of the same name.
func taken(err error) error {
	var pg *pgconn.PgError
	if errors.As(err, &pg) && pg.ConstraintName == "watchlists_name" {
		return conflict("You already have a list with this name.")
	}
	return err
}

func listName(name string) (string, error) {
	name = strings.Join(strings.Fields(name), " ")
	if n := utf8.RuneCountInString(name); n == 0 || n > 40 {
		return "", bad("A list's name has 1 to 40 characters.")
	}
	return name, nil
}

// AddList makes a list called name.
func (s *Service) AddList(ctx context.Context, userID, name string) (Watchlist, error) {
	name, err := listName(name)
	if err != nil {
		return Watchlist{}, err
	}
	out := Watchlist{Name: name, Items: []WatchItem{}}
	return out, pgx.BeginFunc(ctx, s.d.DB, func(tx pgx.Tx) (err error) {
		if err = lockUser(ctx, tx, userID); err == nil {
			out.ID, err = addList(ctx, tx, userID, name)
		}
		return err
	})
}

// WatchSeen is how a market stood on a list when a change to it was drafted.
type WatchSeen struct {
	Listed bool     `json:"listed"` // false: it was not on the list
	Note   string   `json:"note"`
	Target *float64 `json:"target"`
}

func (a WatchSeen) same(b WatchSeen) bool {
	return a.Listed == b.Listed && a.Note == b.Note && (a.Target == nil) == (b.Target == nil) && (a.Target == nil || *a.Target == *b.Target)
}

// Watch puts symbol at the end of a list ("default": the first), or changes it there. A nil note or target stays as it is; a target of 0 is taken off.
func (s *Service) Watch(ctx context.Context, userID, listID, symbol string, note *string, target *float64) (Watchlist, error) {
	return s.watchIf(ctx, userID, listID, symbol, note, target, nil)
}

// watchIf is Watch for a change drafted earlier: with expect it applies only
// while the market stands on the list as it did then, so an old card can't
// undo what the user wrote since. One that already reads as asked is left be.
func (s *Service) watchIf(ctx context.Context, userID, listID, symbol string, note *string, target *float64, expect *WatchSeen) (Watchlist, error) {
	info, ok := market.Lookup(symbol)
	switch {
	case !ok:
		return Watchlist{}, bad("Foretrade has no market called %q.", clip(symbol, 20))
	case note != nil && utf8.RuneCountInString(strings.TrimSpace(*note)) > 200:
		return Watchlist{}, bad("A note has at most 200 characters.")
	case target != nil && !(*target >= 0 && *target <= 1e12):
		return Watchlist{}, bad("A target is a price above 0.")
	}
	if note != nil {
		note = new(strings.TrimSpace(*note))
	}
	return s.change(ctx, userID, listID, func(tx pgx.Tx, id string) error {
		if expect != nil {
			now := WatchSeen{Listed: true}
			err := tx.QueryRow(ctx, "select note, target from watchlist_items where list_id = $1 and symbol = $2", id, info.Symbol).Scan(&now.Note, &now.Target)
			if errors.Is(err, pgx.ErrNoRows) {
				now.Listed, err = false, nil
			}
			if err != nil {
				return err
			}
			if now.Listed && (note == nil || *note == now.Note) && (target == nil || now.Target == nil && *target == 0 || now.Target != nil && *target == *now.Target) {
				return nil
			}
			if !now.same(*expect) {
				return conflict("This entry on your list changed after the card was made. Ask again for a fresh one.")
			}
		}
		var others int
		if err := tx.QueryRow(ctx, "select count(*) from watchlist_items where list_id = $1 and symbol <> $2", id, info.Symbol).Scan(&others); err != nil {
			return err
		}
		if others >= maxItems {
			return conflict("A list holds %d markets. Take one off first.", maxItems)
		}
		_, err := tx.Exec(ctx, `insert into watchlist_items as i (list_id, symbol, place, note, target)
			values ($1, $2, (select coalesce(max(place), 0) + 1 from watchlist_items where list_id = $1), coalesce($3, ''), nullif($4::float8, 0))
			on conflict (list_id, symbol) do update set note = coalesce($3, i.note), target = case when $4::float8 is null then i.target else nullif($4::float8, 0) end`,
			id, info.Symbol, note, target)
		return err
	})
}

// Unwatch takes symbol off a list. One that is not on it changes nothing.
func (s *Service) Unwatch(ctx context.Context, userID, listID, symbol string) (Watchlist, error) {
	if info, ok := market.Lookup(symbol); ok { // one that is gone is taken off by the name it has here
		symbol = info.Symbol
	}
	return s.change(ctx, userID, listID, func(tx pgx.Tx, id string) error {
		_, err := tx.Exec(ctx, "delete from watchlist_items where list_id = $1 and symbol = $2", id, symbol)
		return err
	})
}

// edit renames a list and puts its markets in order, whichever is given.
func (s *Service) edit(ctx context.Context, userID, listID string, name *string, order []string) (Watchlist, error) {
	if name != nil {
		clean, err := listName(*name)
		if err != nil {
			return Watchlist{}, err
		}
		name = &clean
	}
	return s.change(ctx, userID, listID, func(tx pgx.Tx, id string) error {
		if name != nil {
			if _, err := tx.Exec(ctx, "update watchlists set name = $2 where id = $1", id, *name); err != nil {
				return taken(err)
			}
		}
		if order == nil {
			return nil
		}
		lists, err := readLists(ctx, tx, userID, id)
		if err != nil {
			return err
		}
		have := make([]string, len(lists[0].Items))
		for i, x := range lists[0].Items {
			have[i] = x.Symbol
		}
		want := slices.Clone(order)
		slices.Sort(have)
		slices.Sort(want)
		if !slices.Equal(have, want) {
			return conflict("This list changed elsewhere. Look at it again, then put it in order.")
		}
		_, err = tx.Exec(ctx, `update watchlist_items i set place = o.n from unnest($2::text[]) with ordinality o (symbol, n) where i.list_id = $1 and i.symbol = o.symbol`, id, order)
		return err
	})
}

// history is what a market's daily closes say, kept for a while: it changes once a day.
type history struct {
	at       time.Time
	failed   bool
	currency string
	week     float64 // the close a week ago, 0 when there is none
	high     float64 // the highest close of 52 weeks
	since    string  // its first day, when that is less than 52 weeks ago
	closes   []float64
}

const (
	historyTTL   = 30 * time.Minute
	historyRetry = 2 * time.Minute
	historyReads = 12 // at once, and for one request: the rest waits for the next
	sparkDays    = 30
)

// WatchRows is the figures of a list's markets, in its order. more: some are not read yet, and the next call has them.
func (s *Service) WatchRows(ctx context.Context, userID, listID string) (rows []WatchRow, more bool, err error) {
	lists, err := readLists(ctx, s.d.DB, userID, strings.ToLower(listID))
	if err != nil {
		return nil, false, err
	}
	if listID == "" || len(lists) == 0 {
		return nil, false, app.ErrNotFound
	}
	items := lists[0].Items
	symbols := make([]string, len(items))
	for i, x := range items {
		symbols[i] = x.Symbol
	}
	var wg sync.WaitGroup
	var assets map[string]market.Asset
	var past map[string]history
	wg.Go(func() { assets = s.prices(ctx, symbols) })
	wg.Go(func() { past, more = s.histories(ctx, symbols) })
	wg.Wait()
	rows = make([]WatchRow, len(items))
	for i, x := range items {
		rows[i] = watchRow(x, assets[x.Symbol], past[x.Symbol])
		_, rows[i].Known = market.Lookup(x.Symbol)
	}
	return rows, more, ctx.Err()
}

// prices is the markets' newest quotes, those of quote feeds read again when they are old.
func (s *Service) prices(ctx context.Context, symbols []string) map[string]market.Asset {
	ctx, cancel := context.WithTimeout(ctx, s.timeout)
	defer cancel()
	s.d.Market.Touch(symbols...) // read every minute while someone looks
	out := map[string]market.Asset{}
	all, err := s.d.Market.Assets(ctx)
	for _, a := range all {
		out[a.Symbol] = a
	}
	var again []string
	for _, sym := range symbols {
		if info, ok := market.Lookup(sym); ok && info.QuoteFeed() {
			if a, read := out[sym]; !read || a.Halted {
				again = append(again, sym)
			}
		}
	}
	if len(again) > 0 {
		fresh, e := s.d.Market.FillAssets(ctx, again)
		err = errors.Join(err, e)
		for _, a := range fresh {
			out[a.Symbol] = a
		}
	}
	if err != nil && ctx.Err() == nil {
		slog.Warn("watchlist: prices are not complete", "err", err)
	}
	return out
}

// histories is what is known of each market's last year. It reads those it has not, or not lately, up to historyReads.
func (s *Service) histories(ctx context.Context, symbols []string) (out map[string]history, more bool) {
	now := s.clock()
	out = map[string]history{}
	var due []string
	s.mu.Lock()
	for _, sym := range symbols {
		h, ok := s.past[sym]
		if ok {
			out[sym] = h
		}
		ttl := historyTTL
		if h.failed {
			ttl = historyRetry
		}
		if _, known := market.Lookup(sym); known && (!ok || now.Sub(h.at) >= ttl) {
			due = append(due, sym)
		}
	}
	s.mu.Unlock()
	if len(due) > historyReads {
		for _, sym := range due[historyReads:] {
			_, old := out[sym]
			more = more || !old
		}
		due = due[:historyReads]
	}
	asked := ctx
	ctx, cancel := context.WithTimeout(ctx, s.timeout)
	defer cancel()
	read := make([]history, len(due))
	var wg sync.WaitGroup
	for i, sym := range due {
		wg.Go(func() {
			h, err := s.history(ctx, sym, now)
			if err != nil {
				if ctx.Err() == nil {
					slog.Warn("watchlist: no daily history", "symbol", sym, "err", err)
				}
				h = out[sym] // what was known stands
				h.at, h.failed = now, true
			}
			read[i] = h
		})
	}
	wg.Wait()
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.past == nil {
		s.past = map[string]history{}
	}
	for i, sym := range due {
		if read[i].failed && asked.Err() != nil {
			continue // the user left: that says nothing about the market
		}
		s.past[sym], out[sym] = read[i], read[i] // at most one row for each of Foretrade's markets
	}
	return out, more
}

// history reads a market's daily closes: a quote feed's in its own currency, else those of what is traded here.
func (s *Service) history(ctx context.Context, symbol string, now time.Time) (history, error) {
	info, _ := market.Lookup(symbol)
	if info.QuoteFeed() {
		d, err := s.d.Market.DailyHistory(ctx, symbol)
		return summary(d.Closes, d.Currency, now), err
	}
	bars, err := s.d.Market.Candles(ctx, symbol, "1d", 370)
	closes := make([]market.DayClose, len(bars))
	for i, b := range bars {
		closes[i] = market.DayClose{T: time.Unix(b.T, 0).UTC(), C: b.C}
	}
	return summary(closes, "USD", now), err
}

// summary measures daily closes, oldest first.
func summary(closes []market.DayClose, currency string, now time.Time) history {
	h := history{at: now, currency: currency}
	today := now.UTC().Truncate(day)
	if len(closes) > 0 && today.Sub(closes[0].T) < 358*day {
		h.since = closes[0].T.Format(time.DateOnly)
	}
	for _, c := range closes {
		age := today.Sub(c.T.Truncate(day))
		if age > 365*day || !(c.C > 0) {
			continue
		}
		h.high = max(h.high, c.C)
		if age >= 7*day && age <= 17*day { // a long holiday may have no closer one
			h.week = c.C
		}
		h.closes = append(h.closes, c.C)
	}
	h.closes = slices.Clone(h.closes[max(len(h.closes)-sparkDays, 0):])
	return h
}

func watchRow(i WatchItem, a market.Asset, h history) WatchRow {
	r := WatchRow{WatchItem: i, Spark: []float64{}}
	price, currency := a.Price, "USD"
	if q := a.QuoteFeed; q != nil {
		price, currency = q.LocalPrice, q.Currency
		if q.Class == "delayed" {
			r.Freshness = "delayed"
		}
	}
	if !(price > 0) || math.IsInf(price, 0) {
		return r
	}
	if currency != i.Currency { // the feed prices it in another one than it was set in
		r.Currency, r.Target = currency, nil
	}
	r.Price, r.Change24hPct = &price, &a.Change24hPct
	if a.Halted {
		r.Freshness, r.Change24hPct = "old", nil
	}
	if r.Target != nil {
		r.TargetPct = new((*r.Target/price - 1) * 100)
	}
	if h.currency != currency || h.high == 0 {
		return r
	}
	r.FromHighPct = new((price/max(h.high, price) - 1) * 100)
	if h.since != "" {
		r.HighSince = &h.since
	}
	if h.week > 0 {
		r.Change7dPct = new((price/h.week - 1) * 100)
	}
	r.Spark = append(slices.Clone(h.closes), price)
	return r
}

func (s *Service) registerWatch(mux *http.ServeMux) {
	for route, f := range map[string]http.HandlerFunc{
		"GET /api/watchlists":                        s.getLists,
		"POST /api/watchlists":                       s.postList,
		"PATCH /api/watchlists/{id}":                 s.patchList,
		"DELETE /api/watchlists/{id}":                s.deleteList,
		"GET /api/watchlists/{id}/rows":              s.getRows,
		"PUT /api/watchlists/{id}/items/{symbol}":    s.putItem,
		"DELETE /api/watchlists/{id}/items/{symbol}": s.deleteItem,
	} {
		mux.Handle(route, s.d.Auth.Require(f))
	}
}

func (s *Service) getLists(w http.ResponseWriter, r *http.Request) {
	lists, err := s.Watchlists(r.Context(), httpx.UserID(r.Context()))
	reply(w, http.StatusOK, "lists", lists, err)
}

func (s *Service) getRows(w http.ResponseWriter, r *http.Request) {
	rows, more, err := s.WatchRows(r.Context(), httpx.UserID(r.Context()), r.PathValue("id"))
	if err != nil {
		app.WriteError(w, err)
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"rows": rows, "more": more})
}

func (s *Service) postList(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Name string `json:"name"`
	}
	if err := httpx.Decode(w, r, &req); err != nil {
		httpx.Error(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	list, err := s.AddList(r.Context(), httpx.UserID(r.Context()), req.Name)
	reply(w, http.StatusCreated, "list", list, err)
}

func (s *Service) patchList(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Name  *string  `json:"name"`
		Order []string `json:"order"`
	}
	if err := httpx.Decode(w, r, &req); err != nil {
		httpx.Error(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	list, err := s.edit(r.Context(), httpx.UserID(r.Context()), r.PathValue("id"), req.Name, req.Order)
	reply(w, http.StatusOK, "list", list, err)
}

func (s *Service) deleteList(w http.ResponseWriter, r *http.Request) {
	tag, err := s.d.DB.Exec(r.Context(), "delete from watchlists where user_id = $1 and id::text = $2", httpx.UserID(r.Context()), strings.ToLower(r.PathValue("id")))
	if err == nil && tag.RowsAffected() == 0 {
		err = app.ErrNotFound
	}
	if err != nil {
		app.WriteError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Service) putItem(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Note   *string    `json:"note"`
		Target clearable  `json:"target"`
		Expect *WatchSeen `json:"expect"`
	}
	if err := httpx.Decode(w, r, &req); err != nil {
		httpx.Error(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	if v := req.Target.v; v != nil && *v <= 0 && !req.Target.null {
		app.WriteError(w, bad("A target is a price above 0."))
		return
	}
	list, err := s.watchIf(r.Context(), httpx.UserID(r.Context()), r.PathValue("id"), r.PathValue("symbol"), req.Note, req.Target.v, req.Expect)
	reply(w, http.StatusOK, "list", list, err)
}

func (s *Service) deleteItem(w http.ResponseWriter, r *http.Request) {
	list, err := s.Unwatch(r.Context(), httpx.UserID(r.Context()), r.PathValue("id"), r.PathValue("symbol"))
	reply(w, http.StatusOK, "list", list, err)
}

// clearable tells null, which clears (0), from a field left out (nil).
type clearable struct {
	v    *float64
	null bool
}

func (c *clearable) UnmarshalJSON(b []byte) error {
	if c.null = bytes.Equal(b, []byte("null")); c.null {
		c.v = new(0.0)
		return nil
	}
	return json.Unmarshal(b, &c.v)
}

func reply(w http.ResponseWriter, status int, key string, v any, err error) {
	if err != nil {
		app.WriteError(w, err)
		return
	}
	httpx.JSON(w, status, map[string]any{key: v})
}
