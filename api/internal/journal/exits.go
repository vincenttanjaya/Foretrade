package journal

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"net/http"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/vincenttanjaya/Foretrade/api/internal/app"
	"github.com/vincenttanjaya/Foretrade/api/internal/httpx"
	"github.com/vincenttanjaya/Foretrade/api/internal/market"
	"github.com/vincenttanjaya/Foretrade/api/internal/paper"
	"github.com/vincenttanjaya/Foretrade/api/internal/yahoo"
)

// "Was it the stock or the leverage?": what the price did 1, 5 and 20 days
// after a trade ended, whether the position would have lasted until then at
// the leverage it had and at less, and one line on what that says
// (exitverdict.go). exitpath.go is the arithmetic.
//
// Days are sessions of the exchange the market's share is listed on, also for
// a perpetual that trades around the clock: day 1 is the first session that
// opens after the exit, and its price is the market's own at that session's
// close. The replay in between uses every hour the market traded, nights and
// weekends included, because that is when a position is liquidated too. What
// no exchange lists (coins) has days of 24 hours from the exit.

// ExitReview is GET /api/journal/trades/{id}/exit.
type ExitReview struct {
	// Status is measured, waiting (closed too recently for any price), pending (the prices could not be read just now) or
	// unknown, with Reason (whyUnknown's keys) and its words in Verdict.
	Status  string  `json:"status"`
	Reason  string  `json:"reason"`
	Verdict Verdict `json:"verdict"`
	// Exit and Qty are what was closed after the last entry, in Exits orders: the position the figures are about.
	Exit  float64 `json:"exit"`
	Qty   float64 `json:"qty"`
	Exits int     `json:"exits"`

	Unit string    `json:"unit"` // trading day | day
	City string    `json:"city"` // whose trading days, "" for days of 24 hours
	Days []ExitDay `json:"days"` // 1, 5 and 20

	Own   Rung   `json:"own"`   // the position kept, at the leverage it had
	Rungs []Rung `json:"rungs"` // for a trade that lost: at less, ascending; empty when there is no less, or no path
	// AsOf is the moment Own and Rungs stand at: the 20th day's close, or the last price before it so far.
	AsOf *time.Time `json:"asOf"`
	Over bool       `json:"over"` // AsOf is the 20th day

	Prices ExitPrices `json:"prices"`
	Notes  []string   `json:"notes"` // what the figures rest on, for a reader
}

// ExitDay is the price that many days after the exit.
type ExitDay struct {
	Day     int        `json:"day"`
	At      *time.Time `json:"at"`      // that day's close; null when the calendar doesn't reach that far
	Status  string     `json:"status"`  // measured | later | unknown
	Price   *float64   `json:"price"`   // null unless measured, like the next two
	MovePct *float64   `json:"movePct"` // from the exit, in the trade's direction: > 0 = it went on without the trade
	Usd     *float64   `json:"usd"`     // the same for the position, before funding
	// Held says whether the position would still have been there at its own leverage: yes, no or unknown.
	Held string `json:"held"`
}

// Rung is the position kept at one leverage, up to AsOf. An estimate, but for a liquidation that really happened.
type Rung struct {
	Leverage float64 `json:"leverage"` // 0: none, or not known (Status then is about every leverage the venue allows)
	// Status is survived, liquidated, unclear (the bars are too coarse to tell), backed (the account carried it past
	// the point its own margin allows) or unknown.
	Status string     `json:"status"`
	At     *time.Time `json:"at"`     // liquidated: when
	Pnl    float64    `json:"pnl"`    // of the whole trade after costs: where it would stand, or what the liquidation took
	Margin float64    `json:"margin"` // the money it takes to hold it so, at most
	Real   bool       `json:"real"`   // it did happen
}

// ExitPrices is where the prices come from.
type ExitPrices struct {
	Source string `json:"source"`
	Bar    string `json:"bar"`
	Same   bool   `json:"same"`  // the market that was traded; false: another venue's price of the same share or coin
	Split  bool   `json:"split"` // restated for a share split
}

var (
	exitDays      = []int{1, 5, 20}
	exitLeverages = []float64{1, 2, 3, 5, 10}
)

