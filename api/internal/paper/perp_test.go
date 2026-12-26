package paper

import (
	"context"
	"errors"
	"maps"
	"math"
	"slices"
	"strings"
	"testing"
	"time"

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

// The venue's published figures: a few read by eye, then what must hold for every one.
func TestPerpTerms(t *testing.T) {
	for symbol, want := range map[string]struct {
		cap      int
		contract string
		second   perpTier
	}{
		"NVDA": {20, "NVDAUSDT", perpTier{500_000, 10, 0.06}}, "SP500": {20, "US500USDT", perpTier{1_000_000, 10, 0.06}}, "AVGO": {20, "AVGOUSDT", perpTier{500_000, 10, 0.06}},
		"SMSN": {5, "SAMSUNGUSDT", perpTier{500_000, 4, 0.15}}, "BTC": {100, "BTCUSDT", perpTier{500_000, 75, 0.007}},
		"DOGE": {50, "DOGEUSDT", perpTier{100_000, 40, 0.013}}, "PLTR": {5, "", perpTier{500_000, 4, 0.15}},
	} {
		if got := perpTermsFor(symbol); got.MaxLeverage != want.cap || got.Contract != want.contract || got.Tiers[1] != want.second {
			t.Errorf("%s: %+v, want %+v", symbol, got, want)
		}
	}
	if len(perpContracts) != 114 {
		t.Errorf("%d contracts", len(perpContracts))
	}
	for _, a := range market.PopdexPerps {
		if got := perpTermsFor(a.Symbol); "popdex:"+got.Contract != a.Pair {
			t.Errorf("%s: %+v, priced at %s", a.Symbol, got, a.Pair)
		}
	}
	if _, ok := perpTermsOf(market.Listed[0]); ok {
		t.Errorf("%s is a Yahoo listing, not a perp", market.Listed[0].Symbol)
	}
	all := map[string]perpTerms{"unlisted": perpUnlisted}
	maps.Copy(all, perpContracts)
	for name, terms := range all {
		var before perpTier
		for i, x := range terms.Tiers { // liquidationPrice relies on the order; margin must cover maintenance at the cap
			if i > 0 && (x.UpTo <= before.UpTo || x.MaxLeverage >= before.MaxLeverage || x.MaintenanceRate <= before.MaintenanceRate) ||
				(x.MaintenanceRate+PerpFeeRate)*float64(x.MaxLeverage) >= 1 {
				t.Errorf("%s tier %d: %+v after %+v", name, i, x, before)
			}
			before = x
		}
		if !(terms.fundingCap > 0) || terms.MaxLeverage != terms.Tiers[0].MaxLeverage {
			t.Errorf("%s: %+v", name, terms)
		}
	}
	for _, a := range market.Universe {
		terms, ok := perpTermsOf(a)
		if ok == a.QuoteFeed() {
			t.Errorf("%s: perp %v", a.Symbol, ok)
		}
		for _, value := range []float64{1000, 200_000, 750_000, 3e6} { // buyingPower promises every symbol the most cautious terms
			if ok && terms.initial(value, terms.MaxLeverage) > perpUnlisted.initial(value, perpUnlisted.MaxLeverage)+1e-6 {
				t.Errorf("%s at %v: needs more than an unlisted symbol", a.Symbol, value)
			}
		}
	}
	for _, m := range []float64{0, 39_999, 40_000, 69_800.0144, 5e6, 5e7} {
		if back := perpUnlisted.initial(perpUnlisted.carries(m), 5); !near(back, m) {
			t.Errorf("%v of margin carries a position that needs %v", m, back)
		}
	}
}

// By hand: $100,000 buys $400,000 of NVDA at a $200 mark, 20x.
// Fill 200 × 1.0002 = 200.04 → 1,999.600080 shares (value at the mark 399,920.016).
// Fee 400,000 × 0.032% = 128. Equity 100,000 − 128 − 79.984 slippage = 99,792.016.
// Initial margin 200,000 / 20 + 199,920.016 / 10 = 29,992.0016.
// Maintenance 200,000 × 3.032% + 199,920.016 × 6.032% = 6,064 + 12,059.1754 = 18,123.1754; ratio 18.1609%.
// Liquidation, in the second tier: (399,920.016 − 99,792.016 + 6,064 − 200,000 × 6.032%) / (1,999.60008 × 0.93968) = 156.5356.
// The $69,800.0144 left carry 200,000 at 5x and 119,200.0576 at 4x of any symbol.
func TestPerpMarginByHand(t *testing.T) {
	e, user, set := perpEngine(t)
	ctx := t.Context()
	set("xyz:NVDA", 200)
	tr, p, err := e.Order(ctx, user, OrderRequest{Symbol: "NVDA", Side: "buy", Notional: ptr(400_000), Leverage: new(20)})
	if err != nil {
		t.Fatal(err)
	}
	if !near(tr.Fee, 128) || !near(tr.Price, 200.04) || !near(tr.Qty, 1999.60008) || !near(tr.RealizedPnl, -128) {
		t.Errorf("fill %+v", tr)
	}
	m, pos := p.Perp, p.Positions[0]
	if !near(p.Equity, 99_792.016) || !near(m.MarginEquity, 99_792.016) || !near(m.MarginUsed, 29_992.0016) || !near(m.MaintenanceMargin, 18_123.1754) ||
		!near(m.FreeMargin, 69_800.0144) || !near(*m.MarginRatioPct, 18.1609) || !near(p.BuyingPower, 319_200.0576) {
		t.Errorf("margin %+v ratio %v buying power %v equity %v", m, *m.MarginRatioPct, p.BuyingPower, p.Equity)
	}
	if pos.Perp.Leverage != 20 || pos.Perp.MaxLeverage != 20 || !near(*pos.Perp.LiquidationPrice, 156.5356) || !near(pos.Perp.MarginUsed, 29_992.0016) {
		t.Errorf("position %+v liq %v", pos.Perp, *pos.Perp.LiquidationPrice)
	}

	// A second, short position shares the collateral: AAPL $300,000 short at 332, 10x.
	// Fill 331.9336 → 903.795217 shares, value 300,060.012; fee 96; equity 99,792.016 − 96 − 60.012 = 99,636.004.
	// Maintenance 6,064 + 100,060.012 × 6.032% = 12,099.6199, in all 30,222.7953.
	// NVDA alone breaks it at 163.0581, AAPL alone at 404.4328.
	_, p, err = e.Order(ctx, user, OrderRequest{Symbol: "AAPL", Side: "sell", Notional: ptr(300_000), Leverage: new(10)})
	if err != nil {
		t.Fatal(err)
	}
	nvda, aapl := p.Positions[0], p.Positions[1]
	if nvda.Symbol != "NVDA" {
		nvda, aapl = aapl, nvda
	}
	if aapl.Perp.Leverage != 10 || !near(p.Perp.MaintenanceMargin, 30_222.7953) || !near(p.Perp.MarginEquity, 99_636.004) ||
		!near(*nvda.Perp.LiquidationPrice, 163.0581) || !near(*aapl.Perp.LiquidationPrice, 404.4328) {
		t.Errorf("cross margin: %+v; NVDA liq %v, AAPL %+v liq %v", p.Perp, *nvda.Perp.LiquidationPrice, aapl.Perp, *aapl.Perp.LiquidationPrice)
	}

	// The prices it names are where the account breaks: just inside is safe, just past is not.
	acct, positions := readAccount(t, e, user)
	for _, c := range []struct {
		symbol string
		price  float64
		want   bool
	}{{"NVDA", 163.06, false}, {"NVDA", 163.05, true}, {"AAPL", 404.43, false}, {"AAPL", 404.44, true}} {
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
	refuse("a stock with a low cap", "from 1 to 5", OrderRequest{Symbol: "SMSN", Side: "buy", Notional: ptr(100), Leverage: new(20)})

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
	// The same size fits at 20x, and the promised buying power fits in a symbol on the most cautious terms.
	_, p, err := e.Order(ctx, user, OrderRequest{Symbol: "NVDA", Side: "buy", Notional: ptr(500_000), Leverage: new(20)})
	if err != nil {
		t.Fatal(err)
	}
	if _, p, err = e.Order(ctx, user, OrderRequest{Symbol: "PLTR", Side: "buy", Notional: ptr(p.BuyingPower * MaxFill)}); err != nil {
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
	for _, x := range p.Positions {
		if want := map[string]int{"NVDA": 20, "PLTR": 5}[x.Symbol]; x.Perp.Leverage != want {
			t.Errorf("%s after a reduction: %+v", x.Symbol, x.Perp)
		}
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

// The book of TestPerpMarginByHand breaks at 156.5356. At 156 the server closes
// it: fill 155.9688, fee 99.80; equity after
// 99,792.016 − 1,999.60008 × 44.0312 − 99.80 = 11,647.42.
func TestPerpLiquidation(t *testing.T) {
	e, user, set := perpEngine(t)
	ctx := t.Context()
	set("xyz:NVDA", 200)
	if _, _, err := e.Order(ctx, user, OrderRequest{Symbol: "NVDA", Side: "buy", Notional: ptr(400_000), Leverage: new(20)}); err != nil {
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
	set("xyz:NVDA", 156.6)
	if p := check(); len(p.Positions) != 1 {
		t.Fatalf("liquidated above the price: %+v", p)
	}
	set("xyz:NVDA", 156)
	p := check()
	if len(p.Positions) != 0 || !near(p.Equity, 11_647.4249) || p.Perp.MarginRatioPct != nil {
		t.Fatalf("after liquidation: %+v", p)
	}
	trades, err := e.Trades(ctx, user, 10)
	if err != nil || len(trades) != 2 || trades[0].Source != "liquidation" || trades[0].Side != "sell" || !near(trades[0].Fee, 99.8001) ||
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
	if _, _, err := e.Order(ctx, user, OrderRequest{Symbol: "NVDA", Side: "buy", Notional: ptr(700_000)}); err != nil {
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

// While a position has no live price nobody is liquidated, and the owner can read that, why and since when.
func TestLiquidationPause(t *testing.T) {
	ctx := t.Context()
	pool := storetest.Schema(t)
	bin := markettest.New(t)
	e, user := NewEngine(pool, testMarketClient(bin.URL)), storetest.User(t, pool)
	if _, err := e.ResetTo(ctx, user, ModePerp); err != nil {
		t.Fatal(err)
	}
	for _, sym := range []string{"NVDA", "SOL", "AAPL"} {
		if _, _, err := e.Order(ctx, user, OrderRequest{Symbol: sym, Side: "buy", Notional: ptr(100_000), Leverage: new(20)}); err != nil {
			t.Fatal(err)
		}
	}
	check := func() *PerpAccount {
		t.Helper()
		e.market = testMarketClient(bin.URL) // reads the prices as they are now
		if err := e.checkLiquidations(ctx); err != nil {
			t.Fatal(err)
		}
		p, err := e.Portfolio(ctx, user)
		if err != nil {
			t.Fatal(err)
		}
		return p.Perp
	}
	if a := check(); a.Paused != nil || a.Waiting() != "" {
		t.Fatalf("paused with every price live: %+v", a.Paused)
	}
	bin.Halt("SOLUSDT", true)
	bin.SetPrice("xyz:NVDA", 1) // far past any liquidation
	a := check()
	if a.Paused == nil || !slices.Equal(a.Paused.Symbols, []string{"SOL"}) || a.Paused.Since == nil || len(a.Unpriced) != 0 || a.Waiting() != "SOL is halted, so its price is old." {
		t.Fatalf("halted: %+v %q", a.Paused, a.Waiting())
	}
	since := *a.Paused.Since
	e = NewEngine(pool, nil) // a restart
	bin.Halt("SOLUSDT", false)
	bin.Down("xyz:AAPL", true)
	if a = check(); a.Paused == nil || !a.Paused.Since.Equal(since) || !slices.Equal(a.Unpriced, []string{"AAPL"}) || a.Waiting() != "There is no live price for AAPL." {
		t.Fatalf("no price: %+v %q", a.Paused, a.Waiting())
	}
	bin.Down("xyz:AAPL", false)
	if a = check(); a.Paused != nil || a.MarginRatioPct != nil {
		t.Fatalf("the price is back, and the breach with it: %+v", a)
	}
	var left *time.Time
	if err := pool.QueryRow(ctx, "select liquidation_paused_at from accounts where user_id = $1", user).Scan(&left); err != nil || left != nil {
		t.Errorf("still noted as paused: %v %v", left, err)
	}
	if got := (&PerpAccount{Unpriced: []string{"A", "B"}, Paused: &LiquidationPause{Symbols: []string{"A", "B", "C", "D"}}}).Waiting(); got != "There is no live price for A and B. C and D are halted, so their prices are old." {
		t.Error(got)
	}
}
