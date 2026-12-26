package chat

import (
	"context"
	"strings"
	"testing"

	"github.com/vincenttanjaya/Foretrade/api/internal/app/apptest"
	"github.com/vincenttanjaya/Foretrade/api/internal/llm/llmtest"
	"github.com/vincenttanjaya/Foretrade/api/internal/paper"
	"github.com/vincenttanjaya/Foretrade/api/internal/yahoo/yahootest"
)

// The agent hears the rules of the account it is talking about, and proposes
// nothing those rules refuse. A standard account's prompt does not change.
func TestAgentKnowsTheAccountRules(t *testing.T) {
	kia := tool("a", "propose_trade", `{"symbol":"KIA","side":"buy","notional_usd":500,"rationale":"Trend."}`)
	reply := func(t *testing.T) func(llmtest.Request) llmtest.Reply {
		return llmtest.Queue(t, llmtest.Reply{Tools: []llmtest.ToolUse{kia}}, llmtest.Reply{Text: "Done. **View:** neutral."})
	}
	for _, mode := range []string{paper.ModeStandard, paper.ModePerp} {
		t.Run(mode, func(t *testing.T) {
			e := apptest.New(t, Register, apptest.Options{Reply: reply(t)})
			e.Yahoo.Set(yahootest.Daily("000270.KS", "KRW", 98_000, 100_000))
			e.Yahoo.SetFX("KRW", 0.0007)
			if _, err := e.Paper.ResetTo(context.Background(), e.User, mode); err != nil {
				t.Fatal(err)
			}
			cards := cardsOf(parseSSE(t, e.Do("POST", "/api/chat/stream", `{"message":"buy kia?"}`).Body.String()))
			reqs := e.Bedrock.Requests()
			perp := mode == paper.ModePerp
			if strings.Contains(reqs[0].System, "perp exchange rules modelled on PopDEX") != perp {
				t.Errorf("system prompt mentions perp rules: %v", !perp)
			}
			if refused := strings.Contains(reqs[1].Prompt, "KIA has no perpetual here"); refused != perp || perp && len(cards) != 0 {
				t.Errorf("KIA refused %v with cards %+v", refused, cards)
			}
		})
	}
}

// The leverage a user names reaches the card on perp rules, and is dropped where an order can't carry one.
func TestTradeCardKeepsTheNamedLeverage(t *testing.T) {
	nvda := tool("a", "propose_trade", `{"symbol":"NVDA","side":"buy","notional_usd":500,"leverage":10,"rationale":"Trend."}`)
	for _, mode := range []string{paper.ModeStandard, paper.ModePerp} {
		t.Run(mode, func(t *testing.T) {
			e := apptest.New(t, Register, apptest.Options{Reply: llmtest.Queue(t, llmtest.Reply{Tools: []llmtest.ToolUse{nvda}}, llmtest.Reply{Text: "Done. **View:** up."})})
			if _, err := e.Paper.ResetTo(t.Context(), e.User, mode); err != nil {
				t.Fatal(err)
			}
			cards := cardsOf(parseSSE(t, e.Do("POST", "/api/chat/stream", `{"message":"long nvda 10x"}`).Body.String()))
			if len(cards) == 0 || cards[0].Type != "trade_proposal" {
				t.Fatalf("cards %+v", cards)
			}
			got := cards[0].Data["leverage"]
			if want := map[string]any{paper.ModePerp: 10.0}[mode]; got != want {
				t.Errorf("leverage %v, want %v", got, want)
			}
		})
	}
}

func TestResearchKnowsTheAccountRules(t *testing.T) {
	e := apptest.New(t, Register, apptest.Options{Reply: llmtest.Queue(t, llmtest.Reply{Text: "Report. **View:** Neutral."})})
	if _, err := e.Paper.ResetTo(t.Context(), e.User, paper.ModePerp); err != nil {
		t.Fatal(err)
	}
	if _, err := NewResearchRunner(e.Deps).Run(t.Context(), researchRequest(t, e)); err != nil {
		t.Fatal(err)
	}
	if s := e.Bedrock.Requests()[0].System; !strings.Contains(s, "## The owner's paper account") {
		t.Fatalf("system prompt %s", s)
	}
}
