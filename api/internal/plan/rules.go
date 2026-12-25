// Package plan holds the user's own trading rules, the position sizer and the
// pre-trade check: what a trading partner says before the order goes in. Check
// and Size are pure functions of plain data, so they work the same for the
// paper account here and for a real one read from an exchange. Service stores
// the rules, reads the paper account's state and stands guard in the paper
// engine (paper.Guard). No AI, no credits, no real orders.
package plan

import (
	"fmt"
	"math"
	"slices"
	"time"
)

// Key names a rule.
type Key string

const (
	RiskPerTrade     Key = "riskPerTrade"     // % of equity lost when the stop is hit
	DayLoss          Key = "dayLoss"          // loss since the user's day began
	WeekLoss         Key = "weekLoss"         // loss since their Monday
	OpenRisk         Key = "openRisk"         // % of equity lost when every stop is hit
	TotalLeverage    Key = "totalLeverage"    // Σ |position value| ÷ equity
	PositionLeverage Key = "positionLeverage" // the leverage set on one position
	Positions        Key = "positions"        // how many are open
	Correlated       Key = "correlated"       // % of equity in names that move together
	StopRequired     Key = "stopRequired"
	EarningsGap      Key = "earnings"   // hours before a report with no new risk
	CoolDown         Key = "coolDown"   // minutes off after Losses losing trades in a row
	RewardRisk       Key = "rewardRisk" // least reward for 1 of risk
)

// What a rule does when an order breaks it.
const (
	Off    = "off"
	Remind = "remind" // warn; the user can go on after ticking it
	Stop   = "stop"   // refuse
)

// Rule is one of the user's rules. A rule that is off is not in the list.
type Rule struct {
	Key    Key     `json:"key"`
	Mode   string  `json:"mode"` // remind | stop
	Value  float64 `json:"value"`
	Unit   string  `json:"unit"`   // dayLoss, weekLoss: pct | usd; else pct
	Losses int     `json:"losses"` // coolDown: the losing trades in a row that start it; else 0
}

// spec is what a rule's numbers may be and which way loosens it.
type spec struct {
	suggested Rule
	min, max  float64
	whole     bool
	loosens   float64 // +1: a higher value is looser, −1: a lower one
	name      string  // for a validation message
}

// Keys is every rule, in the order the check reports them.
var Keys = []Key{DayLoss, WeekLoss, CoolDown, StopRequired, RiskPerTrade, OpenRisk, TotalLeverage, PositionLeverage, Positions, Correlated, EarningsGap, RewardRisk}

// The suggested values are starting points for someone who trades with
// leverage; nothing is on until the user turns it on.
var specs = map[Key]spec{
	RiskPerTrade:     {Rule{RiskPerTrade, Remind, 1, "pct", 0}, 0.05, 100, false, 1, "risk per trade"},
	DayLoss:          {Rule{DayLoss, Stop, 3, "pct", 0}, 0.1, 100, false, 1, "daily loss limit"},
	WeekLoss:         {Rule{WeekLoss, Stop, 6, "pct", 0}, 0.1, 100, false, 1, "weekly loss limit"},
	OpenRisk:         {Rule{OpenRisk, Remind, 5, "pct", 0}, 0.1, 100, false, 1, "total open risk"},
	TotalLeverage:    {Rule{TotalLeverage, Remind, 5, "pct", 0}, 0.1, 125, false, 1, "total leverage"},
	PositionLeverage: {Rule{PositionLeverage, Remind, 10, "pct", 0}, 1, 125, true, 1, "leverage per position"},
	Positions:        {Rule{Positions, Remind, 5, "pct", 0}, 1, 100, true, 1, "number of open positions"},
	Correlated:       {Rule{Correlated, Remind, 200, "pct", 0}, 1, 12_500, false, 1, "share in names that move together"},
	StopRequired:     {Rule{StopRequired, Remind, 0, "pct", 0}, 0, 0, false, 1, "stop"},
	EarningsGap:      {Rule{EarningsGap, Remind, 24, "pct", 0}, 1, 336, true, -1, "hours before earnings"},
	CoolDown:         {Rule{CoolDown, Remind, 60, "pct", 3}, 1, 10_080, true, -1, "cool-down minutes"},
	RewardRisk:       {Rule{RewardRisk, Remind, 1.5, "pct", 0}, 0.1, 20, false, -1, "reward to risk"},
}