const (
	exitVersion  = "1"                // part of the print: a change of the rules reads everything again
	exitReads    = 20                 // candle reads of one background pass
	exitRecheck  = 6 * time.Hour      // of a trade whose 20 days are not over
	exitGiveUp   = 3 * 24 * time.Hour // a price still missing this long after the 20th day is not coming
	exitFundable = 24 * time.Hour     // held this long, a trade's own funding says what more of it would have cost
)

// clock is when a trade's days end.
type clock struct {
	city  string
	days  []time.Time // of exitDays; zero = past the calendar
	known bool        // false: no calendar covers the exit
	until time.Time   // the calendar's end; zero = none
}

func (c clock) unit() string {
	if c.city == "" {
		return "day"
	}
	return "trading day"
}

func clockOf(info market.AssetInfo, closed time.Time) clock {
	last := exitDays[len(exitDays)-1]
	c := clock{days: make([]time.Time, len(exitDays)), known: true}
	venue := sessionVenue(info)
	if venue == "" {
		for i, n := range exitDays {
			c.days[i] = closed.Add(time.Duration(n) * 24 * time.Hour)
		}
		return c
	}
	c.city = market.Cities[venue]
	closes, ok := market.SessionCloses(venue, closed, last)
	c.known = ok
	for i, n := range exitDays {
		if n <= len(closes) {
			c.days[i] = closes[n-1]
		}
	}
	if end, err := time.Parse(time.DateOnly, market.LastVerified()[venue]); err == nil {
		c.until = end.AddDate(0, 0, 1)
	}
	return c
}

// state is whether day i has a price to look for.
func (c clock) state(i int, now time.Time) string {
	switch at := c.days[i]; {
	case !at.IsZero() && now.Before(at), at.IsZero() && c.known && now.Before(c.until):
		return "later"
	case at.IsZero():
		return "unknown"
	}
	return "measured"
}

func (c clock) over(now time.Time) bool { return c.state(len(c.days)-1, now) != "later" }

// blank is t's review before any price: what a trade without one shows.
func blank(t *Trade, c clock, now time.Time) ExitReview {
	x := ExitReview{Status: "unknown", Unit: c.unit(), City: c.city, Days: []ExitDay{}, Rungs: []Rung{}, Notes: []string{}, Own: Rung{Status: "unknown"}}
	for i, n := range exitDays {
		d := ExitDay{Day: n, Status: c.state(i, now), Held: "unknown"}
		if d.Status == "measured" {
			d.Status = "unknown"
		}
		if at := c.days[i]; !at.IsZero() {
			d.At = &at
		}
		x.Days = append(x.Days, d)
	}
	if t.Leverage != nil {
		x.Own.Leverage = *t.Leverage
	}
	return x
}

func (x *ExitReview) fail(why string) {
	x.Status, x.Reason, x.Verdict = "unknown", why, unknownVerdict(why)
}

// noReview is why t has none, whatever the prices say; "" when it can have one.
func noReview(t *Trade, now time.Time) (info market.AssetInfo, c clock, why string) {
	if t.Status != "closed" {
		return info, c, t.Status
	}
	info, ok := market.Lookup(t.Symbol)
	if !ok {
		return info, c, "symbol"
	}
	if c = clockOf(info, *t.ClosedAt); !c.known {
		return info, c, "calendar"
	}
	return info, c, ""
}

// exitBar is the smallest candle that still reaches back from now to the trade's entry, and covers it up to end in one read.
// Hyperliquid keeps 5,000 of a size, Yahoo two years of hourly ones (and converts those at today's exchange rate, so a
// share in another currency is read by the day).
func exitBar(info market.AssetInfo, opened, end, now time.Time) string {
	age, length := now.Sub(opened), end.Sub(opened)
	const day = 24 * time.Hour
	switch {
	case info.QuoteFeed():
		if info.Listing != nil && info.Listing.LocalCurrency == "USD" && age < 700*day && length < 400*day {
			return "1h"
		}
		return "1d"
	case age < 200*day && length < 115*day:
		return "1h"
	case age < 800*day && length < 460*day:
		return "4h"
	}
	return "1d"
}

