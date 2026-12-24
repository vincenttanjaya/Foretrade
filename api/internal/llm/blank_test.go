package llm_test

import (
	"strings"
	"testing"

	"github.com/vincenttanjaya/Foretrade/api/internal/llm"
	"github.com/vincenttanjaya/Foretrade/api/internal/llm/llmtest"
)

// A model may open a tool turn with an empty or whitespace text block. The
// API refuses such a block in a request, so the replay leaves it out.
func TestReplayDropsBlankText(t *testing.T) {
	rec := &recorder{}
	run := func(name string, c *llm.Client) {
		t.Helper()
		if text, err := c.Agent(t.Context(), llm.AgentRequest{Messages: user("x"), Tools: []llm.Tool{rec.tool("quote", "1")}}, nil); err != nil || text != "Done." {
			t.Fatalf("%s: %q %v", name, text, err)
		}
	}
	f := newFake(t, stream(append([]string{msgStart(),
		blockStart(0, `{"type":"text","text":""}`), blockStop(0),
		blockStart(1, `{"type":"text","text":""}`), blockDelta(1, textDelta("\n\n")), blockStop(1),
		blockStart(2, `{"type":"tool_use","id":"toolu_01","name":"quote","input":{}}`), blockStop(2),
	}, msgEnd("tool_use")...)...), anthText("end_turn", "Done."))
	run("messages", f.client(llm.Settings{Provider: "anthropic", APIKey: "k"}))
	if got := compact(path(f.requests()[1].Body, "messages", 1, "content")); got != `[{"id":"toolu_01","input":{},"name":"quote","type":"tool_use"}]` {
		t.Errorf("messages replay: %s", got)
	}

	c, srv := llmtest.New(t, llmtest.Queue(t, llmtest.Reply{Deltas: []string{"\n\n"}, Tools: []llmtest.ToolUse{{ID: "t1", Name: "quote"}}}, llmtest.Reply{Text: "Done."}))
	run("bedrock", c)
	if body := string(srv.Requests()[1].Body); strings.Contains(body, `"\n\n"`) || !strings.Contains(body, `"toolUseId":"t1"`) {
		t.Errorf("bedrock replay: %s", body)
	}
}
