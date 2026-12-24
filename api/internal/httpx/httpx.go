// Package httpx holds the HTTP plumbing shared by every handler: JSON in/out,
// the contract's error shape, the request user, SSE, and the middleware chain.
package httpx

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"mime"
	"net/http"
	"os"
	"regexp"
	"slices"
	"time"
)

const maxBody = 64 << 10

func JSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("X-Content-Type-Options", "nosniff") // the body echoes user text
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(v)
}

// Error writes {"error":{"code":…,"message":…}}.
func Error(w http.ResponseWriter, status int, code, msg string) {
	JSON(w, status, map[string]any{"error": map[string]string{"code": code, "message": msg}})
}

// StatusClientClosed is recorded for requests the client abandoned (nginx's 499).
const StatusClientClosed = 499

// ServerError logs err and writes a generic 500; internals never reach the client.
// A request the client cancelled is not a server fault: debug log and 499.
func ServerError(w http.ResponseWriter, r *http.Request, err error) {
	if errors.Is(err, context.Canceled) {
		slog.Debug("request canceled", "method", r.Method, "path", logPath(r), "err", err)
		w.WriteHeader(StatusClientClosed)
		return
	}
	slog.Error("request failed", "method", r.Method, "path", logPath(r), "err", err)
	Error(w, http.StatusInternalServerError, "internal", "Something went wrong.")
}

// Decode reads a JSON body capped at 64 KiB, without NUL characters. Its error text is safe to show the client.
func Decode(w http.ResponseWriter, r *http.Request, v any) error {
	return decode(w, r, v, maxBody, false)
}

// escapedNUL is a JSON \u0000 escape, not an escaped backslash before "u0000".
var escapedNUL = regexp.MustCompile(`(^|[^\\])(\\\\)*\\u0000`)

// HasNUL reports whether any text in v (a value encoding/json accepts) holds a
// NUL character, which Postgres can't store.
func HasNUL(v any) bool {
	b, err := json.Marshal(v)
	return err == nil && escapedNUL.Match(b)
}

// ErrNUL refuses text HasNUL finds.
var ErrNUL = errors.New("text can't contain a NUL character")

// DecodeLimit preserves Decode's safe errors with an endpoint-specific wire
// cap. It lets a NUL through, since attachments clean their own names: the
// caller checks its other text with HasNUL.
func DecodeLimit(w http.ResponseWriter, r *http.Request, v any, limit int64) error {
	return decode(w, r, v, limit, true)
}

func decode(w http.ResponseWriter, r *http.Request, v any, limit int64, nul bool) error {
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, limit))
	if err == nil && !nul && escapedNUL.Match(body) {
		return ErrNUL
	}
	dec := json.NewDecoder(bytes.NewReader(body))
	if err == nil {
		err = dec.Decode(v)
	}
	if err == nil {
		var extra any
		err = dec.Decode(&extra)
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err == nil {
			return errors.New("request body must contain one JSON value")
		}
	}
	var tooBig *http.MaxBytesError
	var syntax *json.SyntaxError
	var typ *json.UnmarshalTypeError
	switch {
	case err == nil:
		return nil
	case errors.Is(err, io.EOF):
		return errors.New("request body must be a JSON object")
	case errors.As(err, &tooBig):
		return errors.New("request body is too large")
	case errors.Is(err, os.ErrDeadlineExceeded):
		return errors.New("request body took too long to arrive")
	case errors.As(err, &syntax), errors.Is(err, io.ErrUnexpectedEOF):
		return errors.New("request body is not valid JSON")
	case errors.As(err, &typ) && typ.Field != "":
		return fmt.Errorf("field %q has the wrong type", typ.Field)
	default:
		return errors.New("request body is not valid JSON")
	}
}

type userKey struct{}

func WithUser(ctx context.Context, userID string) context.Context {
	return context.WithValue(ctx, userKey{}, userID)
}

// UserID is the authenticated user's id, or "" outside auth.Service.Require.
func UserID(ctx context.Context) string {
	id, _ := ctx.Value(userKey{}).(string)
	return id
}

// SSE writes text/event-stream frames, flushing after each one.
type SSE struct {
	w  http.ResponseWriter
	rc *http.ResponseController
}

func NewSSE(w http.ResponseWriter) (*SSE, error) {
	h := w.Header()
	h.Set("Content-Type", "text/event-stream")
	h.Set("Cache-Control", "no-cache")
	h.Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	s := &SSE{w: w, rc: http.NewResponseController(w)}
	if err := s.rc.Flush(); err != nil {
		return nil, fmt.Errorf("sse: %w", err)
	}
	return s, nil
}

