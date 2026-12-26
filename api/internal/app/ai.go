package app

import (
	"fmt"
	"time"

	"github.com/vincenttanjaya/Foretrade/api/internal/llm"
)

// AIFailure is what to tell the person whose AI request the provider failed
// (an llm.ErrUpstream): what is wrong and when or how it ends, where the
// provider said so. It names no vendor or model.
func AIFailure(err error) string {
	return aiFailure(err, time.Now())
}

func aiFailure(err error, now time.Time) string {
	switch p, resets := llm.ProblemOf(err); {
	case p == llm.ProblemLimit && resets.After(now):
		return fmt.Sprintf("The AI has reached its usage limit. It opens again in about %s (%s UTC).", about(resets.Sub(now)), resets.UTC().Format("2 Jan, 15:04"))
	case p == llm.ProblemLimit:
		return "The AI has reached its usage limit. Try again later."
	case p == llm.ProblemSignIn:
		return "The AI isn't signed in on this server any more. An admin can see how to fix it in the admin console's Settings."
	case p == llm.ProblemModel:
		return "The AI model chosen on this server isn't available. An admin can choose another one in the admin console's Settings."
	}
	return "The AI model is unavailable right now. Try again shortly."
}

// about rounds d for reading: "5 min", "2 h 10 min", "3 days".
func about(d time.Duration) string {
	m := int((d + time.Minute - 1) / time.Minute)
	switch h := m / 60; {
	case h >= 48:
		return fmt.Sprintf("%d days", (h+12)/24)
	case h == 0:
		return fmt.Sprintf("%d min", m)
	case h >= 10 || m%60 == 0:
		return fmt.Sprintf("%d h", (m+30)/60)
	default:
		return fmt.Sprintf("%d h %d min", h, m%60)
	}
}
