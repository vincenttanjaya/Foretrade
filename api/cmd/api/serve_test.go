package main

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"io"
	"io/fs"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/bcrypt"

	"github.com/vincenttanjaya/Foretrade/api/internal/config"
)

// spaDirs writes two built SPAs (index.html and one hashed asset each) and a
// secret beside them that no request may reach.
func spaDirs(t *testing.T) (web, admin string) {
	t.Helper()
	root := t.TempDir()
	for name, body := range map[string]string{
		"web/index.html": "web index", "web/assets/app-1a2b.js": "web js",
		"admin/index.html": "admin index", "admin/assets/admin-3c4d.js": "admin js", "secret.txt": "TOP-SECRET",
	} {
		p := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return filepath.Join(root, "web"), filepath.Join(root, "admin")
}

// The listeners' routes, against a stub API: PORT serves the web SPA and the
// API but the console's routes, ADMIN_PORT the console's SPA and the whole
// API, and a single listener the whole API plus WEB_DIR when set.
func TestSites(t *testing.T) {
	web, admin := spaDirs(t)
	api := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("api")) })
	adminLn := &net.TCPListener{}
	split := sites(api, config.Config{WebDir: web, AdminDir: admin}, adminLn)
	single := sites(api, config.Config{WebDir: web, AdminDir: admin}, nil)
	bare := sites(api, config.Config{}, nil)
	apiOnly := sites(api, config.Config{}, adminLn) // ADMIN_PORT without built SPAs
	do := func(h http.Handler, onAdmin bool, method, target string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, target, nil)
		if onAdmin {
			r = r.WithContext(listenerContext(r.Context(), adminLn, adminLn))
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	const page, asset = "no-cache", "public, max-age=31536000, immutable"
	for _, tc := range []struct {
		name    string
		h       http.Handler
		onAdmin bool
		method  string
		target  string
		code    int
		body    string
		cache   string
	}{
		{"web root", split, false, "GET", "/", 200, "web index", page},
		{"web deep link", split, false, "GET", "/trade/0700.HK", 200, "web index", page},
		{"web HEAD", split, false, "HEAD", "/portfolio", 200, "", page},
		{"web asset", split, false, "GET", "/assets/app-1a2b.js", 200, "web js", asset},
		{"web missing asset", split, false, "GET", "/assets/app-old.js", 404, "404 page not found\n", ""},
		{"web other SPA's asset", split, false, "GET", "/assets/admin-3c4d.js", 404, "404 page not found\n", ""},
		{"web api", split, false, "GET", "/api/me", 200, "api", ""},
		{"web login", split, false, "POST", "/api/auth/login", 200, "api", ""},
		{"web healthz", split, false, "GET", "/healthz", 200, "api", ""},
		{"web admin api", split, false, "GET", "/api/admin/users", 404, "404 page not found\n", ""},
		{"web admin api write", split, false, "POST", "/api/admin/users", 404, "404 page not found\n", ""},
		{"web admin api escaped", split, false, "GET", "/api/%61dmin/users", 404, "404 page not found\n", ""},
		{"web admin api root", split, false, "GET", "/api/admin/", 404, "404 page not found\n", ""},
		{"web oauth callback", split, false, "GET", "/auth/callback?code=c&state=s", 404, "404 page not found\n", ""},

		{"admin root", split, true, "GET", "/", 200, "admin index", page},
		{"admin deep link", split, true, "GET", "/users/42", 200, "admin index", page},
		{"admin asset", split, true, "GET", "/assets/admin-3c4d.js", 200, "admin js", asset},
		{"admin admin api", split, true, "GET", "/api/admin/users", 200, "api", ""},
		{"admin api", split, true, "GET", "/api/me", 200, "api", ""},
		{"admin oauth callback", split, true, "GET", "/auth/callback?code=c&state=s", 200, "api", ""},
		{"admin healthz", split, true, "GET", "/healthz", 200, "api", ""},

		{"single root", single, false, "GET", "/", 200, "web index", page},
		{"single admin api", single, false, "GET", "/api/admin/users", 200, "api", ""},
		{"single oauth callback", single, false, "GET", "/auth/callback", 200, "api", ""},
		{"single healthz", single, false, "GET", "/healthz", 200, "api", ""},

		{"bare root", bare, false, "GET", "/", 200, "api", ""},
		{"bare unknown", bare, false, "GET", "/settings", 200, "api", ""},
		{"bare admin api", bare, false, "GET", "/api/admin/users", 200, "api", ""},

		{"api-only web root", apiOnly, false, "GET", "/", 200, "api", ""},
		{"api-only web admin api", apiOnly, false, "GET", "/api/admin/users", 404, "404 page not found\n", ""},
		{"api-only admin admin api", apiOnly, true, "GET", "/api/admin/users", 200, "api", ""},
	} {
		w := do(tc.h, tc.onAdmin, tc.method, tc.target)
		if w.Code != tc.code || w.Body.String() != tc.body || w.Header().Get("Cache-Control") != tc.cache {
			t.Errorf("%s: %s %s = %d %q cache %q", tc.name, tc.method, tc.target, w.Code, w.Body, w.Header().Get("Cache-Control"))
		}
	}
	if ct := do(split, false, "GET", "/assets/app-1a2b.js").Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/javascript") {
		t.Errorf("asset type %q", ct)
	}
	if ct := do(split, false, "GET", "/portfolio").Header().Get("Content-Type"); ct != "text/html; charset=utf-8" {
		t.Errorf("index type %q", ct)
	}
	// Every SPA response refuses framing and type sniffing.
	for _, tc := range []struct {
		onAdmin bool
		target  string
	}{{false, "/"}, {false, "/assets/app-1a2b.js"}, {false, "/assets/app-old.js"}, {true, "/users/42"}} {
		h := do(split, tc.onAdmin, "GET", tc.target).Header()
		if h.Get("X-Frame-Options") != "DENY" || h.Get("X-Content-Type-Options") != "nosniff" || h.Get("Referrer-Policy") != "strict-origin-when-cross-origin" {
			t.Errorf("%s headers: %v", tc.target, h)
		}
		if h.Get("Cross-Origin-Opener-Policy") != "same-origin" || !strings.Contains(h.Get("Permissions-Policy"), "camera=()") {
			t.Errorf("%s headers: %v", tc.target, h)
		}
	}
	// A cached index revalidates to a 304.
	r := httptest.NewRequest("GET", "/portfolio", nil)
	r.Header.Set("If-Modified-Since", do(split, false, "GET", "/").Header().Get("Last-Modified"))
	w := httptest.NewRecorder()
	split.ServeHTTP(w, r)
	if w.Code != http.StatusNotModified {
		t.Errorf("revalidation: %d", w.Code)
	}
}

