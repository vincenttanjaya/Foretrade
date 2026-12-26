package journal

import (
	"fmt"
	"math"
	"strconv"
	"time"
)

// Verdict is the one line of an exit review. ID is stock (the price went against the trade), leverage (it came back,
// and the leverage did not last until then), early (it went on without the trade), right (it did worse after the
// exit), close (no real difference), soon (the 20th day is still to come) or unknown.
type Verdict struct {
	ID       string `json:"id"`
	Title    string `json:"title"`
	Text     string `json:"text"`
	Estimate bool   `json:"estimate"` // it rests on the replay, or on prices of another venue
}

// verdicts are the ones that judge a trade, in the order they are shown.
var verdicts = []string{"stock", "leverage", "early", "right", "close"}

// tooClose is how far the price must be from the exit on the 20th day to say anything about it, in percent.
// ponytail: one bar for every market; a multiple of the market's own daily move, measured before the exit, would be fairer to coins.
const tooClose = 1

// outcome is what a verdict is made from. All of it is as of the 20th day's close, the one moment it is judged on: the
// best price in between is hindsight, and is not in here.
type outcome struct {
	symbol, thing string // "NVDA"; "stock" or "price"
	later         string // "20 trading days later"
	pnl           float64
	liquidated    bool
	afterPct      float64 // the price against the exit, in the trade's direction
	afterUsd      float64 // the same for the position
	entryPct      float64 // the price against the entry, in the trade's direction
	kept          float64 // what the whole trade would have come to, had nothing ended it
	before        string  // ", before funding" where there is any
	long          bool
	own           Rung
	rungs         []Rung
}

// judge says what the 20th day says. The caller has made sure there is one.
func judge(o outcome) Verdict {
	side := func(pct float64) string { // in words of the price, not of the trade
		if (pct > 0) == o.long {
			return "above"
		}
		return "below"
	}
	far := func(pct float64) string {
		return strconv.FormatFloat(math.Abs(pct), 'f', 1, 64) + "%"
	}
	at := func(r *Rung) string { return trimQty(r.Leverage) + "×" }
	stands := func(x float64) string {
		if x < 0 {
			return "at a loss of " + usd(-x)
		}
		return "at a gain of " + usd(x)
	}
	// The highest leverage that lasted: the one closest to what was used.
	var lasted *Rung
	for i := range o.rungs {
		if o.rungs[i].Status == "survived" {
			lasted = &o.rungs[i]
		}
	}
	against := fmt.Sprintf("The %s went against you", o.thing)
	switch {
	case o.liquidated && o.kept <= 0:
		v := Verdict{ID: "stock", Title: against, Text: fmt.Sprintf("%s %s was %s %s your entry. Less leverage would have lost too.", o.later, o.symbol, far(o.entryPct), side(o.entryPct))}
		if o.entryPct > 0 { // only the costs
			v.Text = fmt.Sprintf("%s %s was back at your entry, but costs would have made it a loss at any leverage.", o.later, o.symbol)
		}
		if lasted != nil {
			v.Text += fmt.Sprintf(" At %s the same position would stand %s.", at(lasted), stands(lasted.Pnl))
			v.Estimate = true
		}
		return v
	case o.liquidated && lasted != nil:
		return Verdict{"leverage", "The leverage took you out", fmt.Sprintf("%s came back: %s it was %s %s your entry. At %s the same position would have survived and stood %s.",
			o.symbol, lower(o.later), far(o.entryPct), side(o.entryPct), at(lasted), stands(lasted.Pnl)), true}
	case o.liquidated:
		return unknownVerdict("path")
	case o.afterPct <= -tooClose && o.pnl < 0 && o.entryPct < 0:
		return Verdict{"right", "The exit was right", fmt.Sprintf("The %s kept going against you: %s %s was %s %s your exit. Keeping the position would have lost %s more%s.",
			o.thing, lower(o.later), o.symbol, far(o.afterPct), side(o.afterPct), usd(-o.afterUsd), o.before), false}
	case o.afterPct <= -tooClose:
		return Verdict{"right", "The exit was right", fmt.Sprintf("%s %s was %s %s your exit. Keeping the position would have cost you %s%s.",
			o.later, o.symbol, far(o.afterPct), side(o.afterPct), usd(-o.afterUsd), o.before), false}
	case o.pnl < 0 && o.kept <= 0 && o.afterPct >= tooClose:
		return Verdict{"stock", against, fmt.Sprintf("%s %s had not made up for it. Keeping the position would have lost %s less%s, and still lost.", o.later, o.symbol, usd(o.afterUsd), o.before), false}
	case o.pnl < 0 && o.entryPct <= -tooClose:
		return Verdict{"stock", against, fmt.Sprintf("%s %s was still %s %s your entry, about where you got out.", o.later, o.symbol, far(o.entryPct), side(o.entryPct)), false}
	case o.afterPct < tooClose:
		return Verdict{"close", "It made no real difference", fmt.Sprintf("%s %s was within %d%% of your exit.", o.later, o.symbol, tooClose), false}
	}
	// It went on in the trade's favour. Whether that was there to be had depends on what lay in between.
	went := fmt.Sprintf("%s %s was %s %s your exit", o.later, o.symbol, far(o.afterPct), side(o.afterPct))
	switch o.own.Status {
	case "survived":
		v := Verdict{"early", "You left early", went + ". Keeping the position would have made " + usd(o.afterUsd) + " more" + o.before + ".", false}
		if o.own.Leverage > 0 {
			v.Text += " At " + at(&o.own) + " it would have survived until then."
			v.Estimate = true
		}
		return v
	case "liquidated":
		first := fmt.Sprintf(", but at %s the position would have been liquidated on %s, before that.", at(&o.own), day(*o.own.At))
		if o.pnl >= 0 {
			return Verdict{"right", "The exit was right", went + first, true}
		}
		if lasted != nil && lasted.Pnl > 0 {
			return Verdict{"leverage", "The leverage left no room", went + first + fmt.Sprintf(" At %s it would have survived and stood %s.", at(lasted), stands(lasted.Pnl)), true}
		}
		return unknownVerdict("path")
	case "backed":
		return unknownVerdict("backed")
	case "unknown":
		return unknownVerdict("leverage")
	}
	return unknownVerdict("path")
}

