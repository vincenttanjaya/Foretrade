package plan

import (
	"cmp"
	"context"
	"fmt"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/vincenttanjaya/Foretrade/api/internal/market"
	"github.com/vincenttanjaya/Foretrade/api/internal/paper"
)

// RealState is one of the user's real accounts as plain data, for CheckReal. Unlike the paper account it is seen from
// outside: what a field can't say is nil, and a rule that needs it is answered with "unknown".
type RealState struct {
	At        time.Time
	Zone      *time.Location
	Equity    *float64
	Positions []RealPosition
	Trades    []RealTrade // round trips, open ones too
	Day, Week RealPnl
	MovesWith map[[2]string]float64 // correlation of daily returns, by pair; a missing one is unknown
}

// RealPosition is an open position. Mark 0 and Leverage 0 are unknown.
type RealPosition struct {
	Position
	Stops      string     // set | none | unknown
	StopCovers float64    // the part of the position the stop closes, in percent
	Target     *float64   // nil: none, or unknown with Stops
	LastIn     *time.Time // when it was opened or last added to
	NoEarnings bool
	Earnings   *Earnings
}

// RealTrade is a round trip. ClosedAt nil: open, or closed at a time nobody knows (Pnl nil then too).
type RealTrade struct {
	Symbol   string
	Entries  []time.Time // when it was opened and added to
	Open     bool
	ClosedAt *time.Time
	Pnl      *float64
}

// RealPnl is the result of a day or week so far, or why there is none.
type RealPnl struct {
	Change    *float64
	Estimated bool   // it stands on a candle's price at the start, or leaves a cost out
	Missing   string // a sentence: what is left out, or why Change is nil
	// Reached is the loss limit already reached since the day or week began (Reach); nil: not seen past one.
	Reached *Reached
}

// How a real account stands against one rule.
const (
	Kept   = "ok"
	Broken = "broken"
)

// Finding is how a real account stands against one rule.
type Finding struct {
	Key   Key    `json:"key"`
	Mode  string `json:"mode"`
	Level string `json:"level"` // ok | broken | unknown
	Text  string `json:"text"`
}

// CheckReal tells which of rules a real account breaks now, in Keys order. It judges what is open and what today and
// this week came to; it stops nothing, and an order on the exchange never passes here. Pure.
func CheckReal(rules []Rule, st RealState) []Finding {
	out := []Finding{}
	for _, k := range Keys {
		r := find(rules, k)
		if r == nil {
			continue
		}
		c := &realCheck{RealState: st, rule: *r, est: AccountState{FeeRate: defaultFeePct / 100, Slippage: paper.Slippage}}
		realChecks[k](c)
		out = append(out, c.finding())
	}
	return out
}

type realCheck struct {
	RealState
	rule            Rule
	est             AccountState // the costs an estimate of a loss assumes
	broken, unknown []string     // sentences
	ok              string
}

var realChecks = map[Key]func(*realCheck){
	DayLoss: (*realCheck).dayLoss, WeekLoss: (*realCheck).weekLoss, CoolDown: (*realCheck).coolDown, StopRequired: (*realCheck).stopRequired,
	RiskPerTrade: (*realCheck).riskPerTrade, OpenRisk: (*realCheck).openRisk, TotalLeverage: (*realCheck).totalLeverage,
	PositionLeverage: (*realCheck).positionLeverage, Positions: (*realCheck).positions, Correlated: (*realCheck).correlated,
	EarningsGap: (*realCheck).earnings, RewardRisk: (*realCheck).rewardRisk,
}

func (c *realCheck) breaks(format string, args ...any) {
	c.broken = append(c.broken, fmt.Sprintf(format, args...))
}
func (c *realCheck) unsure(format string, args ...any) {
	c.unknown = append(c.unknown, fmt.Sprintf(format, args...))
}

// finding sums up: one broken position breaks the rule, and one that can't be judged leaves it open.
func (c *realCheck) finding() Finding {
	f := Finding{Key: c.rule.Key, Mode: c.rule.Mode, Level: Kept, Text: c.ok}
	said := append(slices.Clone(c.broken), c.unknown...)
	switch {
	case len(c.broken) > 0:
		f.Level = Broken
	case len(c.unknown) > 0:
		f.Level = Unknown
	default:
		return f
	}
	const most = 3
	if n := len(said) - most; n > 0 {
		said = append(said[:most:most], fmt.Sprintf("And %d more.", n))
	}
	f.Text = strings.Join(said, " ")
	return f
}

