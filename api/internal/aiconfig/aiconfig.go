// Package aiconfig owns the AI provider and search settings the admin console
// edits (API contract "Settings"): the one ai_settings row with its secrets
// sealed under SECRET_KEY, the environment's precedence over it, the admin
// endpoints, and "Sign in with ChatGPT" with the token source behind it. Every
// change reconfigures the llm client and the research service's keys at once.
//
// AI_PROVIDER set puts the whole AI config in env mode (read-only in the
// console, Test still works); the ChatGPT credential always lives in the row.
// Search keys: the row's value where set, else the environment's.
package aiconfig

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/vincenttanjaya/Foretrade/api/internal/config"
	"github.com/vincenttanjaya/Foretrade/api/internal/llm"
	"github.com/vincenttanjaya/Foretrade/api/internal/research"
)

type Service struct {
	db        *pgxpool.Pool
	box       *box         // nil: SECRET_KEY unset or invalid
	previous  *box         // the key SECRET_KEY replaced; nil: SECRET_KEY_PREVIOUS unset or invalid
	badPrev   bool         // SECRET_KEY_PREVIOUS is set but invalid
	env       llm.Settings // the AI_* environment; a Provider → env mode
	codex     llm.CodexCLI // the CLI behind the codex provider, from the environment
	envSearch search       // BRAVE_API_KEY, CRAWL_BASE, CRAWL_TOKEN
	llm       *llm.Client
	research  *research.Service

	// The provider calls; tests replace them.
	test   func(context.Context, llm.Settings) error
	models func(context.Context, llm.Settings) ([]llm.ModelInfo, error)

	authBase string // ChatGPT's OAuth issuer; tests point it at a fake
	http     *http.Client
	keys     jwks

	reloads sync.Mutex // held from reading the row to putting it in force, so an older row never lands last
	mu      sync.Mutex
	failure string             // the last Configure error, shown as ai.error
	cred    *credential        // the stored ChatGPT credential as last read
	pending map[string]pending // ChatGPT sign-ins in flight, by state
}

type search struct{ brave, crawlBase, crawlToken string }

// New builds the service; Load puts the stored settings in force.
func New(db *pgxpool.Pool, cfg config.Config, ai *llm.Client, rs *research.Service) *Service {
	previous := newBox(cfg.SecretKeyPrevious)
	return &Service{db: db, box: newBox(cfg.SecretKey), previous: previous, badPrev: previous == nil && cfg.SecretKeyPrevious != "", env: cfg.AI, codex: cfg.Codex, envSearch: search{cfg.BraveAPIKey, cfg.CrawlBase, cfg.CrawlToken},
		llm: ai, research: rs, test: testProvider, models: llm.ListModels,
		authBase: "https://auth.openai.com", http: &http.Client{Timeout: 30 * time.Second}, pending: map[string]pending{}}
}

// testProvider makes the one tiny completion a save or a Test runs.
func testProvider(ctx context.Context, s llm.Settings) error {
	c, err := llm.NewFromSettings(s)
	if err != nil {
		return err
	}
	return c.Test(ctx)
}

// Load puts the stored settings in force at boot. A secret that can't be
// decrypted or a provider that won't configure is logged, never fatal.
func (s *Service) Load(ctx context.Context) error {
	if err := s.reseal(ctx); err != nil {
		return err
	}
	r, err := s.read(ctx)
	if err != nil {
		return err
	}
	if s.box == nil {
		slog.Warn("SECRET_KEY is not 64 hex characters: AI and search keys can't be saved in the admin console")
	}
	if s.badPrev {
		slog.Warn("SECRET_KEY_PREVIOUS is not 64 hex characters: it is ignored")
	}
	for name := range r.broken {
		slog.Warn("settings: a stored secret can't be decrypted (SECRET_KEY changed?); it is ignored until entered again", "secret", name)
	}
	s.apply(r)
	st, k := s.settings(r), s.searchKeys(r)
	slog.Info("settings", "ai", st.Provider, "model", st.Model, "envMode", s.envMode(), "search", k.brave != "",
		"crawler", k.crawlBase != "" && k.crawlToken != "")
	return nil
}

