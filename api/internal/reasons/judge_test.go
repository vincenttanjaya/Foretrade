package reasons

import (
	"strings"
	"testing"
	"time"

	"github.com/vincenttanjaya/Foretrade/api/internal/value"
)

var today = time.Date(2027, 3, 10, 12, 0, 0, 0, time.UTC)

func ptr[T any](v T) *T { return &v }

func fig(key, unit string, v float64, to string) value.Figure {
	return value.Figure{Key: key, Label: key, Value: &v, Unit: unit, Text: value.Say(key, unit, v), To: to}
}

// kept is a good company as a reason was saved with it on 23 December 2026.
func kept() value.Basis {
	return value.Basis{Currency: "USD", Accounts: "USD", PriceDate: "2026-12-23", Business: value.PartSum{Verdict: "pass", Passed: 6, Made: 7},
		Trap: []value.Warning{{Key: "margins", Label: "Margins are shrinking", State: "clear", Text: "They hold."}, {Key: "restatement", Label: "Corrected", State: "unknown", Text: "Not checked."}},
		Figures: []value.Figure{fig("price", "USD", 100, "2026-12-23"), fig("pe", "x", 16, "2026-12-23"), fig("eps", "USD", 6, "2026-09-30"), fig("revenue", "USD", 4e9, "2026-09-30"),
			fig("margin", "%", 20, "2026-09-30"), fig("netDebt", "USD", 2e9, "2026-09-30")}}
}

// set changes one figure; a "to" of "" leaves the day.
func set(b value.Basis, key string, v float64, to string) value.Basis {
	b.Figures = append([]value.Figure(nil), b.Figures...)
	for i, f := range b.Figures {
		if f.Key == key {
			if to == "" {
				to = f.To
			}
			n := fig(key, f.Unit, v, to)
			b.Figures[i] = n
		}
	}
	return b
}

func missing(b value.Basis, key, why string) value.Basis {
	b.Figures = append([]value.Figure(nil), b.Figures...)
	for i, f := range b.Figures {
		if f.Key == key {
			b.Figures[i] = value.Figure{Key: key, Label: f.Label, Unit: f.Unit, Why: why}
		}
	}
	return b
}

// fresh is the same company read again yesterday, price and all.
func fresh() value.Basis {
	b := set(set(kept(), "price", 100, "2027-03-09"), "pe", 16, "2027-03-09")
	b.PriceDate = "2027-03-09"
	return b
}

// reported is fresh after another quarter with the same numbers.
func reported() value.Basis {
	b := fresh()
	for _, k := range []string{"eps", "revenue", "margin", "netDebt"} {
		f, _ := b.Figure(k)
		b = set(b, k, *f.Value, "2026-12-31")
	}
	return b
}

func trap(b value.Basis, key, state string) value.Basis {
	b.Trap = append([]value.Warning(nil), b.Trap...)
	for i := range b.Trap {
		if b.Trap[i].Key == key {
			b.Trap[i].State = state
		}
	}
	return b
}

func at(b value.Basis) present { return present{company: true, basis: b} }

func one(kind string, v float64) []Condition {
	return []Condition{{ID: "c1", Kind: kind, Value: &v, Label: kind}}
}

