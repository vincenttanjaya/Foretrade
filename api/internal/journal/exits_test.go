package journal

import (
	"errors"
	"math"
	"math/rand/v2"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/vincenttanjaya/Foretrade/api/internal/market"
	"github.com/vincenttanjaya/Foretrade/api/internal/paper"
	"github.com/vincenttanjaya/Foretrade/api/internal/yahoo"
)

// opened is Monday 2026-10-05, 15:00 UTC: New York is open. The 1st, 5th and 20th session after an exit that day close
// on Oct 6, Oct 12 and Nov 2 (an hour later in UTC by then).
var opened = time.Date(2026, 10, 5, 15, 0, 0, 0, time.UTC)

var (
	day1  = time.Date(2026, 10, 6, 20, 0, 0, 0, time.UTC)
	day5  = time.Date(2026, 10, 12, 20, 0, 0, 0, time.UTC)
	day20 = time.Date(2026, 11, 2, 21, 0, 0, 0, time.UTC)
	later = time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
)

// point is a price reached at an hour after opened; tape draws hourly bars straight from one to the next.
type point struct{ hour, price float64 }

func tape(points ...point) (bars []market.Candle) {
	at := func(h float64) float64 {
		for i := 1; i < len(points); i++ {
			if a, b := points[i-1], points[i]; h <= b.hour {
				return a.price + (b.price-a.price)*(h-a.hour)/(b.hour-a.hour)
			}
		}
		return points[len(points)-1].price
	}
	for h := -5.0; h < 24*32; h++ {
		o, c := at(math.Max(h, 0)), at(math.Max(h+1, 0))
		bars = append(bars, market.Candle{T: opened.Unix() + int64(h)*3600, O: o, H: max(o, c), L: min(o, c), C: c})
	}
	return bars
}

func hoursIn(h float64) time.Time { return opened.Add(time.Duration(h * float64(time.Hour))) }

// deal is a trade from fills given as {hour, signed quantity, price}.
func deal(t *testing.T, account, symbol string, leverage float64, exitSource string, fills ...[3]float64) *Trade {
	t.Helper()
	var in []Fill
	for i, f := range fills {
		x := Fill{ID: string(rune('a' + i)), Account: account, Symbol: symbol, Side: "buy", Qty: math.Abs(f[1]), Price: f[2], At: hoursIn(f[0]), Source: "manual", StopsKnown: account == Paper}
		if f[1] < 0 {
			x.Side = "sell"
		}
		if leverage > 0 {
			x.Leverage = &leverage
		}
		if i == len(fills)-1 && exitSource != "" {
			x.Source = exitSource
		}
		in = append(in, x)
	}
	trades, _ := Rebuild(in, nil, nil)
	if len(trades) != 1 || trades[0].Status != "closed" {
		t.Fatalf("not one closed trade: %+v", trades)
	}
	return &trades[0]
}

func reviewed(t *testing.T, d *Trade, bars []market.Candle, now time.Time, splits ...yahoo.Split) ExitReview {
	t.Helper()
	x, _ := reviewWith(t, d, bars, now, func() ([]yahoo.Split, error) { return splits, nil })
	return x
}

func reviewWith(t *testing.T, d *Trade, bars []market.Candle, now time.Time, splits func() ([]yahoo.Split, error)) (ExitReview, bool) {
	t.Helper()
	info, c, why := noReview(d, now)
	if why != "" {
		t.Fatalf("no review: %s", why)
	}
	if info.Listing == nil {
		splits = nil
	}
	return review(d, info, c, "1h", bars, splits, now)
}

func within(a, b, by float64) bool { return math.Abs(a-b) <= by }

func rungAt(x ExitReview, leverage float64) Rung {
	for _, r := range x.Rungs {
		if r.Leverage == leverage {
			return r
		}
	}
	return Rung{Status: "absent"}
}

