package chat

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"
	"time"
	"unicode/utf8"
	"uuid"

	"github.com/vincenttanjaya/Foretrade/api/internal/app"
	"github.com/vincenttanjaya/Foretrade/api/internal/journal"
	"github.com/vincenttanjaya/Foretrade/api/internal/llm"
	"github.com/vincenttanjaya/Foretrade/api/internal/market"
	"github.com/vincenttanjaya/Foretrade/api/internal/paper"
	"github.com/vincenttanjaya/Foretrade/api/internal/plan"
	"github.com/vincenttanjaya/Foretrade/api/internal/today"
)

// The cards of this file change something of the user's, and only when the
// user taps the card: a tool checks the change and shows it, the card's button
// calls the same endpoint the pages use. So whatever a web page, a headline or
// a note tells the model, the most it can cause is a card the user reads.
// Positions are paper ones; a real position has no tool here.

const notChanged = "Card shown to the user. NOTHING has changed: it happens only when they tap the button on it. Never say it is done."

// exitsCard is the "exits" card: PUT /api/portfolio/positions/{symbol}/exits.
type exitsCard struct {
	Symbol    string              `json:"symbol"`
	Side      string              `json:"side"`
	Qty       float64             `json:"qty"` // signed, sent back as expectQty; current goes back as expect
	MarkPrice float64             `json:"markPrice"`
	AvgPrice  float64             `json:"avgPrice"`
	Current   exitLevels          `json:"current"`
	After     exitLevels          `json:"after"` // as the paper engine worked it out
	Plan      paper.ExitPlan      `json:"plan"`
	Set       map[string]*float64 `json:"set"` // stopLoss and takeProfit when they change; null clears
	Rationale string              `json:"rationale"`
}

type exitLevels struct {
	levels
	Exits *paper.PositionExits `json:"exits"`
}

// closeCard is the "close" card: POST /api/portfolio/close with its proposalId, so it fills once.
type closeCard struct {
	ProposalID string       `json:"proposalId"`
	Symbol     string       `json:"symbol"`
	Side       string       `json:"side"`
	Qty        float64      `json:"qty"` // signed, held when the card was made
	Pct        float64      `json:"pct"`
	MarkPrice  float64      `json:"markPrice"`
	Value      float64      `json:"value"` // of the part closed, at the mark
	Pnl        float64      `json:"pnl"`   // estimate at the mark, closing costs included
	Rationale  string       `json:"rationale"`
	Status     string       `json:"status"` // like a trade card's
	Trade      *paper.Trade `json:"trade"`
}

// watchCard is the "watch" card: PUT /api/watchlists/{id}/items/{symbol}.
type watchCard struct {
	ListID   string   `json:"listId"`
	ListName string   `json:"listName"`
	Symbol   string   `json:"symbol"`
	Name     string   `json:"name"`
	Note     *string  `json:"note"`   // null: left as it is
	Target   *float64 `json:"target"` // null: left as it is
	Currency string   `json:"currency"`
	Listed   bool     `json:"listed"` // on the list already: the note or target changes
	// The entry as it stood when the card was made, sent back as expect.
	Was today.WatchSeen `json:"was"`
}

// ruleCard is the "rule" card: PUT /api/plan/rules with this one changed.
type ruleCard struct {
	Key       plan.Key   `json:"key"`
	Current   *plan.Rule `json:"current"`  // in force; null = off
	Asked     *plan.Rule `json:"asked"`    // what they asked for last: a change that waits, else current
	Proposed  *plan.Rule `json:"proposed"` // null = turn it off
	WaitsTo   *time.Time `json:"waitsTo"`  // it loosens a commitment, so it counts from the next day
	Rationale string     `json:"rationale"`
}

// noteCard is the "journal_note" card: PATCH /api/journal/trades/{id}/note.
type noteCard struct {
	TradeID  string         `json:"tradeId"`
	Account  string         `json:"account"` // paper | real: whose trade the note is on
	Symbol   string         `json:"symbol"`
	Side     string         `json:"side"`
	OpenedAt time.Time      `json:"openedAt"`
	Pnl      *float64       `json:"pnl"` // null while it is open
	Before   map[string]any `json:"before"`
	Patch    map[string]any `json:"patch"` // what is sent; text already holds the old text
	Added    string         `json:"added"` // the new words
}

