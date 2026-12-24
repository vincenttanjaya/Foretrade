package aiconfig

import (
	"bytes"
	"context"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/vincenttanjaya/Foretrade/api/internal/config"
	"github.com/vincenttanjaya/Foretrade/api/internal/store/storetest"
)

// sealed are the row's secret columns as stored, in reseal's order, then its updated_at.
func sealed(t *testing.T, pool *pgxpool.Pool) (cols [4][]byte, updated time.Time) {
	t.Helper()
	if err := pool.QueryRow(context.Background(), "select secret, chatgpt, brave_api_key, crawl_token, updated_at from ai_settings").Scan(
		&cols[0], &cols[1], &cols[2], &cols[3], &updated); err != nil {
		t.Fatal(err)
	}
	return cols, updated
}

// SECRET_KEY changed with the old key in SECRET_KEY_PREVIOUS: every stored
// secret stays in force and is stored under the new key, once.
func TestSecretKeyRotation(t *testing.T) {
	ctx := context.Background()
	stored := func(t *testing.T) *pgxpool.Pool { // under keyA: all four secrets
		pool := storetest.Schema(t)
		e := newEnvOn(t, pool, config.Config{SecretKey: keyA})
		e.view(e.do("PUT", "/api/admin/settings", map[string]any{"ai": map[string]any{"provider": "anthropic", "model": "m", "apiKey": apiKey},
			"search": map[string]any{"braveApiKey": braveKey, "crawlBase": "http://crawl.example", "crawlToken": "crawl-SECRET-0123456789"}}, ""))
		c, err := e.sealCred(&credential{AccessToken: "access-SECRET-1", RefreshToken: "refresh-SECRET-1", Email: "a@example.com", ExpiresAt: time.Now().Add(time.Hour)})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := pool.Exec(ctx, "update ai_settings set chatgpt = $1", c); err != nil {
			t.Fatal(err)
		}
		return pool
	}
	inForce := func(t *testing.T, e *env) {
		t.Helper()
		v := e.view(e.do("GET", "/api/admin/settings", nil, ""))
		if v.AI.Status != "ready" || v.AI.APIKey.Hint == "" || !v.AI.ChatGPT.SignedIn || v.AI.ChatGPT.Error != "" || !v.Search.BraveAPIKey.Set ||
			!v.Search.CrawlToken.Set || v.Search.Error != "" || e.ai.Settings().APIKey != apiKey || strings.Contains(e.logs.String(), "can't be decrypted") {
			t.Fatalf("after the rotation: %+v %+v", v.AI, v.Search)
		}
	}

	t.Run("rotated", func(t *testing.T) {
		pool := stored(t)
		before, saved := sealed(t, pool)
		inForce(t, newEnvOn(t, pool, config.Config{SecretKey: keyB, SecretKeyPrevious: keyA}))
		after, updated := sealed(t, pool)
		for i := range after {
			if bytes.Equal(after[i], before[i]) {
				t.Errorf("column %d is still under the old key", i)
			}
		}
		if !updated.Equal(saved) {
			t.Error("a rotation is not a save: updated_at moved")
		}
		inForce(t, newEnvOn(t, pool, config.Config{SecretKey: keyB, SecretKeyPrevious: keyA})) // again: nothing left to do
		if again, _ := sealed(t, pool); !equal(again, after) {
			t.Error("a second boot sealed again")
		}
		inForce(t, newEnvOn(t, pool, config.Config{SecretKey: keyB})) // the old key is no longer needed
	})

	t.Run("only what needs it", func(t *testing.T) {
		pool := stored(t)
		brave, _ := newBox(keyB).seal([]byte(braveKey)) // saved after an earlier, failed rotation
		crawl := []byte("neither key opens this value at all")
		if _, err := pool.Exec(ctx, "update ai_settings set brave_api_key = $1, crawl_token = $2, chatgpt = null", brave, crawl); err != nil {
			t.Fatal(err)
		}
		e := newEnvOn(t, pool, config.Config{SecretKey: keyB, SecretKeyPrevious: keyA})
		after, _ := sealed(t, pool)
		if e.ai.Settings().APIKey != apiKey || after[1] != nil || !bytes.Equal(after[2], brave) || !bytes.Equal(after[3], crawl) {
			t.Errorf("after the rotation: %q", after)
		}
		if v := e.view(e.do("GET", "/api/admin/settings", nil, "")); !v.Search.BraveAPIKey.Set || v.Search.CrawlToken.Set || v.Search.Error == "" {
			t.Errorf("search: %+v", v.Search)
		}
	})

	for name, cfg := range map[string]config.Config{
		"no previous key":        {SecretKey: keyB},
		"a wrong previous key":   {SecretKey: keyB, SecretKeyPrevious: "aa" + keyA[2:]},
		"an invalid previous":    {SecretKey: keyB, SecretKeyPrevious: "not hex"},
		"no key to seal under":   {SecretKeyPrevious: keyA},
		"the same key, unneeded": {SecretKey: keyA, SecretKeyPrevious: keyA},
	} {
		t.Run(name, func(t *testing.T) {
			pool := stored(t)
			before, _ := sealed(t, pool)
			e := newEnvOn(t, pool, cfg)
			if after, _ := sealed(t, pool); !equal(after, before) {
				t.Error("stored values changed")
			}
			if cfg.SecretKey == keyA {
				inForce(t, e)
				return
			}
			v := e.view(e.do("GET", "/api/admin/settings", nil, ""))
			if !strings.Contains(v.AI.Error, "API key can't be decrypted") || v.Search.Error == "" || v.AI.ChatGPT.Error == "" || e.ai.Settings().APIKey != "" {
				t.Errorf("undecryptable: %+v %+v", v.AI, v.Search)
			}
			if invalid := strings.Contains(e.logs.String(), "SECRET_KEY_PREVIOUS is not 64 hex"); invalid != (cfg.SecretKeyPrevious == "not hex") {
				t.Errorf("log: %s", e.logs)
			}
		})
	}
}

func equal(a, b [4][]byte) bool {
	for i := range a {
		if !bytes.Equal(a[i], b[i]) {
			return false
		}
	}
	return true
}