func TestExitVerdicts(t *testing.T) {
	long := func(leverage, exit float64, source string) *Trade {
		return deal(t, Paper, "NVDA", leverage, source, [3]float64{.5, 10, 100}, [3]float64{4.5, -10, exit})
	}
	short := func(leverage, exit float64, source string) *Trade {
		return deal(t, Paper, "NVDA", leverage, source, [3]float64{.5, -10, 100}, [3]float64{4.5, 10, exit})
	}
	// Down to a low within 4 hours, on to where it stands on the 6th day, then to its price from the 25th day on.
	to := func(low, mid, end float64) []market.Candle {
		return tape(point{0, 100}, point{1, 100}, point{4, low}, point{5, low}, point{24 * 6, mid}, point{24 * 25, end})
	}
	for name, c := range map[string]struct {
		trade *Trade
		bars  []market.Candle
		want  string
		says  string
		own   string
	}{
		"liquidated, and it came back":              {long(20, 97, "liquidation"), to(97, 104, 110), "leverage", "At 10× the same position would have survived", "liquidated"},
		"liquidated, came back after a deeper fall": {long(20, 97, "liquidation"), to(97, 85, 110), "leverage", "At 5× the same position would have survived", "liquidated"},
		"liquidated, and it stayed down":            {long(20, 97, "liquidation"), to(97, 90, 88), "stock", "12.0% below your entry", "liquidated"},
		"stopped out, it went on falling":           {long(5, 97, "stop_loss"), to(97, 92, 90), "right", "kept going against you", "survived"},
		"stopped out, it got half of it back":       {long(5, 95, "stop_loss"), to(95, 96, 98), "stock", "$30.00 less", "survived"},
		"stopped out, it hardly moved":              {long(5, 95, "stop_loss"), to(95, 95, 95.3), "stock", "about where you got out", "survived"},
		"stopped out, it came back":                 {long(5, 97, "stop_loss"), to(97, 99, 108), "early", "$110.00 more", "survived"},
		"stopped out, no room to wait":              {long(20, 98, "stop_loss"), to(98, 90, 108), "leverage", "at 20× the position would have been liquidated on Oct", "liquidated"},
		"won, and it fell after":                    {long(5, 106, ""), to(106, 104, 100), "right", "cost you $60.00", "survived"},
		"won, and it went on":                       {long(5, 106, ""), to(106, 110, 120), "early", "$140.00 more", "survived"},
		"won, and it went on through a crash":       {long(20, 106, ""), to(106, 90, 120), "right", "liquidated on Oct", "liquidated"},
		"won, and it stayed there":                  {long(5, 106, ""), to(106, 107, 106.5), "close", "within 1%", "survived"},
		"short, liquidated, and it came back":       {short(20, 103, "liquidation"), to(103, 104, 90), "leverage", "10.0% below your entry", "liquidated"},
		"short, stopped out, it went on rising":     {short(5, 103, "stop_loss"), to(103, 106, 110), "right", "above your exit", "survived"},
		"short, won and it went on":                 {short(5, 95, ""), to(95, 90, 80), "early", "15.8% below your exit", "survived"},
	} {
		x := reviewed(t, c.trade, c.bars, later)
		if x.Verdict.ID != c.want || !strings.Contains(x.Verdict.Text, c.says) || x.Own.Status != c.own || !x.Over {
			t.Errorf("%s: %+v, own %+v, rungs %+v", name, x.Verdict, x.Own, x.Rungs)
		}
		for i, at := range []time.Time{day1, day5, day20} {
			if d := x.Days[i]; d.Status != "measured" || !d.At.Equal(at) {
				t.Errorf("%s: day %d is %+v", name, d.Day, d)
			}
		}
	}
}

