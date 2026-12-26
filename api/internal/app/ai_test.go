package app

import (
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/vincenttanjaya/Foretrade/api/internal/llm"
)

func TestAIFailure(t *testing.T) {
	now := time.Date(2026, 12, 26, 9, 0, 0, 0, time.UTC)
	limit := func(d time.Duration) error {
		return &llm.ProviderError{Problem: llm.ProblemLimit, ResetsAt: now.Add(d), Msg: "Upgrade to Pro"}
	}
	for _, tc := range []struct {
		err  error
		want string
	}{
		{limit(4*time.Minute + time.Second), "in about 5 min (26 Dec, 09:04 UTC)"},
		{limit(130 * time.Minute), "in about 2 h 10 min (26 Dec, 11:10 UTC)"},
		{limit(3 * time.Hour), "in about 3 h (26 Dec, 12:00 UTC)"},
		{limit(20 * time.Hour), "in about 20 h (27 Dec, 05:00 UTC)"},
		{limit(5 * 24 * time.Hour), "in about 5 days (31 Dec, 09:00 UTC)"},
		{limit(-time.Hour), "usage limit. Try again later."},
		{&llm.ProviderError{Problem: llm.ProblemSignIn}, "isn't signed in"},
		{&llm.ProviderError{Status: 401, Msg: "bad key"}, "isn't signed in"},
		{&llm.ProviderError{Problem: llm.ProblemModel}, "choose another one"},
		{&llm.ProviderError{Status: 500}, "unavailable right now"},
		{fmt.Errorf("%w: cut off", llm.ErrUpstream), "unavailable right now"},
		{errors.New("x"), "unavailable right now"},
	} {
		if got := aiFailure(tc.err, now); !strings.Contains(got, tc.want) || strings.Contains(got, "Pro") {
			t.Errorf("%v: %q, want %q", tc.err, got, tc.want)
		}
	}
}
