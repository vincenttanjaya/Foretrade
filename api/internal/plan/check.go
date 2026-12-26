package plan

import (
	"cmp"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/vincenttanjaya/Foretrade/api/internal/paper"
)

// movesWith is the correlation of daily returns, in the direction of the two
// positions, from which they count as moving together.
const movesWith = 0.7

// AccountState is an account as plain data, whichever venue it is on.
type AccountState struct {
	Account   string // "paper" here
	At        time.Time
	Zone      *time.Location // the user's; nil is UTC
	Equity    float64
	FeeRate   float64 // taker, a share of the notional, where a position names none of its own
	Slippage  float64 // expected on a market fill, a share of the price
	Positions []Position
	Day, Week *Pnl // nil: couldn't be worked out
	// The loss limits already reached since the day or week began; nil: not seen past one.
	DayReached, WeekReached *Reached

	// Losing round trips in a row, newest last; the last one closed at LastLoss.
	Losses   int
	LastLoss time.Time
}

// Pnl is the change of an account's equity, open positions included, since a day or week began.
type Pnl struct {
	From   float64 `json:"from"` // the equity then
	Change float64 `json:"change"`
}

// Reached is a loss limit that was reached. It counts until the day or week ends, whatever the account does next: the
// limit is there for the moment after a bad loss, when winning it back is all one thinks of.
type Reached struct {
	At    time.Time
	Loss  float64 // the largest seen, > 0
	Limit float64 // in USD, as it was then
	// Estimated: a real account's loss that stands on a candle's price, or leaves a cost out.
	Estimated bool
}

// past is whether r's loss reaches limit, a limit in force now; nil when that can't be worked out.
func (r *Reached) past(limit *float64) bool {
	return r != nil && (limit == nil || r.Loss >= *limit*(1-1e-9))
}

// Position is one open position. Qty is signed.
type Position struct {
	Symbol           string
	Qty, Entry, Mark float64
	Stop             *float64
	Leverage         int      // 0 where the account has none
	Liquidation      *float64 // estimated; nil when no price of it alone gets there
	FeeRate          float64  // its own venue's taker fee; 0 is the account's
}

// Intent is an order the user is about to send, with what is known of its symbol.
type Intent struct {
	Symbol, Side string
	Qty          float64 // > 0
	Price        float64 // what it would fill around: the mark, or a limit order's price
	Stop, Target *float64
	Leverage     int      // the position's after the order; 0 where the account has none
	Liquidation  *float64 // the whole position's after the order, estimated; nil: none
	Isolated     bool     // the liquidation takes this position only, not the whole account
	FeeRate      float64  // as Position.FeeRate

	MovesWith  map[string]float64 // correlation of daily returns with each open position; a missing one is unknown
	NoEarnings bool               // a coin, an index: it never reports
	Earnings   *Earnings          // nil: unknown

	StopMove bool // no order: an open position's stop moves to Stop, or off
}

// Earnings is a symbol's next report. A zero At: none is scheduled.
type Earnings struct {
	At      time.Time
	DayOnly bool // the hour isn't known: At is the start of that day in UTC
}

// Levels of a line and of the verdict.
const (
	OK      = "ok"
	Careful = "careful"
	Blocked = "blocked"
	Unknown = "unknown" // a line only: the rule couldn't be checked
)

// Line is one thing the check says.
type Line struct {
	Key   Key    `json:"key"`   // the rule, or "liquidation" or "room" for what no rule asked
	Level string `json:"level"` // ok | careful | blocked | unknown
	Tick  bool   `json:"tick"`  // a broken "remind me" rule: the user goes on only after ticking it
	Text  string `json:"text"`
}

// Verdict is the answer: blocked if any line is, else careful if any is.
type Verdict struct {
	Level string `json:"level"`
	Lines []Line `json:"lines"`
}