func TestExitDaysAndLadder(t *testing.T) {
	d := deal(t, Paper, "NVDA", 20, "liquidation", [3]float64{.5, 10, 100}, [3]float64{4.5, -10, 97})
	x := reviewed(t, d, tape(point{0, 100}, point{1, 100}, point{4, 97}, point{48, 85}, point{24 * 25, 110}), later)
	if x.City != "New York" || x.Unit != "trading day" || !x.Prices.Same || x.Prices.Source != "Hyperliquid" {
		t.Errorf("clock and prices: %+v", x)
	}
	last := x.Days[2]
	if !within(*last.Price, 110, 1e-9) || !within(*last.MovePct, 13.402, .001) || !within(*last.Usd, 130, 1e-9) || last.Held != "no" {
		t.Errorf("day 20: %+v", last)
	}
	// 10× has 10% behind it and 5× 20%, against a fall of 15% with 3% maintenance.
	for l, want := range map[float64]string{1: "survived", 2: "survived", 3: "survived", 5: "survived", 10: "liquidated", 20: "absent"} {
		if got := rungAt(x, l); got.Status != want {
			t.Errorf("%v×: %+v", l, got)
		}
	}
	ten, five := rungAt(x, 10), rungAt(x, 5)
	if ten.At == nil || !ten.At.After(*d.ClosedAt) || ten.At.After(day1) || !within(ten.Pnl, -70, 8) || !within(ten.Margin, 100, 1e-9) {
		t.Errorf("10×: %+v", ten)
	}
	// 28 days of the base rate, 0.015% a day, and both fees off the $100 it made.
	if !within(five.Pnl, 100-.35-.32-28*24*10*98*.00005/8, .5) || five.Pnl != rungAt(x, 1).Pnl || !within(five.Margin, 200, 1e-9) {
		t.Errorf("5×: %+v", five)
	}
	if !x.Own.Real || x.Own.Pnl != d.Pnl {
		t.Errorf("own: %+v", x.Own)
	}
}

func TestExitReviewNeverLooksPastTheDay(t *testing.T) {
	d := deal(t, Paper, "NVDA", 10, "stop_loss", [3]float64{.5, 10, 100}, [3]float64{4.5, -10, 97})
	bars := tape(point{0, 100}, point{4, 97}, point{24 * 25, 90})
	want := reviewed(t, d, bars, later)
	for i := range bars {
		if bars[i].T >= day20.Unix() {
			bars[i] = market.Candle{T: bars[i].T, O: 500, H: 500, L: 500, C: 500}
		}
	}
	if got := reviewed(t, d, bars, later); !reflect.DeepEqual(got, want) {
		t.Errorf("prices after the 20th day changed the review:\n%+v\n%+v", got, want)
	}
	// What the price did best in between is not in the verdict either.
	for i := range bars {
		if bars[i].T == day5.Unix() {
			bars[i].H = 140
		}
	}
	if got := reviewed(t, d, bars, later); got.Verdict != want.Verdict {
		t.Errorf("a spike in between changed the verdict: %+v", got.Verdict)
	}
}

func TestExitReviewInsideItsWindow(t *testing.T) {
	d := deal(t, Paper, "NVDA", 10, "stop_loss", [3]float64{.5, 10, 100}, [3]float64{4.5, -10, 97})
	bars := tape(point{0, 100}, point{4, 97}, point{24 * 25, 90})
	now := day5.Add(-time.Hour)
	x, again := reviewWith(t, d, bars, now, nil)
	if again || x.Verdict.ID != "soon" || !strings.Contains(x.Verdict.Text, "Nov 2") || x.Over || x.AsOf == nil || x.AsOf.After(now) {
		t.Errorf("in the window: %+v", x)
	}
	if x.Days[0].Status != "measured" || x.Days[1].Status != "later" || x.Days[1].Price != nil || x.Days[2].Status != "later" || !x.Days[2].At.Equal(day20) {
		t.Errorf("days: %+v", x.Days)
	}
	if r := rungAt(x, 5); r.Status != "survived" {
		t.Errorf("so far: %+v", r)
	}
	_, c, _ := noReview(d, now)
	if next := nextLook(c, time.Hour, false, now); next == nil || !next.Equal(day5.Add(time.Hour)) {
		t.Errorf("next look: %v", next)
	}
	if next := nextLook(c, time.Hour, false, day20.Add(time.Hour)); next != nil {
		t.Errorf("after the 20th day: %v", next)
	}
	if next := nextLook(c, time.Hour, true, day20.Add(time.Hour)); next == nil {
		t.Error("a price still missing is not looked for again")
	}
	if next := nextLook(c, time.Hour, true, day20.Add(4*24*time.Hour)); next != nil {
		t.Errorf("looked for for ever: %v", next)
	}

	// Minutes after the exit no bar has ended.
	if x, _ := reviewWith(t, d, nil, d.ClosedAt.Add(5*time.Minute), nil); x.Status != "waiting" || x.Verdict.ID != "soon" {
		t.Errorf("just closed: %+v", x)
	}
	// The source has nothing for those days: unknown, never zero.
	x, again = reviewWith(t, d, bars[:24*5], later, nil)
	if !again || x.Days[0].Status != "measured" || x.Days[2].Status != "unknown" || x.Days[2].Price != nil || x.Verdict.ID != "unknown" || x.Reason != "day" || x.Over {
		t.Errorf("no price for day 20: %+v", x)
	}
	if x, _ := reviewWith(t, d, nil, later, nil); x.Status != "unknown" || x.Reason != "candles" || len(x.Rungs) != 0 {
		t.Errorf("no prices: %+v", x)
	}
}

