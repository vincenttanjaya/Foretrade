package value

import (
	"context"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/vincenttanjaya/Foretrade/api/internal/app"
	"github.com/vincenttanjaya/Foretrade/api/internal/app/apptest"
	"github.com/vincenttanjaya/Foretrade/api/internal/yahoo"
)

func figureOf(t *testing.T, b Basis, key string) Figure {
	t.Helper()
	f, ok := b.Figure(key)
	if !ok {
		t.Fatalf("no %s in %+v", key, b.Figures)
	}
	return f
}

// What a saved reason keeps and compares: plain figures with their day, what
// the source says today about a past period, and the splits in between.
func TestCompany(t *testing.T) {
	ctx := context.Background()
	e := setup(t, apptest.Options{}, all())
	e.only(t, "PFE MRNA")
	e.Yahoo.SetFundamentals("PFE", asYahoo(0.10)...)
	e.Yahoo.Set(named(bars(date("2026-12-23"), 5, "USD", soldOff), "PFE"))
	e.run(t)
	c, err := e.s.Company(ctx, "pfe")
	if err != nil || c.Symbol != "PFE" || c.Basis.PriceDate != "2026-12-23" || c.Basis.Business.Verdict != pass || len(c.Basis.Trap) == 0 {
		t.Fatalf("%+v %v", c, err)
	}
	for key, to := range map[string]string{FigPrice: "2026-12-23", FigEPS: "2026-09-30", FigRevenue: "2026-09-30", FigMargin: "2025-12-31", FigFCF: "2026-09-30", FigNetDebt: "2026-09-30"} {
		if f := figureOf(t, c.Basis, key); f.Value == nil || f.To != to || f.Text == "" || f.Source == "" || f.Why != "" {
			t.Errorf("%s: %+v", key, f)
		}
	}
	for _, key := range []string{FigEPS, FigRevenue, FigMargin, FigFCF, FigNetDebt} {
		f := figureOf(t, c.Basis, key)
		if v, ok := c.Again(key, f.To); !ok || math.Abs(v-*f.Value) > 1e-9*math.Abs(v) {
			t.Errorf("%s: the same period reads %v (%v), kept %v", key, v, ok, *f.Value)
		}
	}
	if _, ok := c.Again(FigEPS, "2011-12-31"); ok {
		t.Error("a period the source never had")
	}
	if _, ok := c.Again(FigPrice, "2026-12-23"); ok {
		t.Error("a price is not in the accounts")
	}
	if c.Split("2026-12-01") != 1 {
		t.Error("no split")
	}

	// The source corrects a past quarter: the kept period reads another figure now.
	kept := *figureOf(t, c.Basis, FigEPS).Value
	if _, err := e.DB.Exec(ctx, "update value_facts set value = value - 1 where symbol = 'PFE' and concept = 'eps' and period_end = '2026-09-30'"); err != nil {
		t.Fatal(err)
	}
	c, _ = e.s.Company(ctx, "PFE")
	if v, ok := c.Again(FigEPS, "2026-09-30"); !ok || math.Abs(v-(kept-1)) > 1e-9 {
		t.Errorf("corrected: %v %v, kept %v", v, ok, kept)
	}

	// A company that could not be read has every figure, unknown, with the reason.
	c, err = e.s.Company(ctx, "MRNA")
	if err != nil || len(c.Basis.Figures) == 0 {
		t.Fatal(err)
	}
	for _, f := range c.Basis.Figures {
		if f.Value != nil || !strings.Contains(f.Why, "no prices") {
			t.Errorf("%+v", f)
		}
	}
	if _, ok := c.Again(FigEPS, "2026-09-30"); ok {
		t.Error("nothing is known of it")
	}
	if _, err := e.s.Company(ctx, "BTC"); err != app.ErrNotFound {
		t.Error(err)
	}
}

// After a split the per-share figures are in doubt for two weeks: unknown, not a tenth.
func TestCompanySplit(t *testing.T) {
	ctx := context.Background()
	e := setup(t, apptest.Options{}, all())
	e.only(t, "PFE")
	e.Yahoo.SetFundamentals("PFE", asYahoo(0.10)...)
	e.Yahoo.Set(named(bars(date("2026-12-23"), 5, "USD", soldOff), "PFE"))
	e.run(t)
	e.Yahoo.SetSplits("PFE", yahoo.Split{At: date("2026-12-24"), Ratio: 10})
	e.Yahoo.Set(named(bars(date("2026-12-24"), 5, "USD", func(x float64) float64 { return soldOff(x) / 10 }), "PFE"))
	e.s.clock = func() time.Time { return date("2026-12-25") }
	e.run(t)
	c, err := e.s.Company(ctx, "PFE")
	if err != nil || c.Split("2026-12-23") != 10 || c.Split("2026-12-24") != 1 {
		t.Fatalf("%v %v %v", c.Split("2026-12-23"), c.Split("2026-12-24"), err)
	}
	if f := figureOf(t, c.Basis, FigEPS); f.Value != nil || !strings.Contains(f.Why, "split") {
		t.Errorf("%+v", f)
	}
}

func TestSay(t *testing.T) {
	for _, x := range []struct {
		key, unit string
		v         float64
		want      string
	}{{FigPrice, "USD", 104.5, "USD 104.50"}, {FigPrice, "KRW", 1272000, "KRW 1,272,000"}, {FigPrice, "USD", 0.012345, "USD 0.01235"}, {FigPrice, "USD", 0.5, "USD 0.5000"},
		{FigNetDebt, "USD", -3.2e9, "USD 3.2 billion more cash than debt"}, {FigNetDebt, "USD", 3.2e9, "USD 3.2 billion"}, {FigMargin, "%", 21.44, "21%"},
		{FigPE, "x", 14.2, "14.2×"}, {FigEPS, "USD", 6.24, "USD 6.24"}} {
		if got := Say(x.key, x.unit, x.v); got != x.want {
			t.Errorf("%s %v: %q, want %q", x.key, x.v, got, x.want)
		}
	}
}

func TestBankFigures(t *testing.T) {
	for _, f := range figures(&record{Symbol: "JPM", PriceDate: "2026-12-23", Price: 1}, company{Bank: true}, "") {
		if f.Key == FigMargin || f.Key == FigNetDebt || f.Key == FigFCF {
			t.Errorf("%s says nothing about a bank", f.Key)
		}
	}
}
