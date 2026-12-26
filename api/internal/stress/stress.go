// Package stress asks what the past would have done to everything held
// together: the worst days, weeks and closures replayed on today's positions,
// how many separate bets they are, and what one more trade would change. Each
// account is on its own, paper and real are never added up. It is arithmetic
// on the instruments' own daily history: no model, no row stored, no order.
//
// days.go puts markets that close at different hours on one clock, replay.go
// plays the days and tells what would have been liquidated, bets.go measures
// what moves together, whatif.go tries a move or a trade. Margin comes from
// paper.PerpMargin alone.
//
// For a caller in Go:
//
//	Of(d *app.Deps) *Service                                 d's shared service and its histories
//	(*Service).Books(ctx, userID) ([]Book, error)            every account, the paper one first
//	(*Service).WhatIf(ctx, userID, Ask) (Trial, error)
package stress

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/vincenttanjaya/Foretrade/api/internal/app"
	"github.com/vincenttanjaya/Foretrade/api/internal/hold"
	"github.com/vincenttanjaya/Foretrade/api/internal/live"
	"github.com/vincenttanjaya/Foretrade/api/internal/market"
	"github.com/vincenttanjaya/Foretrade/api/internal/paper"
)

const (
	// lookBack is how far the replay goes. Further back most of what is held
	// here was another company, or not listed.
	lookBack = 10 * 365
	// lately is what correlations are measured on: what moved together ten years ago may not now.
	lately = 2 * 365
	// shortHistory is the least number of daily bars a position is measured with.
	shortHistory = 250
	// maxLegs is how many positions of an account are replayed, the largest ones.
	maxLegs = 40

	seriesTTL = 3 * time.Hour
	failTTL   = time.Minute
	maxSeries = 128 // about 0.1 MB each
	reads     = 6   // histories read at once
	readLimit = 30 * time.Second

	index = "SP500"
)

// Service replays accounts. Of or New makes one.
type Service struct {
	d     *app.Deps
	live  *live.Service
	clock func() time.Time
	slots chan struct{}

	mu     sync.Mutex
	series map[string]*read
}

// read is one history: being read until done is closed, then the answer.
type read struct {
	done  chan struct{}
	daily *hold.Daily
	err   error
	until time.Time
}

var services sync.Map

// Of is d's service, so the page and Today share the histories.
func Of(d *app.Deps) *Service {
	if s, ok := services.Load(d); ok {
		return s.(*Service)
	}
	s, _ := services.LoadOrStore(d, New(d))
	return s.(*Service)
}

func New(d *app.Deps) *Service {
	return &Service{d: d, live: live.New(d), clock: time.Now, slots: make(chan struct{}, reads), series: map[string]*read{}}
}