// Broken are the lines of the rules the order breaks at level.
func (v Verdict) Broken(level string) []Line {
	return slices.DeleteFunc(slices.Clone(v.Lines), func(l Line) bool { return l.Level != level || level == Careful && !l.Tick })
}

// Check tells what in breaks. An order that only reduces or closes a position
// breaks nothing, whatever the rules. Pure.
func Check(rules []Rule, st AccountState, in Intent) Verdict {
	c := &check{st: st, in: in, dir: 1}
	if in.Side == "sell" {
		c.dir = -1
	}
	i := slices.IndexFunc(st.Positions, func(p Position) bool { return p.Symbol == in.Symbol })
	c.after = Position{Symbol: in.Symbol, Mark: in.Price, Stop: in.Stop, Leverage: in.Leverage, Liquidation: in.Liquidation, FeeRate: in.FeeRate}
	held := Position{}
	if i >= 0 {
		held = st.Positions[i]
	}
	c.fresh = held.Qty == 0
	if in.StopMove {
		c.after = held
		c.after.Stop = in.Stop
	} else {
		c.fill = in.Price * (1 + c.dir*st.Slippage)
		f := paper.BookAt(held.Qty, held.Entry, c.dir*in.Qty, c.fill, 0)
		c.after.Qty, c.after.Entry = f.Qty, f.AvgPrice
		if !paper.AddsRisk(held.Qty, f.Qty, in.Price) {
			return Verdict{Level: OK, Lines: []Line{{Key: "reduces", Level: OK, Text: "This only takes risk off, so no rule stands in its way."}}}
		}
		if held.Qty*f.Qty > 0 && in.Stop == nil {
			c.after.Stop = held.Stop
		}
		c.paid = in.Qty * c.fill * cmp.Or(in.FeeRate, st.FeeRate)
	}
	c.others = slices.DeleteFunc(slices.Clone(st.Positions), func(p Position) bool { return p.Symbol == in.Symbol })
	if !(st.Equity > 0) {
		return Verdict{Level: Blocked, Lines: []Line{{Key: "equity", Level: Blocked, Text: "This account has no equity left to risk."}}}
	}

	for _, k := range Keys {
		r := find(rules, k)
		if r == nil || in.StopMove && k != StopRequired && k != RiskPerTrade && k != OpenRisk {
			continue
		}
		c.rule = *r
		checks[k](c)
	}
	if !in.StopMove {
		c.liquidation()
	}
	v := Verdict{Level: OK, Lines: c.lines}
	for _, l := range c.lines {
		if l.Level == Blocked || l.Level == Careful && v.Level == OK {
			v.Level = l.Level
		}
	}
	if v.Lines == nil {
		v.Lines = []Line{}
	}
	return v
}

// check is one run of Check.
type check struct {
	st     AccountState
	in     Intent
	rule   Rule
	dir    float64  // +1 buy, −1 sell
	fill   float64  // the price with slippage
	paid   float64  // the order's own fee
	after  Position // in.Symbol's position after the order
	fresh  bool     // nothing in the symbol was open
	others []Position
	lines  []Line
}

var checks = map[Key]func(*check){
	DayLoss: (*check).dayLoss, WeekLoss: (*check).weekLoss, CoolDown: (*check).coolDown, StopRequired: (*check).stopRequired,
	RiskPerTrade: (*check).riskPerTrade, OpenRisk: (*check).openRisk, TotalLeverage: (*check).totalLeverage,
	PositionLeverage: (*check).positionLeverage, Positions: (*check).positions, Correlated: (*check).correlated,
	EarningsGap: (*check).earnings, RewardRisk: (*check).rewardRisk,
}

func (c *check) say(level, format string, args ...any) {
	c.lines = append(c.lines, Line{Key: c.rule.Key, Level: level, Text: fmt.Sprintf(format, args...)})
}

// broke says why the current rule is broken, at the level its mode asks for.
func (c *check) broke(format string, args ...any) {
	level := Careful
	if c.rule.Mode == Stop {
		level = Blocked
	}
	c.say(level, format, args...)
	c.lines[len(c.lines)-1].Tick = level == Careful
}