// Inspect is what GET shows and the AI settings in force, for a process that
// serves nothing (`api doctor`): it stores nothing and logs nothing.
func (s *Service) Inspect(ctx context.Context) (View, llm.Settings, error) {
	r, err := s.read(ctx)
	if err != nil {
		return View{}, llm.Settings{}, err
	}
	st := s.settings(r)
	if err := s.llm.Configure(st); err != nil {
		s.mu.Lock()
		s.failure = err.Error()
		s.mu.Unlock()
	}
	return s.view(ctx, r), st, nil
}

// reseal finishes a SECRET_KEY rotation: each stored secret that only the
// previous key opens is stored again under SECRET_KEY, all in one transaction.
// Anything else stays as it is, so a second boot changes nothing.
func (s *Service) reseal(ctx context.Context) error {
	if s.box == nil || s.previous == nil {
		return nil
	}
	var moved []string
	err := pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		names := [...]string{"apiKey", "chatgpt", "braveApiKey", "crawlToken"}
		var cols [len(names)][]byte
		err := tx.QueryRow(ctx, "select secret, chatgpt, brave_api_key, crawl_token from ai_settings where id = 1 for update").Scan(
			&cols[0], &cols[1], &cols[2], &cols[3])
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		for i, sealed := range cols {
			if _, err := s.box.open(sealed); sealed == nil || err == nil {
				continue
			}
			plain, err := s.previous.open(sealed)
			if err != nil {
				continue // neither key: read reports it
			}
			if cols[i], err = s.box.seal(plain); err != nil {
				return err
			}
			moved = append(moved, names[i])
		}
		if moved == nil {
			return nil
		}
		// updated_at stays: no setting changed.
		_, err = tx.Exec(ctx, "update ai_settings set secret = $1, chatgpt = $2, brave_api_key = $3, crawl_token = $4 where id = 1",
			cols[0], cols[1], cols[2], cols[3])
		return err
	})
	if err == nil && moved != nil {
		slog.Info("settings: stored secrets moved from SECRET_KEY_PREVIOUS to SECRET_KEY", "secrets", moved)
	}
	return err
}

func (s *Service) envMode() bool { return s.env.Provider != "" }

// row is ai_settings with its secrets opened. A secret that can't be opened
// is absent and named in broken; stored names the non-null secret columns.
type row struct {
	ai                            llm.Settings // APIKey: the opened secret
	keyHint, braveHint, crawlHint string
	hostID                        string
	cred                          *credential
	search                        search
	aiAs, searchAs                string          // the row's aiCols and searchCols as read: put saves only over them
	stored, broken                map[string]bool // by field name: apiKey, chatgpt, braveApiKey, crawlToken
}

// The columns a save of either section is merged with, as one value: a save
// that finds its own changed was overtaken. A token refresh changes neither.
const (
	aiCols     = "row(provider, base_url, model, small_model, effort, aws_region, knowledge_cutoff, secret)::text"
	searchCols = "row(brave_api_key, crawl_base, crawl_token)::text"
)

func (s *Service) read(ctx context.Context) (row, error) {
	r := row{stored: map[string]bool{}, broken: map[string]bool{}}
	var cutoff *time.Time
	var key, chat, brave, crawl []byte
	scan := func() error {
		return s.db.QueryRow(ctx, `select provider, base_url, model, small_model, effort, aws_region, knowledge_cutoff, secret, secret_hint, chatgpt,
			host_id, brave_api_key, brave_hint, crawl_base, crawl_token, crawl_hint, `+aiCols+`, `+searchCols+` from ai_settings where id = 1`).Scan(
			&r.ai.Provider, &r.ai.BaseURL, &r.ai.Model, &r.ai.SmallModel, &r.ai.Effort, &r.ai.AWSRegion, &cutoff, &key, &r.keyHint, &chat,
			&r.hostID, &brave, &r.braveHint, &r.search.crawlBase, &crawl, &r.crawlHint, &r.aiAs, &r.searchAs)
	}
	err := scan()
	if errors.Is(err, pgx.ErrNoRows) { // deleted to reset the settings: start again from the defaults
		if _, err = s.db.Exec(ctx, "insert into ai_settings default values on conflict do nothing"); err == nil {
			err = scan()
		}
	}
	if err != nil {
		return r, err
	}
	if cutoff != nil {
		r.ai.KnowledgeCutoff = *cutoff
	}
	r.ai.APIKey = string(s.reveal(&r, "apiKey", key))
	r.search.brave = string(s.reveal(&r, "braveApiKey", brave))
	r.search.crawlToken = string(s.reveal(&r, "crawlToken", crawl))
	if plain := s.reveal(&r, "chatgpt", chat); plain != nil {
		r.cred = new(credential)
		if json.Unmarshal(plain, r.cred) != nil {
			r.cred, r.broken["chatgpt"] = nil, true
		}
	}
	return r, nil
}

