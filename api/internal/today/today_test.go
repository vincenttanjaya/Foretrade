package today

import (
	"context"
	"errors"
	"math/rand/v2"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/vincenttanjaya/Foretrade/api/internal/alerts"
	"github.com/vincenttanjaya/Foretrade/api/internal/app"
	"github.com/vincenttanjaya/Foretrade/api/internal/app/apptest"
	"github.com/vincenttanjaya/Foretrade/api/internal/backups"
	"github.com/vincenttanjaya/Foretrade/api/internal/calendar"
	"github.com/vincenttanjaya/Foretrade/api/internal/live"
	"github.com/vincenttanjaya/Foretrade/api/internal/market"
	"github.com/vincenttanjaya/Foretrade/api/internal/paper"
	"github.com/vincenttanjaya/Foretrade/api/internal/plan"
	"github.com/vincenttanjaya/Foretrade/api/internal/realrules"
	"github.com/vincenttanjaya/Foretrade/api/internal/store/storetest"
	"github.com/vincenttanjaya/Foretrade/api/internal/value"
)

// at is Wednesday 23 December 2026, 15:00 UTC: New York is open.
var at = time.Date(2026, 12, 23, 15, 0, 0, 0, time.UTC)

func ago(d time.Duration) *time.Time { return new(at.Add(-d)) }

// The page's one order: level, then real money before paper, then how close, then the newest.
func TestOrder(t *testing.T) {
	want := []Item{
		{Key: "real liquidation at 1%", Level: Danger, Account: Real, Rank: 1},
		{Key: "real liquidation at 4%", Level: Danger, Account: Real, Rank: 4},
		{Key: "paper liquidation at 0.5%", Level: Danger, Account: Paper, Rank: 0.5},
		{Key: "real, no stop", Level: Careful, Account: Real, Rank: 12},
		{Key: "paper, no stop", Level: Careful, Account: Paper, Rank: 12},
		{Key: "a new alert", Level: Info, Rank: 20, At: ago(time.Hour)},
		{Key: "an old alert", Level: Info, Rank: 20, At: ago(9 * time.Hour)},
		{Key: "a tie, a", Level: Info, Rank: 30},
		{Key: "a tie, b", Level: Info, Rank: 30},
		{Key: "a level nobody knows", Level: "?"},
	}
	for range 20 {
		got := slices.Clone(want)
		rand.Shuffle(len(got), func(i, j int) { got[i], got[j] = got[j], got[i] })
		slices.SortStableFunc(got, compare)
		for i := range want {
			if got[i].Key != want[i].Key {
				t.Fatalf("place %d is %q, want %q", i, got[i].Key, want[i].Key)
			}
		}
	}
}

func position(symbol, side string, leverage, move float64, stops string) live.Position {
	return live.Position{Symbol: symbol, Known: true, Side: side, Leverage: &leverage, LiquidationMovePct: &move, LiquidationPrice: new(100.0), Stops: stops}
}

func withStop(p live.Position, price, covers float64, past bool) live.Position {
	p.Stops, p.Stop = "set", &live.Exit{Price: price, CoversPct: covers, PastLiquidation: past}
	return p
}

// blind is a position with no price; unlevered one with no leverage and no liquidation.
func blind(symbol string, leverage *float64) live.Position {
	return live.Position{Symbol: symbol, Side: live.Long, Stops: "unknown", Leverage: leverage, LiquidationUnknown: live.UnknownPrice}
}

func unlevered(symbol string) live.Position {
	return live.Position{Symbol: symbol, Side: live.Long, Stops: "unknown", Mark: new(100.0)}
}

func still(p live.Position) live.Position {
	p.Stopped = true
	return p
}

func missing(p live.Position, what string) live.Position {
	p.LiquidationUnknown = what
	return p
}