func TestExitReviewOfStagedAndSplitUpTrades(t *testing.T) {
	// 10 at 100, 5 of them out at 104, 10 more at 98, then out in three parts.
	d := deal(t, Paper, "NVDA", 5, "", [3]float64{.5, 10, 100}, [3]float64{2.5, -5, 104}, [3]float64{4.5, 10, 98}, [3]float64{6.5, -5, 96}, [3]float64{7.5, -5, 97}, [3]float64{8.5, -5, 95})
	x := reviewed(t, d, tape(point{0, 100}, point{1, 100}, point{2, 104}, point{3, 104}, point{4, 98}, point{5, 98}, point{6, 96}, point{7, 96.5}, point{8, 95.5}, point{24 * 25, 110}), later)
	if x.Exits != 3 || !within(x.Qty, 15, 1e-9) || !within(x.Exit, 96, 1e-9) || !within(*x.Days[2].Usd, 14*15, 1e-6) {
		t.Errorf("the position after the last entry: %+v", x)
	}
	// 5 made $4 each; the 15 kept cost (5×100+10×98)/15.
	want := 20 + 15*110.0 - 1480
	if x.Own.Status != "survived" || !within(x.Own.Pnl, want, 10) || x.Own.Pnl >= want || !within(x.Own.Margin, 100+196, 1e-6) && !within(x.Own.Margin, 200, 1e-6) {
		t.Errorf("own: %+v, want just under %v", x.Own, want)
	}
	if x.Verdict.ID != "early" {
		t.Errorf("verdict: %+v", x.Verdict)
	}
}

func TestExitReviewAcrossAShareSplit(t *testing.T) {
	d := deal(t, Paper, "NVDA", 5, "stop_loss", [3]float64{.5, 10, 100}, [3]float64{4.5, -10, 97})
	bars := tape(point{0, 100}, point{4, 97}, point{24 * 25, 110})
	want := reviewed(t, d, bars, later)
	split := yahoo.Split{At: time.Date(2026, 10, 15, 13, 30, 0, 0, time.UTC), Ratio: 10}
	same := func(name string, got ExitReview) {
		t.Helper()
		if !got.Prices.Split || got.Verdict.ID != want.Verdict.ID || !within(*got.Days[2].Usd, *want.Days[2].Usd, 1e-6) || !within(got.Own.Pnl, want.Own.Pnl, 1e-6) {
			t.Errorf("%s: %+v", name, got)
		}
	}
	jump := append([]market.Candle{}, bars...) // a perp that shows the past as it was
	all := append([]market.Candle{}, bars...)  // a source that shows it in today's shares
	for i, b := range bars {
		s := market.Candle{T: b.T, O: b.O / 10, H: b.H / 10, L: b.L / 10, C: b.C / 10}
		if all[i] = s; b.T >= split.At.Unix() {
			jump[i] = s
		}
	}
	same("the jump left in", reviewed(t, d, jump, later, split))
	same("restated", reviewed(t, d, all, later, split))

	// A split nobody lists is a fall; one that can't be ruled out is not known.
	if x := reviewed(t, d, jump, later); x.Prices.Split || x.Verdict.ID != "right" {
		t.Errorf("a real fall: %+v", x.Verdict)
	}
	x, again := reviewWith(t, d, jump, later, func() ([]yahoo.Split, error) { return nil, errors.New("down") })
	if x.Status != "unknown" || x.Reason != "split" || !again || x.Days[2].Price != nil {
		t.Errorf("splits not read: %+v", x)
	}
	if x := reviewed(t, d, all, later); x.Reason != "mismatch" {
		t.Errorf("another price: %+v", x)
	}
	// One while the trade was open: its own quantities don't fit together.
	held := deal(t, Paper, "NVDA", 5, "", [3]float64{.5, 10, 100}, [3]float64{24*12 + .5, -10, 10})
	if x := reviewed(t, held, all, later, split); x.Reason != "split" {
		t.Errorf("split while open: %+v", x)
	}
}

