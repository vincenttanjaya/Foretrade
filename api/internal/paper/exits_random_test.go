package paper

import (
	"errors"
	"maps"
	"math"
	"math/rand/v2"
	"slices"
	"testing"
)

// naiveExits is what hangs on a naive position: the targets still to come, the
// share of the position nobody took yet, and the stop as one number that moves.
type naiveExits struct {
	stop, take   float64      // 0 = none
	rungs        [][2]float64 // price, share; nearest first
	left         float64      // percent
	even, evened bool
	trail, arm   float64 // percent; trail 0 = none
	best         float64 // 0 = not started
}

func (n *naive) cloneExits() map[string]*naiveExits {
	out := maps.Clone(n.exits)
	for sym, x := range out {
		out[sym] = new(*x)
	}
	return out
}

// even is the naive break-even: the entry's cost and fee against the exit's proceeds, 0.02% worse than the mark, less its fee.
func (n *naive) even(sym string, fee float64) float64 {
	q := n.qty(sym)
	if q > 0 {
		return n.cost(sym) / q * (1 + fee) / (1 - fee) / 0.9998
	}
	return n.cost(sym) / q * (1 - fee) / (1 + fee) / 1.0002
}

// follow moves the stop as a mark does.
func (n *naive) follow(sym string, mark, fee float64) {
	x := n.exits[sym]
	if x == nil {
		return
	}
	d := sign(n.qty(sym))
	raise := func(to float64) {
		if x.stop == 0 || d*to > d*x.stop {
			x.stop = to
		}
	}
	if x.even && !x.evened && x.left < 100 && d*mark > d*n.even(sym, fee) {
		x.evened = true
		raise(n.even(sym, fee))
	}
	if x.trail > 0 {
		entry := n.cost(sym) / n.qty(sym)
		if x.best == 0 && (x.arm == 0 || d*(mark-entry)/entry*100 >= x.arm) || x.best != 0 && d*mark > d*x.best {
			x.best = mark
		}
		if x.best != 0 {
			raise(x.best - d*x.best*x.trail/100)
		}
	}
}

// work is one look of the watcher at sym; do books a fill.
func (n *naive) work(sym string, mark, fee float64, do func(signed, price float64)) (stops, targets int) {
	for {
		x := n.exits[sym]
		if x == nil {
			return stops, targets
		}
		q := n.qty(sym)
		d := sign(q)
		price := mark * (1 - 0.0002*d)
		switch {
		case x.stop != 0 && d*mark <= d*x.stop, x.take != 0 && d*mark >= d*x.take:
			do(-q, price)
			stops++
		case len(x.rungs) > 0 && d*mark >= d*x.rungs[0][0]:
			share := x.rungs[0][1]
			x.rungs = x.rungs[1:]
			targets++
			if share > x.left-0.05 {
				do(-q, price)
				continue
			}
			do(-q*share/x.left, price)
			x.left -= share
			n.follow(sym, mark, fee)
		default:
			n.follow(sym, mark, fee)
			return stops, targets
		}
	}
}

// randomExits is a plan for a position of direction d around mark, and the same for the model.
func randomExits(r *rand.Rand, d, mark float64) (ExitRequest, *naiveExits) {
	var req ExitRequest
	x := &naiveExits{left: 100}
	if r.IntN(3) > 0 {
		x.stop = mark * (1 - d*(0.005+0.05*r.Float64()))
	}
	req.StopLoss = LevelAt(nil)
	if x.stop != 0 {
		req.StopLoss = LevelAt(ptr(x.stop))
	}
	req.TakeProfit = LevelAt(nil)
	if r.IntN(4) == 0 {
		x.take = mark * (1 + d*(0.02+0.05*r.Float64()))
		req.TakeProfit = LevelAt(ptr(x.take))
	}
	share := 100.0
	for range r.IntN(5) {
		take := math.Round(share * (0.2 + 0.5*r.Float64()))
		if r.IntN(4) == 0 {
			take = share
		}
		if share -= take; take <= 0 {
			break
		}
		x.rungs = append(x.rungs, [2]float64{mark * (1 + d*(0.003+0.05*r.Float64())), take})
		req.Targets = append(req.Targets, ExitTarget{Price: x.rungs[len(x.rungs)-1][0], SharePct: take})
	}
	slices.SortFunc(x.rungs, func(a, b [2]float64) int { return int(sign(d * (a[0] - b[0]))) })
	if x.even = len(x.rungs) > 0 && r.IntN(2) == 0; x.even {
		req.BreakEven = true
	}
	if r.IntN(2) == 0 {
		x.trail, x.arm = []float64{3, 8}[r.IntN(2)], []float64{0, 2}[r.IntN(2)]
		req.Trail = &TrailPlan{Pct: x.trail, ArmPct: x.arm}
	}
	return req, x
}

