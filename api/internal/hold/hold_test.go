package hold

import (
	"context"
	"errors"
	"fmt"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/vincenttanjaya/Foretrade/api/internal/app"
	"github.com/vincenttanjaya/Foretrade/api/internal/app/apptest"
	"github.com/vincenttanjaya/Foretrade/api/internal/market"
	"github.com/vincenttanjaya/Foretrade/api/internal/market/markettest"
	"github.com/vincenttanjaya/Foretrade/api/internal/paper"
	"github.com/vincenttanjaya/Foretrade/api/internal/yahoo/yahootest"
)

// swings is years of weekday closes that fall 30% and come back, again and again.
func swings(n int) []float64 {
	out := make([]float64, n)
	for i := range out {
		out[i] = 100 * math.Exp(0.0001*float64(i)) * (0.85 + 0.15*math.Cos(float64(i)/25) + 0.01*math.Sin(float64(i)*1.7))
	}
	return out
}

func deps(t *testing.T) (*app.Deps, *yahootest.Fake, *markettest.Binance) {
	t.Helper()
	bin := markettest.New(t)
	m := market.NewClient(bin.URL)
	m.HyperliquidBase, m.PopdexBase = bin.URL, bin.URL
	yh := yahootest.New()
	m.Yahoo = yh
	c := yahootest.Daily("ADBE", "USD", swings(1500)...)
	yh.Set(c)
	yh.Set(yahootest.Daily("AAPL", "USD", swings(1500)...))
	return &app.Deps{Market: m, Yahoo: yh}, yh, bin
}

func TestPlan(t *testing.T) {
	d, _, _ := deps(t)
	s := New(d)
	ctx := context.Background()
	p, err := s.Plan(ctx, Ask{Symbol: "adbe", Money: 1000}, Terms{})
	if err != nil {
		t.Fatal(err)
	}
	if p.Symbol != "ADBE" || p.Tradable || p.TermsListed || p.Days != 60 || p.Setup.Leverage != 20 || !p.Funding.Assumed || !p.History.Nights || p.PriceLive {
		t.Errorf("defaults: %+v", p.Survival)
	}
	near(t, "exposure of $1,000 at 20×", p.Setup.Exposure, 20000)
	near(t, "effective", p.Setup.Effective, 20)
	if p.Setup.More == nil || p.Setup.More.Rung.LiquidatedPct > 5 || p.Setup.Now.LiquidatedPct < 50 {
		t.Errorf("setup %+v, more %+v", p.Setup, p.Setup.More)
	}
	// Funding at PopDEX's base rate, 0.005% per 8 hours, for 60 days on $20,000: 0.9% = $180; fees twice 0.032%: $12.80.
	near(t, "funding", p.Cost.Average, 180)
	near(t, "fees", p.Cost.Fees, 12.8)
	near(t, "break-even", p.Cost.BreakEvenPct, 0.964)
	if last := p.Cost.OfMargin[len(p.Cost.OfMargin)-1]; last.Leverage != 20 || math.Abs(last.AveragePct-19.28) > 1e-9 {
		t.Errorf("cost at 20×: %+v, want 19.28%% of the margin", last)
	}

	by := map[string]Option{}
	for _, o := range p.Options {
		by[o.Key] = o
		if o.Money != 1000 || o.Past.WorstUSD < -1000 || o.Past.N != by["all_in"].Past.N {
			t.Errorf("%s loses more than the money behind it: %+v", o.Key, o)
		}
	}
	if len(by) != 5 {
		t.Fatalf("%d options, want 5: a setup that is all of the money is not listed twice", len(by))
	}
	near(t, "the all-in plan is the setup", by["all_in"].Past.SurvivedPct, 100-p.Setup.Now.LiquidatedPct)
	if x := by["lower"]; x.Past.SurvivedPct < 95 || x.Effective > p.Collateral[1].Leverage*1.0001 {
		t.Errorf("lower: %+v", x)
	}
	if x := by["staged"]; x.Past.SurvivedPct < by["lower"].Past.SurvivedPct || len(x.Levels) != 4 || x.Levels[0].Price != p.Price || x.Levels[3].Price <= p.Wrong {
		t.Errorf("staged: %+v", x)
	}
	if x := by["stop"]; x.Stop == nil || *x.Liquidation >= *x.Stop || *x.Stop >= p.Price || *x.StopLossUSD > 1000 || *x.StopLossUSD <= 0 || !p.WrongAssumed {
		t.Errorf("stop: %+v", x)
	}
	if x := by["one"]; x.Liquidation != nil || x.Notional != 1000 || x.Past.SurvivedPct != 100 {
		t.Errorf("one: %+v", x)
	}
	if by["one"].AtTarget != nil {
		t.Error("a result at the target without a target")
	}
	if len(p.Answer) != 3 || !strings.HasPrefix(p.Answer[0], "At 20× isolated, ") || !strings.Contains(p.Answer[1], "more behind it (effective ") {
		t.Errorf("answer: %q", p.Answer)
	}
}