const noEquity = "What this account is worth isn't known, so a limit in percent can't be checked. State its balance on My trades."

// share is usd in percent of the equity; false, said once, when that isn't known.
func (c *realCheck) share(usd float64) (float64, bool) {
	if c.Equity == nil || !(*c.Equity > 0) {
		if !slices.Contains(c.unknown, noEquity) {
			c.unsure("%s", noEquity)
		}
		return 0, false
	}
	return usd / *c.Equity * 100, true
}

func (c *realCheck) dayLoss()  { c.loss(c.Day, "today", "tomorrow") }
func (c *realCheck) weekLoss() { c.loss(c.Week, "this week", "Monday") }

// realLimit is r in dollars for an account worth equity after p; nil when that isn't known.
// ponytail: what the account was worth then is worked back from now, so a deposit or withdrawal since shifts it a little.
func realLimit(r Rule, equity *float64, p RealPnl) *float64 {
	if r.Unit != "usd" && (equity == nil || !(*equity > 0) || p.Change == nil) {
		return nil
	}
	from := 0.0
	if r.Unit != "usd" {
		from = *equity - *p.Change
	}
	usd, _ := lossLimit(r, from)
	return &usd
}

func (c *realCheck) loss(p RealPnl, when, until string) {
	if limit := realLimit(c.rule, c.Equity, p); p.Reached.past(limit) && (p.Change == nil || limit == nil || -*p.Change < *limit) {
		about := ""
		if p.Reached.Estimated {
			about = "about "
		}
		c.breaks("You were down %s%s earlier %s, past your limit of %s. A limit stays reached until %s.", about, money(p.Reached.Loss), when,
			money(cmp.Or(deref(limit), p.Reached.Limit)), until)
		return
	}
	if p.Change == nil {
		c.unsure("The result %s isn't known. %s", when, p.Missing)
		return
	}
	limit, text := c.rule.Value, money(c.rule.Value)
	if c.rule.Unit != "usd" {
		if _, ok := c.share(0); !ok {
			return
		}
		limit, text = lossLimit(c.rule, *c.Equity-*p.Change)
	}
	about, note := "", ""
	if p.Estimated {
		about = "about "
	}
	if p.Missing != "" {
		note = " " + p.Missing
	}
	if down := -*p.Change; down >= limit {
		c.breaks("Down %s%s %s, past your limit of %s.%s", about, money(down), when, text, note)
		return
	}
	word := "Up "
	if *p.Change < 0 {
		word = "Down "
	}
	c.ok = fmt.Sprintf("%s%s%s %s, limit %s.%s", word, about, money(math.Abs(*p.Change)), when, text, note)
}

// streakAt counts the losses in a row up to at, newest first; sure is false when a result among them isn't known.
func (st RealState) streakAt(at time.Time, enough int) (n int, last time.Time, sure bool) {
	var closed []RealTrade
	for _, t := range st.Trades {
		switch {
		case t.Open:
		case t.ClosedAt == nil: // some time after it was opened
			if len(t.Entries) > 0 && t.Entries[0].Before(at) {
				return 0, last, false
			}
		case !t.ClosedAt.After(at):
			closed = append(closed, t)
		}
	}
	slices.SortStableFunc(closed, func(a, b RealTrade) int { return b.ClosedAt.Compare(*a.ClosedAt) })
	for _, t := range closed {
		if n >= enough {
			break
		}
		if t.Pnl == nil {
			return n, last, false
		}
		if *t.Pnl >= 0 {
			break
		}
		if n == 0 {
			last = *t.ClosedAt
		}
		n++
	}
	return n, last, true
}

