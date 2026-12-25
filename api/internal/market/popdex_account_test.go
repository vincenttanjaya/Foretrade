package market

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestPopdexAccount(t *testing.T) {
	const wallet = "0x1234567890abcdef1234567890abcdef12345678" // the example of PopDEX's documentation
	status, body, asked := 200, "", 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked++
		if r.URL.Path != "/api/v1/account/"+wallet+"/trade/fills" || r.URL.Query().Get("limit") != "7" {
			t.Errorf("asked for %s", r.URL)
		}
		w.WriteHeader(status)
		fmt.Fprint(w, body)
	}))
	defer srv.Close()
	read := func(c *Client) (string, time.Time, []int, error) {
		var out []int
		cursor, at, err := c.PopdexAccount(t.Context(), wallet, "trade/fills", map[string][]string{"limit": {"7"}}, 20, &out)
		if err != nil && strings.Contains(err.Error(), wallet[:8]) {
			t.Errorf("the error names the wallet: %v", err)
		}
		return cursor, at, out, err
	}
	fresh := func() *Client { c := NewClient(srv.URL); c.PopdexBase = srv.URL; return c }

	body = `{"code":"200","data":[1,2],"cursor":"abc","blockTime":"1766640000000"}`
	if cursor, at, out, err := read(fresh()); err != nil || cursor != "abc" || len(out) != 2 || !at.Equal(time.UnixMilli(1766640000000)) {
		t.Errorf("answer %q %v %v %v", cursor, at, out, err)
	}
	for _, code := range []string{"11100", "60003"} {
		body = `{"code":"` + code + `","msg":"Account does not exist"}`
		if _, _, _, err := read(fresh()); !errors.Is(err, ErrPopdexNoAccount) || errors.Is(err, ErrUpstream) {
			t.Errorf("code %s: %v", code, err)
		}
	}
	for _, b := range []string{`{"code":"50000","msg":"bad account ` + wallet + `"}`, `<html>`, `{"code":"200","data":{"a":1}}`} {
		body = b
		if _, _, _, err := read(fresh()); !errors.Is(err, ErrUpstream) || errors.Is(err, ErrPopdexBusy) {
			t.Errorf("%s: %v", b, err)
		}
	}
	gone := NewClient(srv.URL)
	gone.PopdexBase = "http://127.0.0.1:1"
	if _, _, _, err := read(gone); !errors.Is(err, ErrUpstream) {
		t.Errorf("no connection: %v", err)
	}
	// Told to stop, by status or by code, nothing is asked for a while.
	for _, busy := range []struct {
		status int
		body   string
	}{{429, ""}, {200, `{"code":"50009","msg":"Too many requests"}`}} {
		status, body = busy.status, busy.body
		c := fresh()
		if _, _, _, err := read(c); !errors.Is(err, ErrUpstream) || errors.Is(err, ErrPopdexBusy) {
			t.Errorf("limited: %v", err)
		}
		before := asked
		if _, _, _, err := read(c); !errors.Is(err, ErrPopdexBusy) || asked != before {
			t.Errorf("asked again after %d: %v", busy.status, err)
		}
	}
}

func TestPopdexBudget(t *testing.T) {
	now := time.Date(2026, 12, 1, 10, 0, 5, 0, time.UTC)
	var b popdexBudget
	pages := 0
	for b.take(20, now) {
		pages++
	}
	if pages*20 != popdexHistoryWeight {
		t.Errorf("%d history pages in a minute", pages)
	}
	states := 0
	for b.take(5, now) {
		states++
	}
	if pages*20+states*5 != popdexAccountWeight {
		t.Errorf("%d states beside %d pages", states, pages)
	}
	if !b.take(20, now.Add(time.Minute)) {
		t.Error("the next minute is new")
	}
	b.pause(now.Add(3 * time.Minute))
	b.pause(now.Add(2 * time.Minute)) // never shortens it
	if b.take(5, now.Add(150*time.Second)) || !b.take(5, now.Add(3*time.Minute)) {
		t.Error("pause")
	}
}

func TestPopdexSymbol(t *testing.T) {
	for contract, want := range map[string]string{"SAMSUNGUSDT": "SMSN", "NVDAUSDT": "NVDA", "NVDAUSDC": "NVDA", "NOSUCHUSDT": "", "NVDA": "", "": ""} {
		if got := PopdexSymbol(contract); got != want {
			t.Errorf("%q is %q, want %q", contract, got, want)
		}
	}
	for _, a := range Universe { // every contract finds its way back
		if a.Venue == PopdexVenue && PopdexSymbol(PopdexName(a.Symbol)+"USDT") != a.Symbol {
			t.Errorf("%s is %s", a.Symbol, PopdexSymbol(PopdexName(a.Symbol)+"USDT"))
		}
	}
}
