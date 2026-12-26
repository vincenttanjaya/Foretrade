package strategy

import (
	"context"
	"math"
	"slices"
	"strings"
	"testing"
	"time"
)

func luckOf(t *testing.T, s Spec, seed uint64, markets int, follow func(k int) float64) *ScanChance {
	t.Helper()
	var l scanLuck
	for k := range markets {
		s := s
		s.Symbol = string(rune('A' + k))
		if _, err := l.add(context.Background(), s, noise(seed*1000+uint64(k)+1, 1000, follow(k)), nil); err != nil {
			t.Fatal(err)
		}
	}
	return l.chance()
}

// Over markets nobody can predict a scan hardly ever says one stands out, and
// the best one is about as good as the best at random dates.
func TestScanChanceOnNoise(t *testing.T) {
	const scans = 12                                                                    // scanStandOut's own rates were measured over many more
	for _, name := range []string{"dip with stop and target", "both ways, always in"} { // the worst for a false find, and the most trades
		s := tried()[name]
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			found, above := 0, 0
			for seed := range uint64(scans) {
				c := luckOf(t, s, seed+1, 20, func(int) float64 { return 0 })
				if c == nil {
					t.Fatal("no chance over 20 markets")
				}
				if len(c.StandOut) > 0 {
					found++
				}
				if c.TopPct > c.BestPct {
					above++
				}
				if c.BestPct > c.HighPct {
					t.Errorf("%+v", c)
				}
			}
			t.Logf("%d of %d scans of noise found one, %d were above the middle", found, scans, above)
			if found > scans/4 {
				t.Errorf("%d of %d scans of noise found a market that stands out", found, scans)
			}
			if above < scans/6 || above > scans*5/6 {
				t.Errorf("the best market was above the typical best at random in %d of %d scans", above, scans)
			}
		})
	}
}

func TestScanChanceFindsAPlantedMarket(t *testing.T) {
	c := luckOf(t, tried()["both ways, always in"], 1, 20, func(k int) float64 {
		if k == 7 {
			return .0025
		}
		return 0
	})
	if !slices.Equal(c.StandOut, []string{"H"}) || c.Markets < 15 || c.Runs != scanRuns {
		t.Errorf("%+v", c)
	}
}

func TestScanChanceRead(t *testing.T) {
	var none scanLuck
	if none.chance() != nil {
		t.Error("a chance over no markets")
	}
	flat := make([]float64, scanRuns)
	one := scanLuck{rows: []marketLuck{{"NVDA", 5, flat}, {"BTC", 4, flat}}}
	c := one.chance()
	if len(c.StandOut) != 0 || math.IsNaN(c.BestPct) || c.TopPct != 5 { // dates change nothing: no market can stand out
		t.Errorf("%+v", c)
	}
	if got := strings.Join(c.read(), " "); !strings.Contains(got, "The best of 2 markets always looks good") || !strings.Contains(got, "None stands out") {
		t.Error(got)
	}
	c.StandOut = []string{"BTC", "ETH", "SOL"}
	if got := strings.Join(c.read(), " "); !strings.Contains(got, "3 stand out beyond that: Bitcoin, Ethereum and Solana.") {
		t.Error(got)
	}
	c.StandOut = []string{"BTC"}
	if got := strings.Join(c.read(), " "); !strings.Contains(got, "One stands out beyond that: Bitcoin.") {
		t.Error(got)
	}
}

// Two who ask at once share one answer, a failure is not kept, and the oldest makes room.
func TestCheckerAnswers(t *testing.T) {
	var c checker
	ctx := context.Background()
	runs, started, release := 0, make(chan struct{}), make(chan struct{})
	first := make(chan *Check)
	go func() {
		got, _ := c.answer(ctx, [32]byte{1}, func() (*Check, error) { runs++; close(started); <-release; return &Check{Bars: 7}, nil })
		first <- got
	}()
	<-started
	short, cancel := context.WithTimeout(ctx, 10*time.Millisecond)
	defer cancel()
	if _, err := c.answer(short, [32]byte{1}, nil); err == nil {
		t.Error("someone who left still waits")
	}
	second := make(chan *Check)
	go func() {
		got, _ := c.answer(ctx, [32]byte{1}, func() (*Check, error) { return &Check{Bars: 8}, nil })
		second <- got
	}()
	close(release)
	if a, b := <-first, <-second; a.Bars != 7 || b.Bars != 7 || runs != 1 {
		t.Errorf("%+v %+v, worked out %d times", a, b, runs)
	}
	if _, err := c.answer(ctx, [32]byte{2}, func() (*Check, error) { return nil, context.Canceled }); err == nil {
		t.Error("the failure is lost")
	}
	if got, err := c.answer(ctx, [32]byte{2}, func() (*Check, error) { return &Check{Bars: 9}, nil }); err != nil || got.Bars != 9 {
		t.Errorf("after a failure: %+v %v", got, err)
	}
	for i := range checkKept + 20 {
		c.answer(ctx, [32]byte{3, byte(i), byte(i >> 8)}, func() (*Check, error) { return &Check{}, nil })
	}
	if len(c.kept) > checkKept {
		t.Errorf("%d answers kept", len(c.kept))
	}
}
