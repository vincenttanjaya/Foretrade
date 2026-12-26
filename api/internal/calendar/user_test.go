package calendar

import (
	"strings"
	"testing"
)

// A price that has gone through a position's liquidation is past it, not as far away on the other side.
func TestPastTheLiquidation(t *testing.T) {
	e := setup(t, nil)
	for _, c := range []struct {
		side string
		mark float64
		pct  float64
		says string
	}{
		{"long", 99, -1.01, "Your real long is past its liquidation price."},
		{"long", 104, 3.85, "Your real long is liquidated 3.9% away."}, // 3.85 as the page rounds it
		{"short", 101, -0.99, "Your real short is past its liquidation price."},
		{"short", 80, 25, "Your real short is liquidated 25.0% away."},
	} {
		if _, err := e.DB.Exec(t.Context(), `insert into live_accounts (user_id, venue, label, address, synced_at, state) values ($1, 'popdex', 'Main', '0xabc', now(),
			jsonb_build_object('overview', '{"equity": 1000}'::jsonb, 'positions', jsonb_build_array(jsonb_build_object('venueSymbol', 'NVDAUSDT', 'symbol', 'NVDA', 'side', $2::text,
				'qty', 10, 'entry', 100, 'mark', $3::float8, 'leverage', 20, 'marginMode', 'cross', 'margin', 50, 'liquidation', 100))))
			on conflict (user_id, venue, address) where address <> '' do update set state = excluded.state`, e.User, c.side, c.mark); err != nil {
			t.Fatal(err)
		}
		l, ok := e.s.liquidations(t.Context(), e.User)["NVDA"]
		if !ok || l.Pct != c.pct || l.Held != "real" || l.Leverage != 20 {
			t.Errorf("a %s at %v: %+v", c.side, c.mark, l)
		}
		if _, body := words(Event{Kind: Earnings, Symbol: "NVDA", Name: "Nvidia", Day: "2027-01-13"}, e.now, []string{"NVDA"}, l); !strings.Contains(body, c.says) {
			t.Errorf("a %s at %v: %q", c.side, c.mark, body)
		}
	}
}