// reveal opens a sealed column, marking it stored, and broken when it can't
// be opened (SECRET_KEY changed or unset).
func (s *Service) reveal(r *row, name string, sealed []byte) []byte {
	if sealed == nil {
		return nil
	}
	r.stored[name] = true
	plain, err := s.box.open(sealed)
	if err != nil {
		r.broken[name] = true
		return nil
	}
	return plain
}

// settings are the AI settings in force: the environment's in env mode, else the row's.
func (s *Service) settings(r row) llm.Settings {
	if s.envMode() {
		return s.withSignIn(s.env)
	}
	return s.withSignIn(r.ai)
}

// withSignIn hands the providers that run on a person's sign-in what holds it:
// chatgpt the stored tokens, codex the CLI on this server. Both are for fixed
// endpoints only, so no base URL goes with them.
func (s *Service) withSignIn(st llm.Settings) llm.Settings {
	switch st.Provider {
	case "chatgpt":
		st.BaseURL, st.ChatGPT = "", s
	case "codex":
		st.BaseURL, st.Codex = "", s.codex
	}
	return st
}

// searchKeys are the row's search settings where set, else the environment's.
// The env crawl token only goes with the env crawl base, never to a base set here.
func (s *Service) searchKeys(r row) search {
	k := search{cmp.Or(r.search.brave, s.envSearch.brave), cmp.Or(r.search.crawlBase, s.envSearch.crawlBase), r.search.crawlToken}
	if r.search.crawlBase == "" {
		k.crawlToken = cmp.Or(k.crawlToken, s.envSearch.crawlToken)
	}
	return k
}

// apply puts r in force: the llm client (on error the old provider stays and
// the error shows in the console) and the research service's keys.
func (s *Service) apply(r row) {
	err := s.llm.Configure(s.settings(r))
	s.mu.Lock()
	s.failure, s.cred = "", r.cred
	if err != nil {
		s.failure = err.Error()
	}
	s.mu.Unlock()
	if err != nil {
		// The row is the truth: never keep serving the previous provider (its key may be gone).
		_ = s.llm.Configure(llm.Settings{})
		slog.Warn("settings: AI provider not configured", "err", err)
	}
	k := s.searchKeys(r)
	s.research.SetSearch(k.brave, k.crawlBase, k.crawlToken)
}

type secretView struct {
	Set  bool   `json:"set"`
	Hint string `json:"hint"`
}

type sourcedSecret struct {
	secretView
	Source string `json:"source"` // "db" | "env" | ""
}

