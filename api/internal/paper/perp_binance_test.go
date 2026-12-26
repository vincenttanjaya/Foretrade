package paper

import (
	"encoding/json"
	"maps"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/vincenttanjaya/Foretrade/api/internal/market"
	"github.com/vincenttanjaya/Foretrade/api/internal/market/markettest"
)

// withBinance offers the fake's Binance contracts for one test.
func withBinance(t *testing.T, e *Engine, base string) {
	t.Helper()
	e.market.Futures = market.NewBinanceFutures(base)
	if _, _, err := e.market.RefreshFutures(t.Context()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { market.RestoreFutures(nil) })
}

func TestBinanceTerms(t *testing.T) {
	names := 0
	for _, table := range binanceTables {
		names += len(strings.Fields(table.contracts))
		var before perpTier
		for i, x := range table.tiers { // the same order the margin formulas rely on for PopDEX
			if i > 0 && (x.UpTo <= before.UpTo || x.MaxLeverage >= before.MaxLeverage || x.MaintenanceRate <= before.MaintenanceRate) ||
				!(x.MaintenanceRate > 0) || x.MaintenanceRate*float64(x.MaxLeverage) >= 1 {
				t.Errorf("%.20s tier %d: %+v after %+v", table.contracts, i, x, before)
			}
			before = x
		}
	}
	if names != len(binanceBrackets) {
		t.Errorf("%d names, %d contracts: one is in two tables", names, len(binanceBrackets))
	}

	market.RestoreFutures([]market.FuturesContract{
		{Contract: "KOUSDT", Base: "KO", Quote: "USDT", Margin: "USDT", Type: "TRADIFI_PERPETUAL", UnderlyingType: "EQUITY", Status: "TRADING", AsOf: time.Now()},
		{Contract: "NVDAUSDT", Base: "NVDA", Quote: "USDT", Margin: "USDT", Type: "TRADIFI_PERPETUAL", UnderlyingType: "EQUITY", Status: "TRADING", AsOf: time.Now()},
		{Contract: "ZZNEWUSDT", Base: "ZZNEW", Quote: "USDT", Margin: "USDT", Type: "TRADIFI_PERPETUAL", UnderlyingType: "EQUITY", Status: "TRADING", AsOf: time.Now()},
	})
	t.Cleanup(func() { market.RestoreFutures(nil) })
	ko, nvda, other := perpTermsFor("KO"), perpTermsFor("NVDA@BINANCE"), perpTermsFor("ZZNEW")
	if ko.Contract != "KOUSDT" || ko.Venue != "Binance" || ko.MaxLeverage != 20 || ko.Estimated || ko.fee() != 0.0005 || ko.Tiers[0] != (perpTier{5_000, 20, 0.025}) {
		t.Errorf("KO %+v", ko)
	}
	if nvda.MaxLeverage != 50 || nvda.Contract != "NVDAUSDT" {
		t.Errorf("NVDA@BINANCE %+v", nvda)
	}
	if !other.Estimated || other.Contract != "ZZNEWUSDT" || other.MaxLeverage != ko.MaxLeverage {
		t.Errorf("a contract without recorded brackets: %+v", other)
	}
	if home := perpTermsFor("NVDA"); home.Venue != "" || home.fee() != PerpFeeRate || home.Contract != "NVDAUSDT" || home.MaxLeverage != 20 {
		t.Errorf("NVDA on its own venue changed: %+v", home)
	}
	// The whole position takes its bracket's leverage: 20x to $5,000, 10x to $10,000, 5x to $50,000.
	for value, want := range map[float64]float64{5_000: 250, 5_001: 500.1, 10_000: 1_000, 30_000: 6_000, 9e6: 9e6} {
		if got := ko.initial(value, 20); !near(got, want) {
			t.Errorf("KO $%v at 20x asks %v, want %v", value, got, want)
		}
	}
	if got := ko.initial(5_000, 2); !near(got, 2_500) {
		t.Errorf("KO at 2x asks %v", got)
	}
	// Maintenance adds up over the brackets: 5,000 × 2.5% + 5,000 × 5% + 20,000 × 10% = 2,375, without a fee.
	if got := ko.maintenance(30_000); !near(got, 2_375) {
		t.Errorf("KO maintenance %v", got)
	}
}

