package venues

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/vincenttanjaya/Foretrade/api/internal/bell"
	"github.com/vincenttanjaya/Foretrade/api/internal/live"
	"github.com/vincenttanjaya/Foretrade/api/internal/paper"
)

// Bell kinds of the terms watch.
const (
	kindHeld    = "exchange_position" // about something the user holds
	kindWatched = "exchange_watched"
)

const (
	tellPatience = 30 * time.Minute // how long a notice waits for a price to compute its numbers with
	tellMost     = 24 * time.Hour   // after that a change nobody could be told of is let go, and logged
)

// errNoNumbers: a user could not be told yet, for want of a price.
var errNoNumbers = errors.New("no live price to compute a liquidation with")

const changeColumns = "id::text, venue, contract, symbol, kind, before, after, before_at, at"

func scanChange(r pgx.CollectableRow) (c Change, err error) {
	return c, r.Scan(&c.ID, &c.Venue, &c.Contract, &c.Symbol, &c.Kind, &c.Before, &c.After, &c.BeforeAt, &c.At)
}

// tell tells the users each untold change concerns, oldest first. It is safe
// to do twice: the bell keeps one item per change, user and position.
func (w *termsWatch) tell(ctx context.Context) error {
	rows, err := w.d.DB.Query(ctx, "select "+changeColumns+" from venue_changes where told_at is null order by at, venue, contract, kind limit 2000")
	if err != nil {
		return err
	}
	untold, err := pgx.CollectRows(rows, scanChange)
	if err != nil || len(untold) == 0 {
		return err
	}
	// The terms before any of them, then one read's changes at a time.
	base := paper.InForce()
	for _, c := range slices.Backward(untold) {
		base = base.With(c.patch(false), time.Time{})
	}
	for len(untold) > 0 {
		n := slices.IndexFunc(untold, func(c Change) bool { return !c.At.Equal(untold[0].At) || c.Venue != untold[0].Venue })
		if n < 0 {
			n = len(untold)
		}
		batch := untold[:n]
		after := base
		for _, c := range batch {
			after = after.With(c.patch(true), time.Time{})
		}
		age := w.clock().Sub(batch[0].At)
		if err := w.tellBatch(ctx, batch, base, after, age > tellPatience); err != nil {
			if ctx.Err() != nil || age < tellMost {
				return err
			}
			slog.Error("venues: gave up telling users of a change", "venue", batch[0].Venue, "changes", len(batch), "err", err)
		}
		ids := make([]string, n)
		for i, c := range batch {
			ids[i] = c.ID
		}
		if _, err := w.d.DB.Exec(ctx, "update venue_changes set told_at = now() where id = any($1::uuid[])", ids); err != nil {
			return err
		}
		base, untold = after, untold[n:]
	}
	return nil
}

// patch is the change for TermsBook.With, or its undoing.
func (c Change) patch(forward bool) map[string]*paper.Entry {
	t := c.After
	if !forward {
		t = c.Before
	}
	switch {
	case c.Venue != PopDEX || c.Kind != KindTerms && !(c.Kind == KindListed && c.After != nil):
		return nil
	case t == nil:
		return map[string]*paper.Entry{c.Contract: nil}
	}
	return map[string]*paper.Entry{c.Contract: {ContractTerms: *t, AsOf: c.At, Since: c.At}}
}

// what is one contract's changes in one read, in words and for its key.
type what struct {
	Change          // the terms' when they changed, else the first
	says   []string // of all its changes
}

func grouped(batch []Change) []what {
	var out []what
	for _, c := range batch {
		i := slices.IndexFunc(out, func(x what) bool { return x.Contract == c.Contract })
		if i < 0 {
			out = append(out, what{Change: c, says: c.Says()})
			continue
		}
		out[i].says = append(out[i].says, c.Says()...)
		if c.Kind == KindTerms {
			out[i].Change = c
		}
	}
	return out
}

// heldPosition is an open position in a contract that changed.
type heldPosition struct {
	Money         string // Paper or Real
	Account       string // the label of a real account whose exchange Foretrade does not know
	Key           string // of the position, stable
	Side          string // long, short
	Leverage      float64
	Mark          float64
	Known         bool // the two liquidation prices are computed; nil in them: no price does it
	Before, After *float64
	CapBefore     int
	CapAfter      int
	Elsewhere     bool     // typed in or imported: it may be on another exchange
	Exchange      *float64 // the liquidation price the exchange itself gives now
}

const (
	moneyPaper = "Paper"
	moneyReal  = "Real"
)

