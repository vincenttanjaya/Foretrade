package journal

import (
	"fmt"
	"math"
	"math/rand/v2"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Pattern is one habit looked for in the trades the user opened by hand, with its evidence. Verdict is what the
// sample supports: early (too few trades to tell), clear (the 95% range leaves out "no difference", or the habit is
// too common to be a slip) or unclear.
type Pattern struct {
	ID       string   `json:"id"`      // size_after_loss | quick_reentry | cut_winners | moved_stops | no_stop
	Verdict  string   `json:"verdict"` // early | clear | unclear
	Tone     string   `json:"tone"`    // good | bad | neutral: only a clear one is good or bad
	Title    string   `json:"title"`
	Evidence []string `json:"evidence"`
	Trades   []string `json:"trades"` // the last few it shows in, newest first
	N        int      `json:"n"`      // trades it was read from
}

const (
	minSide      = 10   // of each kind compared
	habitShare   = 0.10 // a habit's lower 95% bound of its share
	patternShown = 5    // trades cited
	patternLast  = 1000 // a habit is read from the last trades: a bound on the work, and old ones say little about now
)

// patterns reads trades, one account's whole history in opening order; only picked ones are measured, though what
// came before each is looked up in all of it.
func patterns(trades []Trade, picked map[string]bool) []Pattern {
	var mine []*Trade
	prev := map[string]*Trade{}
	for i := range trades {
		if t := &trades[i]; picked[t.ID] && byHand(t) {
			mine = append(mine, t)
			prev[t.ID] = previous(trades, i)
		}
	}
	mine = mine[max(len(mine)-patternLast, 0):]
	out := []Pattern{sizeAfterLoss(mine, prev), quickReentry(mine, prev), cutWinners(mine), movedStops(mine), withoutStop(mine)}
	for i := range out {
		if out[i].Verdict != "clear" {
			out[i].Tone = "neutral"
		}
	}
	return out
}

func filter(ts []*Trade, keep func(*Trade) bool) []*Trade {
	var out []*Trade
	for _, t := range ts {
		if keep(t) {
			out = append(out, t)
		}
	}
	return out
}

func values(ts []*Trade, of func(*Trade) float64) []float64 {
	out := make([]float64, len(ts))
	for i, t := range ts {
		out[i] = of(t)
	}
	return out
}

func pnlOf(t *Trade) float64  { return t.Pnl }
func sizeOf(t *Trade) float64 { return t.Notional }
func heldOf(t *Trade) float64 { return float64(t.HoldSec) }

// cite are the last few of ts, newest first.
func cite(ts []*Trade) []string {
	out := []string{}
	for _, t := range slices.Backward(ts) {
		if len(out) == patternShown {
			break
		}
		out = append(out, t.ID)
	}
	return out
}

// ratio is median(a)/median(b) with its 95% bootstrap range.
func ratio(a, b []float64) (value, low, high float64) {
	r := func(x, y []float64) float64 {
		if m := median(y); m > 0 {
			return median(x) / m
		}
		return math.Inf(1)
	}
	low, high = bootstrap(resamples, func(rng *rand.Rand) float64 { return r(resample(rng, a), resample(rng, b)) })
	return r(a, b), low, high
}

// difference is mean(a) − mean(b) with its 95% bootstrap range.
func difference(a, b []float64) (value, low, high float64) {
	low, high = bootstrap(resamples, func(rng *rand.Rand) float64 { return mean(resample(rng, a)) - mean(resample(rng, b)) })
	return mean(a) - mean(b), low, high
}

func early(id, title, need string, n int) Pattern {
	return Pattern{ID: id, Verdict: "early", Title: title, Evidence: []string{need}, Trades: []string{}, N: n}
}

func sizeAfterLoss(mine []*Trade, prev map[string]*Trade) Pattern {
	const id, name = "size_after_loss", "Size after a loss"
	after := func(sign float64) []*Trade {
		return filter(mine, func(t *Trade) bool { p := prev[t.ID]; return p != nil && p.Pnl*sign > 0 })
	}
	losses, wins := after(-1), after(1)
	n := len(losses) + len(wins)
	seen := fmt.Sprintf("So far %s opened after a loss and %d after a win.", plural(len(losses), "trade"), len(wins))
	if n < MinTrades || len(losses) < minSide || len(wins) < minSide {
		return early(id, name, fmt.Sprintf("Needs %d trades of each kind. %s", minSide, seen), n)
	}
	a, b := values(losses, sizeOf), values(wins, sizeOf)
	r, low, high := ratio(a, b)
	p := Pattern{ID: id, Verdict: "unclear", Title: "No clear change in size after a loss", N: n, Trades: cite(losses), Evidence: []string{
		fmt.Sprintf("After a loss your middle-sized position was %s (%s). After a win it was %s (%s).", usd(median(a)), plural(len(a), "trade"), usd(median(b)), plural(len(b), "trade")),
		fmt.Sprintf("That is %s times the size. The sample leaves room for anything from %s to %s times.", num(r), num(low), num(high)),
	}}
	switch {
	case low > 1:
		p.Verdict, p.Tone, p.Title = "clear", "bad", "You trade bigger after a loss"
	case high < 1:
		p.Verdict, p.Tone, p.Title = "clear", "good", "You trade smaller after a loss"
	}
	return p
}

func quickReentry(mine []*Trade, prev map[string]*Trade) Pattern {
	const id = "quick_reentry"
	window := fmt.Sprintf("%d minutes", int(reentryWindow/time.Minute))
	quick := func(t *Trade) bool {
		p := prev[t.ID]
		return p != nil && p.Pnl < 0 && t.OpenedAt.Sub(*p.ClosedAt) <= reentryWindow
	}
	in, out := filter(mine, quick), filter(mine, func(t *Trade) bool { return !quick(t) })
	count := fmt.Sprintf("%d of your %s opened within %s of a losing close.", len(in), plural(len(mine), "trade"), window)
	if len(mine) < MinTrades || len(in) > 0 && len(in) < minSide || len(out) < minSide {
		p := early(id, "Trades straight after a loss", count, len(mine))
		p.Evidence = append(p.Evidence, fmt.Sprintf("Comparing how they went needs %d of them and %d others.", minSide, minSide))
		p.Trades = cite(in)
		return p
	}
	if len(in) == 0 {
		return Pattern{ID: id, Verdict: "clear", Tone: "good", Title: "You don't rush back in after a loss", Evidence: []string{count}, Trades: []string{}, N: len(mine)}
	}
	d, low, high := difference(values(in, pnlOf), values(out, pnlOf))
	p := Pattern{ID: id, Verdict: "unclear", Title: "Trades straight after a loss do no worse, as far as this shows", N: len(mine), Trades: cite(in), Evidence: []string{
		count,
		fmt.Sprintf("They averaged %s a trade, the others %s.", usd(mean(values(in, pnlOf))), usd(mean(values(out, pnlOf)))),
		fmt.Sprintf("The difference is %s a trade. The sample leaves room for anything from %s to %s.", usd(d), usd(low), usd(high)),
	}}
	switch {
	case high < 0:
		p.Verdict, p.Tone, p.Title = "clear", "bad", "Trades straight after a loss cost you"
	case low > 0:
		p.Verdict, p.Tone, p.Title = "clear", "good", "Trades straight after a loss went better than the rest"
	}
	return p
}

func cutWinners(mine []*Trade) Pattern {
	const id, name = "cut_winners", "Winners and losers: how long you hold"
	wins, losses := filter(mine, func(t *Trade) bool { return t.Pnl > 0 }), filter(mine, func(t *Trade) bool { return t.Pnl < 0 })
	n := len(wins) + len(losses)
	if n < MinTrades || len(wins) < minSide || len(losses) < minSide {
		return early(id, name, fmt.Sprintf("Needs %d winners and %d losers. So far there are %d and %d.", minSide, minSide, len(wins), len(losses)), n)
	}
	a, b := values(losses, heldOf), values(wins, heldOf)
	r, low, high := ratio(a, b)
	p := Pattern{ID: id, Verdict: "unclear", Title: "Winners and losers are held about as long, as far as this shows", N: n, Trades: cite(losses), Evidence: []string{
		fmt.Sprintf("Half of your losers were held longer than %s (%s), half of your winners longer than %s (%s).", held(median(a)), plural(len(a), "trade"), held(median(b)), plural(len(b), "trade")),
		fmt.Sprintf("Losers are held %s times as long. The sample leaves room for anything from %s to %s times.", num(r), num(low), num(high)),
	}}
	switch {
	case low > 1:
		p.Verdict, p.Tone, p.Title = "clear", "bad", "You hold losers longer than winners"
	case high < 1:
		p.Verdict, p.Tone, p.Title = "clear", "good", "You give winners more time than losers"
	}
	// What the candles add: money left on the table, and gains turned into losses.
	if kept := filter(wins, func(t *Trade) bool { return t.Excursion.KeptPct != nil }); len(kept) > 0 {
		p.Evidence = append(p.Evidence, fmt.Sprintf("Winners were closed with %s%% of their best move kept, in the middle of %s with candles.",
			num(median(values(kept, func(t *Trade) float64 { return *t.Excursion.KeptPct }))), plural(len(kept), "trade")))
	}
	if measured := filter(losses, func(t *Trade) bool { return t.Excursion.Status == "measured" }); len(measured) > 0 {
		p.Evidence = append(p.Evidence, fmt.Sprintf("%d of %s with candles had been up by at least what they lost in the end.",
			len(filter(measured, gaveBack)), plural(len(measured), "loser")))
	}
	return p
}

// habit is a pattern that is a share of trades: clear once even the low end of the range is no slip.
func habit(id, name, bad, good, count string, with, without []*Trade) Pattern {
	n := len(with) + len(without)
	p := Pattern{ID: id, Verdict: "unclear", Title: name, Evidence: []string{count}, Trades: cite(with), N: n}
	if n < MinTrades {
		p.Verdict = "early"
		p.Evidence = append(p.Evidence, fmt.Sprintf("Needs %d such trades.", MinTrades))
		return p
	}
	low, high := wilson(len(with), n)
	p.Evidence = append(p.Evidence, fmt.Sprintf("As a share that is %s%%. The sample leaves room for %s%% to %s%%.", num(float64(len(with))/float64(n)*100), num(low*100), num(high*100)))
	switch {
	case low >= habitShare:
		p.Verdict, p.Tone, p.Title = "clear", "bad", bad
	case len(with) == 0:
		p.Verdict, p.Tone, p.Title = "clear", "good", good
	}
	if len(with) >= minSide && len(without) >= minSide {
		_, low, high := difference(values(with, pnlOf), values(without, pnlOf))
		p.Evidence = append(p.Evidence, fmt.Sprintf("They averaged %s a trade, the others %s: a difference of %s to %s.",
			usd(mean(values(with, pnlOf))), usd(mean(values(without, pnlOf))), usd(low), usd(high)))
	}
	return p
}

func movedStops(mine []*Trade) Pattern {
	stopped := filter(mine, func(t *Trade) bool { return t.StopsKnown && t.Stop != nil && t.StopFrom != "plan" })
	moved := func(t *Trade) bool { return t.StopMoves.Further > 0 || t.StopMoves.Removed > 0 }
	with := filter(stopped, moved)
	return habit("moved_stops", "Stops moved away from the price", "You move or remove your stops", "You leave your stops alone",
		fmt.Sprintf("%d of %s with a stop had it moved further away or removed while open.", len(with), plural(len(stopped), "trade")),
		with, filter(stopped, func(t *Trade) bool { return !moved(t) }))
}

func withoutStop(mine []*Trade) Pattern {
	known := filter(mine, func(t *Trade) bool { return t.StopsKnown })
	with := filter(known, noStop)
	return habit("no_stop", "Trades without a stop", "You often trade without a stop", "Every trade had a stop",
		fmt.Sprintf("%d of %s never had a stop.", len(with), plural(len(known), "trade")),
		with, filter(known, func(t *Trade) bool { return !noStop(t) }))
}

func plural(n int, what string) string {
	if n == 1 {
		return "1 " + what
	}
	return strconv.Itoa(n) + " " + what + "s"
}

// usd is "-$1,204.10"; whole dollars from 1,000 up.
func usd(x float64) string {
	places, sign := 2, ""
	if math.Abs(x) >= 1000 {
		places = 0
	}
	s := strconv.FormatFloat(math.Abs(x), 'f', places, 64)
	if x < 0 && strings.Trim(s, "0.") != "" {
		sign = "-"
	}
	whole, cents, _ := strings.Cut(s, ".")
	for i := len(whole) - 3; i > 0; i -= 3 {
		whole = whole[:i] + "," + whole[i:]
	}
	if cents != "" {
		whole += "." + cents
	}
	return sign + "$" + whole
}

// num is a ratio or percentage to a readable precision: 1.6, 24, 0.4.
func num(x float64) string {
	if math.IsInf(x, 0) || math.IsNaN(x) {
		return "any"
	}
	if math.Abs(x) >= 10 {
		return strconv.FormatFloat(x, 'f', 0, 64)
	}
	return strconv.FormatFloat(x, 'f', 1, 64)
}

// held is a holding time in words of one or two parts: "35m", "2h 10m", "3d 4h".
func held(sec float64) string {
	d := time.Duration(sec) * time.Second
	days, hours, minutes := int(d.Hours())/24, int(d.Hours())%24, int(d.Minutes())%60
	switch {
	case d < time.Minute:
		return "under a minute"
	case days > 0:
		return fmt.Sprintf("%dd %dh", days, hours)
	case hours > 0:
		return fmt.Sprintf("%dh %dm", hours, minutes)
	}
	return fmt.Sprintf("%dm", minutes)
}