// By hand: $400,000 of NVDA at Binance's $200 mark, 20x.
// Fill 200 × 1.0002 = 200.04 → 1,999.60008 shares, worth 399,920.016. Fee 400,000 × 0.05% = 200.
// Equity 100,000 − 200 − 79.984 = 99,720.016. The bracket up to $1,000,000 allows 20x: margin 19,996.0008.
// Maintenance 50,000 × 1% + 200,000 × 2% + 149,920.016 × 2.5% = 8,248.0004.
// Liquidation at a value V in that bracket: V − 300,200 = 4,500 + (V − 250,000) × 2.5% → V = 306,102.5641, $153.0819 a share.
func TestBinanceMarginByHand(t *testing.T) {
	e, user, set := perpEngine(t)
	bin := markettest.New(t)
	bin.SetPrice("binance-futures:NVDAUSDT", 200)
	set("xyz:NVDA", 200)
	withBinance(t, e, bin.URL)
	ctx := t.Context()
	req := OrderRequest{Symbol: "NVDA@BINANCE", Side: "buy", Notional: ptr(400_000), Leverage: new(20)}
	tr, p, err := e.Order(ctx, user, req)
	if err != nil {
		t.Fatal(err)
	}
	if !near(tr.Fee, 200) || !near(tr.Price, 200.04) || !near(tr.Qty, 1999.60008) || tr.Symbol != "NVDA@BINANCE" {
		t.Errorf("fill %+v", tr)
	}
	pos := p.Positions[0]
	if !near(p.Equity, 99_720.016) || !near(p.Perp.MarginUsed, 19_996.0008) || !near(p.Perp.MaintenanceMargin, 8_248.0004) ||
		pos.Perp.MaxLeverage != 50 || !near(*pos.Perp.LiquidationPrice, 153.0819) {
		t.Errorf("equity %v, %+v, %+v at %v", p.Equity, p.Perp, pos.Perp, *pos.Perp.LiquidationPrice)
	}
	acct, positions := readAccount(t, e, user)
	for price, want := range map[float64]bool{153.09: false, 153.07: true} {
		if got := breached(acct, positions, map[string]float64{"NVDA@BINANCE": price}, nil); got != want {
			t.Errorf("at %v: breached %v", price, got)
		}
	}
	// NVDA on its own venue is another position, on PopDEX's terms and fee.
	tr, p, err = e.Order(ctx, user, OrderRequest{Symbol: "NVDA", Side: "sell", Notional: ptr(10_000), Leverage: new(20)})
	if err != nil || !near(tr.Fee, 3.2) || len(p.Positions) != 2 {
		t.Errorf("NVDA beside it: %+v %v, %d positions", tr, err, len(p.Positions))
	}
	req = OrderRequest{Symbol: "KO", Side: "buy", Notional: ptr(1_000), Leverage: new(21)}
	if _, _, err := e.Order(ctx, user, req); err == nil || !strings.Contains(err.Error(), "1 to 20") {
		t.Errorf("past Binance's cap: %v", err)
	}
	reconcile(t, e, user)
}