// tellBatch tells every user of what one read of one venue changed. late
// tells them without the numbers that still cannot be had.
func (w *termsWatch) tellBatch(ctx context.Context, batch []Change, before, after *paper.TermsBook, late bool) error {
	list := grouped(batch)
	users, err := w.audience(ctx, list, "")
	if err != nil {
		return err
	}
	var failed error
	for _, u := range slices.Sorted(maps.Keys(users)) {
		a := users[u]
		held, missing, err := w.held(ctx, u, a, list, before, after)
		if err != nil {
			failed = errors.Join(failed, err)
			continue
		}
		if missing && !late {
			failed = errors.Join(failed, errNoNumbers)
			continue
		}
		var items []bell.Item
		told := map[string]bool{}
		for _, x := range list {
			for _, h := range held[x.Contract] {
				told[x.Contract] = true
				items = append(items, heldItem(x, h))
			}
		}
		if it, ok := watchedItem(slices.DeleteFunc(slices.Clone(list), func(x what) bool { return told[x.Contract] || !a.watched[x.Symbol] })); ok {
			items = append(items, it)
		}
		for _, it := range items {
			it.UserID = u
			if _, err := bell.Post(ctx, w.d.DB, it); err != nil {
				failed = errors.Join(failed, err)
			}
		}
	}
	return failed
}

// interest is why changes concern a user.
type interest struct {
	paper   map[string]float64 // symbols held in a perp account, with the leverage set
	real    map[string]bool    // real positions: at a known exchange as there() has it, else by a contract's name or Foretrade's symbol
	watched map[string]bool    // symbols they follow some other way, as the calendar counts them
}

// there is a contract at its exchange. Exchanges use the same names, so a
// position known to be at one is touched by that one's changes alone.
func there(venue, contract string) string { return strings.ToLower(venue) + ":" + contract }

// holds reports that c is about a real position, or may be. Binance's
// contracts are named as PopDEX's are: one typed in is known there by its
// symbol alone.
func (a interest) holds(c Change) bool {
	return a.real[there(c.Venue, c.Contract)] || a.real[c.Symbol] || c.Venue == PopDEX && a.real[c.Contract]
}

// audience is who holds or watches what changed, or only the user `only`.
func (w *termsWatch) audience(ctx context.Context, list []what, only string) (map[string]interest, error) {
	var symbols, contracts, exact []string
	for _, x := range list {
		if x.Symbol != "" {
			symbols = append(symbols, x.Symbol)
		}
		exact = append(exact, there(x.Venue, x.Contract))
		if x.Venue == PopDEX {
			contracts = append(contracts, x.Contract)
		}
	}
	out := map[string]interest{}
	rows, err := w.d.DB.Query(ctx, `with found as (
		select p.user_id, 'paper' as why, p.symbol, coalesce(p.leverage, 0)::float8 as leverage from positions p join accounts a using (user_id) where a.mode = 'perp' and p.symbol = any($1)
		union all select a.user_id, 'real', a.venue || ':' || (x->>'venueSymbol'), 0 from live_accounts a, jsonb_array_elements(
			case jsonb_typeof(a.state->'positions') when 'array' then a.state->'positions' else '[]' end) x where a.venue || ':' || (x->>'venueSymbol') = any($4)
		union all select user_id, 'real', symbol, 0 from live_manual where closed_at is null and (symbol = any($1) or venue_symbol = any($2))
		union all select w.user_id, 'watched', i.symbol, 0 from watchlist_items i join watchlists w on w.id = i.list_id where i.symbol = any($1)
		union all select user_id, 'watched', symbol, 0 from alerts where status = 'active' and symbol = any($1)
		union all select user_id, 'watched', spec->>'symbol', 0 from autopilots where status = 'running' and spec->>'symbol' = any($1)
		union all select user_id, 'watched', symbol, 0 from strategy_watches where symbol = any($1)
		union all select user_id, 'watched', symbol, 0 from value_saves where symbol = any($1)
		union all select user_id, 'watched', symbol, 0 from positions where symbol = any($1))
		select user_id::text, why, symbol, leverage from found where $3 = '' or user_id::text = $3`, symbols, contracts, only, exact)
	if err != nil {
		return nil, err
	}
	var user, why, symbol string
	var leverage float64
	_, err = pgx.ForEachRow(rows, []any{&user, &why, &symbol, &leverage}, func() error {
		a, ok := out[user]
		if !ok {
			a = interest{paper: map[string]float64{}, real: map[string]bool{}, watched: map[string]bool{}}
		}
		switch why {
		case "paper":
			a.paper[symbol] = leverage
		case "real":
			a.real[symbol] = true
		default:
			a.watched[symbol] = true
		}
		out[user] = a
		return nil
	})
	return out, err
}

