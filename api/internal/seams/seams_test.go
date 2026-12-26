// Package seams asks every part that tells of the same account the same
// questions: one position has one liquidation price, distance, margin and
// profit, wherever it is read. Tests only.
package seams

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/vincenttanjaya/Foretrade/api/internal/app"
	"github.com/vincenttanjaya/Foretrade/api/internal/app/apptest"
	"github.com/vincenttanjaya/Foretrade/api/internal/calendar"
	"github.com/vincenttanjaya/Foretrade/api/internal/chat"
	"github.com/vincenttanjaya/Foretrade/api/internal/guardian"
	"github.com/vincenttanjaya/Foretrade/api/internal/hold"
	"github.com/vincenttanjaya/Foretrade/api/internal/journal"
	"github.com/vincenttanjaya/Foretrade/api/internal/live"
	"github.com/vincenttanjaya/Foretrade/api/internal/llm/llmtest"
	"github.com/vincenttanjaya/Foretrade/api/internal/mcp"
	"github.com/vincenttanjaya/Foretrade/api/internal/paper"
	"github.com/vincenttanjaya/Foretrade/api/internal/plan"
	"github.com/vincenttanjaya/Foretrade/api/internal/realrules"
	"github.com/vincenttanjaya/Foretrade/api/internal/stress"
	"github.com/vincenttanjaya/Foretrade/api/internal/today"
	"github.com/vincenttanjaya/Foretrade/api/internal/yahoo/yahootest"
)

type env struct {
	*apptest.Env
	t     *testing.T
	token string
	live  *live.Service
	tools []llmtest.ToolUse // what the chat's model asks for next (ask, in chat_test.go)
	heard string            // and what it was told
	rooms int               // how often the room of several positions was worked out again
}

func setup(t *testing.T) *env {
	e := &env{t: t}
	e.Env = apptest.New(t, func(mux *http.ServeMux, d *app.Deps) {
		d.Plan = plan.New(d.DB, d.Market, d.Paper)
		e.live = live.New(d)
		e.live.Register(mux)
		d.Paper.Register(mux, d.Auth.Require)
		guardian.Register(mux, d)
		stress.Register(mux, d)
		calendar.New(d).Register(mux)
		today.Register(mux, d)
		h := hold.New(d)
		hold.Register(mux, d, h)
		real := journal.Live{Service: e.live}
		mcp.New(d, h, journal.New(d, real)).Register(mux)
		journal.Register(mux, d, real)
		chat.RegisterWith(mux, d, real)
		realrules.Register(mux, d)
		d.Plan.Register(mux, d.Auth.Require)
	}, apptest.Options{Reply: e.model, Credits: 100_000})
	closes := make([]float64, 600)
	for i := range closes {
		closes[i] = 100 + float64(i%2)
	}
	for _, s := range []string{"NVDA", "TSLA", "MU"} {
		e.Yahoo.Set(yahootest.Daily(s, "USD", closes...))
		e.Binance.SetPrice("xyz:"+s, 100)
	}
	e.token = read[struct{ Secret string }](e, "POST", "/api/me/tokens", map[string]any{"name": "Laptop", "scope": "read"}).Secret
	return e
}

func read[T any](e *env, method, path string, body any) T {
	e.t.Helper()
	w := e.Do(method, path, body)
	if w.Code >= 300 {
		e.t.Fatalf("%s %s: %d %s", method, path, w.Code, w.Body)
	}
	return apptest.JSON[T](e.t, w)
}

func (e *env) tool(name string, args map[string]any) (out map[string]any) {
	e.t.Helper()
	b, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/call", "params": map[string]any{"name": name, "arguments": args}})
	r, _ := http.NewRequest("POST", "/mcp", strings.NewReader(string(b)))
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("Authorization", "Bearer "+e.token)
	w := httptest.NewRecorder()
	e.Mux.ServeHTTP(w, r)
	var a struct {
		Result struct{ StructuredContent map[string]any }
	}
	if err := json.Unmarshal(w.Body.Bytes(), &a); err != nil || a.Result.StructuredContent == nil {
		e.t.Fatalf("%s: %v %s", name, err, w.Body)
	}
	return a.Result.StructuredContent
}