// Suggested is a sensible starting value for every rule.
func Suggested() []Rule {
	out := make([]Rule, len(Keys))
	for i, k := range Keys {
		out[i] = specs[k].suggested
	}
	return out
}

// BadRequest is a 400 whose Msg is shown to the user.
type BadRequest struct{ Msg string }

func (e *BadRequest) Error() string { return e.Msg }

func bad(format string, args ...any) error { return &BadRequest{fmt.Sprintf(format, args...)} }

// clean checks rules and puts them in Keys order.
func clean(rules []Rule) ([]Rule, error) {
	out := []Rule{}
	for _, k := range Keys {
		n := 0
		for _, r := range rules {
			if r.Key != k {
				continue
			}
			s := specs[k]
			loss := k == DayLoss || k == WeekLoss
			if r.Unit == "" {
				r.Unit = "pct"
			}
			hi := s.max
			if loss && r.Unit == "usd" {
				hi = 1e9
			}
			if k == StopRequired {
				r.Value = 0
			}
			if k != CoolDown {
				r.Losses = 0
			}
			switch {
			case r.Mode != Remind && r.Mode != Stop:
				return nil, bad("Pick Remind me or Stop me for the %s rule, or leave it out to turn it off.", s.name)
			case r.Unit != "pct" && !(loss && r.Unit == "usd"):
				return nil, bad("The %s takes a percentage%s.", s.name, map[bool]string{true: " or a dollar amount"}[loss])
			case !(r.Value >= s.min && r.Value <= hi) || s.whole && r.Value != math.Trunc(r.Value):
				return nil, bad("The %s must be a %s from %s to %s.", s.name, map[bool]string{true: "whole number", false: "number"}[s.whole], num(s.min), num(hi))
			case k == CoolDown && (r.Losses < 1 || r.Losses > 20):
				return nil, bad("The cool-down starts after 1 to 20 losing trades in a row.")
			}
			out = append(out, r)
			n++
		}
		if n > 1 {
			return nil, bad("The %s rule is there twice.", specs[k].name)
		}
	}
	if len(out) != len(rules) {
		return nil, bad("Unknown rule.")
	}
	return out, nil
}

func find(rules []Rule, k Key) *Rule {
	if i := slices.IndexFunc(rules, func(r Rule) bool { return r.Key == k }); i >= 0 {
		return &rules[i]
	}
	return nil
}

// waits reports whether a change from cur to next (nil = off) only counts from
// the user's next day. Tightening never waits; loosening does for a "stop me"
// rule and for the loss limits in either mode. A loss limit that changes
// between % and $ waits too: which of the two is looser depends on the day.
func waits(cur, next *Rule) bool {
	if cur == nil || cur.Mode != Stop && cur.Key != DayLoss && cur.Key != WeekLoss {
		return false
	}
	return next == nil || cur.Mode == Stop && next.Mode != Stop || cur.Unit != next.Unit ||
		specs[cur.Key].loosens*(next.Value-cur.Value) > 0 || next.Losses > cur.Losses
}

// dayStart is the start of now's day where loc is, nextDay that of the day after.
func dayStart(now time.Time, loc *time.Location) time.Time {
	y, m, d := now.In(loc).Date()
	return time.Date(y, m, d, 0, 0, 0, 0, loc)
}

func nextDay(now time.Time, loc *time.Location) time.Time {
	y, m, d := now.In(loc).Date()
	return time.Date(y, m, d+1, 0, 0, 0, 0, loc)
}

// weekStart is the start of now's Monday where loc is.
func weekStart(now time.Time, loc *time.Location) time.Time {
	y, m, d := now.In(loc).Date()
	return time.Date(y, m, d-(int(now.In(loc).Weekday())+6)%7, 0, 0, 0, 0, loc)
}

// zone loads an IANA time zone name.
func zone(name string) (*time.Location, error) {
	if name == "" || name == "Local" || len(name) > 64 {
		return nil, bad("Pick a time zone, such as Asia/Jakarta.")
	}
	loc, err := time.LoadLocation(name)
	if err != nil {
		return nil, bad("%q is not a time zone Foretrade knows. Pick one such as Asia/Jakarta.", name)
	}
	return loc, nil
}