// history is symbol's daily bars, read once for everyone who asks. The read
// goes on when the caller gives up, so the next one finds it.
func (s *Service) history(ctx context.Context, symbol string) (*hold.Daily, error) {
	s.mu.Lock()
	r := s.series[symbol]
	if r == nil || !r.until.IsZero() && s.clock().After(r.until) {
		if r == nil && len(s.series) >= maxSeries {
			oldest := ""
			for k, x := range s.series {
				if !x.until.IsZero() && (oldest == "" || x.until.Before(s.series[oldest].until)) {
					oldest = k
				}
			}
			delete(s.series, oldest)
		}
		r = &read{done: make(chan struct{})}
		s.series[symbol] = r
		go s.fetch(context.WithoutCancel(ctx), symbol, r)
	}
	s.mu.Unlock()
	select {
	case <-r.done:
		return r.daily, r.err
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (s *Service) fetch(ctx context.Context, symbol string, r *read) {
	s.slots <- struct{}{}
	defer func() { <-s.slots }()
	ctx, cancel := context.WithTimeout(ctx, readLimit)
	defer cancel()
	daily, err := func() (d hold.Daily, err error) {
		defer func() {
			if v := recover(); v != nil { // it runs outside any request's own recovery
				err = fmt.Errorf("panic: %v", v)
			}
		}()
		return hold.ReadDaily(ctx, s.d, symbol)
	}()
	ttl := seriesTTL
	if bad := (*app.BadRequest)(nil); err != nil && !errors.As(err, &bad) {
		slog.Warn("stress: daily history", "symbol", symbol, "err", err)
		ttl = failTTL
	}
	first := int32(s.clock().Unix()/86400) - lookBack - 30
	i, _ := slices.BinarySearchFunc(daily.Days, first, func(d hold.Day, day int32) int { return cmp.Compare(d.Day, day) })
	daily.Days = slices.Clone(daily.Days[i:]) // the rest of a lifetime isn't kept in memory
	s.mu.Lock()
	r.daily, r.err, r.until = &daily, err, s.clock().Add(ttl)
	s.mu.Unlock()
	close(r.done)
}

// Kinds of account.
const (
	Paper = "paper"
	Real  = "real"
)

// Why a position is not in the replay.
const (
	leftShort    = "short"    // under a year of history
	leftNone     = "none"     // no history here
	leftUnread   = "unread"   // it could not be read just now
	leftUnpriced = "unpriced" // no price, so no size either
	leftSmall    = "small"    // past the first maxLegs
)

// Position is one position of an account and its part in the risk.
type Position struct {
	Symbol    string   `json:"symbol"`
	Name      string   `json:"name"`
	Known     bool     `json:"known"` // Foretrade has a page for it
	Side      string   `json:"side"`  // long | short
	Value     *float64 `json:"value"` // size at the mark, USD, always positive
	Isolated  bool     `json:"isolated"`
	Group     string   `json:"group"`    // what a slider moves: chips | stocks | coins | other
	SharePct  *float64 `json:"sharePct"` // of the account's exposure
	RiskPct   *float64 `json:"riskPct"`  // of its risk; < 0 takes risk away. nil when it can't be told
	Source    string   `json:"source"`
	From      string   `json:"from"`      // the first day of its history that is played
	Estimated bool     `json:"estimated"` // its listing's history stands in for the perp's
	LeftOut   string   `json:"leftOut"`   // short | none | unread | unpriced | small, "" when it is in
	Sessions  int      `json:"sessions"`  // days of history there are
}

// Summary is what can be compared before and after a trade.
type Summary struct {
	Gross   float64  `json:"gross"`  // Σ size
	Net     float64  `json:"net"`    // longs less shorts
	Equity  *float64 `json:"equity"` // nil when unknown
	Past    History  `json:"past"`
	RoomPct *float64 `json:"roomPct"` // every price moving this far against the account at once liquidates it; nil: no move does, or unknown
	RoomOf  string   `json:"roomOf"`  // the isolated position that would go first, "" for the shared margin
	// RoomKnown false: RoomPct leaves out a position whose margin isn't known.
	RoomKnown bool    `json:"roomKnown"`
	Bets      *Bets   `json:"bets"`   // nil with too little shared history
	Market    *Market `json:"market"` // against the S&P 500; nil when it can't be told
}

// Book is one account.
type Book struct {
	ID         string     `json:"id"`      // "paper", or the real account's
	Account    string     `json:"account"` // paper | real
	Label      string     `json:"label"`
	Liquidates bool       `json:"liquidates"` // false: the paper account on standard rules
	Estimated  bool       `json:"estimated"`  // margin and equity are worked out here, not read from the exchange
	SyncedAt   *time.Time `json:"syncedAt"`   // real accounts read from an exchange
	Problem    string     `json:"problem"`    // the last read failed, or the paper account's prices can't be read
	Summary
	Answer     []string   `json:"answer"` // the result in short sentences
	Positions  []Position `json:"positions"`
	LeftOutPct float64    `json:"leftOutPct"` // share of the exposure that isn't replayed
	Cut        *Cut       `json:"cut"`        // the half-close that takes most off the worst day per dollar; nil when none does
	Cuts       []Cut      `json:"cuts"`       // all of them, the best first
	Notes      []string   `json:"notes"`

	h         holding
	elsewhere string // the exchange of a real account whose margin table isn't known here
	unread    error  // why the paper account has no prices: nothing can be tried on it
}

// Books is every account of the user, the paper one first.
func (s *Service) Books(ctx context.Context, userID string) ([]Book, error) {
	books, err := s.accounts(ctx, userID)
	if err != nil {
		return nil, err
	}
	for i := range books {
		if err := s.measure(ctx, &books[i]); err != nil {
			return nil, err
		}
		books[i].explain()
	}
	return books, nil
}

// accounts reads what is held, without any history. The real accounts don't
// wait for the paper account's prices.
func (s *Service) accounts(ctx context.Context, userID string) ([]Book, error) {
	var mine Book
	p, err := s.d.Paper.Portfolio(ctx, userID)
	switch {
	case err == nil:
		mine = paperBook(p)
	case errors.Is(err, market.ErrUpstream):
		held, dbErr := s.d.Paper.Held(ctx, userID)
		if dbErr != nil {
			return nil, dbErr
		}
		mine = heldBook(held, err)
	default:
		return nil, err
	}
	snap, err := s.live.Snapshot(ctx, userID)
	if err != nil {
		return nil, err
	}
	out := []Book{mine}
	for _, a := range snap.Accounts {
		out = append(out, realBook(a))
	}
	return out, nil
}

func paperBook(p paper.Portfolio) Book {
	b := Book{ID: Paper, Account: Paper, Label: "Paper account", Liquidates: p.Perp != nil, Estimated: true}
	equity := p.Equity - p.PredictionStakes
	b.h.unmargined = p.Perp == nil
	if p.Perp != nil {
		equity = p.Perp.MarginEquity
	}
	b.h.equity, b.Equity = &equity, &equity
	for _, x := range p.Positions {
		l := leg{Symbol: x.Symbol, value: x.Qty * x.MarkPrice}
		if x.Perp != nil {
			l.lev = float64(x.Perp.Leverage)
			l.terms, _ = paper.TradedMargin(x.Symbol)
		}
		b.add(l, true)
		if p.Perp != nil && slices.Contains(p.Perp.Unpriced, x.Symbol) {
			b.Notes = append(b.Notes, x.Symbol+" has no live price right now, so it is taken at the price it was bought at.")
		}
	}
	return b
}

// heldBook is the paper account while its prices can't be read (unread says
// why): what is open is named, what it is worth and risks is unknown.
func heldBook(p paper.Held, unread error) Book {
	b := Book{ID: Paper, Account: Paper, Label: "Paper account", Liquidates: p.Mode == paper.ModePerp, Estimated: true}
	b.h.unmargined = !b.Liquidates
	if len(p.Positions) == 0 {
		b.h.equity, b.Equity = &p.Cash, &p.Cash
		return b
	}
	b.unread = unread
	b.Problem = "Live prices can't be read right now. What this account is worth and what a fall would do to it are unknown until they are back."
	for _, x := range p.Positions {
		b.add(leg{Symbol: x.Symbol}, true)
		l := &b.Positions[len(b.Positions)-1]
		if l.Value, l.LeftOut = nil, leftUnpriced; x.Qty < 0 {
			l.Side = live.Short
		}
	}
	return b
}

func realBook(a live.Account) Book {
	b := Book{ID: a.ID, Account: Real, Label: a.Label, Liquidates: true, Estimated: a.Estimated, SyncedAt: a.SyncedAt, Problem: a.Problem}
	if a.Venue == live.VenueBinance || a.Venue == live.VenueBitget {
		b.elsewhere = a.VenueName()
	}
	if a.Equity != nil {
		b.h.equity = new(*a.Equity)
	}
	for _, p := range a.Positions {
		sign := 1.0
		if p.Side == live.Short {
			sign = -1
		}
		l := leg{Symbol: p.Symbol, contract: p.VenueSymbol, isolated: p.MarginMode == "isolated"}
		if p.Leverage != nil {
			l.lev = *p.Leverage
		}
		if p.Notional != nil {
			l.value = sign * *p.Notional
		}
		if l.isolated && p.Margin != nil && p.UnrealizedPnl != nil {
			own := *p.Margin + *p.UnrealizedPnl
			l.own = &own
			if b.h.equity != nil {
				*b.h.equity -= own // it stands behind that position alone
			}
		}
		b.add(l, p.Known)
		if l.value == 0 {
			x := &b.Positions[len(b.Positions)-1]
			x.Side, x.Value, x.LeftOut = p.Side, nil, leftUnpriced
		}
	}
	b.Equity = a.Equity
	b.margins()
	return b
}

// margins gives the legs of a real account the terms "My trades" estimates
// them with. They hang on the whole of what is held, so a leg that is added or
// changed asks for them again.
func (b *Book) margins() {
	there := !b.Estimated && b.elsewhere == "" // read from PopDEX
	var shared []paper.PerpHolding
	var of []int
	for i := range b.h.legs {
		l := &b.h.legs[i]
		x := paper.PerpHolding{Symbol: cmp.Or(l.contract, l.Symbol), Qty: l.value, Mark: 1, Leverage: l.lev}
		if l.terms = x.Terms(there); !l.isolated {
			shared, of = append(shared, x), append(of, i)
		}
	}
	sides, at := paper.Sides(shared)
	for k, i := range of {
		b.h.legs[i].terms = sides[at[k]].Terms(there)
	}
}

// add puts a position in the account.
func (b *Book) add(l leg, known bool) {
	info, _ := market.Lookup(l.Symbol)
	x := Position{Symbol: l.Symbol, Name: info.Name, Known: known, Side: live.Long, Value: new(math.Abs(l.value)), Isolated: l.isolated, Group: groupOf(l.Symbol)}
	if l.value < 0 {
		x.Side = live.Short
	}
	b.h.legs, b.Positions = append(b.h.legs, l), append(b.Positions, x)
}

// measure reads the histories of b's positions and works everything out.
func (s *Service) measure(ctx context.Context, b *Book) error {
	today := int32(s.clock().UTC().Unix() / 86400)
	last := today - 1 // today isn't over
	b.h.first = last - lookBack
	b.h.days = lookBack + 1

	// The largest first: they are what is replayed when there are too many.
	order := make([]int, len(b.h.legs))
	for i := range order {
		order[i] = i
	}
	slices.SortStableFunc(order, func(x, y int) int { return cmp.Compare(math.Abs(b.h.legs[y].value), math.Abs(b.h.legs[x].value)) })
	legs, positions := make([]leg, len(order)), make([]Position, len(order))
	for k, i := range order {
		legs[k], positions[k] = b.h.legs[i], b.Positions[i]
	}
	b.h.legs, b.Positions = legs, positions

	var wg sync.WaitGroup
	histories, errs := make([]*hold.Daily, len(legs)), make([]error, len(legs))
	for i := range legs {
		if i < maxLegs && legs[i].value != 0 && positions[i].Known {
			wg.Go(func() { histories[i], errs[i] = s.history(ctx, legs[i].Symbol) })
		}
	}
	var sp *hold.Daily
	if len(legs) > 0 {
		wg.Go(func() { sp, _ = s.history(ctx, index) }) // without it the index part is unknown
	}
	wg.Wait()
	if err := ctx.Err(); err != nil {
		return err
	}

	b.Gross, b.Net = 0, 0
	left := 0.0
	var in []int
	for i := range legs {
		x, d := &b.Positions[i], histories[i]
		b.Gross += math.Abs(legs[i].value)
		b.Net += legs[i].value
		bad := (*app.BadRequest)(nil)
		switch {
		case x.LeftOut != "":
		case i >= maxLegs:
			x.LeftOut = leftSmall
		case !x.Known, errors.As(errs[i], &bad): // a name Foretrade doesn't know may be another company's ticker
			x.LeftOut = leftNone
		case errs[i] != nil:
			x.LeftOut = leftUnread
		default:
			x.Sessions, x.Source = d.History.Sessions, d.History.Source
			x.Name = cmp.Or(x.Name, d.Name)
			if len(d.Days) < shortHistory {
				x.LeftOut = leftShort
				break
			}
			info, _ := market.Lookup(x.Symbol)
			x.From, x.Estimated = date(max(d.Days[0].Day, b.h.first)), d.Shuts && (!info.QuoteFeed() || b.Account == Real)
			l := lay(d, b.h.first, last)
			legs[i].line = &l
			in = append(in, i)
		}
		if x.LeftOut != "" {
			left += math.Abs(legs[i].value)
		}
	}
	if b.Gross > 0 {
		b.LeftOutPct = left / b.Gross * 100
		for i := range legs {
			if legs[i].value != 0 {
				b.Positions[i].SharePct = new(math.Abs(legs[i].value) / b.Gross * 100)
			}
		}
	}

	b.Past = b.h.replay()
	for _, list := range [][]Past{b.Past.WorstDays, b.Past.WorstWeeks, b.Past.WorstGaps} {
		for i := range list {
			list[i].EquityPct = ofEquity(list[i].Pnl, b.Equity)
		}
	}
	b.RoomPct, b.RoomOf, b.RoomKnown = b.h.room()

	from := b.h.days - lately
	if len(in) > 0 {
		measured, lines := make([]leg, len(in)), make([]line, len(in))
		for k, i := range in {
			measured[k], lines[k] = legs[i], *legs[i].line
		}
		var share []float64
		b.Bets, share = bets(measured, weekdays(lines, b.h.first, from))
		for k := range share {
			b.Positions[in[k]].RiskPct = &share[k]
		}
		if sp != nil && len(sp.Days) >= shortHistory {
			moves := weekdays(append(lines, lay(sp, b.h.first, last)), b.h.first, from)
			b.Market = against(measured, moves[:len(in)], moves[len(in)])
		}
	}
	if b.Cuts = b.h.cuts(); len(b.Cuts) > 1 && b.Cuts[0].Saves > 0 {
		b.Cut = &b.Cuts[0]
	}
	return nil
}

func ofEquity(x float64, equity *float64) *float64 {
	if equity == nil || !(*equity > 0) {
		return nil
	}
	return new(x / *equity * 100)
}

// Day is a date for a sentence: "16 Mar 2020".
func Day(iso string) string {
	t, err := time.Parse(time.DateOnly, iso)
	if err != nil {
		return iso
	}
	return t.Format("2 Jan 2006")
}

func usd(x float64) string {
	if math.Abs(x) >= 100 {
		x = math.Round(x)
		return strings.TrimSuffix(paper.Money(math.Abs(x)), ".00")
	}
	return paper.Money(math.Abs(x))
}

// needed is money to add: never rounded down.
func needed(x float64) string { return usd(math.Ceil(max(x, 0.01))) }

func percent(x float64) string {
	if x > 0 && x < 1 {
		return "under 1%"
	}
	return fmt.Sprintf("%.0f%%", x)
}

func list(names []string) string {
	if n := len(names); n > 1 {
		return strings.Join(names[:n-1], ", ") + " and " + names[n-1]
	}
	return strings.Join(names, "")
}

// explain puts b in words.
func (b *Book) explain() {
	b.Answer = []string{}
	b.Notes = append([]string{}, b.Notes...)
	if len(b.Positions) == 0 {
		return
	}
	if d := b.Bets; d != nil {
		many := ""
		if d.Positions > 1 {
			many = fmt.Sprintf("%d positions, about %.1f separate bets.", d.Positions, d.Effective)
		}
		for _, k := range d.Clusters[:min(len(d.Clusters), 2)] {
			many = strings.TrimSpace(many + " " + k.Text())
		}
		if many != "" {
			b.Answer = append(b.Answer, many)
		}
	}
	if len(b.Past.WorstDays) > 0 {
		w := b.Past.WorstDays[0]
		text := fmt.Sprintf("The worst day since %s for what you hold now was %s: it would have cost %s", Day(b.Past.From), Day(w.From), usd(w.Pnl))
		if w.EquityPct != nil {
			text += fmt.Sprintf(", %s of the account", percent(-*w.EquityPct))
		}
		text += "."
		switch {
		case w.Fate == Liquidated:
			text += fmt.Sprintf(" It ends in a liquidation; %s more collateral would have prevented it.", needed(w.Need))
		case w.Fate == Maybe:
			text += " A liquidation within that day was possible."
		}
		b.Answer = append(b.Answer, text)
	}
	b.Notes = append(b.Notes, b.notes()...)
}

// Text is the cluster in words.
func (k Cluster) Text() string {
	verb := "move together"
	if k.RiskPct < 0 {
		return fmt.Sprintf("%s %s and take risk away from the rest.", list(k.Symbols), verb)
	}
	return fmt.Sprintf("%s %s: %s of your risk.", list(k.Symbols), verb, percent(min(k.RiskPct, 100)))
}

func (b *Book) notes() []string {
	out := []string{"The past is not a limit: a day worse than all of these can come."}
	if b.Past.Days > 0 {
		out = append(out, fmt.Sprintf("Each past day from %s to %s is played on the positions as they are now, all on the same dates. Your stops are not counted: a price can jump over one.", Day(b.Past.From), Day(b.Past.To)))
	}
	early, shuts, coins := false, false, false
	for i, l := range b.h.legs {
		if l.line == nil {
			continue
		}
		shuts = shuts || b.Positions[i].Estimated
		coins = coins || b.Positions[i].Group == Coins
		early = early || l.line.early
	}
	if early {
		out = append(out, "A day ends at midnight UTC, just after New York closes. An Asian stock is then taken at its next morning's open, so what New York did that day and Asia's answer to it count as one day. A Friday therefore holds what the weekend brought to Asia.")
	}
	if shuts {
		out = append(out, "A stock perp is played with the history of the stock itself: an estimate. Perps also trade at night and on weekends, with fewer orders, and can go further.")
	}
	if coins && shuts {
		out = append(out, "Coins never close: they count in a weekend, not in a single night.")
	}
	switch {
	case !b.Liquidates:
		out = append(out, "This paper account is on standard rules, so nothing in it is liquidated.")
	case b.Account == Paper:
		out = append(out, "Margin is the paper account's own: the published margin table of the exchange each position is priced at.")
	case b.Estimated:
		out = append(out, "Margin is an estimate on PopDEX's published table, from the balance and leverage you entered.")
	case b.elsewhere != "":
		out = append(out, "Equity is as "+b.elsewhere+" states it. The margin on a past day is an estimate on PopDEX's published table, not on "+b.elsewhere+"'s own.")
	default:
		out = append(out, "Equity is as the exchange states it. The margin on a past day is an estimate on its published table.")
	}
	if b.Liquidates {
		out = append(out, "Liquidated means the money behind the positions fell to what the exchange asks for at the end of the day. Funding and fees are not counted.")
	}
	if b.Bets != nil {
		out = append(out, fmt.Sprintf("What moves together is measured on the last %d weekdays all positions share. It changes, and in a crash more things fall together than before it.", b.Bets.Days))
	}
	return out
}
