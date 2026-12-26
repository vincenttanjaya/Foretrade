package practice

import (
	"encoding/json"
	"math"
	"reflect"
	"strings"
	"testing"

	"github.com/vincenttanjaya/Foretrade/api/internal/market"
	"github.com/vincenttanjaya/Foretrade/api/internal/paper"
)

const day = 86_400

func terms() paper.PerpMargin { return termsFor(market.AssetInfo{Symbol: "NVDA"}) }

// round is a game on daily bars of o, h, l, c; the first is known at the start.
func round(bars ...[4]float64) Setup {
	s := Setup{Sec: day, Terms: terms()}
	s.Terms.BaseFunding = 0 // on its own in TestFunding
	for i, b := range bars {
		s.Bars = append(s.Bars, market.Candle{T: int64(i+1) * day, O: b[0], H: b[1], L: b[2], C: b[3]})
	}
	return s
}

func near(t *testing.T, what string, got, want float64) {
	t.Helper()
	if math.Abs(got-want) > 1e-6*max(1, math.Abs(want)) {
		t.Errorf("%s = %v, want %v", what, got, want)
	}
}

func must(t *testing.T, g *Game, o Order) Action {
	t.Helper()
	a, err := g.act(o)
	if err != nil {
		t.Fatalf("%+v: %v", o, err)
	}
	return a
}

var start = [4]float64{100, 101, 99, 100}

// How a position ends: at which price, for which reason, and what the account keeps.
func TestExits(t *testing.T) {
	const slip, fee = paper.Slippage, paper.PerpFeeRate
	for name, c := range map[string]struct {
		order Order
		bars  [][4]float64
		end   string  // "" = still open
		level float64 // the exit's price before slippage
	}{
		"nothing hit":                    {Order{Kind: Buy, Leverage: 2, MarginPct: 50, Stop: 90, Target: 110}, [][4]float64{{100, 105, 95, 102}}, "", 0},
		"long stop":                      {Order{Kind: Buy, Leverage: 2, MarginPct: 50, Stop: 95}, [][4]float64{{100, 101, 94, 100}}, "stop", 95},
		"long target":                    {Order{Kind: Buy, Leverage: 2, MarginPct: 50, Target: 105}, [][4]float64{{100, 106, 99, 100}}, "target", 105},
		"both in one bar: stop first":    {Order{Kind: Buy, Leverage: 2, MarginPct: 50, Stop: 95, Target: 105}, [][4]float64{{100, 106, 94, 105}}, "stop", 95},
		"short, both in one bar":         {Order{Kind: Sell, Leverage: 2, MarginPct: 50, Stop: 105, Target: 95}, [][4]float64{{100, 106, 94, 95}}, "stop", 105},
		"gap through the stop":           {Order{Kind: Buy, Leverage: 2, MarginPct: 50, Stop: 95}, [][4]float64{{90, 92, 88, 91}}, "stop", 90},
		"short, gap through the stop":    {Order{Kind: Sell, Leverage: 2, MarginPct: 50, Stop: 105}, [][4]float64{{111, 112, 109, 110}}, "stop", 111},
		"gap over the target":            {Order{Kind: Buy, Leverage: 2, MarginPct: 50, Target: 105}, [][4]float64{{108, 109, 106, 107}}, "target", 108},
		"short target":                   {Order{Kind: Sell, Leverage: 2, MarginPct: 50, Target: 95}, [][4]float64{{100, 101, 94, 96}}, "target", 95},
		"later bar":                      {Order{Kind: Buy, Leverage: 2, MarginPct: 50, Stop: 95}, [][4]float64{{100, 104, 98, 103}, {103, 104, 94, 96}}, "stop", 95},
		"stop beyond what the bar shows": {Order{Kind: Sell, Leverage: 1, MarginPct: 100, Stop: 130}, [][4]float64{{100, 120, 99, 119}}, "", 0},
	} {
		t.Run(name, func(t *testing.T) {
			g := newGame(round(append([][4]float64{start}, c.bars...)...))
			a := must(t, g, c.order)
			for range c.bars {
				g.next()
			}
			if c.end == "" {
				if g.pos == nil {
					t.Fatalf("closed: %+v", g.trades)
				}
				return
			}
			if g.pos != nil || len(g.trades) != 1 || g.trades[0].End != c.end {
				t.Fatalf("trades %+v", g.trades)
			}
			side := 1.0
			if c.order.Kind == Sell {
				side = -1
			}
			entry, exit := 100*(1+side*slip), c.level*(1-side*slip)
			qty := a.Usd / entry
			near(t, "exit", g.trades[0].Exit, exit)
			near(t, "account", g.cash, StartUSD+side*qty*(exit-entry)-a.Usd*fee-qty*exit*fee)
		})
	}
}

