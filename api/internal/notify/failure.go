package notify

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/aws/aws-sdk-go-v2/service/sesv2/types"
)

// StatusError is a push service, Lark or Telegram answering with an HTTP
// status other than a success.
type StatusError struct {
	Service string // its host, or its name
	Code    int
	Detail  string        // its own words, clipped; they never quote the address
	After   time.Duration // how long it asked to be left alone, 0 when it did not say
}

func (e *StatusError) Error() string {
	return strings.TrimSpace(fmt.Sprintf("%s: HTTP %d %s", e.Service, e.Code, e.Detail))
}

// LarkError is a message Lark took and refused.
type LarkError struct {
	Code int
	Msg  string
}

func (e *LarkError) Error() string { return fmt.Sprintf("lark: %s (code %d)", e.Msg, e.Code) }

// linkError is a request that got no whole answer. Its text is free of the
// address it was made to; what it wraps says how far the request came.
type linkError struct {
	text string
	err  error
}

func (e *linkError) Error() string { return e.text }
func (e *linkError) Unwrap() error { return e.err }

// errUnreadable is a success status with a body that is not the service's: a
// proxy in between, most likely. Whether the message went on is not known.
var errUnreadable = errors.New("unreadable reply")

// Verdict is what a failed send means for the message, the channel and the user.
type Verdict struct {
	Final bool          // this message will never be taken: don't try it again
	Over  bool          // no message will, until the user does something
	Maybe bool          // it may have arrived all the same: the answer was lost
	After time.Duration // the service asked for this long a pause
	Say   string        // what happened, and what to do, in the user's words
}

// Judge reads a failed send. What it does not know is worth another try: a
// message sent for nothing costs less than an alert that never came.
func Judge(err error) Verdict {
	var status *StatusError
	var tg *TelegramError
	var lark *LarkError
	var coded interface{ ErrorCode() string } // the AWS SDK's
	switch {
	case err == nil:
		return Verdict{}
	case errors.Is(err, ErrPushGone):
		return Verdict{Final: true, Over: true, Say: ErrPushGone.Error()}
	case errors.As(err, &tg):
		return judgeTelegram(tg)
	case errors.As(err, &lark):
		return judgeLark(lark)
	case errors.As(err, &status):
		return judgeStatus(status)
	case errors.As(err, &coded):
		return judgeSES(err, coded.ErrorCode())
	}
	v := Verdict{Maybe: maybeArrived(err), Say: "The service could not be reached from this server."}
	if v.Maybe {
		v.Say = "The service did not confirm the message, so it may or may not have arrived."
	}
	return v
}

// maybeArrived reports whether a request may have been taken before it failed.
// One that never connected was not.
func maybeArrived(err error) bool {
	var op *net.OpError
	var dns *net.DNSError
	if errors.As(err, &dns) || errors.As(err, &op) && op.Op == "dial" {
		return false
	}
	var timeout net.Error
	return errors.Is(err, errUnreadable) || errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) ||
		errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) || errors.Is(err, syscall.ECONNRESET) || errors.As(err, &timeout) && timeout.Timeout()
}

// passing reports whether an HTTP status is about now and not about the message.
func passing(code int) bool {
	return code == http.StatusRequestTimeout || code == http.StatusTooEarly || code == http.StatusTooManyRequests || code >= 500
}

func judgeStatus(e *StatusError) Verdict {
	v := Verdict{Final: !passing(e.Code), After: e.After}
	switch {
	case e.Code == http.StatusTooManyRequests:
		v.Say = "The service got too many messages and asked to wait."
	case !v.Final:
		v.Say = fmt.Sprintf("The service is having trouble (HTTP %d).", e.Code)
	case e.Code == http.StatusRequestEntityTooLarge:
		v.Say = "The message was too long for the service (HTTP 413)."
	case e.Service == "lark":
		v.Say = fmt.Sprintf("Lark refused it (HTTP %d). Check that the bot is still in its group, and paste its webhook address again.", e.Code)
	default:
		v.Say = fmt.Sprintf("The browser's notification service refused it (HTTP %d). Remove this device, then turn notifications on again on it.", e.Code)
	}
	return v
}

