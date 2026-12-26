package seams

import (
	"encoding/json"
	"fmt"
	"html"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/vincenttanjaya/Foretrade/api/internal/journal"
	"github.com/vincenttanjaya/Foretrade/api/internal/live"
	"github.com/vincenttanjaya/Foretrade/api/internal/llm/llmtest"
	"github.com/vincenttanjaya/Foretrade/api/internal/paper"
	"github.com/vincenttanjaya/Foretrade/api/internal/plan"
	"github.com/vincenttanjaya/Foretrade/api/internal/realrules"
)

// model is the chat's: it asks for e.tools once, notes what it is told and says goodbye.
func (e *env) model(r llmtest.Request) llmtest.Reply {
	if tools := e.tools; len(tools) > 0 {
		e.tools = nil
		return llmtest.Reply{Tools: tools}
	}
	if _, after, ok := strings.Cut(r.Prompt, "<tool_result "); ok {
		_, after, _ = strings.Cut(after, ">")
		text, _, _ := strings.Cut(after, "</tool_result>")
		e.heard = strings.TrimSpace(html.UnescapeString(text))
	}
	return llmtest.Reply{Text: "Here it is. **View:** neutral."}
}

// ask is what the chat's model is told by one of its tools.
func (e *env) ask(tool string, args map[string]any) (out map[string]any) {
	e.t.Helper()
	if args == nil {
		args = map[string]any{}
	}
	b, _ := json.Marshal(args)
	e.tools, e.heard = []llmtest.ToolUse{{ID: "t", Name: tool, Input: string(b)}}, ""
	last := e.Do("POST", "/api/chat/stream", map[string]any{"message": "Look at my account and tell me what you see"})
	if last.Code != 200 {
		e.t.Fatalf("%s: %d %s", tool, last.Code, last.Body)
	}
	i := strings.Index(e.heard, "{")
	if i < 0 {
		e.t.Fatalf("%s says %q: %s", tool, e.heard, last.Body)
	}
	if err := json.NewDecoder(strings.NewReader(e.heard[i:])).Decode(&out); err != nil {
		e.t.Fatalf("%s: %v in %s", tool, err, e.heard)
	}
	return out
}

// chatAgrees holds what the chat says of every account against My trades and the paper account. It rounds to cents
// and to six digits.
func (e *env) chatAgrees(snap live.Snapshot, folio paper.Portfolio) {
	e.t.Helper()
	near := func(want *float64) float64 {
		if want == nil {
			return 0
		}
		return max(0.0051, 1e-5*math.Abs(*want))
	}
	told, _ := e.ask("get_my_desk", map[string]any{"view": "real_positions"})["accounts"].([]any)
	if len(told) != len(snap.Accounts) {
		e.t.Fatalf("the chat knows %d real accounts of %d", len(told), len(snap.Accounts))
	}
	for i, a := range snap.Accounts {
		m := told[i].(map[string]any)
		e.same(a.Label+": equity in the chat", m["equity"], a.Equity, near(a.Equity))
		e.same(a.Label+": margin ratio in the chat", m["marginRatioPct"], a.MarginRatioPct, near(a.MarginRatioPct))
		for k, p := range a.Positions {
			what, x := fmt.Sprintf("%s, %s %s", a.Label, p.Side, p.Symbol), m["positions"].([]any)[k].(map[string]any)
			e.same(what+": liquidation in the chat", x["liquidationPrice"], p.LiquidationPrice, near(p.LiquidationPrice))
			e.same(what+": distance in the chat", x["liquidationMovePct"], p.LiquidationMovePct, near(p.LiquidationMovePct))
			e.same(what+": profit in the chat", x["unrealizedPnl"], p.UnrealizedPnl, near(p.UnrealizedPnl))
			e.same(what+": size in the chat", x["positionUsd"], p.Notional, near(p.Notional))
			e.same(what+": funding a day in the chat", x["fundingPerDay"], p.FundingPerDay, near(p.FundingPerDay))
			if note, _ := x["liquidationNote"].(string); (p.LiquidationPrice == nil) != (note != "") {
				e.t.Errorf("%s: the chat's note on its liquidation is %q", what, note)
			}
		}
	}
	mine := e.ask("get_portfolio", nil)
	e.same("paper: equity in the chat", mine["equity"], &folio.Equity, near(&folio.Equity))
	for i, h := range folio.Positions {
		x := mine["positions"].([]any)[i].(map[string]any)
		e.same("paper, "+h.Symbol+": liquidation in the chat", x["perp"].(map[string]any)["liquidationPrice"], h.Perp.LiquidationPrice, 1e-6)
	}
}

