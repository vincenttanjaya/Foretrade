package forecast

import (
	"math"
	"testing"
)

func TestScoreChances(t *testing.T) {
	near := func(got *float64, want float64) bool { return got != nil && math.Abs(*got-want) < 1e-9 }
	// 0.8 and right, 0.8 and wrong, 0.3 and wrong: (0.04 + 0.64 + 0.09) / 3; always a third: (0.444 + 0.111 + 0.111) / 3.
	r := ScoreChances([]float64{.8, .8, .3}, []bool{true, false, false}, 1.0/3)
	if !near(r.Brier, .77/3) || !near(r.AnchorBrier, 2.0/9) || r.Claim.Status != "too_few" || r.Claim.MinN != claimMinN {
		t.Fatalf("%+v", r)
	}
	if r = ScoreChances(nil, nil, .5); r.Brier != nil {
		t.Fatalf("nothing to score: %+v", r)
	}
}