func TestState(t *testing.T) {
	worse := reported()
	worse.Business = value.PartSum{Verdict: "mixed", Passed: 4, Made: 7}
	blind := reported()
	blind.Business = value.PartSum{Verdict: "unknown"}
	for _, x := range []struct {
		name  string
		side  string
		conds []Condition
		now   value.Basis
		want  string
		says  string // in the headline or the reasons
	}{
		{"nothing new", Long, nil, fresh(), StillTrue, "No new report since"},
		{"a report that holds up", Long, nil, reported(), StillTrue, "hold up"},
		{"only the price fell", Long, nil, set(fresh(), "price", 60, ""), StillTrue, "Only the price moved: it fell 40%. A price against you is not by itself a broken reason"},
		{"only the price rose", Long, nil, set(fresh(), "price", 130, ""), StillTrue, "Only the price moved: it rose 30%."},
		{"the price fell and the user said so", Long, one(PriceBelow, 80), set(fresh(), "price", 60, ""), Broken, "has happened"},
		{"the price is near the line, not over", Long, one(PriceBelow, 80), set(fresh(), "price", 81, ""), StillTrue, ""},
		{"a short's line", Short, one(PriceAbove, 120), set(fresh(), "price", 121, ""), Broken, ""},
		{"earnings a little lower", Long, nil, set(reported(), "eps", 5.8, ""), StillTrue, ""},
		{"earnings clearly lower", Long, nil, set(reported(), "eps", 5.4, ""), Weakening, "eps: USD 6 then, USD 5.4 now."},
		{"earnings clearly lower help a short", Short, nil, set(reported(), "eps", 5.4, ""), StillTrue, ""},
		{"earnings clearly higher weaken a short", Short, nil, set(reported(), "eps", 7, ""), Weakening, ""},
		{"a loss", Long, nil, set(reported(), "eps", -1, ""), Weakening, ""},
		{"the margin slips", Long, nil, set(reported(), "margin", 17.5, ""), Weakening, "margin"},
		{"a new warning", Long, nil, trap(reported(), "margins", "raised"), Weakening, "New warning: Margins are shrinking."},
		{"the business answer drops", Long, nil, worse, Weakening, "from yes to partly"},
		{"it cannot be judged any more", Long, nil, blind, CantTell, "Too few figures"},
		{"no earnings now", Long, nil, missing(reported(), "eps", "The source has none."), CantTell, "The source has none."},
		{"a condition nobody can check", Long, one(DebtRise, 25), missing(reported(), "netDebt", "No debt figures."), CantTell, "Net debt is missing now. No debt figures."},
		{"worse beats unknown", Long, one(DebtRise, 25), missing(set(reported(), "eps", 5, ""), "netDebt", "No debt figures."), Weakening, "No debt figures."},
		{"broken beats all", Long, append(one(DebtRise, 25), one(EarningsFall, 10)...), missing(set(reported(), "eps", 5, ""), "netDebt", "None."), Broken, "earnings_fall"},
		{"an old close", Long, nil, set(fresh(), "price", 100, "2027-02-01"), CantTell, "too old to tell"},
		{"a report is overdue", Long, nil, set(set(fresh(), "eps", 6, "2026-03-31"), "revenue", 4e9, "2026-03-31"), CantTell, "A later report is missing"},
	} {
		r := judge(kept(), "2026-12-23", x.side, x.conds, at(x.now), today)
		all := r.Headline + " " + strings.Join(r.Why, " ")
		if r.State != x.want || !strings.Contains(all, x.says) {
			t.Errorf("%s: %s, want %s\n  %s", x.name, r.State, x.want, all)
		}
		if again := judge(kept(), "2026-12-23", x.side, x.conds, at(x.now), today); again.Headline != r.Headline || strings.Join(again.Why, "") != strings.Join(r.Why, "") {
			t.Errorf("%s: two answers from one input", x.name)
		}
	}
}

func TestConditions(t *testing.T) {
	cash := set(kept(), "netDebt", -1e9, "")
	for _, x := range []struct {
		name string
		c    Condition
		then value.Basis
		now  value.Basis
		want string
		says string
	}{
		{"earnings within the limit", Condition{Kind: EarningsFall, Value: ptr(20.0)}, kept(), set(reported(), "eps", 5, ""), Holding, "USD 6 then, USD 5 now (to 31 Dec 2026), −17%"},
		{"earnings past the limit", Condition{Kind: EarningsFall, Value: ptr(10.0)}, kept(), set(reported(), "eps", 5, ""), Broken, ""},
		{"earnings turn to a loss", Condition{Kind: EarningsFall, Value: ptr(90.0)}, kept(), set(reported(), "eps", -0.1, ""), Broken, "now negative"},
		{"margin in points, not percent", Condition{Kind: MarginFall, Value: ptr(3.0)}, kept(), set(reported(), "margin", 17.5, ""), Holding, "−2.5 points"},
		{"margin past the limit", Condition{Kind: MarginFall, Value: ptr(2.0)}, kept(), set(reported(), "margin", 17.5, ""), Broken, ""},
		{"debt within", Condition{Kind: DebtRise, Value: ptr(25.0)}, kept(), set(reported(), "netDebt", 2.4e9, ""), Holding, "+20%"},
		{"debt past", Condition{Kind: DebtRise, Value: ptr(25.0)}, kept(), set(reported(), "netDebt", 2.6e9, ""), Broken, ""},
		{"still more cash than debt", Condition{Kind: DebtRise, Value: ptr(25.0)}, cash, set(reported(), "netDebt", -1e8, ""), Holding, "less cash"},
		{"from cash into debt", Condition{Kind: DebtRise, Value: ptr(25.0)}, cash, set(reported(), "netDebt", 1e8, ""), Broken, "now in debt"},
		{"a warning is clear", Condition{Kind: Warns, Key: "margins"}, kept(), reported(), Holding, "They hold."},
		{"a warning is raised", Condition{Kind: Warns, Key: "margins"}, kept(), trap(reported(), "margins", "raised"), Broken, ""},
		{"a warning is no longer measured", Condition{Kind: Warns, Key: "margins"}, kept(), trap(reported(), "margins", "unknown"), CantTell, ""},
		{"a warning nobody knows", Condition{Kind: Warns, Key: "gone"}, kept(), reported(), CantTell, ""},
		{"its day", Condition{Kind: DatePasses, Date: "2027-03-10"}, kept(), reported(), Holding, "That is today."},
		{"the day after", Condition{Kind: DatePasses, Date: "2027-03-09"}, kept(), reported(), Broken, "9 Mar 2027 has passed."},
		{"exactly at the line", Condition{Kind: PriceBelow, Value: ptr(100.0)}, kept(), fresh(), Holding, "0% away"},
		{"no price", Condition{Kind: PriceBelow, Value: ptr(90.0)}, kept(), missing(fresh(), "price", "No quote."), CantTell, "No quote."},
		{"another currency", Condition{Kind: EarningsFall, Value: ptr(10.0)}, kept(), func() value.Basis {
			b := reported()
			b.Figures = append([]value.Figure(nil), b.Figures...)
			b.Figures[2] = fig("eps", "EUR", 5, "2026-12-31")
			return b
		}(), CantTell, "given in EUR now, not USD"},
	} {
		got := judge(x.then, "2026-12-23", Long, []Condition{x.c}, at(x.now), today).Conditions[0]
		if got.State != x.want || !strings.Contains(got.Text, x.says) {
			t.Errorf("%s: %s %q, want %s %q", x.name, got.State, got.Text, x.want, x.says)
		}
	}
}