// The size a trade may have, what it then risks and what the rules say of it are one number for the ticket, the chat, a
// connected program, the rules and the journal.
func TestOneRiskPerTrade(t *testing.T) {
	e := setup(t)
	if _, err := e.Paper.ResetTo(t.Context(), e.User, paper.ModePerp); err != nil {
		t.Fatal(err)
	}
	if _, err := e.Plan.Save(t.Context(), e.User, "UTC", []plan.Rule{{Key: plan.RiskPerTrade, Mode: plan.Remind, Value: 2}, {Key: plan.OpenRisk, Mode: plan.Remind, Value: 5}}); err != nil {
		t.Fatal(err)
	}
	ticket := read[plan.SizeAnswer](e, "POST", "/api/plan/size", map[string]any{"symbol": "NVDA", "side": "buy", "riskPct": 2, "stopLoss": 95, "leverage": 10})
	said := e.ask("size_position", map[string]any{"symbol": "NVDA", "side": "long", "stop_loss": 95, "leverage": 10})
	told := e.tool("position_size", map[string]any{"symbol": "NVDA", "side": "long", "stop_loss": 95, "leverage": 10})
	if ticket.Size == nil {
		t.Fatal("no size")
	}
	z := ticket.Size
	x, y := said["size"].(map[string]any), told["size"].(map[string]any)
	e.same("risk in the chat", said["riskPct"], new(2.0), 0)
	e.same("risk over MCP", told["risk_pct"], new(2.0), 0)
	e.same("size in the chat", x["qty"], &z.Qty, 1e-4*z.Qty)
	e.same("size over MCP", y["qty"], &z.Qty, 0)
	e.same("loss at the stop in the chat", x["lossAtStopUsd"], &z.RiskUsd, 0.0051)
	e.same("liquidation in the chat", x["liquidationEstimate"], z.Liquidation, 0.001)

	// The same trade with money Foretrade doesn't see: both say on what margin, and so where it is liquidated.
	far := map[string]any{"symbol": "NVDA", "side": "long", "stop_loss": 95, "leverage": 10, "equity": 50_000}
	x, y = e.ask("size_position", far)["size"].(map[string]any), e.tool("position_size", far)["size"].(map[string]any)
	liquidation, _ := y["liquidation"].(float64)
	e.same("another account's liquidation in the chat", x["liquidationEstimate"], &liquidation, 0.001)

	if _, _, err := e.Paper.Order(t.Context(), e.User, paper.OrderRequest{Symbol: "NVDA", Side: "buy", Qty: &z.Qty, StopLoss: new(95.0), Leverage: new(10)}); err != nil {
		t.Fatal(err)
	}
	now := read[plan.Today](e, "GET", "/api/plan/today", nil)
	if now.OpenRiskPct == nil || math.Abs(*now.OpenRiskPct-2) > 0.05 {
		t.Errorf("sized to risk 2%%, the rules see %v", show(now.OpenRiskPct))
	}
	e.same("open risk in the chat", e.ask("get_my_desk", map[string]any{"view": "rules"})["now"].(map[string]any)["openRiskPct"], now.OpenRiskPct, 0.0051)
	trade := read[struct{ Trades []journal.Trade }](e, "GET", "/api/journal/trades", nil).Trades[0]
	if trade.RiskUsd == nil || math.Abs(*trade.RiskUsd/z.RiskUsd-1) > 0.03 { // the journal's has no way out's costs
		t.Errorf("the journal has %v at risk, the ticket %v", show(trade.RiskUsd), z.RiskUsd)
	}
}

// booked stores a real fill or funding payment as a read of the account would.
func (e *env) booked(label, kind, id, symbol, side string, qty, price, fee float64, realized *float64, at time.Time) {
	e.t.Helper()
	sql := `insert into live_fills (account_id, user_id, ext_id, symbol, venue_symbol, side, position_side, qty, price, fee, fee_asset, realized_pnl, at)
		select id, user_id, $2, $3, $3 || 'USDT', $4, '', $5, $6, $7, 'USDT', $8, $9 from live_accounts where user_id = $1 and label = $10`
	args := []any{e.User, id, symbol, side, qty, price, fee, realized, at, label}
	if kind == "funding" {
		sql = `insert into live_funding (account_id, user_id, ext_id, symbol, venue_symbol, position_side, qty, rate, amount, at)
			select id, user_id, $2, $3, $3 || 'USDT', '', $4, 0, $5, $6 from live_accounts where user_id = $1 and label = $7`
		args = []any{e.User, id, symbol, qty, fee, at, label}
	}
	if tag, err := e.DB.Exec(e.t.Context(), sql, args...); err != nil || tag.RowsAffected() != 1 {
		e.t.Fatal(tag, err)
	}
}

