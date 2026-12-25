package plan

import (
	"errors"
	"math"
	"strings"
	"testing"

	"github.com/vincenttanjaya/Foretrade/api/internal/paper"
)

func near(a, b float64) bool { return math.Abs(a-b) <= 1e-9*max(math.Abs(a), math.Abs(b), 1) }

// The size's whole point: go in, get stopped out, and exactly the risk is gone.
func TestSizeLosesTheRiskAtTheStop(t *testing.T) {
	for _, tc := range []SizeInput{
		{Symbol: "NVDA", Side: "buy", Equity: 10_000, RiskPct: 1, Entry: 200, Stop: 190, FeeRate: 0.0005, Slippage: 0.0002, Leverage: 20},
		{Symbol: "NVDA", Side: "sell", Equity: 10_000, RiskPct: 2.5, Entry: 200, Stop: 203, FeeRate: 0.0005, Slippage: 0.0002, Leverage: 5, Isolated: true},
		{Symbol: "BTC", Side: "buy", Equity: 1_000, RiskPct: 0.5, Entry: 100_000, Stop: 60_000, FeeRate: 0.001},
	} {
		got, err := Size(tc)
		if err != nil {
			t.Fatal(err)
		}
		dir := map[string]float64{"buy": 1, "sell": -1}[tc.Side]
		in, out := tc.Entry*(1+dir*tc.Slippage), tc.Stop*(1-dir*tc.Slippage)
		cash := -dir*got.Qty*in - got.Qty*in*tc.FeeRate + dir*got.Qty*out - got.Qty*out*tc.FeeRate
		if risk := tc.Equity * tc.RiskPct / 100; !near(-cash, risk) || !near(got.RiskUsd, risk) || !near(got.Notional, got.Qty*in) {
			t.Errorf("%+v: lost %g of %g with %+v", tc, -cash, risk, got)
		}
		if !(got.Costs > 0 && got.Costs < got.RiskUsd) {
			t.Errorf("costs %+v", got)
		}
	}
}

func TestSizeMarginAndLiquidation(t *testing.T) {
	in := SizeInput{Symbol: "NVDA", Side: "buy", Equity: 10_000, RiskPct: 1, Entry: 200, Stop: 188, Leverage: 20, Isolated: true}
	got, err := Size(in) // $100 over $12 a share: 8.33 shares, $1,667, 5% of it as margin
	if err != nil || !near(got.Notional, 100.0/12*200) || !near(got.Margin, got.Notional/20) || got.Liquidation == nil || !got.Liquidated || !got.Fits {
		t.Fatalf("%+v %v", got, err)
	}
	if !strings.HasPrefix(got.Warning, "At 20× a ") || !strings.HasSuffix(got.Warning, "% fall ends this position. Your stop is 6% away, so it would be liquidated first.") {
		t.Errorf("warning %q", got.Warning)
	}
	in.Isolated = false // the whole account behind it: the stop comes long before
	if got, err = Size(in); err != nil || got.Liquidated || got.Warning != "" {
		t.Errorf("shared margin: %+v %v", got, err)
	}
	in.RiskPct, in.Leverage, in.Stop = 5, 2, 199.5
	if got, err = Size(in); err != nil || got.Fits || !strings.Contains(got.Warning, "of margin at 2×") {
		t.Errorf("more margin than equity: %+v %v", got, err)
	}
	in.Leverage = 0
	if got, err = Size(in); err != nil || got.Fits || got.Liquidation != nil || got.Margin != 0 {
		t.Errorf("no leverage: %+v %v", got, err)
	}
	in.Leverage = 50 // the symbol's own cap is 20
	if got, err = Size(in); err != nil || got.Leverage != 20 {
		t.Errorf("above the cap: %+v %v", got, err)
	}
}

func TestSizeInAnAccount(t *testing.T) {
	book := paper.Portfolio{Cash: 5_000, Equity: 5_000, BuyingPower: 10_000, Positions: []paper.Position{}}
	in := SizeInput{Symbol: "BTC", Side: "buy", Equity: 5_000, RiskPct: 1, Entry: 100_000, Stop: 95_000, Book: &book}
	if got, err := Size(in); err != nil || !got.Fits || got.Leverage != 0 || got.Liquidation != nil {
		t.Errorf("%+v %v", got, err)
	}
	in.Stop = 99_900 // $50 over $100 a coin: half a coin, $50,000
	if got, err := Size(in); err != nil || got.Fits || !strings.Contains(got.Warning, "buying power ($10,000)") {
		t.Errorf("%+v %v", got, err)
	}
}

func TestSizeRefusesNonsense(t *testing.T) {
	good := SizeInput{Symbol: "BTC", Side: "buy", Equity: 1_000, RiskPct: 1, Entry: 100, Stop: 90}
	for name, f := range map[string]func(*SizeInput){
		"symbol": func(in *SizeInput) { in.Symbol = "NOPE" }, "side": func(in *SizeInput) { in.Side = "hold" },
		"no equity": func(in *SizeInput) { in.Equity = 0 }, "NaN equity": func(in *SizeInput) { in.Equity = math.NaN() },
		"no risk": func(in *SizeInput) { in.RiskPct = 0 }, "all and more": func(in *SizeInput) { in.RiskPct = 101 },
		"infinite entry": func(in *SizeInput) { in.Entry = math.Inf(1) }, "stop above a long": func(in *SizeInput) { in.Stop = 110 },
		"stop at the entry": func(in *SizeInput) { in.Stop = 100 }, "stop below a short": func(in *SizeInput) { in.Side = "sell" },
		"negative stop": func(in *SizeInput) { in.Stop = -1 }, "fee": func(in *SizeInput) { in.FeeRate = 0.5 }, "leverage": func(in *SizeInput) { in.Leverage = 500 },
	} {
		in := good
		f(&in)
		var wrong *BadRequest
		if got, err := Size(in); !errors.As(err, &wrong) {
			t.Errorf("%s: %+v %v", name, got, err)
		}
	}
}

func TestStopIdeas(t *testing.T) {
	long, short := StopIdeas("buy", 200, 6.123456), StopIdeas("sell", 200, 6.123456)
	if len(long) != 3 || long[0].Price != 193.88 || long[2].Price != 187.75 || short[1].Price != 209.19 {
		t.Errorf("%+v %+v", long, short)
	}
	if got := StopIdeas("buy", 10, 6); len(got) != 2 { // 10 − 2×6 is no price; 1 rounds to 10 − 9
		t.Errorf("%+v", got)
	}
	if got := StopIdeas("buy", 10, math.NaN()); got == nil || len(got) != 0 {
		t.Errorf("%+v", got)
	}
	for x, want := range map[float64]float64{0.123456: 0.12346, 1.23456: 1.2346, 60_123.456: 60_123.46, 0.00012345678: 0.00012346} {
		if got := tidy(x); !near(got, want) {
			t.Errorf("tidy(%g) = %g", x, got)
		}
	}
}
