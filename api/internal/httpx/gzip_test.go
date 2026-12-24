package httpx

import (
	"bufio"
	"compress/gzip"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestAcceptsGzip(t *testing.T) {
	for header, want := range map[string]bool{
		"gzip": true, "GZIP": true, "gzip, deflate, br, zstd": true, "br;q=1.0, gzip;q=0.8, *;q=0.1": true, "*": true,
		"gzip;q=0.001": true, "gzip ; Q=1": true, "identity;q=0.5, gzip;q=1.0": true, "identity;q=0, gzip": true,
		"": false, "identity": false, "br": false, "gzip;q=0": false, "gzip;q=0.000, *": false, "*;q=0": false,
		"gzip;q=0.5, identity": false, "gzip;q=x": false, "x-gzipped": false,
	} {
		r := httptest.NewRequest("GET", "/", nil)
		if header != "" {
			r.Header.Set("Accept-Encoding", header)
		}
		if got := AcceptsGzip(r); got != want {
			t.Errorf("%q: %v", header, got)
		}
	}
	r := httptest.NewRequest("GET", "/", nil) // the header may be split over lines
	r.Header.Add("Accept-Encoding", "br")
	r.Header.Add("Accept-Encoding", "gzip")
	if !AcceptsGzip(r) {
		t.Error("second header line ignored")
	}
}

// gzipServer serves h behind the whole chain, as main wires it, and returns
// a function that sends one request with the Accept-Encoding given.
func gzipServer(t *testing.T, h http.HandlerFunc) func(method, path, accept string, headers ...string) (*http.Response, []byte) {
	t.Helper()
	srv := httptest.NewServer(Log(Recover(Gzip(CORS(nil, h)))))
	t.Cleanup(srv.Close)
	c := &http.Client{Transport: &http.Transport{DisableCompression: true}} // show what is on the wire
	return func(method, path, accept string, headers ...string) (*http.Response, []byte) {
		t.Helper()
		r, err := http.NewRequest(method, srv.URL+path, nil)
		if err != nil {
			t.Fatal(err)
		}
		if accept != "" {
			r.Header.Set("Accept-Encoding", accept)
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
			t.Fatalf("%s %s: %v", method, path, err)
		}
		return resp, b
	}
}

func gunzip(t *testing.T, b []byte) string {
	t.Helper()
	zr, err := gzip.NewReader(strings.NewReader(string(b)))
	if err != nil {
		t.Fatal(err)
	}
	out, err := io.ReadAll(zr)
	if err != nil {
		t.Fatal(err)
	}
	return string(out)
}

// Only a JSON body of gzipMin bytes or more is compressed, only for a client
// that takes gzip, and never on a path that holds credentials or identity.
func TestGzip(t *testing.T) {
	big := strings.Repeat("candle ", 1000)
	do := gzipServer(t, func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/small"):
			JSON(w, http.StatusOK, "tiny")
		case strings.HasSuffix(r.URL.Path, "/refused"):
			JSON(w, http.StatusBadRequest, big)
		case strings.HasSuffix(r.URL.Path, "/pieces"):
			w.Header().Set("Content-Type", "application/json; charset=utf-8")
			w.Header().Set("Content-Length", "7002")
			for piece := range strings.SplitAfterSeq(`"`+big+`"`, " ") {
				io.WriteString(w, piece)
			}
		case strings.HasSuffix(r.URL.Path, "/image"):
			w.Header().Set("Content-Type", "image/png")
			io.WriteString(w, big)
		case strings.HasSuffix(r.URL.Path, "/encoded"):
			w.Header().Set("Content-Type", "application/json")
			w.Header().Set("Content-Encoding", "br")
			io.WriteString(w, big)
		case strings.HasSuffix(r.URL.Path, "/gone"):
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusNoContent)
		case strings.HasSuffix(r.URL.Path, "/empty"):
			w.WriteHeader(StatusClientClosed)
		default:
			JSON(w, http.StatusOK, big)
		}
	})
	for _, tc := range []struct {
		path, accept string
		status       int
		encoding     string
		body         string
		never        bool // whatever the client accepts
	}{
		{"/api/market/candles", "gzip", 200, "gzip", big, false},
		{"/api/market/candles", "", 200, "", big, false},
		{"/api/market/candles", "gzip;q=0", 200, "", big, false},
		{"/api/market/candles", "identity", 200, "", big, false},
		{"/api/market/refused", "gzip", 400, "gzip", big, false},
		{"/api/market/pieces", "gzip", 200, "gzip", big, false},
		{"/api/market/pieces", "", 200, "", big, false},
		{"/api/market/small", "gzip", 200, "", "tiny", false},
		{"/api/market/image", "gzip", 200, "", big, false},
		{"/api/market/encoded", "gzip", 200, "br", big, false},
		{"/api/market/gone", "gzip", 204, "", "", false},
		{"/api/market/empty", "gzip", StatusClientClosed, "", "", false},
		// BREACH: never compressed
		{"/api/auth/login", "gzip", 200, "", big, true},
		{"/api/admin/settings", "gzip", 200, "", big, true},
		{"/api/%61dmin/users", "gzip", 200, "", big, true},
		{"/auth/callback", "gzip", 200, "", big, true},
		{"/api/me", "gzip", 200, "", big, true},
		{"/api/me/profile", "gzip", 200, "", big, true},
		{"/api/notifications/channels", "gzip", 200, "", big, true},
		{"/api/notifications", "gzip", 200, "gzip", big, false},
	} {
		resp, b := do("GET", tc.path, tc.accept)
		body := string(b)
		if tc.encoding == "gzip" {
			if len(b) > len(tc.body)/10 {
				t.Errorf("%s: %d bytes of gzip", tc.path, len(b))
			}
			body = gunzip(t, b)
		}
		if s := ""; json.Unmarshal([]byte(body), &s) == nil {
			body = s
		}
		if resp.StatusCode != tc.status || resp.Header.Get("Content-Encoding") != tc.encoding || body != tc.body {
			t.Errorf("%s %q: %d %q, %d bytes", tc.path, tc.accept, resp.StatusCode, resp.Header.Get("Content-Encoding"), len(body))
		}
		if vary := strings.Join(resp.Header.Values("Vary"), ", "); strings.Contains(vary, "Accept-Encoding") == tc.never {
			t.Errorf("%s: Vary %q", tc.path, vary)
		}
	}
	// HEAD answers with GET's headers and no body.
	if resp, b := do("HEAD", "/api/market/candles", "gzip"); resp.Header.Get("Content-Encoding") != "gzip" || len(b) != 0 {
		t.Errorf("HEAD: %v, %d bytes", resp.Header, len(b))
	}
}

