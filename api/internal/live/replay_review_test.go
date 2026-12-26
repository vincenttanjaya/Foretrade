package live

import (
	"math"
	"math/rand/v2"
	"testing"
	"time"
)

func fillAt(second int, side string, qty, price float64, realized *float64) Fill {
	return Fill{Symbol: "BTC", VenueSymbol: "BTCUSDT", Side: side, Qty: qty, Price: price, RealizedPnl: realized,
		At: time.Date(2026, 12, 1, 9, 0, second, 0, time.UTC)}
}

// One market order that turns a position over is several fills in one second:
// those that close it state a profit, those that open the other side state 0.
// The short it leaves must not vanish.
func TestReplayFlipWithinOneSecond(t *testing.T) {
	zero := new(0.0)
	for _, opens := range []*float64{zero, nil} { // some files leave the cell empty
		got, _ := replay([]Fill{
			fillAt(0, "buy", 1, 100, opens),
			fillAt(5, "sell", 0.5, 110, new(5.0)),
			fillAt(5, "sell", 1, 110, opens),
			fillAt(5, "sell", 0.5, 110, new(5.0)),
		}, nil)
		if len(got) != 1 || got[0].Side != Short || got[0].Qty != 1 || got[0].Entry != 110 || got[0].partial {
			t.Fatalf("got %+v, want short 1 at 110", got)
		}
	}
}

// An export without a profit column: what the file's own fills realized since
// the balance was stated is worked out, not left out.
func TestReplayRealizedWithoutAColumn(t *testing.T) {
	since := time.Date(2026, 12, 1, 9, 0, 3, 0, time.UTC)
	fee := func(f Fill, usd float64) Fill { f.Fee = usd; return f }
	fills := []Fill{
		fee(fillAt(0, "buy", 2, 100, nil), 1),
		fee(fillAt(1, "sell", 0.5, 120, nil), 1),     // before the balance: in it already
		fee(fillAt(4, "sell", 1, 70, nil), 2),        // −30
		fee(fillAt(5, "sell", 1.5, 90, nil), 3),      // closes 0.5 at −5, opens a short of 1
		fee(fillAt(6, "buy", 0.5, 80, nil), 1),       // +5
		fee(fillAt(7, "buy", 0.1, 80, new(1.25)), 0), // the exchange's own word counts where it gives one
	}
	held, realized := replay(fills, &since)
	if want := -30 - 5 + 5 + 1.25 - 6; math.Abs(realized-want) > 1e-9 {
		t.Errorf("realized %v, want %v", realized, want)
	}
	if len(held) != 1 || held[0].Side != Short || math.Abs(held[0].Qty-0.4) > 1e-12 {
		t.Errorf("held %+v", held)
	}
	if _, all := replay(fills, nil); all != 0 {
		t.Errorf("realized %v with no balance to add it to", all)
	}
}

// A venue that fills orders of an account and states each profit, its export
// cut to whole seconds and in any order within one: replaying it gives back
// the account, and the result stated or worked out is the same.
func TestReplayAgainstAVenue(t *testing.T) {
	for seed := range uint64(300) {
		r := rand.New(rand.NewPCG(seed, 7))
		var fills []Fill
		signed, entry, total, price := 0.0, 0.0, 0.0, 100.0
		for second := range 12 {
			price *= math.Exp(r.NormFloat64() * 0.02)
			dir := float64(1 - 2*r.IntN(2))
			var group []Fill
			for left := 1 + r.IntN(6); left > 0; { // one order, in slices of whole lots
				lots := min(left, 1+r.IntN(3))
				if signed*dir < 0 { // a slice closes or opens, never both
					lots = min(lots, int(math.Abs(signed)))
				}
				left -= lots
				q, realized := float64(lots), 0.0
				if signed*dir < 0 {
					realized = -dir * (price - entry) * q
				} else {
					entry = (entry*math.Abs(signed) + price*q) / (math.Abs(signed) + q)
				}
				signed += dir * q
				total += realized
				side := "buy"
				if dir < 0 {
					side = "sell"
				}
				group = append(group, fillAt(second, side, q, price, &realized))
			}
			r.Shuffle(len(group), func(i, j int) { group[i], group[j] = group[j], group[i] })
			fills = append(fills, group...)
		}
		begin := time.Time{}
		got, realized := replay(fills, &begin)
		have := 0.0
		if len(got) == 1 {
			have = got[0].Qty * got[0].sign()
		}
		if have != signed || signed != 0 && (math.Abs(got[0].Entry-entry) > 1e-9 || got[0].partial) || math.Abs(realized-total) > 1e-9 {
			t.Fatalf("seed %d: %+v realized %v, want %v at %v realized %v", seed, got, realized, signed, entry, total)
		}
		for i := range fills {
			fills[i].RealizedPnl = nil
		}
		if got, realized = replay(fills, &begin); len(got) > 1 || math.Abs(realized-total) > 1e-9 {
			t.Fatalf("seed %d without profits: %+v realized %v, want %v", seed, got, realized, total)
		}
	}
}
