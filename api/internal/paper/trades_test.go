package paper

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/vincenttanjaya/Foretrade/api/internal/httpx"
	"github.com/vincenttanjaya/Foretrade/api/internal/market/markettest"
	"github.com/vincenttanjaya/Foretrade/api/internal/store/storetest"
)

// book inserts n trades of user at one timestamp, noted "<label> 1" to
// "<label> n" in booking order.
func book(t *testing.T, pool *pgxpool.Pool, user, label string, n int, at time.Time) {
	t.Helper()
	if _, err := pool.Exec(context.Background(), `
		insert into trades (user_id, symbol, side, qty, price, notional, fee, realized_pnl, source, note, created_at)
		select $1, 'BTC', 'buy', 1, 1, 1, 0.1, -0.1, 'manual', $2 || ' ' || g, $4 from generate_series(1, $3::int) g order by g`,
		user, label, n, at); err != nil {
		t.Fatal(err)
	}
}

type tradesBody struct {
	Trades     []Trade
	NextCursor *string
}

func notes(trades []Trade) []string {
	out := []string{}
	for _, t := range trades {
		out = append(out, t.Note)
	}
	return out
}

// Pages walk the documented order exactly: newest first, a basket's legs that
// share one timestamp in reverse booking order, each row once, while new fills
// keep arriving.
func TestTradesPagesFollowBookingOrder(t *testing.T) {
	pool := storetest.Pool(t)
	user, other := storetest.User(t, pool), storetest.User(t, pool)
	do := serve(NewEngine(pool, testMarketClient(markettest.New(t).URL)))
	at := time.Date(2026, 10, 5, 12, 0, 0, 123456000, time.UTC)
	book(t, pool, user, "old", 2, at.Add(-time.Microsecond))
	book(t, pool, user, "basket", 5, at)
	book(t, pool, other, "FOREIGN", 5, at) // same instant, other account
	book(t, pool, user, "new", 2, at.Add(time.Microsecond))
	want := []string{"new 2", "new 1", "basket 5", "basket 4", "basket 3", "basket 2", "basket 1", "old 2", "old 1"}

	page := func(user, query string) tradesBody {
		t.Helper()
		w := do("GET", "/api/portfolio/trades"+query, user, "")
		if w.Code != 200 || !strings.Contains(w.Body.String(), `"nextCursor":`) {
			t.Fatalf("%s: %d %s", query, w.Code, w.Body)
		}
		var b tradesBody
		if err := json.Unmarshal(w.Body.Bytes(), &b); err != nil {
			t.Fatal(err)
		}
		return b
	}
	// Without a cursor: today's answer, plus nextCursor (null: nothing older).
	if b := page(user, ""); !slices.Equal(notes(b.Trades), want) || b.NextCursor != nil {
		t.Fatalf("no cursor: %q %v", notes(b.Trades), b.NextCursor)
	}
	for _, limit := range []int{1, 2, 3, 4, 9} { // 3 and 9 end exactly on the last row: no empty page after it
		var got []string
		var cursors []string
		query := fmt.Sprintf("?limit=%d", limit)
		for i := 0; ; i++ {
			b := page(user, query)
			got = append(got, notes(b.Trades)...)
			if b.NextCursor == nil {
				break
			}
			if len(b.Trades) != limit || i > len(want) {
				t.Fatalf("limit %d page %d: %d rows", limit, i, len(b.Trades))
			}
			cursors = append(cursors, *b.NextCursor)
			book(t, pool, user, "live", 1, time.Now()) // a fill between two pages
			query = fmt.Sprintf("?limit=%d&before=%s", limit, *b.NextCursor)
		}
		if !slices.Equal(got, want) || len(cursors) != (len(want)-1)/limit {
			t.Fatalf("limit %d: %q in %d pages", limit, got, len(cursors)+1)
		}
		if limit < len(want) { // another account's cursor is only a position in one's own history
			if b := page(other, "?before="+cursors[0]); slices.ContainsFunc(b.Trades, func(t Trade) bool { return !strings.HasPrefix(t.Note, "FOREIGN") }) {
				t.Fatalf("foreign cursor leaked %q", notes(b.Trades))
			}
		}
		if _, err := pool.Exec(t.Context(), "delete from trades where user_id = $1 and note like 'live%'", user); err != nil {
			t.Fatal(err)
		}
	}

	// A crafted cursor that names the other account's trade at the shared
	// instant finds no booking order to resume from: only older rows, all own.
	var foreign string
	if err := pool.QueryRow(t.Context(), "select id from trades where user_id = $1 limit 1", other).Scan(&foreign); err != nil {
		t.Fatal(err)
	}
	if b := page(user, "?before="+*(&httpx.Cursor{At: at, ID: foreign}).Encode()); !slices.Equal(notes(b.Trades), []string{"old 2", "old 1"}) {
		t.Fatalf("crafted cursor: %q", notes(b.Trades))
	}
	for _, bad := range []string{"!!!", "e30", strings.Repeat("A", 300)} {
		if w := do("GET", "/api/portfolio/trades?before="+bad, user, ""); w.Code != 400 || code(t, w) != "bad_request" {
			t.Errorf("cursor %.10q: %d %s", bad, w.Code, w.Body)
		}
	}
	// A reset empties the history a cursor points into.
	cursor := *page(user, "?limit=1").NextCursor
	if w := do("POST", "/api/portfolio/reset", user, "{}"); w.Code != 200 {
		t.Fatalf("reset: %d", w.Code)
	}
	book(t, pool, user, "fresh", 1, time.Now())
	if b := page(user, "?before="+cursor); len(b.Trades) != 0 || b.NextCursor != nil {
		t.Fatalf("after a reset: %+v", b)
	}
}