func (c *realCheck) coolDown() {
	off := time.Duration(c.rule.Value) * time.Minute
	today := dayStart(c.At, c.Zone)
	c.ok = "Nothing opened during a cool-down today."
	for _, t := range c.Trades {
		for _, at := range t.Entries {
			if at.Before(today) {
				continue
			}
			n, last, sure := c.streakAt(at, c.rule.Losses)
			switch {
			case n >= c.rule.Losses && at.Before(last.Add(off)):
				c.breaks("You opened or added to %s %s after %s in a row. Your cool-down is %s.", t.Symbol, span(at.Sub(last)), plural(n, "losing trade"), span(off))
			case !sure:
				c.unsure("Before %s was opened, a trade closed whose result isn't known.", t.Symbol)
			default:
				continue
			}
			break // once for each trade
		}
	}
	if n, last, sure := c.streakAt(c.At, c.rule.Losses); n >= c.rule.Losses && c.At.Before(last.Add(off)) {
		c.ok = fmt.Sprintf("%s in a row. Your cool-down runs for another %s.", plural(n, "losing trade"), span(last.Add(off).Sub(c.At)))
	} else if !sure && len(c.unknown) == 0 {
		c.unsure("The result of a closed trade isn't known, so your losses in a row can't be counted.")
	}
}

func (c *realCheck) stopRequired() {
	c.ok = "Every position has a stop."
	if len(c.Positions) == 0 {
		c.ok = "No open position."
	}
	for _, p := range c.Positions {
		switch {
		case p.Stops == "none":
			c.breaks("No stop on %s.", p.Symbol)
		case p.Stops != "set" || p.Stop == nil:
			c.unsure("If %s has a stop isn't visible here.", p.Symbol)
		case ends(p.Position) == "liquidation":
			c.breaks("The stop on %s is beyond its liquidation, so it can't save it.", p.Symbol)
		case p.StopCovers < 99.9:
			c.breaks("The stop on %s closes only %s of it.", p.Symbol, pct(p.StopCovers))
		}
	}
}

// risk is what p can lose from a price, as far as its stop reaches and to its liquidation for the rest.
func (c *realCheck) risk(p RealPosition, from float64) (usd float64, ok bool) {
	if p.Stops != "set" && p.Stops != "none" || p.Mark <= 0 {
		return 0, false
	}
	naked, covered := p.Position, 0.0
	if naked.Stop = nil; p.Stop != nil {
		covered = min(p.StopCovers/100, 1)
	}
	stopped, _ := c.est.atRisk(p.Position, from)
	rest, _ := c.est.atRisk(naked, from)
	usd = covered*stopped + (1-covered)*rest
	if c.Equity != nil {
		usd = min(usd, max(*c.Equity, 0))
	}
	return usd, true
}

func (c *realCheck) riskPerTrade() {
	c.ok = "No position risks more than " + pct(c.rule.Value) + " of the account."
	for _, p := range c.Positions {
		loss, ok := c.risk(p, p.Entry)
		if !ok {
			c.unsure("What %s can lose isn't known: its stop or its price isn't visible here.", p.Symbol)
			continue
		}
		share, ok := c.share(loss)
		if !ok || share <= c.rule.Value*(1+1e-9) {
			continue
		}
		where := "at its stop"
		if p.Stop == nil {
			where = "with no stop"
		} else if ends(p.Position) == "liquidation" {
			where = "at its liquidation"
		}
		c.breaks("%s can lose about %s %s, %s of the account. Your limit is %s.", p.Symbol, money(loss), where, pct(share), pct(c.rule.Value))
	}
}

func (c *realCheck) openRisk() {
	total := 0.0
	for _, p := range c.Positions {
		loss, ok := c.risk(p, p.Mark)
		if !ok {
			c.unsure("What %s can lose isn't known.", p.Symbol)
		}
		total += loss
	}
	if c.Equity != nil {
		total = min(total, max(*c.Equity, 0))
	}
	share, ok := c.share(total)
	switch {
	case !ok:
	case share > c.rule.Value*(1+1e-9): // whatever the unknown ones add
		c.unknown = nil
		c.breaks("If every position went against you, you would lose about %s, %s of the account. Your limit is %s.", money(total), pct(share), pct(c.rule.Value))
	default:
		c.ok = fmt.Sprintf("Every stop hit at once: about %s of the account; limit %s.", pct(share), pct(c.rule.Value))
	}
}

func (c *realCheck) totalLeverage() {
	gross := 0.0
	for _, p := range c.Positions {
		if p.Mark <= 0 {
			c.unsure("There is no price for %s here.", p.Symbol)
		}
		gross += math.Abs(p.Qty * p.Mark)
	}
	share, ok := c.share(gross)
	switch x := share / 100; {
	case !ok:
	case x > c.rule.Value*(1+1e-9):
		c.unknown = nil
		c.breaks("Your positions are %s the account (%s). Your limit is %s.", times(x), money(gross), times(c.rule.Value))
	default:
		c.ok = fmt.Sprintf("Positions worth %s the account; limit %s.", times(x), times(c.rule.Value))
	}
}

