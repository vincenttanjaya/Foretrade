package value

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
)

// The SEC's EDGAR data APIs: every figure a US-listed company files, with the
// day it was filed. Free and keyless, but its fair-access rule asks automated
// readers to name a contact in the User-Agent and to stay under 10 requests a
// second, so the reader is off until the operator sets SEC_USER_AGENT.
//
// ponytail: checked against recorded companyfacts documents only (this project
// makes no live SEC request); company_tickers.json and submissions follow the
// SEC's documentation. An operator who turns it on should compare a few names.
const (
	edgarData    = "https://data.sec.gov"
	edgarWWW     = "https://www.sec.gov"
	edgarPace    = 200 * time.Millisecond // at most 5 requests a second
	edgarTimeout = 30 * time.Second
	edgarMaxBody = 64 << 20 // the largest filers' companyfacts are a few megabytes
	factYears    = 8        // how far back facts are kept
)

var errNoFiler = errors.New("value: the SEC has no filer or no tagged accounts for this ticker")

var contact = regexp.MustCompile(`[^\s@<>()]+@[^\s@<>()]+\.[A-Za-z]{2,}`)

// ValidUserAgent reports whether ua names a contact, as the SEC asks:
// "Your desk name you@example.com".
func ValidUserAgent(ua string) bool { return contact.MatchString(ua) && len(ua) <= 200 }

type edgar struct {
	ua        string
	data, www string
	hc        *http.Client
	pace      time.Duration

	mu   sync.Mutex
	next time.Time
	ciks map[string]int64 // ticker → CIK, read once per process run
	read time.Time
}

// newEdgar is nil without a valid contact: the caller then never asks.
// base replaces both hosts (tests).
func newEdgar(ua, base string) *edgar {
	ua = strings.TrimSpace(ua)
	if ua == "" {
		return nil
	}
	if !ValidUserAgent(ua) {
		slog.Warn("value: SEC_USER_AGENT must name a contact, for example \"Your desk you@example.com\"; the SEC reader stays off")
		return nil
	}
	e := &edgar{ua: ua, data: edgarData, www: edgarWWW, hc: &http.Client{Timeout: edgarTimeout}, pace: edgarPace}
	if base != "" {
		e.data, e.www, e.pace = strings.TrimRight(base, "/"), strings.TrimRight(base, "/"), 0
	}
	return e
}

func (e *edgar) get(ctx context.Context, url string, out any) error {
	e.mu.Lock()
	now := time.Now()
	wait := e.next.Sub(now)
	e.next = later(now, e.next).Add(e.pace)
	e.mu.Unlock()
	if wait > 0 {
		t := time.NewTimer(wait)
		defer t.Stop()
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-t.C:
		}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", e.ua) // Go adds Accept-Encoding: gzip and unpacks it
	resp, err := e.hc.Do(req)
	if err != nil {
		return fmt.Errorf("value: the SEC is unreachable: %w", err)
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusOK:
	case http.StatusNotFound:
		return errNoFiler
	default:
		return fmt.Errorf("value: the SEC answered HTTP %d", resp.StatusCode)
	}
	return json.NewDecoder(io.LimitReader(resp.Body, edgarMaxBody)).Decode(out)
}

// cik is the filer number of a US ticker, from the SEC's own list.
func (e *edgar) cik(ctx context.Context, ticker string) (int64, error) {
	e.mu.Lock()
	fresh := e.ciks != nil && time.Since(e.read) < 24*time.Hour
	id := e.ciks[ticker]
	e.mu.Unlock()
	if !fresh {
		var rows map[string]struct {
			CIK    int64  `json:"cik_str"`
			Ticker string `json:"ticker"`
		}
		if err := e.get(ctx, e.www+"/files/company_tickers.json", &rows); err != nil {
			return 0, err
		}
		by := make(map[string]int64, len(rows))
		for _, r := range rows {
			by[strings.ToUpper(r.Ticker)] = r.CIK
		}
		e.mu.Lock()
		e.ciks, e.read, id = by, time.Now(), by[ticker]
		e.mu.Unlock()
	}
	if id == 0 {
		return 0, errNoFiler
	}
	return id, nil
}

// companyFacts is data.sec.gov/api/xbrl/companyfacts: taxonomy → tag → unit → facts.
// Its fy and fp describe the filing, not the fact, so only the dates are read.
type companyFacts struct {
	Entity string                        `json:"entityName"`
	Facts  map[string]map[string]tagData `json:"facts"`
}

