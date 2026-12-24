package main

import (
	"bytes"
	"cmp"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"mime"
	"net"
	"net/http"
	"os"
	"path"
	"strings"
	"sync"
	"time"

	"github.com/vincenttanjaya/Foretrade/api/internal/config"
	"github.com/vincenttanjaya/Foretrade/api/internal/httpx"
)

// Serving (contract §3): one process serves the API and the built SPAs. With
// ADMIN_PORT, PORT is the public listener (the web app and the API without
// the console's routes) and ADMIN_PORT the console's (the admin SPA, the
// whole API and the OAuth callback). Without it, PORT serves everything.

type adminConnKey struct{}

// listenerContext is the base context of ln's requests; the admin listener's
// are marked so sites can tell them apart on one http.Server.
func listenerContext(ctx context.Context, ln, admin net.Listener) context.Context {
	if admin != nil && ln == admin {
		return context.WithValue(ctx, adminConnKey{}, true)
	}
	return ctx
}

// sites routes each request by the listener it arrived on (listenerContext).
// Without an admin listener it is the single listener of old: the whole API,
// plus WEB_DIR's SPA when set.
func sites(api http.Handler, cfg config.Config, admin net.Listener) http.Handler {
	if admin == nil {
		return site(api, cfg.WebDir, true)
	}
	web, console := site(api, cfg.WebDir, false), site(api, cfg.AdminDir, true)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Context().Value(adminConnKey{}) != nil {
			console.ServeHTTP(w, r)
			return
		}
		web.ServeHTTP(w, r)
	})
}

// site is one listener's routes: the API's prefixes go to api, the console's
// (/api/admin/, /auth/) only when console is set, else 404; every other path
// is dir's SPA, or the API when dir is "".
func site(api http.Handler, dir string, console bool) http.Handler {
	if dir == "" && console {
		return api
	}
	mux := http.NewServeMux()
	mux.Handle("/api/", api)
	mux.Handle("/healthz", api)
	gated := api
	if !console {
		gated = http.NotFoundHandler() // the console's API and its OAuth callback answer on ADMIN_PORT only
	}
	mux.Handle("/api/admin/", gated)
	mux.Handle("/auth/", gated)
	if dir == "" {
		mux.Handle("/", api)
	} else {
		mux.Handle("/", spa(dir))
	}
	return mux
}

// spa serves dir's files and answers every other path with index.html, so
// the client router resolves deep links. Vite's /assets/ names carry a content
// hash: cached for a year. Everything else revalidates, so a new image shows
// at once. A missing asset is a 404, never index.html: a stale page asking
// for a replaced bundle must not cache HTML as its script. No site may frame
// either console (clickjacking). Text goes out gzipped to a client that takes it.
func spa(dir string) http.Handler {
	b := &bundle{root: os.DirFS(dir), files: map[string]*bundled{}}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Referrer-Policy", "strict-origin-when-cross-origin")
		name := strings.TrimPrefix(path.Clean("/"+r.URL.Path), "/") // never above root: Clean drops leading ".."
		asset := strings.HasPrefix(name, "assets/")
		if st, err := fs.Stat(b.root, name); err != nil || st.IsDir() {
			if asset {
				http.NotFound(w, r)
				return
			}
			name = "index.html"
		}
		if asset {
			w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		} else {
			w.Header().Set("Cache-Control", "no-cache")
		}
		// ServeFileFS also refuses ".." left in the path with a 400, and sends /index.html to its directory.
		plain := strings.Contains(r.URL.Path, "..") || strings.HasSuffix(r.URL.Path, "/index.html")
		if f, err := b.file(name); err == nil && !plain { // on an error ServeFileFS answers it
			h.Set("ETag", `"`+f.sum+`"`)
			if f.gz != nil {
				h.Add("Vary", "Accept-Encoding")
				if httpx.AcceptsGzip(r) && r.Header.Get("Range") == "" { // a range is of the file itself
					h.Set("ETag", `"`+f.sum+`-gz"`) // other bytes, so another tag: an If-Range never mixes the two
					h.Set("Content-Type", f.ctype)
					http.ServeContent(gzipped{w}, r, name, f.mod, bytes.NewReader(f.gz))
					return
				}
			}
		}
		http.ServeFileFS(w, r, b.root, name)
	})
}

