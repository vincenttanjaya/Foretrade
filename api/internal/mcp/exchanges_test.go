package mcp

import (
	"encoding/json"
	"strings"
	"testing"
)

// An account read with an API key looks like every real one: marked real, with
// its exchange, its reading time and what is wrong; and nothing of the key.
func TestExchangeAccountsAreMarkedReal(t *testing.T) {
	e := setup(t)
	token, _ := e.token(e.Cookie, ScopeRead)
	for _, venue := range []string{"binance", "bitget"} {
		if _, err := e.DB.Exec(t.Context(), `with a as (insert into live_accounts (user_id, venue, label, synced_at, problem, state) values ($1, $2, 'Main', now() - interval '1 hour', 'key_refused',
				'{"overview": {"equity": 1000}, "stops": [], "positions": [{"venueSymbol": "BTCUSDT", "symbol": "BTC", "side": "long", "qty": 1, "entry": 100, "mark": 110, "liquidation": 60, "marginMode": "cross"}]}') returning id, user_id)
			insert into live_keys (account_id, user_id, venue, sealed, hint, ref, checked_at) select id, user_id, $2, '\x00', 'hint', 'the-ref', now() from a`, e.User, venue); err != nil {
			t.Fatal(err)
		}
	}
	out := e.ok(token, "positions", map[string]any{"account": "real"})
	text, _ := json.Marshal(out)
	real := out["real"].(map[string]any)
	if real["what"] != "real money, read-only" || strings.Contains(string(text), "hint") || strings.Contains(string(text), "the-ref") || out["paper"] != nil {
		t.Errorf("%s", text)
	}
	seen := map[any]bool{}
	for _, x := range real["accounts"].([]any) {
		a := x.(map[string]any)
		seen[a["venue"]] = true
		name := map[any]string{"binance": "Binance", "bitget": "Bitget"}[a["venue"]]
		p := a["positions"].([]any)[0].(map[string]any)
		if a["problem"] != "The last read failed, so this may be out of date. "+name+" no longer accepts the key. It may have been deleted, have run out, or work from other addresses only." || a["read_at"] == nil {
			t.Errorf("%v", a)
		}
		if p["account"] != "real" || p["price_from"] != name || p["liquidation"].(map[string]any)["basis"] != measured || p["stop"] != "none set" {
			t.Errorf("%v", p)
		}
	}
	if !seen["binance"] || !seen["bitget"] {
		t.Errorf("venues %v", seen)
	}
}