// A figure the source corrected is told as such. When the answer hangs on
// which one is used, nobody can tell; a correction alone is not a decline.
func TestCorrectedFigure(t *testing.T) {
	again := func(eps float64) present {
		p := at(set(reported(), "eps", 4.5, ""))
		p.again = func(key, to string) (float64, bool) {
			if key == value.FigEPS && to == "2026-09-30" {
				return eps, true
			}
			return 0, false
		}
		return p
	}
	r := judge(kept(), "", Long, one(EarningsFall, 20), again(4.5), today)
	if r.State != CantTell || !strings.Contains(r.Conditions[0].Text, "for 30 Sep 2026 it now says USD 4.5") {
		t.Errorf("only the correction moved it: %s %+v", r.State, r.Conditions[0])
	}
	if r = judge(kept(), "", Long, one(EarningsFall, 20), again(5.9), today); r.State != Broken {
		t.Errorf("both figures say so: %s", r.State)
	}
	if r = judge(kept(), "", Long, one(EarningsFall, 20), again(6.05), today); r.Conditions[0].State != Broken || strings.Contains(r.Conditions[0].Text, "corrected") {
		t.Errorf("rounding is no correction: %+v", r.Conditions[0])
	}
}

// A split changes no reason: kept prices, earnings and lines are put on today's shares.
func TestSplit(t *testing.T) {
	now := set(set(reported(), "price", 11, ""), "eps", 0.6, "")
	p := at(now)
	p.split = func(since string) float64 {
		if since != "2026-12-23" {
			t.Errorf("since %q", since)
		}
		return 10
	}
	r := judge(kept(), "2026-12-24", Long, append(one(PriceBelow, 90), one(EarningsFall, 10)...), p, today)
	if r.State != StillTrue || r.Facts[0].Then.Text != "USD 10.00" || r.Facts[0].ChangeText != "+10%" || !strings.Contains(r.Conditions[0].Text, "USD 9.00 on today's shares") {
		t.Errorf("%s %+v %+v", r.State, r.Facts[0], r.Conditions)
	}
	if p.basis = set(now, "price", 8.9, ""); judge(kept(), "", Long, one(PriceBelow, 90), p, today).State != Broken {
		t.Error("the line is on today's shares too")
	}
}

// What broke stays broken, and what it says now is told beside it.
func TestBrokenStays(t *testing.T) {
	c := one(PriceBelow, 90)
	c[0].BrokenOn, c[0].BrokenAs = "2027-02-01", "USD 85.00 on 1 Feb 2027."
	r := judge(kept(), "", Long, c, at(fresh()), today)
	if r.State != Broken || r.Conditions[0].Text != "It broke on 1 Feb 2027. USD 85.00 on 1 Feb 2027. Now: USD 100.00 on 9 Mar 2027, 11% away from your line." {
		t.Errorf("%s %q", r.State, r.Conditions[0].Text)
	}
}

func TestMarketWithoutAccounts(t *testing.T) {
	coin := func(price float64) value.Basis {
		return value.Basis{Currency: "USD", PriceDate: "2027-03-10", Figures: []value.Figure{fig("price", "USD", price, "2027-03-10")}}
	}
	for _, x := range []struct {
		conds []Condition
		now   float64
		want  string
	}{{nil, 90_000, CantTell}, {one(PriceBelow, 80_000), 90_000, StillTrue}, {one(PriceBelow, 80_000), 79_000, Broken}} {
		r := judge(coin(100_000), "", Long, x.conds, present{basis: coin(x.now)}, today)
		if r.State != x.want || r.OnlyPrice || len(r.Answers) != 0 {
			t.Errorf("%v at %v: %+v", x.conds, x.now, r)
		}
	}
}