// bundle is one built SPA: its files, and what is worked out from each the
// first time it is asked for.
// ponytail: the gzipped copies stay in memory, about a third of the bundle's text; precompress in the image if that matters
type bundle struct {
	root  fs.FS
	mu    sync.Mutex
	files map[string]*bundled
}

// bundled is what is kept of one file until it changes on disk.
type bundled struct {
	mod  time.Time
	size int64

	mu    sync.Mutex // guards the rest until sum is set
	sum   string     // of the content: its ETag
	ctype string
	gz    []byte // nil when gzip would not make it smaller
}

func (b *bundle) file(name string) (*bundled, error) {
	st, err := fs.Stat(b.root, name)
	if err != nil {
		return nil, err
	}
	b.mu.Lock()
	f := b.files[name]
	if f == nil || !f.mod.Equal(st.ModTime()) || f.size != st.Size() {
		f = &bundled{mod: st.ModTime(), size: st.Size()}
		b.files[name] = f
	}
	b.mu.Unlock()
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.sum != "" {
		return f, nil
	}
	raw, err := fs.ReadFile(b.root, name)
	if err != nil {
		return nil, err
	}
	f.ctype = cmp.Or(mime.TypeByExtension(path.Ext(name)), http.DetectContentType(raw))
	if compressible(f.ctype) {
		var buf bytes.Buffer
		zw, _ := gzip.NewWriterLevel(&buf, gzip.BestCompression) // the level is valid
		zw.Write(raw)                                            // a Buffer takes every write
		zw.Close()
		if buf.Len() < len(raw) {
			f.gz = bytes.Clone(buf.Bytes())
		}
	}
	f.sum = fmt.Sprintf("%x", sha256.Sum256(raw))[:32]
	return f, nil
}

// compressible reports whether files of the type are text: an image or a
// woff2 font is compressed already.
func compressible(ctype string) bool {
	mt, _, _ := mime.ParseMediaType(ctype)
	return strings.HasPrefix(mt, "text/") || strings.HasSuffix(mt, "+xml") || mt == "application/json" || mt == "application/javascript"
}

// gzipped marks a file's gzipped bytes as such once ServeContent sends them:
// told earlier, it would leave Content-Length out; and a 304 or 412 has no
// such body.
type gzipped struct{ http.ResponseWriter }

func (w gzipped) WriteHeader(code int) {
	if code == http.StatusOK {
		w.Header().Set("Content-Encoding", "gzip")
	}
	w.ResponseWriter.WriteHeader(code)
}

// serveAdmin serves srv on admin in the background when there is one; an
// unexpected failure calls stop. The channel yields that error once Serve returns.
func serveAdmin(srv *http.Server, admin net.Listener, stop func()) <-chan error {
	done := make(chan error, 1)
	if admin == nil {
		done <- nil
		return done
	}
	slog.Info("listening", "addr", admin.Addr().String(), "listener", "admin")
	go func() {
		err := srv.Serve(admin)
		if errors.Is(err, http.ErrServerClosed) {
			err = nil
		} else {
			stop()
		}
		done <- err
	}()
	return done
}

// healthcheck is "api healthcheck", the image's HEALTHCHECK (distroless has
// no shell or curl): 0 when this container's /healthz on PORT answers 200.
func healthcheck() int {
	resp, err := (&http.Client{Timeout: 3 * time.Second}).Get("http://127.0.0.1:" + cmp.Or(os.Getenv("PORT"), "8080") + "/healthz")
	if err != nil {
		return 1
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return 1
	}
	return 0
}