func (a *agentRun) changeTools() []llm.Tool {
	num := func(desc string) map[string]any { return map[string]any{"type": "number", "description": desc} }
	pick := func(desc string, of ...string) map[string]any {
		return map[string]any{"type": "string", "enum": of, "description": desc}
	}
	symbol := map[string]any{"type": "string", "description": "Ticker, e.g. NVDA."} // checked when it runs: the list of all of them costs 2.6 KB a tool
	why := map[string]any{"type": "string", "maxLength": 300, "description": "One or two sentences shown on the card."}
	keys := make([]string, len(plan.Keys))
	for i, k := range plan.Keys {
		keys[i] = string(k)
	}
	return []llm.Tool{
		{
			Name: "propose_exits",
			Description: "Card for staged targets, a trailing stop or a stop that moves to break-even on an open PAPER position (for one plain stop or target use set_protection). " +
				"What you leave out stays as it is; name it in remove to take it off. Applied only when the user taps the card.",
			Schema: schema(map[string]any{
				"symbol":      symbol,
				"stop_loss":   num("New stop price."),
				"take_profit": num("New final target: it closes whatever is left."),
				"targets": map[string]any{"type": "array", "maxItems": 4, "description": "Replaces the staged targets. Shares add up to 100 at most.",
					"items": map[string]any{"type": "object", "required": []string{"share_pct"}, "properties": map[string]any{
						"price": num("The target's price, or give r."), "r": num("Instead of a price: this many times the distance from entry to stop."), "share_pct": num("% of the position it closes.")}}},
				"break_even":     map[string]any{"type": "boolean", "description": "Move the stop to break-even after the first target."},
				"trail_pct":      num("Trailing stop this % behind the best price. Or give trail_atr."),
				"trail_atr":      num("Trailing stop this many average daily ranges (ATR 14) behind the best price."),
				"trail_from_pct": num("Start trailing once the position is this % in profit. Default: at once."),
				"remove":         map[string]any{"type": "array", "items": pick("", "stop", "target", "targets", "trail", "break_even")},
				"rationale":      why,
			}, "symbol", "rationale"),
			Run: a.proposeExits,
		},
		{
			Name:        "propose_close",
			Description: "Card that closes part or all of an open PAPER position at market. Closed only when the user taps the card.",
			Schema: schema(map[string]any{
				"symbol":    symbol,
				"pct":       map[string]any{"type": "number", "exclusiveMinimum": 0, "maximum": 100, "description": "How much of it, in %. 100 closes it."},
				"rationale": why,
			}, "symbol", "pct", "rationale"),
			Run: a.proposeClose,
		},
		{
			Name:        "propose_watch",
			Description: "Card that puts a market on one of the user's watchlists, or changes its note or target there. Added only when the user taps the card.",
			Schema: schema(map[string]any{
				"symbol": symbol,
				"list":   map[string]any{"type": "string", "description": "The list's name. Default: their first list."},
				"note":   map[string]any{"type": "string", "maxLength": 200},
				"target": num("A price to watch for, in the market's own currency."),
			}, "symbol"),
			Run: a.proposeWatch,
		},
		{
			Name: "propose_rule",
			Description: "Card that changes ONE of the user's trading rules (read them first: get_my_desk, view rules). What you leave out keeps its present or suggested value. " +
				"A looser 'stop' rule or loss limit counts only from the user's next day; the card and the result say so, and there is no way around it. Saved only when the user taps the card.",
			Schema: schema(map[string]any{
				"rule": pick("riskPerTrade, dayLoss, weekLoss, openRisk: % of equity (the two losses may be usd). totalLeverage, positionLeverage: ×. positions: how many. correlated: % of equity in names that move together. "+
					"stopRequired: no value. earnings: hours before a report. coolDown: minutes off after `losses` losing trades. rewardRisk: reward for 1 of risk.", keys...),
				"mode":      pick("remind warns, stop refuses the order, off turns the rule off.", "remind", "stop", "off"),
				"value":     num("The rule's number."),
				"unit":      pick("dayLoss and weekLoss only.", "pct", "usd"),
				"losses":    map[string]any{"type": "integer", "minimum": 1, "maximum": 20, "description": "coolDown only."},
				"rationale": why,
			}, "rule", "rationale"),
			Run: a.proposeRule,
		},
		{
			Name: "propose_note",
			Description: "Card that writes in the journal, on one trade from get_journal. text is added under what the note says already; the other fields replace theirs. " +
				"Use the user's own words and judgement, never your own rating of them unless they asked. Saved only when the user taps the card.",
			Schema: schema(map[string]any{
				"trade_id":     map[string]any{"type": "string", "description": "The trade's id from get_journal, e.g. p_…"},
				"text":         map[string]any{"type": "string", "maxLength": 1500},
				"setup":        map[string]any{"type": "string", "maxLength": 40, "description": "Why it was taken, as a short tag."},
				"invalidation": map[string]any{"type": "string", "maxLength": 500, "description": "What would prove it wrong."},
				"rating":       pick("Of the decision, not the result.", journal.Ratings...),
				"feeling":      pick("", journal.Feelings...),
				"mistakes":     map[string]any{"type": "array", "items": pick("", journal.Mistakes...)},
			}, "trade_id"),
			Run: a.proposeNote,
		},
	}
}