// follow stores what PopDEX answered for an account: positions in its own words, without a liquidation price.
func (e *env) follow(label string, equity float64, positions ...map[string]any) {
	e.t.Helper()
	raw, _ := json.Marshal(map[string]any{"at": time.Now(), "overview": map[string]any{"equity": equity}, "stops": []any{}, "positions": positions})
	if _, err := e.DB.Exec(e.t.Context(), `insert into live_accounts (user_id, venue, label, address, synced_at, state) values ($1, 'popdex', $2, $3, now(), $4)`,
		e.User, label, "0x"+label, raw); err != nil {
		e.t.Fatal(err)
	}
}

func position(symbol, side string, qty, entry, leverage float64) map[string]any {
	const mark = 100
	pnl := (mark - entry) * qty
	if side == "short" {
		pnl = -pnl
	}
	return map[string]any{"venueSymbol": symbol + "USDT", "symbol": symbol, "side": side, "qty": qty, "entry": entry, "mark": mark, "leverage": leverage,
		"marginMode": "cross", "margin": qty * entry / leverage, "unrealized": pnl}
}

// enter puts a position into an account kept by hand, the first with its balance (0: none stated).
func (e *env) enter(label string, balance float64, positions ...map[string]any) {
	e.t.Helper()
	body := map[string]any{"venue": "manual", "label": label}
	if balance > 0 {
		body["balance"] = balance
	}
	id := read[struct{ Account live.Account }](e, "POST", "/api/live/accounts", body).Account.ID
	for _, p := range positions {
		read[any](e, "POST", "/api/live/positions", map[string]any{"accountId": id, "symbol": p["venueSymbol"], "side": p["side"], "qty": p["qty"], "entry": p["entry"], "leverage": p["leverage"]})
	}
}

// watch lets the position watch look once.
func (e *env) watch() []guardian.Position {
	e.t.Helper()
	if _, err := e.DB.Exec(e.t.Context(), "delete from guardian_positions"); err != nil {
		e.t.Fatal(err)
	}
	s := guardian.New(e.Deps)
	ctx, stop := context.WithCancel(e.t.Context())
	done := make(chan struct{})
	go func() { s.Run(ctx); close(done) }()
	defer func() { stop(); <-done }()
	var out []guardian.Position
	for range 200 {
		out, _ = s.Watched(e.t.Context(), e.User)
		var seen int
		if err := e.DB.QueryRow(e.t.Context(), "select count(*) from guardian_positions where user_id = $1", e.User).Scan(&seen); err != nil {
			e.t.Fatal(err)
		}
		if seen > 0 {
			return out
		}
		time.Sleep(50 * time.Millisecond)
	}
	e.t.Fatal("the watch saw nothing")
	return nil
}

func (e *env) same(what string, got any, want *float64, by float64) {
	e.t.Helper()
	var x *float64
	switch v := got.(type) {
	case *float64:
		x = v
	case float64:
		x = &v
	}
	if (x == nil) != (want == nil) || x != nil && !(math.Abs(*x-*want) <= max(by, 1e-7*math.Abs(*want))) {
		e.t.Errorf("%s: %s, My trades or the paper account has %s", what, show(x), show(want))
	}
}

func show(x *float64) string {
	if x == nil {
		return "nothing"
	}
	return fmt.Sprint(*x)
}

// against is how far the price can go against a position before its liquidation, in percent.
func against(liquidation *float64, mark float64, side string) *float64 {
	if liquidation == nil {
		return nil
	}
	return live.Against((*liquidation/mark-1)*100, side)
}

