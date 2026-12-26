package today

import (
	"fmt"
	"strings"

	"github.com/vincenttanjaya/Foretrade/api/internal/plan"
	"github.com/vincenttanjaya/Foretrade/api/internal/realrules"
)

// realBroken says that a real account breaks a rule, in one sentence.
var realBroken = map[plan.Key]string{
	plan.DayLoss: "You reached today's loss limit with real money.", plan.WeekLoss: "You reached this week's loss limit with real money.",
	plan.CoolDown: "You traded real money during your cool-down.", plan.StopRequired: "A real position has no stop that works.",
	plan.RiskPerTrade: "A real position risks more than you allow.", plan.OpenRisk: "Your real positions together risk more than you allow.",
	plan.TotalLeverage: "Your real positions are larger than you allow.", plan.PositionLeverage: "A real position has more leverage than you allow.",
	plan.Positions: "You hold more real positions than you allow.", plan.Correlated: "Too much of your real money moves together.",
	plan.EarningsGap: "You took new real risk just before earnings.", plan.RewardRisk: "A real position's target pays less than you ask for.",
}

// realRules is what the real accounts break: a loss limit each on its own, the other rules of an account in one line.
// The note says when a rule could not be checked: silence would read as kept.
func realRules(r realrules.Report) (out []Item, note *Note) {
	to := &Action{"Open My rules", "/account/rules"}
	unknown := false
	for _, a := range r.Accounts {
		unknown = unknown || a.Unread != ""
		name := ""
		if len(r.Accounts) > 1 {
			name = " Account: " + a.Name + "."
		}
		add := func(key, level, text, detail string) {
			out = append(out, Item{Key: "rule:" + Real + ":" + a.ID + ":" + key, Kind: "rule", Level: level, Account: Real, Rank: 1, Text: text, Detail: detail + name, Action: to})
		}
		var rest []plan.Finding
		for _, f := range a.Findings {
			switch {
			case f.Level == plan.Unknown:
				unknown = true
			case f.Level != plan.Broken:
			case f.Key == plan.DayLoss || f.Key == plan.WeekLoss:
				add(string(f.Key), Danger, realBroken[f.Key], f.Text+" Foretrade can't hold back an order on your exchange: this one is up to you.")
			default:
				rest = append(rest, f)
			}
		}
		switch len(rest) {
		case 0:
		case 1:
			add("other", Careful, realBroken[rest[0].Key], rest[0].Text)
		default:
			first := strings.TrimSpace(rest[0].Text + " " + rest[1].Text)
			if more := len(rest) - 2; more > 0 {
				first += fmt.Sprintf(" And %d more.", more)
			}
			add("other", Careful, fmt.Sprintf("Your real account breaks %d of your rules.", len(rest)), first)
		}
	}
	if unknown {
		note = &Note{"Not every rule could be checked against your real money. My rules says which.", to}
	}
	return out, note
}
