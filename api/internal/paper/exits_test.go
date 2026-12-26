package paper

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"strings"
	"sync"
	"testing"
	"uuid"

	"github.com/vincenttanjaya/Foretrade/api/internal/market/markettest"
	"github.com/vincenttanjaya/Foretrade/api/internal/store/storetest"
)

// Closing at the break-even mark gives back exactly what the entry's and the
// exit's fees and slippage took.
func TestBreakEvenNetsZero(t *testing.T) {
	for _, fee := range []float64{FeeRate, account{Mode: ModePerp}.feeRate()} {
		for _, dir := range []float64{1, -1} {
			entry := FillPrice(200, dir > 0)
			in := BookAt(0, 0, 3*dir, entry, fee)
			even := breakEven(in.AvgPrice, dir, fee)
			out := BookAt(in.Qty, in.AvgPrice, -in.Qty, FillPrice(even, dir < 0), fee)
			if net := in.Realized + out.Realized; math.Abs(net) > 1e-9 || dir*(even-entry) <= 0 {
				t.Errorf("fee %v dir %v: closing at %v nets %v", fee, dir, even, net)
			}
		}
	}
}

func TestStopAdvances(t *testing.T) {
	type step struct{ mark, stop float64 } // stop 0 = none
	for name, c := range map[string]struct {
		pos   position
		steps []step
	}{
		"long, 10% at once": {position{Qty: 1, AvgPrice: 100, Exits: &exits{Trail: &trail{TrailPlan: TrailPlan{Pct: 10}}}},
			[]step{{100, 90}, {95, 90}, {120, 108}, {110, 108}, {130, 117}}},
		"short, 10% at once": {position{Qty: -1, AvgPrice: 100, Exits: &exits{Trail: &trail{TrailPlan: TrailPlan{Pct: 10}}}},
			[]step{{100, 110}, {105, 110}, {80, 88}, {85, 88}}},
		"long, after 20% profit": {position{Qty: 1, AvgPrice: 100, StopLoss: ptr(80), Exits: &exits{Trail: &trail{TrailPlan: TrailPlan{Pct: 10, ArmPct: 20}}}},
			[]step{{100, 80}, {119, 80}, {120, 108}, {115, 108}}},
		"short, ATR after 5%": {position{Qty: -1, AvgPrice: 100, Exits: &exits{Trail: &trail{TrailPlan: TrailPlan{ATR: 2, Distance: 6, ArmPct: 5}}}},
			[]step{{100, 0}, {96, 0}, {95, 101}, {90, 96}, {94, 96}}},
		"a tighter fixed stop stays": {position{Qty: 1, AvgPrice: 100, StopLoss: ptr(97), Exits: &exits{Trail: &trail{TrailPlan: TrailPlan{Pct: 10}}}},
			[]step{{100, 97}, {105, 97}, {110, 99}}},
		"an ATR trail wider than the price sets no stop": {position{Qty: 1, AvgPrice: 100, Exits: &exits{Trail: &trail{TrailPlan: TrailPlan{ATR: 9, Distance: 150}}}},
			[]step{{100, 0}, {140, 0}, {160, 10}}},
	} {
		t.Run(name, func(t *testing.T) {
			p := c.pos
			for _, s := range c.steps {
				before := p.Exits
				kept, _ := json.Marshal(before)
				p.advance(s.mark, FeeRate)
				if now, _ := json.Marshal(before); string(now) != string(kept) {
					t.Fatalf("at %v: changed the exits it was given: %s to %s", s.mark, kept, now)
				}
				got := 0.0
				if p.StopLoss != nil {
					got = *p.StopLoss
				}
				if math.Abs(got-s.stop) > 1e-9 {
					t.Fatalf("at %v the stop is %v, want %v", s.mark, got, s.stop)
				}
				if p.advance(s.mark, FeeRate) {
					t.Fatalf("at %v again: changed", s.mark)
				}
			}
		})
	}
}

