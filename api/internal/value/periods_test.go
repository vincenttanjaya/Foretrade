package value

import (
	"encoding/json"
	"math"
	"os"
	"testing"
	"time"

	"github.com/vincenttanjaya/Foretrade/api/internal/yahoo"
)

func date(s string) time.Time {
	t, err := time.Parse(time.DateOnly, s)
	if err != nil {
		panic(err)
	}
	return t
}

func recorded(t *testing.T, name string) accounts {
	t.Helper()
	raw, err := os.ReadFile("testdata/companyfacts-" + name + ".json")
	if err != nil {
		t.Fatal(err)
	}
	var doc companyFacts
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	return fromSEC(doc, date("2026-12-24"))
}

func about(got, want float64) bool { return math.Abs(got-want) <= 1e-3*math.Max(1, math.Abs(want)) }

// Recorded companyfacts documents (public domain figures from a recorded test
// suite, not a live request), against numbers the companies published.
func TestRecordedFilers(t *testing.T) {
	now := date("2026-12-24")
	aapl := recorded(t, "aapl")
	b := newBook(aapl.Facts, nil)
	rev := b.flows(cRevenue, now)
	// Apple's year ends in late September and no filing states its fourth quarter.
	q4, ok := matching(rev, span{Start: date("2025-06-29"), End: date("2025-09-27")}, date("2025-09-27"))
	if !ok || !about(q4.V, 102.466e9) || !q4.Derived {
		t.Fatalf("Apple Q4 = year − nine months: %+v %v", q4, ok)
	}
	ttm, ok := latestYear(rev)
	if !ok || !about(ttm.V, (416.161+364.357-313.695)*1e9) || ttm.End != date("2026-06-27") || ttm.Filed != date("2026-07-31") {
		t.Fatalf("Apple's twelve months to June 2026: %+v %v", ttm, ok)
	}
	// Cash flows are filed year to date only: the second quarter is a difference.
	q2, ok := matching(b.flows(cCFO, now), span{Start: date("2025-12-28"), End: date("2026-03-28")}, date("2026-03-28"))
	if !ok || !about(q2.V, (82.627-53.925)*1e9) {
		t.Fatalf("Apple's Q2 cash flow: %+v %v", q2, ok)
	}
	// Point in time: the day before the June quarter was filed it did not exist.
	if y, _ := latestYear(b.flows(cRevenue, date("2026-07-30"))); y.End != date("2026-03-28") {
		t.Fatalf("a quarter was known before it was filed: %+v", y)
	}

	nvda := recorded(t, "nvda")
	split := yahoo.Split{At: date("2024-06-10"), Ratio: 10}
	b = newBook(nvda.Facts, []yahoo.Split{split})
	// Filed before the 10-for-1 split as 2.48, after it as 0.25: one basis either way.
	for _, asOf := range []string{"2023-09-15", "2026-12-24"} {
		q, ok := matching(b.flows(cEPS, date(asOf)), span{Start: date("2023-05-01"), End: date("2023-07-30")}, date("2023-07-30"))
		if !ok || math.Abs(q.V-0.248) > 0.003 {
			t.Fatalf("NVDA's quarter as of %s: %+v %v", asOf, q, ok)
		}
	}
	if y, ok := latestYear(b.flows(cEPS, now)); !ok || math.Abs(y.V-(4.90+4.85-1.84)) > 0.001 || y.End != date("2026-07-26") {
		t.Fatalf("NVDA's twelve-month EPS: %+v %v", y, ok)
	}
	if y, ok := latestYear(newBook(recorded(t, "snow").Facts, nil).flows(cEPS, now)); !ok || y.V >= 0 {
		t.Fatalf("Snowflake loses money: %+v %v", y, ok)
	}
	if a := recorded(t, "googl"); a.Currency != "USD" || len(newBook(a.Facts, nil).flows(cShares, now)) == 0 {
		t.Fatalf("Alphabet has several share classes and one diluted count: %s", a.Currency)
	}
	lpa := recorded(t, "lpa") // an IFRS filer
	if y, ok := latestYear(newBook(lpa.Facts, nil).flows(cRevenue, now)); !ok || lpa.Currency != "USD" || y.V <= 0 {
		t.Fatalf("an IFRS filer: %+v %v %s", y, ok, lpa.Currency)
	}
}