// review plays t over bars, which reach from before its entry to its 20th day or to now.
func review(t *Trade, info market.AssetInfo, c clock, bar string, bars []market.Candle, splits func() ([]yahoo.Split, error), now time.Time) (x ExitReview, again bool) {
	x = blank(t, c, now)
	size := market.BarSeconds(bar)
	onPopdex := strings.HasPrefix(t.ID, "r_popdex:")
	x.Prices = ExitPrices{Source: info.VenueName(), Bar: bar, Same: t.Account == Paper || onPopdex && info.Venue == market.PopdexVenue ||
		strings.HasPrefix(t.ID, "r_binance:") && info.Venue == market.BinanceFuturesVenue}
	terms, listed := paper.TradedMargin(info.Symbol)
	if onPopdex || !listed {
		terms, listed = paper.PopdexMargin(info.Symbol)
	}
	fee := entryFee(t)
	if fee == 0 {
		fee = terms.FeeRate
	}
	s := stayOf(t, fee)
	x.Exit, x.Qty, x.Exits = s.exit, s.qty, s.exits

	spans, split, covered, reason, again := align(spansOf(info, bar, bars, now), t.fills, pathGap(info, bar), splits)
	if reason != "" {
		if reason == "candles" && c.state(0, now) == "later" { // no bar has ended since
			x.Status, x.Verdict = "waiting", soonVerdict(c)
			return x, true
		}
		x.fail(reason)
		return x, again
	}
	x.Status, x.Prices.Split = "measured", split

	dir, closed := t.sign(), t.ClosedAt.Unix()
	marks := make([]int, len(exitDays))
	for i := range x.Days {
		d := &x.Days[i]
		if marks[i] = -1; c.state(i, now) != "measured" {
			continue
		}
		if marks[i] = markAt(spans, c.days[i], size); marks[i] < 0 || spans[marks[i]].to <= closed {
			marks[i], again = -1, true
			continue
		}
		price := spans[marks[i]].c
		d.Status, d.Price = "measured", &price
		d.MovePct, d.Usd = new(dir*(price/s.exit-1)*100), new(dir*(price-s.exit)*s.qty)
	}
	last := marks[len(marks)-1]
	over := last >= 0
	if !over && c.over(now) { // the 20th day has no price: stop where the last bar before it ends
		for i, b := range spans {
			if at := c.days[len(c.days)-1]; at.IsZero() || b.to <= at.Unix() {
				last = i
			}
		}
	} else if !over {
		last = len(spans) - 1
	}

	// The account's own money rules. A paper account on standard rules has no leverage and is never liquidated.
	plain := t.Account == Paper && t.Leverage == nil && t.StopsKnown
	wiped := t.ExitSource == "liquidation"
	p := path{legs: s.legs, spans: spans, dir: dir, terms: terms, fee: fee, closed: closed}
	funding := ""
	if !plain {
		base := terms.BaseFunding
		if base == 0 {
			stand, _ := paper.PopdexMargin(info.Symbol)
			base = stand.BaseFunding
		}
		p.after, funding = max(dir*base, 0), "base"
		p.during = p.after
		if !t.FundingMissing && s.turnover > 0 {
			p.during = -t.Funding / (s.turnover / 3600)
			if t.ClosedAt.Sub(t.OpenedAt) >= exitFundable { // a cost only: that it would have gone on being paid is a guess
				p.after, funding = max(p.during, 0), "own"
			}
		}
	}

	afterUsd := 0.0
	kept := t.Pnl
	if d := x.Days[len(x.Days)-1]; d.Usd != nil {
		afterUsd = *d.Usd
		kept += afterUsd
	}
	if covered && last >= 0 && spans[last].to > closed {
		x.AsOf, x.Over = new(time.Unix(spans[last].to, 0).UTC()), over
		if over {
			x.AsOf = new(c.days[len(c.days)-1])
		}
		full := p.walk(0, false, last)
		kept = full.pnl
		x.Own = p.own(t, plain, wiped, last, full)
		if (t.Pnl < 0 || wiped) && !plain {
			most := float64(terms.MaxLeverage)
			if t.Leverage != nil {
				most = math.Nextafter(*t.Leverage, 0)
			}
			for _, l := range exitLeverages {
				if l <= most {
					x.Rungs = append(x.Rungs, rungOf(l, p.play, last))
				}
			}
		}
	} else if wiped {
		x.Own.Status, x.Own.At, x.Own.Pnl, x.Own.Real = "liquidated", t.ClosedAt, t.Pnl, true
	} else if plain {
		x.Own.Status = "survived"
	}
	for i := range x.Days {
		d := &x.Days[i]
		switch {
		case d.Status != "measured":
		case x.Own.Status == "survived":
			d.Held = "yes"
		case x.Own.Status == "liquidated" && x.Own.At.After(*d.At):
			d.Held = "yes"
		case x.Own.Status == "liquidated":
			d.Held = "no"
		}
	}
	x.Notes = exitNotes(&x, info, terms, listed, funding, covered, plain, wiped, t)

	switch end := x.Days[len(x.Days)-1]; {
	case t.ExitSource == "adl" || t.ExitSource == "delisting":
		x.Reason, x.Verdict = "forced", unknownVerdict("forced")
	case end.Status == "later":
		x.Verdict = soonVerdict(c)
	case end.Status == "unknown":
		x.Reason, x.Verdict = "day", unknownVerdict("day")
	default:
		o := outcome{symbol: t.Symbol, thing: "price", later: "20 " + c.unit() + "s later", pnl: t.Pnl, liquidated: wiped, afterPct: *end.MovePct, afterUsd: afterUsd,
			entryPct: dir * (*end.Price/t.Entry - 1) * 100, kept: kept, long: dir > 0, own: x.Own, rungs: x.Rungs}
		if info.Class == market.Stock {
			o.thing = "stock"
		}
		if !plain {
			o.before = ", before funding"
		}
		x.Verdict = judge(o)
		if x.Verdict.ID != "unknown" {
			x.Verdict.Estimate = x.Verdict.Estimate || !x.Prices.Same
		}
	}
	return x, again
}