func TestPlanSetups(t *testing.T) {
	d, _, _ := deps(t)
	s := New(d)
	ask := func(a Ask) Plan {
		t.Helper()
		a.Symbol = "ADBE"
		p, err := s.Plan(context.Background(), a, Terms{})
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	// 20× set on $20,000 with $5,000 in the account.
	iso := ask(Ask{Money: 5000, Exposure: 20000, Leverage: 20})
	near(t, "isolated behind", iso.Setup.Behind, 1000)
	near(t, "isolated effective", iso.Setup.Effective, 20)
	near(t, "spare", iso.Setup.More.Extra, 4000)
	near(t, "with the spare", iso.Setup.More.Effective, 4)
	cross := ask(Ask{Money: 5000, Exposure: 20000, Leverage: 20, Mode: "cross"})
	near(t, "cross effective", cross.Setup.Effective, 4)
	near(t, "cross is isolated with the spare added", cross.Setup.Now.LiquidatedPct, iso.Setup.More.Rung.LiquidatedPct)
	if iso.Options[1].Key != "yours" || iso.Options[1].Money != 1000 || cross.Options[1].Money != 5000 {
		t.Errorf("yours: %+v and %+v", iso.Options[1], cross.Options[1])
	}

	// The thesis: +20% on $20,000 is $4,000, less funding on the opening value and both fees.
	price := cross.Price
	hit := ask(Ask{Money: 5000, Exposure: 20000, Leverage: 20, Mode: "cross", Target: price * 1.2, Wrong: price * 0.8})
	yours := hit.Options[1]
	near(t, "at the target", *yours.AtTarget, 4000-180-20000*0.00032-24000*0.00032)
	near(t, "twice as long", *yours.TwiceAsLong, *yours.AtTarget-180)
	for _, o := range hit.Options {
		if o.Key == "staged" && !(*o.AtTargetFull > *o.AtTarget && o.TwiceAsLongFull != nil) {
			t.Errorf("staged: all steps %v, first only %v", o.AtTargetFull, *o.AtTarget)
		}
		if o.Key == "stop" {
			near(t, "stop", *o.Stop, price*0.8)
		}
	}

	// A short pays no funding here, it receives it; its liquidation is above.
	short := ask(Ask{Side: "short", Money: 1000, Leverage: 10, Target: price * 0.8})
	if short.Cost.Average >= 0 || *short.Options[0].Liquidation <= price || short.Wrong <= price || *short.Options[0].AtTarget <= 0 {
		t.Errorf("short: %+v", short.Options[0])
	}

	// Other terms, other answers: a venue that asks 10% liquidates sooner.
	strict := Terms{Venue: "Strict", MaxLeverage: 5, Tiers: []paper.PerpTier{{UpTo: 1e9, MaxLeverage: 5, MaintenanceRate: 0.1}}}
	p, err := s.Plan(context.Background(), Ask{Symbol: "ADBE", Leverage: 20}, strict)
	if err != nil || p.Setup.Leverage != 5 || p.Terms.Venue != "Strict" {
		t.Fatalf("another venue: %+v, %v", p.Setup, err)
	}
	at := func(g Group, l float64) float64 {
		for _, r := range g.Rungs {
			if r.Leverage == l {
				return r.LiquidatedPct
			}
		}
		return math.NaN()
	}
	if at(p.All, 5) <= at(iso.All, 5) {
		t.Errorf("5× at 10%% maintenance liquidates %v%%, at 3%% %v%%", at(p.All, 5), at(iso.All, 5))
	}
}

func TestSources(t *testing.T) {
	d, yh, bin := deps(t)
	s := New(d)
	ctx := context.Background()
	now := markettest.End
	s.now = func() time.Time { return now }
	bin.SetFunding("popdex:AAPLUSDT", func(time.Time) (float64, bool) { return 0.00002, true })

	x, err := s.Survival(ctx, "AAPL", "long", 30, Terms{})
	if err != nil {
		t.Fatal(err)
	}
	if !x.Tradable || !x.PriceLive || x.Terms.Contract != "AAPLUSDT" || x.Funding.Source != "PopDEX" || x.Funding.Assumed || x.Funding.Hours < 700 || math.Abs(x.Funding.AvgPct-0.002) > 1e-9 {
		t.Errorf("AAPL: %+v %+v", x.Terms, x.Funding)
	}
	reads := yh.Calls("AAPL")
	if _, err := s.Survival(ctx, "aapl", "short", 90, Terms{}); err != nil || yh.Calls("AAPL") != reads {
		t.Errorf("a second question read Yahoo again: %d then %d, %v", reads, yh.Calls("AAPL"), err)
	}

	// A coin has no listing: the venue's own bars, traded around the clock.
	if x, err := s.Survival(ctx, "BTC", "", 30, Terms{}); err != nil || x.History.Nights || x.Terms.MaxLeverage != 100 || x.All.N == 0 {
		t.Errorf("BTC: %+v, %v", x.History, err)
	}
	// Too short a history is an answer, not an error.
	yh.Set(yahootest.Daily("NEWCO", "USD", swings(15)...))
	p, err := s.Plan(ctx, Ask{Symbol: "NEWCO"}, Terms{})
	if err != nil || p.All.N != 0 || len(p.Options) != 0 || len(p.Answer) != 1 || !strings.Contains(p.Answer[0], "too few") {
		t.Errorf("a new listing: %+v, %v", p.Answer, err)
	}
	// A won listing is read in dollars; without the rates, in won and says so.
	yh.Set(yahootest.Daily("005930.KS", "KRW", swings(1000)...))
	if x, err := s.Survival(ctx, "SMSN", "", 30, Terms{}); err != nil || x.History.Currency != "KRW" || !strings.Contains(x.History.Source, "FX history unavailable") {
		t.Errorf("SMSN without FX: %+v, %v", x.History, err)
	}

	for symbol, status := range map[string]int{"NOPE": 400, "../etc": 400, "EURUSD=X": 400, "": 400, "DOWN": 502} {
		yh.SetErr("DOWN", yahootest.Down)
		_, err := s.Survival(ctx, symbol, "", 30, Terms{})
		w := httptest.NewRecorder()
		app.WriteError(w, err)
		if w.Code != status {
			t.Errorf("%q: %d (%v), want %d", symbol, w.Code, err, status)
		}
	}
	// Stocks outside the market list spend a shared budget: it has a bound, and an hour later a new one.
	s.others = maxOthers
	if _, err := s.Survival(ctx, "ADBE", "", 30, Terms{}); !errors.Is(err, market.ErrUpstream) {
		t.Errorf("past the bound: %v", err)
	}
	now = now.Add(2 * time.Hour)
	if _, err := s.Survival(ctx, "ADBE", "", 30, Terms{}); err != nil {
		t.Errorf("the next hour: %v", err)
	}
}

// Without a live price and without the exchange rate there is only a close in won: never shown as dollars.
func TestNoWonAsDollars(t *testing.T) {
	d, yh, bin := deps(t)
	yh.Set(yahootest.Daily("005930.KS", "KRW", swings(1000)...))
	bin.Down("xyz", true)
	bin.Down("", true)
	if x, err := New(d).Survival(context.Background(), "SMSN", "", 30, Terms{}); !errors.Is(err, market.ErrUpstream) {
		t.Errorf("a price of %v, %v", x.Price, err)
	}
}

func TestFundingUnavailable(t *testing.T) {
	d, _, bin := deps(t)
	bin.Down("funding", true)
	x, err := New(d).Survival(context.Background(), "AAPL", "", 30, Terms{})
	if err != nil || !x.Funding.Assumed || x.All.N == 0 {
		t.Errorf("without funding: %+v, %v", x.Funding, err)
	}
}

func TestKeepIsBounded(t *testing.T) {
	d, _, _ := deps(t)
	s := New(d)
	for i := range 10 {
		keep(s, s.rates, string(rune('a'+i)), rates{}, time.Duration(i+1)*time.Hour, 4)
	}
	if len(s.rates) != 4 {
		t.Errorf("%d entries, want 4", len(s.rates))
	}
	if _, ok := s.rates["a"]; ok {
		t.Error("the entry that ends first was kept")
	}
}

func TestHandlers(t *testing.T) {
	e := apptest.New(t, func(mux *http.ServeMux, d *app.Deps) { Register(mux, d, New(d)) }, apptest.Options{})
	e.Yahoo.Set(yahootest.Daily("ADBE", "USD", swings(1500)...))
	if w := e.DoAs(nil, "GET", "/api/hold/plan?symbol=ADBE", nil); w.Code != 401 {
		t.Errorf("signed out: %d", w.Code)
	}
	w := e.Do("GET", "/api/hold/survival?symbol=ADBE&days=30&down=15", nil)
	if x := apptest.JSON[Survival](t, w); w.Code != 200 || x.DownPct != 15 || x.All.N == 0 || len(x.All.Rungs) == 0 || len(x.Notes) == 0 {
		t.Errorf("survival: %d %s", w.Code, w.Body)
	}
	w = e.Do("GET", "/api/hold/plan?symbol=ADBE&days=30&money=2000&exposure=10000&leverage=10&mode=cross&steps=3", nil)
	if p := apptest.JSON[Plan](t, w); w.Code != 200 || p.Setup.Effective != 5 || len(p.Options) != 6 || p.Symbol != "ADBE" {
		t.Errorf("plan: %d %s", w.Code, w.Body)
	}
	price := apptest.JSON[Survival](t, e.Do("GET", "/api/hold/survival?symbol=ADBE", nil)).Price
	for query, says := range map[string]string{
		"symbol=ADBE&days=0.5":              "days must be a whole number.",
		"symbol=ADBE&days=400":              "days must be from 1 to 365.",
		"symbol=ADBE&days=x":                "days must be a number.",
		"symbol=ADBE&money=NaN":             "money must be a number.",
		"symbol=ADBE&money=-5":              "money must be",
		"symbol=ADBE&leverage=999":          "leverage must be",
		"symbol=ADBE&side=up":               "side must be long or short.",
		"symbol=ADBE&mode=hedge":            "mode must be isolated or cross.",
		"symbol=ADBE&steps=50":              "steps must be",
		"symbol=ADBE&down=99":               "down must be",
		"symbol=ADBE&target=1":              "must be above",
		"symbol=ADBE&wrong=1e9":             "must be below",
		"symbol=ADBE&target=-1":             "must be prices",
		"symbol=ADBE&exposure=50000":        "needs $2,500 of margin, more than the $1,000",
		"symbol=ADBE&side=short&target=1e9": "must be below",
		"symbol=":                           "Unknown symbol.",
	} {
		w := e.Do("GET", "/api/hold/plan?"+query, nil)
		if msg := apptest.JSON[struct{ Error struct{ Message string } }](t, w).Error.Message; w.Code != 400 || !strings.Contains(msg, says) {
			t.Errorf("%s: %d %q, want 400 with %q", query, w.Code, msg, says)
		}
	}
	if w := e.Do("GET", fmt.Sprintf("/api/hold/plan?symbol=ADBE&target=%v", price), nil); w.Code != 400 {
		t.Errorf("a target at today's price: %d", w.Code)
	}
}