func TestDangers(t *testing.T) {
	type said struct{ kind, level, text, detail string }
	for _, tc := range []struct {
		name  string
		a     live.Account
		want  []said
		value string
	}{
		{"nothing open", live.Account{}, nil, ""},
		{"far away with a stop", live.Account{Positions: []live.Position{withStop(position("NVDA", live.Long, 5, -19, ""), 160, 100, false)}}, nil, ""},
		{"very close without a stop", live.Account{Positions: []live.Position{position("SMSN", live.Long, 20, -3.24, "none")}},
			[]said{{"liquidation", Danger, "SMSN long 20×: a 3.2% fall liquidates it.", "Liquidation at $100.00. No stop is set."}}, "3.2%"},
		{"very close, the stop comes first", live.Account{Positions: []live.Position{withStop(position("SMSN", live.Long, 20, -4, ""), 104, 100, false)}},
			[]said{{"liquidation", Careful, "SMSN long 20×: a 4% fall liquidates it.", "Liquidation at $100.00. Your stop at $104.00 comes first, unless the price jumps over it."}}, "4%"},
		{"very close, the stop closes half", live.Account{Positions: []live.Position{withStop(position("SMSN", live.Long, 20, -4, ""), 104, 50, false)}},
			[]said{{"liquidation", Danger, "SMSN long 20×: a 4% fall liquidates it.", "Liquidation at $100.00. Your stop closes only a part of it."}}, "4%"},
		{"close, nobody can tell about a stop", live.Account{Positions: []live.Position{position("TSLA", live.Short, 10, 8.4, "unknown")}},
			[]said{{"liquidation", Careful, "TSLA short 10×: an 8.4% rise liquidates it.", "Liquidation at $100.00. Whether a stop is set is unknown here."}}, "8.4%"},
		{"close, but the stop comes first", live.Account{Positions: []live.Position{withStop(position("TSLA", live.Short, 10, 8.4, ""), 98, 100, false)}}, nil, ""},
		{"past it", live.Account{Positions: []live.Position{position("TSLA", live.Short, 10, -0.2, "none")}},
			[]said{{"liquidation", Danger, "TSLA short 10× is past its liquidation price.", "Look at the exchange now: it may already be closed."}}, ""},
		{"a stop beyond the liquidation", live.Account{Positions: []live.Position{withStop(position("TSLA", live.Short, 10, 9, ""), 120, 100, true)}},
			[]said{{"stop", Careful, "TSLA short 10×: liquidation comes before the stop.", "The stop at $120.00 is beyond the liquidation at $100.00, 9% away, so it cannot save the position."}}, "9%"},
		{"one without a stop, far away", live.Account{Positions: []live.Position{position("NVDA", live.Long, 5, -19, "none")}},
			[]said{{"stop", Careful, "NVDA long 5× has no stop.", "Liquidation is 19% away, and nothing closes it before that."}}, "19%"},
		{"without leverage a stop is a choice", live.Account{Positions: []live.Position{position("NVDA", live.Long, 1, -99, "none")}}, nil, ""},
		{"many without a stop are one line", live.Account{Positions: []live.Position{position("A", live.Long, 5, -19, "none"), position("B", live.Long, 5, -19, "none"),
			position("C", live.Long, 5, -19, "none"), position("D", live.Long, 5, -19, "none"), position("E", live.Long, 5, -19, "none")}},
			[]said{{"stop", Careful, "5 positions have no stop: A, B, C, D and 1 more.", "Nothing closes a position before its liquidation does."}}, ""},
		{"no price is not safety", live.Account{Positions: []live.Position{blind("SMSN", new(10.0))}},
			[]said{{"unknown", Careful, "SMSN long 10×: how close it is to liquidation is unknown.", "There is no price here to tell. Look at the exchange."}}, ""},
		{"no price without leverage", live.Account{Positions: []live.Position{blind("SMSN", new(1.0))}}, nil, ""},
		{"an imported position whose leverage nobody knows", live.Account{Estimated: true, Positions: []live.Position{missing(unlevered("A"), live.UnknownLeverage), missing(unlevered("B"), live.UnknownLeverage)}},
			[]said{{"unknown", Careful, "How close 2 positions are to liquidation is unknown: A and B.", "The leverage is not known. State the account's balance on My trades to have it estimated."}}, ""},
		{"one its exchange gives no liquidation price for", live.Account{Venue: live.VenueBinance, Positions: []live.Position{missing(unlevered("A"), live.UnknownExchange)}},
			[]said{{"unknown", Careful, "A long: how close it is to liquidation is unknown.", "The exchange gives no liquidation price for it now. Look at its margin there."}}, ""},
		{"one beside another without a price", live.Account{Estimated: true, Positions: []live.Position{missing(unlevered("A"), live.UnknownOthers)}},
			[]said{{"unknown", Careful, "A long: how close it is to liquidation is unknown.", "Another position on the same balance has no price, so what is left of the balance is not known."}}, ""},
		{"close by a price that has stopped", live.Account{Positions: []live.Position{still(position("TSLA", live.Short, 10, 8.4, "none"))}},
			[]said{{"liquidation", Careful, "TSLA short 10×: an 8.4% rise liquidates it.", "Liquidation at $100.00. No stop is set. Its price has stopped moving, so it may be wrong."}}, "8.4%"},
		{"far away by a price that has stopped", live.Account{Positions: []live.Position{withStop(still(position("TSLA", live.Short, 10, 30, "")), 105, 100, false)}},
			[]said{{"unknown", Careful, "TSLA short 10×: how close it is to liquidation is unknown.", "Its price has stopped moving, so it may be wrong."}}, ""},
		{"an exchange that gives no liquidation price", live.Account{Positions: []live.Position{unlevered("BTC")}}, nil, ""},
		{"the account as a whole", live.Account{MarginRatioPct: new(83.0), Positions: []live.Position{position("BTC", live.Long, 5, -19, "unknown")}},
			[]said{{"margin", Danger, "Main: your positions together are near their limit.", "They need 83% of the equity as margin. At 100% they are liquidated."}}, "83%"},
		{"the account's margin is left out when a position says it", live.Account{MarginRatioPct: new(83.0), Positions: []live.Position{position("BTC", live.Long, 50, -1, "none")}},
			[]said{{"liquidation", Danger, "BTC long 50×: a 1% fall liquidates it.", "Liquidation at $100.00. No stop is set."}}, "1%"},
	} {
		tc.a.ID, tc.a.Label = "a1", "Main"
		got := realBook(tc.a).dangers()
		var have []said
		for _, i := range got {
			have = append(have, said{i.Kind, i.Level, i.Text, i.Detail})
			if i.Account != Real || i.Action == nil || i.Action.To != "/live" || i.Key == "" {
				t.Errorf("%s: %+v is not a real position's item", tc.name, i)
			}
		}
		if !slices.Equal(have, tc.want) {
			t.Errorf("%s:\n got %q\nwant %q", tc.name, have, tc.want)
		} else if len(got) == 1 && got[0].Value != tc.value {
			t.Errorf("%s: value %q, want %q", tc.name, got[0].Value, tc.value)
		}
	}
}