// lossLimit is a loss limit in dollars and as the user reads it.
func lossLimit(r Rule, from float64) (usd float64, text string) {
	if r.Unit == "usd" {
		return r.Value, money(r.Value)
	}
	usd = max(from, 0) * r.Value / 100
	return usd, pct(r.Value) + " (" + money(usd) + ")"
}

// limitNow is r in dollars; nil when that takes the equity of a day or week that couldn't be worked out.
func limitNow(r Rule, p *Pnl) *float64 {
	if p == nil && r.Unit != "usd" {
		return nil
	}
	from := 0.0
	if p != nil {
		from = p.From
	}
	usd, _ := lossLimit(r, from)
	return &usd
}

func deref(x *float64) float64 {
	if x == nil {
		return 0
	}
	return *x
}

func (c *check) loss(p *Pnl, r *Reached, when, until string) (limit float64, broken bool) {
	if limit := limitNow(c.rule, p); r.past(limit) && (p == nil || -p.Change < *limit) {
		text := fmt.Sprintf("You were down %s earlier %s, past your limit of %s.", money(r.Loss), when, money(cmp.Or(deref(limit), r.Limit)))
		if c.rule.Mode == Stop {
			text += " A limit stays reached, so nothing new until " + until + ". Closing or reducing still works."
		}
		c.broke("%s", text)
		return 0, true
	}
	if p == nil {
		c.say(Unknown, "Your P&L %s couldn't be worked out, so this limit wasn't checked.", when)
		return 0, true
	}
	limit, text := lossLimit(c.rule, p.From)
	if down := -p.Change; down >= limit {
		if c.rule.Mode == Stop {
			c.broke("You are down %s %s and your limit is %s, so nothing new until %s. Closing or reducing still works.", money(down), when, text, until)
		} else {
			c.broke("You are down %s %s, past your limit of %s.", money(down), when, text)
		}
		return limit, true
	}
	c.say(OK, "%s %s, limit %s.", signedMoney(p.Change), when, text)
	return limit, false
}

func (c *check) dayLoss() {
	limit, broken := c.loss(c.st.Day, c.st.DayReached, "today", "tomorrow")
	if broken || c.in.StopMove {
		return
	}
	// Not a broken rule yet, but what a partner would point out.
	if loss, bounded := c.st.atRisk(c.after, c.in.Price); bounded && loss+c.paid-c.st.Day.Change > limit {
		c.lines = append(c.lines, Line{Key: "room", Level: Careful,
			Text: fmt.Sprintf("If %s hits its %s you would be down %s today, past your limit of %s.", c.in.Symbol, ends(c.after), money(loss+c.paid-c.st.Day.Change), money(limit))})
	}
}

func (c *check) weekLoss() { c.loss(c.st.Week, c.st.WeekReached, "this week", "Monday") }

func (c *check) coolDown() {
	until := c.st.LastLoss.Add(time.Duration(c.rule.Value) * time.Minute)
	if c.st.Losses < c.rule.Losses || !c.st.At.Before(until) {
		c.say(OK, "No cool-down running.")
		return
	}
	c.broke("%s in a row. Your cool-down ends in %s.", plural(c.st.Losses, "losing trade"), span(until.Sub(c.st.At)))
}

// then is the account with the order filled. Its equity stays: the order's own fee is c.paid.
func (c *check) then() AccountState {
	st := c.st
	st.Positions = append(slices.Clone(c.others), c.after)
	return st
}

func (c *check) stopRequired() {
	if c.after.Stop == nil {
		c.broke("No stop on %s. Your rule is that every position has one.", c.in.Symbol)
		return
	}
	c.say(OK, "Stop set at %s.", paper.Money(*c.after.Stop))
}