// own is the trade's position kept at the leverage it had.
func (p *path) own(t *Trade, plain, wiped bool, last int, full fate) Rung {
	r := Rung{Status: "survived", Pnl: full.pnl}
	if t.Leverage != nil {
		r.Leverage = *t.Leverage
	}
	switch {
	case wiped:
		r.Status, r.At, r.Pnl, r.Real = "liquidated", t.ClosedAt, t.Pnl, true
	case plain:
	case t.Leverage == nil: // what lasts at the most the venue allows lasts at less
		if status, _ := p.play(float64(p.terms.MaxLeverage), last); status != "survived" {
			r.Status, r.Pnl = "unknown", 0
		}
	default:
		r = rungOf(*t.Leverage, p.play, last)
		if r.Status == "liquidated" && !r.At.After(*t.ClosedAt) {
			r.Status, r.At, r.Pnl = "backed", nil, 0
		}
	}
	return r
}

func rungOf(leverage float64, play func(float64, int) (string, fate), last int) Rung {
	status, f := play(leverage, last)
	r := Rung{Leverage: leverage, Status: status, Pnl: f.pnl, Margin: f.margin}
	switch status {
	case "liquidated":
		r.At = new(time.Unix(f.at, 0).UTC())
	case "unclear":
		r.Pnl = 0
	}
	return r
}

func exitNotes(x *ExitReview, info market.AssetInfo, terms paper.PerpMargin, listed bool, funding string, covered, plain, wiped bool, t *Trade) []string {
	var out []string
	add := func(format string, a ...any) { out = append(out, fmt.Sprintf(format, a...)) }
	if x.City != "" {
		add("Day 1 is the first session in %s that opens after your exit. Each price is the market's own at that session's close.", x.City)
	} else {
		add("This market never closes, so a day is 24 hours, counted from your exit.")
	}
	if n := t.Adds; n > 0 || x.Exits > 1 {
		add("The position is what you held after your last entry, %s. Its exit price is the average of what you closed after that.", trimQty(x.Qty))
	}
	if !x.Prices.Same {
		add("Prices are %s's, not those of the market you traded, so they are close and not exact.", x.Prices.Source)
	}
	if info.QuoteFeed() && t.Account == Real {
		add("They stop when the exchange closes. A perpetual moves at night and on weekends too, so a liquidation there would be missed here.")
	}
	if x.Prices.Split {
		add("Prices are restated for a share split, so they compare with yours.")
	}
	if !covered {
		add("There are no prices back to your entry, so what other leverage would have done is not known.")
	}
	if !covered || plain {
		return out
	}
	stand := ""
	if !listed {
		stand = ", which doesn't list it, so its rules for large US stocks stand in"
	}
	add("Whether it would have lasted is an estimate, from %s bars and the margin rules %s has now%s. Only the position's own margin counts, not the rest of the account, and your stop is left out.", barWords[x.Prices.Bar], terms.Venue, stand)
	switch funding {
	case "own":
		add("Funding after your exit is taken to cost what it did while you held it.")
	case "base":
		add("Funding after your exit is taken at the usual base rate.")
	}
	if t.FundingMissing {
		add("What funding really cost you is not known, so the base rate stands in there too.")
	}
	if t.Leverage == nil && !wiped {
		add("The leverage of this trade is not known.")
	}
	return out
}

