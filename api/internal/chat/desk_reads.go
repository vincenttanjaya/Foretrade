package chat

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/vincenttanjaya/Foretrade/api/internal/app"
	"github.com/vincenttanjaya/Foretrade/api/internal/calendar"
	"github.com/vincenttanjaya/Foretrade/api/internal/hold"
	"github.com/vincenttanjaya/Foretrade/api/internal/journal"
	"github.com/vincenttanjaya/Foretrade/api/internal/live"
	"github.com/vincenttanjaya/Foretrade/api/internal/llm"
	"github.com/vincenttanjaya/Foretrade/api/internal/market"
	"github.com/vincenttanjaya/Foretrade/api/internal/paper"
	"github.com/vincenttanjaya/Foretrade/api/internal/plan"
	"github.com/vincenttanjaya/Foretrade/api/internal/realrules"
	"github.com/vincenttanjaya/Foretrade/api/internal/today"
	"github.com/vincenttanjaya/Foretrade/api/internal/value"
)

// deskReads read what the rest of Foretrade already measures for the user:
// holding a position, their rules, what needs them, their real accounts, the
// journal, the calendar and the value screen. They change nothing. Each result
// is short, and an unknown figure is null or says "unknown", never zero.
func (a *agentRun) deskReads() []llm.Tool {
	obj := func(kind, desc string) map[string]any { return map[string]any{"type": kind, "description": desc} }
	pick := func(desc string, of ...string) map[string]any {
		return map[string]any{"type": "string", "enum": of, "description": desc}
	}
	ticker := obj("string", "Ticker, e.g. NVDA.")
	return []llm.Tool{
		{
			Name: "check_hold",
			Description: "Can a leveraged position be held? For 'can I hold NVDA 20x for two months?', 'what leverage survives?' or a plan to be right in weeks. " +
				"Measured on every past start in the stock's own daily history: the share liquidated at that leverage with its 95% range, the leverage that outlasted 90/95/99% of them, what funding costs, " +
				"and the same money put on in safer ways (options). US stocks and universe instruments. The user sees a card that opens the full plan and can fill in the paper ticket. Nothing is placed.",
			Schema: schema(map[string]any{
				"symbol":   ticker,
				"side":     pick("Default long.", "long", "short"),
				"days":     map[string]any{"type": "integer", "minimum": 1, "maximum": 365, "description": "How long it must be held. Default 60."},
				"leverage": map[string]any{"type": "integer", "minimum": 1, "maximum": 200, "description": "The leverage setting asked about. Default 20."},
				"money":    obj("number", "USD that may be lost on the idea. Default 1000."),
				"exposure": obj("number", "Position value in USD, when the user named one. Default: all the money carries at that leverage."),
				"mode":     pick("Default isolated.", "isolated", "cross"),
				"target":   obj("number", "The price that proves the idea right, when the user gave one."),
				"wrong":    obj("number", "The price that proves it wrong, when the user gave one."),
			}, "symbol"),
			Run: a.checkHold,
		},
		{
			Name: "size_position",
			Description: "How big a position may be so that a stop loses a set share of the account: size, margin, loss at the stop with costs, and whether liquidation comes first. " +
				"Uses the paper account unless equity is given. Without a stop it returns stops at 1 to 3 average daily moves instead of a size.",
			Schema: schema(map[string]any{
				"symbol":    ticker,
				"side":      pick("Required.", "long", "short"),
				"stop_loss": obj("number", "Stop price in USD."),
				"risk_pct":  obj("number", "% of equity lost at the stop. Default: the user's own rule, else 1."),
				"entry":     obj("number", "Entry price. Default: the live price."),
				"leverage":  map[string]any{"type": "integer", "minimum": 1, "maximum": 125},
				"equity":    obj("number", "Another account's equity in USD, e.g. the user's real one."),
			}, "symbol", "side"),
			Run: a.sizePosition,
		},
		{
			Name: "get_my_desk",
			Description: "The user's own desk, one view at a time. attention: what needs them now, what happened in the last day and what is coming, real and paper. " +
				"real_positions: what they really hold on an exchange (read-only: Foretrade cannot trade there). rules: their trading rules, today's and this week's loss against the limits. " +
				"calendar: earnings, Fed days and data, for symbol or for what they hold and watch. watchlists: the lists with notes and targets.",
			Schema: schema(map[string]any{
				"view":   pick("Which part.", "attention", "real_positions", "rules", "calendar", "watchlists"),
				"symbol": obj("string", "calendar only: one ticker."),
				"days":   map[string]any{"type": "integer", "minimum": 1, "maximum": 90, "description": "calendar only: how far ahead. Default 14."},
			}, "view"),
			Run: a.myDesk,
		},
		{
			Name: "get_journal",
			Description: "The user's own results, as whole trades. week: 'how am I doing this week?', against the week before. stats: win rate, average win and loss, drawdown and habits over a period, and howSure: the chance they gave a trade before it against how often it worked. " +
				"trades: single round trips with their notes and the id propose_note needs. exits: 'was it the stock or the leverage?', 'do I sell too early?': what the price did 20 trading days after each closed trade, as verdicts. early true means under 20 trades: too few to judge, so say so. Paper and real are separate accounts: never add them up.",
			Schema: schema(map[string]any{
				"view":      pick("Which part.", "week", "stats", "trades", "exits"),
				"account":   pick("Default paper.", "paper", "real"),
				"weeks_ago": map[string]any{"type": "integer", "minimum": 0, "maximum": 52, "description": "week only: 0 is this week."},
				"days":      map[string]any{"type": "integer", "minimum": 1, "maximum": 3650, "description": "stats, trades and exits: only trades closed in the last days."},
				"symbol":    obj("string", "stats, trades and exits: one ticker."),
				"limit":     map[string]any{"type": "integer", "minimum": 1, "maximum": 20, "description": "trades only. Default 8."},
			}, "view"),
			Run: a.readJournal,
		},
		{
			Name: "get_value",
			Description: "Good companies at a low price, from their published accounts. Without symbol: 'is anything cheap?', the ranked ideas with what fits and what warns. " +
				"With symbol: one company's checks (business, price, pressure), the case against it and its key figures. A screen, not a forecast: say what 'tested' says.",
			Schema: schema(map[string]any{
				"symbol": obj("string", "One company's ticker."),
				"region": pick("List only.", "us", "asia"),
				"perp":   map[string]any{"type": "boolean", "description": "List only: true for companies that trade as a perpetual."},
				"limit":  map[string]any{"type": "integer", "minimum": 1, "maximum": 10, "description": "List only. Default 5."},
			}),
			Run: a.readValue,
		},
	}
}