// OpenRisk is what the account loses from here when every position goes to its
// stop, or to its liquidation, at once; one with neither counts in full.
// unstopped are the positions without a stop.
func (st AccountState) OpenRisk() (usd float64, unstopped []string) {
	for _, p := range st.Positions {
		if p.Qty == 0 {
			continue
		}
		loss, _ := st.atRisk(p, p.Mark)
		usd += loss
		if p.Stop == nil {
			unstopped = append(unstopped, p.Symbol)
		}
	}
	return min(usd, max(st.Equity, 0)), unstopped // what several positions lose together can't pass the account
}

// Leverage is the value of every position over the equity, 0 without equity.
func (st AccountState) Leverage() float64 {
	gross := 0.0
	for _, p := range st.Positions {
		gross += math.Abs(p.Qty * p.Mark)
	}
	if !(st.Equity > 0) {
		return 0
	}
	return gross / st.Equity
}

// atRisk is what p can lose from a price: down to its stop, or to its
// liquidation where that comes first or there is no stop. With neither, all of
// its value counts and bounded is false: a short can lose even more.
func (st AccountState) atRisk(p Position, from float64) (loss float64, bounded bool) {
	level := p.Stop
	if liq := p.Liquidation; liq != nil && (*liq-p.Mark)*p.Qty >= 0 {
		return math.Abs(p.Qty) * from, false // already past it
	}
	if ends(p) == "liquidation" {
		level = p.Liquidation
	}
	if level == nil {
		return math.Abs(p.Qty) * from, false
	}
	return max(lossAt(p.Qty, from, *level, cmp.Or(p.FeeRate, st.FeeRate), st.Slippage), 0), true
}

// ends is what closes p first when the price goes against it: "stop",
// "liquidation", or "" with neither.
func ends(p Position) string {
	switch {
	case p.Liquidation != nil && (p.Stop == nil || (*p.Liquidation-*p.Stop)*p.Qty > 0):
		return "liquidation"
	case p.Stop != nil:
		return "stop"
	}
	return ""
}

// lossAt is what a position of signed qty loses when it goes from one price to
// a close at level, with the exit's fee and slippage.
func lossAt(qty, from, level, fee, slip float64) float64 {
	exit := level * (1 - math.Copysign(slip, qty))
	return qty*(from-exit) + math.Abs(qty)*exit*fee
}

func (c *check) riskPerTrade() {
	loss, _ := c.st.atRisk(c.after, c.after.Entry)
	loss += c.paid
	share := loss / c.st.Equity * 100
	switch {
	case share <= c.rule.Value*(1+1e-9):
		c.say(OK, "Risks %s, %s of your equity; limit %s.", money(loss), pct(share), pct(c.rule.Value))
	case c.after.Stop == nil:
		c.broke("With no stop this position can lose %s, %s of your equity. Your limit is %s.", money(loss), pct(share), pct(c.rule.Value))
	default:
		c.broke("This position loses %s at its %s, %s of your equity. Your limit is %s.", money(loss), ends(c.after), pct(share), pct(c.rule.Value))
	}
}

func (c *check) openRisk() {
	then := c.then()
	total, naked := then.OpenRisk()
	total = min(total+c.paid, c.st.Equity)
	share := total / c.st.Equity * 100
	note := ""
	if len(naked) > 0 {
		note = " " + list(naked) + map[bool]string{true: " has", false: " have"}[len(naked) == 1] + " no stop."
	}
	if share <= c.rule.Value*(1+1e-9) {
		c.say(OK, "Every stop hit at once: %s of your equity; limit %s.", pct(share), pct(c.rule.Value))
		return
	}
	c.broke("If every position went against you, you would lose %s, %s of your equity. Your limit is %s.%s", money(total), pct(share), pct(c.rule.Value), note)
}

func (c *check) totalLeverage() {
	x := c.then().Leverage()
	if x <= c.rule.Value*(1+1e-9) {
		c.say(OK, "Positions worth %s your equity; limit %s.", times(x), times(c.rule.Value))
		return
	}
	c.broke("This takes your positions to %s your equity (%s). Your limit is %s.", times(x), money(x*c.st.Equity), times(c.rule.Value))
}