// A compressed body's ETag is weak, and either form of it revalidates.
func TestGzipETag(t *testing.T) {
	const tag = `"abc-849"`
	do := gzipServer(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("ETag", tag)
		if r.Header.Get("If-None-Match") == tag {
			w.WriteHeader(http.StatusNotModified)
			return
		}
		JSON(w, http.StatusOK, strings.Repeat("row ", 1000))
	})
	for accept, want := range map[string]string{"gzip": "W/" + tag, "identity": tag} {
		resp, _ := do("GET", "/api/market/instruments", accept)
		if got := resp.Header.Get("ETag"); got != want {
			t.Errorf("%s: ETag %q", accept, got)
		}
		for _, next := range []string{"gzip", "identity"} { // the client may change its mind
			if resp, b := do("GET", "/api/market/instruments", next, "If-None-Match", want); resp.StatusCode != http.StatusNotModified || len(b) != 0 ||
				resp.Header.Get("Content-Encoding") != "" || resp.Header.Get("ETag") != tag {
				t.Errorf("%s then %s: %d %v", accept, next, resp.StatusCode, resp.Header)
			}
		}
	}
}

// Every frame of an event stream arrives as it is sent, uncompressed; so does
// a JSON body its handler flushes, even once it is being compressed.
func TestGzipStreams(t *testing.T) {
	next := make(chan bool)
	srv := httptest.NewServer(Log(Recover(Gzip(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/chat/stream":
			sse, err := NewSSE(w)
			if err != nil {
				t.Error(err)
				return
			}
			for range next {
				if err := sse.Send("delta", strings.Repeat("x", 2*gzipMin)); err != nil {
					t.Error(err)
				}
			}
		case "/api/flushed":
			w.Header().Set("Content-Type", "application/json")
			io.WriteString(w, "[1,\n")
			if err := http.NewResponseController(w).Flush(); err != nil {
				t.Error(err)
			}
			<-next
			io.WriteString(w, strings.Repeat("2,\n", gzipMin)+"3]\n")
		case "/api/long":
			w.Header().Set("Content-Type", "application/json")
			io.WriteString(w, `"`+strings.Repeat("y", gzipMin)+"\n")
			if err := http.NewResponseController(w).Flush(); err != nil {
				t.Error(err)
			}
			<-next
			io.WriteString(w, "z\"\n")
		}
	})))))
	defer srv.Close()
	get := func(path string) (*http.Response, *bufio.Reader) {
		t.Helper()
		r, _ := http.NewRequest("GET", srv.URL+path, nil)
		r.Header.Set("Accept-Encoding", "gzip")
		resp, err := (&http.Client{Timeout: 10 * time.Second}).Do(r)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { resp.Body.Close() })
		return resp, bufio.NewReader(resp.Body)
	}

	resp, body := get("/api/chat/stream") // the header arrives before the first event
	if ct := resp.Header.Get("Content-Type"); ct != "text/event-stream" || resp.Header.Get("Content-Encoding") != "" {
		t.Fatalf("stream: %v", resp.Header)
	}
	for range 3 {
		next <- true
		if line, err := body.ReadString('\n'); err != nil || line != "event: delta\n" {
			t.Fatalf("frame: %q %v", line, err)
		}
		body.ReadString('\n')
		body.ReadString('\n')
	}
	close(next)
	if rest, err := io.ReadAll(body); err != nil || len(rest) != 0 {
		t.Fatalf("end: %q %v", rest, err)
	}

	next = make(chan bool)
	resp, body = get("/api/flushed")
	if line, err := body.ReadString('\n'); err != nil || line != "[1,\n" || resp.Header.Get("Content-Encoding") != "" {
		t.Fatalf("flushed: %q %v %v", line, err, resp.Header)
	}
	next <- true
	if rest, err := io.ReadAll(body); err != nil || !strings.HasSuffix(string(rest), "3]\n") {
		t.Fatalf("flushed rest: %d bytes %v", len(rest), err)
	}

	resp, body = get("/api/long")
	zr, err := gzip.NewReader(body)
	if err != nil || resp.Header.Get("Content-Encoding") != "gzip" {
		t.Fatalf("long: %v %v", err, resp.Header)
	}
	plain := bufio.NewReader(zr)
	if line, err := plain.ReadString('\n'); err != nil || len(line) != gzipMin+2 {
		t.Fatalf("long: %d bytes %v", len(line), err)
	}
	next <- true
	if rest, err := io.ReadAll(plain); err != nil || string(rest) != "z\"\n" {
		t.Fatalf("long rest: %q %v", rest, err)
	}
}

// A handler that panics with its reply still held answers Recover's 500 alone.
func TestGzipPanic(t *testing.T) {
	do := gzipServer(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"half":`)
		panic("boom")
	})
	resp, b := do("GET", "/api/market/candles", "gzip")
	if resp.StatusCode != http.StatusInternalServerError || resp.Header.Get("Content-Encoding") != "" ||
		string(b) != `{"error":{"code":"internal","message":"Something went wrong."}}`+"\n" {
		t.Fatalf("%d %v %q", resp.StatusCode, resp.Header, b)
	}
}