func judgeTelegram(e *TelegramError) Verdict {
	said := strings.ToLower(e.Description)
	switch {
	case passing(e.Code):
		return judgeStatus(&StatusError{Service: "telegram", Code: e.Code, After: e.After})
	case e.Code == http.StatusUnauthorized || e.Code == http.StatusNotFound:
		return Verdict{Final: true, Over: true, Say: "Telegram no longer knows the bot's token. Copy the token from @BotFather and connect the bot again."}
	case strings.Contains(said, "blocked"):
		return Verdict{Final: true, Over: true, Say: "The bot was blocked in Telegram. Open the bot there, press Start, then turn Telegram on again."}
	case strings.Contains(said, "upgraded to a supergroup"):
		return Verdict{Final: true, Over: true, Say: "Telegram changed this group's ID. Remove the bot here and connect it again."}
	case e.Code == http.StatusForbidden || strings.Contains(said, "chat not found") || strings.Contains(said, "peer_id_invalid"):
		return Verdict{Final: true, Over: true, Say: "The bot can no longer write to this chat. Open the bot in Telegram, press Start, then connect it again."}
	}
	return Verdict{Final: true, Say: "Telegram refused the message: " + e.Description + "."}
}

// larkBusy are Lark's codes for "too many messages" and trouble of its own; every other one is a refusal.
var larkBusy = map[int]bool{9499: true, 11232: true, 11233: true, 10002: true, 99991400: true}

func judgeLark(e *LarkError) Verdict {
	switch {
	case larkBusy[e.Code]:
		return Verdict{Say: "Lark got too many messages and asked to wait."}
	case e.Code == 19021:
		return Verdict{Final: true, Say: "Lark did not accept the signature (code 19021). Paste the bot's signing secret again."}
	case e.Code == 19024:
		return Verdict{Final: true, Say: "The Lark bot only takes messages with certain words (code 19024). Remove its keyword rule in Lark."}
	case e.Code == 19001:
		return Verdict{Final: true, Say: "Lark no longer knows this bot (code 19001). Add it to the group again and paste its new webhook address."}
	}
	return Verdict{Final: true, Say: fmt.Sprintf("Lark refused the message: %s (code %d).", clipText(e.Msg, 120), e.Code)}
}

func judgeSES(err error, code string) Verdict {
	var rejected *types.MessageRejected
	var domain *types.MailFromDomainNotVerifiedException
	var suspended *types.AccountSuspendedException
	var paused *types.SendingPausedException
	var bad *types.BadRequestException
	switch {
	case errors.As(err, &rejected), errors.As(err, &domain), errors.As(err, &suspended), errors.As(err, &paused), errors.As(err, &bad),
		strings.HasPrefix(code, "AccessDenied"), code == "InvalidClientTokenId", code == "UnrecognizedClientException":
		return Verdict{Final: true, Say: "The email service refused the message. Whoever runs this server can see why in its log."}
	}
	return Verdict{Say: "The email service is busy or in trouble."} // throttling, and what its own side got wrong
}

// retryAfter reads a Retry-After header, seconds or a date; 0 when there is none.
func retryAfter(h http.Header, now time.Time) time.Duration {
	s := strings.TrimSpace(h.Get("Retry-After"))
	if n, err := strconv.Atoi(s); err == nil {
		return pause(time.Duration(min(max(n, 0), 1<<20)) * time.Second)
	}
	if at, err := http.ParseTime(s); err == nil {
		return pause(at.Sub(now))
	}
	return 0
}

// pause is d within reason: a slip of a service must not end a channel for a year.
func pause(d time.Duration) time.Duration { return min(max(d, 0), 24*time.Hour) }