type tagData struct {
	Units map[string][]rawFact `json:"units"`
}

type rawFact struct {
	Start string  `json:"start"` // absent on a balance
	End   string  `json:"end"`
	Val   float64 `json:"val"`
	Accn  string  `json:"accn"`
	Form  string  `json:"form"`
	Filed string  `json:"filed"`
}

// accounts are a company's facts from one source.
type accounts struct {
	Source   string
	Currency string
	Facts    []Fact
}

func (e *edgar) facts(ctx context.Context, cik int64, now time.Time) (accounts, error) {
	var doc companyFacts
	if err := e.get(ctx, fmt.Sprintf("%s/api/xbrl/companyfacts/CIK%010d.json", e.data, cik), &doc); err != nil {
		return accounts{}, err
	}
	a := fromSEC(doc, now)
	if len(a.Facts) == 0 {
		return a, errNoFiler
	}
	return a, nil
}

// The tags that carry each line, best first: us-gaap, then IFRS for foreign
// filers. A company changes tags over the years, so tagFor picks per company.
var secTags = map[string][]string{
	cRevenue: {"Revenues", "RevenueFromContractWithCustomerExcludingAssessedTax", "RevenueFromContractWithCustomerIncludingAssessedTax",
		"SalesRevenueNet", "RevenuesNetOfInterestExpense", "Revenue", "RevenueFromContractsWithCustomers"},
	cOperating: {"OperatingIncomeLoss", "ProfitLossFromOperatingActivities"},
	cPretax: {"IncomeLossFromContinuingOperationsBeforeIncomeTaxesExtraordinaryItemsNoncontrollingInterest",
		"IncomeLossFromContinuingOperationsBeforeIncomeTaxesMinorityInterestAndIncomeLossFromEquityMethodInvestments", "ProfitLossBeforeTax"},
	cTax:      {"IncomeTaxExpenseBenefit", "IncomeTaxExpenseContinuingOperations"},
	cInterest: {"InterestExpense", "InterestExpenseNonoperating", "InterestExpenseDebt", "FinanceCosts"},
	cNet: {"NetIncomeLossAvailableToCommonStockholdersBasic", "NetIncomeLoss", "ProfitLossAttributableToOrdinaryEquityHoldersOfParentEntity",
		"ProfitLossAttributableToOwnersOfParent", "ProfitLoss"},
	cEPS:    {"EarningsPerShareDiluted", "EarningsPerShareBasicAndDiluted", "DilutedEarningsLossPerShare", "EarningsPerShareBasic", "BasicEarningsLossPerShare"},
	cShares: {"WeightedAverageNumberOfDilutedSharesOutstanding", "WeightedAverageNumberOfShareOutstandingBasicAndDiluted", "AdjustedWeightedAverageShares", "WeightedAverageNumberOfSharesOutstandingBasic", "WeightedAverageShares"},
	cCFO: {"NetCashProvidedByUsedInOperatingActivities", "NetCashProvidedByUsedInOperatingActivitiesContinuingOperations",
		"CashFlowsFromUsedInOperatingActivities"},
	cCapex: {"PaymentsToAcquirePropertyPlantAndEquipment", "PaymentsToAcquireProductiveAssets",
		"PurchaseOfPropertyPlantAndEquipmentClassifiedAsInvestingActivities"},
	cDA: {"DepreciationDepletionAndAmortization", "DepreciationAmortizationAndAccretionNet", "DepreciationAndAmortization",
		"DepreciationAndAmortisationExpense", "Depreciation"},
	cEquity: {"StockholdersEquity", "EquityAttributableToOwnersOfParent", "StockholdersEquityIncludingPortionAttributableToNoncontrollingInterest", "Equity"},
}

// Balances that filers split over several lines: the first set with a figure
// on a day wins, and a set's lines are added up (alternatives in one slot are
// tried in order).
var (
	cashSets = [][][]string{
		{{"CashCashEquivalentsAndShortTermInvestments"}},
		{{"CashAndCashEquivalentsAtCarryingValue", "CashAndCashEquivalents"},
			{"MarketableSecuritiesCurrent", "ShortTermInvestments", "AvailableForSaleSecuritiesDebtSecuritiesCurrent", "OtherShortTermInvestments"}},
	}
	debtSets = [][][]string{
		{{"LongTermDebtNoncurrent", "LongTermDebtAndCapitalLeaseObligations", "ConvertibleNotesPayableNoncurrent", "NoncurrentPortionOfNoncurrentBorrowings"},
			{"DebtCurrent", "LongTermDebtCurrent", "LongTermDebtAndCapitalLeaseObligationsCurrent", "CurrentBorrowingsAndCurrentPortionOfNoncurrentBorrowings"},
			{"CommercialPaper", "ShortTermBorrowings"}},
		{{"LongTermDebt", "Borrowings", "DebtInstrumentCarryingAmount"}, {"CommercialPaper", "ShortTermBorrowings"}},
	}
)

