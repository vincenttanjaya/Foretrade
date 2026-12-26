package journal

import (
	"math"
	"reflect"
	"slices"
	"testing"
	"time"
)

var t0 = time.Date(2026, 11, 2, 9, 0, 0, 0, time.UTC) // a Monday

// at is t0 plus minutes.
func at(minutes float64) time.Time { return t0.Add(time.Duration(minutes * float64(time.Minute))) }

func near(a, b float64) bool { return math.Abs(a-b) <= 1e-9*max(1, math.Abs(a), math.Abs(b)) }

func is(t *testing.T, what string, got, want float64) {
	t.Helper()
	if !near(got, want) {
		t.Errorf("%s = %v, want %v", what, got, want)
	}
}

func isPtr(t *testing.T, what string, got *float64, want float64) {
	t.Helper()
	if got == nil {
		t.Errorf("%s = nil, want %v", what, want)
		return
	}
	is(t, what, *got, want)
}

// fill is a paper fill: its id is the minute it happened.
func fill(id, side string, minute, qty, price, fee float64) Fill {
	return Fill{ID: id, Account: Paper, Symbol: "BTC", Side: side, Qty: qty, Price: price, Fee: fee, At: at(minute), Source: "manual", StopsKnown: true}
}

func (f Fill) stop(price float64) Fill { f.Stop = &price; return f }

func TestRebuildScaling(t *testing.T) {
	x := 10.0
	open := fill("a", "buy", 0, 2, 100, 1).stop(90)
	open.Leverage = &x
	trades, skipped := Rebuild([]Fill{open,
		fill("b", "buy", 0.5, 1, 103, .5).stop(90), // a slice of the first order
		fill("c", "buy", 30, 3, 111, 1).stop(95),   // a scale-in
		fill("d", "sell", 60, 2, 120, 1).stop(95),  // a scale-out
		fill("e", "sell", 90, 4, 100, 2),
	}, []Funding{{Symbol: "BTC", At: at(45), Amount: -3}, {Symbol: "ETH", At: at(45), Amount: -100}, {Symbol: "BTC", At: at(91), Amount: -50}}, nil)
	if len(trades) != 1 || skipped != 0 {
		t.Fatalf("%d trades, %d skipped", len(trades), skipped)
	}
	p := trades[0]
	if p.ID != "p_a" || p.Status != "closed" || p.Side != "long" || p.Fills != 5 || p.Adds != 1 || p.Reduces != 1 || p.HoldSec != 5400 || p.ExitSource != "manual" {
		t.Errorf("shape: %+v", p)
	}
	avg := (2*100 + 103 + 3*111) / 6.0 // 106
	is(t, "entry", p.Entry, avg)
	isPtr(t, "exit", p.Exit, (2*120+4*100)/6.0)
	gross := 2*(120-avg) + 4*(100-avg)
	is(t, "gross", p.Gross, gross)
	is(t, "fees", p.Fees, 5.5)
	is(t, "funding", p.Funding, -3)
	is(t, "pnl", p.Pnl, gross-5.5-3)
	is(t, "qty", p.Qty, 6)
	is(t, "notional", p.Notional, 636)
	is(t, "open qty", p.OpenQty, 0)
	isPtr(t, "leverage", p.Leverage, 10)
	isPtr(t, "stop", p.Stop, 90)
	isPtr(t, "risk", p.RiskUsd, (avg-90)*6)
	isPtr(t, "r", p.R, p.Pnl/((avg-90)*6))
	if p.StopFrom != "order" || p.StopMoves != (StopMoves{Closer: 1}) {
		t.Errorf("stop from %q, moves %+v", p.StopFrom, p.StopMoves)
	}
}

func TestRebuildFlipSplitsTheFee(t *testing.T) {
	trades, _ := Rebuild([]Fill{fill("a", "buy", 0, 2, 100, 1), fill("b", "sell", 10, 5, 110, 5), fill("c", "buy", 20, 3, 100, 3)}, nil, nil)
	if len(trades) != 2 || trades[0].ID != "p_a" || trades[1].ID != "p_b" || trades[1].Side != "short" || trades[1].Status != "closed" {
		t.Fatalf("%+v", trades)
	}
	is(t, "long's pnl", trades[0].Pnl, 20-1-2)  // 2 of 5 closed it: 2 of the 5 fee
	is(t, "short's pnl", trades[1].Pnl, 30-3-3) // 3 of 5 opened it
	is(t, "short's qty", trades[1].Qty, 3)      //
	is(t, "long's notional", trades[0].Notional, 200)
}

