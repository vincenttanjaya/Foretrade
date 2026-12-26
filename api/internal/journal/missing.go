package journal

import (
	"context"
	"fmt"
)

// Missing says what a journal's figures leave out, a sentence each, for who
// can't see the page's own notes on it: the chat and a connected program.
func (s *Service) Missing(ctx context.Context, userID string, f Filter) ([]string, error) {
	st, err := s.Stats(ctx, userID, f)
	return st.Missing(), err
}

// Missing is what st leaves out. Empty: nothing that is known of.
func (st Stats) Missing() []string {
	out := []string{}
	say := func(n int, one, many string) {
		switch {
		case n == 1:
			out = append(out, one)
		case n > 1:
			out = append(out, fmt.Sprintf(many, n))
		}
	}
	unread, limited, reading := 0, 0, 0
	for _, a := range st.Accounts {
		switch {
		case a.Problem != "":
			unread++
		case a.Limited:
			limited++
		case a.Reading:
			reading++
		}
	}
	say(unread, "One real account can't be read just now, so its newest trades may be missing.", "%d real accounts can't be read just now, so their newest trades may be missing.")
	say(limited, "One real account has more trades than Foretrade keeps, so its newest are missing.", "%d real accounts have more trades than Foretrade keeps, so their newest are missing.")
	say(reading, "The past of one real account is still being read, so its newest trades may be missing.", "The past of %d real accounts is still being read, so their newest trades may be missing.")
	say(st.Partial, "1 trade is over, but some of its fills are missing: its result isn't known and it isn't counted.", "%d trades are over, but some of their fills are missing: their results aren't known and they aren't counted.")
	say(st.Skipped, "1 fill closes something opened before this history starts, and is left out.", "%d fills close something opened before this history starts, and are left out.")
	say(st.Unverified, "1 trade comes without the exchange's own result to compare with: an older part of it may be missing.", "%d trades come without the exchange's own result to compare with: an older part of them may be missing.")
	say(st.FeesMissing, "1 trade paid fees in another coin, which are not in its result.", "%d trades paid fees in another coin, which are not in their results.")
	say(st.FundingMissing, "1 trade comes without its funding costs, so its real result may be a little lower or higher.", "%d trades come without their funding costs, so their real results may be a little lower or higher.")
	return out
}

// Missing is the same of one trade.
func (t *Trade) Missing() []string {
	out := []string{}
	switch {
	case t.Status == "partial":
		out = append(out, "It is over, but some of its fills are missing: the figures are of the known part.")
	case t.Partial:
		out = append(out, "Part of it is older than the fills Foretrade has: the figures are of the known part.")
	}
	if t.FeesMissing {
		out = append(out, "Some fees were paid in another coin and are not in the result.")
	}
	if t.FundingMissing {
		out = append(out, "What funding cost isn't known and is not in the result.")
	}
	return out
}