// everywhere compares every reader of the user's accounts with My trades and the paper account's own answer.
func (e *env) everywhere() {
	t := e.t
	t.Helper()
	snap, err := e.live.Snapshot(t.Context(), e.User)
	if err != nil {
		t.Fatal(err)
	}
	folio, err := e.Paper.Portfolio(t.Context(), e.User)
	if err != nil {
		t.Fatal(err)
	}
	watched := e.watch()
	books := map[string]stress.Book{}
	for _, b := range read[struct{ Books []stress.Book }](e, "GET", "/api/risk", nil).Books {
		books[b.ID] = b
	}
	told := e.tool("positions", nil)
	now := read[struct{ Section today.Section }](e, "GET", "/api/today/now", nil).Section

	find := func(account, id, symbol, side string) *guardian.Position {
		for i, w := range watched {
			if w.Account == account && (w.AccountID == id || account == guardian.Paper) && w.Symbol == symbol && w.Side == side {
				return &watched[i]
			}
		}
		t.Errorf("the watch doesn't know %s %s %s", account, side, symbol)
		return &guardian.Position{}
	}
	close := map[string]bool{} // the sentences Today may say
	onToday := func(symbol, side string, leverage float64, away *float64) {
		if away == nil || *away >= 12 || *away <= 0 {
			return
		}
		word, article := "fall", "a"
		if side == "short" {
			word = "rise"
		}
		size := strings.TrimSuffix(fmt.Sprintf("%.1f", *away), ".0") + "%"
		if strings.HasPrefix(size, "8") || strings.HasPrefix(size, "11") {
			article = "an"
		}
		close[fmt.Sprintf("%s %s %v×: %s %s %s liquidates it.", symbol, side, leverage, article, size, word)] = true
	}

	closest := map[string]float64{} // over real and paper, for the calendar
	near := func(symbol string, away *float64) {
		if was, ok := closest[symbol]; away != nil && (!ok || *away < was) {
			closest[symbol] = *away
		}
	}

	for i, a := range snap.Accounts {
		b := books[a.ID]
		m := told["real"].(map[string]any)["accounts"].([]any)[i].(map[string]any)
		e.same(a.Label+": equity on /risk", b.Equity, a.Equity, 1e-6)
		e.same(a.Label+": equity over MCP", m["equity"].(map[string]any)["usd"], a.Equity, 1e-6)
		for k, p := range a.Positions {
			what := fmt.Sprintf("%s, %s %s", a.Label, p.Side, p.Symbol)
			mark := 0.0
			if p.Mark != nil {
				mark = *p.Mark
			}
			away := against(p.LiquidationPrice, mark, p.Side)
			w := find(guardian.Real, a.ID, p.Symbol, p.Side)
			e.same(what+": distance in the watch", w.AwayPct, away, 1e-6)
			if p.LiquidationUnknown != "" && w.Status == guardian.Watching && len(w.Notes) == 0 {
				t.Errorf("%s: unknown (%s), and the watch has no word on it", what, p.LiquidationUnknown)
			}
			x := m["positions"].([]any)[k].(map[string]any)
			liquidation := x["liquidation"].(map[string]any)
			e.same(what+": liquidation over MCP", liquidation["price"], p.LiquidationPrice, 1e-9)
			if p.LiquidationUnknown != "" && liquidation["basis"] != "unknown" {
				t.Errorf("%s: unknown, MCP says %v", what, liquidation)
			}
			e.same(what+": profit over MCP", x["pnl"], p.UnrealizedPnl, 1e-9)
			e.same(what+": leverage over MCP", x["leverage"], p.Leverage, 1e-9)
			e.same(what+": funding a day over MCP", x["funding_per_day"], p.FundingPerDay, 1e-9)
			for _, y := range b.Positions {
				if y.Symbol == p.Symbol && y.Side == p.Side && len(a.Positions) == len(b.Positions) {
					e.same(what+": size on /risk", y.Value, p.Notional, 1e-6)
				}
			}
			if p.Leverage != nil {
				onToday(p.Symbol, p.Side, *p.Leverage, away)
			}
			if len(a.Positions) == 1 && p.LiquidationUnknown == "" && (p.LiquidationEstimated || p.LiquidationPrice == nil) { // everything against it is this price against it
				e.same(what+": room on /risk", b.Summary.RoomPct, away, 0.011)
			}
			near(p.Symbol, away)
		}
	}

	for _, a := range snap.Accounts {
		var held []paper.PerpHolding
		shared, own := true, false
		for _, p := range a.Positions {
			if p.Mark == nil || p.MarginMode == "isolated" {
				shared = false
				continue
			}
			h := paper.PerpHolding{Symbol: p.VenueSymbol, Qty: p.Qty, Mark: *p.Mark}
			if p.Side == "short" {
				h.Qty = -p.Qty
			}
			if p.Leverage != nil {
				h.Leverage = *p.Leverage
			}
			held, own = append(held, h), own || p.LiquidationPrice != nil && !p.LiquidationEstimated
		}
		b := books[a.ID]
		if own { // the exchange has its own table: what is worked out on another says so
			if notes := strings.Join(b.Notes, " "); !strings.Contains(notes, "estimate") {
				t.Errorf("%s: /risk doesn't say that its room is an estimate: %q", a.Label, notes)
			}
		}
		if shared && a.Equity != nil {
			e.roomHolds(a.Label, *a.Equity, held, b, a.Venue == live.VenuePopdex)
		}
	}
	if folio.Mode == paper.ModePerp {
		var held []paper.PerpHolding
		for _, h := range folio.Positions {
			held = append(held, paper.PerpHolding{Symbol: h.Symbol, Qty: h.Qty, Mark: h.MarkPrice, Leverage: float64(h.Perp.Leverage)})
		}
		e.roomHolds("paper", folio.Equity, held, books["paper"], true)
	}

	p, _ := told["paper"].(map[string]any)
	e.same("paper: equity over MCP", p["equity"], &folio.Equity, 1e-6)
	e.same("paper: equity on /risk", books["paper"].Equity, &folio.Equity, 1e-6)
	for i, h := range folio.Positions {
		side := "long"
		if h.Qty < 0 {
			side = "short"
		}
		what := "paper, " + side + " " + h.Symbol
		away := against(h.Perp.LiquidationPrice, h.MarkPrice, side)
		e.same(what+": distance in the watch", find(guardian.Paper, "", h.Symbol, side).AwayPct, away, 1e-6)
		x := p["positions"].([]any)[i].(map[string]any)
		e.same(what+": liquidation over MCP", x["liquidation"].(map[string]any)["price"], h.Perp.LiquidationPrice, 1e-9)
		e.same(what+": profit over MCP", x["pnl"], &h.UnrealizedPnl, 1e-9)
		onToday(h.Symbol, side, float64(h.Perp.Leverage), away)
		if len(folio.Positions) == 1 {
			e.same(what+": room on /risk", books["paper"].Summary.RoomPct, away, 0.011)
		}
		near(h.Symbol, away)
	}

	e.chatAgrees(snap, folio)

	said := 0
	for _, x := range now.Items {
		if x.Kind != "liquidation" {
			continue
		}
		if said++; !close[x.Text] {
			t.Errorf("Today says %q, of the positions these are close: %v", x.Text, close)
		}
	}
	if said == 0 || now.More == 0 && said < len(close) {
		t.Errorf("Today tells of %d positions close to liquidation, there are %d", said, len(close))
	}

	for _, x := range read[calendar.Calendar](e, "GET", "/api/calendar?from="+day(0)+"&to="+day(20)+"&mine=1", nil).Events {
		if want, ok := closest[x.Symbol]; ok && x.Kind == calendar.Earnings {
			if x.Liquidation == nil || x.Liquidation.Held == "" {
				t.Errorf("%s: the calendar doesn't know the position: %+v", x.Symbol, x.Liquidation)
				continue
			}
			e.same(x.Symbol+": distance in the calendar", x.Liquidation.Pct, &want, 0.006)
		}
	}
}