var barWords = map[string]string{"1h": "hourly", "4h": "four-hour", "1d": "daily"}

func trimQty(x float64) string {
	return strings.TrimRight(strings.TrimRight(fmt.Sprintf("%.4f", x), "0"), ".")
}

// print names everything a review was made from but the prices.
func (t *Trade) print() string {
	h := sha256.New()
	fmt.Fprint(h, exitVersion, t.ID, t.ClosedAt.UnixMicro(), t.ExitSource, t.Funding, t.FundingMissing)
	if t.Leverage != nil {
		fmt.Fprint(h, *t.Leverage)
	}
	for _, f := range t.fills {
		fmt.Fprint(h, "|", f.ID, f.Side, f.Qty, f.Price, f.Fee, f.At.UnixMicro())
	}
	return hex.EncodeToString(h.Sum(nil)[:12])
}

// batch is trades of one market whose bars one read covers.
type batch struct {
	info       market.AssetInfo
	bar        string
	from, end  time.Time
	trades     []*Trade
	clocks     []clock
	now        time.Time
	candleSize time.Duration
}

// batches groups trades (which all can have a review) so that a market's candles are read once and not once a trade.
func batches(trades []*Trade, now time.Time) []*batch {
	var out []*batch
	for _, t := range trades {
		info, c, _ := noReview(t, now)
		end := now
		if at := c.days[len(c.days)-1]; !at.IsZero() && at.Before(now) {
			end = at
		}
		bar := exitBar(info, t.OpenedAt, end, now)
		size := time.Duration(market.BarSeconds(bar)) * time.Second
		end = end.Add(size) // the bar around the 20th close
		joined := false
		for _, b := range out {
			from, to := b.from, b.end
			if t.OpenedAt.Before(from) {
				from = t.OpenedAt
			}
			if end.After(to) {
				to = end
			}
			if b.info.Symbol == info.Symbol && b.bar == bar && int(to.Sub(from)/size)+2 <= maxCandleRead {
				b.from, b.end, b.trades, b.clocks, joined = from, to, append(b.trades, t), append(b.clocks, c), true
				break
			}
		}
		if !joined {
			out = append(out, &batch{info: info, bar: bar, from: t.OpenedAt, end: end, trades: []*Trade{t}, clocks: []clock{c}, now: now, candleSize: size})
		}
	}
	return out
}