func lower(s string) string { return "after " + s[:len(s)-len(" later")] }

func day(t time.Time) string { return t.UTC().Format("Jan 2") }

// whyUnknown is why there is no verdict, or no review at all.
var whyUnknown = map[string]string{
	"path":     "The price came back, but the bars are too coarse to tell whether the position would have lived to see it.",
	"backed":   "The price went on without you. Your account held more behind this position than its own margin, so whether it would have lasted is not known.",
	"leverage": "The price went on without you. The leverage of this trade is not known, so neither is whether it would have lasted.",
	"forced":   "The exchange closed this position, so there is no exit of yours to judge.",
	"day":      "There is no price for the 20th day.",
	"symbol":   "Foretrade has no prices for this market.",
	"candles":  "There are no prices for that time.",
	"mismatch": "The prices Foretrade has don't match the ones you traded at.",
	"split":    "The share was split around then, or that could not be ruled out, so prices before and after can't be compared.",
	"calendar": "Foretrade has no trading calendar for that time, so it can't count the days.",
	"open":     "This trade is still open.",
	"reset":    "The account was reset while this was open, so there was no exit.",
	"partial":  "Some fills of this trade are missing, so its result is not known.",
}

func unknownVerdict(why string) Verdict {
	return Verdict{ID: "unknown", Title: "Not known", Text: whyUnknown[why]}
}

func soonVerdict(c clock) Verdict {
	v := Verdict{ID: "soon", Title: "Too soon to say", Text: "It is judged on one price, the close of the 20th " + c.unit() + " after your exit."}
	if at := c.days[len(c.days)-1]; !at.IsZero() {
		v.Text += " That is " + day(at) + "."
	}
	return v
}

// ExitSummary is what the exit reviews of one account's closed trades add up to.
type ExitSummary struct {
	Account string `json:"account"`
	Closed  int    `json:"closed"` // closed trades the filter picks, of which the last exitLast are looked at
	Judged  int    `json:"judged"` // with a verdict
	Early   bool   `json:"early"`  // fewer than MinTrades judged: Verdicts and the splits by leverage are held back
	Need    int    `json:"need"`   // MinTrades
	Soon    int    `json:"soon"`   // the 20th day is still to come
	Unknown int    `json:"unknown"`
	Pending int    `json:"pending"` // not read yet
	Older   int    `json:"older"`   // of Closed, before the last exitLast
	// Verdicts are shares of Judged, all of them in order; empty while Early.
	Verdicts []VerdictRow `json:"verdicts"`
	Leverage []LeverRow   `json:"leverage"`
	Recent   []ExitLine   `json:"recent"` // the last few judged
}

// VerdictRow is how often one verdict came up.
type VerdictRow struct {
	ID     string   `json:"id"`
	Trades int      `json:"trades"`
	Share  Range    `json:"share"` // percent, Wilson
	IDs    []string `json:"ids"`   // the last few
}

// LeverRow is the verdicts of the trades at one leverage, by verdict id; Verdicts is null under MinTrades.
type LeverRow struct {
	Key      string         `json:"key"` // as the journal's leverage group
	Trades   int            `json:"trades"`
	Early    bool           `json:"early"`
	Verdicts map[string]int `json:"verdicts"`
}

