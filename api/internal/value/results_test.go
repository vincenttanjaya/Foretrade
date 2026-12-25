package value

import (
	"testing"
	"time"
)

// One quarter with an early sales figure before the report, one plain, and a
// report whose accounts are not filed yet.
func TestResultsPairs8KsWithAccounts(t *testing.T) {
	var doc resultsDoc
	add := func(form, filed, period, accepted, items string) {
		r := &doc.Filings.Recent
		r.Form, r.FilingDate, r.ReportDate = append(r.Form, form), append(r.FilingDate, filed), append(r.ReportDate, period)
		r.Accepted, r.Items = append(r.Accepted, accepted), append(r.Items, items)
	}
	add("8-K", "2026-10-21", "2026-10-21", "2026-10-21T16:06:00.000Z", "2.02,9.01")
	add("10-Q", "2026-07-23", "2026-06-30", "2026-07-23T18:00:00.000Z", "")
	add("8-K", "2026-07-22", "2026-07-22", "2026-07-22T16:05:00.000Z", "2.02,9.01")
	add("8-K", "2026-07-10", "2026-07-10", "2026-07-10T09:00:00.000Z", "5.02")
	add("8-K", "2026-07-02", "2026-07-02", "2026-07-02T09:01:00.000Z", "2.02")
	add("10-Q", "2026-04-23", "2026-03-31", "2026-04-23T18:00:00.000Z", "")
	add("8-K", "2026-04-22", "2026-04-22", "2026-04-22T16:05:00.000Z", "2.02,9.01")
	add("8-K/A", "2026-04-24", "2026-04-22", "2026-04-24T16:05:00.000Z", "2.02")
	add("10-K", "2026-01-29", "2025-12-31", "2026-01-29T06:00:00.000Z", "") // no 8-K: nothing to say
	reports, loose := doc.results()
	day := func(ts []time.Time) (out []string) {
		for _, x := range ts {
			out = append(out, x.Format(time.DateOnly))
		}
		return out
	}
	if got := day(reports); len(got) != 2 || got[0] != "2026-04-22" || got[1] != "2026-07-22" {
		t.Errorf("reports %v", got)
	}
	if got := day(loose); len(got) != 1 || got[0] != "2026-10-21" {
		t.Errorf("not yet filed %v", got)
	}
}
