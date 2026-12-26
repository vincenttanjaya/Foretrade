package guardian

import (
	"math"
	"strings"
	"testing"
	"time"

	"github.com/vincenttanjaya/Foretrade/api/internal/live"
	"github.com/vincenttanjaya/Foretrade/api/internal/market"
	"github.com/vincenttanjaya/Foretrade/api/internal/paper"
)

func utc(s string) time.Time {
	t, err := time.Parse("2006-01-02 15:04", s)
	if err != nil {
		panic(err)
	}
	return t
}

func TestClosure(t *testing.T) {
	for _, c := range []struct{ venue, at, from, to string }{
		{market.NYSE, "2026-12-17 15:00", "2026-12-18 21:00", "2026-12-21 14:30"}, // an ordinary weekend
		{market.NYSE, "2026-12-23 12:00", "2026-12-24 18:00", "2026-12-28 14:30"}, // an early close, a holiday and the weekend
		{market.NYSE, "2026-12-26 12:00", "2026-12-31 21:00", "2027-01-04 14:30"}, // asked on a Saturday: the next one, not this one
		{market.HKEX, "2026-06-29 03:00", "2026-06-30 08:00", "2026-07-02 01:30"}, // a Wednesday off; lunch is no closure
		{market.KRX, "2026-12-23 20:00", "2026-12-24 06:30", "2026-12-28 00:00"},
	} {
		from, to, known := closure(c.venue, utc(c.at))
		if !known || !from.Equal(utc(c.from)) || !to.Equal(utc(c.to)) {
			t.Errorf("%s from %s: %s to %s, %v", c.venue, c.at, from, to, known)
		}
	}
	for _, venue := range []string{market.IDX, "", "MARS"} {
		if _, _, known := closure(venue, noon); known {
			t.Errorf("%q has no calendar here", venue)
		}
	}
	if _, _, known := closure(market.NYSE, utc("2028-12-30 12:00")); known {
		t.Error("past the verified calendar")
	}
}

func TestSwings(t *testing.T) {
	// Six weeks of hours at 100. The weekend of 12 December falls 4% and comes back; the one of 5 December rises 6%.
	var bars []market.Candle
	for h := utc("2026-11-10 00:00"); h.Before(utc("2026-12-22 00:00")); h = h.Add(time.Hour) {
		b := market.Candle{T: h.Unix(), O: 100, H: 100.5, L: 99.5, C: 100}
		switch h {
		case utc("2026-12-12 03:00"):
			b.L = 96
		case utc("2026-12-06 09:00"):
			b.H = 106
		case utc("2026-12-09 16:00"): // on a trading day: no closure's business
			b.L = 50
		}
		bars = append(bars, b)
	}
	s := swingsOf(market.NYSE, bars)
	// Weekends of 14, 21 and 28 November, 5, 12 and 19 December, and Thanksgiving.
	if len(s.down) != 7 || len(s.up) != 7 {
		t.Fatalf("%d closures: %+v", len(s.down), s)
	}
	var down, up float64
	for i := range s.down {
		down, up = max(down, s.down[i]), max(up, s.up[i])
	}
	if math.Abs(down-4) > 1e-9 || math.Abs(up-6) > 1e-9 {
		t.Errorf("worst %v down, %v up", down, up)
	}
	// Hours missing from most of a weekend: that one is left out, not counted as calm.
	var holed []market.Candle
	for _, b := range bars {
		if at := time.Unix(b.T, 0); at.Before(utc("2026-12-12 06:00")) || at.After(utc("2026-12-14 06:00")) {
			holed = append(holed, b)
		}
	}
	if s := swingsOf(market.NYSE, holed); len(s.down) != 6 {
		t.Errorf("%d closures with a hole", len(s.down))
	}
}

func TestMiddle(t *testing.T) {
	closes := []float64{100}
	for i := range 40 {
		closes = append(closes, closes[i]*(1+0.01*float64(1-2*(i%2))*float64(1+i%3)))
	}
	if m := middle(closes); m == nil || math.Abs(*m-2) > 1e-9 {
		t.Errorf("median move %v", m)
	}
	if middle(closes[:15]) != nil {
		t.Error("too few days are unknown")
	}
}

func realAccount(change func(*live.Account, *live.Position)) live.Snapshot {
	synced := noon.Add(-time.Minute)
	a := live.Account{ID: "a", Venue: live.VenuePopdex, Label: "Main", SyncedAt: &synced}
	p := live.Position{Symbol: "NVDA", VenueSymbol: "NVDAUSDT", Known: true, Side: live.Short, Qty: 1, Mark: new(100.0), Leverage: new(20.0), MarginMode: "cross", Margin: new(5.0),
		LiquidationPrice: new(103.0), LiquidationMovePct: new(3.0), Stops: "none", FundingPaid: new(-1.5), FundingPerDay: new(0.2)}
	change(&a, &p)
	a.Positions = []live.Position{p}
	return live.Snapshot{Accounts: []live.Account{a}}
}

