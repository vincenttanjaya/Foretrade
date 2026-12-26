package stress

import (
	"cmp"
	"math"
	"slices"
)

// Bets is how much of the account is really the same bet.
type Bets struct {
	// Effective is how many equal, unrelated positions would spread the risk as
	// these do: (Σλ)² / Σλ² over the eigenvalues of the positions' covariance in dollars.
	Effective float64   `json:"effective"`
	Positions int       `json:"positions"`
	Days      int       `json:"days"`     // weekdays measured
	UsualDay  float64   `json:"usualDay"` // one standard deviation of the account's daily result, USD
	Clusters  []Cluster `json:"clusters"`
	Hedges    []Hedge   `json:"hedges"` // pairs that pull against each other
}

// Cluster is two or more positions that win and lose on the same days.
type Cluster struct {
	Symbols     []string `json:"symbols"`
	RiskPct     float64  `json:"riskPct"`
	ExposurePct float64  `json:"exposurePct"` // of the measured exposure
	Rho         float64  `json:"rho"`         // average correlation inside it, in the direction held
}

// Hedge is one pair whose results mostly cancel out.
type Hedge struct {
	A   string  `json:"a"`
	B   string  `json:"b"`
	Rho float64 `json:"rho"`
}

const (
	// together is the average correlation from which positions are called one
	// group: over a third of their swings are then shared.
	together = 0.6
	// fewDays is the least that says anything about a correlation.
	fewDays = 60
)

// covariance of rows of equal length.
func covariance(rows [][]float64) [][]float64 {
	n := len(rows)
	mean := make([]float64, n)
	for i, r := range rows {
		for _, x := range r {
			mean[i] += x / float64(len(r))
		}
	}
	out := make([][]float64, n)
	for i := range rows {
		out[i] = make([]float64, n)
		for j := range i + 1 {
			sum := 0.0
			for t := range rows[i] {
				sum += (rows[i][t] - mean[i]) * (rows[j][t] - mean[j])
			}
			out[i][j] = sum / float64(len(rows[i])-1)
			out[j][i] = out[i][j]
		}
	}
	return out
}

// effective is the participation ratio of c: its trace squared over the sum of
// its squared entries, which is (Σλ)²/Σλ² without working out one eigenvalue.
func effective(c [][]float64) float64 {
	trace, squares := 0.0, 0.0
	for i := range c {
		trace += c[i][i]
		for _, x := range c[i] {
			squares += x * x
		}
	}
	if squares == 0 {
		return 0
	}
	return trace * trace / squares
}

// shares are each row's part of the total variance, in percent. They add up to
// 100; one below zero takes risk away from the rest.
func shares(c [][]float64) (out []float64, variance float64) {
	out = make([]float64, len(c))
	for i := range c {
		for _, x := range c[i] {
			out[i] += x
		}
		variance += out[i]
	}
	for i := range out {
		if variance > 0 {
			out[i] = out[i] / variance * 100
		}
	}
	return out, variance
}

// groups joins the rows whose average correlation is at least together, the closest first.
func groups(rho [][]float64) [][]int {
	out := make([][]int, len(rho))
	for i := range rho {
		out[i] = []int{i}
	}
	between := func(a, b []int) float64 {
		sum := 0.0
		for _, i := range a {
			for _, j := range b {
				sum += rho[i][j]
			}
		}
		return sum / float64(len(a)*len(b))
	}
	for {
		best, x, y := together, -1, -1
		for i := range out {
			for j := i + 1; j < len(out); j++ {
				if r := between(out[i], out[j]); r >= best {
					best, x, y = r, i, j
				}
			}
		}
		if x < 0 {
			return out
		}
		out[x] = append(out[x], out[y]...)
		out = slices.Delete(out, y, y+1)
	}
}

