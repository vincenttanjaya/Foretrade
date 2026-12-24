package paper

import (
	"encoding/csv"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/vincenttanjaya/Foretrade/api/internal/httpx"
	"github.com/vincenttanjaya/Foretrade/api/internal/market/markettest"
	"github.com/vincenttanjaya/Foretrade/api/internal/store/storetest"
)

func TestTradesCSV(t *testing.T) {
	pool := storetest.Pool(t)
	user, other := storetest.User(t, pool), storetest.User(t, pool)
	do := serve(NewEngine(pool, testMarketClient(markettest.New(t).URL)))
	const header = "createdAt,symbol,side,qty,price,notional,fee,realizedPnl,source,note,refKind,refId,refLabel,id\r\n"
	if w := do("GET", "/api/portfolio/trades.csv", "", ""); w.Code != 401 || strings.Contains(w.Body.String(), "createdAt") {
		t.Fatalf("no session: %d %s", w.Code, w.Body)
	}
	if w := do("GET", "/api/portfolio/trades.csv", user, ""); w.Code != 200 || w.Body.String() != header {
		t.Fatalf("no trades: %d %q", w.Code, w.Body)
	}

	book(t, pool, other, "FOREIGN", 1, time.Now())
	var portfolio string
	if err := pool.QueryRow(t.Context(), `insert into ai_portfolios (user_id, name, thesis, prompt, holdings, backtest)
		values ($1, '@SUM(A1), "quoted"', '', '', '[]', '{}') returning id`, user).Scan(&portfolio); err != nil {
		t.Fatal(err)
	}
	// Free text a user or the AI wrote, oldest first → what the cell must read back as.
	cells := [][2]string{
		{`=HYPERLINK("http://x","y")`, `'=HYPERLINK("http://x","y")`}, {"+1", "'+1"}, {"-1+2", "'-1+2"}, {"@cmd", "'@cmd"},
		{"\tx", "'\tx"}, {"＝1", "'＝1"}, {"a = b, \"c\"\nd · é 日本", "a = b, \"c\"\nd · é 日本"}, {"", ""}, {"plain", "plain"},
	}
	at := time.Date(2026, 10, 5, 19, 0, 0, 120000000, time.FixedZone("+07", 7*3600))
	for i, c := range cells {
		if _, err := pool.Exec(t.Context(), `insert into trades (user_id, symbol, side, qty, price, notional, fee, realized_pnl, source, note, ref_id, created_at)
			values ($1, 'BTC', 'sell', 0.00000001234, 123456789.12345679, 1e21, 0.1, -0.30000000000000004, 'portfolio', $2, $3, $4)`,
			user, c[0], portfolio, at.Add(time.Duration(i)*time.Second)); err != nil {
			t.Fatal(err)
		}
	}
	w := do("GET", "/api/portfolio/trades.csv", user, "")
	h := w.Header()
	if w.Code != 200 || h.Get("Content-Type") != "text/csv; charset=utf-8" || h.Get("Cache-Control") != "no-store" ||
		h.Get("X-Content-Type-Options") != "nosniff" ||
		h.Get("Content-Disposition") != `attachment; filename="foretrade-trades-`+time.Now().UTC().Format(time.DateOnly)+`.csv"` {
		t.Fatalf("headers: %d %v", w.Code, h)
	}
	if body := w.Body.String(); !strings.HasPrefix(body, header) || strings.Contains(body, "FOREIGN") ||
		!strings.Contains(body, `,"'=HYPERLINK(""http://x"",""y"")",portfolio,`+portfolio+`,"'@SUM(A1), ""quoted""",`) {
		t.Fatalf("body: %s", body)
	}
	rows, err := csv.NewReader(w.Body).ReadAll()
	if err != nil || len(rows) != len(cells)+1 {
		t.Fatalf("%d rows, %v", len(rows), err)
	}
	for i, r := range rows[1:] {
		n := len(cells) - 1 - i // newest first
		if r[9] != cells[n][1] {
			t.Errorf("note %q exported as %q, want %q", cells[n][0], r[9], cells[n][1])
		}
		if want := fmt.Sprintf("2026-10-05T12:00:%02d.12Z", n); r[0] != want {
			t.Errorf("time %q, want %q", r[0], want)
		}
		// Numbers keep every digit and their sign, with no apostrophe and no exponent.
		if want := []string{"0.00000001234", "123456789.12345679", "1000000000000000000000", "0.1", "-0.30000000000000004"}; !slices.Equal(r[3:8], want) {
			t.Errorf("numbers %q, want %q", r[3:8], want)
		}
	}
}

// flushHook runs on once, at the export's first flush (after its first page).
type flushHook struct {
	*httptest.ResponseRecorder
	on func()
}

func (f *flushHook) Flush() {
	if f.on != nil {
		f.on()
		f.on = nil
	}
}

// The export walks every page, leaves out fills booked meanwhile, and drops
// the connection when a reset deletes the pages still to come.
func TestTradesCSVStreamsPages(t *testing.T) {
	pool := storetest.Pool(t)
	user := storetest.User(t, pool)
	e := NewEngine(pool, testMarketClient(markettest.New(t).URL))
	n := 2*exportPage + 1
	book(t, pool, user, "t", n, time.Now().Add(-time.Hour)) // one timestamp: the page edges fall inside a tie
	export := func(during func()) (rec *flushHook, aborted any) {
		rec = &flushHook{httptest.NewRecorder(), during}
		defer func() { aborted = recover() }()
		r := httptest.NewRequest("GET", "/api/portfolio/trades.csv", nil)
		e.handleTradesCSV(rec, r.WithContext(httpx.WithUser(r.Context(), user)))
		return
	}

	rec, aborted := export(func() { book(t, pool, user, "live", 1, time.Now()) })
	rows, err := csv.NewReader(rec.Body).ReadAll()
	if aborted != nil || err != nil || len(rows) != n+1 {
		t.Fatalf("%d rows, aborted %v, %v", len(rows), aborted, err)
	}
	for i, r := range rows[1:] {
		if want := "t " + strconv.Itoa(n-i); r[9] != want {
			t.Fatalf("row %d is %q, want %q", i, r[9], want)
		}
	}

	if _, aborted = export(func() {
		if _, err := e.Reset(t.Context(), user); err != nil {
			t.Error(err)
		}
	}); aborted != http.ErrAbortHandler {
		t.Fatalf("a reset during the export ended it as %v", aborted)
	}
}