// A paper account without leverage has nothing to liquidate. With it, a short's liquidation is above the price.
func TestPaperBook(t *testing.T) {
	p := paper.Portfolio{Positions: []paper.Position{{Symbol: "BTC", Qty: 1, MarkPrice: 100}}}
	if got := paperBook(p).dangers(); got != nil {
		t.Errorf("a plain paper account: %+v", got)
	}
	perp := func(qty, liq float64, stop *float64) paper.Position {
		return paper.Position{Symbol: "NVDA", Qty: qty, MarkPrice: 200, StopLoss: stop, Perp: &paper.PerpPosition{Leverage: 20, LiquidationPrice: &liq}}
	}
	for _, tc := range []struct {
		name string
		p    paper.Position
		want string // level and text
	}{
		{"a short near it", perp(-1, 208, nil), "danger NVDA short 20×: a 4% rise liquidates it."},
		{"a short with a stop before it", perp(-1, 208, new(204.0)), "careful NVDA short 20×: a 4% rise liquidates it."},
		{"a short whose stop is beyond it", perp(-1, 220, new(230.0)), "careful NVDA short 20×: liquidation comes before the stop."},
		{"a long whose stop is beyond it", perp(1, 194, new(190.0)), "danger NVDA long 20×: liquidation comes before the stop."},
		{"a long past it", perp(1, 201, nil), "danger NVDA long 20× is past its liquidation price."},
	} {
		got := paperBook(paper.Portfolio{Perp: &paper.PerpAccount{MarginRatioPct: new(99.0)}, Positions: []paper.Position{tc.p}}).dangers()
		if len(got) != 1 || got[0].Level+" "+got[0].Text != tc.want || got[0].Account != Paper || got[0].Action.To != "/account" {
			t.Errorf("%s: %+v, want %q", tc.name, got, tc.want)
		}
	}
	since := ago(time.Hour)
	paused := paperBook(paper.Portfolio{Perp: &paper.PerpAccount{MarginRatioPct: new(99.0), Paused: &paper.LiquidationPause{Symbols: []string{"TSLA"}, Since: since}},
		Positions: []paper.Position{perp(1, 199, nil), perp(1, 199, new(150.0))}}).dangers()
	if len(paused) != 2 || paused[0].Text != "Paper account: liquidation is paused." || paused[0].Kind != "unknown" || paused[0].Level != Careful || paused[0].At != since ||
		!strings.HasPrefix(paused[0].Detail, "TSLA is halted, so its price is old. Until that changes nothing") || paused[1].Text != "NVDA long 20× has no stop." || paused[1].Value != "" {
		t.Errorf("an account that waits for a price must say so and claim no distance: %+v", paused)
	}
	halted := perp(1, 201, nil)
	halted.Stopped = true
	if got := paperBook(paper.Portfolio{Perp: &paper.PerpAccount{}, Positions: []paper.Position{halted}}).dangers(); len(got) != 1 || got[0].Detail != stopped {
		t.Errorf("nothing is closed at a price that has stopped: %+v", got) // the liquidation waits for one that moves
	}
}

func TestUnreadAccount(t *testing.T) {
	open := []live.Position{{}}
	for _, tc := range []struct {
		name string
		a    live.Account
		want string
	}{
		{"entered by hand", live.Account{Venue: live.VenueManual, Positions: open}, ""},
		{"read a minute ago", live.Account{Venue: live.VenuePopdex, SyncedAt: ago(time.Minute), Positions: open}, ""},
		{"nothing open, read a while ago", live.Account{Venue: live.VenuePopdex, SyncedAt: ago(15 * time.Minute)}, ""},
		{"just added", live.Account{Venue: live.VenuePopdex}, ""},
		{"the exchange is silent", live.Account{Venue: live.VenuePopdex, SyncedAt: ago(3 * time.Hour), Problem: "unreachable", Positions: open}, "Main: these positions are not up to date."},
		{"never answered", live.Account{Venue: live.VenuePopdex, Problem: "unreachable"}, "Main has not been read yet."},
		{"gone", live.Account{Venue: live.VenuePopdex, SyncedAt: ago(time.Hour), Problem: "no_account"}, "The exchange no longer finds Main."},
		{"its key was refused", live.Account{Venue: live.VenueBinance, SyncedAt: ago(time.Minute), Problem: "key_refused", Positions: open}, "Foretrade can no longer read Main."},
	} {
		tc.a.Label = "Main"
		i, old := unread(tc.a, at)
		if old != (tc.want != "") || i.Text != tc.want && old {
			t.Errorf("%s: %v %q, want %q", tc.name, old, i.Text, tc.want)
		}
	}
}

func TestLimitItems(t *testing.T) {
	ends := at.Add(9 * time.Hour)
	period := func(pnl, limit float64, mode string, hit bool) plan.Period {
		return plan.Period{EndsAt: ends, Pnl: &pnl, LimitUsd: &limit, Mode: mode, Hit: hit}
	}
	for _, tc := range []struct {
		name string
		t    plan.Today
		want []string // level, value, text, detail
	}{
		{"a gain", plan.Today{Day: period(500, 300, "stop", false)}, nil},
		{"half of it", plan.Today{Day: period(-150, 300, "stop", false)}, nil},
		{"no limit", plan.Today{Day: plan.Period{Pnl: new(-900.0)}}, nil},
		{"a result nobody could work out", plan.Today{Day: plan.Period{LimitUsd: new(300.0)}}, nil},
		{"most of it", plan.Today{Day: period(-234.5, 300, "stop", false)}, []string{"careful|78%|$65.50 left before today's loss limit.|Down $234.50 of the $300.00 you allow."}},
		{"all of it, with stop", plan.Today{Day: period(-1310.25, 1300, "stop", true)},
			[]string{"danger|$1,310.25|You reached today's loss limit.|Down $1,310.25; your limit is $1,300. New paper risk is refused until it ends."}},
		{"the week's, as a reminder", plan.Today{Week: period(-600, 500, "remind", true)},
			[]string{"danger|$600.00|You reached this week's loss limit.|Down $600.00; your limit is $500.00. You asked to be reminded: this is the moment to stop."}},
		{"a break", plan.Today{LosingStreak: 3, CoolDownUntil: &ends}, []string{"careful||You are taking a break from new trades.|You lost 3 in a row, and set this rule for that moment."}},
	} {
		var got []string
		for _, i := range limitItems(tc.t) {
			got = append(got, strings.Join([]string{i.Level, i.Value, i.Text, i.Detail}, "|"))
			if i.Account != Paper || i.At == nil {
				t.Errorf("%s: %+v names no account or no end", tc.name, i)
			}
		}
		if !slices.Equal(got, tc.want) {
			t.Errorf("%s:\n got %q\nwant %q", tc.name, got, tc.want)
		}
	}
}