// deskLabel is the chip shown while a desk tool runs.
func deskLabel(name string, input json.RawMessage) string {
	var in struct{ Symbol, View, Account, Rule string }
	_ = json.Unmarshal(input, &in)
	of := func(with, without string) string {
		if s := clip(strings.ToUpper(strings.TrimSpace(in.Symbol)), 24); s != "" {
			return with + " " + s
		}
		return without
	}
	switch name {
	case "check_hold":
		return of("Testing the hold on", "Testing the hold")
	case "size_position":
		return of("Sizing", "Sizing a position")
	case "get_my_desk":
		return cmp.Or(map[string]string{"attention": "Checking what needs you", "real_positions": "Reading your real positions", "rules": "Reading your rules",
			"calendar": "Checking the calendar", "watchlists": "Reading your watchlists"}[in.View], "Reading your desk")
	case "get_journal":
		if in.Account == journal.Real {
			return "Reading your real trades"
		}
		return "Reading your paper journal"
	case "get_value":
		return of("Reading the accounts of", "Looking for good companies that are cheap")
	case "propose_exits":
		return of("Drafting exits for", "Drafting exits")
	case "propose_close":
		return of("Drafting a close of", "Drafting a close")
	case "propose_watch":
		return of("Drafting a watchlist entry for", "Drafting a watchlist entry")
	case "propose_rule":
		return "Drafting a rule change"
	case "propose_note":
		return "Drafting a journal note"
	}
	return name
}

// deskErr is toolErr for the desk's packages: what they say about a wrong
// input reaches the model, anything else stays in the log.
func deskErr(what string, err error) error {
	var rule *plan.BadRequest
	switch {
	case errors.As(err, &rule):
		return errors.New(rule.Msg)
	case errors.Is(err, app.ErrNotFound):
		return fmt.Errorf("%s: nothing is known about that", what)
	case errors.Is(err, market.ErrUpstream):
		slog.Warn("chat tool", "what", what, "err", err)
		return fmt.Errorf("%s: the data source is down right now, so this is unknown. Say so; do not guess", what)
	}
	return ruleErr(err)
}

// sig rounds to six significant digits: enough for any price, short for the prompt.
func sig(x float64) float64 {
	if x == 0 || math.IsNaN(x) || math.IsInf(x, 0) {
		return 0
	}
	p := math.Pow(10, 5-math.Floor(math.Log10(math.Abs(x))))
	return math.Round(x*p) / p
}

func sigP(x *float64) *float64 {
	if x == nil {
		return nil
	}
	return new(sig(*x))
}

func round2P(x *float64) *float64 {
	if x == nil {
		return nil
	}
	return new(round2(*x))
}

type holdOption struct {
	Key          string   `json:"key"`
	What         string   `json:"what"`
	PositionUSD  float64  `json:"positionUsd"`
	EffectiveLev float64  `json:"effectiveLeverage"`
	Liquidation  *float64 `json:"liquidationPrice"` // null: no price gets there
	Stop         *float64 `json:"stop,omitempty"`
	StopLoss     *float64 `json:"lossAtStopUsd,omitempty"`
	CostUSD      float64  `json:"costUsd"`
	AtTarget     *float64 `json:"profitAtTargetUsd,omitempty"`
	SurvivedPct  float64  `json:"survivedPct"`
	Range        string   `json:"survivedRange95"`
	WonPct       float64  `json:"endedInProfitPct"`
	MedianUSD    float64  `json:"medianUsd"`
}

var holdOptions = map[string]string{
	"all_in": "everything at the leverage asked for", "yours": "the position asked for", "lower": "lower leverage, sized to outlast 95% of past starts",
	"staged": "bought in steps on the way down", "stop": "larger, with a stop where the idea is wrong", "one": "no leverage",
}

// holdCard is the "hold_plan" card: the answer, and links that open the plan or
// fill in the paper ticket. Neither places anything.
type holdCard struct {
	Symbol        string      `json:"symbol"`
	Side          string      `json:"side"`
	Days          int         `json:"days"`
	Money         float64     `json:"money"`
	Leverage      int         `json:"leverage"`
	Exposure      *float64    `json:"exposure"` // null: all the money carries at Leverage
	Mode          string      `json:"mode"`
	Target        *float64    `json:"target"`
	Wrong         *float64    `json:"wrong"`
	Price         float64     `json:"price"`
	PriceLive     bool        `json:"priceLive"`
	Answer        string      `json:"answer"`
	Known         bool        `json:"known"` // false: too little history, so the three figures below mean nothing
	LiquidatedPct float64     `json:"liquidatedPct"`
	LowPct        float64     `json:"lowPct"`
	HighPct       float64     `json:"highPct"`
	Separate      int         `json:"separate"`
	Thin          bool        `json:"thin"`
	SafeLeverage  *float64    `json:"safeLeverage"` // outlasted 95% of the past starts
	Ticket        *holdTicket `json:"ticket"`       // null when it doesn't trade here
}

type holdTicket struct {
	Notional float64  `json:"notional"`
	Leverage int      `json:"leverage"`
	Stop     *float64 `json:"stop"`
	Take     *float64 `json:"take"`
}

