package strategy

import (
	"testing"

	"github.com/vincenttanjaya/Foretrade/api/internal/market"
	"github.com/vincenttanjaya/Foretrade/api/internal/paper"
)

// What one bar does to a position: the stop or the liquidation before the
// target, and an open beyond a level fills at the open.
func TestExitsWithinOneBar(t *testing.T) {
	bar := market.Candle{O: 100, H: 110, L: 90, C: 100}
	for name, c := range map[string]struct {
		side       int
		c          market.Candle
		stop, liq  float64
		target     float64
		adverse    float64 // 0 = not hit
		liquidated bool
		take       float64
	}{
		"nothing near":             {side: 1, c: bar, stop: 80, target: 120},
		"no levels":                {side: 1, c: bar},
		"long stop and target":     {side: 1, c: bar, stop: 95, target: 105, adverse: 95, take: 105},
		"short stop and target":    {side: -1, c: bar, stop: 105, target: 95, adverse: 105, take: 95},
		"long gap below the stop":  {side: 1, c: market.Candle{O: 88, H: 92, L: 85, C: 90}, stop: 95, adverse: 88},
		"short gap above the stop": {side: -1, c: market.Candle{O: 112, H: 115, L: 108, C: 110}, stop: 105, adverse: 112},
		"long gap over the target": {side: 1, c: market.Candle{O: 112, H: 115, L: 108, C: 110}, target: 105, take: 112},
		"liquidation before stop":  {side: 1, c: bar, stop: 92, liq: 94, adverse: 94, liquidated: true},
		"stop before liquidation":  {side: 1, c: bar, stop: 96, liq: 94, adverse: 96},
	} {
		t.Run(name, func(t *testing.T) {
			px, liquidated, hit := AdverseExit(c.side, c.c, c.stop, c.liq)
			if hit != (c.adverse > 0) || hit && px != c.adverse || liquidated != c.liquidated {
				t.Errorf("adverse %v %v %v, want %v", px, liquidated, hit, c.adverse)
			}
			if px, hit := TargetExit(c.side, c.c, c.target); hit != (c.take > 0) || hit && px != c.take {
				t.Errorf("target %v %v, want %v", px, hit, c.take)
			}
		})
	}
}

// An order never needs more than there is, over the steps of the margin table too.
func TestOrderValueFitsTheEquity(t *testing.T) {
	terms, _ := paper.PopdexMargin("")
	for _, lev := range []int{1, 3, 20} {
		for _, equity := range []float64{100, 10_000, 5e6} {
			for _, held := range []float64{0, equity / 2} {
				v := OrderValue(terms, lev, equity, held, equity, paper.Slippage)
				if need := terms.Initial(held+v, lev) + v*(terms.FeeRate+paper.Slippage); v <= 0 || need > equity*(1+1e-9) {
					t.Errorf("%dx on %v, holding %v: %v needs %v", lev, equity, held, v, need)
				}
			}
		}
	}
}
