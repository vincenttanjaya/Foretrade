package llm

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	awsconfig "github.com/aws/aws-sdk-go-v2/config"
)

// Settings choose the provider behind a Client. The zero value is "AI off".
type Settings struct {
	Provider        string      // a Providers id ("openai", "anthropic", "ollama", …); "" is off
	Model           string      // provider model id; "" → the preset's default, if it has one
	BaseURL         string      // "" → the preset's default base URL (bedrock: the endpoint override)
	APIKey          string      // never log; optional for local servers (ollama, lmstudio, custom)
	SmallModel      string      // the model for short routine jobs (Small); "" → Model
	Effort          string      // "" → the preset's default | "on" | "off": send the reasoning effort or not | "low" … "xhigh": this one on every call
	AWSRegion       string      // bedrock
	KnowledgeCutoff time.Time   // zero → DefaultKnowledgeCutoff
	ChatGPT         TokenSource // chatgpt: the signed-in plan's access tokens
	Codex           CodexCLI    // codex: the command-line tool on this server
}

// TokenSource hands out ChatGPT access tokens; the settings layer owns storage and refresh.
type TokenSource interface {
	Token(ctx context.Context) (string, error)   // a valid access token, refreshed when near expiry
	Refresh(ctx context.Context) (string, error) // force a refresh (after a 401), then the new token
}

// ProviderInfo is one preset the admin console offers.
type ProviderInfo struct {
	ID             string `json:"id"`
	Label          string `json:"label"`
	Wire           string `json:"wire"` // chat | messages | responses | converse | codex
	DefaultBaseURL string `json:"defaultBaseUrl"`
	DefaultModel   string `json:"defaultModel"`
	KeyEnv         string `json:"keyEnv,omitempty"` // vendor env fallback for AI_API_KEY
	NeedsKey       bool   `json:"needsKey"`
	EffortDefault  bool   `json:"effortDefault"`
	KeyURL         string `json:"keyUrl,omitempty"`        // where to get a key
	ModelOptional  bool   `json:"modelOptional,omitempty"` // no model set is the provider's own default
	OwnerOnly      bool   `json:"ownerOnly,omitempty"`     // one person's sign-in: only admins may use AI
	Note           string `json:"note,omitempty"`
}

// ModelInfo is one entry of a provider's model list.
type ModelInfo struct {
	ID      string   `json:"id"`
	Label   string   `json:"label"`
	Efforts []string `json:"efforts,omitempty"` // the reasoning efforts it takes, when the provider says
}

// ValidEffort reports whether e is a value of Settings.Effort.
func ValidEffort(e string) bool {
	return slices.Contains([]string{"", "on", "off", "low", "medium", "high", "xhigh"}, e)
}

// EffortValues names them for a message.
const EffortValues = `"", "on", "off", "low", "medium", "high" or "xhigh"`

// DefaultKnowledgeCutoff applies when Settings.KnowledgeCutoff is zero.
var DefaultKnowledgeCutoff = time.Date(2026, 6, 30, 0, 0, 0, 0, time.UTC)

// ErrNotConfigured is every call's error while no provider is set.
var ErrNotConfigured = fmt.Errorf("%w: no AI provider configured", ErrUpstream)

const (
	wireChat      = "chat"
	wireMessages  = "messages"
	wireResponses = "responses"
	wireConverse  = "converse"
	wireCodex     = "codex"
)

