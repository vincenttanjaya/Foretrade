package paper

import (
	"math"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/vincenttanjaya/Foretrade/api/internal/market"
)

func TestCheckTerms(t *testing.T) {
	recorded, on := Recorded()
	if len(recorded) != 114 || on.Format(time.DateOnly) != perpTermsAsOf {
		t.Fatalf("%d recorded on %v", len(recorded), on)
	}
	for contract, x := range recorded {
		if err := CheckTerms(x); err != nil {
			t.Errorf("%s: %v", contract, err)
		}
	}
	one := func(tiers ...PerpTier) ContractTerms { return ContractTerms{tiers, 0.0225} }
	for name, bad := range map[string]ContractTerms{
		"no steps":                    one(),
		"no funding cap":              {[]PerpTier{{200e3, 20, 0.03}}, 0},
		"a funding cap in percent":    {[]PerpTier{{200e3, 20, 0.03}}, 2.25},
		"maintenance in percent":      one(PerpTier{200e3, 20, 3}),
		"no maintenance":              one(PerpTier{200e3, 20, 0}),
		"maintenance past the margin": one(PerpTier{200e3, 20, 0.05}),
		"no leverage":                 one(PerpTier{200e3, 0, 0.03}),
		"an absurd leverage":          one(PerpTier{200e3, 1000, 0.0006}),
		"steps that shrink":           one(PerpTier{200e3, 20, 0.03}, PerpTier{100e3, 10, 0.06}),
		"leverage that rises":         one(PerpTier{200e3, 10, 0.03}, PerpTier{500e3, 20, 0.031}),
		"maintenance that falls":      one(PerpTier{200e3, 20, 0.03}, PerpTier{500e3, 10, 0.02}),
		"not a number":                one(PerpTier{math.NaN(), 20, 0.03}),
		"a rate that is not a number": one(PerpTier{200e3, 20, math.NaN()}),
	} {
		if CheckTerms(bad) == nil {
			t.Errorf("%s was accepted", name)
		}
		if got := RecordedBook().With(map[string]*Entry{"NVDAUSDT": {ContractTerms: bad}}, on).MaxLeverage("NVDAUSDT"); got != 20 {
			t.Errorf("%s: put in force, cap %d", name, got)
		}
	}
}

func TestTighter(t *testing.T) {
	was := ContractTerms{[]PerpTier{{200e3, 20, 0.03}, {500e3, 10, 0.06}}, 0.0225}
	for name, x := range map[string]struct {
		tiers []PerpTier
		want  int
	}{
		"the same":          {[]PerpTier{{200e3, 20, 0.03}, {500e3, 10, 0.06}}, 0},
		"a lower cap":       {[]PerpTier{{200e3, 15, 0.03}, {500e3, 10, 0.06}}, 1},
		"more maintenance":  {[]PerpTier{{200e3, 20, 0.04}, {500e3, 10, 0.06}}, 1},
		"a shorter step":    {[]PerpTier{{100e3, 20, 0.03}, {500e3, 10, 0.06}}, 1},
		"a longer step":     {[]PerpTier{{300e3, 20, 0.03}, {500e3, 10, 0.06}}, -1},
		"one of each":       {[]PerpTier{{300e3, 20, 0.04}, {500e3, 10, 0.06}}, 0},
		"a smaller maximum": {[]PerpTier{{200e3, 20, 0.03}, {400e3, 10, 0.06}}, 1},
	} {
		if got := (ContractTerms{x.tiers, 0.0225}).Tighter(was); got != x.want {
			t.Errorf("%s: %d, want %d", name, got, x.want)
		}
	}
}