func TestRebuildHedgeModeKeepsBothSides(t *testing.T) {
	leg := func(f Fill, side string) Fill { f.PositionSide, f.Account = side, Real; return f }
	trades, skipped := Rebuild([]Fill{
		leg(fill("old", "sell", -5, 1, 100, 0), "long"), // closes a long this history doesn't have
		leg(fill("a", "buy", 0, 1, 100, 0), "long"), leg(fill("b", "sell", 1, 1, 100, 0), "short"),
		leg(fill("c", "sell", 10, 1, 110, 0), "long"), leg(fill("d", "buy", 10, 1, 110, 0), "short"),
	}, []Funding{{Symbol: "BTC", PositionSide: "short", At: at(5), Amount: 2}}, nil)
	if len(trades) != 2 || skipped != 1 || trades[0].ID != "r_a" || trades[0].Side != "long" || trades[1].Side != "short" {
		t.Fatalf("%d skipped, %+v", skipped, trades)
	}
	is(t, "long", trades[0].Pnl, 10)
	is(t, "short", trades[1].Pnl, -10+2)
}

func TestRebuildOlderThanTheHistory(t *testing.T) {
	old := fill("x", "sell", 0, 1, 100, 1)
	old.RealizedPnL = new(12.0)
	opens := fill("y", "sell", 5, 1, 100, 1)
	opens.RealizedPnL = new(0.0)
	trades, skipped := Rebuild([]Fill{old, opens}, nil, nil)
	if skipped != 1 || len(trades) != 1 || trades[0].ID != "p_y" || trades[0].Side != "short" || trades[0].Status != "open" || trades[0].R != nil {
		t.Fatalf("%d skipped, %+v", skipped, trades)
	}
}

func TestRebuildPartOfAnOlderPosition(t *testing.T) {
	told := func(f Fill, realized float64) Fill { f.RealizedPnL = &realized; return f }
	leg := func(f Fill, side string) Fill { f.PositionSide = side; return f }
	for name, c := range map[string]struct {
		fills   []Fill
		status  []string
		skipped int
	}{
		// One was held at 100 before the first fill at hand; the exchange's average is 105, not 110.
		"an add to a position from before": {[]Fill{told(fill("a", "buy", 0, 1, 110, 0), 0), told(fill("b", "sell", 9, 2, 120, 0), 30)}, []string{"partial"}, 1},
		"the same, closed in two":          {[]Fill{told(fill("a", "buy", 0, 1, 110, 0), 0), told(fill("b", "sell", 9, 1, 120, 0), 15), told(fill("c", "sell", 10, 1, 120, 0), 15)}, []string{"partial"}, 1},
		"known whole":                      {[]Fill{told(fill("a", "buy", 0, 1, 110, 0), 0), told(fill("b", "sell", 9, 1, 120, 0), 10.004)}, []string{"closed"}, 0},
		"a real flip":                      {[]Fill{told(fill("a", "buy", 0, 1, 110, 0), 0), told(fill("b", "sell", 9, 3, 120, 0), 10)}, []string{"closed", "open"}, 0},
		"a flip that names its side":       {[]Fill{told(leg(fill("a", "buy", 0, 1, 110, 0), "long"), 0), told(leg(fill("b", "sell", 9, 3, 120, 0), "long"), 10), told(leg(fill("c", "buy", 10, 2, 100, 0), "short"), 40)}, []string{"closed", "closed"}, 0},
		"more than a hedge leg held":       {[]Fill{leg(fill("a", "buy", 0, 1, 110, 0), "long"), leg(fill("b", "sell", 9, 3, 120, 0), "long")}, []string{"partial"}, 1},
		"a source that never says":         {[]Fill{fill("a", "buy", 0, 1, 110, 0), fill("b", "sell", 9, 1, 120, 0)}, []string{"closed"}, 0},
	} {
		trades, skipped := Rebuild(c.fills, nil, nil)
		var got []string
		for _, x := range trades {
			got = append(got, x.Status)
			if x.Partial != (x.Status == "partial") || x.Partial && x.R != nil {
				t.Errorf("%s: %+v", name, x)
			}
		}
		if !slices.Equal(got, c.status) || skipped != c.skipped {
			t.Errorf("%s: %v, %d skipped", name, got, skipped)
		}
	}
}