// rationale checks the words a card shows.
func rationale(s string) (string, error) {
	s = strings.TrimSpace(s)
	switch {
	case s == "":
		return "", errors.New("rationale is required")
	case utf8.RuneCountInString(s) > 300:
		return "", errors.New("rationale must be at most 300 characters")
	}
	return s, nil
}

func posSide(qty float64) string {
	if qty < 0 {
		return "short"
	}
	return "long"
}

// kept is what of a position's exits a new plan starts from: the targets still
// to come, their shares of the position as it is now, and the trail.
func kept(x *paper.PositionExits) paper.ExitPlan {
	var p paper.ExitPlan
	if x == nil {
		return p
	}
	left := 100.0
	for _, t := range x.Targets {
		if t.FilledAt != nil {
			left -= t.SharePct
		}
	}
	// Rounded on the running total, so that shares which add up to everything still do.
	sum, upTo := 0.0, func(share float64) float64 { return math.Min(math.Round(share/left*1000)/10, 100) }
	for _, t := range x.Targets {
		if t.FilledAt == nil && left > 0 {
			p.Targets = append(p.Targets, paper.ExitTarget{Price: t.Price, SharePct: math.Round((upTo(sum+t.SharePct)-upTo(sum))*10) / 10})
			sum += t.SharePct
		}
	}
	p.BreakEven = x.BreakEven != nil && !x.BreakEven.Done && len(p.Targets) > 0
	if t := x.Trail; t != nil {
		p.Trail = &paper.TrailPlan{Pct: t.Pct, ATR: t.ATR, Interval: t.Interval, ArmPct: t.ArmPct}
	}
	return p
}