func TestRealPositions(t *testing.T) {
	see := func(change func(*live.Account, *live.Position)) Seen {
		return realPositions(realAccount(change), noon)[0]
	}
	x := see(func(*live.Account, *live.Position) {})
	if x.Away == nil || *x.Away != 3 || x.Blind != "" || x.Stale || *x.Paid != 1.5 || *x.PerDay != -0.2 || x.Key != "real:a:NVDAUSDT:short" || x.Label != "" {
		t.Errorf("a short: %+v", x)
	}
	for name, c := range map[string]struct {
		change func(*live.Account, *live.Position)
		blind  string
		stale  bool
	}{
		"old":        {func(a *live.Account, _ *live.Position) { a.SyncedAt = new(noon.Add(-6 * time.Minute)) }, noAnswer, true},
		"no account": {func(a *live.Account, _ *live.Position) { a.Problem = "no_account" }, noAccount, true},
		"key gone": {func(a *live.Account, _ *live.Position) { a.Venue, a.Problem = live.VenueBinance, "key_rights" },
			"The key could do more than read, so Foretrade deleted its copy. Enter a key that can only read. What is shown is old.", true},
		"no mark": {func(_ *live.Account, p *live.Position) { p.Mark, p.LiquidationMovePct = nil, nil }, noPrice, false},
		"halted":  {func(a *live.Account, p *live.Position) { a.Venue, a.SyncedAt, p.Stopped = live.VenueManual, nil, true }, oldPrice, false},
		"no leverage": {func(a *live.Account, p *live.Position) {
			a.Venue, a.Estimated, p.Symbol, p.Leverage, p.MarginMode, p.LiquidationMovePct = live.VenueImport, true, "X", nil, "", nil
			p.LiquidationUnknown = live.UnknownLeverage
		}, noLeverage, false},
		"none given": {func(a *live.Account, p *live.Position) {
			a.Venue, p.LiquidationMovePct, p.LiquidationPrice, p.LiquidationUnknown = live.VenueBinance, nil, nil, live.UnknownExchange
		}, noAnswerTo, false},
		"no liquidation": {func(_ *live.Account, p *live.Position) { p.LiquidationMovePct, p.LiquidationPrice = nil, nil }, "", false},
	} {
		if x := see(c.change); x.Blind != c.blind || x.Stale != c.stale {
			t.Errorf("%s: blind %q, stale %v", name, x.Blind, x.Stale)
		}
	}
}

func TestPaperPositions(t *testing.T) {
	p := paper.Portfolio{Perp: &paper.PerpAccount{}, Positions: []paper.Position{
		{Symbol: "NVDA", Qty: -2, MarkPrice: 200, MarketValue: -400, StopLoss: new(215.0), Perp: &paper.PerpPosition{Leverage: 20, MarginUsed: 20, LiquidationPrice: new(210.0), Funding: -4}},
		{Symbol: "TSLA", Qty: 1, MarkPrice: 400, MarketValue: 400, Perp: &paper.PerpPosition{Leverage: 5, MarginUsed: 80, LiquidationPrice: new(399.0)}},
	}}
	got := paperPositions(p, func(string) *float64 { return new(0.001) })
	nvda := got[0]
	if math.Abs(*nvda.Away-5) > 1e-9 || !nvda.StopBeyond || nvda.Covers || *nvda.Paid != 4 || *nvda.PerDay != -0.4 || nvda.Key != "paper:NVDA:short" {
		t.Errorf("NVDA %+v", nvda)
	}
	// The margin is shared: with one price missing, what is worked out for either position is a guess.
	p.Perp = &paper.PerpAccount{Unpriced: []string{"TSLA"}, Paused: &paper.LiquidationPause{Symbols: []string{"TSLA"}}}
	for _, x := range paperPositions(p, func(string) *float64 { return nil }) {
		if x.Away != nil || x.Liquidation != nil || !strings.HasPrefix(x.Blind, "There is no live price for TSLA. Until that changes nothing in the paper account is liquidated") {
			t.Errorf("paused: %+v", x)
		}
	}
	plain := paperPositions(paper.Portfolio{Positions: []paper.Position{{Symbol: "BTC", Qty: 1, MarkPrice: 100}}}, nil)[0]
	if plain.leveraged() || plain.Blind != "" {
		t.Errorf("a plain paper account %+v", plain)
	}
}