func (c *realCheck) positionLeverage() {
	c.ok = "No position is above " + times(c.rule.Value) + "."
	for _, p := range c.Positions {
		switch {
		case p.Leverage == 0:
			c.unsure("The leverage of %s isn't known.", p.Symbol)
		case float64(p.Leverage) > c.rule.Value:
			c.breaks("%s is at %d×. Your limit is %s.", p.Symbol, p.Leverage, times(c.rule.Value))
		}
	}
}

func (c *realCheck) positions() {
	n := len(c.Positions)
	if float64(n) > c.rule.Value {
		c.breaks("%s open. Your limit is %s.", plural(n, "position"), num(c.rule.Value))
		return
	}
	c.ok = fmt.Sprintf("%s open; limit %s.", plural(n, "position"), num(c.rule.Value))
}

// correlated names the largest group of positions that move together.
func (c *realCheck) correlated() {
	c.ok = "Nothing you hold moves closely together."
	most, names := 0.0, []string{}
	for _, p := range c.Positions {
		value, group := math.Abs(p.Qty*p.Mark), []string{p.Symbol}
		for _, o := range c.Positions {
			if o.Symbol == p.Symbol {
				continue
			}
			rho, ok := c.MovesWith[pair(p.Symbol, o.Symbol)]
			if !ok {
				if p.Symbol < o.Symbol {
					c.unsure("Too little shared price history to tell if %s moves with %s.", p.Symbol, o.Symbol)
				}
			} else if rho*p.Qty*o.Qty >= movesWith*math.Abs(p.Qty*o.Qty) {
				group, value = append(group, o.Symbol), value+math.Abs(o.Qty*o.Mark)
			}
		}
		if len(group) > 1 && value > most {
			most, names = value, group
		}
	}
	if len(names) == 0 {
		return
	}
	share, ok := c.share(most)
	switch {
	case !ok:
	case share > c.rule.Value*(1+1e-9):
		c.unknown = nil
		c.breaks("%s move together. They are %s of the account. Your limit is %s.", list(names), pct(share), pct(c.rule.Value))
	default:
		c.ok = fmt.Sprintf("%s move together: %s of the account; limit %s.", list(names), pct(share), pct(c.rule.Value))
	}
}

func (c *realCheck) earnings() {
	within := time.Duration(c.rule.Value) * time.Hour
	hours := plural(int(c.rule.Value), "hour")
	c.ok = "Nothing was opened in the last " + hours + " before earnings."
	for _, p := range c.Positions {
		e := p.Earnings
		switch {
		case p.NoEarnings:
		case e == nil:
			c.unsure("When %s reports next isn't known.", p.Symbol)
		case e.At.IsZero() || e.At.Add(-within).After(c.At):
		case p.LastIn == nil:
			c.unsure("%s reports soon, and when you last added to it isn't known.", p.Symbol)
		case !p.LastIn.Before(e.At.Add(-within)):
			when := "in " + span(e.At.Sub(c.At))
			if e.DayOnly {
				when = "on " + e.At.UTC().Format("Jan 2")
			}
			c.breaks("%s reports %s, and you opened or added to it in the last %s before that.", p.Symbol, when, hours)
		}
	}
}

func (c *realCheck) rewardRisk() {
	c.ok = "Every target pays at least " + num(c.rule.Value) + " for 1 of risk."
	if len(c.Positions) == 0 {
		c.ok = "No open position."
	}
	for _, p := range c.Positions {
		switch {
		case p.Stops != "set" && p.Stops != "none":
			c.unsure("The stop and target of %s aren't visible here.", p.Symbol)
		case p.Stop == nil || p.Target == nil:
			c.breaks("%s has no %s.", p.Symbol, map[bool]string{true: "stop", false: "target"}[p.Stop == nil])
		default:
			risk, reward := (p.Entry-*p.Stop)*p.Qty, (*p.Target-p.Entry)*p.Qty
			if risk <= 0 { // moved past the entry: nothing left to weigh the target against
				continue
			}
			if x := reward / risk; x < c.rule.Value*(1-1e-9) {
				c.breaks("The target of %s pays %s for each 1 you risk. Your minimum is %s.", p.Symbol, num(max(math.Floor(x*100)/100, 0)), num(c.rule.Value))
			}
		}
	}
}