func TestBellItems(t *testing.T) {
	n := func(id, kind, symbol string, age time.Duration) alerts.Notification {
		out := alerts.Notification{ID: id, Kind: kind, Title: "T " + id, Body: "body (x) " + id, Link: "/automations", At: at.Add(-age)}
		if symbol != "" {
			out.Symbol = &symbol
		}
		return out
	}
	list := []alerts.Notification{ // newest first, as the feed is
		n("1", "alert", "BTC", time.Hour), n("2", "stop_loss", "ETH", 2*time.Hour), n("3", "alert", "BTC", 3*time.Hour), n("4", "alert_failed", "SOL", 4*time.Hour),
		n("5", "alert", "NOSUCH", 5*time.Hour), n("6", "alert", "BTC", 6*time.Hour), n("7", "forecast_completed", "", 7*time.Hour), n("8", "alert", "ETH", 25*time.Hour),
		n("9", "reason_broken", "BTC", 26*time.Minute), n("10", "reason_due", "BTC", 27*time.Minute), // said by their own source
	}
	show := func(items []Item) string {
		var out []string
		for _, i := range items {
			out = append(out, strings.Join([]string{i.Key, i.Kind, i.Level, i.Account, i.Symbol, i.Detail, i.Action.To}, "|"))
		}
		return strings.Join(out, "\n")
	}
	if got, want := show(bellItems(list, at, true)), "bell:1|alert|info||BTC|body (x) 1 (3 times in a day)|/trade/BTC\n"+
		"bell:4|order_failed|careful|paper|SOL|body (x) 4|/automations\nbell:5|alert|info|||body (x) 5|/automations"; got != want {
		t.Errorf("calls:\n%s\nwant\n%s", got, want)
	}
	if got, want := show(bellItems(list, at, false)), "bell:2|stop_loss|info|paper|ETH|body (x) 2|/automations\nbell:7|forecast_completed|info|||body (x) 7|/automations"; got != want {
		t.Errorf("news:\n%s\nwant\n%s", got, want)
	}
}

func TestPercent(t *testing.T) {
	for in, want := range map[float64]string{0: "0%", 0.02: "under 0.1%", 0.05: "0.1%", 8: "8%", 9.94: "9.9%", 11.4: "11%"} {
		if got := percent(in); got != want {
			t.Errorf("%v: %q, want %q", in, got, want)
		}
	}
}

func TestRealItems(t *testing.T) {
	hold := func(pnl ...*float64) (out []live.Position) {
		for _, p := range pnl {
			out = append(out, live.Position{UnrealizedPnl: p})
		}
		return out
	}
	snap := live.Snapshot{Accounts: []live.Account{{Positions: hold(new(-1500.5), new(200.0)), FundingPerDay: new(-12.346)}, {Positions: hold(new(-3.0)), FundingPerDay: new(0.5)}}}
	got := realItems(snap, []live.Fill{{RealizedPnl: new(90.0), At: at}, {At: at}, {RealizedPnl: new(-20.0), At: at}})
	if len(got) != 2 || got[0].Text != "Your 3 real positions are down $1,303.50." || got[0].Value != "−$1,303.50" ||
		got[0].Detail != "Not closed yet, before fees. At today's rates funding costs about $11.85 a day." ||
		got[1].Text != "3 real trades in the last day." || got[1].Detail != "Closed trades came to +$70.00, before fees." {
		t.Errorf("%+v", got)
	}
	if got := realItems(live.Snapshot{}, []live.Fill{{RealizedPnl: new(0.0), At: at}}); len(got) != 1 || got[0].Value != "" || got[0].Detail != "" {
		t.Errorf("an order that only opened closed nothing: %+v", got)
	}
	one := realItems(live.Snapshot{Accounts: []live.Account{{Positions: hold(new(12.0))}}}, nil)
	if len(one) != 1 || one[0].Text != "Your real position is up $12.00." || one[0].Detail != "Not closed yet, before fees." {
		t.Errorf("%+v", one)
	}
	if got := realItems(live.Snapshot{Accounts: []live.Account{{Positions: hold(new(12.0), nil)}}}, nil); got != nil {
		t.Errorf("a total that leaves a position out must not be shown: %+v", got)
	}
}

