package journal

import (
	"context"
	"encoding/csv"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/vincenttanjaya/Foretrade/api/internal/app"
	"github.com/vincenttanjaya/Foretrade/api/internal/app/apptest"
	"github.com/vincenttanjaya/Foretrade/api/internal/market"
	"github.com/vincenttanjaya/Foretrade/api/internal/market/markettest"
	"github.com/vincenttanjaya/Foretrade/api/internal/paper"
	"github.com/vincenttanjaya/Foretrade/api/internal/store/storetest"
)

// venue is a real account read by another package.
type venue struct {
	fills map[string][]Fill
	err   error
}

func (v *venue) Fills(_ context.Context, userID string, _ time.Time) ([]Fill, error) {
	return slices.Clone(v.fills[userID]), v.err
}

func newEnv(t *testing.T, o apptest.Options, real ...Source) (*apptest.Env, *Service) {
	t.Helper()
	var s *Service
	e := apptest.New(t, func(mux *http.ServeMux, d *app.Deps) { s = New(d, real...); s.Register(mux) }, o)
	t.Cleanup(s.work.Wait)
	return e, s
}

// row is one paper trade as the engine books it.
type row struct {
	symbol, side string
	at           time.Time
	qty, price   float64
	stop         *float64
	source       string
}

func book(t *testing.T, e *apptest.Env, user string, rows ...row) (ids []string) {
	t.Helper()
	for _, r := range rows {
		if r.source == "" {
			r.source = "manual"
		}
		var id string
		if err := e.DB.QueryRow(t.Context(), `insert into trades (user_id, symbol, side, qty, price, notional, fee, source, created_at, stop_loss, levels_recorded)
			values ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, true) returning id::text`, user, r.symbol, r.side, r.qty, r.price, r.qty*r.price, 1, r.source, r.at, r.stop).Scan(&id); err != nil {
			t.Fatal(err)
		}
		ids = append(ids, "p_"+id)
	}
	return ids
}

// roundTrip books a long of ETH that made pnl before its $2 of fees, and returns the trade's id.
func roundTrip(t *testing.T, e *apptest.Env, user string, opened time.Time, held time.Duration, pnl float64) string {
	return book(t, e, user, row{symbol: "ETH", side: "buy", at: opened, qty: 1, price: 3000, stop: new(2900.0)}, row{symbol: "ETH", side: "sell", at: opened.Add(held), qty: 1, price: 3000 + pnl})[0]
}

type tradesReply struct {
	Trades     []Trade
	NextCursor *string
	Total      int
	Counts     map[string]*count
	Measuring  int
}

func get[T any](t *testing.T, e *apptest.Env, path string) T {
	t.Helper()
	w := e.Do("GET", path, nil)
	if w.Code != 200 {
		t.Fatalf("GET %s: %d %s", path, w.Code, w.Body)
	}
	return apptest.JSON[T](t, w)
}

func do(t *testing.T, e *apptest.Env, method, path string, body any, code int) string {
	t.Helper()
	w := e.Do(method, path, body)
	if w.Code != code {
		t.Fatalf("%s %s: %d, want %d: %s", method, path, w.Code, code, w.Body)
	}
	return w.Body.String()
}

