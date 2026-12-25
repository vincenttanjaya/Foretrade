package hold

import (
	"math"
	"testing"

	"github.com/vincenttanjaya/Foretrade/api/internal/paper"
)

// free has no fee, so the figures below are round. Maintenance is 5%.
var free = Terms{Venue: "Test", MaxLeverage: 20, Tiers: []paper.PerpTier{{UpTo: 1e9, MaxLeverage: 20, MaintenanceRate: 0.05}}}

func TestTicketByHand(t *testing.T) {
	falls := bars(t, [4]float64{100, 100, 100, 100}, [4]float64{99, 99, 80, 85}, [4]float64{85, 120, 84, 120})
	gaps := bars(t, [4]float64{100, 100, 100, 100}, [4]float64{70, 75, 68, 75}, [4]float64{75, 120, 75, 120})
	single := ticket{side: 1, money: 100, steps: []step{{1, 1000}}}

	// $1,000 on $100: 100 + 1000(p−1) = 50p → p = 900/950. What is left there is 50p.
	liq := 900.0 / 950
	r := falls.run(0, 2, single, 0, free)
	if r.fate != liquidated {
		t.Fatalf("10× through a 20%% fall: fate %v", r.fate)
	}
	near(t, "lost at the liquidation price", r.pnl, 50*liq-100)
	near(t, "liquidation price", single.liquidationAt(1, 0, 0, free), liq)

	// A gap past it takes everything, and never more.
	if r := gaps.run(0, 2, single, 0, free); r.fate != liquidated || r.pnl != -100 {
		t.Errorf("a gap to 70: %+v, want −100", r)
	}

	// A stop at 97 fills there; through a gap, at the open.
	stop := ticket{side: 1, money: 500, steps: []step{{1, 1000}}, stop: 0.97}
	if r := falls.run(0, 2, stop, 0, free); r.fate != stopped || math.Abs(r.pnl+30) > 1e-9 {
		t.Errorf("stopped at 97: %+v, want −30", r)
	}
	if r := gaps.run(0, 2, stop, 0, free); r.fate != stopped || math.Abs(r.pnl+300) > 1e-9 {
		t.Errorf("stopped by a gap to 70: %+v, want −300", r)
	}
	// A stop beyond the liquidation price never fills.
	late := ticket{side: 1, money: 100, steps: []step{{1, 1000}}, stop: 0.9}
	if r := falls.run(0, 2, late, 0, free); r.fate != liquidated {
		t.Errorf("a stop past the liquidation: fate %v", r.fate)
	}

	// $500 at 100 and $500 at 90 with $300 behind: average 94.7, held through
	// the low of 80 (300 − 100 − 55.6 = 144 against 52 of maintenance), out at 120.
	staged := ticket{side: 1, money: 300, steps: []step{{1, 500}, {0.9, 500}}}
	r = falls.run(0, 2, staged, 0, free)
	if r.fate != held || r.filled != 2 {
		t.Fatalf("staged: %+v", r)
	}
	near(t, "staged result", r.pnl, 500*1.2+500/0.9*1.2-1000)
	near(t, "staged at the target", staged.at(1.2, 2, 0, 0, free), 500*1.2+500/0.9*1.2-1000)
	// Through the gap the second step fills at the open of 70, not at 90.
	r = gaps.run(0, 2, staged, 0, free)
	near(t, "step filled at the gap", r.pnl, 500*1.2+500/0.7*1.2-1000)

	// The same day fills the step, then goes through the liquidation price of both.
	thin := ticket{side: 1, money: 100, steps: []step{{1, 500}, {0.9, 500}}}
	r = falls.run(0, 2, thin, 0, free)
	if r.fate != liquidated || r.filled != 2 || r.pnl <= -100 || r.pnl > -45 {
		t.Errorf("staged on too little: %+v", r)
	}

	// Short: 100 − 1000(p−1) = 50p → p = 1100/1050.
	short := ticket{side: -1, money: 100, steps: []step{{1, 1000}}}
	near(t, "short liquidation", short.liquidationAt(1, 0, 0, free), 1100.0/1050)
	if r := falls.run(0, 1, short, 0, free); r.fate != held || math.Abs(r.pnl-150) > 1e-9 {
		t.Errorf("a short down to 85: %+v, want +150", r)
	}
	if r := falls.run(0, 2, short, 0, free); r.fate != liquidated {
		t.Errorf("a short through 120: %+v", r)
	}

	// Funding of 0.1% an hour for a day on $1,000: $24, off the money behind it.
	near(t, "funding in the result", single.at(1.1, 1, 1, 0.001, free), 100-24)
	near(t, "funding moves the liquidation closer", single.liquidationAt(1, 1, 0.001, free), 924.0/950)
	near(t, "a short is paid it", short.at(1, 1, 1, 0.001, free), 24)
}
