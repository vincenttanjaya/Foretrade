package llm

import (
	"errors"
	"net/http"
	"time"
)

// Problem is a failure someone can act on: more useful to the person in front
// of the app than "unavailable right now".
type Problem string

const (
	ProblemLimit  Problem = "limit"  // the plan's or account's usage limit is reached
	ProblemSignIn Problem = "signin" // the provider refuses the sign-in or key, or there is none
	ProblemModel  Problem = "model"  // the chosen model does not exist or is not in the plan
)

// ProblemOf is what err's provider rejection comes down to, "" when it is none
// of the above. resets is when a reached limit opens again, zero when the
// provider didn't say.
func ProblemOf(err error) (p Problem, resets time.Time) {
	var pe *ProviderError
	if !errors.As(err, &pe) {
		return "", time.Time{}
	}
	if pe.Problem == "" && pe.Status == http.StatusUnauthorized {
		return ProblemSignIn, time.Time{}
	}
	return pe.Problem, pe.ResetsAt
}
