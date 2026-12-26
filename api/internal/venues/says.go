package venues

import (
	"fmt"
	"math"
	"strconv"
	"strings"

	"github.com/vincenttanjaya/Foretrade/api/internal/paper"
)

// mostSays is how many sentences one change gets.
const mostSays = 5

// Says is the change in plain words, the most important first.
func (c Change) Says() []string {
	switch c.Kind {
	case KindListed:
		if n := c.After.MaxLeverage(); n > 0 {
			return []string{fmt.Sprintf("New on %s, up to %d×", c.Venue, n)}
		}
		return []string{"New on " + c.Venue}
	case KindDelisted:
		return []string{c.Venue + " no longer lists it"}
	case KindHalted:
		return []string{c.Venue + " takes no orders in it for now"}
	case KindResumed:
		return []string{"It trades again on " + c.Venue}
	}
	if c.Before == nil || c.After == nil || len(c.Before.Tiers) == 0 || len(c.After.Tiers) == 0 {
		return []string{"New margin terms"}
	}
	var out []string
	a, b := c.Before.Tiers, c.After.Tiers
	if a[0].MaxLeverage != b[0].MaxLeverage {
		out = append(out, fmt.Sprintf("Maximum leverage %d× → %d×", a[0].MaxLeverage, b[0].MaxLeverage))
	}
	if !same(a[0].MaintenanceRate, b[0].MaintenanceRate) {
		out = append(out, fmt.Sprintf("Maintenance margin %s → %s on the first %s", percent(a[0].MaintenanceRate), percent(b[0].MaintenanceRate), short(b[0].UpTo)))
	}
	old := map[int]paper.PerpTier{}
	for _, t := range a {
		old[t.MaxLeverage] = t
	}
	for i, t := range b {
		was, had := old[t.MaxLeverage]
		delete(old, t.MaxLeverage)
		switch {
		case !had && i > 0:
			out = append(out, fmt.Sprintf("New step: %d× up to %s, %s maintenance", t.MaxLeverage, short(t.UpTo), percent(t.MaintenanceRate)))
		case !had:
		case !same(was.UpTo, t.UpTo):
			out = append(out, fmt.Sprintf("%d× now up to %s, was %s", t.MaxLeverage, short(t.UpTo), short(was.UpTo)))
		case !same(was.MaintenanceRate, t.MaintenanceRate) && i > 0:
			out = append(out, fmt.Sprintf("Maintenance margin at %d× %s → %s", t.MaxLeverage, percent(was.MaintenanceRate), percent(t.MaintenanceRate)))
		}
	}
	for _, t := range a[1:] {
		if _, gone := old[t.MaxLeverage]; gone && t.MaxLeverage < b[0].MaxLeverage {
			out = append(out, fmt.Sprintf("The %d× step is gone", t.MaxLeverage))
		}
	}
	if !same(c.Before.FundingCap, c.After.FundingCap) {
		out = append(out, fmt.Sprintf("Highest funding %s → %s per 8 hours", percent(c.Before.FundingCap), percent(c.After.FundingCap)))
	}
	if len(out) == 0 {
		return []string{"New margin terms"}
	}
	if len(out) > mostSays {
		out = append(out[:mostSays-1], fmt.Sprintf("And %d more changes to its steps", len(out)-mostSays+1))
	}
	return out
}

// Direction is what the change means for someone holding it: "tighter" when
// it asks for more margin, "looser" for less, "" when both or neither.
func (c Change) Direction() string {
	if c.Kind != KindTerms || c.Before == nil || c.After == nil {
		return ""
	}
	return map[int]string{1: "tighter", -1: "looser"}[c.After.Tighter(*c.Before)]
}

func same(a, b float64) bool { return math.Abs(a-b) <= 1e-9*math.Max(1, math.Abs(a)) }

func percent(x float64) string { return strconv.FormatFloat(x*100, 'g', 4, 64) + "%" }

// short is a position's size: "$200K", "$2.5M".
func short(x float64) string {
	for _, u := range []struct {
		by   float64
		name string
	}{{1e9, "B"}, {1e6, "M"}, {1e3, "K"}} {
		if x >= u.by {
			return "$" + strconv.FormatFloat(x/u.by, 'g', 4, 64) + u.name
		}
	}
	return paper.Money(x)
}

// name is what a change is about: Foretrade's symbol, else the contract's name.
func (c Change) name() string {
	if c.Symbol != "" {
		return strings.TrimSuffix(c.Symbol, "@BINANCE")
	}
	return strings.TrimSuffix(c.Contract, "USDT")
}