func (a *agentRun) proposeExits(ctx context.Context, input json.RawMessage) (string, error) {
	var in struct {
		Symbol  string
		Stop    *float64 `json:"stop_loss"`
		Target  *float64 `json:"take_profit"`
		Targets []struct {
			Price, R float64
			Share    float64 `json:"share_pct"`
		}
		BreakEven *bool   `json:"break_even"`
		TrailPct  float64 `json:"trail_pct"`
		TrailATR  float64 `json:"trail_atr"`
		TrailFrom float64 `json:"trail_from_pct"`
		Remove    []string
		Rationale string
	}
	if err := json.Unmarshal(input, &in); err != nil {
		return "", fmt.Errorf("invalid input: %v", err)
	}
	symbol, err := lookup(in.Symbol)
	if err != nil {
		return "", err
	}
	if in.Rationale, err = rationale(in.Rationale); err != nil {
		return "", err
	}
	off := func(what string) bool { return slices.Contains(in.Remove, what) }
	if in.TrailFrom != 0 && in.TrailPct == 0 && in.TrailATR == 0 {
		return "", errors.New("trail_from_pct needs trail_pct or trail_atr")
	}
	if in.Stop == nil && in.Target == nil && len(in.Targets) == 0 && in.BreakEven == nil && in.TrailPct == 0 && in.TrailATR == 0 && len(in.Remove) == 0 {
		return "", errors.New("say what changes: stop_loss, take_profit, targets, break_even, a trail or remove")
	}
	_, pos, err := a.paperPosition(ctx, symbol)
	if err != nil {
		return "", err
	}
	next, set := kept(pos.Exits), map[string]*float64{}
	req := paper.ExitRequest{ExpectQty: &pos.Qty, DryRun: true}
	if in.Stop != nil || off("stop") {
		set["stopLoss"], req.StopLoss = in.Stop, paper.LevelAt(in.Stop)
	}
	if in.Target != nil || off("target") {
		set["takeProfit"], req.TakeProfit = in.Target, paper.LevelAt(in.Target)
	}
	if len(in.Targets) > 0 || off("targets") {
		next.Targets = nil
		for _, t := range in.Targets {
			next.Targets = append(next.Targets, paper.ExitTarget{Price: t.Price, R: t.R, SharePct: t.Share})
		}
	}
	if in.TrailPct != 0 || in.TrailATR != 0 {
		next.Trail = &paper.TrailPlan{Pct: in.TrailPct, ATR: in.TrailATR, ArmPct: in.TrailFrom}
	} else if off("trail") {
		next.Trail = nil
	}
	if in.BreakEven != nil {
		next.BreakEven = *in.BreakEven
	} else if off("break_even") || len(next.Targets) == 0 {
		next.BreakEven = false
	}
	req.ExitPlan = next
	p, err := a.d.Paper.SetExits(ctx, a.userID, symbol, req) // a dry run: checked and worked out, stored nowhere
	if errors.Is(err, paper.ErrPositionChanged) || errors.Is(err, paper.ErrNoPosition) {
		return "", errors.New("the position changed a moment ago; read get_portfolio again")
	}
	if err != nil {
		return "", deskErr("The exits", err)
	}
	i := slices.IndexFunc(p.Positions, func(x paper.Position) bool { return x.Symbol == symbol })
	if i < 0 {
		return "", errors.New("the position changed a moment ago; read get_portfolio again")
	}
	after := p.Positions[i]
	if after.Exits != nil { // the tap sets the prices shown, not multiples of a stop that may have moved since
		next.Targets = nil
		for _, t := range after.Exits.Targets {
			next.Targets = append(next.Targets, paper.ExitTarget{Price: t.Price, SharePct: t.SharePct})
		}
	}
	card := exitsCard{Symbol: symbol, Side: posSide(pos.Qty), Qty: pos.Qty, MarkPrice: after.MarkPrice, AvgPrice: pos.AvgPrice, Plan: next, Set: set, Rationale: in.Rationale,
		Current: exitLevels{levels{pos.StopLoss, pos.TakeProfit}, pos.Exits}, After: exitLevels{levels{after.StopLoss, after.TakeProfit}, after.Exits}}
	a.card = &Card{Type: "exits", Data: card}
	var chip []string
	if after.StopLoss != nil {
		chip = append(chip, "stop "+usd(*after.StopLoss))
	}
	if n := len(next.Targets); n > 0 {
		chip = append(chip, plural(n, "target"))
	}
	if next.Trail != nil {
		chip = append(chip, "trailing")
	}
	a.summary = fmt.Sprintf("Paper exits for %s · %s", symbol, cmp.Or(strings.Join(chip, " · "), "none left"))
	return toJSON(map[string]any{"status": notChanged, "account": "paper", "before": card.Current, "afterTap": card.After, "markPrice": sig(card.MarkPrice)})
}

func (a *agentRun) proposeClose(ctx context.Context, input json.RawMessage) (string, error) {
	var in struct {
		Symbol, Rationale string
		Pct               float64
	}
	if err := json.Unmarshal(input, &in); err != nil {
		return "", fmt.Errorf("invalid input: %v", err)
	}
	symbol, err := lookup(in.Symbol)
	if err != nil {
		return "", err
	}
	if in.Rationale, err = rationale(in.Rationale); err != nil {
		return "", err
	}
	if !(in.Pct > 0 && in.Pct <= 100) {
		return "", errors.New("pct must be more than 0 and at most 100")
	}
	p, pos, err := a.paperPosition(ctx, symbol)
	if err != nil {
		return "", err
	}
	qty := pos.Qty * in.Pct / 100
	price := paper.FillPrice(pos.MarkPrice, qty < 0) // selling a long, buying a short back
	worth := math.Abs(qty) * pos.MarkPrice
	if in.Pct < 100 && worth < 1 {
		return "", errors.New("that part is worth less than $1; close more of it, or all of it")
	}
	card := closeCard{ProposalID: uuid.NewV4().String(), Symbol: symbol, Side: posSide(pos.Qty), Qty: pos.Qty, Pct: in.Pct, MarkPrice: pos.MarkPrice, Value: round2(worth),
		Pnl: round2(paper.BookAt(pos.Qty, pos.AvgPrice, -qty, price, p.FeeRateOn(symbol)).Realized), Rationale: in.Rationale, Status: "open"}
	a.card = &Card{Type: "close", Data: card}
	a.summary = fmt.Sprintf("Close %g%% of paper %s · %s", in.Pct, symbol, usd(worth))
	return toJSON(map[string]any{"status": notChanged, "account": "paper", "closesUsd": card.Value, "estimatedPnl": card.Pnl, "leftUsd": round2(math.Abs(pos.Qty)*pos.MarkPrice - worth)})
}