// ExitLine is one trade with its verdict.
type ExitLine struct {
	ID       string    `json:"id"`
	Symbol   string    `json:"symbol"`
	Side     string    `json:"side"`
	ClosedAt time.Time `json:"closedAt"`
	Leverage *float64  `json:"leverage"`
	Verdict  Verdict   `json:"verdict"`
}

const (
	exitLast   = 1000 // trades the summary looks at, the newest: like patternLast, a bound on the work
	exitRecent = 5
)

var leverageOrder = []string{"1x", "2x-5x", "6x-10x", "11x-20x", ">20x", NoSetup}

// add counts one trade; trades come newest first.
func (s *ExitSummary) add(t *Trade, v Verdict) {
	switch v.ID {
	case "soon":
		s.Soon++
		return
	case "unknown":
		s.Unknown++
		return
	case "":
		s.Pending++
		return
	}
	s.Judged++
	if len(s.Recent) < exitRecent {
		s.Recent = append(s.Recent, ExitLine{t.ID, t.Symbol, t.Side, *t.ClosedAt, t.Leverage, v})
	}
	for i := range s.Verdicts {
		if x := &s.Verdicts[i]; x.ID == v.ID {
			if x.Trades++; len(x.IDs) < patternShown {
				x.IDs = append(x.IDs, t.ID)
			}
		}
	}
	key := leverageBucket(t)
	for i := range s.Leverage {
		if x := &s.Leverage[i]; x.Key == key {
			x.Trades++
			x.Verdicts[v.ID]++
		}
	}
}

func newExitSummary(account string) *ExitSummary {
	s := &ExitSummary{Account: account, Need: MinTrades, Recent: []ExitLine{}}
	for _, id := range verdicts {
		s.Verdicts = append(s.Verdicts, VerdictRow{ID: id, IDs: []string{}})
	}
	for _, key := range leverageOrder {
		s.Leverage = append(s.Leverage, LeverRow{Key: key, Verdicts: map[string]int{}})
	}
	return s
}

// close works out the shares, and takes back what too few trades would say.
func (s *ExitSummary) close() {
	s.Early = s.Judged < MinTrades
	rows := []LeverRow{}
	for _, x := range s.Leverage {
		if x.Early = x.Trades < MinTrades; x.Early {
			x.Verdicts = nil
		}
		if x.Trades > 0 {
			rows = append(rows, x)
		}
	}
	s.Leverage = rows
	if s.Early {
		s.Verdicts = []VerdictRow{}
		return
	}
	for i := range s.Verdicts {
		s.Verdicts[i].Share = winRate(s.Verdicts[i].Trades, s.Judged)
	}
}

// Brief is s in a few lines, for a model to read: the shares once there are enough trades, else how many are missing.
func (s ExitSummary) Brief() map[string]any {
	out := map[string]any{"closed": s.Closed, "judged": s.Judged, "early": s.Early, "tooSoon": s.Soon, "unknown": s.Unknown, "beingRead": s.Pending,
		"reading": "One verdict a trade, from the price 20 trading days after it closed (20 days for coins). How it turned out, not whether the decision was good. " +
			"Those marked estimate replay the position at other leverage. Never add unknown ones to a verdict."}
	if s.Early {
		out["needs"] = fmt.Sprintf("%d judged trades before the verdicts say anything together", s.Need)
	}
	share := map[string]any{}
	for _, v := range s.Verdicts {
		share[v.ID] = map[string]any{"trades": v.Trades, "pct": math.Round(v.Share.Value), "range95": []float64{math.Round(*v.Share.Low), math.Round(*v.Share.High)}}
	}
	if len(share) > 0 {
		out["verdicts"] = share
		out["meaning"] = "stock: the price went against the trade; leverage: it came back but the leverage did not last until then; early: it went on without the trade; right: it did worse after the exit; close: no real difference"
	}
	levers := []map[string]any{}
	for _, x := range s.Leverage {
		if !x.Early {
			levers = append(levers, map[string]any{"leverage": x.Key, "trades": x.Trades, "verdicts": x.Verdicts})
		}
	}
	if len(levers) > 0 && !s.Early {
		out["byLeverage"] = levers
	}
	recent := []map[string]any{}
	for _, x := range s.Recent {
		recent = append(recent, map[string]any{"id": x.ID, "symbol": x.Symbol, "side": x.Side, "leverage": x.Leverage, "verdict": x.Verdict.Title, "why": x.Verdict.Text, "estimate": x.Verdict.Estimate})
	}
	out["latest"] = recent
	return out
}