func TestExitReviewWithoutALeverage(t *testing.T) {
	bars := func(low float64) []market.Candle {
		return tape(point{0, 100}, point{4, 97}, point{5, 97}, point{48, low}, point{24 * 25, 110})
	}
	fills := [][3]float64{{.5, 10, 100}, {4.5, -10, 97}}
	// A paper account on standard rules: nothing can liquidate it, and there is no ladder.
	x := reviewed(t, deal(t, Paper, "NVDA", 0, "stop_loss", fills...), bars(60), later)
	if x.Verdict.ID != "early" || x.Verdict.Estimate || x.Own.Status != "survived" || len(x.Rungs) != 0 {
		t.Errorf("standard rules: %+v %+v", x.Verdict, x.Own)
	}
	// A real one that doesn't say. What even the highest on offer would have lasted is known; what it would not, is not.
	shallow := tape(point{0, 100}, point{4, 99}, point{5, 99}, point{24 * 25, 110})
	x = reviewed(t, deal(t, Real, "NVDA", 0, "stop_order", [3]float64{.5, 10, 100}, [3]float64{4.5, -10, 99}), shallow, later)
	if x.Verdict.ID != "early" || !x.Verdict.Estimate || x.Prices.Same || x.Own.Leverage != 0 || x.Own.Status != "survived" {
		t.Errorf("real, shallow: %+v %+v", x.Verdict, x.Own)
	}
	x = reviewed(t, deal(t, Real, "NVDA", 0, "stop_order", fills...), bars(90), later)
	if x.Verdict.ID != "unknown" || x.Own.Status != "unknown" || rungAt(x, 5).Status != "survived" || rungAt(x, 10).Status != "liquidated" || x.Days[2].Held != "unknown" {
		t.Errorf("real, deep: %+v %+v %+v", x.Verdict, x.Own, x.Rungs)
	}
	// The exchange closed it: no exit to judge.
	if x := reviewed(t, deal(t, Real, "NVDA", 0, "adl", fills...), bars(97), later); x.Reason != "forced" || x.Days[2].Status != "measured" {
		t.Errorf("adl: %+v", x)
	}
}

// Prices are those of the market traded only where that exchange prices the symbol.
func TestExitReviewKnowsTheMarketTraded(t *testing.T) {
	info, _ := market.Lookup("NVDA")
	bars := tape(point{0, 100}, point{4, 99}, point{5, 99}, point{24 * 25, 110})
	for _, x := range []struct {
		id, venue string
		same      bool
	}{{"r_popdex:0xa:1", market.PopdexVenue, true}, {"r_binance:NVDAUSDT:1", market.BinanceFuturesVenue, true},
		{"r_binance:BTCUSDT:1", "binance", false}, // its spot market
		{"r_popdex:0xa:1", market.BinanceFuturesVenue, false}, {"r_bitget:1", market.BinanceFuturesVenue, false}, {"r_manual:1", market.PopdexVenue, false}} {
		d := deal(t, Real, "NVDA", 5, "", [3]float64{.5, 10, 100}, [3]float64{4.5, -10, 99})
		d.ID, info.Venue = x.id, x.venue
		got, _ := review(d, info, clockOf(info, *d.ClosedAt), "1h", bars, func() ([]yahoo.Split, error) { return nil, nil }, later)
		if got.Prices.Same != x.same {
			t.Errorf("%+v: %+v", x, got.Prices)
		}
	}
}

