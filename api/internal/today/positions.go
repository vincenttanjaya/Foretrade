package today

import (
	"context"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/vincenttanjaya/Foretrade/api/internal/live"
	"github.com/vincenttanjaya/Foretrade/api/internal/paper"
	"github.com/vincenttanjaya/Foretrade/api/internal/plan"
	"github.com/vincenttanjaya/Foretrade/api/internal/realrules"
)

// How far the price is from a liquidation, in percent, from which it is said:
// the words "very close" and "close" of the My trades page.
const (
	veryClose = 5.0
	closeBy   = 12.0
)

// The margin ratio, maintenance margin over equity in percent, from which it
// is said: an exchange closes positions at 100.
const (
	marginTight = 50.0
	marginLast  = 80.0
)

// stale is how old a followed account may be: one with open positions is read every minute.
const stale = 5 * time.Minute

const stopped = live.OldPrice

// holding is an open position of either kind, as far as its danger goes.
type holding struct {
	Name        string // "SMSN long 20×"
	Symbol      string // "" when Foretrade has no page for it
	Short       string // the symbol alone
	Leverage    float64
	Move        *float64 // the price move to the liquidation, in percent; nil: none, or unknown
	Liquidation *float64
	Estimated   bool
	Past        bool     // the price is at or beyond the liquidation
	Stops       string   // set | none | unknown
	Stop        *float64 // the nearest
	Covers      bool     // the stop closes the whole position before the liquidation
	StopPast    bool     // the liquidation comes first
	Blind       string   // why its distance to the liquidation cannot be told, or not trusted when there is a Move; "" when it can or there is none
}

// book is one account's open positions.
type book struct {
	Account  string // Real or Paper
	ID, Name string // Name: "Main", "Paper account"
	Named    bool   // items say which account they are about
	Holdings []holding
	Margin   *float64 // its margin ratio, shared by every position
	Paused   *Item    // the account isn't checked for liquidation now, and why
	Action   Action
}

// dangers is what a book has to say: a position close to its liquidation, a
// stop that cannot work, the leveraged positions without a stop in one line,
// the ones whose danger cannot be told, and the margin of the whole account
// when no single position tells of it.
func (b book) dangers() []Item {
	var out []Item
	add := func(i Item) {
		i.Account, i.Action = b.Account, &Action{b.Action.Label, b.Action.To}
		i.Key = b.Account + ":" + b.ID + ":" + i.Key
		if i.Detail = strings.TrimSpace(i.Detail); b.Named {
			i.Detail += " Account: " + b.Name + "."
		}
		out = append(out, i)
	}
	var bare, blind []holding
	last := false
	if b.Paused != nil {
		add(*b.Paused)
	}
	for _, h := range b.Holdings {
		item := Item{Key: h.Name, Kind: "liquidation", Symbol: h.Symbol}
		switch {
		case h.Past:
			item.Level, item.Text = Danger, h.Name+" is past its liquidation price."
			item.Detail = "Look at the exchange now: it may already be closed."
			if b.Account == Paper {
				if item.Detail = "The paper account closes it at the next check."; h.Blind != "" {
					item.Detail = ""
				}
			}
			item.Detail += " " + h.Blind
		case h.StopPast && h.Stop != nil && h.Liquidation != nil:
			item.Kind, item.Level = "stop", Careful
			item.Text = h.Name + ": liquidation comes before the stop."
			away := ""
			if h.Move != nil {
				item.Rank, item.Value = math.Abs(*h.Move), percent(math.Abs(*h.Move))
				away = ", " + item.Value + " away"
				if item.Rank < veryClose {
					item.Level = Danger
				}
			}
			item.Detail = fmt.Sprintf("The stop at %s is beyond the liquidation at %s%s, so it cannot save the position. %s", price(*h.Stop), price(*h.Liquidation), away, h.Blind)
		case h.Move != nil && math.Abs(*h.Move) < closeBy && !(h.Covers && math.Abs(*h.Move) >= veryClose):
			item.Rank, item.Value = math.Abs(*h.Move), percent(math.Abs(*h.Move))
			word := "rise"
			if *h.Move < 0 {
				word = "fall"
			}
			item.Level = Careful
			item.Text = fmt.Sprintf("%s: %s %s %s liquidates it.", h.Name, article(item.Value), item.Value, word)
			if h.Liquidation != nil {
				item.Detail = "Liquidation at " + price(*h.Liquidation)
				if h.Estimated {
					item.Detail += ", estimated"
				}
				item.Detail += "."
			}
			switch {
			case h.Covers:
				item.Detail += " Your stop at " + price(*h.Stop) + " comes first, unless the price jumps over it."
			case item.Rank < veryClose:
				item.Level = Danger
			}
			switch {
			case h.Covers:
			case h.Stops == "none":
				item.Detail += " No stop is set."
			case h.Stops == "set":
				item.Detail += " Your stop closes only a part of it."
			default:
				item.Detail += " Whether a stop is set is unknown here."
			}
			item.Detail += " " + h.Blind
		case h.Blind != "":
			blind = append(blind, h)
			continue
		case h.Stops == "none" && h.Leverage != 1: // 0: unknown
			bare = append(bare, h)
			continue
		default:
			continue
		}
		last = last || item.Level == Danger
		add(item)
	}
	if n := len(bare); n > 0 {
		item := Item{Key: "bare", Kind: "stop", Level: Careful, Rank: closeBy, Detail: "Nothing closes a position before its liquidation does."}
		names := shorts(bare)
		if n == 1 {
			item.Symbol, item.Text = bare[0].Symbol, bare[0].Name+" has no stop."
			if m := bare[0].Move; m != nil {
				item.Rank, item.Value = math.Abs(*m), percent(math.Abs(*m))
				item.Detail = fmt.Sprintf("Liquidation is %s away, and nothing closes it before that.", item.Value)
			}
		} else if item.Text = fmt.Sprintf("%d positions have no stop: %s.", n, list(names, 4)); len(names) == 1 {
			item.Symbol = bare[0].Symbol
		}
		add(item)
	}
	if n := len(blind); n > 0 { // silence would read as safety
		item := Item{Key: "blind", Kind: "unknown", Level: Careful, Rank: closeBy + 1, Detail: blind[0].Blind}
		if n == 1 {
			item.Symbol, item.Text = blind[0].Symbol, blind[0].Name+": how close it is to liquidation is unknown."
		} else {
			item.Text = fmt.Sprintf("How close %d positions are to liquidation is unknown: %s.", n, list(shorts(blind), 4))
		}
		add(item)
	}
	if m := b.Margin; m != nil && *m >= marginTight && !last {
		item := Item{Key: "margin", Kind: "margin", Level: Careful, Rank: (100 - *m) / 10, Value: percent(*m),
			Text:   b.Name + ": your positions together are near their limit.",
			Detail: "They need " + percent(*m) + " of the equity as margin. At 100% they are liquidated."}
		if *m >= marginLast {
			item.Level = Danger
		}
		add(item)
	}
	return out
}