func (a *agentRun) checkHold(ctx context.Context, input json.RawMessage) (string, error) {
	var in struct {
		Symbol, Side, Mode             string
		Days, Leverage                 int
		Money, Exposure, Target, Wrong float64
	}
	if err := json.Unmarshal(input, &in); err != nil {
		return "", fmt.Errorf("invalid input: %v", err)
	}
	if strings.TrimSpace(in.Symbol) == "" {
		return "", errors.New("symbol is required")
	}
	var assumed []string
	for _, x := range []struct {
		missing bool
		is      string
	}{{in.Days == 0, "60 days"}, {in.Money == 0, "$1,000 at risk"}, {in.Leverage == 0, "20× leverage, or the contract's cap"}, {in.Side == "", "long"}} {
		if x.missing {
			assumed = append(assumed, x.is)
		}
	}
	p, err := hold.Of(a.d).Plan(ctx, hold.Ask{Symbol: in.Symbol, Side: in.Side, Days: in.Days, Money: in.Money, Exposure: in.Exposure, Leverage: in.Leverage,
		Mode: in.Mode, Target: in.Target, Wrong: in.Wrong}, hold.Terms{})
	if err != nil {
		return "", deskErr("Holding "+clip(in.Symbol, 20), err)
	}
	g := p.All
	if p.Basis == "down" {
		g = p.Down
	}
	known := len(p.Collateral) > 0
	card := holdCard{Symbol: p.Symbol, Side: p.Side, Days: p.Days, Money: p.Setup.Money, Leverage: p.Setup.Leverage, Mode: p.Setup.Mode, Target: p.Target,
		Price: p.Price, PriceLive: p.PriceLive, Answer: p.Answer[0], Known: known, Separate: g.Separate, Thin: g.Thin}
	if in.Exposure > 0 {
		card.Exposure = &in.Exposure
	}
	if in.Wrong > 0 {
		card.Wrong = &in.Wrong
	}
	out := map[string]any{
		"measured": "Past starts of the stock's own daily prices, not a forecast. A share is of past starts; it is not a probability of what comes next.",
		"symbol":   p.Symbol, "side": p.Side, "days": p.Days, "price": sig(p.Price), "priceIsLive": p.PriceLive,
		"belowHighPct": round2(p.DownNowPct), "answer": p.Answer, "assumedInputs": assumed,
		"sample": map[string]any{"starts": g.N, "separateHolds": g.Separate, "tooFewToTrust": g.Thin, "from": p.History.From, "to": p.History.To,
			"onlyStartsBelowHighPct": map[bool]any{true: p.DownPct, false: nil}[p.Basis == "down"]},
		"terms":   map[string]any{"venue": p.Terms.Venue, "maxLeverage": p.Terms.MaxLeverage, "estimated": !p.TermsListed},
		"funding": map[string]any{"averageUsd": round2(p.Cost.Average), "atTheHighRateUsd": round2(p.Cost.High), "feesUsd": round2(p.Cost.Fees), "breakEvenMovePct": round2(p.Cost.BreakEvenPct), "estimated": p.Funding.Assumed},
		"card":    "The user sees a card that opens the full plan and can fill in the paper ticket. Nothing was placed.",
	}
	if known {
		now := p.Setup.Now
		card.LiquidatedPct, card.LowPct, card.HighPct = round2(now.LiquidatedPct), round2(now.LowPct), round2(now.HighPct)
		out["asked"] = map[string]any{"positionUsd": round2(p.Setup.Exposure), "leverage": p.Setup.Leverage, "mode": p.Setup.Mode, "effectiveLeverage": round2(p.Setup.Effective),
			"liquidatedPct": card.LiquidatedPct, "range95": span(now.LowPct, now.HighPct), "ofThoseWouldHaveWonPct": round2P(now.WonLaterPct)}
		var needs []map[string]any
		for _, n := range p.Collateral {
			needs = append(needs, map[string]any{"outlastedPct": n.SurvivedPct, "atLeverage": n.Leverage})
			if n.SurvivedPct == 95 {
				card.SafeLeverage = new(n.Leverage)
			}
		}
		out["leverageThatOutlasted"] = needs
		var rungs []map[string]any
		for _, r := range g.Rungs {
			if slices.Contains([]float64{1, 2, 3, 5, 10, 20, 50}, r.Leverage) {
				rungs = append(rungs, map[string]any{"leverage": r.Leverage, "liquidatedPct": round2(r.LiquidatedPct), "range95": span(r.LowPct, r.HighPct)})
			}
		}
		out["byLeverage"] = rungs
		out["wrongPrice"] = map[string]any{"price": sig(p.Wrong), "assumed": p.WrongAssumed}
	}
	var options []holdOption
	for _, o := range p.Options {
		options = append(options, holdOption{o.Key, holdOptions[o.Key], round2(o.Notional), round2(o.Effective), sigP(o.Liquidation), sigP(o.Stop), round2P(o.StopLossUSD),
			round2(o.CostUSD), round2P(o.AtTarget), round2(o.Past.SurvivedPct), span(o.Past.LowPct, o.Past.HighPct), round2(o.Past.WonPct), round2(o.Past.MedianUSD)})
		if o.Key == "lower" && p.Tradable && known {
			card.Ticket = &holdTicket{math.Floor(o.Notional*100) / 100, min(o.Leverage, p.Terms.MaxLeverage), sigP(cmp.Or(o.Stop, o.Liquidation)), sigP(p.Target)}
		}
	}
	out["options"] = options
	a.card = &Card{Type: "hold_plan", Data: card}
	a.summary = fmt.Sprintf("%s · %d days · too little history", p.Symbol, p.Days)
	if known {
		a.summary = fmt.Sprintf("%s at %g× · %.0f%% of past %d-day holds liquidated", p.Symbol, round2(p.Setup.Effective), p.Setup.Now.LiquidatedPct, p.Days)
	}
	return toJSON(out)
}

func span(low, high float64) string { return fmt.Sprintf("%.0f%% to %.0f%%", low, high) }

func (a *agentRun) sizePosition(ctx context.Context, input json.RawMessage) (string, error) {
	var in struct {
		Symbol, Side string
		Stop         *float64 `json:"stop_loss"`
		Risk         *float64 `json:"risk_pct"`
		Entry        *float64
		Leverage     int
		Equity       *float64
	}
	if err := json.Unmarshal(input, &in); err != nil {
		return "", fmt.Errorf("invalid input: %v", err)
	}
	symbol, err := lookup(in.Symbol)
	if err != nil {
		return "", err
	}
	side, ok := map[string]string{"long": "buy", "short": "sell"}[in.Side]
	if !ok {
		return "", errors.New("side must be long or short")
	}
	if a.d.Plan == nil {
		return "", errors.New("position sizing is unavailable right now")
	}
	risk, from, err := a.d.Plan.RiskFor(ctx, a.userID, in.Risk)
	if err != nil {
		return "", deskErr("The user's rules", err)
	}
	ans, err := a.d.Plan.SizeOrder(ctx, a.userID, plan.SizeRequest{Symbol: symbol, Side: side, RiskPct: risk, Entry: in.Entry, StopLoss: in.Stop, Leverage: in.Leverage, Equity: in.Equity, Margin: "isolated"})
	if err != nil {
		return "", deskErr("The size", err)
	}
	out := map[string]any{"symbol": symbol, "side": in.Side, "account": map[bool]string{true: "paper", false: "the equity you gave, not the paper account; isolated margin and a 0.05% fee assumed"}[in.Equity == nil],
		"equity": round2(ans.Equity), "entry": sig(ans.Entry), "riskPct": risk, "riskFrom": from}
	if ans.Range != nil {
		out["averageDailyMovePct"] = round2(ans.Range.Pct)
	} else {
		out["averageDailyMovePct"] = "unknown: the daily prices could not be read"
	}
	if z := ans.Size; z != nil {
		out["size"] = map[string]any{"qty": sig(z.Qty), "positionUsd": round2(z.Notional), "lossAtStopUsd": round2(z.RiskUsd), "ofThatCostsUsd": round2(z.Costs), "stopAwayPct": round2(z.StopPct),
			"leverage": z.Leverage, "marginUsd": round2(z.Margin), "fits": z.Fits, "liquidatedBeforeStop": z.Liquidated, "liquidationEstimate": sigP(z.Liquidation), "warning": z.Warning}
		a.summary = fmt.Sprintf("%s %s · %s position risks %s", symbol, in.Side, usd(z.Notional), usd(z.RiskUsd))
	} else {
		var stops []map[string]any
		for _, x := range ans.Stops {
			stops = append(stops, map[string]any{"dailyMoves": x.Ranges, "price": sig(x.Price), "awayPct": round2(x.Pct)})
		}
		out["size"], out["stopsToPickFrom"] = "unknown without a stop", stops
		a.summary = symbol + " · pick a stop first"
	}
	return toJSON(out)
}