// New terms reach every calculation, say of what day they are, and one
// contract's leave the others'.
func TestTermsInForce(t *testing.T) {
	defer SetTerms(nil)
	if m, _ := PopdexMargin("NVDA"); m.AsOf != perpTermsAsOf || !strings.Contains(InForce().Says(), "not confirmed since") || InForce().AsOf() != perpTermsAsOf {
		t.Fatalf("recorded: %+v %s", m, InForce().Says())
	}
	seen := time.Date(2027, 1, 5, 9, 0, 0, 0, time.UTC)
	before := InForce()
	SetTerms(before.With(map[string]*Entry{
		"NVDAUSDT": {ContractTerms: ContractTerms{[]PerpTier{{200e3, 10, 0.06}}, 0.01}, AsOf: seen, Since: seen, Status: Halted},
		"PLTRUSDT": {ContractTerms: ContractTerms{[]PerpTier{{200e3, 8, 0.06}}, 0.01}, AsOf: seen, Since: seen},
		"GMEUSDT":  nil,
	}, seen))
	nvda, pltr, gme, aapl := perpTermsFor("NVDA"), perpTermsFor("PLTR"), perpTermsFor("GME"), perpTermsFor("AAPL")
	if nvda.MaxLeverage != 10 || nvda.AsOf != "2027-01-05" || nvda.Since != "2027-01-05" || nvda.Status != Halted || !near(nvda.fundingBound()*8, 0.01) ||
		pltr.Contract != "PLTRUSDT" || pltr.MaxLeverage != 8 || gme.Contract != "" || gme.MaxLeverage != 5 || aapl.MaxLeverage != 20 || aapl.AsOf != perpTermsAsOf {
		t.Errorf("%+v\n%+v\n%+v\n%+v", nvda, pltr, gme, aapl)
	}
	if m, listed := PopdexMargin("NVDA"); !listed || m.AsOf != "2027-01-05" || m.MaxLeverage != 10 {
		t.Errorf("%+v", m)
	}
	if err := (account{Mode: ModePerp}).checkPerpOrder("NVDA", new(20)); err == nil || !strings.Contains(err.Error(), "from 1 to 10") {
		t.Errorf("an order above the new cap: %v", err)
	}
	if s := PerpRulesText(); !strings.Contains(s, "last read on 2027-01-05") || !strings.Contains(s, "10x on NVDA") || !strings.Contains(s, "8x on PLTR") {
		t.Errorf("%s", s)
	}
	if before.MaxLeverage("NVDAUSDT") != 20 || perpContracts["NVDA"].MaxLeverage != 20 {
		t.Error("the book before was changed")
	}
	// At PopDEX the table holds whatever the leverage says; elsewhere a leverage it does not allow means other terms.
	h := []PerpHolding{{"NVDAUSDT", 100, 200, 20}}
	if m, _ := InForce().EstimateMargin(1000, h, true); !near(m, 20_000*(0.06+PerpFeeRate)) {
		t.Errorf("at PopDEX: %v", m)
	}
	if m, _ := EstimateMargin(1000, h); !near(m, 20_000*(0.03+PerpFeeRate)) {
		t.Errorf("elsewhere: %v", m)
	}
}

func TestLadderText(t *testing.T) {
	s := perpRulesText()
	for _, want := range []string{"such as AAPL takes 20x up to $200,000, 10x on the part up to $500,000, 5x up to $1,000,000 and less above", "maintenance margin is 3%, 6% and 12% of",
		"At 20x a 5% move", "liquidation comes after about 2%.", "5x on everything else"} {
		if !strings.Contains(s, want) {
			t.Errorf("no %q in %s", want, s)
		}
	}
}

// Under tells what a change of terms does to a held position.
func TestUnder(t *testing.T) {
	e, user, _ := perpEngine(t)
	ctx := t.Context()
	_, p, err := e.Order(ctx, user, OrderRequest{Symbol: "NVDA", Side: "buy", Notional: ptr(150_000), Leverage: new(20)})
	if err != nil {
		t.Fatal(err)
	}
	now, ok := InForce().Under(p)
	if !ok || now["NVDA"].MaxLeverage != 20 || !near(*now["NVDA"].Liquidation, *p.Positions[0].Perp.LiquidationPrice) {
		t.Fatalf("%+v, the portfolio has %+v", now["NVDA"], p.Positions[0].Perp)
	}
	tight := InForce().With(map[string]*Entry{"NVDAUSDT": {ContractTerms: ContractTerms{[]PerpTier{{200e3, 10, 0.06}}, 0.01}}}, time.Time{})
	if then, ok := tight.Under(p); !ok || then["NVDA"].MaxLeverage != 10 || *then["NVDA"].Liquidation <= *now["NVDA"].Liquidation {
		t.Fatalf("tighter: %+v", then["NVDA"])
	}
	p.Perp.Paused = &LiquidationPause{Symbols: []string{"NVDA"}}
	if _, ok := tight.Under(p); ok {
		t.Error("a number without a price")
	}
}

// Readers never see half a book. Run with -race.
func TestTermsConcurrently(t *testing.T) {
	defer SetTerms(nil)
	base := RecordedBook()
	tight := base.With(map[string]*Entry{"NVDAUSDT": {ContractTerms: ContractTerms{[]PerpTier{{200e3, 10, 0.06}}, 0.01}}}, time.Now())
	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() {
			info, _ := market.Lookup("NVDA")
			for range 2000 {
				x, _ := perpTermsOf(info)
				if x.MaxLeverage != x.Tiers[0].MaxLeverage || x.MaxLeverage != 10 && x.MaxLeverage != 20 {
					t.Errorf("%+v", x)
					return
				}
			}
		})
	}
	for i := range 2000 {
		SetTerms([]*TermsBook{base, tight}[i%2])
	}
	wg.Wait()
}