func TestExitPlanValidation(t *testing.T) {
	long, short := position{Qty: 2, AvgPrice: 100, StopLoss: ptr(90)}, position{Qty: -2, AvgPrice: 100, StopLoss: ptr(110)}
	bare := position{Qty: 2, AvgPrice: 100}
	x := func(targets ...ExitTarget) ExitPlan { return ExitPlan{Targets: targets} }
	for _, c := range []struct {
		pos  position
		plan ExitPlan
		want string // part of the refusal, "" = accepted
	}{
		{long, x(ExitTarget{Price: 110, SharePct: 100}), ""},
		{long, x(ExitTarget{R: 1, SharePct: 33.3}, ExitTarget{R: 2, SharePct: 33.3}, ExitTarget{R: 3, SharePct: 33.4}), ""},
		{short, x(ExitTarget{R: 2, SharePct: 50}, ExitTarget{Price: 95, SharePct: 50}), ""},
		{long, x(ExitTarget{SharePct: 50}), "either a price or a multiple"},
		{long, x(ExitTarget{Price: 110, R: 1, SharePct: 50}), "either a price or a multiple"},
		{long, x(ExitTarget{Price: 110}), "more than 0%"},
		{long, x(ExitTarget{Price: 110, SharePct: math.NaN()}), "more than 0%"},
		{long, x(ExitTarget{Price: 110, SharePct: 101}), "at most 100%"},
		{long, x(ExitTarget{Price: 110, SharePct: 60}, ExitTarget{Price: 120, SharePct: 60}), "add up to 120%"},
		{long, x(ExitTarget{Price: 110, SharePct: 50}, ExitTarget{Price: 110, SharePct: 50}), "Two targets are at $110"},
		{long, x(ExitTarget{Price: 100, SharePct: 50}), "must be above the price"},
		{short, x(ExitTarget{Price: 101, SharePct: 50}), "must be below the price"},
		{long, x(ExitTarget{Price: math.Inf(1), SharePct: 50}), "positive price"},
		{long, x(ExitTarget{Price: -5, SharePct: 50}), "positive price"},
		{short, x(ExitTarget{R: 11, SharePct: 50}), "positive price"},
		{long, x(ExitTarget{R: -1, SharePct: 50}), "R multiple"},
		{bare, x(ExitTarget{R: 1, SharePct: 50}), "needs a stop"},
		{long, x(ExitTarget{Price: 101, SharePct: 20}, ExitTarget{Price: 102, SharePct: 20}, ExitTarget{Price: 103, SharePct: 20}, ExitTarget{Price: 104, SharePct: 20}, ExitTarget{Price: 105, SharePct: 20}), "at most 4"},
		{long, ExitPlan{BreakEven: true}, "needs a first target"},
		{long, ExitPlan{Trail: &TrailPlan{ATR: 2, Distance: 120}}, "more than the price"},
	} {
		got, err := c.plan.resolve(c.pos, 100, nil)
		if c.want == "" {
			if err != nil || len(got.Targets) != len(c.plan.Targets) {
				t.Errorf("%+v: %+v %v", c.plan, got, err)
			}
			for i := 1; err == nil && i < len(got.Targets); i++ {
				if sign(c.pos.Qty)*(got.Targets[i].Price-got.Targets[i-1].Price) <= 0 {
					t.Errorf("%+v: not nearest first: %+v", c.plan, got.Targets)
				}
			}
			continue
		}
		var bad *ValidationError
		if !errors.As(err, &bad) || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%+v: %v, want %q", c.plan, err, c.want)
		}
	}
}

// exitRig drives one account's position in NVDA in one mode.
type exitRig struct {
	*testing.T
	e    *Engine
	user string
	bin  *markettest.Binance
	fee  float64
}

func newExitRig(t *testing.T, mode string) *exitRig {
	pool, bin := storetest.Schema(t), markettest.New(t)
	r := &exitRig{t, NewEngine(pool, testMarketClient(bin.URL)), storetest.User(t, pool), bin, account{Mode: mode}.feeRate()}
	if _, err := r.e.ResetTo(t.Context(), r.user, mode); err != nil {
		t.Fatal(err)
	}
	r.to(200)
	return r
}

func (r *exitRig) to(price float64) {
	r.Helper()
	r.bin.SetPrice("xyz:NVDA", price)
	if _, err := r.e.market.FreshAssets(r.Context()); err != nil {
		r.Fatal(err)
	}
}

// tick moves the price and lets the watcher look once.
func (r *exitRig) tick(price float64) {
	r.Helper()
	r.to(price)
	if err := r.e.checkStops(r.Context()); err != nil {
		r.Fatal(err)
	}
}

func (r *exitRig) open(side string, qty float64, stop *float64, plan *ExitPlan) Position {
	r.Helper()
	if _, _, err := r.e.Order(r.Context(), r.user, OrderRequest{Symbol: "NVDA", Side: side, Qty: &qty, StopLoss: stop, Exits: plan}); err != nil {
		r.Fatal(err)
	}
	return r.pos()
}

func (r *exitRig) pos() Position {
	r.Helper()
	p, err := r.e.Exits(r.Context(), r.user, "NVDA")
	if err != nil && !errors.Is(err, ErrNoPosition) {
		r.Fatal(err)
	}
	return p
}

