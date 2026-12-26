package llm_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/vincenttanjaya/Foretrade/api/internal/llm"
	"github.com/vincenttanjaya/Foretrade/api/internal/llm/llmtest"
)

// A refusal is never an empty success: the words the model gave are the
// answer, and a filtered reply without any is an error on every wire.
func TestRefusals(t *testing.T) {
	filtered := stream(chunk(`{"role":"assistant","content":""}`, ""), chunk(`{}`, "content_filter"))
	said := stream(chunk(`{"role":"assistant","content":null,"refusal":""}`, ""), chunk(`{"refusal":"I can't "}`, ""), chunk(`{"refusal":"help with that."}`, ""), chunk(`{}`, "stop"))
	chat := newFake(t, filtered, filtered, said).client(llm.Settings{Provider: "groq", Model: "m", APIKey: "k"})
	responses := newFake(t, stream(created(), rev("response.refusal.delta", `"output_index":0,"content_index":0,"delta":"I can't "`),
		rev("response.refusal.delta", `"output_index":0,"content_index":0,"delta":"help with that."`),
		rev("response.refusal.done", `"output_index":0,"content_index":0,"refusal":"I can't help with that."`),
		itemDone(0, `{"id":"msg_1","type":"message","status":"completed","role":"assistant","content":[{"type":"refusal","refusal":"I can't help with that."}]}`),
		completed())).client(llm.Settings{Provider: "openai", Model: "m", APIKey: "k"})
	var replies []llmtest.Reply
	stops := []string{"content_filtered", "guardrail_intervened", "malformed_model_output", "malformed_tool_use"}
	for _, stop := range stops {
		replies = append(replies, llmtest.Reply{Stop: stop}, llmtest.Reply{Stop: stop})
	}
	bedrock, _ := llmtest.New(t, llmtest.Queue(t, append(replies, llmtest.Reply{Text: "Blocked by policy.", Stop: "guardrail_intervened"})...))

	run := func(c *llm.Client) (string, string, error) {
		var deltas strings.Builder
		text, err := c.Agent(t.Context(), llm.AgentRequest{Messages: user("x")}, func(e llm.Event) error {
			deltas.WriteString(e.Text)
			return nil
		})
		return text, deltas.String(), err
	}
	refused := func(name string, c *llm.Client) {
		t.Helper()
		if text, _, err := run(c); !errors.Is(err, llm.ErrUpstream) {
			t.Errorf("%s, agent: %q %v", name, text, err)
		}
		if text, err := c.Complete(t.Context(), "", "x", ""); !errors.Is(err, llm.ErrUpstream) {
			t.Errorf("%s, complete: %q %v", name, text, err)
		}
	}
	refused("chat content_filter", chat)
	for _, stop := range stops {
		refused("bedrock "+stop, bedrock)
	}
	for name, tc := range map[string]struct {
		c    *llm.Client
		want string
	}{
		"chat":      {chat, "I can't help with that."},
		"responses": {responses, "I can't help with that."},
		"bedrock":   {bedrock, "Blocked by policy."},
	} {
		if text, deltas, err := run(tc.c); err != nil || text != tc.want || deltas != tc.want {
			t.Errorf("%s: text %q, deltas %q, %v", name, text, deltas, err)
		}
	}
}