// A stop moved to break-even after a target covers Binance's own fee, not PopDEX's lower one:
// 200.04 × 1.0005 ÷ (0.9998 × 0.9995) = 200.2804 a share.
func TestBinanceBreakEven(t *testing.T) {
	e, user, set := perpEngine(t)
	bin := markettest.New(t)
	bin.SetPrice("binance-futures:NVDAUSDT", 200)
	set("xyz:NVDA", 200)
	withBinance(t, e, bin.URL)
	plan := &ExitPlan{Targets: []ExitTarget{{Price: 210, SharePct: 50}}, BreakEven: true}
	if _, _, err := e.Order(t.Context(), user, OrderRequest{Symbol: "NVDA@BINANCE", Side: "buy", Qty: ptr(100), Leverage: new(5), Exits: plan}); err != nil {
		t.Fatal(err)
	}
	bin.SetPrice("binance-futures:NVDAUSDT", 211)
	if _, err := e.market.FreshAssets(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := e.checkStops(t.Context()); err != nil {
		t.Fatal(err)
	}
	p, err := e.Portfolio(t.Context(), user)
	if err != nil || len(p.Positions) != 1 {
		t.Fatalf("%+v %v", p.Positions, err)
	}
	pos := p.Positions[0]
	if want := breakEven(200.04, 1, BinanceFeeRate); !near(want, 200.2804) || pos.Qty != 50 || pos.StopLoss == nil || !near(*pos.StopLoss, want) || !near(pos.Exits.BreakEven.Price, want) {
		t.Errorf("%+v, want half of it left and the stop at %v", pos, want)
	}
	reconcile(t, e, user)
}

// Binance settles NVDA every 8 hours: the hours between cost nothing and are
// not missed, a settlement is charged in full although it is above PopDEX's hourly bound.
func TestBinanceFunding(t *testing.T) {
	f := newFundingRig(t)
	f.h0 = f.h0.Truncate(8 * time.Hour) // hours 8, 16, 24 settle
	f.exec("update accounts set funded_to = $2 where user_id = $1", f.h0)
	f.closes("xyz:NVDA", 200)
	f.bin.SetPrice("xyz:NVDA", 200)
	f.bin.SetPrice("binance-futures:NVDAUSDT", 200)
	withBinance(t, f.e, f.bin.URL)
	rates := map[time.Time]float64{f.hour(8): 0.01, f.hour(16): -0.002}
	f.bin.SetFunding("binance-futures:NVDAUSDT", func(h time.Time) (float64, bool) { r, ok := rates[h]; return r, ok })
	f.order("NVDA@BINANCE", 100, 0.5)

	before := f.settle(7.5)
	if before.Perp.Funding != 0 || before.Perp.FundingMissed != 0 {
		t.Fatalf("before the first settlement: %+v", before.Perp)
	}
	p := f.settle(8.02)
	entries, err := f.e.Funding(t.Context(), f.user, 10)
	if err != nil || len(entries) != 1 || !entries[0].At.Equal(f.hour(8)) || entries[0].Rate != 0.01 || !(entries[0].Price > 0) ||
		!cents(entries[0].Amount, -100*entries[0].Price*0.01) || !cents(p.Perp.Funding, entries[0].Amount) || !cents(p.Cash, before.Cash+entries[0].Amount) {
		t.Fatalf("hour 8: %+v %+v %v", p.Perp, entries, err)
	}
	if p = f.settle(16.02); p.Perp.FundingMissed != 0 || !(p.Perp.Funding > entries[0].Amount) { // the short pays the long
		t.Fatalf("hour 16: %+v", p.Perp)
	}
	// Hour 24 is late: it waits, and is missed only once it is ten minutes old.
	paid := p.Perp.Funding
	if p = f.settle(24.05); p.Perp.FundingMissed != 0 || p.Perp.Funding != paid {
		t.Fatalf("hour 24 can still be published: %+v", p.Perp)
	}
	if p = f.settle(24.5); p.Perp.FundingMissed != 1 || p.Perp.Funding != paid {
		t.Fatalf("hour 24 without a rate: %+v", p.Perp)
	}
	reconcile(t, f.e, f.user)
}

// Binance starting to refuse the server while a position is held there: that
// position's funding is missed and the account's other one goes on.
func TestBinanceRefusalLeavesOtherFunding(t *testing.T) {
	f := newFundingRig(t)
	f.closes("xyz:AAPL", 300)
	f.bin.SetPrice("xyz:NVDA", 200)
	f.bin.SetPrice("binance-futures:NVDAUSDT", 200)
	f.bin.SetFunding("popdex:AAPLUSDT", func(time.Time) (float64, bool) { return 0.0001, true })
	withBinance(t, f.e, f.bin.URL)
	f.order("NVDA@BINANCE", 100, 0.5)
	f.order("AAPL", 10, 0.5)
	f.bin.FuturesAnswer(451, "")
	asked := f.bin.Requests("futures")
	if p := f.settle(3.5); !cents(p.Perp.Funding, -3*0.3) || p.Perp.FundingMissed != 3 {
		t.Fatalf("%+v", p.Perp)
	}
	if n := f.bin.Requests("futures") - asked; n > 2 { // one answer is enough to stop asking
		t.Errorf("%d requests after the refusal", n)
	}
}

func TestPerpRulesWithBinance(t *testing.T) {
	e, _, set := perpEngine(t)
	read := func() (symbols map[string]perpTerms, estimates []string) {
		t.Helper()
		w := httptest.NewRecorder()
		e.handlePerpRules(w, httptest.NewRequest("GET", "/api/portfolio/perp-rules", nil))
		var out struct {
			Symbols   map[string]perpTerms
			Estimates []string
		}
		if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil || w.Code != 200 {
			t.Fatalf("%d %s %v", w.Code, w.Body, err)
		}
		return out.Symbols, out.Estimates
	}
	plain, said := read()
	text := PerpRulesText()
	if strings.Contains(text, "BINANCE") || len(said) != 1+len(perpEstimates) {
		t.Errorf("Binance is named while nothing of it is offered: %q", said)
	}
	bin := markettest.New(t)
	set("xyz:NVDA", 235)
	withBinance(t, e, bin.URL)
	symbols, estimates := read()
	if ko := symbols["KO"]; ko.Venue != "Binance" || !ko.WholeTier || !ko.NoClosingFee || ko.FeeRate != BinanceFeeRate || ko.AsOf != binanceTermsAsOf {
		t.Errorf("KO %+v", ko)
	}
	if len(estimates) != 1+len(perpEstimates)+len(binanceEstimates) || !strings.HasPrefix(PerpRulesText(), text) || !strings.Contains(PerpRulesText(), "@BINANCE") {
		t.Errorf("estimates %q", estimates)
	}
	maps.DeleteFunc(symbols, func(_ string, x perpTerms) bool { return x.Venue != "" })
	if len(symbols) != len(plain) || len(said) != 1+len(perpEstimates) {
		t.Errorf("%d symbols of their own venues, %d before", len(symbols), len(plain))
	}
}