// log is the account's trades, oldest first, as "source note qty".
func (r *exitRig) log() (out []string) {
	r.Helper()
	trades, err := r.e.Trades(r.Context(), r.user, 100)
	if err != nil {
		r.Fatal(err)
	}
	for i := len(trades) - 1; i >= 0; i-- {
		out = append(out, strings.Join(strings.Fields(fmt.Sprintf("%s %s %.4g", trades[i].Source, trades[i].Note, trades[i].Qty)), " "))
	}
	return out
}

func (r *exitRig) wantLog(want ...string) {
	r.Helper()
	if got := r.log(); strings.Join(got, "\n") != strings.Join(want, "\n") {
		r.Fatalf("trades\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

func eachMode(t *testing.T, f func(t *testing.T, r *exitRig)) {
	for _, mode := range []string{ModeStandard, ModePerp} {
		t.Run(mode, func(t *testing.T) { f(t, newExitRig(t, mode)) })
	}
}

// A ladder in R multiples, long and short, in both modes: every target takes
// its share, the first moves the stop to break-even, the trail takes over from
// there, and a restart in the middle loses nothing.
func TestLadderToTheEnd(t *testing.T) {
	eachMode(t, func(t *testing.T, r *exitRig) {
		for _, dir := range []float64{1, -1} {
			if _, err := r.e.Reset(t.Context(), r.user); err != nil {
				t.Fatal(err)
			}
			r.to(200)
			at := func(move float64) float64 { return 200 + dir*move }
			side := map[float64]string{1: "buy", -1: "sell"}[dir]
			pos := r.open(side, 40, new(at(-10)), &ExitPlan{BreakEven: true, Trail: &TrailPlan{Pct: 5, ArmPct: 12},
				Targets: []ExitTarget{{R: 1, SharePct: 25}, {R: 2, SharePct: 25}}})
			entry := pos.AvgPrice
			first, second := entry+(entry-at(-10)), entry+2*(entry-at(-10))
			x := pos.Exits
			if x == nil || len(x.Targets) != 2 || !near(x.Targets[0].Price, first) || !near(x.Targets[1].Price, second) || x.Targets[0].Qty != 10 ||
				x.BreakEven == nil || x.BreakEven.Done || x.Trail == nil || x.Trail.Armed || x.Trail.ArmPrice == nil || x.StopKind != "fixed" {
				t.Fatalf("opened with %+v", x)
			}
			if !near(*x.Trail.ArmPrice, entry*(1+dir*0.12)) || !(x.Targets[0].Pnl > 90 && x.Targets[0].Pnl < 100) {
				t.Fatalf("estimates %+v %+v", x.Trail, x.Targets[0])
			}

			r.tick(first - dir*0.01) // not there yet
			if got := r.pos(); got.Qty != dir*40 || *got.StopLoss != at(-10) {
				t.Fatalf("before the first target: %+v", got)
			}
			r.tick(first + dir*0.01)
			pos = r.pos()
			even := breakEven(entry, dir, r.fee)
			if !near(pos.Qty, dir*30) || !near(*pos.StopLoss, even) || !pos.Exits.BreakEven.Done || pos.Exits.StopKind != "break_even" ||
				pos.Exits.Targets[0].FilledAt == nil || !near(pos.Exits.Targets[0].Qty, 10) || !near(pos.Exits.Targets[1].Qty, 10) {
				t.Fatalf("after the first target: %+v %+v", pos, pos.Exits)
			}
			if booked := pos.Exits.Targets[0].Pnl; !cents(booked, 10*dir*(*pos.Exits.Targets[0].FillPrice-entry)-10**pos.Exits.Targets[0].FillPrice*r.fee) {
				t.Fatalf("booked %v on the first target", booked)
			}

			r.e = NewEngine(r.e.db, r.e.market) // a restart
			r.tick(second + dir*0.5)
			if pos = r.pos(); !near(pos.Qty, dir*20) || pos.Exits.Trail.Armed {
				t.Fatalf("after the second target: %+v", pos)
			}
			r.tick(at(30)) // 15%: the trail arms
			if pos = r.pos(); !pos.Exits.Trail.Armed || !near(*pos.StopLoss, at(30)*(1-dir*0.05)) || pos.Exits.StopKind != "trail" {
				t.Fatalf("armed: %+v %+v", pos, pos.Exits.Trail)
			}
			r.tick(at(40))
			r.tick(at(35))
			if pos = r.pos(); !near(*pos.StopLoss, at(40)*(1-dir*0.05)) || !near(pos.Qty, dir*20) {
				t.Fatalf("ratcheted: %+v", pos)
			}
			r.tick(at(40)*(1-dir*0.05) - dir*0.1)
			if pos = r.pos(); pos.Qty != 0 {
				t.Fatalf("still open: %+v", pos)
			}
			r.wantLog("manual 40", "take_profit Target 1 of 2 10", "take_profit Target 2 of 2 10", "stop_loss Trailing stop triggered 20")
			reconcile(t, r.e, r.user)
		}
	})
}

// A price that jumps over the ladder fills each target once, at the price it
// jumped to, and the last one leaves nothing behind.
func TestGapThroughTheLadder(t *testing.T) {
	eachMode(t, func(t *testing.T, r *exitRig) {
		r.open("sell", 30, nil, &ExitPlan{BreakEven: true, Targets: []ExitTarget{{Price: 180, SharePct: 33.4}, {Price: 190, SharePct: 33.3}, {Price: 170, SharePct: 33.3}}})
		r.tick(160)
		if p := r.pos(); p.Qty != 0 {
			t.Fatalf("left %+v", p)
		}
		r.wantLog("manual 30", "take_profit Target 1 of 3 9.99", "take_profit Target 2 of 3 10.02", "take_profit Target 3 of 3 9.99")
		reconcile(t, r.e, r.user)
	})
}

// The break-even stop, and the stop before any target, each say what closed the position.
func TestStopNotes(t *testing.T) {
	r := newExitRig(t, ModeStandard)
	r.open("buy", 10, ptr(190), &ExitPlan{BreakEven: true, Targets: []ExitTarget{{Price: 210, SharePct: 50}}})
	r.tick(211)
	r.tick(200)
	r.open("buy", 10, ptr(190), &ExitPlan{BreakEven: true, Targets: []ExitTarget{{Price: 210, SharePct: 50}}})
	r.tick(189)
	r.wantLog("manual 10", "take_profit Target 1 of 1 5", "stop_loss Break-even stop triggered 5", "manual 10", "stop_loss Stop loss triggered 10")
}

// Whatever changes the position resizes what hangs on it, and whatever ends it takes it along.
func TestExitsFollowThePosition(t *testing.T) {
	eachMode(t, func(t *testing.T, r *exitRig) {
		ctx := t.Context()
		plan := &ExitPlan{Targets: []ExitTarget{{Price: 220, SharePct: 25}, {Price: 240, SharePct: 25}}, Trail: &TrailPlan{Pct: 20}}
		check := func(what string, size, first, second float64) {
			t.Helper()
			p := r.pos()
			if !near(p.Qty, size) || p.Exits == nil || !near(p.Exits.Targets[0].Qty, first) || !near(p.Exits.Targets[1].Qty, second) {
				t.Fatalf("%s: %+v %+v", what, p, p.Exits)
			}
		}
		r.open("buy", 40, nil, plan)
		if _, _, err := r.e.ClosePart(ctx, r.user, CloseRequest{Symbol: "NVDA", Pct: ptr(50)}); err != nil {
			t.Fatal(err)
		}
		check("half closed by hand", 20, 5, 5)
		r.open("buy", 20, nil, nil)
		check("added to", 40, 10, 10)
		if _, _, err := r.e.Order(ctx, r.user, OrderRequest{Symbol: "NVDA", Side: "sell", Qty: ptr(8), ReduceOnly: true, Source: "autopilot"}); err != nil {
			t.Fatal(err)
		}
		check("reduced by an autopilot", 32, 8, 8)
		r.tick(221)
		check("the first target", 24, 8, 8)
		if _, _, err := r.e.ClosePart(ctx, r.user, CloseRequest{Symbol: "NVDA", Qty: ptr(12)}); err != nil {
			t.Fatal(err)
		}
		check("half closed again", 12, 8, 4)

		r.open("sell", 20, nil, nil) // the other way: nothing carries over
		if p := r.pos(); !near(p.Qty, -8) || p.Exits != nil || p.StopLoss != nil {
			t.Fatalf("flipped: %+v", p)
		}
		if _, err := r.e.Reset(ctx, r.user); err != nil {
			t.Fatal(err)
		}
		r.to(200)
		if p := r.open("buy", 1, nil, nil); p.Exits != nil {
			t.Fatalf("after a reset: %+v", p.Exits)
		}
	})
}

// A liquidation takes the ladder with it, and the next position starts clean.
func TestLiquidationDropsExits(t *testing.T) {
	r := newExitRig(t, ModePerp)
	if _, _, err := r.e.Order(t.Context(), r.user, OrderRequest{Symbol: "NVDA", Side: "buy", Notional: ptr(600_000), Leverage: new(20),
		Exits: &ExitPlan{Targets: []ExitTarget{{Price: 260, SharePct: 50}}}}); err != nil {
		t.Fatal(err)
	}
	r.to(150)
	if err := r.e.checkLiquidations(t.Context()); err != nil {
		t.Fatal(err)
	}
	if p := r.pos(); p.Qty != 0 {
		t.Fatalf("not liquidated: %+v", p)
	}
	if _, err := r.e.Reset(t.Context(), r.user); err != nil {
		t.Fatal(err)
	}
	if p := r.open("buy", 1, nil, nil); p.Exits != nil {
		t.Fatalf("inherited %+v", p.Exits)
	}
}

// Editing: a trail set again keeps its best price, a dry run stores nothing, a
// looser stop under an armed trail is refused, and a size that moved is too.
func TestSetExits(t *testing.T) {
	eachMode(t, func(t *testing.T, r *exitRig) {
		ctx := t.Context()
		if _, err := r.e.SetExits(ctx, r.user, "NVDA", ExitRequest{}); !errors.Is(err, ErrNoPosition) {
			t.Fatalf("flat: %v", err)
		}
		r.open("buy", 10, nil, &ExitPlan{Trail: &TrailPlan{Pct: 10}})
		r.tick(220)
		dry, err := r.e.SetExits(ctx, r.user, "NVDA", ExitRequest{DryRun: true, ExitPlan: ExitPlan{Trail: &TrailPlan{Pct: 2}}})
		if err != nil || !near(*dry.Positions[0].StopLoss, 215.6) {
			t.Fatalf("dry run %+v %v", dry, err)
		}
		if p := r.pos(); !near(*p.StopLoss, 198) || p.Exits.Trail.Pct != 10 {
			t.Fatalf("a dry run stored %+v", p)
		}
		r.to(210)
		set, err := r.e.SetExits(ctx, r.user, "NVDA", ExitRequest{ExitPlan: ExitPlan{Trail: &TrailPlan{Pct: 10}, Targets: []ExitTarget{{Price: 230, SharePct: 50}}}, ExpectQty: ptr(10)})
		if err != nil || *set.Positions[0].Exits.Trail.Best != 220 || !near(*set.Positions[0].StopLoss, 198) || len(set.Positions[0].Exits.Targets) != 1 {
			t.Fatalf("set again: %+v %v", set, err)
		}
		if _, err := r.e.SetExits(ctx, r.user, "NVDA", ExitRequest{ExpectQty: ptr(12)}); !errors.Is(err, ErrPositionChanged) {
			t.Fatalf("another size: %v", err)
		}
		var bad *ValidationError
		if err := r.e.SetStop(ctx, r.user, "NVDA", 190); !errors.As(err, &bad) || !strings.Contains(err.Error(), "trailing stop") {
			t.Fatalf("a looser stop: %v", err)
		}
		if err := r.e.SetStop(ctx, r.user, "NVDA", 205); err != nil {
			t.Fatal(err)
		}
		if p := r.pos(); *p.StopLoss != 205 || p.Exits.StopKind != "fixed" {
			t.Fatalf("a tighter stop: %+v", p)
		}
		p, err := r.e.SetExits(ctx, r.user, "NVDA", ExitRequest{StopLoss: LevelAt(nil)})
		if err != nil || p.Positions[0].Exits != nil || p.Positions[0].StopLoss != nil {
			t.Fatalf("cleared: %+v %v", p, err)
		}
		if _, err := r.e.SetExits(ctx, r.user, "NVDA", ExitRequest{ExitPlan: ExitPlan{BreakEven: true, Targets: []ExitTarget{{Price: 210.01, SharePct: 50}}}}); err != nil {
			t.Fatalf("a target past break-even: %v", err)
		}
	})
}

// A target closer than the fees can't carry a break-even move.
func TestBreakEvenNeedsRoom(t *testing.T) {
	r := newExitRig(t, ModeStandard)
	r.open("buy", 10, nil, nil)
	_, err := r.e.SetExits(t.Context(), r.user, "NVDA", ExitRequest{ExitPlan: ExitPlan{BreakEven: true, Targets: []ExitTarget{{Price: 200.2, SharePct: 50}}}})
	if err == nil || !strings.Contains(err.Error(), "not past your break-even") {
		t.Fatal(err)
	}
}

// An ATR trail is measured once by the server; a client's distance is ignored.
func TestATRTrail(t *testing.T) {
	r := newExitRig(t, ModeStandard)
	a, err := r.e.market.Analyze(t.Context(), "NVDA", "4h")
	if err != nil {
		t.Fatal(err)
	}
	p := r.open("buy", 10, nil, &ExitPlan{Trail: &TrailPlan{ATR: 1.5, Interval: "4h", Distance: 0.01}})
	if tr := p.Exits.Trail; !near(tr.Distance, 1.5*a.Atr14) || !near(*p.StopLoss, 200-1.5*a.Atr14) || tr.Interval != "4h" {
		t.Fatalf("%+v, ATR %v", p.Exits.Trail, a.Atr14)
	}
	for body, want := range map[string]TrailPlan{
		"either pct or atr": {}, "0.1% to 50%": {Pct: 60}, "0.1 to 10 times": {ATR: 20}, "1h, 4h or 1d": {ATR: 1, Interval: "3m"}, "starts the trailing": {Pct: 1, ArmPct: -1},
	} {
		if _, err := r.e.SetExits(t.Context(), r.user, "NVDA", ExitRequest{ExitPlan: ExitPlan{Trail: &want}}); err == nil || !strings.Contains(err.Error(), body) {
			t.Errorf("%+v: %v, want %q", want, err, body)
		}
	}
}

// A paused market trades its exits at the last price, as every reducing order
// does, but moves no stop; a stale quote feed fills nothing and the exits wait.
func TestExitsWhileHalted(t *testing.T) {
	pool, bin := storetest.Schema(t), markettest.New(t)
	e, user := NewEngine(pool, testMarketClient(bin.URL)), storetest.User(t, pool)
	ctx := t.Context()
	fresh := func() {
		if _, err := e.market.FreshAssets(ctx); err != nil {
			t.Fatal(err)
		}
	}
	bin.SetPrice("SOLUSDT", 200)
	fresh()
	if _, _, err := e.Order(ctx, user, OrderRequest{Symbol: "SOL", Side: "buy", Qty: ptr(10),
		Exits: &ExitPlan{Trail: &TrailPlan{Pct: 10}, Targets: []ExitTarget{{Price: 230, SharePct: 50}}}}); err != nil {
		t.Fatal(err)
	}
	bin.Halt("SOLUSDT", true)
	bin.SetPrice("SOLUSDT", 220)
	fresh()
	if err := e.checkStops(ctx); err != nil {
		t.Fatal(err)
	}
	if p, _ := e.Exits(ctx, user, "SOL"); !near(*p.StopLoss, 180) || p.Qty != 10 {
		t.Fatalf("a frozen price moved the stop: %+v", p)
	}
	bin.SetPrice("SOLUSDT", 230)
	fresh()
	if err := e.checkStops(ctx); err != nil {
		t.Fatal(err)
	}
	if p, _ := e.Exits(ctx, user, "SOL"); p.Qty != 5 || !near(*p.StopLoss, 180) {
		t.Fatalf("a target on a halted pair: %+v", p)
	}
}

// Many watchers on two servers, closes by hand and a retried request, all at
// once: every target fills once and the ledger adds up.
func TestExitsExactlyOnce(t *testing.T) {
	eachMode(t, func(t *testing.T, r *exitRig) {
		ctx := t.Context()
		r.open("buy", 40, ptr(150), &ExitPlan{BreakEven: true, Trail: &TrailPlan{Pct: 30}, Targets: []ExitTarget{{Price: 210, SharePct: 25}, {Price: 220, SharePct: 25}, {Price: 230, SharePct: 25}}})
		r.to(235)
		other, id := NewEngine(r.e.db, r.e.market), uuid.NewV4().String()
		var wg sync.WaitGroup
		filled := make(chan bool, 32)
		for i := range 12 {
			wg.Go(func() {
				e := []*Engine{r.e, other}[i%2]
				if i%3 == 0 {
					_, _, err := e.ClosePart(ctx, r.user, CloseRequest{Symbol: "NVDA", Pct: ptr(10), ProposalID: &id})
					if err == nil {
						filled <- true
					} else if !errors.Is(err, ErrProposalFilled) {
						t.Error(err)
					}
					return
				}
				if err := e.checkStops(ctx); err != nil {
					t.Error(err)
				}
			})
		}
		wg.Wait()
		if len(filled) != 1 {
			t.Errorf("one partial close sent four times filled %d times", len(filled))
		}
		count := map[string]int{}
		for _, line := range r.log() {
			f := strings.Fields(line)
			count[strings.Join(f[:len(f)-1], " ")]++
		}
		for _, note := range []string{"take_profit Target 1 of 3", "take_profit Target 2 of 3", "take_profit Target 3 of 3", "manual Closed 10%"} {
			if count[note] != 1 {
				t.Errorf("%q %d times: %v", note, count[note], r.log())
			}
		}
		if p := r.pos(); p.Qty == 0 || p.Exits.StopKind == "fixed" {
			t.Errorf("left %+v", p)
		}
		reconcile(t, r.e, r.user)
	})
}

// A failure between two targets of one tick books neither; the next tick books both once.
func TestExitsCrashSafe(t *testing.T) {
	r := newExitRig(t, ModePerp)
	r.open("buy", 40, nil, &ExitPlan{Targets: []ExitTarget{{Price: 210, SharePct: 50}, {Price: 220, SharePct: 25}}})
	exec := func(sql string) {
		t.Helper()
		if _, err := r.e.db.Exec(t.Context(), sql); err != nil {
			t.Fatal(err)
		}
	}
	exec(`create function refuse_second() returns trigger language plpgsql as $$ begin
		if new.note = 'Target 2 of 2' then raise exception 'disk full'; end if; return new; end $$`)
	exec(`create trigger refuse_second before insert on trades for each row execute function refuse_second()`)
	before, err := r.e.Portfolio(t.Context(), r.user)
	if err != nil {
		t.Fatal(err)
	}
	r.tick(225)
	r.wantLog("manual 40")
	after, err := r.e.Portfolio(t.Context(), r.user)
	if err != nil || after.Cash != before.Cash || after.Revision != before.Revision || r.pos().Qty != 40 {
		t.Fatalf("half a tick was kept: %+v, was %+v (%v)", after, before, err)
	}
	exec(`drop trigger refuse_second on trades`)
	r.tick(225)
	r.wantLog("manual 40", "take_profit Target 1 of 2 20", "take_profit Target 2 of 2 10")
	reconcile(t, r.e, r.user)
}

func TestClosePart(t *testing.T) {
	eachMode(t, func(t *testing.T, r *exitRig) {
		do := serve(r.e)
		post := func(body string, want int) (out struct {
			Trade     Trade
			Portfolio Portfolio
			Error     struct{ Code, Message string }
		}) {
			t.Helper()
			w := do("POST", "/api/portfolio/close", r.user, body)
			if w.Code != want {
				t.Fatalf("%s: %d %s", body, w.Code, w.Body)
			}
			if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
				t.Fatal(err)
			}
			return out
		}
		post(`{"symbol":"NVDA","pct":50}`, http.StatusNotFound)
		entry := r.open("sell", 40, nil, nil).AvgPrice
		got := post(`{"symbol":"NVDA","pct":25}`, http.StatusOK)
		price := 200 * (1 + Slippage)
		if tr := got.Trade; tr.Side != "buy" || tr.Qty != 10 || tr.Note != "Closed 25%" || tr.Source != "manual" || !cents(tr.RealizedPnl, 10*(entry-price)-10*price*r.fee) {
			t.Fatalf("a quarter: %+v", tr)
		}
		if p := got.Portfolio.Positions[0]; p.Qty != -30 || p.AvgPrice != entry {
			t.Fatalf("left %+v", p)
		}
		id := uuid.NewV4().String()
		if tr := post(`{"symbol":"NVDA","qty":5,"proposalId":"`+id+`"}`, http.StatusOK).Trade; tr.Qty != 5 || tr.Note != "Partial close" {
			t.Fatalf("by size: %+v", tr)
		}
		post(`{"symbol":"NVDA","qty":5,"proposalId":"`+id+`"}`, http.StatusConflict)
		for _, body := range []string{`{"symbol":"NVDA","pct":0}`, `{"symbol":"NVDA","pct":101}`, `{"symbol":"NVDA","pct":-5}`, `{"symbol":"NVDA","qty":0}`, `{"symbol":"NVDA","pct":5,"qty":1}`,
			`{"symbol":"NVDA","qty":0.0001}`, `{"symbol":"NOPE","pct":5}`, `{"symbol":"NVDA","pct":5,"proposalId":"x"}`} {
			post(body, http.StatusBadRequest)
		}
		if p := r.pos(); p.Qty != -25 {
			t.Fatalf("a refused close changed %+v", p)
		}
		// More than there is closes it and opens nothing.
		if out := post(`{"symbol":"NVDA","qty":1000}`, http.StatusOK); out.Trade.Qty != 25 || len(out.Portfolio.Positions) != 0 {
			t.Fatalf("more than all: %+v", out)
		}
		reconcile(t, r.e, r.user)
	})
}

func TestExitsHandler(t *testing.T) {
	r := newExitRig(t, ModePerp)
	do := serve(r.e)
	path := "/api/portfolio/positions/NVDA/exits"
	stranger := storetest.User(t, r.e.db)
	r.open("buy", 40, nil, nil)
	good := `{"stopLoss":190,"targets":[{"r":1,"sharePct":50},{"price":230,"sharePct":50}],"breakEven":true,"trail":{"pct":4,"armPct":5}}`
	if w := do("PUT", path, "", good); w.Code != http.StatusUnauthorized {
		t.Fatalf("signed out: %d", w.Code)
	}
	if w := do("PUT", path, stranger, good); w.Code != http.StatusNotFound {
		t.Fatalf("someone else: %d %s", w.Code, w.Body)
	}
	for _, body := range []string{`{`, `{"targets":[{"r":1,"sharePct":50}]}`, `{"stopLoss":201}`, `{"trail":{}}`, `{"targets":[{"price":1e400,"sharePct":50}]}`} {
		if w := do("PUT", path, r.user, body); w.Code != http.StatusBadRequest {
			t.Errorf("%s: %d %s", body, w.Code, w.Body)
		}
	}
	if w := do("PUT", path, r.user, `{"expectQty":4}`); w.Code != http.StatusConflict {
		t.Errorf("another size: %d %s", w.Code, w.Body)
	}
	w := do("PUT", path, r.user, good)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"stopKind":"fixed"`) || !strings.Contains(w.Body.String(), `"armed":false`) {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
}

// Exits drafted earlier never undo those the user has set since; what moves by itself is no change of theirs.
func TestSetExitsExpect(t *testing.T) {
	eachMode(t, func(t *testing.T, r *exitRig) {
		ctx := t.Context()
		r.open("buy", 10, ptr(180), &ExitPlan{Trail: &TrailPlan{Pct: 10}, Targets: []ExitTarget{{Price: 260, SharePct: 50}}})
		see := func() *SeenExits {
			p := r.pos()
			return &SeenExits{levels{p.StopLoss, p.TakeProfit}, p.Exits}
		}
		set := func(req ExitRequest) error { _, err := r.e.SetExits(ctx, r.user, "NVDA", req); return err }
		card := ExitRequest{Expect: see(), StopLoss: LevelAt(ptr(170)), DryRun: true}
		r.tick(220) // the trail moves the stop
		if err := set(card); err != nil {
			t.Fatalf("only the trail moved: %v", err)
		}
		for name, change := range map[string]ExitRequest{
			"another stop":     {StopLoss: LevelAt(ptr(205)), ExitPlan: ExitPlan{Trail: &TrailPlan{Pct: 10}, Targets: []ExitTarget{{Price: 260, SharePct: 50}}}},
			"a final target":   {TakeProfit: LevelAt(ptr(300)), ExitPlan: ExitPlan{Trail: &TrailPlan{Pct: 10}, Targets: []ExitTarget{{Price: 260, SharePct: 50}}}},
			"another trail":    {ExitPlan: ExitPlan{Trail: &TrailPlan{Pct: 12}, Targets: []ExitTarget{{Price: 260, SharePct: 50}}}},
			"another target":   {ExitPlan: ExitPlan{Trail: &TrailPlan{Pct: 10}, Targets: []ExitTarget{{Price: 270, SharePct: 50}}}},
			"no exits at all":  {StopLoss: LevelAt(nil)},
			"a break-even too": {ExitPlan: ExitPlan{BreakEven: true, Trail: &TrailPlan{Pct: 10}, Targets: []ExitTarget{{Price: 260, SharePct: 50}}}},
		} {
			seen := see()
			if err := set(change); err != nil {
				t.Fatalf("%s: %v", name, err)
			}
			if err := set(ExitRequest{Expect: seen, StopLoss: LevelAt(ptr(170))}); !errors.Is(err, ErrLevelsChanged) {
				t.Errorf("%s: %v", name, err)
			}
			if err := set(ExitRequest{Expect: see(), DryRun: true}); err != nil {
				t.Errorf("%s, seen as it is now: %v", name, err)
			}
			if err := set(ExitRequest{StopLoss: LevelAt(ptr(180)), TakeProfit: LevelAt(nil), ExitPlan: ExitPlan{Trail: &TrailPlan{Pct: 10}, Targets: []ExitTarget{{Price: 260, SharePct: 50}}}}); err != nil {
				t.Fatal(err)
			}
		}
		if _, _, err := r.e.ClosePart(ctx, r.user, CloseRequest{Symbol: "NVDA", Pct: ptr(50), ExpectQty: ptr(12)}); !errors.Is(err, ErrPositionChanged) || r.pos().Qty != 10 {
			t.Errorf("a close of another size: %v", err)
		}
		if _, _, err := r.e.ClosePart(ctx, r.user, CloseRequest{Symbol: "NVDA", Pct: ptr(50), ExpectQty: ptr(10)}); err != nil || r.pos().Qty != 5 {
			t.Errorf("a close of the size seen: %v", err)
		}
	})
}