func TestRealRules(t *testing.T) {
	f := func(k plan.Key, level, text string) plan.Finding {
		return plan.Finding{Key: k, Level: level, Text: text}
	}
	r := realrules.Report{Rules: 5, Accounts: []realrules.Account{{ID: "a", Name: "Main", Findings: []plan.Finding{
		f(plan.DayLoss, plan.Broken, "Down $300 today, past your limit of $200."), f(plan.StopRequired, plan.Broken, "No stop on SOL."),
		f(plan.Positions, plan.Broken, "4 positions open. Your limit is 3."), f(plan.OpenRisk, plan.Kept, "Fine.")}}}}
	items, note := realRules(r)
	if len(items) != 2 || note != nil || items[0].Level != Danger || items[0].Account != Real || items[0].Text != "You reached today's loss limit with real money." ||
		items[1].Text != "Your real account breaks 2 of your rules." || items[1].Detail != "No stop on SOL. 4 positions open. Your limit is 3." {
		t.Errorf("%+v %v", items, note)
	}
	for _, unknown := range []realrules.Account{{Unread: "Not read."}, {Findings: []plan.Finding{f(plan.OpenRisk, plan.Unknown, "?")}}} {
		if items, note := realRules(realrules.Report{Rules: 1, Accounts: []realrules.Account{unknown}}); len(items) != 0 || note == nil {
			t.Errorf("unknown read as kept: %+v %v", items, note)
		}
	}
	for k := range realBroken {
		if items, _ := realRules(realrules.Report{Accounts: []realrules.Account{{Findings: []plan.Finding{f(k, plan.Broken, "x")}}}}); len(items) != 1 || items[0].Text == "" {
			t.Errorf("%s: %+v", k, items)
		}
	}
	if len(realBroken) != len(plan.Keys) {
		t.Errorf("%d sentences for %d rules", len(realBroken), len(plan.Keys))
	}
}

// A limit that was reached and won back is said as that, not as a loss of now.
func TestReachedEarlier(t *testing.T) {
	ends := at.Add(9 * time.Hour)
	for _, pnl := range []*float64{new(120.0), nil} {
		items := limitItems(plan.Today{Day: plan.Period{EndsAt: ends, Pnl: pnl, LimitUsd: new(300.0), Mode: plan.Stop, Hit: true, ReachedAt: ago(time.Hour)}})
		if len(items) != 1 || items[0].Level != Careful || items[0].Value != "" || items[0].Text != "You reached today's loss limit earlier." {
			t.Errorf("%+v", items)
		}
	}
}

func TestPlannedItem(t *testing.T) {
	prices := map[string]market.Asset{"NVDA": {Price: 100}, "ETH": {Price: 100, Halted: true},
		"7203.T": {Price: 20, QuoteFeed: &market.QuoteFeedInfo{Currency: "JPY", LocalPrice: 3000}}}
	alert := func(symbol string, level float64, ccy *string, action string) alerts.Alert {
		return alerts.Alert{ID: "x", Trigger: "price", Symbol: symbol, Price: &level, Currency: ccy, Action: action}
	}
	schedule := func(symbol, action string, in time.Duration) alerts.Alert {
		return alerts.Alert{ID: "x", Trigger: "schedule", Symbol: symbol, Action: action, NextRunAt: new(at.Add(in))}
	}
	for _, tc := range []struct {
		name string
		a    alerts.Alert
		want string
	}{
		{"near", alert("NVDA", 101.5, nil, "notify"), "NVDA is 1.5% from your alert at $101.50."},
		{"near, an order", alert("NVDA", 98.1, nil, "buy"), "NVDA is 1.9% from your paper buy order at $98.10."},
		{"near in yen", alert("7203.T", 2970, new("JPY"), "notify"), "7203.T is 1% from your alert at JPY 2,970."},
		{"a currency we have no price in", alert("7203.T", 2970, new("KRW"), "notify"), ""},
		{"far", alert("NVDA", 103, nil, "notify"), ""},
		{"halted", alert("ETH", 100, nil, "notify"), ""},
		{"no price", alert("SOL", 100, nil, "notify"), ""},
		{"near a drawdown", alerts.Alert{ID: "x", Trigger: "drawdown", Symbol: "NVDA", Action: "sell", Drawdown: &alerts.Drawdown{Threshold: 99}}, "NVDA is 1% from your paper sell order at $99.00."},
		{"tonight", schedule("NVDA", "notify", 5*time.Hour), "Your scheduled brief on NVDA arrives."},
		{"research about no one symbol", schedule("", "research", 5*time.Hour), "Your scheduled research runs."},
		{"a paper order", schedule("BTC", "buy", 5*time.Hour), "A scheduled paper buy of BTC."},
		{"next week", schedule("BTC", "buy", 100*time.Hour), ""},
		{"an odds alert", alerts.Alert{Trigger: "odds"}, ""},
	} {
		i, ok := plannedItem(tc.a, prices, at)
		if ok != (tc.want != "") || ok && i.Text != tc.want {
			t.Errorf("%s: %v %q, want %q", tc.name, ok, i.Text, tc.want)
		}
	}
}

func TestIdeaItem(t *testing.T) {
	i := idea(value.Idea{Symbol: "NVO", Name: "Novo Nordisk", Fit: "fits_warnings", PE: new(12.34), PEMedian: new(28.0), From52w: new(-41.2), EPSGrowth: new(9.04), Warnings: []string{"a", "b"}}, 0)
	if i.Detail != "P/E 12.3, usually 28 · 41% below its 52-week high · earnings up 9% in a year · 2 warnings" || i.Value != "Fits, with warnings" || i.Action.To != "/ideas/NVO" {
		t.Errorf("%+v", i)
	}
	if i := idea(value.Idea{Symbol: "X", Name: "X", Fit: "close"}, 0); i.Detail != "" {
		t.Errorf("unknown measures must be left out: %q", i.Detail)
	}
}

type env struct {
	*apptest.Env
	s *Service
}

func setup(t *testing.T) env {
	paper.SetTerms(paper.RecordedBook().With(nil, time.Now())) // read today
	t.Cleanup(func() { paper.SetTerms(nil) })
	var s *Service
	e := apptest.New(t, func(mux *http.ServeMux, d *app.Deps) {
		s = New(d)
		s.register(mux)
		s.registerWatch(mux)
	}, apptest.Options{})
	return env{e, s}
}

