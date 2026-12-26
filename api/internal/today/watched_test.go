package today

import (
	"strings"
	"testing"
	"time"

	"github.com/vincenttanjaya/Foretrade/api/internal/alerts"
	"github.com/vincenttanjaya/Foretrade/api/internal/guardian"
)

func TestWatchItems(t *testing.T) {
	held := func(id, account, symbol string, checks ...string) guardian.Position {
		p := guardian.Position{ID: id, Account: account, Symbol: symbol, Side: "long", Leverage: 20}
		for _, c := range checks {
			p.Notes = append(p.Notes, guardian.Note{Check: c, Text: c + " of " + symbol, About: "why"})
		}
		return p
	}
	quiet := held("q", Real, "META", guardian.Break, guardian.Paid)
	quiet.SnoozedUntil = &at
	got := watchItems([]guardian.Position{
		held("a", Real, "NVDA", guardian.Liquidation, guardian.NoStop, guardian.StopBeyond, guardian.Blind, guardian.Results, guardian.Break), // the others are said elsewhere
		held("b", Real, "TSLA", guardian.Break, guardian.Dear),
		held("c", Paper, "NVDA", guardian.Break),
		quiet,
	})
	if len(got) != 3 {
		t.Fatalf("%+v", got)
	}
	if i := got[0]; i.Kind != "funding" || i.Account != Real || i.Action.To != "/live" || i.Text != "fundingDear of TSLA" {
		t.Errorf("%+v", i)
	}
	if i := got[1]; i.Account != Real || i.Symbol != "" || !strings.HasSuffix(i.Text, "2 leveraged positions: NVDA long 20× and TSLA long 20×.") {
		t.Errorf("%+v", i)
	}
	if i := got[2]; i.Account != Paper || i.Action.To != "/account" || i.Text != "break of NVDA" || i.Key != "watch:break:c" {
		t.Errorf("%+v", i)
	}
}

// What the watch put in the bell is on the page once: as the position stands now.
func TestWatchNotSaidTwice(t *testing.T) {
	list := []alerts.Notification{{ID: "watch_liquidation:1", Kind: "watch_liquidation", Title: "Real: a 2% fall liquidates NVDA long 20×", At: at.Add(-time.Hour)}, {ID: "take_profit:1", Kind: "take_profit", At: at.Add(-time.Hour)}}
	if got := bellItems(list, at, false); len(got) != 1 || got[0].Kind != "take_profit" {
		t.Errorf("%+v", got)
	}
	if got := bellItems(list, at, true); len(got) != 0 {
		t.Errorf("%+v", got)
	}
}
