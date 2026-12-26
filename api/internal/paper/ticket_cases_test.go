package paper

import (
	"encoding/json"
	"math"
	"math/rand/v2"
	"os"
	"testing"
	"time"

	"github.com/vincenttanjaya/Foretrade/api/internal/market"
)

// ticketCases is the table the web ticket's own margin sums are tested against
// (web/src/lib/perpCases.test.ts): this test holds it to Preview, which is
// held to the engine's fills by TestPreviewMatchesTheFill. So the liquidation
// price beside the order button is the one the account gets.
// TICKET_CASES=write rewrites it.
const ticketCases = "../../../web/src/lib/perp-cases.json"

type ticketWant struct {
	Fill        float64  `json:"fill"`
	Qty         float64  `json:"qty"`
	Margin      float64  `json:"margin"`
	Fee         float64  `json:"fee"`
	RatioPct    *float64 `json:"ratioPct"`
	Liquidation *float64 `json:"liquidation"`
	Fits        bool     `json:"fits"`
}

type ticketCase struct {
	Portfolio json.RawMessage `json:"portfolio"`
	Order     struct {
		Symbol   string  `json:"symbol"`
		Side     string  `json:"side"`
		Notional float64 `json:"notional"`
		Price    float64 `json:"price"`
		Leverage int     `json:"leverage"`
	} `json:"order"`
	Want ticketWant `json:"want"`
}

func ticketAnswer(t *testing.T, c ticketCase) ticketWant {
	t.Helper()
	var p Portfolio
	if err := json.Unmarshal(c.Portfolio, &p); err != nil {
		t.Fatal(err)
	}
	o := c.Order
	v, err := p.Preview(PreviewOrder{Symbol: o.Symbol, Side: o.Side, Notional: o.Notional, Price: o.Price, Leverage: &o.Leverage})
	if err != nil {
		t.Fatal(err)
	}
	w := ticketWant{Fill: v.Fill, Qty: v.Position.Qty, Margin: v.Margin, Fee: v.Fee, Fits: v.Fits}
	if v.Position.Perp != nil {
		w.Liquidation = v.Position.Perp.LiquidationPrice
	}
	// The ratio, summed again here: Preview has no field for it.
	equity, maintenance := p.Cash-v.Fee, 0.0
	signed := v.Qty
	if o.Side == "sell" {
		signed = -signed
	}
	equity -= signed * v.Fill
	qty := map[string]float64{o.Symbol: signed}
	mark := map[string]float64{}
	for _, x := range p.Positions {
		qty[x.Symbol] += x.Qty
		mark[x.Symbol] = x.MarkPrice
	}
	mark[o.Symbol] = o.Price
	for s, q := range qty {
		if v.Position.Qty == 0 && s == o.Symbol {
			equity += q * mark[s] // the crumb that is dropped
			continue
		}
		equity += q * mark[s]
		maintenance += perpTermsFor(s).maintenance(math.Abs(q) * mark[s])
	}
	if maintenance > 0 {
		w.RatioPct = new(1000.0)
		if equity > 0 {
			w.RatioPct = new(min(1000, maintenance/equity*100))
		}
	}
	return w
}

func TestTheTicketsMarginSums(t *testing.T) {
	market.RestoreFutures([]market.FuturesContract{
		{Contract: "KOUSDT", Base: "KO", Quote: "USDT", Margin: "USDT", Type: "TRADIFI_PERPETUAL", UnderlyingType: "EQUITY", Status: "TRADING", AsOf: time.Now()}})
	t.Cleanup(func() { market.RestoreFutures(nil) })
	prices := map[string]float64{"BTC": 91_234.5, "NVDA": 187.31, "DOGE": 0.14159, "PLTR": 161.8, "KO": 71.05}
	symbols := []string{"BTC", "NVDA", "DOGE", "PLTR", "KO"}
	if os.Getenv("TICKET_CASES") == "write" {
		r := rand.New(rand.NewPCG(3, 14))
		var file struct {
			Rules map[string]any `json:"rules"`
			Cases []ticketCase   `json:"cases"`
		}
		terms := map[string]perpTerms{}
		for _, s := range symbols {
			terms[s] = perpTermsFor(s)
		}
		file.Rules = map[string]any{"asOf": perpTermsAsOf, "feeRate": PerpFeeRate, "slippage": Slippage, "symbols": terms, "estimates": []string{}}
		for range 40 {
			acct := account{Cash: 100_000, Mode: ModePerp}
			held, marks := map[string]position{}, map[string]float64{}
			for _, i := range r.Perm(len(symbols))[:r.IntN(4)] {
				s := symbols[i]
				mark := prices[s] * (0.95 + 0.1*r.Float64())
				qty := math.Round(5_000*math.Exp(4*r.Float64())/mark*1e4) / 1e4 * float64(1-2*r.IntN(2))
				held[s], marks[s] = position{Qty: qty, AvgPrice: prices[s], Leverage: 1 + r.IntN(perpTermsFor(s).MaxLeverage)}, mark
				acct.Cash -= qty * prices[s]
			}
			raw, err := json.Marshal(buildPortfolio(acct, held, marks, nil))
			if err != nil {
				t.Fatal(err)
			}
			c := ticketCase{Portfolio: raw}
			c.Order.Symbol = symbols[r.IntN(len(symbols))]
			c.Order.Side = []string{"buy", "sell"}[r.IntN(2)]
			c.Order.Notional = math.Round(500*math.Exp(7.5*r.Float64())*100) / 100
			c.Order.Price = prices[c.Order.Symbol]
			c.Order.Leverage = 1 + r.IntN(perpTermsFor(c.Order.Symbol).MaxLeverage)
			c.Want = ticketAnswer(t, c)
			file.Cases = append(file.Cases, c)
		}
		b, err := json.Marshal(file)
		if err == nil {
			err = os.WriteFile(ticketCases, append(b, '\n'), 0o644)
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	raw, err := os.ReadFile(ticketCases)
	if err != nil {
		t.Fatal(err)
	}
	var file struct {
		Rules struct {
			FeeRate, Slippage float64
			Symbols           map[string]perpTerms
		}
		Cases []ticketCase
	}
	if err := json.Unmarshal(raw, &file); err != nil || len(file.Cases) < 40 {
		t.Fatal(err, len(file.Cases))
	}
	if file.Rules.FeeRate != PerpFeeRate || file.Rules.Slippage != Slippage {
		t.Errorf("rules %+v", file.Rules)
	}
	for s, want := range file.Rules.Symbols {
		a, _ := json.Marshal(want)
		if b, _ := json.Marshal(perpTermsFor(s)); string(a) != string(b) {
			t.Errorf("%s: the table has other terms; write it again\n%s\n%s", s, a, b)
		}
	}
	same := func(a, b *float64) bool {
		return (a == nil) == (b == nil) && (a == nil || math.Abs(*a-*b) <= 1e-9*max(1, math.Abs(*b)))
	}
	for i, c := range file.Cases {
		got := ticketAnswer(t, c)
		if w := c.Want; got.Fits != w.Fits || !same(got.RatioPct, w.RatioPct) || !same(got.Liquidation, w.Liquidation) ||
			!same(&got.Qty, &w.Qty) || !same(&got.Margin, &w.Margin) || !same(&got.Fee, &w.Fee) || !same(&got.Fill, &w.Fill) {
			t.Errorf("case %d: %+v, the table says %+v", i, got, w)
		}
	}
}
