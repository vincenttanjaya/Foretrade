package today

import (
	"context"
	"strings"
	"testing"

	"github.com/vincenttanjaya/Foretrade/api/internal/store/storetest"
)

// A reason is asked about when it broke or is due, until the user has looked
// at it, and only its own user is asked.
func TestReasonItems(t *testing.T) {
	e := setup(t)
	other := storetest.User(t, e.DB)
	add := func(user, symbol, rest string) (id string) {
		t.Helper()
		if err := e.DB.QueryRow(context.Background(), `insert into reasons (user_id, symbol, side, origin, words, kept, conditions, `+rest+` returning id::text`, user, symbol).Scan(&id); err != nil {
			t.Fatal(err)
		}
		return id
	}
	const broke = `'long', 'free', 'x', '{}', '[{"id":"c1","kind":"price_below","label":"The price closes below USD 80.00","brokenOn":"2026-12-01"}]'`
	broken := add(e.User, "NVDA", `review_on, broken_at) values ($1, $2, `+broke+`, now()::date + 40, now() - interval '1 hour')`)
	due := add(e.User, "BTC", `review_on) values ($1, $2, 'long', 'free', 'x', '{}', '[]', now()::date - 1)`)
	add(e.User, "ETH", `review_on) values ($1, $2, 'long', 'free', 'x', '{}', '[]', now()::date + 40)`)
	add(e.User, "SOL", `review_on, broken_at, reviewed_at) values ($1, $2, `+broke+`, now()::date + 40, now() - interval '1 hour', now())`)
	add(other, "PFE", `review_on) values ($1, $2, 'long', 'free', 'secret', '{}', '[]', now()::date - 1)`)

	got := e.section(t, e.Cookie, Now)
	if len(got.Items) != 2 || !strings.Contains(strings.Join(got.Checked, ","), "4 saved reasons") {
		t.Fatalf("%+v", got)
	}
	if i := got.Items[0]; i.Kind != "reason_broken" || i.Level != Careful || i.Symbol != "NVDA" || i.Detail != "The price closes below USD 80.00." || i.Action.To != "/ideas/reasons/"+broken {
		t.Errorf("%+v", i)
	}
	if i := got.Items[1]; i.Kind != "reason_due" || i.Level != Info || i.Symbol != "BTC" || i.Action.To != "/ideas/reasons/"+due {
		t.Errorf("%+v", i)
	}
}
