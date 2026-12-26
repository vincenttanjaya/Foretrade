package today

import (
	"testing"

	"github.com/vincenttanjaya/Foretrade/api/internal/stress"
)

func TestPastItem(t *testing.T) {
	b := stress.Book{ID: "paper", Account: Paper, Label: "Paper account", Liquidates: true,
		Summary: stress.Summary{Past: stress.History{Days: 2500, From: "2016-12-27"}}}
	if _, ok := pastItem(b, false); ok {
		t.Error("an account every past day left alone has a line")
	}
	b.Past.Liquidated, b.Past.Need = 1, 1234.5
	i, ok := pastItem(b, false)
	if !ok || i.Level != Danger || i.Account != Paper || i.Text != "1 past day would have liquidated your paper positions." ||
		i.Detail != "Of the days since 27 Dec 2016. $1,235 more collateral would have outlasted them all." || i.Action.To != "/risk?book=paper" {
		t.Errorf("%+v", i)
	}
	b.Account, b.ID, b.Label, b.Past.Liquidated = Real, "a-1", "Main", 12
	if i, _ = pastItem(b, true); i.Text != "12 past days would have liquidated your real positions." || i.Value != "12 days" ||
		i.Detail != "Of the days since 27 Dec 2016. $1,235 more collateral would have outlasted them all. Account: Main." {
		t.Errorf("%+v", i)
	}
}