func (a *agentRun) proposeWatch(ctx context.Context, input json.RawMessage) (string, error) {
	var in struct {
		Symbol, List string
		Note         *string
		Target       *float64
	}
	if err := json.Unmarshal(input, &in); err != nil {
		return "", fmt.Errorf("invalid input: %v", err)
	}
	symbol, err := lookup(in.Symbol)
	if err != nil {
		return "", err
	}
	if in.Note != nil {
		if in.Note = new(strings.TrimSpace(*in.Note)); utf8.RuneCountInString(*in.Note) > 200 {
			return "", errors.New("note must be at most 200 characters")
		}
	}
	if in.Target != nil && !(*in.Target > 0 && *in.Target <= 1e12) {
		return "", errors.New("target must be a price above 0")
	}
	lists, err := today.New(a.d).Watchlists(ctx, a.userID)
	if err != nil {
		return "", deskErr("The watchlists", err)
	}
	info, _ := market.Lookup(symbol)
	card := watchCard{ListID: "default", ListName: "Watchlist", Symbol: symbol, Name: info.Name, Note: in.Note, Target: in.Target, Currency: today.CurrencyOf(info)}
	in.List = strings.TrimSpace(in.List)
	at := 0
	if in.List != "" {
		at = slices.IndexFunc(lists, func(l today.Watchlist) bool { return strings.EqualFold(l.Name, in.List) })
	}
	if at < 0 || in.List != "" && len(lists) == 0 {
		names := []string{}
		for _, l := range lists {
			names = append(names, l.Name)
		}
		return "", fmt.Errorf("there is no list called %q; the user has: %s", clip(in.List, 60), cmp.Or(strings.Join(names, ", "), "none yet (leave list out to start one)"))
	}
	if len(lists) > 0 {
		l := lists[at]
		card.ListID, card.ListName = l.ID, l.Name
		i := slices.IndexFunc(l.Items, func(i today.WatchItem) bool { return i.Symbol == symbol })
		if card.Listed = i >= 0; card.Listed {
			was := l.Items[i]
			card.Was = today.WatchSeen{Listed: true, Note: was.Note, Target: was.Target}
			if (in.Note == nil || *in.Note == was.Note) && (in.Target == nil || was.Target != nil && *in.Target == *was.Target) {
				a.summary = symbol + " is already watched"
				return fmt.Sprintf("%s is on that list already with the same note and target. No card was shown.", symbol), nil
			}
		}
	}
	a.card = &Card{Type: "watch", Data: card}
	a.summary = map[bool]string{true: "Change ", false: "Watch "}[card.Listed] + symbol
	return toJSON(map[string]any{"status": notChanged, "alreadyOnTheList": card.Listed})
}

func (a *agentRun) proposeRule(ctx context.Context, input json.RawMessage) (string, error) {
	var in struct {
		Rule            plan.Key
		Mode, Rationale string
		Unit            string
		Value           *float64
		Losses          int
	}
	if err := json.Unmarshal(input, &in); err != nil {
		return "", fmt.Errorf("invalid input: %v", err)
	}
	var err error
	if in.Rationale, err = rationale(in.Rationale); err != nil {
		return "", err
	}
	at := slices.Index(plan.Keys, in.Rule)
	if at < 0 {
		return "", errors.New("unknown rule")
	}
	if a.d.Plan == nil {
		return "", errors.New("the user's rules are unavailable right now")
	}
	rules, err := a.d.Plan.Rules(ctx, a.userID)
	if err != nil {
		return "", deskErr("The user's rules", err)
	}
	var next *plan.Rule
	if in.Mode != plan.Off {
		r := plan.Suggested()[at] // what is left out keeps the rule's own value, or the page's suggestion
		if i := slices.IndexFunc(rules, func(x plan.Rule) bool { return x.Key == in.Rule }); i >= 0 {
			r = rules[i]
		}
		if in.Unit != "" && in.Unit != r.Unit && in.Value == nil {
			return "", errors.New("give value with a new unit")
		}
		r.Mode, r.Unit, r.Losses = cmp.Or(in.Mode, r.Mode), cmp.Or(in.Unit, r.Unit), cmp.Or(in.Losses, r.Losses)
		if in.Value != nil {
			r.Value = *in.Value
		}
		next = &r
	}
	c, err := a.d.Plan.Preview(ctx, a.userID, in.Rule, next)
	if err != nil {
		return "", deskErr("The rule", err)
	}
	if c.Same {
		a.summary = "Nothing to change"
		return "That rule is like this already, or will be from the user's next day. No card was shown.", nil
	}
	card := ruleCard{Key: in.Rule, Current: c.Now, Asked: c.Wish, Proposed: c.Next, WaitsTo: c.From, Rationale: in.Rationale}
	a.card = &Card{Type: "rule", Data: card}
	out := map[string]any{"status": notChanged, "now": "off", "afterTap": "off", "countsFrom": "the moment they tap"}
	if c.Now != nil {
		out["now"] = viewRule(*c.Now)
	}
	if c.Next != nil {
		out["afterTap"] = viewRule(*c.Next)
	}
	a.summary = "Rule change: " + string(in.Rule)
	if c.From != nil {
		out["countsFrom"] = c.From
		out["why"] = "It loosens a limit the user committed to, so it waits for their next day; until then the old rule stands."
		a.summary += " · from tomorrow"
	}
	return toJSON(out)
}

