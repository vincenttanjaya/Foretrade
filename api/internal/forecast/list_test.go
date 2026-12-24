package forecast

import (
	"context"
	"net/url"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/vincenttanjaya/Foretrade/api/internal/app/apptest"
	"github.com/vincenttanjaya/Foretrade/api/internal/httpx"
	"github.com/vincenttanjaya/Foretrade/api/internal/store/storetest"
)

// GET /api/forecasts pages over what it lists: a lineage's newest run, own
// rows only, each once, ties included, while new runs arrive.
func TestListPages(t *testing.T) {
	e := apptest.New(t, Register, apptest.Options{})
	other := storetest.User(t, e.DB)
	ctx := context.Background()
	at := time.Date(2026, 10, 5, 12, 0, 0, 123456000, time.UTC)
	add := func(user, q, status string, parent *string, at time.Time) string {
		t.Helper()
		var id string
		if err := e.DB.QueryRow(ctx, `insert into forecasts (user_id, shape, question, outcomes, resolution_date, status, parent_id, created_at)
			values ($1, 'binary', $2, '["Yes","No"]', '2099-01-01', $3, $4, $5) returning id`, user, q, status, parent, at).Scan(&id); err != nil {
			t.Fatal(err)
		}
		return id
	}
	want := map[string]bool{}
	for i := range 6 { // six at one instant, only their id orders them
		want[add(e.User, "tie "+strconv.Itoa(i), "completed", nil, at)] = true
		add(other, "FOREIGN", "completed", nil, at)
	}
	parent := add(e.User, "superseded", "completed", nil, at.Add(-time.Minute))
	want[add(e.User, "update", "completed", &parent, at.Add(time.Minute))] = true
	add(e.User, "archived", "archived", nil, at)
	want[add(e.User, "oldest", "failed", nil, at.Add(-time.Hour))] = true

	type body struct {
		Forecasts  []Summary
		NextCursor *string
	}
	page := func(query string) body {
		t.Helper()
		w := e.Do("GET", "/api/forecasts"+query, nil)
		if w.Code != 200 {
			t.Fatalf("%s: %d %s", query, w.Code, w.Body)
		}
		return apptest.JSON[body](t, w)
	}
	ids := func(list []Summary) []string {
		out := []string{}
		for _, s := range list {
			out = append(out, s.ID)
		}
		return out
	}
	all := page("")
	if got := ids(all.Forecasts); len(got) != len(want) || slices.ContainsFunc(got, func(id string) bool { return !want[id] }) || all.NextCursor != nil {
		t.Fatalf("no cursor: %+v", all)
	}
	for _, limit := range []int{1, 3, 4, 8} { // 4 and 8 end exactly on the last row
		var got []string
		query := url.Values{"limit": {strconv.Itoa(limit)}}
		for {
			b := page("?" + query.Encode())
			got = append(got, ids(b.Forecasts)...)
			if b.NextCursor == nil {
				break
			}
			if len(b.Forecasts) != limit || len(got) > len(want) { // a hidden run never shortens a page
				t.Fatalf("limit %d: a page of %d", limit, len(b.Forecasts))
			}
			add(e.User, "live", "running", nil, time.Now()) // a run started between two pages
			query.Set("before", *b.NextCursor)
		}
		if !slices.Equal(got, ids(all.Forecasts)) {
			t.Fatalf("limit %d: %q, want %q", limit, got, ids(all.Forecasts))
		}
		if _, err := e.DB.Exec(ctx, "delete from forecasts where user_id = $1 and question = 'live'", e.User); err != nil {
			t.Fatal(err)
		}
	}
	// A filter holds across pages, and a cursor cut from another account's row is only a position.
	if b := page("?status=failed&before=" + *(&httpx.Cursor{At: at, ID: all.Forecasts[1].ID}).Encode()); len(b.Forecasts) != 1 || b.Forecasts[0].Question != "oldest" {
		t.Fatalf("filtered page: %+v", b)
	}
	w := e.DoAs(e.Session(other), "GET", "/api/forecasts?before="+*(&httpx.Cursor{At: at.Add(time.Second), ID: all.Forecasts[0].ID}).Encode(), nil)
	if b := apptest.JSON[body](t, w); len(b.Forecasts) != 6 || slices.ContainsFunc(b.Forecasts, func(s Summary) bool { return s.Question != "FOREIGN" }) {
		t.Fatalf("foreign cursor: %d %+v", w.Code, b)
	}
	for _, bad := range []string{"before=!!!", "before=e30", "limit=0", "limit=201", "limit=x"} {
		if w := e.Do("GET", "/api/forecasts?"+bad, nil); w.Code != 400 || apptest.ErrorCode(t, w) != "bad_request" {
			t.Errorf("%s: %d %s", bad, w.Code, w.Body)
		}
	}
}