func TestExitReviewOfAnAccountThatCarriedIt(t *testing.T) {
	// 20× with only its own margin was gone at 97; the trade lived through 90, so the account stood behind it.
	d := deal(t, Paper, "NVDA", 20, "", [3]float64{.5, 10, 100}, [3]float64{60.5, -10, 95})
	x := reviewed(t, d, tape(point{0, 100}, point{40, 90}, point{60, 95}, point{61, 95}, point{24 * 25, 110}), later)
	if x.Own.Status != "backed" || x.Verdict.ID != "unknown" || x.Days[2].Held != "unknown" || rungAt(x, 3).Status != "survived" {
		t.Errorf("%+v %+v", x.Verdict, x.Own)
	}
}

func TestExitReviewSaysWhenBarsAreTooCoarse(t *testing.T) {
	// The bar of the entry reaches 90: before it, or after?
	d := deal(t, Paper, "NVDA", 20, "stop_loss", [3]float64{.5, 10, 100}, [3]float64{4.5, -10, 98.5})
	bars := tape(point{0, 100}, point{4, 98.5}, point{5, 98.5}, point{24 * 25, 110})
	bars[5].L = 90
	x := reviewed(t, d, bars, later)
	if x.Own.Status != "unclear" || x.Own.Pnl != 0 || x.Verdict.ID != "unknown" || rungAt(x, 5).Status != "survived" {
		t.Errorf("%+v %+v %+v", x.Verdict, x.Own, x.Rungs)
	}
}

func TestExitDaysOfACoinAre24Hours(t *testing.T) {
	d := deal(t, Paper, "ETH", 0, "", [3]float64{.5, 1, 4000}, [3]float64{4.5, -1, 4100})
	x := reviewed(t, d, tape(point{0, 4000}, point{4, 4100}, point{24 * 25, 4500}), later)
	if x.City != "" || x.Unit != "day" || !x.Days[0].At.Equal(d.ClosedAt.Add(24*time.Hour)) || !x.Days[2].At.Equal(d.ClosedAt.Add(480*time.Hour)) || x.Verdict.ID != "early" ||
		!strings.HasPrefix(x.Verdict.Text, "20 days later ETH") {
		t.Errorf("%+v", x)
	}
}

// need is the holding planner's reading of the same path (hold.need): the share of its value a position needed behind it.
func need(p *path) float64 {
	entry, qty := p.legs[0].price, p.legs[0].qty
	value, paid := entry*qty, p.legs[0].fee
	most, clock := 0.0, p.legs[0].at
	for _, s := range p.spans {
		if s.from < p.legs[0].at {
			continue
		}
		rate := p.after
		if s.from < p.closed {
			rate = p.during
		}
		paid += rate * float64(s.to-clock) / 3600 * qty * s.c
		clock = s.to
		worst := s.l
		if p.dir < 0 {
			worst = s.h
		}
		most = max(most, (paid+p.dir*(entry-worst)*qty+p.terms.Maintenance(worst*qty))/value)
	}
	return most
}

func TestReplayAgreesWithTheHoldingPlanner(t *testing.T) {
	rng := rand.New(rand.NewPCG(7, 11))
	terms, _ := paper.PopdexMargin("NVDA")
	for range 2000 {
		p := path{terms: terms, fee: terms.FeeRate, dir: 1, after: rng.Float64() * 1e-5, during: rng.Float64() * 1e-5}
		if rng.IntN(2) == 0 {
			p.dir = -1
		}
		price := 100.0
		for i := range 60 {
			o := price
			price *= math.Exp(rng.NormFloat64() * .02)
			p.spans = append(p.spans, span{int64(i) * 3600, int64(i+1) * 3600, o, max(o, price) * 1.002, min(o, price) * .998, price})
		}
		p.legs, p.closed = []leg{{0, 1 + rng.Float64()*3000, 100, .1}}, 20*3600
		p.legs[0].at = -1 // before the first bar, so every bar is wholly its own
		n, kept := need(&p), p.walk(0, false, 59)
		gone := false
		for _, l := range []float64{1, 2, 3, 5, 10, 20} {
			status, f := p.play(l, 59)
			if want := n >= 1/l; want != (status == "liquidated") {
				t.Fatalf("%v×: %s, but it needed %v behind it", l, status, n)
			}
			if gone && status != "liquidated" {
				t.Fatalf("%v× lasted where less did not", l)
			}
			if gone = status == "liquidated"; !gone && !within(f.pnl, kept.pnl, 1e-6) {
				t.Fatalf("%v× stands at %v, without a limit at %v", l, f.pnl, kept.pnl)
			}
			if gone && (f.pnl > 0 && n > 1/l+.2 || f.pnl < -f.margin-1e-9) {
				t.Fatalf("%v× lost %v of %v", l, f.pnl, f.margin)
			}
		}
	}
}

