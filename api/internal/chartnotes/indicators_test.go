package chartnotes

import (
	"encoding/json"
	"math"
	"os"
	"testing"

	"github.com/vincenttanjaya/Foretrade/api/internal/market"
)

// casesFile is the table the web chart's own indicators are tested against
// (web/src/pages/trade/chart/indicators.test.ts): this test holds it to the Go
// ones, so a line on the chart is the number the strategies and alerts use.
// CHART_CASES=write rewrites the wanted values from the bars.
const casesFile = "../../../web/src/pages/trade/chart/indicator-cases.json"

func TestChartIndicatorsMatch(t *testing.T) {
	raw, err := os.ReadFile(casesFile)
	if err != nil {
		t.Fatal(err)
	}
	var file struct {
		Bars []market.Candle       `json:"bars"`
		Want map[string][]*float64 `json:"want"`
	}
	if err := json.Unmarshal(raw, &file); err != nil || len(file.Bars) < 40 {
		t.Fatalf("%v (%d bars)", err, len(file.Bars))
	}
	c := market.Closes(file.Bars)
	upper, mid, lower := market.Bollinger(c, 20, 2)
	macd, signal := market.MACD(c, 12, 26, 9)
	got := map[string][]float64{"sma5": market.SMA(c, 5), "ema10": market.EMA(c, 10), "rsi14": market.RSI(c, 14), "atr14": market.ATR(file.Bars, 14),
		"bollUpper": upper, "bollMid": mid, "bollLower": lower, "macd": macd, "macdSignal": signal}
	if os.Getenv("CHART_CASES") == "write" {
		file.Want = map[string][]*float64{}
		for name, v := range got {
			for _, x := range v {
				var p *float64
				if !math.IsNaN(x) {
					p = new(math.Round(x*1e8) / 1e8)
				}
				file.Want[name] = append(file.Want[name], p)
			}
		}
		b, err := json.Marshal(file)
		if err == nil {
			err = os.WriteFile(casesFile, append(b, '\n'), 0o644)
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	if len(file.Want) != len(got) {
		t.Fatalf("%d series, want %d", len(file.Want), len(got))
	}
	for name, v := range got {
		want := file.Want[name]
		if len(want) != len(v) {
			t.Fatalf("%s: %d values, want %d", name, len(want), len(v))
		}
		for i, x := range v {
			if (want[i] == nil) != math.IsNaN(x) || want[i] != nil && math.Abs(*want[i]-x) > 1e-7 {
				t.Errorf("%s[%d] = %v, table says %v", name, i, x, want[i])
			}
		}
	}
}