// readBatch reads b's candles once, reviews its trades and stores what came out.
func (s *Service) readBatch(ctx context.Context, userID string, b *batch) ([]ExitReview, error) {
	select {
	case s.reads <- struct{}{}:
		defer func() { <-s.reads }()
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	ctx, cancel := context.WithTimeout(ctx, readTimeout)
	defer cancel()
	end := b.end
	if end.After(b.now) {
		end = b.now
	}
	bars, err := s.d.Market.CandlesBefore(ctx, b.info.Symbol, b.bar, end, min(int(end.Sub(b.from)/b.candleSize)+2, maxCandleRead))
	if err != nil {
		return nil, err
	}
	out := make([]ExitReview, len(b.trades))
	for i, t := range b.trades {
		// Only this trade's own bars: a hole or a split outside them is not its matter.
		from, to := t.OpenedAt.Add(-b.candleSize).Unix(), b.now.Unix()
		if b.info.QuoteFeed() {
			from -= feedGap
		}
		if at := b.clocks[i].days[len(exitDays)-1]; !at.IsZero() {
			to = min(to, at.Add(b.candleSize).Unix())
		}
		mine := make([]market.Candle, 0, len(bars))
		for _, x := range bars {
			if x.T >= from && x.T <= to {
				mine = append(mine, x)
			}
		}
		x, again := review(t, b.info, b.clocks[i], b.bar, mine, s.splitsOf(ctx, b.info), b.now)
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if err := s.storeExit(ctx, userID, t, x, nextLook(b.clocks[i], b.candleSize, again, b.now)); err != nil {
			return nil, err
		}
		out[i] = x
	}
	return out, nil
}

// splitsOf reads the share splits of a market's listing; nil for one without a share, where there are none.
func (s *Service) splitsOf(ctx context.Context, info market.AssetInfo) func() ([]yahoo.Split, error) {
	ticker := ""
	switch {
	case info.QuoteFeed():
		ticker = info.Pair
	case info.Listing != nil:
		ticker = info.Listing.Yahoo
	}
	if ticker == "" || info.Class != market.Stock {
		return nil
	}
	return func() ([]yahoo.Split, error) {
		if y, ok := s.d.YahooSource().(yahoo.FundamentalsSource); ok {
			return y.Splits(ctx, ticker)
		}
		return nil, yahoo.ErrUnavailable
	}
}

// nextLook is when a review is worth another read; nil when nothing in it will change any more.
func nextLook(c clock, size time.Duration, again bool, now time.Time) *time.Time {
	end := c.days[len(c.days)-1]
	if c.over(now) && !end.IsZero() && (!again && !now.Before(end.Add(size)) || now.After(end.Add(exitGiveUp))) {
		return nil
	}
	next := now.Add(exitRecheck)
	for _, at := range c.days {
		if at = at.Add(size); at.After(now) && at.Before(next) {
			next = at
		}
	}
	return &next
}

func (s *Service) storeExit(ctx context.Context, userID string, t *Trade, x ExitReview, next *time.Time) error {
	verdict, err := json.Marshal(x.Verdict)
	if err != nil {
		return err
	}
	body, err := json.Marshal(x)
	if err != nil {
		return err
	}
	ctx, cancel := app.Cleanup(ctx)
	defer cancel()
	_, err = s.d.DB.Exec(ctx, `insert into journal_exits (user_id, trade_id, print, verdict, review, next_at) values ($1, $2, $3, $4, $5, $6)
		on conflict (user_id, trade_id) do update set print = excluded.print, verdict = excluded.verdict, review = excluded.review,
			next_at = excluded.next_at, measured_at = now()`, userID, t.ID, t.print(), verdict, body, next)
	return err
}

// exitOf is t's review for its own page: the stored one while it is fresh, else read now.
func (s *Service) exitOf(ctx context.Context, userID string, t *Trade) (ExitReview, error) {
	now := s.now()
	_, c, why := noReview(t, now)
	if why != "" {
		x := ExitReview{Status: "unknown", Unit: "day", Days: []ExitDay{}, Rungs: []Rung{}, Notes: []string{}, Own: Rung{Status: "unknown"}}
		if why == "calendar" {
			x = blank(t, c, now)
		}
		x.fail(why)
		return x, nil
	}
	var mark string
	var old ExitReview
	var next *time.Time
	err := s.d.DB.QueryRow(ctx, "select print, review, next_at from journal_exits where user_id = $1 and trade_id = $2", userID, t.ID).Scan(&mark, &old, &next)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return old, err
	}
	stored := err == nil && mark == t.print()
	if stored && (next == nil || now.Before(*next)) {
		return old, nil
	}
	lctx, cancel := context.WithTimeout(ctx, lookTimeout)
	defer cancel()
	got, err := s.readBatch(lctx, userID, batches([]*Trade{t}, now)[0])
	switch {
	case err == nil:
		return got[0], nil
	case ctx.Err() != nil:
		return old, ctx.Err()
	}
	slog.Warn("journal: prices after an exit", "symbol", t.Symbol, "err", err)
	if stored {
		return old, nil // as of its own AsOf, which it says
	}
	x := blank(t, c, now)
	x.Status, x.Verdict = "pending", Verdict{ID: "unknown", Title: "Not known yet", Text: "The prices could not be read just now."}
	return x, nil
}