func (a *agentRun) myDesk(ctx context.Context, input json.RawMessage) (string, error) {
	var in struct {
		View, Symbol string
		Days         int
	}
	if err := json.Unmarshal(input, &in); err != nil {
		return "", fmt.Errorf("invalid input: %v", err)
	}
	switch in.View {
	case "attention":
		return a.attention(ctx)
	case "real_positions":
		return a.realPositions(ctx)
	case "rules":
		return a.myRules(ctx)
	case "calendar":
		return a.whatsComing(ctx, in.Symbol, cmp.Or(in.Days, 14))
	case "watchlists":
		return a.watchlists(ctx)
	}
	return "", errors.New("view must be attention, real_positions, rules, calendar or watchlists")
}

func (a *agentRun) attention(ctx context.Context) (string, error) {
	all, err := today.New(a.d).All(ctx, a.userID)
	if err != nil {
		return "", deskErr("What needs the user", err)
	}
	type item struct {
		Level   string     `json:"level"`
		Account string     `json:"account,omitempty"`
		Symbol  string     `json:"symbol,omitempty"`
		Text    string     `json:"text"`
		Value   string     `json:"value,omitempty"`
		At      *time.Time `json:"at,omitempty"`
	}
	type section struct {
		Items   []item   `json:"items"`
		More    int      `json:"more,omitempty"`
		Checked []string `json:"checked"`
		Unread  []string `json:"couldNotBeRead,omitempty"`
		Notes   []string `json:"notes,omitempty"`
	}
	out, now, unread, cut := map[string]any{}, 0, 0, false
	for _, s := range all {
		if s.Key == today.Ideas {
			continue // get_value has them with their case
		}
		x := section{Items: []item{}, More: s.More, Checked: s.Checked, Unread: s.Skipped}
		for _, i := range s.Items {
			text := i.Text
			if i.Detail != "" {
				text += " " + i.Detail
			}
			if i.Quotes() {
				text = readText(text, 300, &cut)
			} else {
				text = clip(text, 300)
			}
			x.Items = append(x.Items, item{i.Level, i.Account, i.Symbol, text, i.Value, i.At})
		}
		for _, n := range s.Notes {
			x.Notes = append(x.Notes, clip(n.Text, 200))
		}
		if s.Key == today.Now {
			now = len(s.Items) + s.More
		}
		unread += len(s.Skipped)
		out[s.Key] = x
	}
	out["reading"] = "account real is the user's own money on an exchange, paper is practice. couldNotBeRead names sources that are down: say what is not known, never that all is fine."
	a.summary = "Nothing needs you now"
	if now > 0 {
		a.summary = plural(now, "thing") + " to look at"
	}
	if unread > 0 {
		a.summary += " · " + plural(unread, "source") + " could not be read"
	}
	return toJSON(out)
}

const readOnlyReal = "REAL money on the user's own exchange. Foretrade only reads it: no tool or card can change it, so say what the user could do there themselves."

func (a *agentRun) realPositions(ctx context.Context) (string, error) {
	s, err := live.New(a.d).Snapshot(ctx, a.userID)
	if err != nil {
		return "", deskErr("The real accounts", err)
	}
	type position struct {
		Symbol      string   `json:"symbol"`
		Side        string   `json:"side"`
		Qty         float64  `json:"qty"`
		Entry       float64  `json:"entry"`
		Mark        *float64 `json:"mark"`
		MarkNote    string   `json:"priceNote,omitempty"`
		Notional    *float64 `json:"positionUsd"`
		Leverage    *float64 `json:"leverageSetting"`
		MarginMode  string   `json:"marginMode"`
		Pnl         *float64 `json:"unrealizedPnl"`
		Liquidation *float64 `json:"liquidationPrice"`
		LiqMove     *float64 `json:"liquidationMovePct"`
		LiqEstimate bool     `json:"liquidationIsEstimate"`
		LiqNote     string   `json:"liquidationNote,omitempty"`
		Stops       string   `json:"stop"` // set | none | unknown
		StopPrice   *float64 `json:"stopPrice"`
		Target      *float64 `json:"targetPrice"`
		FundingDay  *float64 `json:"fundingPerDay"`
		Partial     bool     `json:"sizeMayBeWrong,omitempty"`
	}
	type account struct {
		Account   string     `json:"account"`
		Name      string     `json:"name"`
		Venue     string     `json:"venue"`
		ReadAt    *time.Time `json:"readAt"`
		Problem   string     `json:"problem,omitempty"`
		Estimated bool       `json:"figuresAreEstimates"`
		Equity    *float64   `json:"equity"`
		Free      *float64   `json:"freeMargin"`
		Ratio     *float64   `json:"marginRatioPct"`
		Effective *float64   `json:"effectiveLeverage"`
		Pnl       *float64   `json:"unrealizedPnl"`
		Positions []position `json:"positions"`
		More      int        `json:"morePositions,omitempty"`
	}
	if len(s.Accounts) == 0 {
		a.summary = "No real account is connected"
		return "The user has connected no real account, so what they really hold is unknown. They can add one on the My trades page: a public PopDEX address, a Binance or Bitget key that can only read, a file of fills, or by hand. A key belongs on that page only, never in this chat.", nil
	}
	const most = 20
	cut, n, bad := false, 0, 0
	out := []account{}
	for _, x := range s.Accounts {
		y := account{Account: "real", Name: readText(x.Label, 60, &cut), Venue: x.Venue, ReadAt: x.SyncedAt, Problem: x.ProblemText(), Estimated: x.Estimated, Equity: round2P(x.Equity), Free: round2P(x.FreeMargin),
			Ratio: round2P(x.MarginRatioPct), Effective: round2P(x.EffectiveLeverage), Pnl: round2P(x.UnrealizedPnl), Positions: []position{}}
		if x.Problem != "" {
			bad++
		}
		n += len(x.Positions)
		for _, p := range x.Positions[:min(len(x.Positions), most)] {
			z := position{Symbol: clip(p.Symbol, 24), Side: p.Side, Qty: sig(p.Qty), Entry: sig(p.Entry), Mark: sigP(p.Mark), Notional: round2P(p.Notional), Leverage: p.Leverage, MarginMode: cmp.Or(p.MarginMode, "unknown"),
				Pnl: round2P(p.UnrealizedPnl), Liquidation: sigP(p.LiquidationPrice), LiqMove: round2P(p.LiquidationMovePct), LiqEstimate: p.LiquidationEstimated, Stops: p.Stops,
				FundingDay: round2P(p.FundingPerDay), Partial: p.Partial}
			if p.Stopped {
				z.MarkNote = live.OldPrice
			}
			if p.LiquidationPrice == nil {
				z.LiqNote = p.NoLiquidation()
			}
			if p.Stop != nil {
				z.StopPrice = new(sig(p.Stop.Price))
			}
			if p.Target != nil {
				z.Target = new(sig(p.Target.Price))
			}
			y.Positions = append(y.Positions, z)
		}
		y.More = max(len(x.Positions)-most, 0)
		out = append(out, y)
	}
	a.summary = "Real: " + plural(n, "open position")
	if bad > 0 {
		a.summary += " · " + plural(bad, "account") + " could not be read"
	}
	return toJSON(map[string]any{"real": readOnlyReal, "accounts": out,
		"reading": "null means unknown. A problem means the last read failed, so the figures are from readAt and may be old."})
}