// What a real account's trades came to, funding and fees in it, is one number in the journal, the chat, a connected
// program and the week of the rules, and paper's is another one everywhere.
func TestOneResultForRealTrades(t *testing.T) {
	e := setup(t)
	e.follow("main", 5000, position("NVDA", "long", 10, 98, 10))
	now := time.Now().UTC()
	read := func(ago time.Duration) string {
		b, _ := json.Marshal(map[string]any{"fills": map[string]any{"to": now.Add(-ago)}, "funding": map[string]any{"to": now.Add(-ago)}})
		return string(b)
	}
	set := func(history string) {
		if _, err := e.DB.Exec(t.Context(), "update live_accounts set history = $2 where user_id = $1", e.User, history); err != nil {
			t.Fatal(err)
		}
	}
	set(read(0))
	// All since the week began, or since a moment ago on a Monday's first minutes.
	at := func(n int) time.Time { return now.Add(time.Duration(n-20) * time.Second) }
	e.booked("main", "fill", "1", "TSLA", "sell", 20, 100, 1, nil, at(0))
	e.booked("main", "funding", "f1", "TSLA", "", 20, 0, 0.75, nil, at(1))
	e.booked("main", "fill", "2", "TSLA", "buy", 20, 104, 1.04, new(-80.0), at(2))
	e.booked("main", "fill", "3", "MU", "buy", 5, 100, 0.25, nil, at(3))
	e.booked("main", "fill", "4", "MU", "sell", 5, 110, 0.275, new(50.0), at(4))
	e.booked("main", "fill", "5", "NVDA", "buy", 10, 98, 0.49, nil, at(5))
	e.booked("main", "funding", "f2", "NVDA", "", 10, 0, -0.3, nil, at(6))
	closed := -80 + 50 - 1 - 1.04 - 0.25 - 0.275 + 0.75

	page := func(account string) journal.Stats {
		return apptestRead[journal.Stats](e, "/api/journal/stats?account="+account)
	}
	st := page("real")
	e.same("the journal's page", st.Pnl, &closed, 1e-9)
	e.same("its funding", st.Funding, new(0.75), 1e-9)
	e.same("the journal in the chat", e.ask("get_journal", map[string]any{"view": "stats", "account": "real"})["summary"].(map[string]any)["pnl"], &closed, 0.0051)
	record := e.tool("journal", map[string]any{"account": "real"})
	e.same("the journal over MCP", record["record"].(map[string]any)["pnl"], &closed, 1e-6)
	e.same("and its funding", record["record"].(map[string]any)["funding"], new(0.75), 1e-9)
	week := e.ask("get_journal", map[string]any{"view": "week", "account": "real"})
	if monday := now.AddDate(0, 0, -(int(now.Weekday())+6)%7).Truncate(24 * time.Hour); !at(0).Before(monday) {
		e.same("the week in the chat", week["week"].(map[string]any)["pnl"], &closed, 0.0051)
		// The rules count what is open too: ten NVDA bought at 98, worth 100, with its fee and funding.
		all := closed + 20 - 0.49 - 0.3
		rules := apptestRead[realrules.Report](e, "/api/plan/real").Accounts[0]
		e.same("the week in the rules", rules.Week.Pnl, &all, 1e-6)
		if at(0).Truncate(24*time.Hour) == now.Truncate(24*time.Hour) {
			e.same("the day in the rules", rules.Day.Pnl, &all, 1e-6)
		}
	}
	for _, x := range []any{page("paper").Trades, e.tool("journal", nil)["record"].(map[string]any)["trades"], e.ask("get_journal", map[string]any{"view": "stats"})["summary"].(map[string]any)["trades"]} {
		if fmt.Sprint(x) != "0" {
			t.Errorf("a real trade counts on paper: %v", x)
		}
	}

	// While its past is still being read, everyone who gives the result says that some of it can be missing.
	set(read(48 * time.Hour))
	if !page("real").Accounts[0].Reading {
		t.Error("the journal's page takes a history that is two days behind as whole")
	}
	for who, out := range map[string]map[string]any{"the chat": e.ask("get_journal", map[string]any{"view": "stats", "account": "real"}),
		"the chat's week": e.ask("get_journal", map[string]any{"view": "week", "account": "real"}), "MCP": e.tool("journal", map[string]any{"account": "real"})} {
		if said := fmt.Sprint(out["missing"]); !strings.Contains(said, "still being read") {
			t.Errorf("%s doesn't say that the past is still being read: %v", who, said)
		}
	}
	if note := apptestRead[realrules.Report](e, "/api/plan/real").Accounts[0].Week.Note; !strings.Contains(note, "still being read") {
		t.Errorf("the rules: %q", note)
	}
}