// maxNote is the journal's own limit on a note's text.
const maxNote = 4000

func (a *agentRun) proposeNote(ctx context.Context, input json.RawMessage) (string, error) {
	var in struct {
		TradeID      string `json:"trade_id"`
		Text         string
		Setup        *string
		Invalidation *string
		Rating       *string
		Feeling      *string
		Mistakes     []string
	}
	if err := json.Unmarshal(input, &in); err != nil {
		return "", fmt.Errorf("invalid input: %v", err)
	}
	if a.book == nil {
		return "", errors.New("the journal is unavailable right now")
	}
	account := journal.Paper
	if strings.HasPrefix(in.TradeID, "r_") {
		account = journal.Real
	}
	trades, err := a.book.Trades(ctx, a.userID, journal.Filter{Account: account})
	if err != nil {
		return "", deskErr("The journal", err)
	}
	i := slices.IndexFunc(trades, func(t journal.Trade) bool { return t.ID == in.TradeID })
	if i < 0 {
		return "", errors.New("no trade of the user has that id; read get_journal, view trades, and use an id from it")
	}
	t := trades[i]
	was := journal.Note{}
	if t.Note != nil {
		was = *t.Note
	}
	card := noteCard{TradeID: t.ID, Account: t.Account, Symbol: clip(t.Symbol, 24), Side: t.Side, OpenedAt: t.OpenedAt, Before: map[string]any{}, Patch: map[string]any{}}
	if t.Status == "closed" {
		card.Pnl = new(round2(t.Pnl))
	}
	if card.Added = strings.TrimSpace(in.Text); card.Added != "" {
		if utf8.RuneCountInString(card.Added) > 1500 {
			return "", errors.New("text must be at most 1500 characters")
		}
		whole := strings.TrimSpace(was.Text + "\n\n" + card.Added)
		if utf8.RuneCountInString(whole) > maxNote {
			return "", fmt.Errorf("that note is nearly full: a note holds %d characters", maxNote)
		}
		card.Before["text"], card.Patch["text"] = was.Text, whole
	}
	for _, f := range []struct {
		name string
		was  string
		to   *string
	}{{"setup", was.Setup, in.Setup}, {"invalidation", was.Invalidation, in.Invalidation}, {"rating", was.Rating, in.Rating}, {"feeling", was.Feeling, in.Feeling}} {
		if f.to != nil && strings.TrimSpace(*f.to) != f.was {
			card.Before[f.name], card.Patch[f.name] = f.was, strings.TrimSpace(*f.to)
		}
	}
	if in.Mistakes != nil {
		slices.Sort(in.Mistakes) // as the journal keeps them
		in.Mistakes = slices.Compact(in.Mistakes)
		card.Before["mistakes"], card.Patch["mistakes"] = append([]string{}, was.Mistakes...), in.Mistakes
	}
	if len(card.Patch) == 0 {
		return "", errors.New("nothing to write: give text, setup, invalidation, rating, feeling or mistakes")
	}
	body, err := json.Marshal(card.Patch)
	if err != nil {
		return "", err
	}
	if err := journal.CheckNote(body); err != nil {
		var bad *app.BadRequest
		if errors.As(err, &bad) {
			return "", errors.New(bad.Msg)
		}
		return "", err
	}
	a.card = &Card{Type: "journal_note", Data: card}
	a.summary = fmt.Sprintf("Note on %s %s %s", t.Account, card.Symbol, t.Side)
	return toJSON(map[string]any{"status": notChanged, "account": t.Account, "trade": t.ID})
}
