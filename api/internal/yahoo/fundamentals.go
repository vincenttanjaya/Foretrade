package yahoo

import (
	"cmp"
	"context"
	"encoding/json"
	"math"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Company accounts and share splits: what internal/value reads. They are kept
// out of Source, whose other consumers never need them; a caller asserts a
// Source to FundamentalsSource and treats a miss as "not available here".
type FundamentalsSource interface {
	// Fundamentals is a company's reported statements as Yahoo carries them: up
	// to about five quarters (or half-years) and four full years of each item in
	// FundamentalItems. Yahoo gives each figure's period end and currency but
	// never the date it was published.
	Fundamentals(ctx context.Context, symbol string) ([]FundamentalPoint, error)
	// Splits are the listing's share splits over the last ten years, oldest first.
	Splits(ctx context.Context, symbol string) ([]Split, error)
}

// FundamentalPoint is one reported figure.
type FundamentalPoint struct {
	Item     string    // a FundamentalItems name, e.g. "DilutedEPS"
	Annual   bool      // from the annual series, else the interim ("quarterly") one
	Months   int       // the length Yahoo states: 3, 6, 9 or 12; 0 when it states none
	End      time.Time // the period's last day
	Value    float64
	Currency string // the accounts' currency, which can differ from the listing's
}

// Split is one share split: each old share became Ratio new ones (10 for
// 10-for-1, 0.1 for a 1-for-10 consolidation).
type Split struct {
	At    time.Time `json:"at"`
	Ratio float64   `json:"ratio"`
}

// FundamentalItems are the statement lines Fundamentals asks for, by Yahoo's names.
var FundamentalItems = []string{"TotalRevenue", "OperatingIncome", "EBIT", "PretaxIncome", "InterestExpense", "TaxProvision",
	"NetIncomeCommonStockholders", "DilutedEPS", "BasicEPS", "DilutedAverageShares", "BasicAverageShares", "OperatingCashFlow",
	"CapitalExpenditure", "ReconciledDepreciation", "CashCashEquivalentsAndShortTermInvestments", "TotalDebt", "StockholdersEquity"}

// fundamentalCodes are the items Yahoo now carries under a code instead of
// their name (its own site asks by code; the names come back empty). A code is
// asked for with the period behind it, "EQ2CG_3M", and answers with a
// restatedValue. Checked against live answers on 2026-12-25.
var fundamentalCodes = map[string]string{"TotalRevenue": "EQ2CG", "DilutedEPS": "EQ4P8", "BasicEPS": "EQBQ4",
	"DilutedAverageShares": "EQAFC", "BasicAverageShares": "EQEZO"}

const fundamentalsTTL = 12 * time.Hour

var _ FundamentalsSource = (*Client)(nil)

// Fundamentals implements FundamentalsSource with one request.
//
// The endpoint is unofficial and answered without a cookie or crumb when this
// was written; Yahoo sometimes asks for one. This client never obtains one:
// a refusal is unavailable, and says so.
func (c *Client) Fundamentals(ctx context.Context, symbol string) ([]FundamentalPoint, error) {
	if c == nil {
		return nil, off(symbol)
	}
	sym, ok := Normalize(symbol)
	if !ok {
		return nil, notFound(strings.TrimSpace(symbol))
	}
	v, err := c.do(ctx, "fund|"+sym, sym, fundamentalsTTL, func(ctx context.Context) (any, error) {
		types := make([]string, 0, 2*len(FundamentalItems))
		for _, it := range FundamentalItems {
			types = append(types, "quarterly"+it, "annual"+it)
			if code := fundamentalCodes[it]; code != "" {
				types = append(types, code+"_3M", code+"_12M")
			}
		}
		q := url.Values{"symbol": {sym}, "type": {strings.Join(types, ",")},
			"period1": {strconv.FormatInt(c.now().AddDate(-6, 0, 0).Unix(), 10)}, "period2": {strconv.FormatInt(c.now().Unix(), 10)}}
		body, status, err := c.get(ctx, "/ws/fundamentals-timeseries/v1/finance/timeseries/"+url.PathEscape(sym), q)
		if err != nil {
			return nil, withSymbol(err, sym)
		}
		return parseFundamentals(sym, status, body)
	})
	if err != nil {
		return nil, err
	}
	return slices.Clone(v.([]FundamentalPoint)), nil
}

type fundamentalsDoc struct {
	Timeseries *struct {
		Result []map[string]json.RawMessage `json:"result"`
	} `json:"timeseries"`
}

func parseFundamentals(sym string, status int, body []byte) ([]FundamentalPoint, error) {
	switch status {
	case http.StatusOK:
	case http.StatusNotFound:
		return nil, notFound(sym)
	case http.StatusUnauthorized, http.StatusForbidden:
		return nil, unavailable(sym, "Yahoo refused company accounts without a browser session")
	default:
		return nil, unavailable(sym, "Yahoo answered HTTP %d", status)
	}
	var d fundamentalsDoc
	if json.Unmarshal(body, &d) != nil || d.Timeseries == nil {
		return nil, unavailable(sym, "unreadable Yahoo answer (HTTP %d)", status)
	}
	var out []FundamentalPoint
	type id struct {
		item   string
		annual bool
		end    time.Time
	}
	named := map[id]bool{} // periods the item's own name answered: its code adds none
	var coded []FundamentalPoint
	for _, r := range d.Timeseries.Result {
		for key, raw := range r {
			item, annual, code := fundamentalKey(key)
			if item == "" {
				continue
			}
			// A period without a figure is a null entry.
			var rows []*struct {
				AsOfDate      string   `json:"asOfDate"`
				PeriodType    string   `json:"periodType"`
				CurrencyCode  string   `json:"currencyCode"`
				ReportedValue rawValue `json:"reportedValue"`
				RestatedValue rawValue `json:"restatedValue"`
			}
			if json.Unmarshal(raw, &rows) != nil {
				continue
			}
			for _, p := range rows {
				if p == nil {
					continue
				}
				v := cmp.Or(p.ReportedValue.Raw, p.RestatedValue.Raw)
				end, err := time.Parse(time.DateOnly, p.AsOfDate)
				if v == nil || err != nil || math.IsNaN(*v) || math.IsInf(*v, 0) {
					continue
				}
				months, _ := strconv.Atoi(strings.TrimSuffix(p.PeriodType, "M"))
				pt := FundamentalPoint{Item: item, Annual: annual, Months: months, End: end, Value: *v, Currency: p.CurrencyCode}
				if code {
					coded = append(coded, pt)
					continue
				}
				named[id{item, annual, end}] = true
				out = append(out, pt)
			}
		}
	}
	for _, pt := range coded {
		if !named[id{pt.Item, pt.Annual, pt.End}] {
			out = append(out, pt)
		}
	}
	if len(out) == 0 {
		return nil, notFound(sym) // what Yahoo sends for a fund, an index or an uncovered company
	}
	slices.SortFunc(out, func(a, b FundamentalPoint) int {
		return cmp.Or(strings.Compare(a.Item, b.Item), a.End.Compare(b.End), cmp.Compare(b2i(a.Annual), b2i(b.Annual)))
	})
	return out, nil
}

type rawValue struct {
	Raw *float64 `json:"raw"`
}

// fundamentalKey is the item a result's key holds, whether its yearly series,
// and whether by code; "" for any other key ("meta", "timestamp").
func fundamentalKey(key string) (item string, annual, code bool) {
	if rest, ok := strings.CutPrefix(key, "quarterly"); ok {
		item = rest
	} else if rest, ok := strings.CutPrefix(key, "annual"); ok {
		item, annual = rest, true
	} else if c, period, ok := strings.Cut(key, "_"); ok && (period == "3M" || period == "12M") {
		for it, want := range fundamentalCodes {
			if want == c {
				return it, period == "12M", true
			}
		}
	}
	if !slices.Contains(FundamentalItems, item) {
		return "", false, false
	}
	return item, annual, false
}

func b2i(b bool) int {
	if b {
		return 1
	}
	return 0
}

// Splits implements FundamentalsSource: the v8 chart's split events over ten
// years of monthly bars (the smallest answer that carries them).
func (c *Client) Splits(ctx context.Context, symbol string) ([]Split, error) {
	if c == nil {
		return nil, off(symbol)
	}
	sym, ok := Normalize(symbol)
	if !ok {
		return nil, notFound(strings.TrimSpace(symbol))
	}
	v, err := c.do(ctx, "splits|"+sym, sym, longTTL, func(ctx context.Context) (any, error) {
		body, status, err := c.get(ctx, "/v8/finance/chart/"+url.PathEscape(sym), url.Values{"range": {"10y"}, "interval": {"1mo"}, "events": {"split"}})
		if err != nil {
			return nil, withSymbol(err, sym)
		}
		return parseSplits(sym, status, body)
	})
	if err != nil {
		return nil, err
	}
	return slices.Clone(v.([]Split)), nil
}

func parseSplits(sym string, status int, body []byte) ([]Split, error) {
	var d struct {
		Chart struct {
			Result []struct {
				Events *struct {
					Splits map[string]struct {
						Date                   *float64 `json:"date"`
						Numerator, Denominator *float64
					} `json:"splits"`
				} `json:"events"`
			} `json:"result"`
			Error *apiError `json:"error"`
		} `json:"chart"`
	}
	err := json.Unmarshal(body, &d)
	switch {
	case status == http.StatusNotFound || err == nil && d.Chart.Error != nil && d.Chart.Error.Code == "Not Found":
		return nil, notFound(sym)
	case err != nil || status != http.StatusOK || len(d.Chart.Result) == 0:
		return nil, unavailable(sym, "Yahoo sent no split history (HTTP %d)", status)
	}
	out := []Split{} // read, and none: not the same as unread
	if ev := d.Chart.Result[0].Events; ev != nil {
		for _, s := range ev.Splits {
			at := unix(s.Date)
			if at == nil || s.Numerator == nil || s.Denominator == nil || !(*s.Numerator > 0) || !(*s.Denominator > 0) {
				return nil, unavailable(sym, "Yahoo sent an unreadable split")
			}
			out = append(out, Split{At: *at, Ratio: *s.Numerator / *s.Denominator})
		}
	}
	slices.SortFunc(out, func(a, b Split) int { return a.At.Compare(b.At) })
	return out, nil
}