// fromSEC reads the lines the measures need out of a companyfacts document.
func fromSEC(doc companyFacts, now time.Time) accounts {
	tags := map[string]tagData{}
	for _, tax := range []string{"us-gaap", "ifrs-full"} {
		for tag, d := range doc.Facts[tax] {
			if _, ok := tags[tag]; !ok {
				tags[tag] = d
			}
		}
	}
	ccy := secCurrency(tags)
	if ccy == "" {
		return accounts{Source: srcSEC}
	}
	cut := now.AddDate(-factYears, 0, 0)
	a := accounts{Source: srcSEC, Currency: ccy}
	for concept, names := range secTags {
		unit := ccy
		switch concept {
		case cEPS:
			unit = ccy + "/shares"
		case cShares:
			unit = "shares"
		}
		a.Facts = append(a.Facts, oneTag(tags, concept, names, unit, cut)...)
	}
	a.Facts = append(a.Facts, addedUp(tags, cCash, cashSets, ccy, cut)...)
	a.Facts = append(a.Facts, addedUp(tags, cDebt, debtSets, ccy, cut)...)
	sortFacts(a.Facts)
	return a
}

// secCurrency is the currency a company keeps its books in: the one with the
// most net income facts. Foreign filers add a US-dollar column for one year.
func secCurrency(tags map[string]tagData) string {
	best, most := "", 0
	for _, tag := range append(slices.Clone(secTags[cNet]), secTags[cEquity]...) {
		for unit, facts := range tags[tag].Units {
			if n := len(facts); len(unit) == 3 && (n > most || n == most && unit < best) {
				best, most = unit, n
			}
		}
		if best != "" {
			return best
		}
	}
	return best
}

func (r rawFact) fact(concept, tag string) (Fact, bool) {
	end, err := time.Parse(time.DateOnly, r.End)
	filed, err2 := time.Parse(time.DateOnly, r.Filed)
	start, err3 := time.Parse(time.DateOnly, cmp.Or(r.Start, r.End))
	if err != nil || err2 != nil || err3 != nil || end.Before(start) || math.IsNaN(r.Val) || math.IsInf(r.Val, 0) {
		return Fact{}, false
	}
	return Fact{Concept: concept, Start: start, End: end, Value: r.Val, Filed: filed, Basis: filed, Form: r.Form, Accession: r.Accn, SourceName: tag}, true
}

// tagFacts are a tag's facts, oldest filing first, one per period and value:
// a later filing repeating a figure adds nothing, one changing it is kept.
func tagFacts(tags map[string]tagData, tag, concept, unit string, cut time.Time) []Fact {
	var out []Fact
	type period struct{ start, end time.Time }
	last := map[period]float64{}
	raw := slices.Clone(tags[tag].Units[unit])
	slices.SortStableFunc(raw, func(a, b rawFact) int { return strings.Compare(a.Filed, b.Filed) })
	for _, r := range raw {
		f, ok := r.fact(concept, tag)
		if !ok || f.End.Before(cut) {
			continue
		}
		p := period{f.Start, f.End}
		if v, seen := last[p]; seen && v == f.Value {
			continue
		}
		last[p] = f.Value
		out = append(out, f)
	}
	return out
}

