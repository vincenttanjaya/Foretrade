package today

import (
	"context"
	"errors"
	"fmt"
	"math"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/vincenttanjaya/Foretrade/api/internal/app/apptest"
	"github.com/vincenttanjaya/Foretrade/api/internal/market"
	"github.com/vincenttanjaya/Foretrade/api/internal/store/storetest"
	"github.com/vincenttanjaya/Foretrade/api/internal/yahoo/yahootest"
)

// do calls the API and returns its status and body.
func (e env) do(c *http.Cookie, method, path string, body any) (int, string) {
	w := e.DoAs(c, method, path, body)
	return w.Code, w.Body.String()
}

func (e env) lists(t *testing.T, c *http.Cookie) []Watchlist {
	t.Helper()
	w := e.DoAs(c, "GET", "/api/watchlists", nil)
	if w.Code != 200 {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	return apptest.JSON[struct{ Lists []Watchlist }](t, w).Lists
}

func symbols(l Watchlist) string {
	var out []string
	for _, i := range l.Items {
		out = append(out, i.Symbol)
	}
	return strings.Join(out, " ")
}

func TestWatchlists(t *testing.T) {
	e := setup(t)
	if code, body := e.do(e.Cookie, "GET", "/api/watchlists", nil); code != 200 || strings.TrimSpace(body) != `{"lists":[]}` {
		t.Fatalf("a new user: %d %s", code, body)
	}
	// The star needs no list. Names a user types are cleaned, and a stock keeps its own currency.
	for _, sym := range []string{"nvda", "6501.t", "BTC"} {
		if code, body := e.do(e.Cookie, "PUT", "/api/watchlists/default/items/"+sym, "{}"); code != 200 {
			t.Fatalf("%s: %d %s", sym, code, body)
		}
	}
	lists := e.lists(t, e.Cookie)
	if len(lists) != 1 || lists[0].Name != "Watchlist" || symbols(lists[0]) != "NVDA 6501.T BTC" || lists[0].Items[1].Currency != "JPY" || lists[0].Items[0].Currency != "USD" {
		t.Fatalf("%+v", lists)
	}
	id := lists[0].ID
	item := "/api/watchlists/" + id + "/items/NVDA"

	// A field left out stays, null clears.
	for _, step := range []struct {
		body, note string
		target     float64
	}{{`{"note":" wait for earnings ","target":150}`, "wait for earnings", 150}, {`{}`, "wait for earnings", 150}, {`{"target":null}`, "wait for earnings", 0},
		{`{"target":140.5}`, "wait for earnings", 140.5}, {`{"note":""}`, "", 140.5}} {
		if code, body := e.do(e.Cookie, "PUT", item, step.body); code != 200 {
			t.Fatalf("%s: %d %s", step.body, code, body)
		}
		got := e.lists(t, e.Cookie)[0].Items[0]
		target := 0.0
		if got.Target != nil {
			target = *got.Target
		}
		if got.Symbol != "NVDA" || got.Note != step.note || target != step.target {
			t.Errorf("after %s: %+v (target %v)", step.body, got, target)
		}
	}

	if code, body := e.do(e.Cookie, "PATCH", "/api/watchlists/"+id, `{"name":"  Asia   chips ","order":["BTC","NVDA","6501.T"]}`); code != 200 || !strings.Contains(body, `"Asia chips"`) {
		t.Fatalf("%d %s", code, body)
	}
	if code, _ := e.do(e.Cookie, "DELETE", "/api/watchlists/"+id+"/items/6501.t", nil); code != 200 {
		t.Fatal(code)
	}
	if got := e.lists(t, e.Cookie)[0]; got.Name != "Asia chips" || symbols(got) != "BTC NVDA" {
		t.Errorf("%+v", got)
	}
	// An order made from an old look at the list is refused, and nothing is lost.
	for _, order := range []string{`["BTC","NVDA","6501.T"]`, `["BTC"]`, `["BTC","BTC"]`, `[]`} {
		if code, body := e.do(e.Cookie, "PATCH", "/api/watchlists/"+id, `{"order":`+order+`}`); code != 409 {
			t.Errorf("%s: %d %s", order, code, body)
		}
	}

	if code, _ := e.do(e.Cookie, "POST", "/api/watchlists", `{"name":"Ideas"}`); code != 201 {
		t.Error(code)
	}
	for _, bad := range []struct {
		method, path, body string
		code               int
	}{
		{"POST", "/api/watchlists", `{"name":"ideas"}`, 409},
		{"POST", "/api/watchlists", `{"name":"  "}`, 400},
		{"POST", "/api/watchlists", `{"name":"` + strings.Repeat("x", 41) + `"}`, 400},
		{"PATCH", "/api/watchlists/" + id, `{"name":"Ideas"}`, 409},
		{"PATCH", "/api/watchlists/" + id, `{"name":""}`, 400},
		{"PUT", "/api/watchlists/default/items/NOSUCH", `{}`, 400},
		{"PUT", item, `{"target":0}`, 400},
		{"PUT", item, `{"target":-5}`, 400},
		{"PUT", item, `{"target":1e13}`, 400},
		{"PUT", item, `{"target":"150"}`, 400},
		{"PUT", item, `{"note":"` + strings.Repeat("é", 201) + `"}`, 400},
		{"PUT", "/api/watchlists/nonsense/items/NVDA", `{}`, 404},
		{"GET", "/api/watchlists/nonsense/rows", ``, 404},
		{"DELETE", "/api/watchlists/default", ``, 404}, // only a list that is named is deleted
	} {
		if code, body := e.do(e.Cookie, bad.method, bad.path, bad.body); code != bad.code {
			t.Errorf("%s %s %s: %d %s, want %d", bad.method, bad.path, bad.body, code, body, bad.code)
		}
	}
	if code, _ := e.do(e.Cookie, "DELETE", "/api/watchlists/"+id, nil); code != 204 {
		t.Error(code)
	}
	if got := e.lists(t, e.Cookie); len(got) != 1 || got[0].Name != "Ideas" {
		t.Errorf("%+v", got)
	}
}

// Another user's list is not there, whatever is tried on it.
func TestWatchlistOwnership(t *testing.T) {
	e := setup(t)
	if code, _ := e.do(e.Cookie, "PUT", "/api/watchlists/default/items/NVDA", `{"note":"mine"}`); code != 200 {
		t.Fatal(code)
	}
	mine := e.lists(t, e.Cookie)[0]
	theirs := e.Session(storetest.User(t, e.DB))
	for _, call := range []struct{ method, path, body string }{
		{"GET", "/rows", ""}, {"PATCH", "", `{"name":"taken"}`}, {"PATCH", "", `{"order":["NVDA"]}`}, {"DELETE", "", ""},
		{"PUT", "/items/NVDA", `{"note":"x"}`}, {"PUT", "/items/BTC", `{}`}, {"DELETE", "/items/NVDA", ""},
	} {
		if code, body := e.do(theirs, call.method, "/api/watchlists/"+mine.ID+call.path, call.body); code != 404 {
			t.Errorf("%s %s: %d %s", call.method, call.path, code, body)
		}
		if code, _ := e.do(nil, call.method, "/api/watchlists/"+mine.ID+call.path, call.body); code != 401 {
			t.Errorf("%s %s signed out: %d", call.method, call.path, code)
		}
	}
	if got := e.lists(t, theirs); len(got) != 0 {
		t.Errorf("%+v", got)
	}
	if got := e.lists(t, e.Cookie); len(got) != 1 || got[0].Name != mine.Name || symbols(got[0]) != "NVDA" || got[0].Items[0].Note != "mine" {
		t.Errorf("%+v", got)
	}
}

// Taps that arrive together make one first list, and never pass a cap.
func TestWatchlistRaces(t *testing.T) {
	e := setup(t)
	together := func(n int, call func(i int) int) (codes map[int]int) {
		var wg sync.WaitGroup
		var mu sync.Mutex
		codes = map[int]int{}
		for i := range n {
			wg.Go(func() {
				code := call(i)
				mu.Lock()
				defer mu.Unlock()
				codes[code]++
			})
		}
		wg.Wait()
		return codes
	}
	var names []string
	for _, x := range market.InstrumentRows() {
		if len(names) < maxItems+5 {
			names = append(names, x.Symbol)
		}
	}
	put := func(i int) int {
		code, _ := e.do(e.Cookie, "PUT", "/api/watchlists/default/items/"+names[i], "{}")
		return code
	}
	if got := together(len(names), put); got[200] != maxItems || got[409] != 5 {
		t.Errorf("adding %d: %v", len(names), got)
	}
	lists := e.lists(t, e.Cookie)
	if len(lists) != 1 || len(lists[0].Items) != maxItems {
		t.Fatalf("%d lists, %d items", len(lists), len(lists[0].Items))
	}
	if code, _ := e.do(e.Cookie, "PUT", "/api/watchlists/default/items/"+lists[0].Items[0].Symbol, `{"note":"still editable"}`); code != 200 {
		t.Errorf("a full list's own item: %d", code)
	}
	if got := together(maxLists+3, func(i int) int {
		code, _ := e.do(e.Cookie, "POST", "/api/watchlists", fmt.Sprintf(`{"name":"L%d"}`, i))
		return code
	}); got[201] != maxLists-1 || got[409] != 4 {
		t.Errorf("new lists: %v", got)
	}
}

func days(closes ...float64) []market.DayClose {
	first := at.Truncate(day).AddDate(0, 0, 1-len(closes))
	out := make([]market.DayClose, len(closes))
	for i, c := range closes {
		out[i] = market.DayClose{T: first.AddDate(0, 0, i), C: c}
	}
	return out
}

func TestSummary(t *testing.T) {
	flat := slices.Repeat([]float64{100}, 500)
	flat[10] = 900                                                           // more than a year ago
	flat[499-300], flat[499-7], flat[499-6], flat[499-8] = 180, 110, 120, 90 // 300, 7, 6 and 8 days ago
	h := summary(days(flat...), "USD", at)
	if h.high != 180 || h.week != 110 || h.since != "" || len(h.closes) != sparkDays {
		t.Errorf("%+v", h)
	}
	young := summary(days(50, 40, 45), "USD", at)
	if young.high != 50 || young.week != 0 || young.since != "2026-12-21" || len(young.closes) != 3 {
		t.Errorf("a young market: %+v", young)
	}
	// Closed for the last week and more: the newest close before that week stands for it.
	holiday := summary([]market.DayClose{{T: at.Truncate(day).AddDate(0, 0, -12), C: 70}, {T: at.Truncate(day), C: 77}}, "KRW", at)
	if holiday.week != 70 {
		t.Errorf("after a long holiday: %+v", holiday)
	}
	if none := summary(nil, "USD", at); none.high != 0 || none.since != "" {
		t.Errorf("%+v", none)
	}
}

func TestWatchRow(t *testing.T) {
	near := func(p *float64, want float64) bool { return p != nil && math.Abs(*p-want) < 1e-9 }
	h := history{currency: "USD", week: 80, high: 200, closes: []float64{90, 95}}
	r := watchRow(WatchItem{Symbol: "NVDA", Currency: "USD", Target: new(75.0)}, market.Asset{Price: 100, Change24hPct: 1.5}, h)
	if !near(r.Price, 100) || !near(r.Change24hPct, 1.5) || !near(r.Change7dPct, 25) || !near(r.FromHighPct, -50) || !near(r.TargetPct, -25) || r.HighSince != nil ||
		!slices.Equal(r.Spark, []float64{90, 95, 100}) || r.Freshness != "" {
		t.Errorf("%+v", r)
	}
	if r := watchRow(WatchItem{Currency: "USD"}, market.Asset{Price: 210}, h); !near(r.FromHighPct, 0) {
		t.Errorf("a new high is 0 away from it: %v", *r.FromHighPct)
	}

	feed := market.Asset{Price: 6.6, Change24hPct: 2, QuoteFeed: &market.QuoteFeedInfo{Currency: "JPY", LocalPrice: 1000, Class: "delayed"}}
	yen := history{currency: "JPY", week: 1250, high: 2000, since: "2026-06-01", closes: []float64{900}}
	r = watchRow(WatchItem{Currency: "JPY", Target: new(1100.0)}, feed, yen)
	if !near(r.Price, 1000) || !near(r.Change7dPct, -20) || !near(r.FromHighPct, -50) || !near(r.TargetPct, 10) || r.Freshness != "delayed" || r.HighSince == nil {
		t.Errorf("a stock in its own currency: %+v", r)
	}
	// Prices in different currencies are never compared.
	if r := watchRow(WatchItem{Currency: "JPY"}, feed, h); r.Price == nil || r.FromHighPct != nil || r.Change7dPct != nil || len(r.Spark) != 0 {
		t.Errorf("dollar closes under a yen price: %+v", r)
	}
	if r := watchRow(WatchItem{Currency: "USD", Target: new(7.0)}, feed, yen); r.Currency != "JPY" || r.Target != nil || r.TargetPct != nil {
		t.Errorf("a dollar target under a yen price: %+v", r)
	}
	if r := watchRow(WatchItem{Currency: "USD", Target: new(7.0)}, market.Asset{}, h); r.Price != nil || r.FromHighPct != nil || r.TargetPct != nil || r.Spark == nil {
		t.Errorf("without a price nothing is measured: %+v", r)
	}
	if r := watchRow(WatchItem{Currency: "USD"}, market.Asset{Price: 100, Change24hPct: 3, Halted: true}, h); r.Freshness != "old" || r.Change24hPct != nil {
		t.Errorf("a halted market has no change today: %+v", r)
	}
}

func TestWatchRows(t *testing.T) {
	e := setup(t)
	now := time.Now()
	e.s.clock = func() time.Time { return now }
	closes := slices.Repeat([]float64{4000}, 400)
	closes[200], closes[399] = 8000, 5000
	e.Yahoo.SetFX("JPY", 0.0066)
	e.Yahoo.Set(yahootest.Daily("6501.T", "JPY", closes...))
	rows := func() ([]WatchRow, bool) {
		t.Helper()
		w := e.Do("GET", "/api/watchlists/"+e.lists(t, e.Cookie)[0].ID+"/rows", nil)
		if w.Code != 200 {
			t.Fatalf("%d %s", w.Code, w.Body)
		}
		out := apptest.JSON[struct {
			Rows []WatchRow
			More bool
		}](t, w)
		return out.Rows, out.More
	}
	for _, sym := range []string{"6501.T", "BTC", "NVDA"} {
		if code, body := e.do(e.Cookie, "PUT", "/api/watchlists/default/items/"+sym, `{}`); code != 200 {
			t.Fatal(code, body)
		}
	}
	got, more := rows()
	if len(got) != 3 || more || got[0].Symbol != "6501.T" || got[2].Symbol != "NVDA" {
		t.Fatalf("%+v", got)
	}
	if h := got[0]; h.Price == nil || *h.Price != 5000 || h.Currency != "JPY" || h.FromHighPct == nil || math.Abs(*h.FromHighPct+37.5) > 1e-9 || !h.Known {
		t.Errorf("6501.T: %+v", h)
	}
	if b := got[1]; b.Price == nil || b.FromHighPct == nil || *b.FromHighPct > 0 || len(b.Spark) != sparkDays+1 {
		t.Errorf("BTC: %+v", b)
	}

	// The daily closes are read again only after a while, and a failed read keeps what was known.
	calls := e.Yahoo.Calls("6501.T")
	e.Yahoo.SetErr("6501.T", errors.New("down"))
	now = now.Add(historyTTL + time.Minute)
	if got, _ = rows(); got[0].FromHighPct == nil || e.Yahoo.Calls("6501.T") == calls {
		t.Errorf("after a failed read: %+v (%d calls, then %d)", got[0], calls, e.Yahoo.Calls("6501.T"))
	}

	// A user who leaves while it is read says nothing about the market: it is read again at once.
	gone, leave := context.WithCancel(t.Context())
	leave()
	known := e.s.past
	e.s.past = nil
	e.s.histories(gone, []string{"6501.T"})
	if h, ok := e.s.past["6501.T"]; ok {
		t.Errorf("kept from a read that was given up: %+v", h)
	}
	e.s.past = known

	// A long list is read in parts.
	n := 0
	for _, x := range market.InstrumentRows() {
		if x.Class == market.Crypto && n < historyReads+2 {
			n++
			e.do(e.Cookie, "PUT", "/api/watchlists/default/items/"+x.Symbol, `{}`)
		}
	}
	if _, more = rows(); !more {
		t.Error("the first read of a long list claims to be all of it")
	}
	if got, more = rows(); more || slices.ContainsFunc(got, func(r WatchRow) bool { return r.Symbol != "NVDA" && r.FromHighPct == nil }) {
		t.Errorf("the second read: more %v, %+v", more, got)
	}
}

// A change drafted earlier applies only while the entry is as it was then.
func TestWatchExpect(t *testing.T) {
	e := setup(t)
	put := func(body string, want int) {
		t.Helper()
		if code, got := e.do(e.Cookie, "PUT", "/api/watchlists/default/items/NVDA", body); code != want {
			t.Fatalf("%s: %d %s, want %d", body, code, got, want)
		}
	}
	reads := func(note string, target float64) {
		t.Helper()
		if i := e.lists(t, e.Cookie)[0].Items[0]; i.Note != note || (i.Target == nil) != (target == 0) || i.Target != nil && *i.Target != target {
			t.Fatalf("%+v", i)
		}
	}
	const add = `{"note":"dip","target":150,"expect":{"listed":false,"note":"","target":null}}`
	put(add, 200)
	put(add, 200) // the same card again changes nothing
	put(`{"note":"mine"}`, 200)
	put(add, 409)
	reads("mine", 150)
	const change = `{"target":140,"expect":{"listed":true,"note":"mine","target":150}}`
	put(`{"note":"newer"}`, 200)
	put(change, 409)
	reads("newer", 150)
	put(`{"note":"mine"}`, 200)
	put(change, 200)
	reads("mine", 140)
	put(`{"target":null}`, 200)
	put(change, 409)
	put(`{"target":null,"expect":{"listed":false,"note":"","target":null}}`, 200) // it has none already
	reads("mine", 0)
	if code, _ := e.do(e.Cookie, "DELETE", "/api/watchlists/default/items/NVDA", nil); code != 200 {
		t.Fatal(code)
	}
	put(`{"note":"back","expect":{"listed":true,"note":"mine","target":null}}`, 409) // taken off since: not put back
}