// Frame is what a reader of a real account needs to know first.
type Frame struct {
	Now       time.Time
	Zone      *time.Location
	TimeZone  string    // "" = UTC, none picked
	Day, Week time.Time // when they began
	Rules     []Rule    // in force
}

// Frame is userID's day, week and rules now.
func (s *Service) Frame(ctx context.Context, userID string) (Frame, error) {
	f := Frame{Now: s.now()}
	name, _, err := zoneOf(ctx, s.db, userID, f.Now, "")
	if err != nil {
		return f, err
	}
	f.TimeZone, f.Zone = name, location(name)
	f.Day, f.Week = dayStart(f.Now, f.Zone), weekStart(f.Now, f.Zone)
	f.Rules, err = rulesAt(ctx, s.db, userID, f.Now)
	return f, err
}

// Has reports that rule k is on.
func (f Frame) Has(k Key) bool { return find(f.Rules, k) != nil }

// Facts fills in what rules ask about each position's symbol: how they move together, and when their companies report.
// A symbol Foretrade doesn't know stays unknown.
func (s *Service) Facts(ctx context.Context, f Frame, st *RealState) {
	var symbols []string
	for _, p := range st.Positions {
		if _, ok := market.Lookup(p.Symbol); ok && !slices.Contains(symbols, p.Symbol) {
			symbols = append(symbols, p.Symbol)
		}
	}
	slices.Sort(symbols)
	if st.MovesWith = map[[2]string]float64{}; f.Has(Correlated) {
		for i, sym := range symbols {
			s.mu.Lock()
			others := slices.DeleteFunc(slices.Clone(symbols[i+1:]), func(o string) bool { return s.rho[pair(sym, o)].fresh(f.Now) })
			s.mu.Unlock()
			if len(others) > 0 && ctx.Err() == nil {
				s.moves(ctx, sym, others, f.Now)
			}
		}
	}
	if f.Has(EarningsGap) {
		for _, sym := range symbols {
			s.report(ctx, sym, f.Now)
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for i, a := range symbols {
		for _, b := range symbols[i+1:] {
			if k := s.rho[pair(a, b)]; k.ok {
				st.MovesWith[pair(a, b)] = k.v
			}
		}
	}
	for i := range st.Positions {
		p := &st.Positions[i]
		if slices.Contains(symbols, p.Symbol) {
			p.NoEarnings, p.Earnings = !reports(p.Symbol), s.reports[p.Symbol].v
		}
	}
}

// RealDay is the result of an account between start and now, without a record of what it was worth then: what is held
// now, less what was held then, less what was paid for the difference.
type RealDay struct {
	Held  map[string]float64 // signed size now, by contract
	Mark  map[string]float64 // its price now
	Then  map[string]float64 // its price at the start, where the position was held already
	Fills []RealFill         // since the start
	Costs float64            // fees paid less funding received since the start
}

// RealFill is an execution; Qty is signed.
type RealFill struct {
	Contract   string
	Qty, Price float64
}

// Before is what was held at the start, by contract: what is held now, with every fill since taken back.
func (d RealDay) Before() map[string]float64 {
	out, moved := map[string]float64{}, map[string]float64{}
	for k, q := range d.Held {
		out[k], moved[k] = q, math.Abs(q)
	}
	for _, f := range d.Fills {
		out[f.Contract] -= f.Qty
		moved[f.Contract] += math.Abs(f.Qty)
	}
	for k, q := range out {
		if math.Abs(q) <= 1e-9*moved[k] {
			delete(out, k)
		}
	}
	return out
}

// Result is the day's result, or the contract whose price is missing.
func (d RealDay) Result() (usd float64, missing string) {
	for k, q := range d.Held {
		if q != 0 {
			if !(d.Mark[k] > 0) {
				missing = cmp.Or(missing, k)
			}
			usd += q * d.Mark[k]
		}
	}
	for k, q := range d.Before() {
		if !(d.Then[k] > 0) {
			missing = cmp.Or(missing, k)
		}
		usd -= q * d.Then[k]
	}
	for _, f := range d.Fills {
		usd -= f.Qty * f.Price
	}
	return usd - d.Costs, missing
}
