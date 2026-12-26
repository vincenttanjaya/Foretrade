package venues

import (
	"context"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/vincenttanjaya/Foretrade/api/internal/market"
	"github.com/vincenttanjaya/Foretrade/api/internal/market/markettest"
	"github.com/vincenttanjaya/Foretrade/api/internal/store/storetest"
)

func client(t *testing.T, bin *markettest.Binance) *market.Client {
	t.Helper()
	c := market.NewClient(bin.URL)
	c.HyperliquidBase, c.PopdexBase = bin.URL, bin.URL
	c.Futures = market.NewBinanceFutures(bin.URL)
	t.Cleanup(func() { market.RestoreFutures(nil) })
	return c
}

// A list that was read is stored, and a server Binance refuses from then on
// still knows what was held under those names.
func TestContractsOutliveARefusal(t *testing.T) {
	ctx, db, bin := t.Context(), storetest.Schema(t), markettest.New(t)
	if err := Restore(ctx, db); err != nil || len(market.FuturesInstruments()) != 0 {
		t.Fatalf("an empty table: %v", err)
	}
	mkt := client(t, bin)
	if wait := refresh(ctx, db, mkt); wait != daily && wait != unmatched {
		t.Fatalf("next read in %v", wait)
	}
	read := market.FuturesInstruments()
	if _, ok := market.Lookup("KO"); !ok || len(read) < 5 {
		t.Fatalf("offered %d", len(read))
	}
	refresh(ctx, db, mkt) // twice stores each once

	market.RestoreFutures(nil)
	if _, err := db.Exec(ctx, `insert into futures_contracts (contract, data) values ('BADUSDT', '{"contract": 7}')`); err != nil {
		t.Fatal(err)
	}
	if err := Restore(ctx, db); err != nil {
		t.Fatal(err)
	}
	names := func(list []market.FuturesInstrument) (out []string) {
		for _, f := range list {
			out = append(out, f.Symbol+" "+f.FuturesContractName())
		}
		slices.Sort(out)
		return out
	}
	if got := market.FuturesInstruments(); !slices.Equal(names(got), names(read)) {
		t.Fatalf("restored %v, read %v", names(got), names(read))
	}

	bin.FuturesAnswer(http.StatusUnavailableForLegalReasons, "")
	mkt = client(t, bin)
	if wait := refresh(ctx, db, mkt); wait < 5*time.Hour {
		t.Fatalf("asks again in %v", wait)
	}
	if info, ok := market.Lookup("NVDA@BINANCE"); !ok || info.VenueName() != "Binance" {
		t.Fatalf("%+v %v", info, ok)
	}
}

// A server Binance never served: one request, one plain sentence, and every
// other price as before.
func TestRefusedFromTheStart(t *testing.T) {
	db, bin := storetest.Schema(t), markettest.New(t)
	bin.FuturesAnswer(http.StatusUnavailableForLegalReasons, "")
	mkt := client(t, bin)
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() { Run(ctx, db, mkt); close(done) }()
	for deadline := time.Now().Add(10 * time.Second); mkt.Venues()[0].State != market.FuturesRestricted; time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("%+v", mkt.Venues())
		}
	}
	v := mkt.Venues()[0]
	if v.Message != "Binance doesn't serve this server's location." || v.RetryAt == nil || v.Since == nil || v.Only != 0 || v.Also == nil || len(v.Also) != 0 {
		t.Errorf("%+v", v)
	}
	assets, err := mkt.Assets(ctx)
	if err != nil || !slices.ContainsFunc(assets, func(a market.Asset) bool { return a.Symbol == "NVDA" && a.Price > 0 }) ||
		!slices.ContainsFunc(assets, func(a market.Asset) bool { return a.Symbol == "AVGO" && a.Price > 0 }) {
		t.Errorf("the other venues: %v", err)
	}
	if n := bin.Requests("futures"); n != 1 {
		t.Errorf("%d requests", n)
	}
	cancel()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("still running")
	}
}

func TestTurnedOff(t *testing.T) {
	mkt := market.NewClient("http://127.0.0.1:1")
	Run(t.Context(), nil, mkt) // returns
	if v := mkt.Venues()[0]; v.State != market.FuturesOff || !strings.Contains(v.Message, "turned off") || v.RetryAt != nil {
		t.Errorf("%+v", v)
	}
}