// Providers is the preset catalogue. A default model is set only where its id
// is a stable alias; elsewhere the admin picks one from the provider's list.
var Providers = []ProviderInfo{
	{ID: "openai", Label: "OpenAI (API key)", Wire: wireResponses, DefaultBaseURL: "https://api.openai.com/v1",
		KeyEnv: "OPENAI_API_KEY", NeedsKey: true, EffortDefault: true, KeyURL: "https://platform.openai.com/api-keys"},
	{ID: "chatgpt", Label: "ChatGPT plan (sign in with ChatGPT)", Wire: wireResponses, DefaultBaseURL: "https://api.openai.com/v1",
		EffortDefault: true, OwnerOnly: true, Note: "Uses the signed-in person's ChatGPT plan. A plan belongs to one person, so Foretrade " +
			"switches to owner-only mode: only admins can use AI features. Use an API key to share AI with other users."},
	{ID: "codex", Label: "Codex CLI (codex login on the server)", Wire: wireCodex, EffortDefault: true, ModelOptional: true, OwnerOnly: true,
		Note: "Uses the Codex command-line tool on the server with the account it is signed in to, as a model only: its own shell, " +
			"file and web tools are off. The sign-in belongs to one person, so Foretrade switches to owner-only mode: only admins " +
			"can use AI features. Use an API key to share AI with other users."},
	{ID: "anthropic", Label: "Anthropic Claude (API key)", Wire: wireMessages, DefaultBaseURL: "https://api.anthropic.com",
		DefaultModel: "claude-sonnet-5-5", KeyEnv: "ANTHROPIC_API_KEY", NeedsKey: true, EffortDefault: true,
		KeyURL: "https://console.anthropic.com/settings/keys"},
	{ID: "bedrock", Label: "Amazon Bedrock (AWS credentials)", Wire: wireConverse, DefaultModel: "global.anthropic.claude-sonnet-5-5",
		EffortDefault: true, Note: "Uses the AWS credentials of the server (environment, profile or instance role) " +
			"and the region below. With the default effort setting, only Claude Sonnet 5.5 gets an effort level."},
	{ID: "openrouter", Label: "OpenRouter (many models, one key)", Wire: wireChat, DefaultBaseURL: "https://openrouter.ai/api/v1",
		KeyEnv: "OPENROUTER_API_KEY", NeedsKey: true, EffortDefault: true, KeyURL: "https://openrouter.ai/settings/keys"},
	{ID: "gemini", Label: "Google Gemini (API key)", Wire: wireChat, DefaultBaseURL: "https://generativelanguage.googleapis.com/v1beta/openai",
		KeyEnv: "GEMINI_API_KEY", NeedsKey: true, EffortDefault: true, KeyURL: "https://aistudio.google.com/apikey"},
	{ID: "groq", Label: "Groq", Wire: wireChat, DefaultBaseURL: "https://api.groq.com/openai/v1",
		KeyEnv: "GROQ_API_KEY", NeedsKey: true, KeyURL: "https://console.groq.com/keys"},
	{ID: "deepseek", Label: "DeepSeek", Wire: wireChat, DefaultBaseURL: "https://api.deepseek.com", DefaultModel: "deepseek-flash",
		KeyEnv: "DEEPSEEK_API_KEY", NeedsKey: true, KeyURL: "https://platform.deepseek.com/api_keys"},
	{ID: "xai", Label: "xAI Grok", Wire: wireChat, DefaultBaseURL: "https://api.x.ai/v1",
		KeyEnv: "XAI_API_KEY", NeedsKey: true, KeyURL: "https://console.x.ai"},
	{ID: "mistral", Label: "Mistral AI", Wire: wireChat, DefaultBaseURL: "https://api.mistral.ai/v1", DefaultModel: "mistral-large-latest",
		KeyEnv: "MISTRAL_API_KEY", NeedsKey: true, KeyURL: "https://console.mistral.ai/api-keys"},
	{ID: "ollama", Label: "Ollama (local models)", Wire: wireChat, DefaultBaseURL: "http://host.docker.internal:11434/v1",
		Note: "Runs models on this computer. From Docker the default URL reaches the host through host.docker.internal; " +
			"without Docker use http://localhost:11434/v1. On Linux, start Ollama with OLLAMA_HOST=0.0.0.0 so the container " +
			"can reach it. Pick a model that supports tool calling."},
	{ID: "lmstudio", Label: "LM Studio (local models)", Wire: wireChat, DefaultBaseURL: "http://host.docker.internal:1234/v1",
		Note: "Runs models on this computer: start the server in LM Studio's Developer tab. From Docker the default URL " +
			"reaches the host through host.docker.internal; without Docker use http://localhost:1234/v1. On Linux, turn on " +
			"\"Serve on Local Network\" so the container can reach it. Pick a model that supports tool calling."},
	{ID: "custom", Label: "Other OpenAI-compatible server", Wire: wireChat,
		Note: "Any server that speaks the OpenAI Chat Completions API (vLLM, llama.cpp, LiteLLM, …). Enter its base URL, usually ending in /v1."},
}

// ProviderByID finds a preset.
func ProviderByID(id string) (ProviderInfo, bool) {
	i := slices.IndexFunc(Providers, func(p ProviderInfo) bool { return p.ID == id })
	if i < 0 {
		return ProviderInfo{}, false
	}
	return Providers[i], true
}

// NewFromSettings builds a client for s; invalid settings are an error.
func NewFromSettings(s Settings) (*Client, error) {
	c := &Client{}
	return c, c.Configure(s)
}

// Configure validates s and swaps the provider atomically; on error the old one
// stays. In-flight calls finish on the provider they started with.
func (c *Client) Configure(s Settings) error {
	if s.Provider == "" {
		c.cur.Store(nil)
		return nil
	}
	a, err := build(s)
	if err != nil {
		return err
	}
	if p, _ := ProviderByID(a.id); a.model == "" && !p.ModelOptional {
		return fmt.Errorf("choose a model for %s", p.Label)
	}
	c.cur.Store(a)
	return nil
}

