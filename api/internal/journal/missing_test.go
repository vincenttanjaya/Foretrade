package journal

import (
	"slices"
	"testing"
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