func (c *check) positionLeverage() {
	switch {
	case c.after.Leverage == 0: // the account's positions carry no leverage of their own
	case float64(c.after.Leverage) > c.rule.Value:
		c.broke("%d× on %s is above your limit of %s for one position.", c.after.Leverage, c.in.Symbol, times(c.rule.Value))
	default:
		c.say(OK, "%d× on this position; limit %s.", c.after.Leverage, times(c.rule.Value))
	}
}

func (c *check) positions() {
	n := len(c.others) + 1
	if c.fresh && float64(n) > c.rule.Value {
		c.broke("This would be open position number %d. Your limit is %s.", n, num(c.rule.Value))
		return
	}
	c.say(OK, "%s open with this one; limit %s.", plural(n, "position"), num(c.rule.Value))
}

func (c *check) correlated() {
	value := math.Abs(c.after.Qty * c.after.Mark)
	var same, unknown []string
	for _, p := range c.others {
		rho, ok := c.in.MovesWith[p.Symbol]
		switch {
		case !ok:
			unknown = append(unknown, p.Symbol)
		case rho*c.after.Qty*p.Qty >= movesWith*math.Abs(c.after.Qty*p.Qty):
			same = append(same, p.Symbol)
			value += math.Abs(p.Qty * p.Mark)
		}
	}
	share := value / c.st.Equity * 100
	if len(same) > 0 && share > c.rule.Value*(1+1e-9) {
		c.broke("%s moves with %s. Together they would be %s of your equity. Your limit is %s.", c.in.Symbol, list(same), pct(share), pct(c.rule.Value))
		return
	}
	switch {
	case len(unknown) > 0:
		c.say(Unknown, "Too little shared price history to tell if %s moves with %s.", c.in.Symbol, list(unknown))
	case len(same) == 0:
		c.say(OK, "Nothing you hold moves closely with %s.", c.in.Symbol)
	default:
		c.say(OK, "With %s: %s of your equity; limit %s.", list(same), pct(share), pct(c.rule.Value))
	}
}

func (c *check) earnings() {
	e, within := c.in.Earnings, time.Duration(c.rule.Value)*time.Hour
	switch {
	case c.in.NoEarnings:
	case e == nil:
		c.say(Unknown, "Foretrade doesn't know when %s reports next, so check its earnings date yourself.", c.in.Symbol)
	case e.At.IsZero() || e.At.Add(-within).After(c.st.At) || e.At.Before(c.st.At) && !(e.DayOnly && c.st.At.Before(e.At.Add(24*time.Hour))):
		c.say(OK, "No %s earnings in the next %s.", c.in.Symbol, plural(int(c.rule.Value), "hour"))
	case e.DayOnly:
		c.broke("%s reports on %s. Your rule is nothing new in the last %s before earnings.", c.in.Symbol, e.At.UTC().Format("Jan 2"), plural(int(c.rule.Value), "hour"))
	default:
		c.broke("%s reports in %s. Your rule is nothing new in the last %s before earnings.", c.in.Symbol, span(e.At.Sub(c.st.At)), plural(int(c.rule.Value), "hour"))
	}
}

func (c *check) rewardRisk() {
	stop, target := c.in.Stop, c.in.Target
	if stop == nil {
		stop = c.after.Stop
	}
	if stop == nil || target == nil {
		c.broke("Set a stop and a target: your rule is at least %s of reward for 1 of risk.", num(c.rule.Value))
		return
	}
	risk, reward := c.dir*(c.fill-*stop), c.dir*(*target-c.fill)
	if !(risk > 0) {
		return // the stop is on the wrong side: the order itself is refused
	}
	if x := reward / risk; x < c.rule.Value*(1-1e-9) {
		c.broke("The target pays %s for each 1 you risk. Your minimum is %s.", num(math.Floor(x*100)/100), num(c.rule.Value))
	} else {
		c.say(OK, "Pays %s for each 1 you risk; minimum %s.", num(math.Floor(x*100)/100), num(c.rule.Value))
	}
}