// build validates s and makes its provider; the model may still be empty.
func build(s Settings) (*active, error) {
	p, ok := ProviderByID(s.Provider)
	if !ok {
		return nil, fmt.Errorf("unknown AI provider %q", s.Provider)
	}
	s.Model, s.BaseURL, s.APIKey = strings.TrimSpace(s.Model), strings.TrimSpace(s.BaseURL), strings.TrimSpace(s.APIKey) // pasted values
	s.SmallModel = strings.TrimSpace(s.SmallModel)
	a := &active{id: p.ID, s: s, model: s.Model, effort: p.EffortDefault}
	if s.SmallModel != "" && s.SmallModel != s.Model {
		small := s
		small.Model, small.SmallModel = s.SmallModel, ""
		var err error
		if a.small, err = build(small); err != nil {
			return nil, err
		}
	}
	if a.model == "" {
		a.model = p.DefaultModel
	}
	switch s.Effort {
	case "on":
		a.effort = true
	case "off":
		a.effort = false
	case "":
		if p.Wire == wireConverse {
			a.effort = sonnetEffort(a.model) // today's gate: other Bedrock models reject the field
		}
	default:
		if !ValidEffort(s.Effort) {
			return nil, fmt.Errorf("effort must be %s, not %q", EffortValues, s.Effort)
		}
		a.effort, a.fixed = true, Effort(s.Effort)
	}
	if p.Wire == wireConverse {
		var opts []func(*awsconfig.LoadOptions) error
		if s.AWSRegion != "" {
			opts = append(opts, awsconfig.WithRegion(s.AWSRegion))
		}
		cfg, err := awsconfig.LoadDefaultConfig(context.Background(), opts...)
		if err != nil {
			return nil, fmt.Errorf("AWS configuration: %w", err)
		}
		if s.BaseURL != "" {
			cfg.BaseEndpoint = aws.String(s.BaseURL)
		}
		a.b = newConverse(cfg, a.model)
		return a, nil
	}
	if p.Wire == wireCodex {
		a.b = &codexWire{cli: s.Codex, model: a.model}
		return a, nil
	}

	base := strings.TrimRight(s.BaseURL, "/")
	if base == "" {
		base = p.DefaultBaseURL
	}
	if base == "" {
		return nil, errors.New("enter the server's base URL")
	}
	if u, err := url.Parse(base); err != nil || u.Scheme != "http" && u.Scheme != "https" || u.Host == "" {
		return nil, fmt.Errorf("base URL %q is not an http(s) URL", base)
	}
	if p.NeedsKey && s.APIKey == "" {
		return nil, fmt.Errorf("%s needs an API key", p.Label)
	}
	ep := endpoint{base: base, headers: http.Header{}, secret: s.APIKey}
	switch {
	case p.ID == "chatgpt":
		if s.ChatGPT == nil {
			return nil, errors.New("sign in with ChatGPT first")
		}
		ep.tokens = s.ChatGPT
	case p.Wire == wireMessages:
		ep.headers.Set("x-api-key", s.APIKey)
		ep.headers.Set("anthropic-version", "2023-06-01")
		ep.base = strings.TrimSuffix(base, "/v1") // the paths carry /v1
	case s.APIKey != "":
		ep.headers.Set("Authorization", "Bearer "+s.APIKey)
	}
	switch p.Wire {
	case wireChat:
		a.b = &chatWire{endpoint: ep, name: p.ID, model: a.model}
	case wireMessages:
		a.b = &messagesWire{endpoint: ep, name: p.ID, model: a.model}
	case wireResponses:
		a.b = &responsesWire{endpoint: ep, name: p.ID, model: a.model, chatgpt: p.ID == "chatgpt"}
	}
	return a, nil
}

// Settings are the current settings, secrets included: callers mask them.
func (c *Client) Settings() Settings {
	if a := c.cur.Load(); a != nil {
		return a.s
	}
	return Settings{}
}

// Configured reports whether a provider is set.
func (c *Client) Configured() bool { return c.cur.Load() != nil }

// Model is the effective model id, "" when off and "default" when the choice
// is left to the provider.
func (c *Client) Model() string {
	if a := c.cur.Load(); a != nil {
		return cmp.Or(a.model, "default")
	}
	return ""
}

// OwnerOnly reports whether the provider runs on one person's sign-in, which
// others may not use.
func (c *Client) OwnerOnly() bool {
	p, _ := ProviderByID(c.Settings().Provider)
	return p.OwnerOnly
}

// KnowledgeCutoff is the effective training-data cutoff.
func (c *Client) KnowledgeCutoff() time.Time {
	if t := c.Settings().KnowledgeCutoff; !t.IsZero() {
		return t
	}
	return DefaultKnowledgeCutoff
}

// testTokens bounds Test's reply; a max_tokens stop still passes.
const testTokens = 64

// Test makes one tiny completion ("Reply OK") with the configured effort and
// no retries, and one with the model for small jobs when it is another; a
// max_tokens stop passes. Its error text never holds the API key.
func (c *Client) Test(ctx context.Context) error {
	a := c.cur.Load()
	if a == nil {
		return ErrNotConfigured
	}
	err := a.test(ctx)
	if err == nil && a.small != nil {
		if err = a.small.test(ctx); err != nil {
			err = fmt.Errorf("the model for small jobs (%s): %w", a.small.model, err)
		}
	}
	return err
}

func (a *active) test(ctx context.Context) error {
	_, err := a.b.turn(ctx, &call{turns: userTurn(Message{Text: "Reply OK"}), effort: a.effortFor(Low),
		maxTokens: testTokens, noRetries: true}, nil, nil)
	return err
}

// ListModels asks the provider s describes for its models (s need not be saved).
func ListModels(ctx context.Context, s Settings) ([]ModelInfo, error) {
	if s.Provider == "" {
		return nil, ErrNotConfigured
	}
	a, err := build(s)
	if err != nil {
		return nil, err
	}
	return a.b.models(ctx)
}