func apptestRead[T any](e *env, path string) T { return read[T](e, "GET", path, nil) }

// Funding of the paper account is one sum for the account, its cash, the journal, the chat and a connected program.
func TestOneFunding(t *testing.T) {
	e := setup(t)
	if _, err := e.Paper.ResetTo(t.Context(), e.User, paper.ModePerp); err != nil {
		t.Fatal(err)
	}
	usd := 50_000.0
	if _, _, err := e.Paper.Order(t.Context(), e.User, paper.OrderRequest{Symbol: "NVDA", Side: "buy", Notional: &usd, Leverage: new(5)}); err != nil {
		t.Fatal(err)
	}
	// It has been open for three hours, each of which cost a hundredth of a percent.
	e.Binance.SetFunding("popdex:NVDAUSDT", func(time.Time) (float64, bool) { return 0.0001, true })
	for _, sql := range []string{"update trades set created_at = created_at - interval '3 hours' where user_id = $1", "update accounts set funded_to = funded_to - interval '3 hours' where user_id = $1"} {
		if _, err := e.DB.Exec(t.Context(), sql, e.User); err != nil {
			t.Fatal(err)
		}
	}
	e.settle()
	folio, err := e.Paper.Portfolio(t.Context(), e.User)
	if err != nil {
		t.Fatal(err)
	}
	paid := folio.Perp.Funding
	if paid > -10 || paid < -60 {
		t.Fatalf("paid %v for three hours of $50,000", paid)
	}
	entries, err := e.Paper.Funding(t.Context(), e.User, 100)
	if err != nil {
		t.Fatal(err)
	}
	sum := 0.0
	for _, x := range entries {
		sum += x.Amount
	}
	e.same("the entries", sum, &paid, 1e-6)
	e.same("the position's", folio.Positions[0].Perp.Funding, &paid, 1e-6)
	e.same("over MCP", e.tool("positions", nil)["paper"].(map[string]any)["funding"], &paid, 1e-6)
	e.same("in the chat", e.ask("get_portfolio", nil)["perp"].(map[string]any)["funding"], &paid, 1e-6)
	trade := read[struct{ Trades []journal.Trade }](e, "GET", "/api/journal/trades", nil).Trades[0]
	e.same("in the journal", trade.Funding, &paid, 1e-6)
	if _, _, err := e.Paper.ClosePart(t.Context(), e.User, paper.CloseRequest{Symbol: "NVDA"}); err != nil {
		t.Fatal(err)
	}
	// Closed, everything it cost is in what the account and the journal say it made.
	if folio, err = e.Paper.Portfolio(t.Context(), e.User); err != nil {
		t.Fatal(err)
	}
	st := apptestRead[journal.Stats](e, "/api/journal/stats?account=paper")
	e.same("the journal's result", st.Pnl, &folio.TotalPnl, 1e-6)
	e.same("the journal's funding", st.Funding, &paid, 1e-6)
	e.same("the journal's result in the chat", e.ask("get_journal", map[string]any{"view": "stats"})["summary"].(map[string]any)["pnl"], &folio.TotalPnl, 0.0051)
}

// A price that has stopped moving is said to be old wherever a position is told of, and only there.
func TestAStoppedPriceIsSaid(t *testing.T) {
	e := setup(t)
	e.Binance.Halt("TONUSDT", true)
	e.enter("by hand", 500, position("TON", "long", 100, 4, 5), position("NVDA", "long", 5, 100, 5))
	snap, err := e.live.Snapshot(t.Context(), e.User)
	if err != nil {
		t.Fatal(err)
	}
	said := e.ask("get_my_desk", map[string]any{"view": "real_positions"})["accounts"].([]any)[0].(map[string]any)["positions"].([]any)
	told := e.tool("positions", nil)["real"].(map[string]any)["accounts"].([]any)[0].(map[string]any)["positions"].([]any)
	for i, p := range snap.Accounts[0].Positions {
		if p.Stopped != (p.Symbol == "TON") {
			t.Errorf("%s stopped: %v", p.Symbol, p.Stopped)
		}
		for who, x := range map[string]any{"the chat": said[i].(map[string]any)["priceNote"], "MCP": told[i].(map[string]any)["price_note"]} {
			if note, _ := x.(string); strings.Contains(note, "stopped moving") != p.Stopped {
				t.Errorf("%s says of %s's price: %q", who, p.Symbol, note)
			}
		}
	}
}
