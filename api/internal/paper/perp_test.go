package paper

import (
	"context"
	"errors"
	"math"
	"strings"
	"testing"

	"github.com/vincenttanjaya/Foretrade/api/internal/market"
	"github.com/vincenttanjaya/Foretrade/api/internal/market/markettest"
	"github.com/vincenttanjaya/Foretrade/api/internal/store/storetest"
)

// perpEngine is an engine over fake prices and a user whose account was reset
// to perp rules. set moves a symbol's mark for good.
func perpEngine(t *testing.T) (e *Engine, user string, set func(pair string, price float64)) {
	t.Helper()
	pool := storetest.Schema(t)
	bin := markettest.New(t)
	e, user = NewEngine(pool, testMarketClient(bin.URL)), storetest.User(t, pool)
	if p, err := e.ResetTo(t.Context(), user, ModePerp); err != nil || p.Mode != ModePerp || p.Perp == nil || p.Cash != StartingBalance {
		t.Fatalf("reset to perp: %+v %v", p, err)
	}
	return e, user, func(pair string, price float64) {
		t.Helper()
		bin.SetPrice(pair, price)
		if _, err := e.market.FreshAssets(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
}

func near(a, b float64) bool { return math.Abs(a-b) < 0.005 }

func TestPerpTerms(t *testing.T) {
	for symbol, want := range map[string]perpTerms{
		"NVDA": {20, 0.025, true}, "XYZ100": {20, 0.025, true}, "AAPL": {10, 0.05, false}, "SMSN": {10, 0.05, false},
		"BTC": {20, 0.025, false}, "DOGE": {5, 0.1, false},
	} {
		if got := perpTermsFor(symbol); got != want {
			t.Errorf("%s: %+v, want %+v", symbol, got, want)
		}
	}
	for sym := range perpReported {
		if info, ok := market.Lookup(sym); !ok || !info.Perp() || info.QuoteFeed() {
			t.Errorf("%s is not a perp here", sym)
		}
	}
	if _, ok := perpTermsOf(market.Listed[0]); ok {
		t.Errorf("%s is a Yahoo listing, not a perp", market.Listed[0].Symbol)
	}
	for _, a := range market.Universe { // buyingPower promises every symbol the lowest cap
		if terms, ok := perpTermsOf(a); ok == a.QuoteFeed() || ok && (terms.MaxLeverage < perpLevCoin || !(terms.MaintenanceRate*float64(terms.MaxLeverage) < 1)) {
			t.Errorf("%s: %+v %v", a.Symbol, terms, ok)
		}
	}
}

// By hand: $100,000 buys $1,000,000 of NVDA at a $200 mark, 20x.
// Fill 200 × 1.0002 = 200.04 → 4,999.000200 shares (value at the mark 999,800.04).
// Fee 1,000,000 × 0.032% = 320. Equity 100,000 − 320 − 199.96 slippage = 99,480.04.
// Initial margin 999,800.04 / 20 = 49,990.00; maintenance at 2.5% = 24,995.00; ratio 25.1256%.
// Liquidation: (999,800.04 − 99,480.04) / (4,999.0002 × 0.975) = 900,320 / 4,874.025195 = 184.7180.
func TestPerpMarginByHand(t *testing.T) {
	e, user, set := perpEngine(t)
	ctx := t.Context()
	set("xyz:NVDA", 200)
	tr, p, err := e.Order(ctx, user, OrderRequest{Symbol: "NVDA", Side: "buy", Notional: ptr(1_000_000), Leverage: new(20)})
	if err != nil {
		t.Fatal(err)
	}
	if !near(tr.Fee, 320) || !near(tr.Price, 200.04) || !near(tr.Qty, 4999.0002) || !near(tr.RealizedPnl, -320) {
		t.Errorf("fill %+v", tr)
	}
	m, pos := p.Perp, p.Positions[0]
	if !near(p.Equity, 99_480.04) || !near(m.MarginEquity, 99_480.04) || !near(m.MarginUsed, 49_990.002) || !near(m.MaintenanceMargin, 24_995.001) ||
		!near(m.FreeMargin, 49_490.038) || !near(*m.MarginRatioPct, 25.1256) || !near(p.BuyingPower, 49_490.038*5) {
		t.Errorf("margin %+v ratio %v buying power %v equity %v", m, *m.MarginRatioPct, p.BuyingPower, p.Equity)
	}
	if pos.Perp.Leverage != 20 || pos.Perp.MaxLeverage != 20 || !near(*pos.Perp.LiquidationPrice, 184.7180) || !near(pos.Perp.MarginUsed, 49_990.002) {
		t.Errorf("position %+v liq %v", pos.Perp, *pos.Perp.LiquidationPrice)
	}

	// A second, short position shares the collateral: AAPL $300,000 short at 332, 10x, 5% maintenance.
	// Fill 331.9336 → 903.795410 shares, value 300,060.012; fee 96; equity 99,480.04 − 96 − 60.012 = 99,324.028.
	// Maintenance 24,995.001 + 15,003.0006 = 39,998.0016. NVDA's own price: others 15,003.0006,
	// (999,800.04 − (99,324.028 − 15,003.0006)) / 4,874.025195 = 915,479.0126 / 4,874.025195 = 187.8281.
	// AAPL's: (300,060.012 + 99,324.028 − 24,995.001) / (903.795410 × 1.05) = 374,389.039 / 948.985180 = 394.5152.
	_, p, err = e.Order(ctx, user, OrderRequest{Symbol: "AAPL", Side: "sell", Notional: ptr(300_000)})
	if err != nil {
		t.Fatal(err)
	}
	aapl, nvda := p.Positions[0], p.Positions[1]
	if aapl.Perp.Leverage != 10 || !near(p.Perp.MaintenanceMargin, 39_998.0016) || !near(p.Perp.MarginEquity, 99_324.028) ||
		!near(*nvda.Perp.LiquidationPrice, 187.8281) || !near(*aapl.Perp.LiquidationPrice, 394.5152) {
		t.Errorf("cross margin: %+v; NVDA liq %v, AAPL %+v liq %v", p.Perp, *nvda.Perp.LiquidationPrice, aapl.Perp, *aapl.Perp.LiquidationPrice)
	}

	// The prices it names are where the account breaks: just inside is safe, just past is not.
	acct, positions := readAccount(t, e, user)
	for _, c := range []struct {
		symbol string
		price  float64
		want   bool
	}{{"NVDA", 187.83, false}, {"NVDA", 187.82, true}, {"AAPL", 394.51, false}, {"AAPL", 394.52, true}} {
		marks := map[string]float64{"NVDA": 200, "AAPL": 332}
		marks[c.symbol] = c.price
		if got := breached(acct, positions, marks, nil); got != c.want {
			t.Errorf("%s at %v: breached %v", c.symbol, c.price, got)
		}
	}
}

func readAccount(t *testing.T, e *Engine, user string) (account, map[string]position) {
	t.Helper()
	tx, err := e.db.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(context.Background())
	acct, positions, err := loadAccount(t.Context(), tx, user, "")
	if err != nil {
		t.Fatal(err)
	}
	return acct, positions
}

func TestPerpOrderRules(t *testing.T) {
	e, user, set := perpEngine(t)
	ctx := t.Context()
	set("xyz:NVDA", 200)
	var ve *ValidationError
	refuse := func(name, want string, req OrderRequest) {
		t.Helper()
		if _, _, err := e.Order(ctx, user, req); !errors.As(err, &ve) || !strings.Contains(ve.Msg, want) {
			t.Errorf("%s: %v", name, err)
		}
	}
	refuse("a Yahoo listing", market.Listed[0].Symbol+" has no perpetual here", OrderRequest{Symbol: market.Listed[0].Symbol, Side: "buy", Notional: ptr(100)})
	refuse("over the cap", "from 1 to 20", OrderRequest{Symbol: "NVDA", Side: "buy", Notional: ptr(100), Leverage: new(21)})
	refuse("zero leverage", "from 1 to 20", OrderRequest{Symbol: "NVDA", Side: "buy", Notional: ptr(100), Leverage: new(0)})
	refuse("a stock on our own cap", "from 1 to 10", OrderRequest{Symbol: "AAPL", Side: "buy", Notional: ptr(100), Leverage: new(20)})

	// $100,000 at 5x carries at most ~$500,000 less the costs: 500,000/5 = 100,000 of margin, 99,740 of equity.
	var short *MarginError
	if _, _, err := e.Order(ctx, user, OrderRequest{Symbol: "NVDA", Side: "buy", Notional: ptr(500_000), Leverage: new(5)}); !errors.As(err, &short) || !errors.Is(err, ErrInsufficient) {
		t.Fatalf("5x over the margin: %v", err)
	}
	if msg := InsufficientMessage(short); !strings.Contains(msg, "initial margin") || strings.Contains(msg, "2×") {
		t.Errorf("message %q", msg)
	}
	if _, _, err := e.Order(ctx, user, OrderRequest{Symbol: "NVDA", Side: "buy", Qty: ptr(1e308)}); !errors.Is(err, ErrInsufficient) {
		t.Errorf("overflowing size: %v", err)
	}
	// The same size fits at 20x, and the promised buying power fits in the least leveraged symbol.
	_, p, err := e.Order(ctx, user, OrderRequest{Symbol: "NVDA", Side: "buy", Notional: ptr(500_000), Leverage: new(20)})
	if err != nil {
		t.Fatal(err)
	}
	if _, p, err = e.Order(ctx, user, OrderRequest{Symbol: "DOGE", Side: "buy", Notional: ptr(p.BuyingPower * MaxFill)}); err != nil {
		t.Fatalf("buying power %v: %v", p.BuyingPower, err)
	}
	if p.Perp.FreeMargin > 1000 {
		t.Errorf("free margin left %v", p.Perp.FreeMargin)
	}
	// Lowering a held symbol's leverage re-margins the whole position; reducing is always allowed and keeps the setting.
	if _, _, err := e.Order(ctx, user, OrderRequest{Symbol: "NVDA", Side: "buy", Notional: ptr(100), Leverage: new(2)}); !errors.Is(err, ErrInsufficient) {
		t.Errorf("2x on a 20x book: %v", err)
	}
	set("xyz:NVDA", 180) // the account is under its initial margin now
	if _, _, err := e.Order(ctx, user, OrderRequest{Symbol: "NVDA", Side: "buy", Notional: ptr(10)}); !errors.Is(err, ErrInsufficient) {
		t.Errorf("adding while under margin: %v", err)
	}
	_, p, err = e.Order(ctx, user, OrderRequest{Symbol: "NVDA", Side: "sell", Notional: ptr(100_000), Leverage: new(3)})
	if err != nil {
		t.Fatalf("reducing: %v", err)
	}
	if p.Positions[1].Symbol != "NVDA" || p.Positions[1].Perp.Leverage != 20 {
		t.Errorf("after a reduction: %+v", p.Positions[1].Perp)
	}
	// A stake spends free margin, not the borrowed cash.
	if _, err := e.Stake(ctx, user, p.Perp.FreeMargin+1, nil); !errors.Is(err, ErrInsufficient) {
		t.Errorf("stake over free margin: %v", err)
	}
}

// Standard mode is what it was: no leverage field, the 0.1% fee, the 2x rule,
// and its JSON gains only the mode.
func TestStandardModeUnchanged(t *testing.T) {
	e, user, set := perpEngine(t)
	ctx := t.Context()
	p, err := e.ResetTo(ctx, user, ModeStandard)
	if err != nil || p.Mode != ModeStandard || p.Perp != nil {
		t.Fatalf("back to standard: %+v %v", p, err)
	}
	set("xyz:NVDA", 200)
	var ve *ValidationError
	if _, _, err := e.Order(ctx, user, OrderRequest{Symbol: "NVDA", Side: "buy", Notional: ptr(100), Leverage: new(2)}); !errors.As(err, &ve) {
		t.Errorf("leverage in a standard account: %v", err)
	}
	if _, _, err := e.Order(ctx, user, OrderRequest{Symbol: "NVDA", Side: "buy", Notional: ptr(201_000)}); !errors.Is(err, ErrInsufficient) ||
		InsufficientMessage(err) != "Not enough buying power: gross exposure may not exceed 2× equity." {
		t.Errorf("over 2x: %v", err)
	}
	tr, p, err := e.Order(ctx, user, OrderRequest{Symbol: "NVDA", Side: "buy", Notional: ptr(100_000)})
	if err != nil || !near(tr.Fee, 100) || p.Positions[0].Perp != nil || !near(p.BuyingPower, 2*p.Equity-p.GrossExposure) {
		t.Errorf("standard fill: %+v %+v %v", tr, p, err)
	}
	if p, err = e.Reset(ctx, user); err != nil || p.Mode != ModeStandard { // a plain reset keeps the mode
		t.Errorf("reset: %+v %v", p, err)
	}
	if _, err := e.ResetTo(ctx, user, "margin"); !errors.As(err, &ve) {
		t.Errorf("unknown mode: %v", err)
	}
	set("xyz:NVDA", 1)
	if err := e.checkLiquidations(ctx); err != nil {
		t.Error(err)
	}
}

// The book of TestPerpMarginByHand breaks at 184.718. At 184 the server closes
// it: fill 183.9632, proceeds 919,632.07, fee 294.28; equity after
// 99,480.04 − 4,999.0002 × 16.0368 − 294.28 = 19,017.79 (rounded below).
func TestPerpLiquidation(t *testing.T) {
	e, user, set := perpEngine(t)
	ctx := t.Context()
	set("xyz:NVDA", 200)
	if _, _, err := e.Order(ctx, user, OrderRequest{Symbol: "NVDA", Side: "buy", Notional: ptr(1_000_000), Leverage: new(20)}); err != nil {
		t.Fatal(err)
	}
	other := storetest.User(t, e.db) // a standard account in the same symbol is never touched
	if _, _, err := e.Order(ctx, other, OrderRequest{Symbol: "NVDA", Side: "buy", Notional: ptr(190_000)}); err != nil {
		t.Fatal(err)
	}
	check := func() Portfolio {
		t.Helper()
		if err := e.checkLiquidations(ctx); err != nil {
			t.Fatal(err)
		}
		p, err := e.Portfolio(ctx, user)
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	set("xyz:NVDA", 184.8)
	if p := check(); len(p.Positions) != 1 {
		t.Fatalf("liquidated above the price: %+v", p)
	}
	set("xyz:NVDA", 184)
	p := check()
	if len(p.Positions) != 0 || !near(p.Equity, 100_000-320-999_800.04-199.96+919_632.073-294.282) || p.Perp.MarginRatioPct != nil {
		t.Fatalf("after liquidation: %+v", p)
	}
	trades, err := e.Trades(ctx, user, 10)
	if err != nil || len(trades) != 2 || trades[0].Source != "liquidation" || trades[0].Side != "sell" || !near(trades[0].Fee, 294.282) ||
		!strings.HasPrefix(trades[0].Note, "Liquidated: ") {
		t.Fatalf("trades %+v %v", trades, err)
	}
	if again := check(); again.Revision != p.Revision {
		t.Errorf("a second check moved the account: %+v", again)
	}
	if o, err := e.Portfolio(ctx, other); err != nil || len(o.Positions) != 1 {
		t.Errorf("the standard account: %+v %v", o, err)
	}
}

// A gap through the bankruptcy price ends at zero, in a ledger that still adds up.
func TestPerpLiquidationGap(t *testing.T) {
	e, user, set := perpEngine(t)
	ctx := t.Context()
	set("xyz:NVDA", 200)
	if _, _, err := e.Order(ctx, user, OrderRequest{Symbol: "NVDA", Side: "buy", Notional: ptr(1_500_000)}); err != nil {
		t.Fatal(err)
	}
	set("xyz:NVDA", 150)
	if err := e.checkLiquidations(ctx); err != nil {
		t.Fatal(err)
	}
	p, trades, stakes, err := e.history(ctx, user)
	if err != nil {
		t.Fatal(err)
	}
	if p.Equity != 0 || p.Cash != 0 || len(p.Positions) != 0 || !near(p.RealizedPnl, -StartingBalance) || p.TotalPnlPct != -100 {
		t.Fatalf("after a gap: %+v", p)
	}
	end := replay(StartingBalance, trades, stakes, []int64{1 << 40}, func(string, int64) float64 { return 150 })
	if !cents(end[0].V, 0) {
		t.Errorf("replayed equity %v", end[0].V)
	}
	a, err := e.Attribution(ctx, user)
	if err != nil {
		t.Fatal(err)
	}
	total, sources := 0.0, map[string]bool{}
	for _, s := range a.Sources {
		total += s.TotalPnl
		sources[s.Source] = true
	}
	if !cents(total, -StartingBalance) || !sources["insurance"] || !sources["manual"] || sources["prediction"] {
		t.Errorf("attribution %+v", a)
	}
	if _, _, err := e.Order(ctx, user, OrderRequest{Symbol: "NVDA", Side: "buy", Notional: ptr(100)}); !errors.Is(err, ErrInsufficient) {
		t.Errorf("trading on nothing: %v", err)
	}
}

// No live mark, no liquidation: the check waits, like stops do.
func TestPerpLiquidationNeedsLiveMarks(t *testing.T) {
	acct := account{Mode: ModePerp, Cash: -90}
	positions := map[string]position{"BTC": {Qty: 1, AvgPrice: 100, Leverage: 20}, "NVDA": {Qty: 1, AvgPrice: 1, Leverage: 20}}
	marks := map[string]float64{"BTC": 50, "NVDA": 1}
	if !breached(acct, positions, marks, nil) {
		t.Fatal("not breached")
	}
	if breached(acct, positions, marks, map[string]bool{"NVDA": true}) {
		t.Error("liquidated with a halted mark")
	}
	delete(marks, "NVDA")
	if breached(acct, positions, marks, nil) {
		t.Error("liquidated with a missing mark")
	}
	acct.Mode = ModeStandard
	if breached(acct, positions, map[string]float64{"BTC": 50, "NVDA": 1}, nil) {
		t.Error("liquidated a standard account")
	}
}