// setExits puts a random plan on sym through the engine and the model. A plan
// whose first target the fees would eat is refused by both.
func (n *naive) setExits(t *testing.T, r *rand.Rand, e *Engine, user, sym string, mark, fee float64) {
	t.Helper()
	q := n.qty(sym)
	req, x := randomExits(r, sign(q), mark)
	_, err := e.SetExits(t.Context(), user, sym, req)
	var bad *ValidationError
	switch {
	case q == 0:
		if !errors.Is(err, ErrNoPosition) {
			t.Fatalf("exits on nothing: %v", err)
		}
		return
	case x.even && sign(q)*(x.rungs[0][0]-n.even(sym, fee)) <= 0:
		if !errors.As(err, &bad) {
			t.Fatalf("a break-even move behind the first target: %v", err)
		}
		return
	case err != nil:
		t.Fatalf("%+v: %v", req, err)
	}
	if was := n.exits[sym]; was != nil && was.trail == x.trail && was.arm == x.arm {
		x.best = was.best
	}
	n.exits[sym] = x
	n.follow(sym, mark, fee)
}

// closePart takes a random part of sym off by hand, in both; ok is false when both refused.
func (n *naive) closePart(t *testing.T, r *rand.Rand, e *Engine, user, sym string, mark, fee float64, do func(signed, price float64)) (ok bool) {
	t.Helper()
	q, req := n.qty(sym), CloseRequest{Symbol: sym}
	size := math.Abs(q)
	if r.IntN(2) == 0 {
		req.Pct = ptr([]float64{25, 50, 75, 100, 33.3}[r.IntN(5)])
		size *= *req.Pct / 100
	} else {
		req.Qty = ptr(max(size, 1) * 1.3 * r.Float64())
		size = min(size, *req.Qty)
	}
	price := mark * (1 - 0.0002*sign(q))
	tr, _, err := e.ClosePart(t.Context(), user, req)
	var bad *ValidationError
	switch {
	case q == 0:
		if !errors.Is(err, ErrNoPosition) {
			t.Fatalf("part of nothing: %v", err)
		}
		return false
	case size*price < 1 && size < math.Abs(q):
		if !errors.As(err, &bad) {
			t.Fatalf("$%v closed: %v", size*price, err)
		}
		return false
	case err != nil:
		t.Fatalf("%+v of %v: %v", req, q, err)
	}
	if !cents(tr.Qty*price, size*price) || (tr.Side == "sell") != (q > 0) {
		t.Fatalf("%+v of %v: %+v", req, q, tr)
	}
	do(-sign(q)*size, price)
	n.follow(sym, mark, fee)
	return true
}

// sameExits compares what hangs on pos with the model.
func (n *naive) sameExits(t *testing.T, pos Position) {
	t.Helper()
	x := n.exits[pos.Symbol]
	if x == nil {
		x = &naiveExits{left: 100}
	}
	level := func(name string, got *float64, want float64) {
		t.Helper()
		if (got == nil) != (want == 0) || got != nil && math.Abs(*got/want-1) > 1e-9 {
			t.Fatalf("%s: the %s is %v, want %v (%+v)", pos.Symbol, name, got, want, x)
		}
	}
	level("stop", pos.StopLoss, x.stop)
	level("target", pos.TakeProfit, x.take)
	var open []TargetState
	if pos.Exits != nil {
		for _, s := range pos.Exits.Targets {
			if s.FilledAt == nil {
				open = append(open, s)
			}
		}
	}
	if len(open) != len(x.rungs) {
		t.Fatalf("%s: %d targets to come, want %d", pos.Symbol, len(open), len(x.rungs))
	}
	for i, s := range open {
		want := math.Abs(n.qty(pos.Symbol))
		if share := x.rungs[i][1]; share <= x.left-0.05 {
			want *= share / x.left
		}
		if s.Price != x.rungs[i][0] || !cents(s.Qty*s.Price, want*s.Price) {
			t.Fatalf("%s: target %+v, want %v of it at %v", pos.Symbol, s, want, x.rungs[i][0])
		}
	}
}
