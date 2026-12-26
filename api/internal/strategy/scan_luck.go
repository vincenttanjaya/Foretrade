package strategy

import (
	"context"
	"fmt"
	"math"
	"slices"
	"strings"
	"sync"

	"github.com/vincenttanjaya/Foretrade/api/internal/market"
)

// The best of many markets looks good even when the rules know nothing. A scan
// therefore takes the same trades at random dates on every market it read, and
// asks how good the best of that many markets looks by chance.

// ScanChance is what luck alone gives over the markets of a scan (contract ScanChance).
type ScanChance struct {
	Runs    int     `json:"runs"`
	Markets int     `json:"markets"` // with enough trades to say something
	BestPct float64 `json:"bestPct"` // the best market of a scan at random dates: the middle one of the runs,
	HighPct float64 `json:"highPct"` // and what only one run in twenty was above
	TopPct  float64 `json:"topPct"`  // the best of these markets under the rules
	// StandOut did better against their own random dates than the best market of nearly every random scan.
	StandOut []string `json:"standOut"`
}

// Over 240 made-up scans of 20 markets without any pattern, scanStandOut let one
// stand out in 5% (up to 13% for a rule that buys dips). It found a market with
// a real pattern 53 times in 60 under rules that trade both ways, and hardly
// ever under rules with a dozen trades: nothing standing out proves nothing.
const (
	scanRuns     = 400
	scanStandOut = .95
)

// scanLuck collects one scan's random runs, market by market.
type scanLuck struct {
	mu   sync.Mutex
	rows []marketLuck
}

type marketLuck struct {
	symbol string
	got    float64
	runs   []float64
}

// add takes the row's trades at random dates and returns the share it did
// better than; nil when its trades are too few to tell.
func (l *scanLuck) add(ctx context.Context, s Spec, closed []market.Candle, o Others) (*float64, error) {
	b, err := ready(s, closed, o, nil)
	if err != nil || len(b.run.trades) < minLuckTrades {
		return nil, err
	}
	runs, err := b.randomRuns(ctx, scanRuns)
	if err != nil {
		return nil, err
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	l.rows = append(l.rows, marketLuck{s.Symbol, b.returned(), runs})
	return num(math.Floor(betterThan(b.returned(), runs)*10) / 10), nil
}

// chance is nil with fewer than two markets to pick from.
func (l *scanLuck) chance() *ScanChance {
	l.mu.Lock()
	defer l.mu.Unlock()
	if len(l.rows) < 2 {
		return nil
	}
	slices.SortFunc(l.rows, func(a, b marketLuck) int { return strings.Compare(a.symbol, b.symbol) }) // read in any order, told in one
	c := &ScanChance{Runs: scanRuns, Markets: len(l.rows), TopPct: math.Inf(-1), StandOut: []string{}}
	best, most := make([]float64, scanRuns), make([]float64, scanRuns)
	for i := range best {
		best[i], most[i] = math.Inf(-1), math.Inf(-1)
	}
	// Markets differ in how wild they are, so each is measured in its own spread before they are compared.
	log := func(pct float64) float64 { return math.Log(max(1+pct/100, 1e-3)) }
	scores := make([]float64, len(l.rows))
	for k, m := range l.rows {
		mean, sq := 0.0, 0.0
		for _, x := range m.runs {
			mean += log(x) / scanRuns
		}
		for _, x := range m.runs {
			sq += (log(x) - mean) * (log(x) - mean) / scanRuns
		}
		sd := math.Sqrt(sq)
		if sd < 1e-9 { // always in the market on one side: the dates change nothing
			sd = math.Inf(1)
		}
		for i, x := range m.runs {
			best[i], most[i] = max(best[i], x), max(most[i], (log(x)-mean)/sd)
		}
		scores[k], c.TopPct = (log(m.got)-mean)/sd, max(c.TopPct, m.got)
	}
	slices.Sort(best)
	slices.Sort(most)
	c.BestPct, c.HighPct, c.TopPct = round2(quantile(best, .5)), round2(quantile(best, .95)), round2(c.TopPct)
	for k, m := range l.rows {
		if scores[k] > quantile(most, scanStandOut) && m.got > 0 {
			c.StandOut = append(c.StandOut, m.symbol)
		}
	}
	return c
}

// read says it in words.
func (c *ScanChance) read() []string {
	out := []string{fmt.Sprintf("The best of %d markets always looks good. With the same trades at random dates the best one typically shows %s; here it shows %s.", c.Markets, pctText(c.BestPct), pctText(c.TopPct))}
	var names []string
	for _, symbol := range c.StandOut {
		info, _ := market.Lookup(symbol)
		names = append(names, info.Name)
	}
	switch n := len(names); {
	case n == 0:
		out = append(out, "None stands out beyond what luck gives over that many markets, so don't pick one for its past here. A real edge with few trades can go unseen too.")
	case n == 1:
		out = append(out, "One stands out beyond that: "+names[0]+".")
	case n <= 5:
		out = append(out, fmt.Sprintf("%d stand out beyond that: %s.", n, list(names)))
	default:
		out = append(out, fmt.Sprintf("%d stand out beyond that: %s and %d more.", n, strings.Join(names[:5], ", "), n-5))
	}
	return out
}