func (s *SSE) Send(event string, data any) error {
	b, err := json.Marshal(data)
	if err != nil {
		return err
	}
	// A slow or departed reader must not hold the stream mutex indefinitely.
	// The deadline is per frame; model think time between frames is unchanged.
	s.rc.SetWriteDeadline(time.Now().Add(10 * time.Second))
	if _, err := fmt.Fprintf(s.w, "event: %s\ndata: %s\n\n", event, b); err != nil {
		return err
	}
	return s.rc.Flush()
}

// Ping writes an SSE comment so proxies keep an idle stream open.
func (s *SSE) Ping() error {
	s.rc.SetWriteDeadline(time.Now().Add(10 * time.Second))
	if _, err := io.WriteString(s.w, ": ping\n\n"); err != nil {
		return err
	}
	return s.rc.Flush()
}

// Log records method, path, status and duration. Never bodies or query strings.
// A healthy /healthz is skipped: the image's HEALTHCHECK polls it every 10 s.
func Log(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		rec := &statusRecorder{ResponseWriter: w, status: http.StatusOK}
		next.ServeHTTP(rec, r)
		if r.URL.Path == "/healthz" && rec.status == http.StatusOK {
			return
		}
		slog.Info("http", "method", r.Method, "path", logPath(r), "status", rec.status,
			"ms", time.Since(start).Milliseconds())
	})
}

type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (r *statusRecorder) WriteHeader(code int) {
	r.status = code
	r.ResponseWriter.WriteHeader(code)
}

// Unwrap lets http.ResponseController reach Flush on the real writer (SSE).
func (r *statusRecorder) Unwrap() http.ResponseWriter { return r.ResponseWriter }

// Recover turns a handler panic into a logged 500.
func Recover(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if v := recover(); v != nil {
				if v == http.ErrAbortHandler {
					panic(v)
				}
				ServerError(w, r, fmt.Errorf("panic: %v", v))
			}
		}()
		next.ServeHTTP(w, r)
	})
}

// A body gets bodyGrace plus a second per bodyRate bytes to arrive. The rate
// lets the largest upload (32 MiB) through a slow phone's link.
var bodyGrace = 30 * time.Second // a var for tests

const (
	bodyRate    = 32 << 10
	largestBody = 32 << 20 // no endpoint reads more, and a chunked body names no length
)

// BodyDeadline bounds how long a request's body may take to arrive, whether or
// not the handler reads it (the server drains an unread one before it answers).
// http.Server.ReadTimeout would do it too, but it goes on after the body and
// cuts off a long answer.
func BodyDeadline(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if n := r.ContentLength; n != 0 {
			if n < 0 || n > largestBody {
				n = largestBody
			}
			rc := http.NewResponseController(w)
			if rc.SetReadDeadline(time.Now().Add(bodyGrace+time.Duration(n)*time.Second/bodyRate)) == nil {
				r.Body = &timedBody{r.Body, rc}
			}
		}
		next.ServeHTTP(w, r)
	})
}

// timedBody lifts the deadline once the whole body is in: from then on the
// server reads the connection only to notice that the client left.
type timedBody struct {
	io.ReadCloser
	rc *http.ResponseController
}

func (b *timedBody) Read(p []byte) (int, error) {
	n, err := b.ReadCloser.Read(p)
	if err == io.EOF {
		b.rc.SetReadDeadline(time.Time{})
	}
	return n, err
}

// CORS echoes an allowed Origin with credentials and answers preflights with 204.
func CORS(allowed []string, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		origin := r.Header.Get("Origin")
		w.Header().Add("Vary", "Origin")
		if origin != "" && slices.Contains(allowed, origin) {
			h := w.Header()
			h.Set("Access-Control-Allow-Origin", origin)
			h.Set("Access-Control-Allow-Credentials", "true")
			if r.Method == http.MethodOptions {
				h.Set("Access-Control-Allow-Methods", "GET,POST,PUT,PATCH,DELETE,OPTIONS")
				h.Set("Access-Control-Allow-Headers", "Content-Type")
				h.Set("Access-Control-Max-Age", "600")
			}
		}
		if r.Method == http.MethodOptions && r.Header.Get("Access-Control-Request-Method") != "" {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// CSRF requires every state-changing request to be application/json (a type
// a cross-site form cannot send without a preflight) and, when an Origin is
// present, to come from an allowed origin. An unlisted origin is logged: it is
// usually the operator's own new host, missing from ALLOWED_ORIGINS.
func CSRF(allowed []string, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet, http.MethodHead, http.MethodOptions:
			next.ServeHTTP(w, r)
			return
		}
		mt, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
		origin := r.Header.Get("Origin")
		badOrigin := origin != "" && !slices.Contains(allowed, origin)
		if badOrigin {
			slog.Warn("cross-site request rejected: origin not in ALLOWED_ORIGINS", "origin", origin, "path", logPath(r))
		}
		if mt != "application/json" || badOrigin {
			Error(w, http.StatusForbidden, "forbidden", "Cross-site request rejected.")
			return
		}
		next.ServeHTTP(w, r)
	})
}