func TestResetKeepsTheHistoryAndItsNotes(t *testing.T) {
	e, s := newEnv(t, apptest.Options{})
	ctx := t.Context()
	order := func(side string, qty float64, stop *float64) {
		t.Helper()
		if _, _, err := e.Paper.Order(ctx, e.User, paper.OrderRequest{Symbol: "ETH", Side: side, Qty: &qty, StopLoss: stop, Source: "manual"}); err != nil {
			t.Fatal(err)
		}
	}
	stop := markettest.Price("ETHUSDT") * .9
	order("buy", 2, &stop)
	if err := e.Paper.SetStop(ctx, e.User, "ETH", stop*1.02); err != nil {
		t.Fatal(err)
	}
	order("sell", 2, nil)
	order("buy", 1, nil) // still open at the reset
	before := get[tradesReply](t, e, "/api/journal/trades")
	if len(before.Trades) != 2 || before.Trades[0].Status != "open" || before.Trades[1].Status != "closed" || before.Trades[1].R == nil || before.Trades[1].StopMoves.Closer != 1 {
		t.Fatalf("before: %+v", before.Trades)
	}
	id := before.Trades[1].ID
	do(t, e, "PATCH", "/api/journal/trades/"+id+"/note", map[string]any{"setup": "Breakout", "text": "kept"}, 200)

	if _, err := e.Paper.Reset(ctx, e.User); err != nil {
		t.Fatal(err)
	}
	order("buy", 1, nil)
	after := get[tradesReply](t, e, "/api/journal/trades")
	if len(after.Trades) != 3 || after.Counts[Paper].Closed != 1 || after.Counts[Paper].Open != 1 {
		t.Fatalf("after: %+v", after)
	}
	i := slices.IndexFunc(after.Trades, func(x Trade) bool { return x.ID == id })
	if i < 0 {
		t.Fatal("the reset lost the trade")
	}
	x := after.Trades[i]
	if !x.BeforeReset || x.Status != "closed" || x.Pnl != before.Trades[1].Pnl || x.Note == nil || x.Note.Text != "kept" || x.StopMoves.Closer != 1 || *x.R != *before.Trades[1].R {
		t.Errorf("after the reset: %+v %+v", x, x.Note)
	}
	cut := after.Trades[slices.IndexFunc(after.Trades, func(x Trade) bool { return x.ID == before.Trades[0].ID })]
	if cut.Status != "reset" || cut.ClosedAt == nil || cut.R != nil {
		t.Errorf("open at the reset: %+v", cut)
	}
	if n := after.Trades[0]; n.Status != "open" || n.BeforeReset {
		t.Errorf("the new account's: %+v", n)
	}
	if st, err := s.Stats(ctx, e.User, Filter{}); err != nil || st.Trades != 1 || st.CutByReset != 1 || st.BeforeReset != 1 {
		t.Errorf("stats %+v, %v", st, err)
	}
	if only := get[tradesReply](t, e, "/api/journal/trades?since=reset"); only.Total != 1 {
		t.Errorf("since the reset: %d", only.Total)
	}
}

func TestPaperAndRealNeverMix(t *testing.T) {
	v := &venue{fills: map[string][]Fill{}}
	e, s := newEnv(t, apptest.Options{}, v)
	paperID := roundTrip(t, e, e.User, markettest.End.Add(-5*time.Hour), time.Hour, 50)
	mine := func(id, side string, h int, price float64) Fill {
		return Fill{ID: id, Account: Paper /* a source that says so is overruled */, Symbol: "ETH", Side: side, Qty: 1, Price: price, At: markettest.End.Add(time.Duration(h) * time.Hour), Book: "binance"}
	}
	v.fills[e.User] = []Fill{mine("binance:ETH:1", "buy", -9, 3000), mine("binance:ETH:2", "sell", -8, 2900)}
	other := storetest.User(t, e.DB)
	v.fills[other] = []Fill{mine("binance:ETH:7", "buy", -9, 1), mine("binance:ETH:8", "sell", -8, 2)}

	p, r := get[tradesReply](t, e, "/api/journal/trades"), get[tradesReply](t, e, "/api/journal/trades?account=real")
	if len(p.Trades) != 1 || p.Trades[0].ID != paperID || p.Trades[0].Account != Paper || p.Trades[0].Pnl != 48 {
		t.Errorf("paper: %+v", p.Trades)
	}
	if len(r.Trades) != 1 || r.Trades[0].ID != "r_binance:ETH:1" || r.Trades[0].Account != Real || r.Trades[0].Venue != "binance" || r.Trades[0].Pnl != -100 || r.Trades[0].StopsKnown || len(r.Trades[0].Flags) != 0 {
		t.Errorf("real: %+v", r.Trades)
	}
	if p.Counts[Real].Closed != 1 || r.Counts[Paper].Closed != 1 {
		t.Errorf("counts %+v %+v", p.Counts, r.Counts)
	}
	for account, want := range map[string]float64{"": 48, Paper: 48, Real: -100} {
		if st, err := s.Stats(t.Context(), e.User, Filter{Account: account}); err != nil || st.Trades != 1 || st.Pnl != want {
			t.Errorf("%s stats: %+v, %v", account, st.Summary, err)
		}
	}
	do(t, e, "PATCH", "/api/journal/trades/r_binance:ETH:1/note", map[string]any{"rating": "poor"}, 200)
	if got := get[struct{ Trade Trade }](t, e, "/api/journal/trades/r_binance:ETH:1"); got.Trade.Note == nil || got.Trade.Note.Rating != "poor" {
		t.Errorf("real note: %+v", got.Trade.Note)
	}

	// The venue is down: the paper journal still opens and says the other can't be counted.
	v.err = errors.New("venue down")
	if p := get[tradesReply](t, e, "/api/journal/trades"); len(p.Trades) != 1 || p.Counts[Real] != nil {
		t.Errorf("with the venue down: %+v", p.Counts)
	}
	do(t, e, "GET", "/api/journal/trades?account=real", nil, 500)
}