// roomHolds works the room of /risk out again: with every price that far against the account, what is left is what its
// positions have to keep, on the table everything else is estimated with. Not for both sides of one market.
func (e *env) roomHolds(label string, equity float64, held []paper.PerpHolding, b stress.Book, there bool) {
	e.t.Helper()
	sides := map[string]float64{}
	left := func(pct float64) float64 {
		moved, x := slices.Clone(held), equity
		for i, h := range moved {
			by := pct / 100 * h.Mark
			if h.Qty > 0 {
				by = -by
			}
			moved[i].Mark += by
			x += h.Qty * by
		}
		keep, _ := paper.InForce().EstimateMargin(x, moved, there)
		return x - keep
	}
	for _, h := range held {
		if sides[h.Symbol]*h.Qty < 0 {
			return
		}
		sides[h.Symbol] = h.Qty
	}
	if len(held) < 2 || !b.RoomKnown {
		return
	}
	if b.RoomPct == nil {
		e.t.Errorf("%s: /risk has no room with %d positions", label, len(held))
		return
	}
	if before, after := left(*b.RoomPct-0.02), left(*b.RoomPct+0.02); before < 0 || after > 0 {
		e.t.Errorf("%s: /risk has room for %v%%; a little less leaves %.2f over what is kept, a little more %.2f", label, *b.RoomPct, before, after)
	}
	e.rooms++
}

