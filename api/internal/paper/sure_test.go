package paper

import (
	"errors"
	"strings"
	"testing"
)

// saidOf is what is stored, oldest first, as "<index of the trade> pct".
func (r *exitRig) saidOf() string {
	r.Helper()
	var out *string
	if err := r.e.db.QueryRow(r.Context(), `with t as (select 'p_' || id as id, row_number() over (order by created_at, seq) as n from trades where user_id = $1)
		select string_agg(t.n || ' ' || s.pct, ', ' order by s.id) from trade_sure s join t on t.id = s.trade_id where s.user_id = $1`, r.user).Scan(&out); err != nil {
		r.Fatal(err)
	}
	if out == nil {
		return ""
	}
	return *out
}

// The order that opens a position brings the answer; one that adds, trims or closes brings none.
func TestSureStaysWithTheOpening(t *testing.T) {
	eachMode(t, func(t *testing.T, r *exitRig) {
		order := func(side string, qty float64, sure *int) {
			t.Helper()
			if _, _, err := r.e.Order(t.Context(), r.user, OrderRequest{Symbol: "NVDA", Side: side, Qty: &qty, Sure: sure}); err != nil {
				t.Fatal(err)
			}
		}
		want := func(s string) {
			t.Helper()
			if got := r.saidOf(); got != s {
				t.Fatalf("stored %q, want %q", got, s)
			}
		}
		order("buy", 1, nil)     // 1: opens without an answer
		order("buy", 1, new(90)) // 2: adds, so its answer comes too late
		want("")
		order("sell", 2, new(80)) // 3: closes
		want("")
		order("buy", 2, new(70))  // 4: opens
		order("buy", 1, new(30))  // 5: adds
		order("sell", 1, new(30)) // 6: trims
		want("4 70")
		order("sell", 5, new(60)) // 7: closes the long and opens a short
		want("4 70, 7 60")
	})
}

func TestSureIsCheckedAndSentOnce(t *testing.T) {
	r := newExitRig(t, ModePerp)
	req := OrderRequest{Symbol: "NVDA", Side: "buy", Qty: new(1.0), Sure: new(55)}
	var bad *ValidationError
	if _, _, err := r.e.Order(t.Context(), r.user, req); !errors.As(err, &bad) || !strings.Contains(err.Error(), "sure must be") {
		t.Fatalf("55%%: %v", err)
	}
	req.Sure, req.ProposalID = new(70), new("6f0f1f1e-3d55-4c53-9b1c-6a3f0c1d2e3f")
	if _, _, err := r.e.Order(t.Context(), r.user, req); err != nil {
		t.Fatal(err)
	}
	req.Sure = new(90) // the same order again, its answer having been lost, with another chance picked since
	if _, _, err := r.e.Order(t.Context(), r.user, req); !errors.Is(err, ErrProposalFilled) {
		t.Fatal(err)
	}
	if got := r.saidOf(); got != "1 70" {
		t.Fatalf("stored %q", got)
	}
	// A refused order leaves nothing behind.
	if _, _, err := r.e.Close(t.Context(), r.user, "NVDA", ""); err != nil {
		t.Fatal(err)
	}
	if _, _, err := r.e.Order(t.Context(), r.user, OrderRequest{Symbol: "NVDA", Side: "buy", Notional: new(1e9), Sure: new(50)}); !errors.Is(err, ErrInsufficient) {
		t.Fatal(err)
	}
	if got := r.saidOf(); got != "1 70" {
		t.Fatalf("stored %q", got)
	}
}