func TestNotesArePatchedFieldByField(t *testing.T) {
	e, _ := newEnv(t, apptest.Options{})
	start := time.Now().Add(-3 * time.Hour)
	id := book(t, e, e.User, row{symbol: "ETH", side: "buy", at: start, qty: 1, price: 3000}, row{symbol: "ETH", side: "sell", at: start.Add(time.Hour), qty: 1, price: 3100})[0]
	open := book(t, e, e.User, row{symbol: "BTC", side: "buy", at: start, qty: 1, price: 100})[0]
	path := "/api/journal/trades/" + id
	do(t, e, "PATCH", path+"/note", map[string]any{"setup": " Breakout ", "mistakes": []string{"too_big", "chased", "too_big"}, "planTarget": 3300}, 200)
	do(t, e, "PATCH", path+"/note", map[string]any{"feeling": "calm", "planStop": 2900}, 200)
	do(t, e, "PATCH", path+"/note", map[string]any{"planTarget": nil, "text": "= not a formula"}, 200)
	x := get[struct{ Trade Trade }](t, e, path).Trade
	n := x.Note
	if n.Setup != "Breakout" || n.Feeling != "calm" || !slices.Equal(n.Mistakes, []string{"chased", "too_big"}) || n.PlanTarget != nil || *n.PlanStop != 2900 || n.Text != "= not a formula" {
		t.Errorf("%+v", n)
	}
	if !n.PlanStopLate || x.R != nil { // written two hours after the close
		t.Errorf("a stop written with hindsight made an R: %+v %v", n, x.R)
	}
	do(t, e, "PATCH", "/api/journal/trades/"+open+"/note", map[string]any{"planStop": 90}, 200)
	if o := get[struct{ Trade Trade }](t, e, "/api/journal/trades/"+open).Trade; o.StopFrom != "plan" || o.RiskUsd == nil || *o.RiskUsd != 10 || o.Note.PlanStopLate {
		t.Errorf("a plan written while open: %+v", o)
	}
	for name, bad := range map[string]any{
		"not JSON": "{", "setup": map[string]any{"setup": strings.Repeat("a", 41)}, "none": map[string]any{"setup": "None"}, "stop": map[string]any{"planStop": -1},
		"feeling": map[string]any{"feeling": "angry"}, "rating": map[string]any{"rating": "great"}, "mistake": map[string]any{"mistakes": []string{"x"}},
		"text": map[string]any{"text": strings.Repeat("é", 4001)}, "type": map[string]any{"text": 4}, "nul": `{"text":"a\u0000b"}`,
	} {
		if w := e.Do("PATCH", path+"/note", bad); w.Code != 400 {
			t.Errorf("%s: %d %s", name, w.Code, w.Body)
		}
	}
	if x := get[struct{ Trade Trade }](t, e, path).Trade; x.Note.Text != "= not a formula" {
		t.Errorf("a refused patch changed the note: %+v", x.Note)
	}
}

