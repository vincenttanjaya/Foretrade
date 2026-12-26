package journal

import (
	"testing"
	"time"

	"github.com/vincenttanjaya/Foretrade/api/internal/paper"
)

// The journal and the paper account agree on when a position is flat: a rest
// the account drops must not leave a trade open for ever, with the next one
// counted as an addition to it.
func TestFlatWhenTheAccountIs(t *testing.T) {
	at := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	const held, sold = 0.0001, 0.0000999996
	if f := paper.Book(held, 90_000, -sold, 91_000); f.Qty != 0 {
		t.Fatalf("the account holds %v", f.Qty)
	}
	trades, _ := Rebuild([]Fill{
		{ID: "1", Account: Paper, Symbol: "BTC", Side: "buy", Qty: held, Price: 90_000, At: at},
		{ID: "2", Account: Paper, Symbol: "BTC", Side: "sell", Qty: sold, Price: 91_000, At: at.Add(time.Hour)},
		{ID: "3", Account: Paper, Symbol: "BTC", Side: "buy", Qty: held, Price: 80_000, At: at.Add(2 * time.Hour)},
	}, nil, nil)
	if len(trades) != 2 || trades[0].Status != "closed" || trades[1].Entry != 80_000 {
		t.Fatalf("%+v", trades)
	}
}