// ruleView is one rule in words the model can repeat.
type ruleView struct {
	Rule   plan.Key `json:"rule"`
	Mode   string   `json:"mode"`
	Value  float64  `json:"value"`
	Unit   string   `json:"unit"`
	Losses int      `json:"losses,omitempty"`
}

var ruleUnits = map[plan.Key]string{plan.TotalLeverage: "x", plan.PositionLeverage: "x", plan.Positions: "positions", plan.EarningsGap: "hours", plan.CoolDown: "minutes",
	plan.RewardRisk: "reward for 1 of risk", plan.StopRequired: "none"}

func viewRule(r plan.Rule) ruleView {
	return ruleView{r.Key, r.Mode, r.Value, cmp.Or(ruleUnits[r.Key], r.Unit), r.Losses}
}

func (a *agentRun) myRules(ctx context.Context) (string, error) {
	if a.d.Plan == nil {
		return "", errors.New("the user's rules are unavailable right now")
	}
	s, err := a.d.Plan.Settings(ctx, a.userID)
	if err != nil {
		return "", deskErr("The user's rules", err)
	}
	rules, waiting, off := []ruleView{}, []map[string]any{}, []plan.Key{}
	for _, k := range plan.Keys {
		if i := slices.IndexFunc(s.Rules, func(r plan.Rule) bool { return r.Key == k }); i >= 0 {
			rules = append(rules, viewRule(s.Rules[i]))
		} else {
			off = append(off, k)
		}
	}
	for _, p := range s.Pending {
		w := map[string]any{"rule": p.Key, "from": p.At, "becomes": "off"}
		if p.Rule != nil {
			w["becomes"] = viewRule(*p.Rule)
		}
		waiting = append(waiting, w)
	}
	out := map[string]any{"account": "paper: on, off and now are about the paper account; realAccounts is each real account against the same rules, told and never enforced", "on": rules, "off": off, "waitsForTomorrow": waiting, "timeZone": cmp.Or(s.TimeZone, "UTC (none picked)"),
		"reading": "mode stop refuses an order that breaks the rule, remind only warns. Loosening a stop rule or a loss limit waits for the user's next day."}
	a.summary = plural(len(rules), "rule") + " on"
	if t, err := a.d.Plan.Today(ctx, a.userID); err != nil { // the rules still stand
		slog.Warn("chat tool: today against the rules", "err", err)
		out["now"] = "unknown: the paper account could not be read"
	} else {
		period := func(p plan.Period) map[string]any {
			return map[string]any{"pnl": round2P(p.Pnl), "pnlPct": round2P(p.PnlPct), "lossLimitUsd": round2P(p.LimitUsd), "limitHit": p.Hit}
		}
		out["now"] = map[string]any{"equity": round2(t.Equity), "today": period(t.Day), "week": period(t.Week), "openRiskUsd": round2(t.OpenRiskUsd), "openRiskPct": round2P(t.OpenRiskPct),
			"withoutStop": t.Unstopped, "totalLeverage": round2(t.Leverage), "positions": t.Positions, "losingStreak": t.LosingStreak, "coolDownUntil": t.CoolDownUntil}
		if t.Day.Hit || t.Week.Hit {
			a.summary += " · loss limit reached"
		}
	}
	switch r, err := realrules.New(a.d).Report(ctx, a.userID); {
	case err != nil:
		slog.Warn("chat tool: real accounts against the rules", "err", err)
		out["realAccounts"] = "unknown: the real accounts could not be checked"
	case len(r.Accounts) > 0:
		cut := false
		real := r.Told()
		for i := range real {
			if real[i].Name = readText(real[i].Name, 60, &cut); len(real[i].Broken) > 0 {
				a.summary += " · broken with real money"
			}
		}
		out["realAccounts"] = real
	}
	return toJSON(out)
}

// zone is the user's own day, for the week and the calendar; UTC until they pick one.
func (a *agentRun) zone(ctx context.Context) *time.Location {
	if a.d.Plan != nil {
		return a.d.Plan.Zone(ctx, a.userID)
	}
	return time.UTC
}