func TestOneUserNeverReachesAnother(t *testing.T) {
	e, _ := newEnv(t, apptest.Options{})
	id := roundTrip(t, e, e.User, markettest.End.Add(-5*time.Hour), time.Hour, 50)
	do(t, e, "PATCH", "/api/journal/trades/"+id+"/note", map[string]any{"text": "private"}, 200)
	var review string
	if err := e.DB.QueryRow(t.Context(), `insert into journal_reviews (user_id, account, week_start, zone, status, charged_on, review)
		values ($1, 'paper', '2026-09-28', 'UTC', 'completed', '2026-10-01', '{"headline":"x"}') returning id::text`, e.User).Scan(&review); err != nil {
		t.Fatal(err)
	}
	thief := e.Session(storetest.User(t, e.DB))
	for _, r := range []struct {
		method, path string
		body         any
	}{{"GET", "/api/journal/trades/" + id, nil}, {"PATCH", "/api/journal/trades/" + id + "/note", map[string]any{"text": "mine"}},
		{"GET", "/api/journal/reviews/" + review, nil}, {"DELETE", "/api/journal/reviews/" + review, nil}} {
		if w := e.DoAs(thief, r.method, r.path, r.body); w.Code != 404 || strings.Contains(w.Body.String(), "private") {
			t.Errorf("%s %s as another user: %d %s", r.method, r.path, w.Code, w.Body)
		}
		if w := e.DoAs(nil, r.method, r.path, r.body); w.Code != 401 {
			t.Errorf("%s %s signed out: %d", r.method, r.path, w.Code)
		}
	}
	for _, path := range []string{"/api/journal/trades", "/api/journal/trades.csv", "/api/journal/stats", "/api/journal/week?start=2026-09-28", "/api/journal/reviews", "/api/journal/prompt"} {
		w := e.DoAs(thief, "GET", path, nil)
		if w.Code != 200 || strings.Contains(w.Body.String(), strings.TrimPrefix(id, "p_")) || strings.Contains(w.Body.String(), review) {
			t.Errorf("%s as another user: %d %s", path, w.Code, w.Body)
		}
	}
	if x := get[struct{ Trade Trade }](t, e, "/api/journal/trades/"+id).Trade; x.Note.Text != "private" {
		t.Errorf("note %+v", x.Note)
	}
	var notes int
	if e.DB.QueryRow(t.Context(), "select count(*) from journal_notes").Scan(&notes); notes != 1 {
		t.Errorf("%d notes", notes)
	}
}

func TestQueriesAreChecked(t *testing.T) {
	e, _ := newEnv(t, apptest.Options{})
	for _, q := range []string{"trades?account=demo", "trades?tz=Mars/Base", "trades?tz=Local", "trades?tz=../../etc/passwd", "trades?status=reset", "trades?side=buy", "trades?from=yesterday", "trades?to=2026-13-01",
		"trades?limit=0", "trades?limit=201", "trades?before=p_x", "stats?account=all", "trades.csv?tz=x", "week?start=2026-09-29", "week?start=2999-01-07", "week?start=x", "week?account=both", "reviews?before=zz", "reviews?account=x"} {
		do(t, e, "GET", "/api/journal/"+q, nil, 400)
	}
	do(t, e, "GET", "/api/journal/trades/p_nope", nil, 404)
	do(t, e, "GET", "/api/journal/reviews/nope", nil, 404)
}

func TestListPagesAndFilters(t *testing.T) {
	e, _ := newEnv(t, apptest.Options{})
	base := markettest.End.Add(-10 * 24 * time.Hour).Truncate(24 * time.Hour)
	var ids []string
	for i := range 5 {
		ids = append(ids, roundTrip(t, e, e.User, base.Add(time.Duration(i)*24*time.Hour+22*time.Hour), time.Hour, float64(i)))
	}
	do(t, e, "PATCH", "/api/journal/trades/"+ids[1]+"/note", map[string]any{"setup": "Breakout"}, 200)
	slices.Reverse(ids)
	var seen []string
	path := "/api/journal/trades?limit=2"
	for range 5 {
		p := get[tradesReply](t, e, path)
		for _, x := range p.Trades {
			seen = append(seen, x.ID)
		}
		if p.Total != 5 {
			t.Errorf("total %d", p.Total)
		}
		if p.NextCursor == nil {
			break
		}
		path = "/api/journal/trades?limit=2&before=" + *p.NextCursor
	}
	if !slices.Equal(seen, ids) {
		t.Errorf("pages gave %v, want %v", seen, ids)
	}
	day := base.AddDate(0, 0, 1).Format(time.DateOnly)
	for q, want := range map[string]int{
		"setup=Breakout": 1, "setup=none": 4, "symbol=eth": 5, "symbol=BTC": 0, "side=short": 0, "source=hand": 5, "source=ai": 0, "status=open": 0,
		"from=" + day + "&to=" + day:                    1,
		"from=" + day + "&to=" + day + "&tz=Asia/Tokyo": 1, // the 24th at 23:00 UTC is the next morning there
		"from=" + day: 4,
	} {
		if p := get[tradesReply](t, e, "/api/journal/trades?"+q); p.Total != want {
			t.Errorf("%s: %d trades, want %d", q, p.Total, want)
		}
	}
	tokyo := get[tradesReply](t, e, "/api/journal/trades?from="+day+"&to="+day+"&tz=Asia/Tokyo")
	if tokyo.Trades[0].ID != ids[4] {
		t.Error("the day was not the user's")
	}
}

