package value

import (
	"math"
	"slices"
	"time"

	"github.com/vincenttanjaya/Foretrade/api/internal/yahoo"
)

// The statement lines the measures need, whatever a source calls them. All are
// in the accounts' currency. Capex is a positive outflow.
const (
	cRevenue   = "revenue"
	cOperating = "operatingIncome"
	cPretax    = "pretaxIncome"
	cTax       = "tax"
	cInterest  = "interestExpense"
	cNet       = "netIncome" // to common shareholders
	cEPS       = "eps"       // diluted
	cShares    = "shares"    // diluted average
	cCFO       = "operatingCashFlow"
	cCapex     = "capex"
	cDA        = "depreciation"
	cCash      = "cash" // with short-term investments
	cDebt      = "debt"
	cEquity    = "equity"
)

// Sources of a company's accounts.
const (
	srcYahoo = "yahoo"
	srcSEC   = "sec"
)

// Fact is one reported figure: a flow over Start..End, or a balance on End
// (Start == End).
type Fact struct {
	Concept    string    `json:"concept"`
	Start      time.Time `json:"start"`
	End        time.Time `json:"end"`
	Value      float64   `json:"value"`
	Filed      time.Time `json:"filed"`          // when the public could first read it
	Estimated  bool      `json:"estimated"`      // Filed is our estimate: the source does not say
	Basis      time.Time `json:"basis"`          // per-share figures are on the share count of this day
	Form       string    `json:"form,omitempty"` // "10-Q"; "" from Yahoo
	Accession  string    `json:"accession,omitempty"`
	SourceName string    `json:"tag,omitempty"` // the source's own name for the line
}

func (f Fact) balance() bool { return f.Start.Equal(f.End) }

// Yahoo says when a period ended, not when its figures came out. Those dates
// are estimated late rather than early, so a past P/E never uses a figure
// before a reader could have had it: 100 days after a year end, 60 after any
// other period (the usual deadlines are 60 to 90 days and 40 to 60).
const (
	yearLag    = 100 * day
	interimLag = 60 * day
	day        = 24 * time.Hour
)

var yahooConcepts = map[string]string{"TotalRevenue": cRevenue, "OperatingIncome": cOperating, "PretaxIncome": cPretax,
	"TaxProvision": cTax, "InterestExpense": cInterest, "NetIncomeCommonStockholders": cNet, "DilutedEPS": cEPS,
	"DilutedAverageShares": cShares, "OperatingCashFlow": cCFO, "CapitalExpenditure": cCapex, "ReconciledDepreciation": cDA,
	"CashCashEquivalentsAndShortTermInvestments": cCash, "TotalDebt": cDebt, "StockholdersEquity": cEquity}

// basicOf fills in for a line a loss-making or Asian filer leaves empty.
var basicOf = map[string]string{"DilutedEPS": "BasicEPS", "DilutedAverageShares": "BasicAverageShares", "OperatingIncome": "EBIT"}

// fromYahoo turns Yahoo's points into facts read at now, with the currency
// most of them are in. A point in another currency is left out, never mixed.
func fromYahoo(points []yahoo.FundamentalPoint, now time.Time) (facts []Fact, currency string) {
	count := map[string]int{}
	type key struct {
		item   string
		annual bool
		end    time.Time
	}
	have := map[key]bool{}
	for _, p := range points {
		count[p.Currency]++
		have[key{p.Item, p.Annual, p.End}] = true
	}
	for ccy, n := range count {
		if ccy != "" && (n > count[currency] || n == count[currency] && ccy < currency) {
			currency = ccy
		}
	}
	for _, p := range points {
		item := p.Item
		for full, basic := range basicOf {
			if item == basic && !have[key{full, p.Annual, p.End}] {
				item = full
			}
		}
		concept := yahooConcepts[item]
		if concept == "" || p.Currency != currency {
			continue
		}
		f := Fact{Concept: concept, Start: p.End, End: p.End, Value: p.Value, Basis: now, Estimated: true, SourceName: p.Item}
		switch concept {
		case cCash, cDebt, cEquity:
		default:
			months := p.Months
			if p.Annual {
				months = 12
			}
			if months <= 0 {
				months = 3
			}
			f.Start = monthsBefore(p.End, months)
		}
		if concept == cCapex {
			f.Value = math.Abs(f.Value)
		}
		lag := interimLag
		if p.Annual {
			lag = yearLag
		}
		f.Filed = p.End.Add(lag)
		if f.Filed.After(now) {
			f.Filed = now // read already, so public already
		}
		facts = append(facts, f)
	}
	sortFacts(facts)
	return facts, currency
}

// monthsBefore is the first day of the n-month period that ends on end:
// 2026-08-31 and 12 months → 2025-09-01.
func monthsBefore(end time.Time, n int) time.Time {
	next := end.AddDate(0, 0, 1)
	first := time.Date(next.Year(), next.Month()-time.Month(n), 1, 0, 0, 0, 0, time.UTC)
	last := first.AddDate(0, 1, -1).Day()
	return first.AddDate(0, 0, min(next.Day(), last)-1)
}

func sortFacts(f []Fact) {
	slices.SortStableFunc(f, func(a, b Fact) int {
		switch {
		case a.Concept != b.Concept:
			if a.Concept < b.Concept {
				return -1
			}
			return 1
		case !a.End.Equal(b.End):
			return a.End.Compare(b.End)
		case !a.Start.Equal(b.Start):
			return a.Start.Compare(b.Start)
		}
		return a.Filed.Compare(b.Filed)
	})
}

// mergeYahoo folds a fresh read into the stored facts. Yahoo serves only about
// five quarters and four years, so periods it no longer lists are kept. A
// period keeps the earliest date it was public; its value becomes the newest.
func mergeYahoo(stored, fresh []Fact) []Fact {
	type key struct {
		concept    string
		start, end time.Time
	}
	by := map[key]Fact{}
	for _, f := range stored {
		by[key{f.Concept, f.Start, f.End}] = f
	}
	for _, f := range fresh {
		k := key{f.Concept, f.Start, f.End}
		if old, ok := by[k]; ok && old.Filed.Before(f.Filed) {
			f.Filed = old.Filed
		}
		by[k] = f
	}
	out := make([]Fact, 0, len(by))
	for _, f := range by {
		out = append(out, f)
	}
	sortFacts(out)
	return out
}