// Text assets go out gzipped to a client that takes it, once for each
// version of the file; images, fonts, ranges and everyone else get the file.
// Each form has its own ETag, length and type, and revalidates on its own.
func TestSPACompression(t *testing.T) {
	dir := t.TempDir()
	js, html := strings.Repeat("const a = 1;\n", 500), strings.Repeat("<p>hi</p>\n", 200)
	font, tiny := "wOF2"+strings.Repeat("\x00", 4000), "a{}"
	write := func(name, body string, mod time.Time) {
		t.Helper()
		p := filepath.Join(dir, name)
		if err := errors.Join(os.MkdirAll(filepath.Dir(p), 0o755), os.WriteFile(p, []byte(body), 0o644), os.Chtimes(p, mod, mod)); err != nil {
			t.Fatal(err)
		}
	}
	built := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	for name, body := range map[string]string{"index.html": html, "assets/app.js": js, "assets/x.woff2": font, "assets/tiny.css": tiny, "assets/logo.svg": "<svg>" + js, "notice.txt": js} {
		write(name, body, built)
	}
	srv := httptest.NewServer(site(http.NotFoundHandler(), dir, webCSP, false))
	defer srv.Close()
	c := &http.Client{Transport: &http.Transport{DisableCompression: true}}
	do := func(method, target string, headers ...string) (*http.Response, string) {
		t.Helper()
		r, err := http.NewRequest(method, srv.URL+target, nil)
		if err != nil {
			t.Fatal(err)
		}
		for i := 0; i < len(headers); i += 2 {
			r.Header.Set(headers[i], headers[i+1])
		}
		resp, err := c.Do(r)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		b, err := io.ReadAll(resp.Body)
		if err != nil {
			t.Fatalf("%s %s: %v", method, target, err)
		}
		if resp.Header.Get("Content-Encoding") == "gzip" && method == "GET" {
			zr, err := gzip.NewReader(bytes.NewReader(b))
			if err != nil {
				t.Fatal(err)
			}
			if b, err = io.ReadAll(zr); err != nil {
				t.Fatal(err)
			}
		}
		return resp, string(b)
	}
	const jsType, gz = "text/javascript; charset=utf-8", "gzip, deflate, br"
	for _, tc := range []struct {
		target, accept, encoding, ctype, body string
		vary                                  bool
	}{
		{"/assets/app.js", gz, "gzip", jsType, js, true},
		{"/assets/app.js", "", "", jsType, js, true},
		{"/assets/app.js", "gzip;q=0", "", jsType, js, true},
		{"/assets/app.js", "identity", "", jsType, js, true},
		{"/assets/logo.svg", gz, "gzip", "image/svg+xml", "<svg>" + js, true},
		{"/notice.txt", gz, "gzip", "text/plain; charset=utf-8", js, true},
		{"/", gz, "gzip", "text/html; charset=utf-8", html, true},
		{"/trade/BTC", gz, "gzip", "text/html; charset=utf-8", html, true},
		{"/assets/x.woff2", gz, "", "font/woff2", font, false},
		{"/assets/tiny.css", gz, "", "text/css; charset=utf-8", tiny, false}, // gzip would make it longer
	} {
		resp, body := do("GET", tc.target, "Accept-Encoding", tc.accept)
		h := resp.Header
		if resp.StatusCode != 200 || h.Get("Content-Encoding") != tc.encoding || h.Get("Content-Type") != tc.ctype || body != tc.body ||
			(h.Get("Vary") == "Accept-Encoding") != tc.vary {
			t.Errorf("%s %q: %d %v, %d bytes", tc.target, tc.accept, resp.StatusCode, h, len(body))
		}
		if resp.ContentLength <= 0 || (tc.encoding == "gzip") != (resp.ContentLength < int64(len(tc.body))) {
			t.Errorf("%s %q: Content-Length %d of %d", tc.target, tc.accept, resp.ContentLength, len(tc.body))
		}
		head, _ := do("HEAD", tc.target, "Accept-Encoding", tc.accept)
		if head.ContentLength != resp.ContentLength || head.Header.Get("Content-Encoding") != tc.encoding || head.Header.Get("ETag") != h.Get("ETag") {
			t.Errorf("HEAD %s %q: %d %v", tc.target, tc.accept, head.ContentLength, head.Header)
		}
		// Unchanged: a 304 with the same tag and no body or encoding.
		for _, cond := range [][2]string{{"If-None-Match", h.Get("ETag")}, {"If-Modified-Since", h.Get("Last-Modified")}} {
			if cond[1] == "" {
				t.Errorf("%s: nothing to revalidate with: %v", tc.target, h)
			}
			again, body := do("GET", tc.target, "Accept-Encoding", tc.accept, cond[0], cond[1])
			if again.StatusCode != 304 || body != "" || again.Header.Get("ETag") != h.Get("ETag") || again.Header.Get("Vary") != h.Get("Vary") ||
				again.Header.Get("Content-Encoding") != "" || again.Header.Get("Cache-Control") != h.Get("Cache-Control") {
				t.Errorf("%s %q %s: %d %v", tc.target, tc.accept, cond[0], again.StatusCode, again.Header)
			}
		}
	}

	zipped, _ := do("GET", "/assets/app.js", "Accept-Encoding", gz)
	bare, _ := do("GET", "/assets/app.js")
	if zipped.Header.Get("ETag") == bare.Header.Get("ETag") {
		t.Errorf("one ETag for two bodies: %s", bare.Header.Get("ETag"))
	}
	// A range is of the file, whatever the client accepts; one that follows a gzipped download starts over.
	for _, tc := range []struct {
		ifRange string
		code    int
		body    string
	}{{"", 206, js[13:26]}, {bare.Header.Get("ETag"), 206, js[13:26]}, {zipped.Header.Get("ETag"), 200, js}} {
		resp, body := do("GET", "/assets/app.js", "Accept-Encoding", gz, "Range", "bytes=13-25", "If-Range", tc.ifRange)
		if resp.StatusCode != tc.code || body != tc.body || resp.ContentLength != int64(len(tc.body)) || resp.Header.Get("Content-Encoding") != "" {
			t.Errorf("range, If-Range %q: %d %v %q", tc.ifRange, resp.StatusCode, resp.Header, body)
		}
	}
	if resp, _ := do("GET", "/assets/app.js", "Accept-Encoding", gz, "Range", "bytes=99999-"); resp.StatusCode != 416 || resp.Header.Get("Content-Encoding") != "" {
		t.Errorf("range past the end: %d %v", resp.StatusCode, resp.Header)
	}
	if resp, _ := do("GET", "/assets/app.js", "Accept-Encoding", gz, "If-Match", `"other"`); resp.StatusCode != 412 || resp.Header.Get("Content-Encoding") != "" {
		t.Errorf("If-Match: %d %v", resp.StatusCode, resp.Header)
	}
	if resp, _ := do("GET", "/index.html", "Accept-Encoding", gz); resp.Request.URL.Path != "/" || resp.StatusCode != 200 {
		t.Errorf("/index.html: %d at %s", resp.StatusCode, resp.Request.URL) // redirected to its directory
	}

	// An older build put back (a rollback) shows at once: its tag differs though its date is older.
	page, _ := do("GET", "/", "Accept-Encoding", gz)
	write("index.html", "<p>previous build</p>", built.Add(-time.Hour))
	resp, body := do("GET", "/", "Accept-Encoding", gz, "If-None-Match", page.Header.Get("ETag"), "If-Modified-Since", page.Header.Get("Last-Modified"))
	if resp.StatusCode != 200 || body != "<p>previous build</p>" {
		t.Errorf("rollback: %d %q", resp.StatusCode, body)
	}
}

