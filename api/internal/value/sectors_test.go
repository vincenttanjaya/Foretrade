package value

import (
	"testing"

	"github.com/vincenttanjaya/Foretrade/api/internal/market"
)

// Every named stock is a sorted business or a fund, each once.
func TestEveryNamedStockIsSorted(t *testing.T) {
	seen := map[string]bool{}
	for _, s := range sectors {
		for sym := range set(s.symbols) {
			if seen[sym] {
				t.Errorf("%s is in two sectors", sym)
			}
			seen[sym] = true
			if a, ok := market.Lookup(sym); !ok || a.Class != market.Stock {
				t.Errorf("%s is no stock here", sym)
			}
		}
	}
	for _, a := range market.Universe {
		if a.Class != market.Stock || a.Listing.Yahoo == "" {
			continue
		}
		if seen[a.Symbol] == funds[a.Symbol] {
			t.Errorf("%s: sector %v, fund %v", a.Symbol, seen[a.Symbol], funds[a.Symbol])
		}
	}
	all := covered()
	if !hasPerp(all[0]) || len(all) < 600 {
		t.Fatalf("%d companies, first %s", len(all), all[0].Symbol)
	}
}