// farFromLiquidation is a distance to liquidation that needs no mention without a stop.
const farFromLiquidation = 0.3

// liquidation is said whatever the rules are: the stop would never be reached.
func (c *check) liquidation() {
	liq := c.after.Liquidation
	if liq == nil {
		return
	}
	line := Line{Key: "liquidation", Level: Careful}
	switch gone, stop := Liquidated(c.after.Qty, c.in.Price, *liq, c.after.Leverage, c.in.Isolated), c.after.Stop; {
	case stop != nil && (*liq-*stop)*c.after.Qty >= 0:
		line.Text = fmt.Sprintf("%s Your stop is %s away, so it would be liquidated first.", gone, pct(math.Abs(*stop/c.in.Price-1)*100))
	case stop == nil && math.Abs(*liq/c.in.Price-1) < farFromLiquidation:
		line.Text = gone + " There is no stop before that."
	default:
		return
	}
	c.lines = append(c.lines, line)
}

// Liquidated is one sentence on how far a position of signed qty is from its
// liquidation at price: "At 20× a 4.4% fall ends this position."
func Liquidated(qty, price, liq float64, leverage int, isolated bool) string {
	way := "fall"
	if qty < 0 {
		way = "rise"
	}
	if (liq-price)*qty >= 0 {
		return "At this size the position is liquidated right away."
	}
	what := "liquidates the whole account"
	if isolated {
		what = "ends this position"
	}
	move := pct(math.Abs(liq/price-1) * 100)
	if article := "a "; leverage > 0 {
		if strings.HasPrefix(move, "8") || strings.HasPrefix(move, "11%") || strings.HasPrefix(move, "11.") || strings.HasPrefix(move, "18") {
			article = "an "
		}
		return fmt.Sprintf("At %d× %s%s %s %s.", leverage, article, move, way, what)
	}
	return fmt.Sprintf("A move of %s against it %s.", move, what)
}

// money is whole dollars from $100 up, cents below: "$1,240", "$12.50".
func money(x float64) string {
	if math.Abs(x) >= 100 {
		x = math.Round(x)
	}
	if x < 0 {
		return "-" + money(-x)
	}
	if x < 100 {
		return "$" + strconv.FormatFloat(x, 'f', 2, 64)
	}
	return strings.TrimSuffix(paper.Money(x), ".00")
}

func signedMoney(x float64) string {
	if x > 0 {
		return "+" + money(x)
	}
	return money(x)
}

// num is up to two decimals, trailing zeros dropped.
func num(x float64) string {
	return strconv.FormatFloat(math.Round(x*100)/100, 'f', -1, 64)
}

// pct is "2%", "4.4%", "0.04%": one decimal, two below 1%.
func pct(x float64) string {
	if math.Abs(x) >= 1 {
		x = math.Round(x*10) / 10
	}
	return num(x) + "%"
}

func times(x float64) string { return num(math.Ceil(x*100-1e-6)/100) + "×" }

func plural(n int, what string) string {
	if n != 1 {
		what += "s"
	}
	return fmt.Sprintf("%d %s", n, what)
}

// span is "42 minutes", "14 hours", "3 days".
func span(d time.Duration) string {
	switch {
	case d < 90*time.Minute:
		return plural(max(int(math.Ceil(d.Minutes())), 1), "minute")
	case d < 48*time.Hour:
		return plural(int(math.Round(d.Hours())), "hour")
	}
	return plural(int(math.Round(d.Hours()/24)), "day")
}

// list is "SOL, SUI and AVAX".
func list(names []string) string {
	if len(names) < 2 {
		return strings.Join(names, "")
	}
	return strings.Join(names[:len(names)-1], ", ") + " and " + names[len(names)-1]
}