func rawf(start, end string, v float64, filed string) rawFact {
	return rawFact{Start: start, End: end, Val: v, Filed: filed, Form: "10-Q"}
}

func TestRestatementCountsFromItsFiling(t *testing.T) {
	doc := companyFacts{Facts: map[string]map[string]tagData{"us-gaap": {
		"NetIncomeLoss": {Units: map[string][]rawFact{"USD": {
			rawf("2024-01-01", "2024-12-31", 100, "2025-02-20"),
			rawf("2024-01-01", "2024-12-31", 100, "2025-05-01"),
			rawf("2024-01-01", "2024-12-31", 60, "2025-09-10"), // restated
		}}},
	}}}
	a := fromSEC(doc, date("2026-01-01"))
	if n := len(a.Facts); n != 2 {
		t.Fatalf("%d facts: an unchanged repeat adds nothing", n)
	}
	b := newBook(a.Facts, nil)
	for day, want := range map[string]float64{"2025-02-20": 100, "2025-09-09": 100, "2025-09-10": 60} {
		if y, ok := latestYear(b.flows(cNet, date(day))); !ok || y.V != want {
			t.Errorf("as of %s: %+v, want %v", day, y, want)
		}
	}
	if _, ok := latestYear(b.flows(cNet, date("2025-02-19"))); ok {
		t.Error("the year was known before it was filed")
	}
}

func TestTagChoice(t *testing.T) {
	year := func(y string, v float64) rawFact { return rawf(y+"-01-01", y+"-12-31", v, y+"-12-31") }
	doc := companyFacts{Facts: map[string]map[string]tagData{"us-gaap": {
		// The old tag stopped in 2023 and agrees with the current one where they overlap; the third measures a part.
		"Revenues": {Units: map[string][]rawFact{"USD": {year("2022", 90), year("2023", 100)}}},
		"RevenueFromContractWithCustomerExcludingAssessedTax": {Units: map[string][]rawFact{"USD": {year("2023", 100.5), year("2024", 120)}}},
		"SalesRevenueNet": {Units: map[string][]rawFact{"USD": {year("2021", 40), year("2023", 50)}}},
		"NetIncomeLoss":   {Units: map[string][]rawFact{"CNY": {year("2023", 7), year("2024", 8)}, "USD": {year("2024", 1.1)}}},
	}}}
	a := fromSEC(doc, date("2025-06-01"))
	if a.Currency != "CNY" {
		t.Fatalf("books are kept in CNY, with one year translated: %s", a.Currency)
	}
	delete(doc.Facts["us-gaap"], "NetIncomeLoss")
	doc.Facts["us-gaap"]["NetIncomeLoss"] = tagData{Units: map[string][]rawFact{"USD": {year("2024", 1)}}}
	got := map[string]float64{}
	for _, f := range fromSEC(doc, date("2025-06-01")).Facts {
		if f.Concept == cRevenue {
			got[f.End.Format("2006")] = f.Value
		}
	}
	if len(got) != 3 || got["2022"] != 90 || got["2023"] != 100.5 || got["2024"] != 120 {
		t.Fatalf("revenue %v", got)
	}
}

