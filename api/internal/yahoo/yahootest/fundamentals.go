package yahootest

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"github.com/vincenttanjaya/Foretrade/api/internal/yahoo"
)

var _ yahoo.FundamentalsSource = (*Fake)(nil)

// SetFundamentals serves points as symbol's company accounts; a symbol without
// any is not found, as a fund is on Yahoo.
func (f *Fake) SetFundamentals(symbol string, points ...yahoo.FundamentalPoint) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.accounts == nil {
		f.accounts = map[string][]yahoo.FundamentalPoint{}
	}
	f.accounts[strings.ToUpper(symbol)] = points
}

// SetSplits serves splits for symbol; without them it has none.
func (f *Fake) SetSplits(symbol string, splits ...yahoo.Split) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.splits == nil {
		f.splits = map[string][]yahoo.Split{}
	}
	f.splits[strings.ToUpper(symbol)] = splits
}

func (f *Fake) Fundamentals(ctx context.Context, symbol string) ([]yahoo.FundamentalPoint, error) {
	yahoo.CountCall(ctx)
	f.mu.Lock()
	defer f.mu.Unlock()
	sym := strings.ToUpper(strings.TrimSpace(symbol))
	if err := f.errs[sym]; err != nil {
		return nil, err
	}
	if p := f.accounts[sym]; len(p) > 0 {
		return append([]yahoo.FundamentalPoint(nil), p...), nil
	}
	return nil, NotFound(symbol)
}

func (f *Fake) Splits(ctx context.Context, symbol string) ([]yahoo.Split, error) {
	yahoo.CountCall(ctx)
	f.mu.Lock()
	defer f.mu.Unlock()
	sym := strings.ToUpper(strings.TrimSpace(symbol))
	if err := f.errs[sym]; err != nil {
		return nil, err
	}
	return append([]yahoo.Split{}, f.splits[sym]...), nil
}

// serveFundamentals answers the statements endpoint in its live shape: one
// result per item and series, a null for a period without a figure left out.
func (f *Fake) serveFundamentals(w http.ResponseWriter, symbol string) {
	points, err := f.Fundamentals(context.Background(), symbol)
	if err != nil && !yahoo.IsNotFound(err) {
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	series := map[string][]any{}
	for _, p := range points {
		key, period := "quarterly"+p.Item, "3M"
		if p.Annual {
			key, period = "annual"+p.Item, "12M"
		}
		series[key] = append(series[key], map[string]any{"asOfDate": p.End.Format(time.DateOnly), "periodType": period,
			"currencyCode": p.Currency, "reportedValue": map[string]any{"raw": p.Value}})
	}
	result := []any{}
	for key, rows := range series {
		result = append(result, map[string]any{"meta": map[string]any{"symbol": []string{symbol}, "type": []string{key}}, key: rows})
	}
	json.NewEncoder(w).Encode(map[string]any{"timeseries": map[string]any{"result": result, "error": nil}})
}

func (f *Fake) splitEvents(symbol string) map[string]any {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := map[string]any{}
	for _, s := range f.splits[strings.ToUpper(symbol)] {
		out[s.At.Format("20060102")] = map[string]any{"date": s.At.Unix(), "numerator": s.Ratio, "denominator": 1}
	}
	return map[string]any{"splits": out}
}