// Each app's page carries its own policy: scripts from its origin and the
// page's own inline ones by hash, read from the file served.
func TestSPAContentSecurityPolicy(t *testing.T) {
	web, admin := spaDirs(t)
	adminLn := &net.TCPListener{}
	h := sites(http.NotFoundHandler(), config.Config{WebDir: web, AdminDir: admin}, adminLn)
	policy := func(onAdmin bool, target string) string {
		r := httptest.NewRequest("GET", target, nil)
		if onAdmin {
			r = r.WithContext(listenerContext(r.Context(), adminLn, adminLn))
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w.Header().Get("Content-Security-Policy")
	}
	directive := func(csp, name string) string {
		for d := range strings.SplitSeq(csp, "; ") {
			if k, v, _ := strings.Cut(d, " "); k == name {
				return v
			}
		}
		return "(none)"
	}
	write := func(page string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(web, "index.html"), []byte(page), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	hash := func(script string) string {
		sum := sha256.Sum256([]byte(script))
		return "'sha256-" + base64.StdEncoding.EncodeToString(sum[:]) + "'"
	}

	if got := directive(policy(false, "/"), "script-src"); got != "'self'" {
		t.Errorf("no inline script: script-src %s", got)
	}
	theme := "\n  var theme = 'dark' // </b>\n  document.title = theme\n"
	write("<head><script>" + theme + "</script>\n<script type=\"module\" crossorigin src=\"/assets/app-1a2b.js\"></script></head>")
	for _, target := range []string{"/", "/trade/BTC"} {
		if got := directive(policy(false, target), "script-src"); got != "'self' "+hash(theme) {
			t.Errorf("%s: script-src %s", target, got)
		}
	}
	// A checkout with CRLF line ends: the browser hashes the text it parsed, with \n.
	write("<script>" + strings.ReplaceAll(theme, "\n", "\r\n") + "</script><SCRIPT>b()</SCRIPT>")
	if got := directive(policy(false, "/"), "script-src"); got != "'self' "+hash(theme)+" "+hash("b()") {
		t.Errorf("changed page: script-src %s", got)
	}

	for _, tc := range []struct {
		onAdmin                        bool
		connect, style, images, worker string
	}{
		{false, "'self' wss://data-stream.binance.vision", "'self' 'unsafe-inline'", "'self' data: blob:", "'self'"},
		{true, "'self'", "'self'", "'self' data:", "(none)"},
	} {
		csp := policy(tc.onAdmin, "/")
		for name, want := range map[string]string{"default-src": "'none'", "connect-src": tc.connect, "style-src": tc.style, "img-src": tc.images,
			"worker-src": tc.worker, "manifest-src": tc.worker, "font-src": "'self'", "base-uri": "'none'", "form-action": "'none'", "frame-ancestors": "'none'"} {
			if got := directive(csp, name); got != want {
				t.Errorf("admin %v: %s %s", tc.onAdmin, name, got)
			}
		}
		if s := directive(csp, "script-src"); strings.Contains(s, "unsafe") || !strings.HasPrefix(s, "'self'") {
			t.Errorf("admin %v: script-src %s", tc.onAdmin, s)
		}
	}
	if got := policy(false, "/assets/app-1a2b.js"); got != "" {
		t.Errorf("a script needs no policy: %s", got)
	}
}

// Every socket the web app opens is in its policy: without the entry the
// chart's live candle stops, with nothing but a console error to show for it.
func TestCSPCoversSockets(t *testing.T) {
	src := os.DirFS("../../../web/src")
	found := 0
	err := fs.WalkDir(src, ".", func(name string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(name, ".ts") && !strings.HasSuffix(name, ".tsx") || strings.Contains(name, ".test.") {
			return err
		}
		b, err := fs.ReadFile(src, name)
		for _, origin := range regexp.MustCompile(`wss?://[\w.-]+`).FindAllString(string(b), -1) {
			found++
			if !strings.Contains(webCSP, " "+origin+";") {
				t.Errorf("%s opens %s, which webCSP refuses", name, origin)
			}
		}
		return err
	})
	if err != nil || found == 0 {
		t.Fatalf("%d sockets in web/src, %v", found, err)
	}
}

// No path, however encoded, reads a file outside the SPA's directory: a
// literal ".." is redirected to its clean in-root path, an escaped one refused.
func TestSPATraversal(t *testing.T) {
	web, _ := spaDirs(t)
	h := site(http.NotFoundHandler(), web, webCSP, false)
	for target, want := range map[string]int{
		"/../secret.txt": 307, "//../secret.txt": 307, "/secret.txt": 200,
		"/..%2fsecret.txt": 400, "/%2e%2e/secret.txt": 400, "/%2e%2e%2fsecret.txt": 400, "/..%5csecret.txt": 400,
		"/assets/..%2f..%2fsecret.txt": 400, "/assets/%2e%2e/%2e%2e/secret.txt": 400,
	} {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("GET", target, nil)) // parsed as the server parses a request line
		if w.Code != want || want == 307 && w.Header().Get("Location") != "/secret.txt" || want == 200 && w.Body.String() != "web index" ||
			strings.Contains(w.Body.String(), "TOP-SECRET") {
			t.Errorf("%s: %d %q %v", target, w.Code, w.Body, w.Header())
		}
	}
}

// The image's HEALTHCHECK passes only on a 200 from /healthz on PORT.
func TestHealthcheck(t *testing.T) {
	status := http.StatusOK
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/healthz" {
			status = http.StatusNotFound
		}
		w.WriteHeader(status)
	}))
	defer srv.Close()
	_, port, _ := net.SplitHostPort(srv.Listener.Addr().String())
	t.Setenv("PORT", port)
	if got := healthcheck(); got != 0 {
		t.Fatalf("healthy: %d", got)
	}
	status = http.StatusServiceUnavailable
	if got := healthcheck(); got != 1 {
		t.Fatalf("unhealthy: %d", got)
	}
	srv.Close()
	if got := healthcheck(); got != 1 {
		t.Fatalf("down: %d", got)
	}
}