// oneTag is concept's facts from the tag this company uses now (the one with
// the newest period; the first listed on a tie), with older periods filled in
// from tags it used before. An older tag that disagrees with the current one
// where both have a figure measures something else and is left out.
func oneTag(tags map[string]tagData, concept string, names []string, unit string, cut time.Time) []Fact {
	type candidate struct {
		facts  []Fact
		newest time.Time
	}
	var all []candidate
	for _, name := range names {
		if f := tagFacts(tags, name, concept, unit, cut); len(f) > 0 {
			c := candidate{facts: f}
			for _, x := range f {
				c.newest = later(c.newest, x.End)
			}
			all = append(all, c)
		}
	}
	if len(all) == 0 {
		return nil
	}
	main := slices.MaxFunc(all, func(a, b candidate) int { return a.newest.Compare(b.newest) }) // MaxFunc keeps the first maximum
	type period struct{ start, end time.Time }
	have := map[period]float64{}
	for _, f := range main.facts {
		have[period{f.Start, f.End}] = f.Value
	}
	out := slices.Clone(main.facts)
	for _, c := range all {
		if c.facts[0].SourceName == main.facts[0].SourceName {
			continue
		}
		agrees := true
		for _, f := range c.facts {
			if v, ok := have[period{f.Start, f.End}]; ok && math.Abs(v-f.Value) > 0.02*math.Abs(v) {
				agrees = false
				break
			}
		}
		if !agrees {
			continue
		}
		for _, f := range c.facts {
			if _, ok := have[period{f.Start, f.End}]; !ok {
				out = append(out, f)
			}
		}
		for _, f := range c.facts {
			if _, ok := have[period{f.Start, f.End}]; !ok {
				have[period{f.Start, f.End}] = f.Value
			}
		}
	}
	return out
}

// addedUp is a balance filers split over several lines (see debtSets).
func addedUp(tags map[string]tagData, concept string, sets [][][]string, unit string, cut time.Time) []Fact {
	at := map[string]map[time.Time]Fact{} // tag → day → newest filing's figure
	days := map[time.Time]bool{}
	for _, set := range sets {
		for _, slot := range set {
			for _, tag := range slot {
				if at[tag] != nil {
					continue
				}
				at[tag] = map[time.Time]Fact{}
				for _, f := range tagFacts(tags, tag, concept, unit, cut) {
					if f.balance() {
						at[tag][f.End] = f
						days[f.End] = true
					}
				}
			}
		}
	}
	var out []Fact
	for d := range days {
		for _, set := range sets {
			var sum Fact
			found := false
			for i, slot := range set {
				for _, tag := range slot {
					f, ok := at[tag][d]
					if !ok {
						continue
					}
					if i > 0 && !found && concept == cCash {
						break // investments without the cash line are not "cash"
					}
					if found {
						f.Value, f.Filed, f.SourceName = f.Value+sum.Value, later(f.Filed, sum.Filed), sum.SourceName+" + "+f.SourceName
					}
					sum, found = f, true
					break
				}
			}
			if found {
				out = append(out, sum)
				break
			}
		}
	}
	return out
}

// filings is what a company's filing list says about its accounts.
type filings struct {
	NonReliance *string `json:"nonReliance"` // the day of the newest 8-K item 4.02 (earlier accounts should not be relied on), last two years
	Amended     *string `json:"amended"`     // the newest 10-K/A or 10-Q/A, last two years
	Late        *string `json:"late"`        // the newest NT 10-K or NT 10-Q (a late filing), last two years
	Checked     string  `json:"checked"`
}

// filings reads data.sec.gov/submissions, whose recent filings are parallel arrays.
func (e *edgar) filings(ctx context.Context, cik int64, now time.Time) (filings, error) {
	var doc struct {
		Filings struct {
			Recent struct {
				Form       []string `json:"form"`
				FilingDate []string `json:"filingDate"`
				Items      []string `json:"items"`
			} `json:"recent"`
		} `json:"filings"`
	}
	if err := e.get(ctx, fmt.Sprintf("%s/submissions/CIK%010d.json", e.data, cik), &doc); err != nil {
		return filings{}, err
	}
	out := filings{Checked: now.UTC().Format(time.DateOnly)}
	cut := now.AddDate(-2, 0, 0).Format(time.DateOnly)
	r := doc.Filings.Recent
	keep := func(p **string, d string) {
		if *p == nil || d > **p {
			*p = &d
		}
	}
	for i, form := range r.Form {
		if i >= len(r.FilingDate) || r.FilingDate[i] < cut {
			continue
		}
		d := r.FilingDate[i]
		switch form {
		case "8-K", "8-K/A":
			if i < len(r.Items) && slices.Contains(strings.Split(r.Items[i], ","), "4.02") {
				keep(&out.NonReliance, d)
			}
		case "10-K/A", "10-Q/A", "20-F/A":
			keep(&out.Amended, d)
		case "NT 10-K", "NT 10-Q", "NT 20-F":
			keep(&out.Late, d)
		}
	}
	return out, nil
}

// filingURL is a filing's page on sec.gov.
func filingURL(cik int64, accession string) string {
	if cik == 0 || accession == "" {
		return ""
	}
	return fmt.Sprintf("https://www.sec.gov/Archives/edgar/data/%d/%s/%s-index.htm", cik, strings.ReplaceAll(accession, "-", ""), accession)
}