func (a *agentRun) whatsComing(ctx context.Context, symbol string, days int) (string, error) {
	if days < 1 || days > 90 {
		return "", errors.New("days must be from 1 to 90")
	}
	from := time.Now().In(a.zone(ctx))
	q := calendar.Query{From: from.Format(time.DateOnly), To: from.AddDate(0, 0, days).Format(time.DateOnly), Mine: true}
	if symbol = strings.TrimSpace(symbol); symbol != "" {
		s, err := lookup(symbol)
		if err != nil {
			return "", fmt.Errorf("the calendar knows no market called %q", clip(symbol, 20))
		}
		q.Symbols = []string{s}
	}
	c, err := calendar.Of(a.d).For(ctx, a.userID, q)
	if err != nil {
		return "", deskErr("The calendar", err)
	}
	type event struct {
		Day       string         `json:"day"`
		At        *time.Time     `json:"at,omitempty"`
		When      string         `json:"when,omitempty"`
		Title     string         `json:"title"`
		Symbol    string         `json:"symbol,omitempty"`
		Certainty string         `json:"certainty"`
		Window    string         `json:"estimatedWindow,omitempty"`
		Major     bool           `json:"movesTheWholeMarket,omitempty"`
		Moves     map[string]any `json:"pastMoves,omitempty"`
		Against   map[string]any `json:"liquidation,omitempty"`
	}
	view := func(e calendar.Event) event {
		x := event{Day: e.Day, When: e.When, Title: e.Title, Symbol: e.Symbol, Certainty: e.Certainty, Major: e.Major}
		if !e.At.IsZero() {
			x.At = &e.At
		}
		if e.From != "" && e.To != e.From {
			x.Window = e.From + " to " + e.To
		}
		if m := e.Moves; m != nil {
			x.Moves = map[string]any{"of": m.Of, "times": m.N, "medianPct": round2(m.MedianPct), "largestPct": round2(m.LargestPct)}
		}
		if l := e.Liquidation; l != nil {
			x.Against = map[string]any{"account": cmp.Or(l.Held, "none held: at the most leverage offered"), "side": l.Side, "leverage": round2(l.Leverage), "movePct": round2(l.Pct)}
		}
		return x
	}
	const most = 20
	events := []event{}
	for _, e := range c.Events {
		if e.Kind == calendar.Earnings || e.Major || symbol == "" { // one company's question needs no bank holidays
			events = append(events, view(e))
		}
	}
	more := max(len(events)-most, 0)
	events = events[:min(len(events), most)]
	reports := []map[string]any{}
	for _, r := range c.Reports[:min(len(c.Reports), most)] {
		x := map[string]any{"symbol": r.Symbol, "state": r.State, "why": clip(r.Why, 200)}
		if r.Event != nil {
			x["next"] = r.Event.Day
		}
		reports = append(reports, x)
	}
	missing := []string{}
	for _, g := range c.Missing[:min(len(c.Missing), 6)] {
		missing = append(missing, fmt.Sprintf("%s: dates known only to %s", g.Title, g.Last))
	}
	a.summary = plural(len(events)+more, "event") + fmt.Sprintf(" in %s", plural(days, "day"))
	return toJSON(map[string]any{"from": c.From, "to": c.To, "events": events, "more": more, "nextReports": reports, "notKnown": missing, "holding": c.Holding[:min(len(c.Holding), 40)],
		"reading": "certainty estimated means the date is a guess from past years: say 'expected around'. state unknown means nobody knows the date, not that there is no report."})
}

func (a *agentRun) watchlists(ctx context.Context) (string, error) {
	lists, err := today.New(a.d).Watchlists(ctx, a.userID)
	if err != nil {
		return "", deskErr("The watchlists", err)
	}
	type item struct {
		Symbol   string   `json:"symbol"`
		Note     string   `json:"note,omitempty"`
		Target   *float64 `json:"target,omitempty"`
		Currency string   `json:"currency,omitempty"`
	}
	type list struct {
		Name  string `json:"name"`
		Items []item `json:"items"`
	}
	// The limits of the page (10 lists of 40, notes of 200) would still fill a prompt.
	const most = 80
	cut, n := false, 0
	out := []list{}
	for _, l := range lists {
		x := list{Name: readText(l.Name, 60, &cut), Items: []item{}}
		for _, i := range l.Items {
			if n++; n > most {
				cut = true
				continue
			}
			y := item{Symbol: i.Symbol, Note: readText(i.Note, 120, &cut), Target: i.Target}
			if i.Target != nil {
				y.Currency = i.Currency
			}
			x.Items = append(x.Items, y)
		}
		out = append(out, x)
	}
	a.summary = plural(n, "market") + " watched"
	return toJSON(map[string]any{"lists": out, "truncated": cut, "reading": "Prices are not here: read them with the market tools."})
}

type journalTrade struct {
	ID       string     `json:"id"`
	Account  string     `json:"account"`
	Symbol   string     `json:"symbol"`
	Side     string     `json:"side"`
	Status   string     `json:"status"`
	Opened   time.Time  `json:"opened"`
	Closed   *time.Time `json:"closed,omitempty"`
	Entry    float64    `json:"entry"`
	Exit     *float64   `json:"exit,omitempty"`
	Notional float64    `json:"positionUsd"`
	Leverage *float64   `json:"leverage,omitempty"`
	Pnl      float64    `json:"pnl"`
	R        *float64   `json:"r,omitempty"`
	Stop     *float64   `json:"firstStop"`
	StopSeen bool       `json:"stopsRecorded"`
	Flags    []string   `json:"flags,omitempty"`
	Setup    string     `json:"setup,omitempty"`
	Rating   string     `json:"rating,omitempty"`
	Feeling  string     `json:"feeling,omitempty"`
	Mistakes []string   `json:"mistakes,omitempty"`
	Note     string     `json:"note,omitempty"`
	Sure     *int       `json:"saidChancePct,omitempty"` // before the result was known
	Missing  []string   `json:"missing,omitempty"`       // from its figures
}

func viewTrade(t journal.Trade, cut *bool) journalTrade {
	x := journalTrade{ID: t.ID, Account: t.Account, Symbol: clip(t.Symbol, 24), Side: t.Side, Status: t.Status, Opened: t.OpenedAt, Closed: t.ClosedAt, Entry: sig(t.Entry), Exit: sigP(t.Exit),
		Notional: round2(t.Notional), Leverage: t.Leverage, Pnl: round2(t.Pnl), R: round2P(t.R), Stop: sigP(t.Stop), StopSeen: t.StopsKnown, Flags: t.Flags, Missing: t.Missing()}
	if t.Sure != nil {
		x.Sure = &t.Sure.Pct
	}
	if n := t.Note; n != nil {
		x.Setup, x.Rating, x.Feeling, x.Mistakes = readText(n.Setup, 40, cut), n.Rating, n.Feeling, n.Mistakes
		x.Note = readText(strings.TrimSpace(n.Text+map[bool]string{true: "\nWrong if: " + n.Invalidation}[n.Invalidation != ""]), 300, cut)
	}
	return x
}

