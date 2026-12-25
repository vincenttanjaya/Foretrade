package yahoo

import (
	"cmp"
	"context"
	"encoding/json"
	"net/url"
	"slices"
	"strings"
	"time"
)

// EarningsSource is the optional side of a Source that knows when companies
// reported: what internal/calendar reads. Like FundamentalsSource it is kept
// out of Source; a caller asserts for it and treats a miss as "not known".
type EarningsSource interface {
	Earnings(ctx context.Context, symbol string) (EarningsChart, error)
}

// EarningsChart is a listing's daily bars over five years with the days it
// reported results. Reports is empty when Yahoo sent none, which says nothing
// about whether the company reports.
type EarningsChart struct {
	Chart
	Reports []Report // oldest first
}

// Report is one results announcement as Yahoo dates it. A time at midnight or
// inside trading hours is not to be trusted beyond its date.
type Report struct{ At time.Time }

var _ EarningsSource = (*Client)(nil)

// Earnings implements EarningsSource with one request: the v8 chart asked for
// its "earn" events, as Yahoo's own chart page asks for them.
//
// ponytail: written from other projects' parsers of this answer and never seen
// live; they disagree on whether Yahoo still fills it for keyless readers. An
// answer without the events is read as "no dates", never as an error or a
// guess. If it proves empty in production, this is the one place to change.
func (c *Client) Earnings(ctx context.Context, symbol string) (EarningsChart, error) {
	if c == nil {
		return EarningsChart{}, off(symbol)
	}
	sym, ok := Normalize(symbol)
	if !ok {
		return EarningsChart{}, notFound(strings.TrimSpace(symbol))
	}
	v, err := c.do(ctx, "earn|"+sym, sym, longTTL, func(ctx context.Context) (any, error) {
		body, status, err := c.get(ctx, "/v8/finance/chart/"+url.PathEscape(sym),
			url.Values{"range": {"5y"}, "interval": {"1d"}, "includePrePost": {"false"}, "events": {"earn"}})
		if err != nil {
			return nil, withSymbol(err, sym)
		}
		ch, err := parseChart(sym, "5y", "1d", status, body)
		if err != nil {
			return nil, err
		}
		return EarningsChart{Chart: ch, Reports: parseReports(body)}, nil
	})
	if err != nil {
		return EarningsChart{}, err
	}
	out := v.(EarningsChart)
	out.Bars, out.Reports = slices.Clone(out.Bars), slices.Clone(out.Reports)
	return out, nil
}

// parseReports reads chart.result[0].events.earnings: a map (seen keyed by the
// time) or a list of entries with a date in Unix seconds. Anything else is none.
func parseReports(body []byte) []Report {
	var d struct {
		Chart struct {
			Result []struct {
				Events struct {
					Earnings json.RawMessage `json:"earnings"`
				} `json:"events"`
			} `json:"result"`
		} `json:"chart"`
	}
	if json.Unmarshal(body, &d) != nil || len(d.Chart.Result) == 0 {
		return nil
	}
	type entry struct {
		Date *float64 `json:"date"`
	}
	raw := d.Chart.Result[0].Events.Earnings
	var keyed map[string]entry
	var list []entry
	if json.Unmarshal(raw, &keyed) == nil {
		for _, e := range keyed {
			list = append(list, e)
		}
	} else if json.Unmarshal(raw, &list) != nil {
		return nil
	}
	var out []Report
	for _, e := range list {
		// Years 2000 to 2100: a date in milliseconds or a stray number is not one.
		if at := unix(e.Date); at != nil && at.Year() >= 2000 && at.Year() < 2100 {
			out = append(out, Report{At: at.UTC()})
		}
	}
	slices.SortFunc(out, func(a, b Report) int { return cmp.Compare(a.At.Unix(), b.At.Unix()) })
	return slices.CompactFunc(out, func(a, b Report) bool { return a.At.Equal(b.At) })
}