// held is the user's open positions in the contracts of list. missing: the
// numbers of one could not be computed.
func (w *termsWatch) held(ctx context.Context, user string, a interest, list []what, before, after *paper.TermsBook) (by map[string][]heldPosition, missing bool, err error) {
	by = map[string][]heldPosition{}
	if len(a.paper) > 0 {
		p, err := w.d.Paper.Portfolio(ctx, user)
		if err != nil {
			return nil, false, err
		}
		was, ok1 := before.Under(p)
		is, ok2 := after.Under(p)
		missing = !ok1 || !ok2
		for _, x := range list {
			leverage, held := a.paper[x.Symbol]
			i := slices.IndexFunc(p.Positions, func(q paper.Position) bool { return q.Symbol == x.Symbol })
			if !held || i < 0 {
				continue // closed meanwhile
			}
			h := heldPosition{Money: moneyPaper, Key: "paper", Side: live.Long, Leverage: leverage, Mark: p.Positions[i].MarkPrice, Known: ok1 && ok2}
			if p.Positions[i].Qty < 0 {
				h.Side = live.Short
			}
			h.Before, h.CapBefore = was[x.Symbol].Liquidation, was[x.Symbol].MaxLeverage
			h.After, h.CapAfter = is[x.Symbol].Liquidation, is[x.Symbol].MaxLeverage
			by[x.Contract] = append(by[x.Contract], h)
		}
	}
	if len(a.real) > 0 {
		snap, err := live.New(w.d).Snapshot(ctx, user)
		if err != nil {
			return nil, false, err
		}
		for _, acct := range snap.Accounts {
			for i, p := range acct.Positions {
				k := slices.IndexFunc(list, func(x what) bool {
					if acct.Synced() {
						return there(x.Venue, x.Contract) == there(acct.Venue, p.VenueSymbol)
					}
					return x.Symbol != "" && x.Symbol == p.Symbol || x.Venue == PopDEX && x.Contract == p.VenueSymbol
				})
				if k < 0 {
					continue
				}
				x := list[k]
				h := realPosition(acct, i)
				if x.Venue == PopDEX { // the only one whose terms are read
					h.estimate(acct, i, before, after)
					h.CapBefore, h.CapAfter = before.MaxLeverage(x.Contract), after.MaxLeverage(x.Contract)
					missing = missing || !h.Known
				}
				by[x.Contract] = append(by[x.Contract], h)
			}
		}
	}
	return by, missing, nil
}

// realPosition is position i of a real account.
func realPosition(a live.Account, i int) heldPosition {
	p := a.Positions[i]
	h := heldPosition{Money: moneyReal, Key: a.ID + ":" + p.ID + ":" + p.VenueSymbol + ":" + p.Side, Side: p.Side, Elsewhere: !a.Synced()}
	if p.Leverage != nil {
		h.Leverage = *p.Leverage
	}
	if p.Mark != nil {
		h.Mark = *p.Mark
	}
	if a.Synced() {
		h.Exchange = p.LiquidationPrice
	} else {
		h.Account = a.Label
	}
	return h
}

// estimate works out position i's liquidation price from PopDEX's published
// steps before and after, the account's equity and prices being the ones last
// read. Without them h stays unknown.
func (h *heldPosition) estimate(a live.Account, i int, before, after *paper.TermsBook) {
	p := a.Positions[i]
	if p.Mark == nil {
		return
	}
	own := func(p live.Position) (float64, bool) { // what stands behind an isolated position
		if p.Margin == nil || p.UnrealizedPnl == nil {
			return 0, false
		}
		return *p.Margin + *p.UnrealizedPnl, true
	}
	holding := func(p live.Position) paper.PerpHolding {
		x := paper.PerpHolding{Symbol: p.VenueSymbol, Qty: p.Qty, Mark: *p.Mark}
		if p.Side == live.Short {
			x.Qty = -p.Qty
		}
		if p.Leverage != nil {
			x.Leverage = *p.Leverage
		}
		return x
	}
	var equity float64
	var together []paper.PerpHolding
	at := 0
	if p.MarginMode == "isolated" || a.Equity == nil {
		v, ok := own(p)
		if !ok {
			return
		}
		equity, together = v, []paper.PerpHolding{holding(p)}
	} else {
		equity = *a.Equity
		for j, q := range a.Positions {
			if q.MarginMode == "isolated" {
				v, ok := own(q)
				if !ok {
					return
				}
				equity -= v
				continue
			}
			if q.Mark == nil {
				return
			}
			if j == i {
				at = len(together)
			}
			together = append(together, holding(q))
		}
	}
	// On PopDEX's own steps even when it may be elsewhere: the notice says "if it is on PopDEX".
	_, was := before.EstimateMargin(equity, together, true)
	_, is := after.EstimateMargin(equity, together, true)
	h.Known, h.Before, h.After = true, was[at], is[at]
}