// reports sets a date for each company, so that the calendar has something to say.
func (e *env) reports() {
	for _, s := range []string{"NVDA", "TSLA", "MU"} {
		read[any](e, "PUT", "/api/calendar/earnings/"+s, map[string]any{"day": day(10), "when": "after"})
	}
}

func day(n int) string { return time.Now().UTC().AddDate(0, 0, n).Format(time.DateOnly) }

func TestOneAccountOneAnswer(t *testing.T) {
	e := setup(t)
	t.Cleanup(func() { paper.SetTerms(nil) })
	paper.SetTerms(nil)
	e.reports()
	// At PopDEX, which gives no liquidation price: a long, a short, two that share, and both sides of one market.
	e.follow("long", 1000, position("NVDA", "long", 100, 100, 20))
	e.follow("short", 1000, position("TSLA", "short", 100, 96, 20))
	e.follow("shared", 2000, position("NVDA", "long", 100, 104, 20), position("TSLA", "short", 60, 100, 10))
	e.follow("hedged", 900, position("MU", "long", 120, 100, 20), position("MU", "short", 40, 100, 20))
	if _, err := e.Paper.ResetTo(t.Context(), e.User, paper.ModePerp); err != nil {
		t.Fatal(err)
	}
	// What the ticket shows before the order is what the account has after it: a long, then a short beside it.
	for _, o := range []paper.PreviewOrder{{Symbol: "NVDA", Side: "buy", Notional: 480_000, Price: 100, Leverage: new(10)}, {Symbol: "TSLA", Side: "sell", Notional: 400_000, Price: 100, Leverage: new(10)}} {
		before, err := e.Paper.Portfolio(t.Context(), e.User)
		if err != nil {
			t.Fatal(err)
		}
		shown, err := before.Preview(o)
		if err != nil {
			t.Fatal(err)
		}
		if _, _, err := e.Paper.Order(t.Context(), e.User, paper.OrderRequest{Symbol: o.Symbol, Side: o.Side, Notional: &o.Notional, Leverage: o.Leverage}); err != nil {
			t.Fatal(err)
		}
		after, err := e.Paper.Portfolio(t.Context(), e.User)
		if err != nil {
			t.Fatal(err)
		}
		for _, x := range after.Positions {
			if x.Symbol == o.Symbol {
				e.same(o.Symbol+": the liquidation on the ticket", shown.Position.Perp.LiquidationPrice, x.Perp.LiquidationPrice, 1e-6)
				e.same(o.Symbol+": the margin on the ticket", shown.Position.Perp.MarginUsed, &x.Perp.MarginUsed, 1e-6)
			}
		}
		e.everywhere()
	}
	if e.rooms < 3 { // the shared account twice, and paper's two positions
		t.Errorf("only %d rooms compared", e.rooms)
	}

	// The journal has the fees the account paid.
	trades, err := e.Paper.Trades(t.Context(), e.User, 100)
	if err != nil {
		t.Fatal(err)
	}
	fees := 0.0
	for _, x := range trades {
		fees += x.Fee
	}
	noted := 0.0
	for _, x := range e.tool("journal", map[string]any{"account": "paper"})["newest"].([]any) {
		noted += x.(map[string]any)["fees"].(float64)
	}
	e.same("fees in the journal", noted, &fees, 1e-6)

	// PopDEX lowers NVDA's cap: from then on everything has the new answer, and still one.
	was := liquidationOf(t, e, "long")
	seen := time.Now()
	paper.SetTerms(paper.InForce().With(map[string]*paper.Entry{"NVDAUSDT": {ContractTerms: paper.ContractTerms{Tiers: []paper.PerpTier{{UpTo: 2e6, MaxLeverage: 5, MaintenanceRate: 0.08}}, FundingCap: 0.01}, AsOf: seen, Since: seen}}, seen))
	if now := liquidationOf(t, e, "long"); !(now > was+4) {
		t.Fatalf("liquidated at %v, was at %v: the new terms have no effect", now, was)
	}
	e.everywhere()
}