func TestDebtAndCashAddUp(t *testing.T) {
	bal := func(v float64) tagData {
		return tagData{Units: map[string][]rawFact{"USD": {{End: "2025-12-31", Val: v, Filed: "2026-02-01"}}}}
	}
	doc := companyFacts{Facts: map[string]map[string]tagData{"us-gaap": {
		"NetIncomeLoss": {Units: map[string][]rawFact{"USD": {rawf("2025-01-01", "2025-12-31", 1, "2026-02-01")}}},
		"LongTermDebt":  bal(95), "LongTermDebtNoncurrent": bal(80), "LongTermDebtCurrent": bal(15), "CommercialPaper": bal(5),
		"CashAndCashEquivalentsAtCarryingValue": bal(30), "MarketableSecuritiesCurrent": bal(12),
	}}}
	b := newBook(fromSEC(doc, date("2026-06-01")).Facts, nil)
	if d, ok := b.balance(cDebt, date("2026-06-01")); !ok || d.V != 100 {
		t.Errorf("debt %+v: long-term 80 + current 15 + paper 5, the total line not added twice", d)
	}
	if c, ok := b.balance(cCash, date("2026-06-01")); !ok || c.V != 42 {
		t.Errorf("cash %+v", c)
	}
}

// Yahoo's own shapes, from the answers in internal/yahoo/testdata.
func yahooFacts(t *testing.T, symbol string, now time.Time) ([]Fact, string) {
	t.Helper()
	return fromYahoo(yahooPoints(t, symbol), now)
}

func TestYahooPeriods(t *testing.T) {
	now := date("2026-12-24")
	mu, ccy := yahooFacts(t, "MU", now)
	b := newBook(mu, nil)
	y, ok := latestYear(b.flows(cEPS, now))
	if !ok || ccy != "USD" || math.Abs(y.V-(74.33+41.19-4.60)) > 0.01 || y.End != date("2026-11-30") || !y.Estimated {
		t.Fatalf("Micron's twelve months cross its August year end: %+v %v", y, ok)
	}
	if inc, ok := latestYear(b.flows(cNet, now)); !ok || inc.End != date("2026-08-31") {
		t.Fatalf("net income reaches August only: %+v", inc)
	}
	cap, _ := yahooFacts(t, "9CI.SI", now)
	b = newBook(cap, nil)
	if y, ok := latestYear(b.flows(cRevenue, now)); !ok || y.End != date("2025-12-31") || y.V != 2133000000 {
		t.Fatalf("a half-year reporter falls back to its last year: %+v %v", y, ok)
	}
	if d, ok := b.balance(cDebt, now); !ok || d.End != date("2026-06-30") {
		t.Fatalf("its newest balance: %+v", d)
	}
	if capex := latestOf(t, b.flows(cCapex, now)); capex.V != 12000000 {
		t.Fatalf("capex is a positive outflow: %+v", capex)
	}
	// A quarter Yahoo sent before our estimate of its publication is public: we read it.
	for _, f := range mu {
		if f.Filed.After(now) {
			t.Fatalf("filed in the future: %+v", f)
		}
	}
}

func latestOf(t *testing.T, s []span) span {
	t.Helper()
	y, ok := latestYear(s)
	if !ok {
		t.Fatal("no year")
	}
	return y
}

func TestGapsAreNotATwelveMonths(t *testing.T) {
	q := func(start, end string, v float64) Fact {
		return Fact{Concept: cEPS, Start: date(start), End: date(end), Value: v, Filed: date(end)}
	}
	// Four quarters, one missing in the middle (as Tencent's look on Yahoo).
	b := newBook([]Fact{q("2025-01-01", "2025-03-31", 1), q("2025-04-01", "2025-06-30", 1), q("2025-10-01", "2025-12-31", 1),
		q("2026-01-01", "2026-03-31", 1)}, nil)
	if y, ok := latestYear(b.flows(cEPS, date("2026-12-01"))); ok {
		t.Fatalf("a year with a hole in it: %+v", y)
	}
}

