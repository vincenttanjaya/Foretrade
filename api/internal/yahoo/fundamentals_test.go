package yahoo

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"
)

func fixture(t *testing.T, symbol string) []byte {
	t.Helper()
	b, err := os.ReadFile("testdata/fundamentals-" + symbol + ".json")
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func pointAt(points []FundamentalPoint, item string, annual bool, end string) *FundamentalPoint {
	for _, p := range points {
		if p.Item == item && p.Annual == annual && p.End.Format(time.DateOnly) == end {
			return &p
		}
	}
	return nil
}

// Real answers read on 2026-12-25, trimmed of the fields nothing reads: an
// ADR in its home currency per ADS, a half-year reporter, and a filer whose
// newest quarter reached the per-share series before the statements.
func TestParseFundamentalsReal(t *testing.T) {
	for _, c := range []struct {
		symbol, item, end string
		annual            bool
		want              float64
		ccy               string
	}{
		{"TSM", "DilutedEPS", "2025-12-31", true, 327.35, "TWD"}, // per ADS: 5 × the local share's 65.47
		{"TSM", "TotalRevenue", "2026-09-30", false, 1494243284000, "TWD"},
		{"TSM", "OperatingIncome", "2025-12-31", true, 1.9361e12, "TWD"},
		{"MU", "DilutedEPS", "2026-08-31", true, 74.33, "USD"}, // a fiscal year ending in August
		{"MU", "DilutedEPS", "2026-11-30", false, 41.19, "USD"},
		{"9CI.SI", "TotalRevenue", "2025-12-31", true, 2133000000, "SGD"},
		{"9CI.SI", "TotalDebt", "2026-06-30", false, 8177000000, "SGD"},
	} {
		pts, err := parseFundamentals(c.symbol, http.StatusOK, fixture(t, c.symbol))
		if err != nil {
			t.Fatal(c.symbol, err)
		}
		p := pointAt(pts, c.item, c.annual, c.end)
		if p == nil || p.Value < c.want*0.9999 || p.Value > c.want*1.0001 || p.Currency != c.ccy {
			t.Errorf("%s %s %s = %+v, want %v %s", c.symbol, c.item, c.end, p, c.want, c.ccy)
		}
	}
	pts, _ := parseFundamentals("MU", http.StatusOK, fixture(t, "MU"))
	if p := pointAt(pts, "NetIncomeCommonStockholders", false, "2026-11-30"); p != nil {
		t.Errorf("a quarter Yahoo sent no income for: %+v", p)
	}
	pts, _ = parseFundamentals("9CI.SI", http.StatusOK, fixture(t, "9CI.SI"))
	for _, p := range pts {
		if p.Item == "DilutedEPS" && !p.Annual {
			t.Errorf("a half-year reporter has no quarterly EPS: %+v", p)
		}
	}
}

func TestParseFundamentalsNameBeatsCode(t *testing.T) {
	doc := `{"timeseries":{"result":[
		{"meta":{},"EQ4P8_12M":[null,{"asOfDate":"2025-12-31","periodType":"12M","currencyCode":"USD","restatedValue":{"raw":9}},{"asOfDate":"2024-12-31","periodType":"12M","currencyCode":"USD","restatedValue":{"raw":4}}]},
		{"meta":{},"annualDilutedEPS":[{"asOfDate":"2025-12-31","periodType":"12M","currencyCode":"USD","reportedValue":{"raw":5}},{"asOfDate":"bad","reportedValue":{"raw":5}}]},
		{"meta":{},"annualSomethingElse":[{"asOfDate":"2025-12-31","reportedValue":{"raw":5}}]}]}}`
	pts, err := parseFundamentals("X", http.StatusOK, []byte(doc))
	if err != nil || len(pts) != 2 || pts[0].Value != 4 || pts[1].Value != 5 {
		t.Fatalf("%+v %v", pts, err)
	}
}

func TestFundamentalsRefusals(t *testing.T) {
	for _, c := range []struct {
		status   int
		body     string
		notFound bool
		reason   string
	}{
		{401, `{"finance":{"error":{"code":"Unauthorized"}}}`, false, "without a browser session"},
		{404, `{}`, true, "not found"},
		{200, `{"timeseries":{"result":[{"meta":{"type":["annualDilutedEPS"]}}],"error":null}}`, true, "not found"}, // a fund
		{200, `<html>`, false, "unreadable"},
	} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("Cookie") != "" || r.URL.Query().Get("crumb") != "" {
				t.Error("the client must not send a session")
			}
			w.WriteHeader(c.status)
			w.Write([]byte(c.body))
		}))
		_, err := New(Config{Base: srv.URL, Unpaced: true}).Fundamentals(context.Background(), "x")
		srv.Close()
		if err == nil || IsNotFound(err) != c.notFound || !strings.Contains(err.Error(), c.reason) {
			t.Errorf("%d %s: %v", c.status, c.body, err)
		}
	}
}

func TestSplits(t *testing.T) {
	body := `{"chart":{"result":[{"meta":{},"events":{"splits":{"1727395200":{"date":1727395200,"numerator":5.0,"denominator":1.0,"splitRatio":"5:1"},
		"1600000000":{"date":1600000000,"numerator":1,"denominator":10,"splitRatio":"1:10"}}}}],"error":null}}`
	sp, err := parseSplits("6758.T", 200, []byte(body))
	if err != nil || len(sp) != 2 || sp[0].Ratio != 0.1 || sp[1].Ratio != 5 || sp[1].At.Format(time.DateOnly) != "2024-09-27" {
		t.Fatalf("%v %v", sp, err)
	}
	if sp, err := parseSplits("X", 200, []byte(`{"chart":{"result":[{"meta":{}}],"error":null}}`)); err != nil || sp == nil || len(sp) != 0 {
		t.Fatalf("no splits: %v %v", sp, err)
	}
	if _, err := parseSplits("X", 200, []byte(`{"chart":{"result":[{"events":{"splits":{"1":{"date":1,"numerator":5,"denominator":0}}}}]}}`)); err == nil {
		t.Fatal("a split by zero must not be read")
	}
}
