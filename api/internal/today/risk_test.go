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

// No past day that liquidates it is only good news when the days could be played.
func TestUnplayed(t *testing.T) {
	for _, x := range []struct {
		account, leftOut string
		want             bool
	}{
		{Paper, "", false}, {Paper, "unread", true}, {Paper, "unpriced", true}, {Real, "unread", true},
		{Real, "unpriced", false}, // a symbol Foretrade has no price for: never one, not for now
	} {
		b := stress.Book{Account: x.account, Liquidates: true, Positions: []stress.Position{{Symbol: "NVDA", LeftOut: x.leftOut}}}
		if unplayed(b) != x.want {
			t.Errorf("%+v", x)
		}
		if b.Liquidates = false; unplayed(b) {
			t.Errorf("%+v can't be liquidated", x)
		}
	}
}
