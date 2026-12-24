package httpx

import (
	"encoding/base64"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
)

func TestCursor(t *testing.T) {
	before := func(raw string) (*Cursor, bool) {
		return Before(httptest.NewRequest("GET", "/api/x?before="+url.QueryEscape(raw), nil))
	}
	// Microseconds, Postgres's precision, survive the trip; a local time travels as UTC.
	in := &Cursor{At: time.Date(2026, 10, 5, 19, 0, 0, 123456000, time.FixedZone("+07", 7*3600)), ID: "6f1c2c1e-0000-4000-8000-000000000000"}
	raw := in.Encode()
	if raw == nil || strings.Trim(*raw, "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789-_") != "" {
		t.Fatalf("not URL-safe: %v", raw)
	}
	if got, ok := before(*raw); !ok || got == nil || !got.At.Equal(in.At) || got.At.Location() != time.UTC || got.ID != in.ID {
		t.Fatalf("round trip: %+v %v", got, ok)
	}
	if (*Cursor)(nil).Encode() != nil {
		t.Fatal("no cursor must encode to nil")
	}
	if got, ok := before(""); got != nil || !ok {
		t.Fatalf("no cursor: %v %v", got, ok)
	}
	enc := func(s string) string { return base64.RawURLEncoding.EncodeToString([]byte(s)) }
	for name, raw := range map[string]string{
		"not base64": "!!!", "padded": *raw + "==", "not JSON": enc("nope"), "empty object": enc("{}"),
		"no time": enc(`{"id":"6f1c2c1e-0000-4000-8000-000000000000"}`), "no id": enc(`{"at":"2026-10-05T12:00:00Z"}`),
		"bad time":  enc(`{"at":"yesterday","id":"6f1c2c1e-0000-4000-8000-000000000000"}`),
		"bad id":    enc(`{"at":"2026-10-05T12:00:00Z","id":"' or 1=1 --"}`),
		"braced id": enc(`{"at":"2026-10-05T12:00:00Z","id":"{6f1c2c1e-0000-4000-8000-000000000000}"}`),
		"too long":  strings.Repeat("A", 257),
	} {
		if got, ok := before(raw); ok || got != nil {
			t.Errorf("%s accepted: %+v", name, got)
		}
	}
}