// realPositions is the user's real accounts, as last read from the exchange or entered.
func (s *Service) realPositions(ctx context.Context, userID string, now time.Time) (Found, error) {
	snap, err := live.New(s.d).Snapshot(ctx, userID)
	if err != nil {
		return Found{}, err
	}
	if len(snap.Accounts) == 0 {
		return Found{Note: &Note{"Only your paper account is checked here. Add your real trades to have them checked too.", &Action{"Add real trades", "/live"}}}, nil
	}
	var out Found
	open := 0
	for _, a := range snap.Accounts {
		open += len(a.Positions)
		b := realBook(a)
		b.Named = len(snap.Accounts) > 1
		out.Items = append(out.Items, b.dangers()...)
		if i, old := unread(a, now); old {
			out.Items = append(out.Items, i)
		}
	}
	out.Checked = count(open, "real position")
	return out, nil
}

func realBook(a live.Account) book {
	b := book{Account: Real, ID: a.ID, Name: a.Label, Margin: a.MarginRatioPct, Action: Action{"Open My trades", "/live"}}
	for _, p := range a.Positions {
		h := holding{Short: p.Symbol, Move: p.LiquidationMovePct, Liquidation: p.LiquidationPrice, Estimated: p.LiquidationEstimated, Stops: p.Stops}
		if p.Known {
			h.Symbol = p.Symbol
		}
		if p.Leverage != nil {
			h.Leverage = *p.Leverage
		}
		switch p.LiquidationUnknown {
		case live.UnknownPrice:
			if h.Leverage != 1 {
				h.Blind = "There is no price here to tell. Look at the exchange."
			}
		case live.UnknownLeverage:
			h.Blind = "The leverage is not known. State the account's balance on My trades to have it estimated."
		case live.UnknownOthers:
			h.Blind = "Another position on the same balance has no price, so what is left of the balance is not known."
		case live.UnknownExchange:
			h.Blind = "The exchange gives no liquidation price for it now. Look at its margin there."
		}
		if p.Stopped && h.Blind == "" && (h.Move != nil || h.Leverage != 1) {
			h.Blind = stopped
		}
		h.Name = name(p.Symbol, p.Side == live.Long, h.Leverage)
		if h.Move != nil {
			h.Past = (p.Side == live.Long) == (*h.Move >= 0)
		}
		if p.Stop != nil {
			h.Stop, h.StopPast = &p.Stop.Price, p.Stop.PastLiquidation
			h.Covers = !p.Stop.PastLiquidation && p.Stop.CoversPct > 99.9
		}
		b.Holdings = append(b.Holdings, h)
	}
	return b
}