func TestMergeYahooKeepsHistory(t *testing.T) {
	old := Fact{Concept: cEPS, Start: date("2024-01-01"), End: date("2024-12-31"), Value: 10, Filed: date("2025-04-10"), Basis: date("2025-04-10")}
	again := old
	again.Value, again.Filed, again.Basis = 1, date("2025-04-10"), date("2026-01-01") // restated for a 10-for-1 split
	fresh := Fact{Concept: cEPS, Start: date("2025-01-01"), End: date("2025-12-31"), Value: 1.2, Filed: date("2026-01-01"), Basis: date("2026-01-01")}
	gone := Fact{Concept: cEPS, Start: date("2020-01-01"), End: date("2020-12-31"), Value: 5, Filed: date("2021-04-10"), Basis: date("2025-04-10")}
	got := mergeYahoo([]Fact{gone, old}, []Fact{again, fresh})
	b := newBook(got, []yahoo.Split{{At: date("2025-08-01"), Ratio: 10}})
	want := map[string]float64{"2020-12-31": 0.5, "2024-12-31": 1, "2025-12-31": 1.2}
	for _, s := range b.flows(cEPS, date("2026-06-01")) {
		if w, ok := want[s.End.Format(time.DateOnly)]; !ok || !about(s.V, w) {
			t.Errorf("%+v", s)
		}
	}
	if len(got) != 3 {
		t.Errorf("%d facts", len(got))
	}
}

func TestMonthsBefore(t *testing.T) {
	for _, c := range []struct {
		end    string
		months int
		want   string
	}{{"2026-08-31", 12, "2025-09-01"}, {"2026-02-28", 3, "2025-12-01"}, {"2025-12-31", 6, "2025-07-01"}, {"2026-04-26", 3, "2026-01-27"}} {
		if got := monthsBefore(date(c.end), c.months); got != date(c.want) {
			t.Errorf("%s − %d months = %s, want %s", c.end, c.months, got.Format(time.DateOnly), c.want)
		}
	}
}

func TestSECOffWithoutContact(t *testing.T) {
	for ua, on := range map[string]bool{"": false, "Mozilla/5.0": false, "foretrade": false, "desk me@localhost": false,
		"Foretrade desk ops@example.com": true} {
		if got := newEdgar(ua, ""); (got != nil) != on {
			t.Errorf("SEC_USER_AGENT %q: on = %v", ua, got != nil)
		}
	}
}

// Read from Yahoo on 2026-12-25: Pfizer's September quarter had its net income
// weeks before its per-share figure and share count.
func TestMissingEPSIsWorkedOutFromNetIncome(t *testing.T) {
	q := func(item, end string, v float64) yahoo.FundamentalPoint {
		return yahoo.FundamentalPoint{Item: item, Months: 3, End: date(end), Value: v, Currency: "USD"}
	}
	june := []yahoo.FundamentalPoint{q("NetIncomeCommonStockholders", "2026-06-30", -248e6), q("DilutedEPS", "2026-06-30", -0.04), q("DilutedAverageShares", "2026-06-30", 5.699e9)}
	sept := q("NetIncomeCommonStockholders", "2026-09-30", 3.242e9)
	eps := func(facts []Fact) *Fact {
		for _, f := range facts {
			if f.Concept == cEPS && f.End.Equal(date("2026-09-30")) {
				return &f
			}
		}
		return nil
	}
	first, _ := fromYahoo(append(june, sept), today)
	got := eps(first)
	if got == nil || math.Abs(got.Value-0.569) > 0.001 || got.Form != perShareForm {
		t.Fatalf("%+v", got)
	}
	real, _ := fromYahoo(append(june, sept, q("DilutedEPS", "2026-09-30", 0.56)), today)
	if f := eps(mergeYahoo(first, real)); f.Value != 0.56 || f.Form != "" {
		t.Fatalf("Yahoo's own figure replaces ours: %+v", f)
	}
	if f := eps(mergeYahoo(real, first)); f.Value != 0.56 {
		t.Fatalf("ours never replaces Yahoo's: %+v", f)
	}
	// An ADR whose share count is of ordinary shares: the quarter before disagrees, so nothing is worked out.
	june[2].Value *= 5
	if facts, _ := fromYahoo(append(june, sept, q("DilutedEPS", "2026-03-31", 0.47)), today); eps(facts) != nil {
		t.Fatalf("%+v", eps(facts))
	}
}