func TestExitSummaryWaitsForEnoughTrades(t *testing.T) {
	sum := func(n int) *ExitSummary {
		s := newExitSummary(Paper)
		for i := range n {
			d := deal(t, Paper, "NVDA", 20, "", [3]float64{.5, 10, 100}, [3]float64{4.5, -10, 97})
			id := "leverage"
			if i%4 == 0 {
				id = "stock"
			}
			s.add(d, Verdict{ID: id})
		}
		s.add(deal(t, Paper, "NVDA", 3, "", [3]float64{.5, 10, 100}, [3]float64{4.5, -10, 97}), Verdict{ID: "right"})
		s.add(&Trade{}, Verdict{ID: "soon"})
		s.add(&Trade{}, unknownVerdict("day"))
		s.close()
		return s
	}
	if s := sum(18); !s.Early || s.Judged != 19 || len(s.Verdicts) != 0 || s.Soon != 1 || s.Unknown != 1 || s.Leverage[1].Verdicts != nil || s.Leverage[1].Trades != 18 {
		t.Errorf("19 trades: %+v", s)
	}
	s := sum(20)
	if s.Early || s.Judged != 21 || len(s.Verdicts) != 5 || s.Verdicts[1].Trades != 15 || !within(s.Verdicts[1].Share.Value, 71.43, .01) || len(s.Verdicts[1].IDs) != patternShown || len(s.Recent) != exitRecent {
		t.Errorf("21 trades: %+v", s)
	}
	// Its own minimum for each leverage: 20 at 20×, one at 3×.
	if len(s.Leverage) != 2 || !s.Leverage[0].Early || s.Leverage[0].Verdicts != nil || s.Leverage[1].Early || s.Leverage[1].Verdicts["leverage"] != 15 {
		t.Errorf("by leverage: %+v", s.Leverage)
	}
}

func TestBatchesReadAMarketOnce(t *testing.T) {
	var trades []*Trade
	for i := range 30 {
		h := float64(i * 24)
		trades = append(trades, deal(t, Paper, []string{"NVDA", "ETH"}[i%2], 5, "", [3]float64{h, 10, 100}, [3]float64{h + 2, -10, 97}))
	}
	if got := batches(trades, opened.AddDate(0, 0, 60)); len(got) != 2 || len(got[0].trades) != 15 {
		t.Errorf("%d reads for two markets", len(got))
	}
	now := opened.AddDate(1, 0, 0) // a year on only longer bars reach back
	if got := batches(trades[:1], now); got[0].bar != "4h" {
		t.Errorf("a year on: %s bars", got[0].bar)
	}
}

func TestQuoteFeedBarsCoverTheirSession(t *testing.T) {
	info := market.AssetInfo{Symbol: "X", Class: market.Stock, Venue: market.QuoteFeedVenue, Listing: &market.Listing{SessionVenue: market.KRX, LocalCurrency: "KRW"}}
	date := time.Date(2026, 10, 6, 0, 0, 0, 0, time.UTC)
	got := spansOf(info, "1d", []market.Candle{{T: date.Unix(), O: 1, H: 1, L: 1, C: 1}, {T: date.AddDate(0, 0, 4).Unix(), O: 1, H: 1, L: 1, C: 1}}, later) // Oct 10 is a Saturday
	if len(got) != 1 || got[0].from != time.Date(2026, 10, 6, 0, 0, 0, 0, time.UTC).Unix() || got[0].to != time.Date(2026, 10, 6, 6, 30, 0, 0, time.UTC).Unix() {
		t.Errorf("daily: %+v", got)
	}
	if exitBar(info, opened, later, later) != "1d" {
		t.Error("a share in won is read by the hour, at today's exchange rate")
	}
}