type journalSummary struct {
	Trades       int      `json:"trades"`
	Early        bool     `json:"early"` // under 20 trades
	Wins         int      `json:"wins"`
	Losses       int      `json:"losses"`
	WinRate      any      `json:"winRatePct"`
	Pnl          float64  `json:"pnl"`
	AvgWin       *float64 `json:"avgWin"`
	AvgLoss      *float64 `json:"avgLoss"`
	PerTrade     any      `json:"pnlPerTrade"`
	ProfitFactor *float64 `json:"profitFactor"`
	Drawdown     *float64 `json:"largestFallUsd"`
	Fees         float64  `json:"fees"`
	Funding      float64  `json:"funding"` // < 0 = paid
	WithoutBest  *float64 `json:"pnlWithoutBest"`
}

func viewSummary(s journal.Summary) journalSummary {
	ranged := func(r *journal.Range) any {
		if r == nil {
			return nil
		}
		out := map[string]any{"value": round2(r.Value), "range95": "too few trades for a range"}
		if r.Low != nil && r.High != nil {
			out["range95"] = []float64{round2(*r.Low), round2(*r.High)}
		}
		return out
	}
	out := journalSummary{Trades: s.Trades, Early: s.Early, Wins: s.Wins, Losses: s.Losses, WinRate: ranged(s.WinRate), Pnl: round2(s.Pnl), AvgWin: round2P(s.AvgWin), AvgLoss: round2P(s.AvgLoss),
		PerTrade: ranged(s.Expectancy), ProfitFactor: round2P(s.ProfitFactor), Fees: round2(s.Fees), Funding: round2(s.Funding), WithoutBest: round2P(s.PnlWithoutBest)}
	if s.Drawdown != nil {
		out.Drawdown = new(round2(s.Drawdown.Usd))
	}
	return out
}

func viewPatterns(ps []journal.Pattern) []map[string]any {
	out := []map[string]any{}
	for _, p := range ps {
		evidence := []string{}
		for _, e := range p.Evidence[:min(len(p.Evidence), 3)] {
			evidence = append(evidence, clip(e, 240))
		}
		out = append(out, map[string]any{"habit": p.Title, "verdict": p.Verdict, "evidence": evidence})
	}
	return out
}

func (a *agentRun) readJournal(ctx context.Context, input json.RawMessage) (string, error) {
	var in struct {
		View, Account, Symbol string
		WeeksAgo              int `json:"weeks_ago"`
		Days, Limit           int
	}
	if err := json.Unmarshal(input, &in); err != nil {
		return "", fmt.Errorf("invalid input: %v", err)
	}
	in.Account = cmp.Or(in.Account, journal.Paper)
	switch {
	case in.Account != journal.Paper && in.Account != journal.Real:
		return "", errors.New("account must be paper or real")
	case in.WeeksAgo < 0 || in.WeeksAgo > 52, in.Days < 0 || in.Days > 3650, in.Limit < 0 || in.Limit > 20:
		return "", errors.New("weeks_ago is 0 to 52, days 1 to 3650 and limit 1 to 20")
	case a.book == nil:
		return "", errors.New("the journal is unavailable right now")
	case in.Account == journal.Real && !a.realBook:
		a.summary = "Real trades are not in the journal"
		return "Real trades are not in the journal yet, so how they did is unknown here. get_my_desk with view real_positions shows what is open on the user's exchange. Do not answer with paper results instead.", nil
	}
	zone, cut := a.zone(ctx), false
	out := map[string]any{"account": in.Account, "zone": zone.String()}
	since := ""
	f := journal.Filter{Account: in.Account, Zone: zone, SinceReset: true}
	if in.Symbol != "" {
		f.Symbol = strings.ToUpper(strings.TrimSpace(in.Symbol))
		if info, ok := market.Lookup(f.Symbol); ok {
			f.Symbol = info.Symbol
		}
		out["symbol"] = clip(f.Symbol, 24)
	}
	if in.Days > 0 {
		f.From, since = time.Now().AddDate(0, 0, -in.Days), fmt.Sprintf(" in %s", plural(in.Days, "day"))
		out["closedInTheLastDays"] = in.Days
	}
	label := map[string]string{journal.Paper: "Paper", journal.Real: "Real"}[in.Account]
	switch in.View {
	case "week":
		w, err := a.book.Week(ctx, a.userID, in.Account, time.Now().In(zone).AddDate(0, 0, -7*in.WeeksAgo), zone)
		if err != nil {
			return "", deskErr("The journal", err)
		}
		trades := []journalTrade{}
		for _, t := range w.Trades[:min(len(w.Trades), 8)] {
			trades = append(trades, viewTrade(t, &cut))
		}
		out["weekStart"], out["over"], out["week"], out["weekBefore"], out["allTime"] = w.Start, w.Over, viewSummary(w.Summary), viewSummary(w.Previous), viewSummary(w.All)
		out["habits"], out["trades"], out["moreTrades"], out["withoutARating"] = viewPatterns(w.Patterns), trades, len(w.Trades)-len(trades), w.Unrated
		out["reading"] = "Closed trades only: open positions are in get_portfolio. One week is a small sample; judge from allTime unless early."
		a.summary = fmt.Sprintf("%s week of %s · %s · %s", label, w.Start, plural(w.Summary.Trades, "trade"), signedUSD(w.Summary.Pnl))
	case "stats":
		s, err := a.book.Stats(ctx, a.userID, f)
		if err != nil {
			return "", deskErr("The journal", err)
		}
		groups := map[string]any{}
		for _, g := range s.Groups {
			if !slices.Contains([]string{"symbol", "side", "setup", "source"}, g.By) {
				continue
			}
			rows := []map[string]any{}
			for _, r := range g.Rows[:min(len(g.Rows), 6)] {
				key := r.Key
				if g.By == "setup" {
					key = readText(key, 40, &cut)
				}
				rows = append(rows, map[string]any{"key": key, "trades": r.Trades, "early": r.Early, "winRatePct": round2(r.WinRate.Value), "pnl": round2(r.Pnl)})
			}
			groups[g.By] = rows
		}
		out["summary"], out["open"], out["by"], out["habits"] = viewSummary(s.Summary), s.Open, groups, viewPatterns(s.Patterns)
		out["howSure"] = viewSure(s.Sure)
		if in.Account == journal.Paper {
			out["reading"] = "Since the paper account's last reset."
		}
		a.summary = fmt.Sprintf("%s · %s%s · %s", label, plural(s.Trades, "trade"), since, signedUSD(s.Pnl))
	case "trades":
		f.Limit = cmp.Or(in.Limit, 8) + 1
		all, err := a.book.Trades(ctx, a.userID, f)
		if err != nil {
			return "", deskErr("The journal", err)
		}
		more := len(all) == f.Limit
		if more {
			all = all[:f.Limit-1]
		}
		trades := []journalTrade{}
		for _, t := range all {
			trades = append(trades, viewTrade(t, &cut))
		}
		out["trades"], out["more"] = trades, more
		a.summary = label + " · " + plural(len(trades), "trade")
	case "exits":
		x, err := a.book.Exits(ctx, a.userID, f)
		if err != nil {
			return "", deskErr("The journal", err)
		}
		for k, v := range x.Brief() {
			out[k] = v
		}
		a.summary = fmt.Sprintf("%s · exits%s · %s judged", label, since, plural(x.Judged, "trade"))
	default:
		return "", errors.New("view must be week, stats, trades or exits")
	}
	if in.Account == journal.Real {
		gone, err := a.book.Missing(ctx, a.userID, f)
		if err != nil {
			return "", deskErr("The journal", err)
		}
		if len(gone) > 0 {
			out["missing"] = gone
		}
	}
	out["textCut"] = cut
	return toJSON(out)
}

