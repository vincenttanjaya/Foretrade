package chat

import (
	"math"

	"github.com/vincenttanjaya/Foretrade/api/internal/journal"
)

// viewSure is the journal's "how sure you were" for the model: nothing but counts until there are enough trades.
func viewSure(c journal.Calibration) map[string]any {
	out := map[string]any{"closedTradesWithAnAnswer": c.Trades, "stillOpen": c.Open,
		"means": "The chance the user gave a trade when it opened. It worked when it closed with a profit after fees and funding."}
	if c.All == nil {
		out["tooFew"], out["needed"] = true, c.Need
		return out
	}
	row := func(r journal.SureRow) map[string]any {
		return map[string]any{"saidPct": round2(r.Said), "trades": r.Trades, "worked": r.Worked, "workedPct": round2(r.Rate.Value), "range95": span(*r.Rate.Low, *r.Rate.High), "verdict": r.Verdict}
	}
	levels := []map[string]any{}
	for _, r := range c.Levels {
		levels = append(levels, row(r))
	}
	out["inOneSentence"], out["all"], out["byLevel"] = c.Headline+" "+c.Detail, row(*c.All), levels
	out["verdicts"] = "over: worked less often than said. under: more often. fits: close. early or unclear: too few to say, so give no verdict."
	out["score"] = map[string]any{"brier": round3(c.Score.Brier), "alwaysSayingTheirAverage": round3(c.Score.Average), "lowerIsBetter": true, "verdict": c.Score.Verdict, "tradesNeededForAVerdict": c.Score.Need}
	return out
}

// round3 keeps apart two scores that differ in the third place.
func round3(x float64) float64 { return math.Round(x*1000) / 1000 }