// unread tells of a followed account whose numbers are old.
func unread(a live.Account, now time.Time) (Item, bool) {
	if !a.Synced() {
		return Item{}, false // entered, not read
	}
	i := Item{Key: Real + ":" + a.ID + ":stale", Kind: "stale", Level: Careful, Account: Real, Rank: 1, At: a.SyncedAt, Action: &Action{"Open My trades", "/live"}}
	silent := "The exchange is not answering."
	if a.Problem == "restricted" {
		silent = a.ProblemText()
	}
	switch {
	case a.Problem == "no_account" && a.Venue == live.VenuePopdex:
		i.Text, i.Detail = "The exchange no longer finds "+a.Label+".", "What is shown for it is old. Check its address."
	case a.Stopped():
		i.Text, i.Detail = "Foretrade can no longer read "+a.Label+".", a.ProblemText()+" What is shown for it is old."
	case a.SyncedAt == nil && a.Problem == "": // just added
		return Item{}, false
	case a.SyncedAt == nil:
		i.Text, i.Detail = a.Label+" has not been read yet.", silent+" Foretrade keeps trying; look there yourself for now."
	case len(a.Positions) > 0 && now.Sub(*a.SyncedAt) > stale:
		i.Text, i.Detail = a.Label+": these positions are not up to date.", silent+" Foretrade keeps trying; look there yourself for now."
	default:
		return Item{}, false
	}
	return i, true
}

// paperPositions is the paper account.
func (s *Service) paperPositions(ctx context.Context, userID string, _ time.Time) (Found, error) {
	p, err := s.d.Paper.Portfolio(ctx, userID)
	if err != nil {
		return Found{}, err
	}
	return Found{Items: paperBook(p).dangers(), Checked: count(len(p.Positions), "paper position")}, nil
}

func paperBook(p paper.Portfolio) book {
	b := book{Account: Paper, Name: "Paper account", Action: Action{"Open the paper account", "/account"}}
	if p.Perp == nil {
		return b // no leverage: nothing is liquidated, and a stop is a choice (My rules can ask for one)
	}
	paused := p.Perp.Waiting()
	if paused != "" {
		b.Paused = &Item{Key: "paused", Kind: "unknown", Level: Careful, Rank: closeBy, Text: "Paper account: liquidation is paused.", At: p.Perp.Paused.Since,
			Detail: paused + " Until that changes nothing in this account is liquidated, even where a real exchange would do it."}
	}
	if len(p.Positions) > 1 && paused == "" { // with one position it says what the liquidation price says
		b.Margin = p.Perp.MarginRatioPct
	}
	for _, x := range p.Positions {
		h := holding{Short: x.Symbol, Symbol: x.Symbol, Stops: "none", Stop: x.StopLoss, Estimated: true}
		long := x.Qty > 0
		if x.Perp != nil {
			h.Leverage = float64(x.Perp.Leverage)
			if liq := x.Perp.LiquidationPrice; liq != nil && x.MarkPrice > 0 && paused == "" { // paused: worked out from a price that isn't live
				move := (*liq/x.MarkPrice - 1) * 100
				h.Liquidation, h.Move, h.Past = liq, &move, long == (move >= 0)
			}
			if x.Stopped && h.Blind == "" {
				h.Blind = stopped
			}
		}
		if x.StopLoss != nil {
			h.Stops = "set"
			h.StopPast = h.Liquidation != nil && long == (*x.StopLoss <= *h.Liquidation)
			h.Covers = !h.StopPast
		}
		h.Name = name(x.Symbol, long, h.Leverage)
		b.Holdings = append(b.Holdings, h)
	}
	return b
}

// rules is the paper account, and each real one, against the limits the user set for themselves.
func (s *Service) rules(ctx context.Context, userID string, _ time.Time) (Found, error) {
	if s.d.Plan == nil {
		return Found{}, nil
	}
	t, err := s.d.Plan.Today(ctx, userID)
	if err != nil || t.Rules == 0 {
		return Found{}, err
	}
	out := Found{Items: limitItems(t), Checked: count(t.Rules, "rule")}
	real, err := realrules.New(s.d).Report(ctx, userID)
	if err != nil {
		return out, err
	}
	items, note := realRules(real)
	out.Items, out.Note = append(out.Items, items...), note
	return out, nil
}