// closer reports that the terms alone moved the liquidation toward the price.
func (h heldPosition) closer() bool {
	if !h.Known || h.After == nil {
		return false
	}
	if h.Before == nil {
		return true
	}
	d := *h.After - *h.Before
	if h.Side == live.Short {
		d = -d
	}
	return d > 1e-4*math.Abs(*h.Before)
}

// above reports that the position's leverage was allowed before and is not now.
func (h heldPosition) above() bool {
	return h.CapAfter > 0 && h.Leverage > float64(h.CapAfter) && h.CapAfter < h.CapBefore
}

// heldItem is what the holder of h is told of x.
func heldItem(x what, h heldPosition) bell.Item {
	name := fmt.Sprintf("%s %s %s", h.Money, x.name(), h.Side)
	it := bell.Item{Kind: kindHeld, Key: h.Key + ":" + x.ID, Symbol: x.Symbol, Link: "/live", Urgency: bell.Normal}
	if h.Money == moneyPaper {
		it.Link = "/account"
	}
	var body []string
	add := func(format string, args ...any) { body = append(body, fmt.Sprintf(format, args...)) }
	if x.Kind != KindTerms {
		it.Title = name + ": " + lower(x.says[0])
		body = append(body, sentence(x.says[1:])...)
		if x.Kind == KindDelisted || x.Kind == KindHalted {
			add("Look at %s for what happens to open positions.", x.Venue)
		}
		it.Body = strings.Join(body, " ")
		return it
	}
	closer, above := h.closer(), h.above()
	switch {
	case h.Elsewhere: // whether it is closer depends on where the position is
		it.Title = fmt.Sprintf("%s: %s changed its margin terms", name, x.Venue)
	case closer:
		it.Title = fmt.Sprintf("%s: %s's new terms bring liquidation closer", name, x.Venue)
	case above:
		it.Title = fmt.Sprintf("%s: your %s× is above %s's new maximum of %d×", name, number(h.Leverage), x.Venue, h.CapAfter)
	default:
		it.Title = fmt.Sprintf("%s: %s changed its margin terms", name, x.Venue)
	}
	if (closer || above) && !h.Elsewhere { // of a position that may be on another exchange it is not known to be true
		it.Urgency = bell.Urgent
	}
	level := func(p *float64) string {
		if p == nil {
			return "none"
		}
		return paper.Money(*p)
	}
	if h.Elsewhere {
		add("If this position (%s) is on %s:", h.Account, x.Venue)
	}
	switch {
	case !h.Known:
		add("What it does to your liquidation price is unknown: there is no live price.")
	case level(h.Before) == level(h.After) && !closer:
		add("Your liquidation price stays at about %s.", level(h.After))
		if h.After == nil {
			body[len(body)-1] = "No price of it alone liquidates you, as before."
		}
	default:
		add("Estimated liquidation %s before, %s now; the price is %s.", level(h.Before), level(h.After), paper.Money(h.Mark))
	}
	if h.Exchange != nil {
		add("%s itself last gave %s.", x.Venue, paper.Money(*h.Exchange))
	}
	if above && closer {
		add("Your %s× is above the new maximum of %d×.", number(h.Leverage), h.CapAfter)
	}
	body = append(body, sentence(x.says)...)
	it.Body = strings.Join(body, " ")
	return it
}

// watchedItem is one notice for all a user watches of what a read changed.
func watchedItem(list []what) (bell.Item, bool) {
	if len(list) == 0 {
		return bell.Item{}, false
	}
	x := list[0]
	it := bell.Item{Kind: kindWatched, Key: fmt.Sprintf("%s:%d", x.Venue, x.At.UnixMicro()), Link: "/calendar#exchanges"}
	if len(list) == 1 {
		it.Symbol, it.Title = x.Symbol, x.name()+": "+lower(x.says[0])
		if x.Kind == KindTerms {
			it.Title = fmt.Sprintf("%s changed its terms for %s", x.Venue, x.name())
			it.Body = strings.Join(sentence(x.says), " ")
		} else {
			it.Body = strings.Join(sentence(x.says[1:]), " ")
		}
		return it, true
	}
	it.Title = fmt.Sprintf("%s changed %d markets you watch", x.Venue, len(list))
	var body []string
	for _, x := range list {
		body = append(body, x.name()+": "+lower(x.says[0])+".")
	}
	it.Body = strings.Join(body, " ")
	return it, true
}

func sentence(says []string) []string {
	out := make([]string, len(says))
	for i, s := range says {
		out[i] = s + "."
	}
	return out
}

// lower starts s with a small letter, unless it starts with a name or a number.
func lower(s string) string {
	for _, name := range []string{PopDEX, Binance} {
		if strings.HasPrefix(s, name) {
			return s
		}
	}
	return strings.ToLower(s[:1]) + s[1:]
}

func number(x float64) string { return strings.TrimSuffix(fmt.Sprintf("%.1f", x), ".0") }