// signedUSD is a result with its sign: +$120.00, −$35.20.
func signedUSD(x float64) string {
	if round2(x) < 0 {
		return "−" + usd(-x)
	}
	return "+" + usd(math.Abs(x))
}

func (a *agentRun) readValue(ctx context.Context, input json.RawMessage) (string, error) {
	var in struct {
		Symbol, Region string
		Perp           bool
		Limit          int
	}
	if err := json.Unmarshal(input, &in); err != nil {
		return "", fmt.Errorf("invalid input: %v", err)
	}
	if in.Region != "" && in.Region != "us" && in.Region != "asia" || in.Limit < 0 || in.Limit > 10 {
		return "", errors.New("region is us or asia, limit 1 to 10")
	}
	if s := strings.TrimSpace(in.Symbol); s != "" {
		return a.oneValue(ctx, s)
	}
	b, err := value.Of(a.d).Ideas(ctx, value.Filter{Fit: "ideas", Region: in.Region, Perp: in.Perp, Limit: cmp.Or(in.Limit, 5)})
	if err != nil {
		return "", deskErr("The value screen", err)
	}
	if b.Read == 0 {
		a.summary = "No company has been read yet"
		return "No company's accounts have been read yet, so whether anything is cheap is unknown. The daily reading fills this in; it is on the Value page.", nil
	}
	ideas := []map[string]any{}
	for _, i := range b.Ideas {
		ideas = append(ideas, map[string]any{"symbol": i.Symbol, "name": clip(i.Name, 60), "fit": i.Fit, "summary": clip(i.Summary, 400), "warnings": i.Warnings, "serious": i.Serious, "pe": round2P(i.PE), "peMedianOwn": round2P(i.PEMedian),
			"epsGrowthPct": round2P(i.EPSGrowth), "fromHighPct": round2P(i.From52w), "price": sig(i.Price), "currency": i.Currency, "priceDate": i.PriceDate, "accountsTo": i.Accounts, "perp": i.Perp})
	}
	record := "Could not be read just now: whether these picks have worked is unknown."
	if r, err := value.Of(a.d).Record(ctx); err == nil {
		record = "Since they are kept: " + r.Forward.Text + " On past dates: " + r.Past.Text
	}
	a.summary = plural(b.Total, "idea") + fmt.Sprintf(" of %d companies read", b.Read)
	return toJSON(map[string]any{"ideas": ideas, "total": b.Total, "companiesRead": b.Read, "companiesCovered": b.Covered, "asOf": b.AsOf, "rankedBy": b.RankedBy, "tested": b.Tested, "trackRecord": clip(record, 800),
		"reading": "fit: fits all three parts, fits_warnings also raises a warning, close misses a little. Not a recommendation. null means the accounts did not say."})
}

func (a *agentRun) oneValue(ctx context.Context, symbol string) (string, error) {
	s, err := value.Of(a.d).Snapshot(ctx, symbol)
	if errors.Is(err, app.ErrNotFound) {
		a.summary = clip(strings.ToUpper(symbol), 24) + " is not covered"
		return fmt.Sprintf("The value screen does not cover %q, so its business and price checks are unknown here. get_stock_quote and web_search can still help.", clip(symbol, 24)), nil
	}
	if err != nil {
		return "", deskErr("The accounts of "+clip(symbol, 24), err)
	}
	part := func(p value.Part) map[string]any {
		checks := []string{}
		for _, c := range p.Checks {
			line := c.State + ": " + c.Label + ". " + clip(c.Text, 160)
			if c.To != "" {
				line += " (to " + c.To + ")"
			}
			checks = append(checks, line)
		}
		return map[string]any{"verdict": p.Verdict, "checks": checks}
	}
	against := []string{}
	for _, w := range s.Trap {
		if w.State != "clear" {
			against = append(against, w.State+": "+w.Label+". "+clip(w.Text, 200))
		}
	}
	figures := []string{}
	for _, m := range s.Measures[:min(len(s.Measures), 24)] {
		line := m.Label + " " + m.Text
		if m.To != "" {
			line += " (to " + m.To + ")"
		}
		figures = append(figures, line)
	}
	a.summary = s.Symbol + " · " + strings.ReplaceAll(cmp.Or(s.Fit, "unknown"), "_", " ")
	return toJSON(map[string]any{"symbol": s.Symbol, "name": clip(s.Name, 60), "fit": s.Fit, "whyNoVerdict": s.Reason, "summary": s.Summary, "price": sig(s.Price), "currency": s.Currency, "priceDate": s.PriceDate,
		"business": part(s.Business), "cheap": part(s.Cheap), "pressure": part(s.Pressure), "caseAgainst": against, "figures": figures, "source": s.Source, "measuredAt": s.MeasuredAt, "tested": s.Tested,
		"reading": "Checks that are unknown could not be made: say which. A low price is not a forecast that it rises."})
}

// paperPosition is the open paper position in symbol. What the user really
// holds can never be meant: nothing here can change it.
func (a *agentRun) paperPosition(ctx context.Context, symbol string) (paper.Portfolio, paper.Position, error) {
	p, err := a.d.Paper.Portfolio(ctx, a.userID)
	if err != nil {
		return p, paper.Position{}, deskErr("The paper account", err)
	}
	if i := slices.IndexFunc(p.Positions, func(x paper.Position) bool { return x.Symbol == symbol }); i >= 0 {
		return p, p.Positions[i], nil
	}
	return p, paper.Position{}, fmt.Errorf("No open PAPER position in %s. If the user means a real position, Foretrade can only read it: they change it on their exchange.", symbol)
}
