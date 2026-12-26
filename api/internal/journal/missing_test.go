package journal

import (
	"slices"
	"strings"
	"testing"
	"time"
)

func TestMissing(t *testing.T) {
	if got := (Stats{Accounts: []Account{{Name: "Main"}}}).Missing(); len(got) != 0 {
		t.Errorf("nothing is missing: %q", got)
	}
	got := Stats{Accounts: []Account{{Problem: "unreachable", Reading: true}, {Limited: true, Reading: true}, {Reading: true}, {Reading: true}}, Partial: 1, FundingMissing: 3}.Missing()
	want := []string{
		"One real account can't be read just now, so its newest trades may be missing.",
		"One real account has more trades than Foretrade keeps, so its newest are missing.",
		"The past of 2 real accounts is still being read, so their newest trades may be missing.",
		"1 trade is over, but some of its fills are missing: its result isn't known and it isn't counted.",
		"3 trades come without their funding costs, so their real results may be a little lower or higher.",
	}
	if !slices.Equal(got, want) {
		t.Errorf("%q", got)
	}
	if got := (&Trade{Status: "closed", FundingMissing: true}).Missing(); len(got) != 1 {
		t.Errorf("%q", got)
	}
	if got := (&Trade{Status: "partial", Partial: true}).Missing(); len(got) != 1 {
		t.Errorf("%q", got)
	}
}

// The model that writes the week's review is told what the figures leave out, and no funding of nought where it isn't known.
func TestReviewIsToldWhatIsMissing(t *testing.T) {
	start := time.Date(2026, 9, 21, 0, 0, 0, 0, time.UTC)
	of := func(account string, unknown bool) string {
		closed := start.Add(30 * time.Hour)
		h := &history{account: account, trades: []Trade{{ID: "a", Account: account, Symbol: "NVDA", Side: "long", Status: "closed", OpenedAt: start.Add(time.Hour), ClosedAt: &closed, Pnl: 12, Notional: 1000, FundingMissing: unknown}},
			sources: []Account{{Name: "Main", Reading: unknown}}}
		_, _, data := prompt(h.week(start), time.UTC)
		return data
	}
	whole, part := of(Real, false), of(Real, true)
	if !strings.Contains(whole, `"fundingUsd":0`) || strings.Contains(whole, "notInTheFigures") || strings.Contains(whole, "notInItsFigures") {
		t.Errorf("a whole record: %s", whole)
	}
	for _, s := range []string{"notInTheFigures", "is still being read", "without its funding costs", "notInItsFigures"} {
		if !strings.Contains(part, s) {
			t.Errorf("%q isn't in %s", s, part)
		}
	}
	if strings.Contains(part, "fundingUsd") {
		t.Errorf("funding nobody knows is given as a figure: %s", part)
	}
	if paper := of(Paper, false); strings.Contains(paper, "notInTheFigures") {
		t.Errorf("paper: %s", paper)
	}
}