// With no stop, 20x is taken by the venue: at the price its own margin table gives, never below zero.
func TestLiquidation(t *testing.T) {
	g := newGame(round(start, [4]float64{100, 100.5, 99.5, 100}, [4]float64{99, 99, 80, 95}, start))
	must(t, g, Order{Kind: Buy, Leverage: 20, MarginPct: 100})
	want := g.liquidation()
	if want < 95 || want > 99 {
		t.Fatalf("liquidation at %v", want)
	}
	g.next()
	if g.pos == nil {
		t.Fatal("liquidated too early")
	}
	g.next()
	if g.pos != nil || g.liquidations != 1 || g.trades[0].End != "liquidation" {
		t.Fatalf("%+v", g.trades)
	}
	near(t, "exit", g.trades[0].Exit, want*(1-paper.Slippage))
	if g.cash <= 0 || g.cash > StartUSD*0.6 {
		t.Errorf("left with %v", g.cash)
	}

	// A gap past the bankruptcy price: the account is empty, not negative, and the round is over.
	g = newGame(round(start, [4]float64{50, 55, 45, 50}, start))
	must(t, g, Order{Kind: Buy, Leverage: 20, MarginPct: 100})
	g.next()
	if g.cash != 0 || !g.Over() || g.worst != 100 {
		t.Errorf("cash %v, over %v, worst %v", g.cash, g.Over(), g.worst)
	}
	if v := (score(g, nil, nil)); v.ReturnPct != -100 {
		t.Errorf("result %v", v.ReturnPct)
	}
}

// Longs pay the base rate for the time that went by, shorts receive it, weekends too.
func TestFunding(t *testing.T) {
	s := round(start, start, start)
	s.Terms.BaseFunding = 0.0001 // an hour
	s.Bars[2].T += 2 * day       // Friday to Monday
	for kind, sign := range map[string]float64{Buy: -1, Sell: 1} {
		g := newGame(s)
		must(t, g, Order{Kind: kind, Leverage: 1, MarginPct: 50})
		qty := g.pos.qty
		g.next()
		near(t, kind+" one day", g.funding, sign*qty*100*0.0001*24)
		g.next()
		near(t, kind+" four days", g.funding, sign*qty*100*0.0001*24*4)
	}
}