func TestRebuildStops(t *testing.T) {
	short := func(id string, stop *float64) Fill { f := fill(id, "sell", 0, 1, 100, 0); f.Stop = stop; return f }
	level := func(minute float64, stop *float64) Level { return Level{Symbol: "BTC", At: at(minute), Stop: stop} }
	end := fill("z", "buy", 60, 1, 90, 0)
	for name, c := range map[string]struct {
		open   Fill
		levels []Level
		from   string
		moves  StopMoves
		r      *float64
	}{
		"moved down on a short is closer": {short("a", new(110.0)), []Level{level(5, new(105.0)), level(6, new(105.0))}, "order", StopMoves{Closer: 1}, new(1.0)},
		"moved up on a short is further":  {short("a", new(110.0)), []Level{level(5, new(120.0))}, "order", StopMoves{Further: 1}, new(1.0)},
		"removed, then set again":         {short("a", new(110.0)), []Level{level(5, nil), level(6, new(108.0))}, "order", StopMoves{Removed: 1}, new(1.0)},
		"set later":                       {short("a", nil), []Level{level(5, new(105.0))}, "later", StopMoves{}, new(2.0)},
		"a stop in profit risks nothing":  {short("a", nil), []Level{level(5, new(95.0))}, "later", StopMoves{}, nil},
		"a trail's steps are no decision": {short("a", new(110.0)), []Level{{Symbol: "BTC", At: at(5), Stop: new(104.0), Auto: true}, level(6, new(106.0))}, "order", StopMoves{Further: 1}, new(1.0)},
		"never":                           {short("a", nil), nil, "", StopMoves{}, nil},
	} {
		trades, _ := Rebuild([]Fill{c.open, end}, nil, append(c.levels, level(70, new(1.0)))) // the last one is after the close
		p := trades[0]
		if p.StopFrom != c.from || p.StopMoves != c.moves || (p.R == nil) != (c.r == nil) || c.r != nil && !near(*p.R, *c.r) {
			t.Errorf("%s: from %q moves %+v r %v", name, p.StopFrom, p.StopMoves, p.R)
		}
	}
}

func TestRebuildBadAndDustFills(t *testing.T) {
	trades, _ := Rebuild([]Fill{fill("n", "buy", 0, math.NaN(), 100, 0), fill("p", "buy", 0, 1, 0, 0), fill("s", "hold", 0, 1, 100, 0),
		fill("a", "buy", 1, .1, 100, 0), fill("b", "buy", 2, .2, 100, 0), fill("c", "sell", 3, .3, 101, 0)}, nil, nil) // .1+.2 ≠ .3 in floats
	if len(trades) != 1 || trades[0].ID != "p_a" || trades[0].Status != "closed" {
		t.Fatalf("%+v", trades)
	}
}

func TestRebuildIsPure(t *testing.T) {
	in := []Fill{fill("a", "buy", 0, 2, 100, 1).stop(90), fill("b", "sell", 10, 5, 110, 5), fill("c", "buy", 20, 3, 100, 3)}
	a, _ := Rebuild(in, nil, nil)
	b, _ := Rebuild(in, nil, nil)
	if !reflect.DeepEqual(a, b) || in[1].Qty != 5 || in[1].Fee != 5 {
		t.Error("the same fills gave different trades, or were changed")
	}
}

// Binance and Bitget pay funding on a contract without saying for which side of a hedged account.
func TestRebuildFundingWithoutASide(t *testing.T) {
	side := func(f Fill, position string) Fill { f.PositionSide = position; return f }
	trades, _ := Rebuild([]Fill{side(fill("a", "buy", 0, 1, 100, 0), "long"), side(fill("b", "sell", 100, 1, 110, 0), "long"),
		side(fill("c", "sell", 200, 1, 100, 0), "short"), side(fill("d", "buy", 300, 1, 100, 0), "long"), side(fill("e", "sell", 400, 1, 110, 0), "long"), side(fill("f", "buy", 500, 1, 90, 0), "short"),
	}, []Funding{{Symbol: "BTC", At: at(50), Amount: -3}, {Symbol: "BTC", At: at(150), Amount: -100}, {Symbol: "BTC", At: at(250), Amount: 2}, {Symbol: "BTC", At: at(350), Amount: -7}}, nil)
	for i, want := range []struct {
		funding float64
		missing bool
	}{{-3, false}, {2, true}, {0, true}} { // the long alone; the short, then both; the long beside it
		if x := trades[i]; x.Funding != want.funding || x.FundingMissing != want.missing {
			t.Errorf("trade %d: funding %v, missing %v, want %+v", i, x.Funding, x.FundingMissing, want)
		}
	}
}

// What Foretrade calls a contract can change while it is held: Binance's list was not read yet, or no longer has it.
func TestRebuildFollowsTheContractNotItsName(t *testing.T) {
	named := func(f Fill, symbol string) Fill { f.Symbol, f.Contract, f.Book = symbol, "NVDAUSDT", "b"; return f }
	trades, _ := Rebuild([]Fill{named(fill("a", "buy", 0, 1, 100, 0), "NVDAUSDT"), named(fill("b", "sell", 100, 1, 110, 0), "NVDA@BINANCE")},
		[]Funding{{Symbol: "NVDA@BINANCE", Contract: "NVDAUSDT", Book: "b", At: at(50), Amount: -3}}, nil)
	if len(trades) != 1 || trades[0].Status != "closed" || trades[0].Pnl != 7 {
		t.Errorf("%+v", trades)
	}
}