func TestWords(t *testing.T) {
	set := Defaults()
	paperNvda := nvda()
	paperNvda.Key, paperNvda.Account, paperNvda.AccountID, paperNvda.Leverage, paperNvda.Estimated = "paper:NVDA:long", Paper, "", 5, true
	closing := &Closed{City: "New York", Venue: "NYSE", From: noon.Add(5 * time.Hour), To: noon.Add(70 * time.Hour), Weekend: true, N: 14, Worst: 4.21, Reached: 3}
	report := &Report{ID: "earnings:NVDA:2026-12-25", Name: "NVIDIA", Start: noon.Add(50 * time.Hour), Day: "2026-12-25", When: "after", Certainty: "listed", City: "New York", N: 8, Largest: 7}
	with := func(x Seen, change func(*Seen)) Seen { change(&x); return x }
	close := func(x *Seen) { x.Away, x.Day = new(2.1), new(1.5) }
	bare := func(x *Seen) { x.Stops, x.Stop, x.Covers = "none", nil, false }
	for _, c := range []struct {
		check string
		list  []Seen
		title string
		body  string
		link  string
	}{
		{Liquidation, []Seen{with(nvda(), close)}, "Real: a 2.1% fall liquidates NVDA long 20×",
			"Liquidation at $126.00. A normal day moves NVDA by 1.5%, so that is 1.4 normal days away. Your stop at $160.00 comes first, unless the price jumps over it. Making the position smaller moves the liquidation away. Do this on the exchange; Foretrade can't.", "/live"},
		{Liquidation, []Seen{with(paperNvda, func(x *Seen) { bare(x); x.Side, x.Away = "short", new(8.0) })}, "Paper: an 8% rise liquidates NVDA short 5×",
			"Liquidation at $126.00 (estimated). Making the position smaller moves the liquidation away.", "/account"},
		{Liquidation, []Seen{with(nvda(), func(x *Seen) { x.Away, x.Label = new(-0.3), "Main" })}, "Real: NVDA long 20× is past its liquidation price",
			"The price has gone through $126.00. Look at the exchange now: it may already be closed. Account: Main.", "/live"},
		{NoStop, []Seen{with(nvda(), bare)}, "Real: NVDA long 20× has no stop", "A 30% fall liquidates it, and nothing closes it before that. Set a stop. Do this on the exchange; Foretrade can't.", "/live"},
		{NoStop, []Seen{with(paperNvda, bare), with(paperNvda, func(x *Seen) { x.Symbol = "TSLA" })}, "Paper: 2 leveraged positions have no stop",
			"NVDA long 5×, TSLA long 5×. Nothing closes them before liquidation does. Set a stop from the paper account.", "/account"},
		{StopBeyond, []Seen{with(nvda(), func(x *Seen) { x.Stop = new(120.0) })}, "Real: liquidation comes before the stop on NVDA long 20×",
			"The stop at $120.00 is beyond the liquidation at $126.00, so it can't save the position. Move the stop above $126.00. Do this on the exchange; Foretrade can't.", "/live"},
		{Break, []Seen{with(nvda(), func(x *Seen) { x.Break = closing; x.Away = new(2.1) })}, "Real: a weekend is coming with NVDA long 20×",
			"New York closes in about 5 hours and opens again in about 3 days. NVDA long 20×: a 2.1% fall liquidates it; 3 of its last 14 closures went that far, the worst 4.2%. If you can't watch it, make it smaller before the close. Do this on the exchange; Foretrade can't.", "/live"},
		{Results, []Seen{with(nvda(), func(x *Seen) { x.Report = report }), with(paperNvda, func(x *Seen) { x.Report = report; x.Away = nil })}, "Real and paper: NVIDIA (NVDA) reports results in about 2 days, and you hold it",
			"After New York closes on Fri Dec 25, by Yahoo Finance; the company can move it. Real NVDA long 20×: a 30% fall liquidates it. Paper NVDA long 5×. One of its last 8 reports moved it by 7%, and a jump can pass a stop. Decide now how much to hold through it.", "/calendar"},
		{Paid, []Seen{with(nvda(), func(x *Seen) { x.Paid, x.Most, x.PerDay = new(95.0), 500, new(3.1) })}, "Real: funding has taken 19% of the margin of NVDA long 20×",
			"$95.00 paid since it opened. At the current rate it costs $3.10 a day more. If your reason to hold it has not paid for that yet, close a part. Do this on the exchange; Foretrade can't.", "/live"},
		{Dear, []Seen{with(paperNvda, func(x *Seen) { x.PerDay = new(16.0) })}, "Paper: holding NVDA long 5× costs 3.2% of its margin a day",
			"Funding is $16.00 a day at the current rate. The rate changes every hour. Close a part if you don't expect to win that back.", "/account"},
		{Blind, []Seen{with(nvda(), func(x *Seen) { x.Blind = noAnswer })}, "Real: the watch can't see NVDA long 20×",
			"The exchange is not answering, so what is shown is old. Until it can, no warning about liquidation can reach you. Look at the exchange yourself.", "/live"},
	} {
		got := about(set, map[string][]Seen{c.check: c.list}, noon)
		if len(got) != 1 || !strings.EqualFold(got[0].title, c.title) || !strings.EqualFold(got[0].body, c.body) || got[0].link != c.link {
			t.Errorf("%s:\n got %+v\nwant %s\n     %s", c.check, got, c.title, c.body)
		}
		for _, m := range got {
			it := m.item("u", "k")
			if urgent := it.Urgency == "urgent"; urgent != (c.check == Liquidation) || !Kind(it.Kind) || it.Topic != "positions" || len([]rune(it.Body)) > 600 {
				t.Errorf("%s: %+v", c.check, it)
			}
		}
	}
}