func (e env) section(t *testing.T, c *http.Cookie, key string) Section {
	t.Helper()
	w := e.DoAs(c, "GET", "/api/today/"+key, nil)
	if w.Code != 200 {
		t.Fatalf("GET /api/today/%s: %d %s", key, w.Code, w.Body)
	}
	return apptest.JSON[struct{ Section Section }](t, w).Section
}

// enter stores a real position by hand, as the My trades page does.
func (e env) enter(t *testing.T, userID, symbol string, stop *float64) {
	t.Helper()
	_, err := e.DB.Exec(t.Context(), `with a as (insert into live_accounts (user_id, venue, label, balance, balance_at) values ($1, 'manual', 'By hand', 1000, now()) returning id)
		insert into live_manual (account_id, user_id, symbol, venue_symbol, side, qty, entry, leverage, stop, opened_at)
		select id, $1, $2, $2, 'long', 1, 60000, 20, $3, now() from a`, userID, symbol, stop)
	if err != nil {
		t.Fatal(err)
	}
}

// Old margin terms are said to those whose liquidation prices rest on them, and to nobody else.
func TestOldTerms(t *testing.T) {
	e := setup(t)
	holder := storetest.User(t, e.DB)
	e.enter(t, holder, "NVDA", nil)
	about := func(c *http.Cookie) (out []Item) {
		for _, i := range e.section(t, c, Now).Items {
			if strings.HasPrefix(i.Key, "terms:") {
				out = append(out, i)
			}
		}
		return out
	}
	if got := about(e.Session(holder)); len(got) != 0 {
		t.Fatalf("read today: %+v", got)
	}
	old := time.Now().UTC().Add(-4 * 24 * time.Hour)
	paper.SetTerms(paper.RecordedBook().With(nil, old))
	if got := about(e.Session(holder)); len(got) != 1 || got[0].Level != Careful || !strings.Contains(got[0].Text, old.Format("Jan 2, 2006")) || got[0].Action == nil {
		t.Fatalf("four days old: %+v", got)
	}
	if got := about(e.Cookie); len(got) != 0 {
		t.Fatalf("to someone without a position: %+v", got)
	}
}

