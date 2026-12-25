package yahootest

import (
	"context"
	"strconv"
	"strings"
	"time"

	"github.com/vincenttanjaya/Foretrade/api/internal/yahoo"
)

var _ yahoo.EarningsSource = (*Fake)(nil)

// SetReports serves the times as the days symbol reported or will report.
func (f *Fake) SetReports(symbol string, at ...time.Time) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.reports == nil {
		f.reports = map[string][]yahoo.Report{}
	}
	out := make([]yahoo.Report, len(at))
	for i, t := range at {
		out[i] = yahoo.Report{At: t.UTC()}
	}
	f.reports[strings.ToUpper(symbol)] = out
}

func (f *Fake) Earnings(ctx context.Context, symbol string) (yahoo.EarningsChart, error) {
	yahoo.CountCall(ctx)
	c, err := f.get(symbol)
	if err != nil {
		return yahoo.EarningsChart{}, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	return yahoo.EarningsChart{Chart: c, Reports: append([]yahoo.Report(nil), f.reports[strings.ToUpper(strings.TrimSpace(symbol))]...)}, nil
}

func (f *Fake) earningsEvents(symbol string) map[string]any {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := map[string]any{}
	for _, r := range f.reports[strings.ToUpper(symbol)] {
		out[strconv.FormatInt(r.At.Unix(), 10)] = map[string]any{"date": r.At.Unix(), "epsEstimate": 1}
	}
	return map[string]any{"earnings": out}
}