func TestOneAnswerForWhatIsEntered(t *testing.T) {
	e := setup(t)
	t.Cleanup(func() { paper.SetTerms(nil) })
	paper.SetTerms(nil)
	e.reports()
	// More leverage than PopDEX has, a fraction of one, no stated balance, and a market nobody here lists.
	e.enter("high", 800, position("NVDA", "short", 100, 100, 50))
	e.enter("odd", 800, position("TSLA", "long", 100, 101, 12.5))
	e.enter("bare", 0, position("NVDA", "long", 100, 100, 20))
	e.enter("unlisted", 900, position("NOBODYHASIT", "long", 10, 100, 5), position("TSLA", "long", 50, 100, 5))

	e.everywhere()

	// The planner's liquidation of a long on its own margin is My trades' of the same one, but for the fee to open it.
	planned := read[hold.Plan](e, "GET", "/api/hold/plan?"+url.Values{"symbol": {"NVDA"}, "side": {"long"}, "days": {"30"}, "money": {"500"}, "exposure": {"10000"},
		"leverage": {"20"}, "mode": {"isolated"}}.Encode(), nil)
	snap, _ := e.live.Snapshot(t.Context(), e.User)
	compared := false
	for _, a := range snap.Accounts {
		for _, o := range planned.Options {
			if a.Label == "bare" && o.Notional == 10000 && o.Money == 500 {
				compared = true
				e.same("the planner's liquidation ("+o.Key+")", o.Liquidation, a.Positions[0].LiquidationPrice, 0.12)
			}
		}
	}
	if !compared {
		t.Errorf("the planner has no such position: %+v", planned.Options)
	}
}

func liquidationOf(t *testing.T, e *env, label string) float64 {
	t.Helper()
	snap, err := e.live.Snapshot(t.Context(), e.User)
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range snap.Accounts {
		if a.Label == label && a.Positions[0].LiquidationPrice != nil {
			return *a.Positions[0].LiquidationPrice
		}
	}
	t.Fatalf("%s has no liquidation price", label)
	return 0
}

// settle lets the paper account's watcher book the funding that is due.
func (e *env) settle() {
	e.t.Helper()
	ctx, stop := context.WithCancel(e.t.Context())
	done := make(chan struct{})
	go func() { e.Paper.RunWatcher(ctx); close(done) }()
	defer func() { stop(); <-done }()
	for range 200 {
		if x, err := e.Paper.Funding(e.t.Context(), e.User, 1); err == nil && len(x) > 0 {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	e.t.Fatal("no funding was booked")
}