func TestQuietDay(t *testing.T) {
	e := setup(t)
	now := e.section(t, e.Cookie, Now)
	if len(now.Items) != 0 || len(now.Skipped) != 0 || !slices.Equal(now.Checked, []string{"your alerts of the last day"}) {
		t.Errorf("a new user's day: %+v", now)
	}
	if len(now.Notes) != 1 || now.Notes[0].Action.To != "/live" {
		t.Errorf("a quiet page must say that no real trade was checked: %+v", now.Notes)
	}
	w := e.Do("GET", "/api/today", nil)
	if w.Code != 200 || strings.Contains(w.Body.String(), "null,") && strings.Contains(w.Body.String(), `"items":null`) {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	var keys []string
	for _, s := range apptest.JSON[struct{ Sections []Section }](t, w).Sections {
		keys = append(keys, s.Key)
	}
	if !slices.Equal(keys, Keys) {
		t.Errorf("sections %v", keys)
	}
	if w := e.Do("GET", "/api/today/tomorrow", nil); w.Code != 404 {
		t.Errorf("an unknown section: %d", w.Code)
	}
	for _, path := range []string{"/api/today", "/api/today/now"} {
		if w := e.DoAs(nil, "GET", path, nil); w.Code != 401 {
			t.Errorf("%s signed out: %d", path, w.Code)
		}
	}
}

// theirOwn leaves out what is everyone's: the releases that move every market.
func theirOwn(items []Item) []Item {
	return slices.DeleteFunc(slices.Clone(items), func(i Item) bool { return i.Kind == calendar.Macro })
}

// The calendar's week: what the user holds or watches, with what a report has done before against how far the liquidation is.
func TestEventItem(t *testing.T) {
	report := func(f func(*calendar.Event)) calendar.Event {
		e := calendar.Event{ID: "x", Kind: calendar.Earnings, Symbol: "NVDA", Name: "Nvidia", Day: "2026-12-24", When: calendar.After, Certainty: calendar.Listed, At: at.Add(30 * time.Hour),
			Moves: &calendar.Moves{N: 8, MedianPct: 6.1, LargestPct: -17.2}, Liquidation: &calendar.Liquidation{Side: "long", Leverage: 20, Pct: 4}}
		f(&e)
		return e
	}
	held := func(pct float64) func(*calendar.Event) {
		return func(e *calendar.Event) {
			e.Liquidation = &calendar.Liquidation{Held: "real", Side: "long", Leverage: 5, Pct: pct}
		}
	}
	for name, c := range map[string]struct {
		event  calendar.Event
		level  string // "" when it is not shown
		text   string
		detail string
		at     bool
	}{
		"watched, not held":        {report(func(*calendar.Event) {}), Info, "Nvidia (NVDA) reports after the market closes", "Its last 8 reports moved it by 6.1% on the median.", true},
		"held, within a past move": {report(held(12)), Careful, "Nvidia (NVDA) reports after the market closes", "One of its last 8 reports moved it by 17.2%. Your real long is liquidated 12.0% away.", true},
		"held, further than that":  {report(held(40)), Info, "Nvidia (NVDA) reports after the market closes", "Its last 8 reports moved it by 6.1% on the median.", true},
		"no past moves":            {report(func(e *calendar.Event) { e.Moves = nil; e.When = calendar.Before }), Info, "Nvidia (NVDA) reports before the market opens", "", true},
		"only the day":             {report(func(e *calendar.Event) { e.When, e.Moves = calendar.AllDay, nil }), Info, "Nvidia (NVDA) reports on Thu, Dec 24", "The hour isn't known.", false},
		"an estimate": {report(func(e *calendar.Event) {
			e.Certainty, e.From, e.To, e.Moves = calendar.Estimated, "2026-12-22", "2027-01-05", nil
		}), Info, "Nvidia (NVDA) may report between Tue, Dec 22 and Tue, Jan 5", "An estimate from last year's dates: check the company's own page.", false},
		"an estimate that is over":     {report(func(e *calendar.Event) { e.Certainty, e.From, e.To = calendar.Estimated, "2026-12-01", "2026-12-20" }), "", "", "", false},
		"closed an hour ago":           {report(func(e *calendar.Event) { e.At, e.Moves = at.Add(-time.Hour), nil }), Info, "Nvidia (NVDA) reports after the market closes", "", false},
		"yesterday's":                  {report(func(e *calendar.Event) { e.At = at.Add(-18 * time.Hour) }), "", "", "", false},
		"before today's opening":       {report(func(e *calendar.Event) { e.At, e.When = at.Add(-time.Hour), calendar.Before }), "", "", "", false},
		"a big release":                {calendar.Event{ID: "cpi", Kind: calendar.Macro, Major: true, Title: "US inflation (CPI)", When: calendar.Exact, At: at.Add(time.Hour)}, Info, "US inflation (CPI)", "", true},
		"a big release that is out":    {calendar.Event{ID: "cpi", Kind: calendar.Macro, Major: true, When: calendar.Exact, At: at.Add(-time.Hour)}, "", "", "", false},
		"a small release":              {calendar.Event{ID: "x", Kind: calendar.Macro, When: calendar.Exact, At: at.Add(time.Hour)}, "", "", "", false},
		"a holiday, told by the hours": {calendar.Event{ID: "x", Kind: "holiday", Major: true, When: calendar.AllDay, At: at.Add(time.Hour)}, "", "", "", false},
	} {
		got, shown := eventItem(c.event, at)
		if shown != (c.level != "") {
			t.Errorf("%s: shown %v", name, shown)
		} else if shown && (got.Level != c.level || got.Text != c.text || got.Detail != c.detail || (got.At != nil) != c.at || got.Action == nil) {
			t.Errorf("%s: %+v", name, got)
		}
	}
}

// A star is enough for a company's report to be on Today and in the calendar, for that user only.
func TestWatchedReport(t *testing.T) {
	e := setup(t)
	other := storetest.User(t, e.DB)
	if _, err := e.DB.Exec(t.Context(), "insert into earnings_own (user_id, symbol, day, session) select u, 'NVDA', now()::date + 3, 'after' from unnest($1::uuid[]) u", []string{e.User, other}); err != nil {
		t.Fatal(err)
	}
	if got := theirOwn(e.section(t, e.Cookie, Coming).Items); len(got) != 0 {
		t.Fatalf("before it is watched: %+v", got)
	}
	if _, err := e.s.Watch(t.Context(), e.User, firstList, "NVDA", nil, nil); err != nil {
		t.Fatal(err)
	}
	if got := theirOwn(e.section(t, e.Cookie, Coming).Items); len(got) != 1 || got[0].Kind != calendar.Earnings || got[0].Symbol != "NVDA" || !strings.Contains(got[0].Text, "reports") {
		t.Errorf("watched: %+v", got)
	}
	if got := theirOwn(e.section(t, e.Session(other), Coming).Items); len(got) != 0 {
		t.Errorf("on another user's page: %+v", got)
	}
}

// One user's positions, alerts and forecasts are never on another's page.
func TestOwnership(t *testing.T) {
	e := setup(t)
	other := storetest.User(t, e.DB)
	e.enter(t, other, "BTC", nil)
	for _, sql := range []string{
		`insert into alerts (user_id, symbol, trigger, op, price, action, note, status, fired_price, fired_at) values ($1, 'ETH', 'price', 'above', 1, 'notify', 'secret', 'fired', 2, now())`,
		`insert into forecasts (user_id, question, shape, outcomes, resolution_criteria, resolution_date, status) values ($1, 'secret question?', 'binary', '["Yes","No"]', 'x', now()::date + 2, 'completed')`,
	} {
		if _, err := e.DB.Exec(t.Context(), sql, other); err != nil {
			t.Fatal(err)
		}
	}
	theirs := e.Session(other)
	if got := e.section(t, theirs, Now); len(got.Items) != 2 || got.Items[0].Account != Real || got.Items[0].Symbol != "BTC" || got.Items[1].Kind != "alert" || len(got.Notes) != 0 {
		t.Errorf("their own page: %+v", got)
	}
	if got := e.section(t, theirs, Coming); len(theirOwn(got.Items)) != 1 || !strings.Contains(theirOwn(got.Items)[0].Text, "secret question?") {
		t.Errorf("their own forecast: %+v", got.Items)
	}
	for _, key := range Keys {
		if got := e.section(t, e.Cookie, key); len(theirOwn(got.Items)) != 0 {
			t.Errorf("%s shows another user's: %+v", key, got.Items)
		}
	}
}

// A source that fails, panics or never answers is named, and the others are still shown.
func TestSkippedSources(t *testing.T) {
	release := make(chan struct{})
	defer close(release)
	s := &Service{timeout: 50 * time.Millisecond, clock: func() time.Time { return at }, providers: []Provider{
		{Now, "the deaf one", func(context.Context, string, time.Time) (Found, error) { <-release; return Found{}, nil }},
		{Now, "the broken one", func(context.Context, string, time.Time) (Found, error) { panic("boom") }},
		{Now, "the good one", func(context.Context, string, time.Time) (Found, error) {
			return Found{Items: []Item{{Key: "ok", Level: Info}}, Checked: "one thing"}, nil
		}},
		{Now, "the half one", func(context.Context, string, time.Time) (Found, error) {
			return Found{Items: []Item{{Key: "half", Level: Careful}}, Checked: "not all"}, errors.New("no prices")
		}},
		{Happened, "elsewhere", func(context.Context, string, time.Time) (Found, error) {
			t.Error("another section was read")
			return Found{}, nil
		}},
	}}
	started := time.Now()
	got, err := s.Section(t.Context(), "u", Now)
	if err != nil || time.Since(started) > 2*time.Second {
		t.Fatalf("%v after %v", err, time.Since(started))
	}
	if !slices.Equal(got.Skipped, []string{"the deaf one", "the broken one", "the half one"}) || !slices.Equal(got.Checked, []string{"one thing"}) {
		t.Errorf("skipped %q, checked %q", got.Skipped, got.Checked)
	}
	if len(got.Items) != 2 || got.Items[0].Key != "half" || got.Items[1].Key != "ok" {
		t.Errorf("%+v", got.Items)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := s.Section(ctx, "u", Now); !errors.Is(err, context.Canceled) {
		t.Errorf("a reader who left: %v", err)
	}
}

func TestSectionLimit(t *testing.T) {
	s := &Service{timeout: time.Second, clock: time.Now, providers: []Provider{{Ideas, "many", func(context.Context, string, time.Time) (Found, error) {
		return Found{Items: []Item{{Key: "d", Rank: 4}, {Key: "a", Rank: 1}, {Key: "c", Rank: 3}, {Key: "b", Rank: 2}, {Key: "e", Rank: 5}}}, nil
	}}}}
	got, err := s.Section(t.Context(), "u", Ideas)
	if err != nil || got.More != 2 || len(got.Items) != 3 || got.Items[0].Key != "a" || got.Items[2].Key != "c" {
		t.Errorf("%+v %v", got, err)
	}
}

func TestHours(t *testing.T) {
	got, err := (&Service{}).hours(t.Context(), "", time.Date(2026, 12, 25, 3, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	var off []string
	for _, h := range got.Markets {
		if h.DayOff {
			off = append(off, h.Venue)
		}
	}
	if len(got.Markets) != len(venues) || !slices.Contains(off, market.HKEX) || !slices.Contains(off, market.KRX) || slices.Contains(off, market.TSE) {
		t.Errorf("Christmas day in Asia: %+v", got.Markets)
	}
}

// What is wrong with the watching itself is Now's business, and no account's.
func TestWatchingItems(t *testing.T) {
	at := time.Date(2026, 7, 20, 12, 0, 0, 0, time.UTC)
	gap := bellItems([]alerts.Notification{{ID: "server_gap:1", Kind: "server_gap", Title: "Foretrade was off", Body: "b", Link: "/today", At: at}}, at, true)
	if len(gap) != 1 || gap[0].Kind != "server_gap" || gap[0].Level != Careful || gap[0].Account != "" {
		t.Fatalf("%+v", gap)
	}
	token := []alerts.Notification{{ID: "access_token:1", Kind: "access_token", Title: "New access token", Link: "/account#access-tokens", At: at}}
	if got := bellItems(token, at, true); len(got) != 1 || got[0].Kind != "access_token" || got[0].Level != Careful || got[0].Account != "" || !got[0].Quotes() {
		t.Fatalf("a new access token: %+v", got)
	}
	if items := backupItems(backups.Status{LastAt: &at}, at); items != nil {
		t.Fatalf("a good backup is no item: %+v", items)
	}
	old := at.Add(-9 * day)
	for problem, want := range map[string]string{backups.Never: "No backup of this server is known", backups.Failed: "The last backup of this server failed",
		backups.Old: "The last backup of this server is 9 days old"} {
		items := backupItems(backups.Status{LastAt: &old, Problem: problem}, at)
		if len(items) != 1 || items[0].Text != want || items[0].Level != Careful || !strings.Contains(items[0].Detail, ".env") {
			t.Errorf("%s: %+v", problem, items)
		}
	}
}

func TestHealthProviders(t *testing.T) {
	e := apptest.New(t, Register, apptest.Options{})
	s, ctx := New(e.Deps), context.Background()
	other := storetest.User(t, e.DB)
	for _, sql := range []string{"update users set created_at = now() - interval '30 days'",
		`insert into notification_health (user_id, channel, failed_at, error, fails) values ('` + e.User + `', 'email', now(), 'The email service is busy.', 2)`,
		`insert into notification_outbox (user_id, channel, title, body, path, tag, urgency, happened_at, due_at, next_at, attempts, error)
			values ('` + e.User + `', 'email', 't', 'b', '/', 'x:1', 'normal', now(), now(), now(), 2, 'throttled')`} {
		if _, err := e.DB.Exec(ctx, sql); err != nil {
			t.Fatal(err)
		}
	}
	if f, err := s.delivery(ctx, e.User, time.Now()); err != nil || len(f.Items) != 1 || f.Items[0].Text != "Notifications are not getting through by email" ||
		f.Items[0].Detail != "The email service is busy. 1 message is waiting and will be tried again." {
		t.Fatalf("%+v %v", f, err)
	}
	if f, err := s.delivery(ctx, other, time.Now()); err != nil || len(f.Items) != 0 {
		t.Fatalf("another's: %+v %v", f, err)
	}
	if f, err := s.backup(ctx, e.User, time.Now()); err != nil || len(f.Items) != 0 {
		t.Fatalf("not an admin: %+v %v", f, err)
	}
	if _, err := e.DB.Exec(ctx, "update users set role = 'admin' where id = $1", e.User); err != nil {
		t.Fatal(err)
	}
	if f, err := s.backup(ctx, e.User, time.Now()); err != nil || len(f.Items) != 1 {
		t.Fatalf("admin: %+v %v", f, err)
	}
}
