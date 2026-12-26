package notify

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/service/sesv2/types"
)

func TestJudge(t *testing.T) {
	dial := &linkError{"fcm.googleapis.com: connection refused", &net.OpError{Op: "dial", Err: errors.New("connection refused")}}
	for name, c := range map[string]struct {
		err                error
		final, over, maybe bool
		after              time.Duration
		say                string
	}{
		"gone":             {ErrPushGone, true, true, false, 0, "no longer takes"},
		"push 403":         {&StatusError{Service: "fcm.googleapis.com", Code: 403}, true, false, false, 0, "HTTP 403"},
		"push 413":         {&StatusError{Service: "fcm.googleapis.com", Code: 413}, true, false, false, 0, "too long"},
		"push 429":         {&StatusError{Service: "fcm.googleapis.com", Code: 429, After: time.Minute}, false, false, false, time.Minute, "asked to wait"},
		"push 503":         {fmt.Errorf("x: %w", &StatusError{Service: "fcm.googleapis.com", Code: 503}), false, false, false, 0, "HTTP 503"},
		"lark 404":         {&StatusError{Service: "lark", Code: 404}, true, false, false, 0, "Lark refused"},
		"lark signature":   {&LarkError{19021, "sign match fail"}, true, false, false, 0, "signing secret"},
		"lark busy":        {&LarkError{11232, "frequency limited"}, false, false, false, 0, "asked to wait"},
		"lark unknown":     {&LarkError{19999, "new rule"}, true, false, false, 0, "new rule (code 19999)"},
		"telegram blocked": {&TelegramError{Code: 403, Description: "Forbidden: bot was blocked by the user"}, true, true, false, 0, "press Start"},
		"telegram kicked":  {&TelegramError{Code: 403, Description: "Forbidden: bot was kicked from the group chat"}, true, true, false, 0, "no longer write"},
		"telegram token":   {&TelegramError{Code: 401, Description: "Unauthorized"}, true, true, false, 0, "token"},
		"telegram chat":    {&TelegramError{Code: 400, Description: "Bad Request: chat not found"}, true, true, false, 0, "no longer write"},
		"telegram group":   {&TelegramError{Code: 400, Description: "Bad Request: group chat was upgraded to a supergroup chat"}, true, true, false, 0, "changed this group"},
		"telegram message": {&TelegramError{Code: 400, Description: "Bad Request: message is too long"}, true, false, false, 0, "message is too long"},
		"telegram busy":    {&TelegramError{Code: 429, Description: "Too Many Requests", After: 7 * time.Second}, false, false, false, 7 * time.Second, "asked to wait"},
		"telegram down":    {&TelegramError{Code: 502, Description: "Bad Gateway"}, false, false, false, 0, "HTTP 502"},
		"ses rejected":     {fmt.Errorf("ses: %w", &types.MessageRejected{}), true, false, false, 0, "log"},
		"ses throttled":    {&types.TooManyRequestsException{}, false, false, false, 0, "busy"},
		"no connection":    {dial, false, false, false, 0, "could not be reached"},
		"no such host":     {&net.DNSError{Err: "no such host", IsTimeout: true}, false, false, false, 0, "could not be reached"},
		"no answer":        {&linkError{"telegram: timeout", context.DeadlineExceeded}, false, false, true, 0, "may or may not"},
		"cut off":          {io.ErrUnexpectedEOF, false, false, true, 0, "may or may not"},
		"strange reply":    {fmt.Errorf("lark: %w", errUnreadable), false, false, true, 0, "may or may not"},
		"anything else":    {errors.New("surprise"), false, false, false, 0, "could not be reached"},
	} {
		v := Judge(c.err)
		if v.Final != c.final || v.Over != c.over || v.Maybe != c.maybe || v.After != c.after || !strings.Contains(v.Say, c.say) {
			t.Errorf("%s: %+v", name, v)
		}
	}
	if v := Judge(nil); v != (Verdict{}) {
		t.Errorf("nil: %+v", v)
	}
}

func TestRetryAfter(t *testing.T) {
	now := time.Date(2026, 7, 1, 12, 0, 0, 0, time.UTC)
	for in, want := range map[string]time.Duration{"": 0, "30": 30 * time.Second, " 5 ": 5 * time.Second, "-4": 0, "soon": 0, "99999999999": 24 * time.Hour,
		"9999999": 24 * time.Hour, "Wed, 01 Jul 2026 12:02:00 GMT": 2 * time.Minute, "Wed, 01 Jul 2026 11:00:00 GMT": 0} {
		if got := retryAfter(http.Header{"Retry-After": {in}}, now); got != want {
			t.Errorf("%q: %v, want %v", in, got, want)
		}
	}
}