// bets measures the legs whose moves are rows; nil when there is too little to go on.
// share is each leg's part of the risk.
func bets(legs []leg, moves [][]float64) (b *Bets, share []float64) {
	if len(legs) == 0 || len(moves[0]) < fewDays {
		return nil, nil
	}
	dollars := make([][]float64, len(legs)) // what each position made or lost a day
	gross := 0.0
	for i, l := range legs {
		gross += math.Abs(l.value)
		dollars[i] = make([]float64, len(moves[i]))
		for t, r := range moves[i] {
			dollars[i][t] = l.value * r
		}
	}
	c := covariance(dollars)
	share, variance := shares(c)
	if !(variance > 0) {
		return nil, nil
	}
	rho := make([][]float64, len(c))
	for i := range c {
		rho[i] = make([]float64, len(c))
		for j := range c {
			if v := math.Sqrt(c[i][i] * c[j][j]); v > 0 {
				rho[i][j] = c[i][j] / v
			}
		}
	}
	b = &Bets{Effective: effective(c), Positions: len(legs), Days: len(moves[0]), UsualDay: math.Sqrt(variance), Clusters: []Cluster{}, Hedges: []Hedge{}}
	for _, g := range groups(rho) {
		if len(g) < 2 {
			continue
		}
		slices.SortFunc(g, func(x, y int) int { return cmp.Compare(share[y], share[x]) })
		k, pairs := Cluster{}, 0.0
		for n, i := range g {
			k.Symbols = append(k.Symbols, legs[i].Symbol)
			k.RiskPct += share[i]
			k.ExposurePct += math.Abs(legs[i].value) / gross * 100
			for _, j := range g[:n] {
				k.Rho += rho[i][j]
				pairs++
			}
		}
		k.Rho /= pairs
		b.Clusters = append(b.Clusters, k)
	}
	slices.SortFunc(b.Clusters, func(x, y Cluster) int { return cmp.Compare(y.RiskPct, x.RiskPct) })
	for i := range rho {
		for j := range i {
			if rho[i][j] <= -together {
				b.Hedges = append(b.Hedges, Hedge{legs[j].Symbol, legs[i].Symbol, rho[i][j]})
			}
		}
	}
	slices.SortFunc(b.Hedges, func(x, y Hedge) int { return cmp.Compare(x.Rho, y.Rho) })
	b.Hedges = b.Hedges[:min(len(b.Hedges), 5)]
	return b, share
}

// Market is the account against the S&P 500.
type Market struct {
	Usd  float64 `json:"usd"`  // it moves with the index like this much of it, < 0 = short
	Corr float64 `json:"corr"` // how closely
	Days int     `json:"days"`
}

// against is the account's beta to an index, in dollars. moves and index are the same days.
func against(legs []leg, moves [][]float64, index []float64) *Market {
	if len(legs) == 0 || len(index) < fewDays {
		return nil
	}
	pnl := make([]float64, len(index))
	for i, l := range legs {
		for t, r := range moves[i] {
			pnl[t] += l.value * r
		}
	}
	c := covariance([][]float64{pnl, index})
	if !(c[1][1] > 0) || !(c[0][0] > 0) {
		return nil
	}
	return &Market{Usd: c[0][1] / c[1][1], Corr: c[0][1] / math.Sqrt(c[0][0]*c[1][1]), Days: len(index)}
}

// Cut is what closing half of one position would have done to the worst day.
type Cut struct {
	Symbol    string  `json:"symbol"`
	Close     float64 `json:"close"`     // the exposure given up, USD
	Saves     float64 `json:"saves"`     // the worst day's loss gets this much smaller, < 0 larger
	PerDollar float64 `json:"perDollar"` // Saves ÷ Close
	Worst     float64 `json:"worst"`     // the worst day then, ≤ 0
	WorstOn   string  `json:"worstOn"`
}

// cuts halves each measured leg in turn. Halving, not closing: the worst day
// moves to another date as a position shrinks, so the first dollars closed
// always do the most, and a whole close would hide that behind its size.
func (h *holding) cuts() []Cut {
	total := make([]float64, h.days)
	each := map[int][]float64{}
	for i, l := range h.legs {
		if l.line != nil {
			each[i] = make([]float64, h.days)
		}
	}
	counted := make([]bool, h.days)
	for t := 1; t < h.days; t++ {
		ratio, missing := h.ratios(t-1, t, false)
		if counted[t] = h.counts(missing); !counted[t] {
			continue
		}
		for i, row := range each {
			row[t] = h.legs[i].value * (ratio[i] - 1)
			total[t] += row[t]
		}
	}
	worst := func(without []float64) (float64, int) {
		low, on := 0.0, 0
		for t := range total {
			x := total[t]
			if without != nil {
				x -= without[t] / 2
			}
			if counted[t] && x < low {
				low, on = x, t
			}
		}
		return low, on
	}
	now, _ := worst(nil)
	out := []Cut{}
	for i, l := range h.legs {
		if each[i] == nil {
			continue
		}
		then, on := worst(each[i])
		c := Cut{Symbol: l.Symbol, Close: math.Abs(l.value) / 2, Saves: then - now, Worst: then}
		if on > 0 {
			c.WorstOn = h.date(on)
		}
		c.PerDollar = c.Saves / c.Close
		out = append(out, c)
	}
	slices.SortStableFunc(out, func(a, b Cut) int { return cmp.Compare(b.PerDollar, a.PerDollar) })
	return out
}