// start binds ADMIN_PORT when set; a failed bind stops it before boot.
func TestStartAdminPortError(t *testing.T) {
	isolateAWS(t, "")
	t.Setenv("MODEL_KNOWLEDGE_CUTOFF", "")
	t.Setenv("PORT", "0")
	t.Setenv("ADMIN_PORT", "-1")
	if err := start(context.Background()); err == nil || !strings.Contains(err.Error(), "listen") {
		t.Fatalf("bad admin port: %v", err)
	}
}

// A failed boot closes the admin listener too.
func TestRunBootFailureClosesAdmin(t *testing.T) {
	isolateAWS(t, "")
	var lns [2]net.Listener
	for i := range lns {
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		lns[i] = ln
	}
	if err := runWithOptions(context.Background(), config.Config{}, lns[0], runOptions{admin: lns[1]}); err == nil {
		t.Fatal("run without a database must fail")
	}
	for _, ln := range lns {
		if _, err := ln.Accept(); !errors.Is(err, net.ErrClosed) {
			t.Fatalf("listener %s left open: %v", ln.Addr(), err)
		}
	}
}

// With an admin listener, the booted server serves the web SPA and the public
// API on PORT and the console's SPA and the whole API on ADMIN_PORT; an admin
// signs in on the console's port, the same session gets 404 for /api/admin/*
// on PORT, and shutdown closes both listeners.
func TestIntegrationListeners(t *testing.T) {
	if os.Getenv("INTEGRATION_DATABASE_URL") == "" {
		t.Skip("INTEGRATION_DATABASE_URL not set") // as boot would, before the listener below exists
	}
	web, admin := spaDirs(t)
	t.Setenv("WEB_DIR", web)
	t.Setenv("ADMIN_DIR", admin)
	aln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	console := "http://" + aln.Addr().String()
	t.Cleanup(func() { // after boot's cleanup has stopped the server
		if c, err := net.Dial("tcp", aln.Addr().String()); err == nil {
			c.Close()
			t.Error("admin listener still open after shutdown")
		}
	})
	s := boot(t, options{runtime: &runOptions{admin: aln}})

	email := "it-admin-" + strings.ToLower(rand.Text()) + "@example.test"
	hash, err := bcrypt.GenerateFromPassword([]byte(testPassword), bcrypt.MinCost)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(context.Background(), "insert into users (email, name, password_hash, role) values ($1, 'Admin', $2, 'admin')", email, hash); err != nil {
		t.Fatal(err)
	}
	c := s.client(t) // its jar sends the session to both ports: cookies ignore the port
	do := func(method, base, path, from string, body string) (int, string) {
		t.Helper()
		r, err := http.NewRequest(method, base+path, strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		if from != "" {
			r.Header.Set("Origin", from)
		}
		if method != http.MethodGet {
			r.Header.Set("Content-Type", "application/json")
		}
		resp, b := c.send(r)
		return resp.StatusCode, string(b)
	}
	for _, tc := range []struct {
		method, base, path, from, body string
		code                           int
		want                           string
	}{
		{"GET", s.url, "/", "", "", 200, "web index"},
		{"GET", s.url, "/portfolio", "", "", 200, "web index"},
		{"GET", s.url, "/healthz", "", "", 200, "ok"},
		{"GET", s.url, "/api/me", origin, "", 401, `"unauthorized"`},
		{"GET", console, "/", "", "", 200, "admin index"},
		{"GET", console, "/users", "", "", 200, "admin index"},
		{"GET", console, "/healthz", "", "", 200, "ok"},
		{"GET", console, "/api/admin/audit", adminOrigin, "", 401, `"unauthorized"`},
		{"POST", console, "/api/auth/login", adminOrigin, `{"email":"` + email + `","password":"` + testPassword + `"}`, 200, `"role":"admin"`},
		{"GET", console, "/api/admin/audit", adminOrigin, "", 200, `"entries"`},
		{"GET", s.url, "/api/admin/audit", "", "", 404, "404 page not found"},
		{"GET", s.url, "/api/me", origin, "", 200, email},
	} {
		if code, body := do(tc.method, tc.base, tc.path, tc.from, tc.body); code != tc.code || !strings.Contains(body, tc.want) {
			t.Errorf("%s %s%s: %d %.200s", tc.method, tc.base, tc.path, code, body)
		}
	}
}
