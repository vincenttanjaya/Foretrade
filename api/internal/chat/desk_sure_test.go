package chat

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/vincenttanjaya/Foretrade/api/internal/journal"
	"github.com/vincenttanjaya/Foretrade/api/internal/paper"
)

func TestReadHowSure(t *testing.T) {
	e, _, run := deskRun(t)
	qty := .01
	if _, _, err := e.Paper.Order(t.Context(), e.User, paper.OrderRequest{Symbol: "BTC", Side: "buy", Qty: &qty, Sure: new(70)}); err != nil {
		t.Fatal(err)
	}
	if out, err := run("get_journal", `{"view":"trades"}`); err != nil || !strings.Contains(out, `"saidChancePct":70`) {
		t.Errorf("%s %v", out, err)
	}
	if out, err := run("get_journal", `{"view":"stats"}`); err != nil || !strings.Contains(out, `"stillOpen":1`) || !strings.Contains(out, `"tooFew":true`) || strings.Contains(out, "inOneSentence") {
		t.Errorf("%s %v", out, err)
	}
}

func TestViewSure(t *testing.T) {
	low, high := 34.2, 74.2
	row := journal.SureRow{Said: 80, Trades: 20, Worked: 11, Rate: journal.Range{Value: 55, Low: &low, High: &high, N: 20}, Verdict: "over"}
	b, err := json.Marshal(viewSure(journal.Calibration{Trades: 20, Need: 20, Headline: "When you said 80%.", All: &row, Levels: []journal.SureRow{row},
		Score: &journal.SureScore{Brier: .31, Average: .2475, AveragePct: 55, Verdict: "too_few", Need: 50}}))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"worked":11`, `"workedPct":55`, `"alwaysSayingTheirAverage":0.248`, `"verdict":"over"`, `"verdict":"too_few"`} {
		if !strings.Contains(string(b), want) {
			t.Errorf("no %s in %s", want, b)
		}
	}
}