// Exits is the summary of the closed trades f picks. What has not been read yet is read in the background, a market
// at a time, and counted in Pending meanwhile.
func (s *Service) Exits(ctx context.Context, userID string, f Filter) (ExitSummary, error) {
	h, err := s.load(ctx, userID, f.account())
	if err != nil {
		return ExitSummary{}, err
	}
	f.Status, f.Limit = "closed", 0
	picked, now := h.pick(f), s.now()
	out := newExitSummary(h.account)
	out.Closed, out.Older = len(picked), max(len(picked)-exitLast, 0)
	picked = picked[:len(picked)-out.Older]

	type row struct {
		print   string
		verdict Verdict
		next    *time.Time
	}
	ids := make([]string, len(picked))
	for i := range picked {
		ids[i] = picked[i].ID
	}
	stored := map[string]row{}
	rows, err := s.d.DB.Query(ctx, "select trade_id, print, verdict, next_at from journal_exits where user_id = $1 and trade_id = any($2)", userID, ids)
	if err != nil {
		return ExitSummary{}, err
	}
	var id string
	var r row
	if _, err := pgx.ForEachRow(rows, []any{&id, &r.print, &r.verdict, &r.next}, func() error {
		stored[id] = r
		r = row{}
		return nil
	}); err != nil {
		return ExitSummary{}, err
	}
	var todo []*Trade
	for i := range picked {
		t := &picked[i]
		_, c, why := noReview(t, now)
		switch r, ok := stored[t.ID]; {
		case why != "":
			out.add(t, unknownVerdict(why))
		case !c.over(now):
			out.add(t, Verdict{ID: "soon"})
		case ok && r.print == t.print() && (r.next == nil || now.Before(*r.next)):
			out.add(t, r.verdict)
		default:
			todo = append(todo, t)
			out.add(t, Verdict{})
		}
	}
	out.close()
	if !s.readSoon(ctx, userID, batches(todo, now)) {
		out.Unknown, out.Pending = out.Unknown+out.Pending, 0 // the source failed: nothing to wait for now
	}
	return *out, nil
}

// readSoon reads up to exitReads batches in the background, one pass per user at a time. After a pass with a failure it
// rests a while, and reports false.
func (s *Service) readSoon(ctx context.Context, userID string, todo []*batch) bool {
	if len(todo) == 0 {
		return true
	}
	key := "exits " + userID // measuring and resting hold users' ids for the excursions
	s.mu.Lock()
	busy, rest := s.measuring[key], time.Now().Before(s.resting[key])
	if !busy && !rest {
		s.measuring[key] = true
	}
	s.mu.Unlock()
	if rest || busy {
		return !rest
	}
	free := func(failed bool) {
		s.mu.Lock()
		defer s.mu.Unlock()
		delete(s.measuring, key)
		if delete(s.resting, key); failed {
			s.resting[key] = time.Now().Add(restAfter)
		}
	}
	wctx, done, ok := s.d.Tasks.Begin("journal_exits", ctx)
	if !ok {
		free(false)
		return false
	}
	s.work.Go(func() {
		failed := map[string]bool{} // markets: one that can't be read must not hold up the others
		defer done()
		defer func() {
			if v := recover(); v != nil {
				slog.Error("journal: exit read panicked", "err", v)
				failed["panic"] = true
			}
			free(len(failed) > 0)
		}()
		for _, b := range todo[:min(len(todo), exitReads)] {
			if failed[b.info.Symbol] {
				continue
			}
			_, err := s.readBatch(wctx, userID, b)
			if wctx.Err() != nil {
				return
			}
			if err != nil {
				slog.Warn("journal: prices after exits", "symbol", b.info.Symbol, "err", err)
				if failed[b.info.Symbol] = true; len(failed) == maxFailed {
					return
				}
			}
		}
	})
	return true
}

func (s *Service) handleExit(w http.ResponseWriter, r *http.Request) error {
	t, err := s.owned(r)
	if err != nil {
		return err
	}
	x, err := s.exitOf(r.Context(), httpx.UserID(r.Context()), t)
	if err != nil {
		return err
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"exit": x})
	return nil
}

func (s *Service) handleExits(w http.ResponseWriter, r *http.Request) error {
	f, err := readFilter(r)
	if err != nil {
		return err
	}
	out, err := s.Exits(r.Context(), httpx.UserID(r.Context()), f)
	if err != nil {
		return err
	}
	httpx.JSON(w, http.StatusOK, out)
	return nil
}