func TestCSVCannotRunAFormula(t *testing.T) {
	e, _ := newEnv(t, apptest.Options{})
	id := roundTrip(t, e, e.User, markettest.End.Add(-5*time.Hour), time.Hour, -50)
	do(t, e, "PATCH", "/api/journal/trades/"+id+"/note", map[string]any{"setup": "+cmd", "text": "=HYPERLINK(\"http://x\")", "invalidation": "@SUM(1)"}, 200)
	w := e.Do("GET", "/api/journal/trades.csv", nil)
	rows, err := csv.NewReader(w.Body).ReadAll()
	if err != nil || len(rows) != 2 || w.Header().Get("Content-Type") != "text/csv; charset=utf-8" || !strings.Contains(w.Header().Get("Content-Disposition"), "foretrade-journal-paper-") {
		t.Fatalf("%v %v %v", err, rows, w.Header())
	}
	got := map[string]string{}
	for i, c := range rows[0] {
		got[c] = rows[1][i]
	}
	if got["setup"] != "'+cmd" || got["note"] != "'=HYPERLINK(\"http://x\")" || got["invalidation"] != "'@SUM(1)" || got["pnl"] != "-52" || got["id"] != id || got["r"] != "-0.52" || got["account"] != Paper {
		t.Errorf("%v", got)
	}
}

func TestSettings(t *testing.T) {
	e, _ := newEnv(t, apptest.Options{})
	type reply struct{ Settings Settings }
	if s := get[reply](t, e, "/api/journal/settings").Settings; !s.Prompt || !slices.Equal(s.Setups, defaultSetups) {
		t.Errorf("defaults %+v", s)
	}
	do(t, e, "PUT", "/api/journal/settings", map[string]any{"setups": []string{" My   setup ", "my setup", "", "Other"}, "prompt": false}, 200)
	if s := get[reply](t, e, "/api/journal/settings").Settings; s.Prompt || !slices.Equal(s.Setups, []string{"My setup", "Other"}) {
		t.Errorf("saved %+v", s)
	}
	many := make([]string, 21)
	for i := range many {
		many[i] = fmt.Sprint("s", i)
	}
	for _, bad := range []any{map[string]any{"setups": many}, map[string]any{"setups": []string{strings.Repeat("x", 41)}}, map[string]any{"setups": []string{"None"}}, "[]"} {
		do(t, e, "PUT", "/api/journal/settings", bad, 400)
	}
	do(t, e, "PUT", "/api/journal/settings", map[string]any{"setups": []string{}, "prompt": true}, 200)
	if s := get[reply](t, e, "/api/journal/settings").Settings; s.Setups == nil || len(s.Setups) != 0 {
		t.Errorf("an empty list came back as %+v", s)
	}
}

