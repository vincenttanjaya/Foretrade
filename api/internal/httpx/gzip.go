package httpx

import (
	"cmp"
	"compress/gzip"
	"io"
	"mime"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
)

// gzipMin is the smallest JSON body worth compressing: below it the saving
// is less than a packet.
const gzipMin = 1 << 10

// gzipNever are the paths whose JSON always goes out uncompressed. BREACH
// reads a secret out of a compressed reply that also holds text the attacker
// picks, by the reply's size, over many requests. No reply holds a session
// token (an HttpOnly cookie) or a CSRF token (there is none), but these hold
// credentials or identity: a sign-in echoes the submitted email, the console
// returns generated passwords, key hints and everyone's email next to fields
// the caller sent, and a channel shows its webhook's hint. Everywhere else
// a GET echoes none of its query, but for the screener's unknown tickers,
// beside public quotes only; and CSRF refuses the cross-site POST that could
// choose anything more. A new route that puts a secret next to its input
// belongs in this list.
var gzipNever = []string{"/api/auth/", "/api/admin/", "/auth/", "/api/me", "/api/notifications/channels"}

var gzipWriters = sync.Pool{New: func() any { return gzip.NewWriter(io.Discard) }}

// Gzip compresses JSON replies of gzipMin bytes or more for the clients that
// accept it, except gzipNever's. Anything else passes through untouched, and
// so does a handler that flushes before the reply is that long: an event
// stream stays a stream.
func Gzip(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if slices.ContainsFunc(gzipNever, func(p string) bool { return strings.HasPrefix(r.URL.Path, p) }) {
			next.ServeHTTP(w, r)
			return
		}
		w.Header().Add("Vary", "Accept-Encoding")
		// A compressed reply's ETag is weak (commit), and If-None-Match compares
		// weakly: hand the handler the tag it issued.
		if match := r.Header.Get("If-None-Match"); strings.Contains(match, `W/"`) {
			r = r.Clone(r.Context())
			r.Header.Set("If-None-Match", strings.ReplaceAll(match, `W/"`, `"`))
		}
		if !AcceptsGzip(r) {
			next.ServeHTTP(w, r)
			return
		}
		gw := &gzipWriter{ResponseWriter: w}
		next.ServeHTTP(gw, r) // a panic leaves a reply still held unsent, so Recover's 500 is the whole of it
		gw.close()
	})
}

// AcceptsGzip reports whether r's Accept-Encoding allows gzip and does not
// prefer the bare bytes. No header means no.
func AcceptsGzip(r *http.Request) bool {
	q := map[string]float64{}
	for part := range strings.SplitSeq(strings.Join(r.Header.Values("Accept-Encoding"), ","), ",") {
		coding, params, _ := strings.Cut(part, ";")
		weight := 1.0
		if k, v, ok := strings.Cut(params, "="); ok && strings.EqualFold(strings.TrimSpace(k), "q") {
			weight, _ = strconv.ParseFloat(strings.TrimSpace(v), 64) // unreadable: 0, not accepted
		}
		q[strings.ToLower(strings.TrimSpace(coding))] = weight
	}
	gz, named := q["gzip"]
	if !named {
		gz = q["*"]
	}
	return gz > 0 && gz >= q["identity"]
}

// gzipWriter holds a JSON reply's first bytes until there are gzipMin of
// them, then compresses; a shorter one goes out as it is.
type gzipWriter struct {
	http.ResponseWriter
	status int          // the handler's, while the reply is held
	held   []byte       // the body so far, while the reply is held
	sent   bool         // the header is out: no longer held
	gz     *gzip.Writer // set once the reply is being compressed
}

func (w *gzipWriter) WriteHeader(code int) {
	if w.sent || code < http.StatusOK { // a repeat is net/http's to report; a 1xx is not the reply
		w.ResponseWriter.WriteHeader(code)
		return
	}
	if w.status != 0 {
		return
	}
	w.status = code
	h := w.Header()
	mt, _, _ := mime.ParseMediaType(h.Get("Content-Type"))
	if mt != "application/json" || h.Get("Content-Encoding") != "" || h.Get("Content-Range") != "" ||
		code == http.StatusNoContent || code == http.StatusNotModified {
		w.send()
	}
}

func (w *gzipWriter) Write(p []byte) (int, error) {
	if w.status == 0 && !w.sent {
		w.WriteHeader(http.StatusOK)
	}
	if !w.sent {
		if len(w.held)+len(p) < gzipMin {
			w.held = append(w.held, p...)
			return len(p), nil
		}
		h := w.Header()
		h.Set("Content-Encoding", "gzip")
		h.Del("Content-Length") // the uncompressed one
		if tag := h.Get("ETag"); strings.HasPrefix(tag, `"`) {
			h.Set("ETag", "W/"+tag) // the same data, not the same bytes
		}
		w.gz = gzipWriters.Get().(*gzip.Writer)
		w.gz.Reset(w.ResponseWriter)
		if err := w.send(); err != nil {
			return 0, err
		}
	}
	if w.gz != nil {
		return w.gz.Write(p)
	}
	return w.ResponseWriter.Write(p)
}

// send writes the header and the bytes held.
func (w *gzipWriter) send() error {
	w.sent = true
	w.ResponseWriter.WriteHeader(cmp.Or(w.status, http.StatusOK))
	if len(w.held) == 0 {
		return nil
	}
	_, err := w.Write(w.held)
	w.held = nil
	return err
}

// FlushError serves http.ResponseController.Flush: a handler that flushes is
// streaming, so a reply still held goes out uncompressed.
func (w *gzipWriter) FlushError() error {
	if !w.sent {
		if err := w.send(); err != nil {
			return err
		}
	}
	if w.gz != nil {
		if err := w.gz.Flush(); err != nil {
			return err
		}
	}
	return http.NewResponseController(w.ResponseWriter).Flush()
}

// Unwrap lets http.ResponseController reach the connection's deadlines.
func (w *gzipWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func (w *gzipWriter) close() {
	if !w.sent && w.status != 0 {
		w.send()
	}
	if w.gz != nil {
		w.gz.Close()
		gzipWriters.Put(w.gz)
	}
}