func TestOrders(t *testing.T) {
	flat := func(*testing.T, *Game) {}
	long := func(t *testing.T, g *Game) { must(t, g, Order{Kind: Buy, Leverage: 5, MarginPct: 20, Stop: 95}) }
	full := func(t *testing.T, g *Game) { must(t, g, Order{Kind: Buy, Leverage: 5, MarginPct: 100}) }
	for name, c := range map[string]struct {
		before func(*testing.T, *Game)
		order  Order
		want   string // part of the refusal; "" = filled
	}{
		"buy":                      {flat, Order{Kind: Buy, Leverage: 20, MarginPct: 100}, ""},
		"by risk":                  {flat, Order{Kind: Sell, Leverage: 3, RiskPct: 1, Stop: 102}, ""},
		"add":                      {long, Order{Kind: Buy, MarginPct: 20, Stop: 96}, ""},
		"other way":                {long, Order{Kind: Sell, Leverage: 5, MarginPct: 20}, "Close the position first"},
		"no leverage":              {flat, Order{Kind: Buy, MarginPct: 20}, "from 1 to 20"},
		"too much leverage":        {flat, Order{Kind: Buy, Leverage: 21, MarginPct: 20}, "from 1 to 20"},
		"no size":                  {flat, Order{Kind: Buy, Leverage: 1}, "one of them"},
		"two sizes":                {flat, Order{Kind: Buy, Leverage: 1, MarginPct: 1, RiskPct: 1, Stop: 90}, "one of them"},
		"risk without a stop":      {flat, Order{Kind: Buy, Leverage: 1, RiskPct: 1}, "needs a stop"},
		"risk with a close stop":   {flat, Order{Kind: Buy, Leverage: 1, RiskPct: 5, Stop: 99.9}, "wider stop"},
		"margin over the account":  {flat, Order{Kind: Buy, Leverage: 1, MarginPct: 101}, "up to 100%"},
		"dust":                     {flat, Order{Kind: Buy, Leverage: 1, MarginPct: 0.05}, "smallest order"},
		"nothing left to add":      {full, Order{Kind: Buy, MarginPct: 50}, "no margin left"},
		"long, stop above":         {flat, Order{Kind: Buy, Leverage: 1, MarginPct: 10, Stop: 100}, "stop must be below"},
		"long, target below":       {flat, Order{Kind: Buy, Leverage: 1, MarginPct: 10, Target: 99}, "target must be above"},
		"short, stop below":        {flat, Order{Kind: Sell, Leverage: 1, MarginPct: 10, Stop: 99}, "stop must be above"},
		"short, target above":      {flat, Order{Kind: Sell, Leverage: 1, MarginPct: 10, Target: 101}, "target must be below"},
		"close":                    {long, Order{Kind: Close}, ""},
		"close nothing":            {flat, Order{Kind: Close}, "nothing to close"},
		"levels":                   {long, Order{Kind: Levels, Stop: 97, Target: 120}, ""},
		"levels without position":  {flat, Order{Kind: Levels, Stop: 97}, "no position"},
		"levels on the wrong side": {long, Order{Kind: Levels, Stop: 101}, "stop must be below"},
		"not a number":             {flat, Order{Kind: Buy, Leverage: 1, MarginPct: math.NaN()}, "positive"},
		"unknown":                  {flat, Order{Kind: "hodl"}, "action must be"},
	} {
		t.Run(name, func(t *testing.T) {
			g := newGame(round(start, start))
			c.before(t, g)
			fills, cash := len(g.fills), g.cash
			_, err := g.act(c.order)
			if c.want == "" {
				if err != nil {
					t.Fatal(err)
				}
				if g.pos != nil && g.Terms.Initial(g.value(), g.pos.leverage) > g.equity()*(1+1e-9) {
					t.Errorf("margin %v over the equity %v", g.Terms.Initial(g.value(), g.pos.leverage), g.equity())
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("got %v, want %q", err, c.want)
			}
			if len(g.fills) != fills || g.cash != cash {
				t.Error("a refused order changed the account")
			}
		})
	}
}

// A size from the risk loses exactly that at the stop, costs included, long and short.
func TestRiskSizeLosesTheRisk(t *testing.T) {
	for kind, c := range map[string]struct {
		stop float64
		bar  [4]float64
	}{Buy: {96, [4]float64{100, 100, 95, 97}}, Sell: {104, [4]float64{100, 105, 100, 103}}} {
		g := newGame(round(start, c.bar, start))
		must(t, g, Order{Kind: kind, Leverage: 10, RiskPct: 2, Stop: c.stop})
		near(t, kind+" risk noted", g.pos.trade.RiskPct, 2)
		g.next()
		near(t, kind+" account", g.cash, StartUSD*0.98)
	}
}

// A round read back from storage is the same round, to the last cent.
func TestReplay(t *testing.T) {
	s := round(start, [4]float64{100, 104, 98, 103}, [4]float64{103, 106, 101, 105}, [4]float64{105, 107, 99, 100}, [4]float64{100, 103, 97, 99}, start)
	s.Terms.BaseFunding = 1e-5
	g := newGame(s)
	var actions []Action
	do := func(o Order) { actions = append(actions, must(t, g, o)) }
	do(Order{Kind: Buy, Leverage: 3, MarginPct: 40, Stop: 95})
	g.next()
	do(Order{Kind: Buy, MarginPct: 20, Stop: 97, Target: 115})
	g.next()
	do(Order{Kind: Levels, Stop: 96})
	do(Order{Kind: Close})
	do(Order{Kind: Sell, Leverage: 5, RiskPct: 1, Stop: 110})
	g.next()
	g.next()

	stored, err := json.Marshal(actions)
	if err != nil {
		t.Fatal(err)
	}
	var back []Action
	if err := json.Unmarshal(stored, &back); err != nil {
		t.Fatal(err)
	}
	if again := play(s, back, 4); !reflect.DeepEqual(again, g) {
		t.Fatalf("replayed\n%+v\nplayed\n%+v", again, g)
	}
	if tr := g.trades[0]; tr.Adds != 1 || tr.Further != 1 || !tr.StopFirst {
		t.Errorf("trade %+v", tr)
	}
}

// The last bar and an empty account end a round.
func TestOver(t *testing.T) {
	g := newGame(round(start, start))
	if g.Over() {
		t.Fatal("over before it began")
	}
	if g.next(); !g.Over() {
		t.Fatal("not over on the last bar")
	}
}

// The worst drop counts the low inside a bar, from the highest close before it.
func TestWorstDrop(t *testing.T) {
	s := round(start, [4]float64{100, 120, 100, 120}, [4]float64{120, 121, 60, 118}, start)
	s.Terms.FeeRate = 0
	h := hold(s, 2)
	if h.worst < 49 || h.worst > 51 {
		t.Errorf("worst %v, want about 50", h.worst)
	}
}

// The sizes the ticket shows are worked out in the browser; web/src/lib/practice.test.ts pins the same figures.
func TestOrderSizes(t *testing.T) {
	for _, c := range []struct {
		order Order
		usd   float64
	}{
		{Order{Kind: Buy, Leverage: 10, RiskPct: 2, Stop: 96}, 4876.7403},
		{Order{Kind: Sell, Leverage: 20, MarginPct: 100}, 197941.4093},
		{Order{Kind: Buy, Leverage: 3, MarginPct: 25}, 7500},
	} {
		if a := must(t, newGame(round(start, start)), c.order); math.Abs(a.Usd-c.usd) > 0.01 {
			t.Errorf("%+v: %v, want %v", c.order, a.Usd, c.usd)
		}
	}
}
