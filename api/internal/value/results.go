package value

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/vincenttanjaya/Foretrade/api/internal/market"
)

// Companies are the instruments with a business behind them (not coins,
// indices or funds) and a Yahoo listing, those with a perpetual first.
func Companies() []market.AssetInfo { return covered() }

// ErrNoResults: the SEC's list says nothing about when this company reports.
// Foreign filers are not asked for it.
var ErrNoResults = errNoFiler

// SEC reports whether the operator turned the SEC reader on (SEC_USER_AGENT).
func (s *Service) SEC() bool { return s.sec != nil }

// Results are the results announcements of a US filer with a ticker, oldest
// first, as it filed them with the SEC: one a quarter, the last 8-K with item
// 2.02 ("Results of Operations") between the quarter's end and its 10-Q or
// 10-K, so an early sales figure doesn't stand in for the report. Loose are
// the 2.02 filings after the newest such report. Nil without the SEC reader.
//
// ponytail: from the SEC's documentation of its submissions files, not a live
// answer. Its acceptance times end in Z, but may be New York's own clock:
// callers read no more than "morning" or "afternoon" from them, which holds
// either way (6:00–9:30 and 16:00–20:00 there are 10:00–14:30 and 20:00–01:00 UTC).
func (s *Service) Results(ctx context.Context, ticker string) (reports, loose []time.Time, err error) {
	if s.sec == nil {
		return nil, nil, nil
	}
	cik, err := s.sec.cik(ctx, strings.ToUpper(ticker))
	if err != nil {
		return nil, nil, err
	}
	return s.sec.results(ctx, cik)
}

type resultsDoc struct {
	Filings struct {
		Recent struct {
			Form       []string `json:"form"`
			FilingDate []string `json:"filingDate"`
			ReportDate []string `json:"reportDate"`
			Accepted   []string `json:"acceptanceDateTime"`
			Items      []string `json:"items"`
		} `json:"recent"`
	} `json:"filings"`
}

func (e *edgar) results(ctx context.Context, cik int64) (reports, loose []time.Time, err error) {
	var doc resultsDoc
	if err := e.get(ctx, fmt.Sprintf("%s/submissions/CIK%010d.json", e.data, cik), &doc); err != nil {
		return nil, nil, err
	}
	reports, loose = doc.results()
	if len(reports) == 0 && len(loose) == 0 {
		return nil, nil, ErrNoResults
	}
	return reports, loose, nil
}

func (doc resultsDoc) results() (reports, loose []time.Time) {
	r := doc.Filings.Recent
	n := min(len(r.Form), len(r.FilingDate), len(r.ReportDate), len(r.Accepted), len(r.Items))
	var news []time.Time
	for i := range n {
		if r.Form[i] != "8-K" || !slices.Contains(strings.Split(r.Items[i], ","), "2.02") {
			continue
		}
		if at, err := time.Parse(time.RFC3339, r.Accepted[i]); err == nil {
			news = append(news, at.UTC())
		}
	}
	slices.SortFunc(news, time.Time.Compare)
	for i := range n {
		if r.Form[i] != "10-Q" && r.Form[i] != "10-K" {
			continue
		}
		end, err1 := time.Parse(time.DateOnly, r.ReportDate[i])
		filed, err2 := time.Parse(time.DateOnly, r.FilingDate[i])
		if err1 != nil || err2 != nil {
			continue
		}
		until := filed.AddDate(0, 0, 2) // a day of slack: the clock's zone, and a report filed just after the accounts
		for j := len(news) - 1; j >= 0; j-- {
			if at := news[j]; at.After(end) && at.Before(until) {
				reports = append(reports, at)
				break
			}
		}
	}
	slices.SortFunc(reports, time.Time.Compare)
	reports = slices.CompactFunc(reports, time.Time.Equal)
	for _, at := range news {
		if len(reports) == 0 || at.After(reports[len(reports)-1]) {
			loose = append(loose, at)
		}
	}
	return reports, loose
}