// limitItems is what is left of the user's loss limits, once most of one is used, and their time out.
func limitItems(t plan.Today) []Item {
	var out []Item
	add := func(i Item) {
		i.Kind, i.Account, i.Action = "rule", Paper, &Action{"Open My rules", "/account/rules"}
		out = append(out, i)
	}
	for _, p := range []struct {
		key, name string
		plan.Period
	}{{"day", "today's", t.Day}, {"week", "this week's", t.Week}} {
		if p.ReachedAt != nil && (p.Pnl == nil || p.LimitUsd == nil || -*p.Pnl < *p.LimitUsd) { // and the account has recovered since
			i := Item{Key: "rule:" + p.key, Level: Careful, Rank: 1, At: &p.EndsAt, Text: "You reached " + p.name + " loss limit earlier.",
				Detail: "It stays reached until it ends, even if you win the money back."}
			if p.Mode == plan.Stop {
				i.Detail += " New paper risk is refused until then."
			}
			add(i)
			continue
		}
		if p.LimitUsd == nil || p.Pnl == nil || *p.LimitUsd <= 0 {
			continue
		}
		lost, ends := -*p.Pnl, p.EndsAt
		switch used := lost / *p.LimitUsd * 100; {
		case p.Hit:
			i := Item{Key: "rule:" + p.key, Level: Danger, Rank: 1, At: &ends, Value: usd(lost),
				Text:   "You reached " + p.name + " loss limit.",
				Detail: fmt.Sprintf("Down %s; your limit is %s.", usd(lost), usd(*p.LimitUsd))}
			if p.Mode == plan.Stop {
				i.Detail += " New paper risk is refused until it ends."
			} else {
				i.Detail += " You asked to be reminded: this is the moment to stop."
			}
			add(i)
		case used >= 70:
			add(Item{Key: "rule:" + p.key, Level: Careful, Rank: 2 + (100-used)/10, At: &ends, Value: percent(math.Floor(used)),
				Text:   fmt.Sprintf("%s left before %s loss limit.", usd(*p.LimitUsd-lost), p.name),
				Detail: fmt.Sprintf("Down %s of the %s you allow.", usd(lost), usd(*p.LimitUsd))})
		}
	}
	if t.CoolDownUntil != nil {
		add(Item{Key: "rule:coolDown", Level: Careful, Rank: 2, At: t.CoolDownUntil, Text: "You are taking a break from new trades.",
			Detail: fmt.Sprintf("You lost %d in a row, and set this rule for that moment.", t.LosingStreak)})
	}
	return out
}

func shorts(list []holding) []string {
	names := make([]string, len(list))
	for i, h := range list {
		names[i] = h.Short
	}
	return slices.Compact(names)
}

// name is "SMSN long 20×".
func name(symbol string, long bool, leverage float64) string {
	side := " short"
	if long {
		side = " long"
	}
	if leverage > 0 {
		return symbol + side + " " + strconv.FormatFloat(leverage, 'f', -1, 64) + "×"
	}
	return symbol + side
}

// percent is "3.2%", "14%": one decimal under 10.
func percent(x float64) string {
	digits := 1
	switch a := math.Abs(x); {
	case a >= 9.95:
		digits = 0
	case a > 0 && a < 0.05:
		return "under 0.1%"
	}
	return strings.TrimSuffix(strconv.FormatFloat(x, 'f', digits, 64), ".0") + "%"
}

// article is "an" before "8%", "8.5%" and "11%", else "a".
func article(number string) string {
	if strings.HasPrefix(number, "8") || strings.HasPrefix(number, "11") {
		return "an"
	}
	return "a"
}

func price(x float64) string { return paper.Money(x) }

// usd is an amount in whole cents: "$1,204.50".
func usd(x float64) string { return paper.Money(math.Round(math.Abs(x)*100) / 100) }

func count(n int, what string) string {
	switch n {
	case 0:
		return ""
	case 1:
		return "1 " + what
	}
	return strconv.Itoa(n) + " " + what + "s"
}

// list is "A, B and 3 more".
func list(names []string, most int) string {
	if extra := len(names) - most; extra > 0 {
		return strings.Join(names[:most], ", ") + fmt.Sprintf(" and %d more", extra)
	}
	if n := len(names); n > 1 {
		return strings.Join(names[:n-1], ", ") + " and " + names[n-1]
	}
	return strings.Join(names, "")
}