// View is GET /api/admin/settings. It never holds a secret, only its hint.
type View struct {
	AI struct {
		Provider        string     `json:"provider"`
		Model           string     `json:"model"`
		SmallModel      string     `json:"smallModel"` // for short routine jobs; "" = model
		BaseURL         string     `json:"baseUrl"`
		Effort          string     `json:"effort"`
		AWSRegion       string     `json:"awsRegion"`
		KnowledgeCutoff string     `json:"knowledgeCutoff"` // "" = llm.DefaultKnowledgeCutoff
		APIKey          secretView `json:"apiKey"`
		Source          string     `json:"source"` // "db" | "env" | "none"
		ReadOnly        bool       `json:"readOnly"`
		ChatGPT         struct {
			SignedIn bool   `json:"signedIn"`
			Email    string `json:"email"`
			Error    string `json:"error"`
		} `json:"chatgpt"`
		Codex  llm.CodexStatus `json:"codex"`
		Status string          `json:"status"` // "off" | "ready" | "error"
		Error  string          `json:"error"`
	} `json:"ai"`
	Search struct {
		BraveAPIKey     sourcedSecret `json:"braveApiKey"`
		CrawlBase       string        `json:"crawlBase"`
		CrawlBaseSource string        `json:"crawlBaseSource"`
		CrawlToken      sourcedSecret `json:"crawlToken"`
		Error           string        `json:"error"`
	} `json:"search"`
	Providers    []llm.ProviderInfo `json:"providers"`
	SecretKeySet bool               `json:"secretKeySet"`
}

const reenter = " can't be decrypted (did SECRET_KEY change?): enter it again."

func (s *Service) view(ctx context.Context, r row) View {
	var v View
	st, a := s.settings(r), &v.AI
	a.Provider, a.Model, a.SmallModel, a.BaseURL, a.Effort, a.AWSRegion = st.Provider, st.Model, st.SmallModel, st.BaseURL, st.Effort, st.AWSRegion
	if !st.KnowledgeCutoff.IsZero() {
		a.KnowledgeCutoff = st.KnowledgeCutoff.Format(time.DateOnly)
	}
	a.Source, a.APIKey = "none", secretView{r.ai.APIKey != "", r.keyHint}
	switch {
	case s.envMode():
		a.Source, a.ReadOnly, a.APIKey = "env", true, secretView{st.APIKey != "", hint(st.APIKey)}
	case r.ai.Provider != "":
		a.Source = "db"
	}
	a.ChatGPT.SignedIn = r.cred.signedIn()
	if r.cred != nil {
		a.ChatGPT.Email = r.cred.Email
	}
	switch {
	case r.broken["chatgpt"]:
		a.ChatGPT.Error = "The stored ChatGPT sign-in can't be decrypted (did SECRET_KEY change?): sign in again."
	case r.cred != nil && !a.ChatGPT.SignedIn:
		a.ChatGPT.Error = "The ChatGPT sign-in has ended: sign in again."
	}
	a.Codex = s.codex.Status(ctx)
	s.mu.Lock()
	failure := s.failure
	s.mu.Unlock()
	a.Status = "ready"
	switch {
	case st.Provider == "":
		a.Status = "off"
	case !s.envMode() && r.broken["apiKey"]: // the cause of the failure it brings
		a.Status, a.Error = "error", "The stored API key"+reenter
	case failure != "":
		a.Status, a.Error = "error", failure
	case st.Provider == "chatgpt" && !a.ChatGPT.SignedIn:
		a.Status, a.Error = "error", cmp.Or(a.ChatGPT.Error, "Sign in with ChatGPT.")
	case st.Provider == "codex" && a.Codex.Error != "":
		a.Status, a.Error = "error", a.Codex.Error
	}

	q, k, e := &v.Search, r.search, s.envSearch
	switch {
	case k.brave != "":
		q.BraveAPIKey = sourcedSecret{secretView{true, r.braveHint}, "db"}
	case e.brave != "":
		q.BraveAPIKey = sourcedSecret{secretView{true, hint(e.brave)}, "env"}
	}
	switch {
	case k.crawlBase != "":
		q.CrawlBase, q.CrawlBaseSource = k.crawlBase, "db"
	case e.crawlBase != "":
		q.CrawlBase, q.CrawlBaseSource = e.crawlBase, "env"
	}
	switch {
	case k.crawlToken != "":
		q.CrawlToken = sourcedSecret{secretView{true, r.crawlHint}, "db"}
	case k.crawlBase == "" && e.crawlToken != "":
		q.CrawlToken = sourcedSecret{secretView{true, hint(e.crawlToken)}, "env"}
	}
	if r.broken["braveApiKey"] || r.broken["crawlToken"] {
		q.Error = "A stored search key" + reenter
	}
	v.Providers, v.SecretKeySet = llm.Providers, s.box != nil
	return v
}
