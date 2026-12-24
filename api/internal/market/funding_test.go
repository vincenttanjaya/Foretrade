package market

import (
	"errors"
	"testing"
	"time"

	"github.com/vincenttanjaya/Foretrade/api/internal/market/markettest"
)

func TestFundingHistory(t *testing.T) {
	fake := markettest.New(t)
	c := testMarketClient(fake.URL)
	ctx := t.Context()
	h := time.Now().UTC().Truncate(time.Hour).Add(-3 * time.Hour)
	fake.SetFunding("xyz:NVDA", func(hour time.Time) (float64, bool) {
		return float64(hour.Sub(h)/time.Hour+1) / 10_000, !hour.Equal(h.Add(time.Hour))
	})
	got, listed, err := c.FundingHistory(ctx, "NVDA", h, h.Add(2*time.Hour))
	if err != nil || !listed || len(got) != 2 || !got[0].Hour.Equal(h) || got[0].Rate != 0.0001 || !got[1].Hour.Equal(h.Add(2*time.Hour)) || got[1].Rate != 0.0003 {
		t.Fatalf("NVDA: %+v %v %v", got, listed, err)
	}
	if got, listed, err := c.FundingHistory(ctx, "BTC", h, h); err != nil || !listed || len(got) != 1 {
		t.Errorf("BTC reads Hyperliquid's own perp: %+v %v %v", got, listed, err)
	}
	// A coin Hyperliquid lists no perp for, and a Yahoo listing, have no rate: not an error, and no history call.
	for _, symbol := range []string{"PAXG", Listed[0].Symbol} {
		if got, listed, err := c.FundingHistory(ctx, symbol, h, h); err != nil || listed || got != nil {
			t.Errorf("%s: %+v %v %v", symbol, got, listed, err)
		}
	}
	if n := fake.Requests("funding:PAXG"); n != 0 {
		t.Errorf("%d PAXG history calls", n)
	}
	fake.Down("funding", true)
	if _, _, err := c.FundingHistory(ctx, "NVDA", h, h); !errors.Is(err, ErrUpstream) {
		t.Errorf("outage: %v", err)
	}
	if _, _, err := c.FundingHistory(ctx, "NVDA", h.Add(-600*time.Hour), h); err == nil {
		t.Error("a window past one answer was accepted")
	}
}