func TestPromptAsksOnceAboutTheLastClose(t *testing.T) {
	e, _ := newEnv(t, apptest.Options{})
	asked := func() string {
		t.Helper()
		p := get[struct {
			Trade  *Trade
			Setups []string
		}](t, e, "/api/journal/prompt")
		if len(p.Setups) == 0 {
			t.Error("no setups to offer")
		}
		if p.Trade == nil {
			return ""
		}
		return p.Trade.ID
	}
	now := time.Now()
	roundTrip(t, e, e.User, now.Add(-30*time.Hour), time.Hour, 1)
	if id := asked(); id != "" {
		t.Error("asked about yesterday's trade")
	}
	robot := row{symbol: "SOL", side: "buy", at: now.Add(-3 * time.Hour), qty: 1, price: 10, source: "autopilot"}
	book(t, e, e.User, robot, row{symbol: "SOL", side: "sell", at: now.Add(-time.Minute), qty: 1, price: 11, source: "autopilot"})
	first := roundTrip(t, e, e.User, now.Add(-3*time.Hour), time.Hour, 1)
	if id := asked(); id != first {
		t.Errorf("asked about %q, want %q", id, first)
	}
	do(t, e, "PATCH", "/api/journal/trades/"+first+"/note", map[string]any{"setup": "Breakout"}, 200)
	if asked() != first {
		t.Error("a tag alone ended the three questions")
	}
	second := roundTrip(t, e, e.User, now.Add(-2*time.Hour), time.Hour, 1)
	if asked() != second {
		t.Error("not asked about the newer close")
	}
	do(t, e, "PATCH", "/api/journal/trades/"+second+"/note", map[string]any{"skipped": true}, 200)
	if id := asked(); id != "" {
		t.Errorf("waved away, then asked about %q", id)
	}
	third := roundTrip(t, e, e.User, now.Add(-time.Hour), time.Minute, 1)
	do(t, e, "PUT", "/api/journal/settings", map[string]any{"setups": []string{"a"}, "prompt": false}, 200)
	if id := asked(); id != "" {
		t.Errorf("switched off, still asked about %q", id)
	}
	do(t, e, "PUT", "/api/journal/settings", map[string]any{"setups": []string{"a"}, "prompt": true}, 200)
	do(t, e, "PATCH", "/api/journal/trades/"+third+"/note", map[string]any{"rating": "good"}, 200)
	if id := asked(); id != "" {
		t.Errorf("answered, still asked about %q", id)
	}
}

func bars(from time.Time, bar string, ohlc ...[2]float64) []market.Candle {
	out := make([]market.Candle, len(ohlc))
	for i, hl := range ohlc {
		out[i] = market.Candle{T: from.Unix() + int64(i)*market.BarSeconds(bar), H: hl[0], L: hl[1]}
	}
	return out
}

func TestExtremes(t *testing.T) {
	trade := func(side string, openMin, closeMin, entry, exit float64) *Trade {
		x := closed("a", openMin, closeMin-openMin, 0)
		x.Side, x.Entry, x.Exit = side, entry, &exit
		x.fills = []Fill{{Price: entry}, {Price: exit}}
		return &x
	}
	bar := []([2]float64){{500, 1}, {110, 99}, {120, 95}, {112, 101}, {900, 2}} // the first and last reach outside the trade
	gap := 30 * time.Minute
	long := trade("long", 5, 65, 100, 111)
	if best, worst, reason := extremes(long, *long.ClosedAt, bars(t0, "15m", bar...), "15m", gap); best != 120 || worst != 95 || reason != "" {
		t.Errorf("long: %v %v %q", best, worst, reason)
	}
	short := trade("short", 5, 65, 100, 111)
	if best, worst, _ := extremes(short, *short.ClosedAt, bars(t0, "15m", bar...), "15m", gap); best != 95 || worst != 120 {
		t.Errorf("short: %v %v", best, worst)
	}
	x := long.excursion(120, 95, "15m")
	isPtr(t, "best", x.BestPct, 20)
	isPtr(t, "worst", x.WorstPct, -5)
	isPtr(t, "kept", x.KeptPct, 55)
	long.setRisk(new(90.0))
	x = long.excursion(120, 95, "15m")
	isPtr(t, "best R", x.BestR, 2)
	isPtr(t, "worst R", x.WorstR, -.5)
	for name, c := range map[string]struct {
		t      *Trade
		bars   []market.Candle
		reason string
	}{
		"held too short":         {trade("long", 5, 40, 100, 101), bars(t0, "15m", bar...), "short"},
		"no candles":             {trade("long", 5, 300, 100, 101), nil, "candles"},
		"candles start late":     {trade("long", 5, 300, 100, 101), bars(at(120), "15m", bar[1], bar[1], bar[1], bar[1], bar[1], bar[1], bar[1], bar[1], bar[1], bar[1], bar[1]), "candles"},
		"candles stop early":     {trade("long", 5, 300, 100, 101), bars(t0, "15m", bar[1], bar[1], bar[1], bar[1], bar[1]), "candles"},
		"another price entirely": {trade("long", 5, 65, 50, 51), bars(t0, "15m", bar...), "mismatch"},
	} {
		if _, _, reason := extremes(c.t, *c.t.ClosedAt, c.bars, "15m", gap); reason != c.reason {
			t.Errorf("%s: %q", name, reason)
		}
	}
	for held, want := range map[time.Duration]string{time.Hour: "15m", 7 * 24 * time.Hour: "15m", 8 * 24 * time.Hour: "1h", 60 * 24 * time.Hour: "4h", 365 * 24 * time.Hour: "1d"} {
		if got := barFor(held); got != want {
			t.Errorf("%v: %s", held, got)
		}
	}
}

