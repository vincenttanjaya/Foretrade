package main

import (
	"encoding/csv"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"
)

// The whole history is reachable over HTTP: trades and forecasts page past
// their newest rows, and the CSV export downloads every fill, for the caller
// only and from the web app's own origin.
func TestIntegrationHistory(t *testing.T) {
	s := boot(t, options{})
	c, other := s.signIn(t), s.signIn(t)
	for _, u := range []*client{c, other} {
		u.call("POST", "/api/orders", map[string]any{"symbol": "BTC", "side": "buy", "notional": 100, "note": "=1+1 by " + u.id}, 200)
		// 250 older fills at one instant, as a long-used account holds.
		if _, err := s.db.Exec(t.Context(), `insert into trades (user_id, symbol, side, qty, price, notional, fee, source, note, created_at)
			select $1::uuid, 'ETH', 'buy', 1, 1, 1, 0, 'manual', 'old ' || g || ' ' || $1::uuid, now() - interval '1 day' from generate_series(1, 250) g order by g`, u.id); err != nil {
			t.Fatal(err)
		}
		if _, err := s.db.Exec(t.Context(), `insert into forecasts (user_id, shape, question, outcomes, resolution_date, status, created_at)
			select $1::uuid, 'binary', 'q ' || $1::uuid, '["Yes","No"]', '2099-01-01', 'failed', now() - g * interval '1 hour' from generate_series(1, 201) g`, u.id); err != nil {
			t.Fatal(err)
		}
	}
	walk := func(path, key string, pages ...int) (rows []any) {
		t.Helper()
		query := ""
		for i, want := range pages {
			b := c.call("GET", path+query, nil, 200)
			shape(t, b, "", key+" nextCursor")
			page := list(t, b, key)
			if last := i == len(pages)-1; len(page) != want || isNull(t, b, "nextCursor") != last {
				t.Fatalf("%s page %d: %d rows, want %d", path, i, len(page), want)
			} else if !last {
				query = "?before=" + str(t, b, "nextCursor")
				if strings.HasSuffix(path, "trades") {
					query += "&limit=200"
				}
			}
			rows = append(rows, page...)
		}
		return rows
	}
	trades := walk("/api/portfolio/trades", "trades", 50, 200, 1)
	forecasts := walk("/api/forecasts", "forecasts", 200, 1)
	for _, f := range forecasts {
		if str(t, f, "question") != "q "+c.id {
			t.Fatalf("another account's forecast: %v", f)
		}
	}
	for _, path := range []string{"/api/portfolio/trades", "/api/forecasts"} {
		c.fail("GET", path+"?before=nope", nil, 400, "bad_request")
	}

	resp, body := c.send(c.request("GET", "/api/portfolio/trades.csv", nil))
	if resp.StatusCode != 200 || !strings.HasPrefix(resp.Header.Get("Content-Type"), "text/csv") || resp.Header.Get("Cache-Control") != "no-store" ||
		!strings.HasPrefix(resp.Header.Get("Content-Disposition"), `attachment; filename="foretrade-trades-20`) ||
		resp.Header.Get("Access-Control-Allow-Origin") != origin || resp.Header.Get("Access-Control-Allow-Credentials") != "true" {
		t.Fatalf("export: %d %v", resp.StatusCode, resp.Header)
	}
	rows, err := csv.NewReader(strings.NewReader(string(body))).ReadAll()
	if err != nil || len(rows) != len(trades)+1 || rows[1][9] != "'=1+1 by "+c.id {
		t.Fatalf("export: %d rows, %v, first %q", len(rows), err, rows[min(1, len(rows)-1)])
	}
	id := slices.Index(rows[0], "id")
	for i, tr := range trades { // the same trades in the same order as the pages
		if rows[i+1][id] != str(t, tr, "id") || strings.Contains(rows[i+1][9], other.id) {
			t.Fatalf("export row %d: %q, want %v", i, rows[i+1], tr)
		}
	}

	// A reset empties both; the file still has its header.
	c.call("POST", "/api/portfolio/reset", "{}", 200)
	resp, body = c.send(c.request(http.MethodGet, "/api/portfolio/trades.csv", nil))
	if rows, err := csv.NewReader(strings.NewReader(string(body))).ReadAll(); err != nil && err != io.EOF || resp.StatusCode != 200 || len(rows) != 1 {
		t.Fatalf("export after a reset: %d %q", resp.StatusCode, body)
	}
}