func TestExcursionsAreReadOnceAndSurviveAnOutage(t *testing.T) {
	e, s := newEnv(t, apptest.Options{})
	price := func(back time.Duration) float64 { return markettest.Close("ETHUSDT", int(back/(15*time.Minute))) }
	open, end := markettest.End.Add(-48*time.Hour), markettest.End.Add(-40*time.Hour)
	id := book(t, e, e.User, row{symbol: "ETH", side: "buy", at: open, qty: 1, price: price(48 * time.Hour)}, row{symbol: "ETH", side: "sell", at: end, qty: 1, price: price(40 * time.Hour)})[0]
	gone := book(t, e, e.User, row{symbol: "NOSUCH", side: "buy", at: open, qty: 1, price: 5}, row{symbol: "NOSUCH", side: "sell", at: end, qty: 1, price: 6})[0]
	quick := book(t, e, e.User, row{symbol: "BTC", side: "buy", at: open, qty: 1, price: 5}, row{symbol: "BTC", side: "sell", at: open.Add(20 * time.Minute), qty: 1, price: 6})[0]

	e.Binance.Down("ETHUSDT", true)
	if p := get[tradesReply](t, e, "/api/journal/trades"); p.Measuring != 3 {
		t.Errorf("measuring %d", p.Measuring)
	}
	s.work.Wait()
	find := func(id string) Trade {
		t.Helper()
		p := get[tradesReply](t, e, "/api/journal/trades")
		s.work.Wait()
		return p.Trades[slices.IndexFunc(p.Trades, func(x Trade) bool { return x.ID == id })]
	}
	if x := find(id).Excursion; x.Status != "pending" || x.Best != nil {
		t.Errorf("with the venue down: %+v", x)
	}
	if q := find(quick).Excursion; q.Status != "unknown" || q.Reason != "short" { // ETH's failure held up nothing else
		t.Errorf("twenty minutes: %+v", q)
	}
	if p := get[tradesReply](t, e, "/api/journal/trades"); p.Measuring != 0 {
		t.Error("no rest after a failure")
	}
	e.Binance.Down("ETHUSDT", false)
	s.mu.Lock()
	clear(s.resting)
	s.mu.Unlock()
	find(id)
	x := find(id).Excursion
	if x.Status != "measured" || x.Bar != "15m" || *x.BestPct < 0 || *x.WorstPct > 0 || *x.Best < *x.Worst {
		t.Fatalf("%+v", x)
	}
	if g := find(gone).Excursion; g.Status != "unknown" || g.Reason != "symbol" {
		t.Errorf("unknown symbol: %+v", g)
	}
	e.Binance.Down("ETHUSDT", true) // read once: no venue is needed any more
	if again := find(id).Excursion; again.Status != "measured" || *again.Best != *x.Best {
		t.Errorf("read again: %+v", again)
	}
	if p := get[tradesReply](t, e, "/api/journal/trades"); p.Measuring != 0 {
		t.Errorf("still measuring %d", p.Measuring)
	}
}
