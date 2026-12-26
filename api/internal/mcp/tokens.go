package mcp

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"

	"github.com/vincenttanjaya/Foretrade/api/internal/app"
	"github.com/vincenttanjaya/Foretrade/api/internal/auth"
	"github.com/vincenttanjaya/Foretrade/api/internal/bell"
	"github.com/vincenttanjaya/Foretrade/api/internal/httpx"
)

// Scopes of an access token.
const (
	ScopeRead  = "read"
	ScopePaper = "paper" // read, and change the paper account, alerts, watchlists and journal notes
)

// tokenPrefix marks a Foretrade token, so a person or a secret scanner that finds one knows what it is.
const tokenPrefix = "foretrade_"

const (
	maxTokens    = 10 // per user
	maxTokenName = 60 // runes
	defaultDays  = 90
	maxDays      = 366
)

// Token is an access token as its owner sees it after it was made: never the token itself.
type Token struct {
	ID         string     `json:"id"`
	Name       string     `json:"name"`
	Scope      string     `json:"scope"` // read | paper
	Hint       string     `json:"hint"`  // its last four characters
	CreatedAt  time.Time  `json:"createdAt"`
	ExpiresAt  time.Time  `json:"expiresAt"`
	LastUsedAt *time.Time `json:"lastUsedAt"` // to the minute; null: never
	Expired    bool       `json:"expired"`
}

const tokenColumns = "id::text, name, scope, hint, created_at, expires_at, last_used_at, expires_at <= now()"

// mint is a new token and what is stored of it.
func mint() (token string, hash []byte) {
	raw := make([]byte, 32)
	rand.Read(raw)
	token = tokenPrefix + base64.RawURLEncoding.EncodeToString(raw)
	return token, digest(token)
}

func digest(token string) []byte {
	sum := sha256.Sum256([]byte(token))
	return sum[:]
}

// caller is whose token a request carries, and what it may do.
type caller struct {
	token, user, scope string
}

var errNoToken = errors.New("no such token")

// authenticate finds the live token of an enabled user in r's Authorization
// header, and nowhere else: a session cookie means nothing here. It notes the
// use at most once a minute.
func (s *Service) authenticate(r *http.Request) (caller, error) {
	scheme, token, _ := strings.Cut(r.Header.Get("Authorization"), " ")
	token = strings.TrimSpace(token)
	if !strings.EqualFold(scheme, "Bearer") || !strings.HasPrefix(token, tokenPrefix) || len(token) != len(tokenPrefix)+43 {
		return caller{}, errNoToken
	}
	var c caller
	err := s.d.DB.QueryRow(r.Context(), `
		with live as (select t.id, t.user_id, t.scope from access_tokens t join users u on u.id = t.user_id
			where t.token_hash = $1 and t.expires_at > now() and u.disabled_at is null),
		touch as (update access_tokens set last_used_at = now() where id = (select id from live)
			and (last_used_at is null or last_used_at < now() - interval '1 minute'))
		select id::text, user_id::text, scope from live`, digest(token)).Scan(&c.token, &c.user, &c.scope)
	if errors.Is(err, pgx.ErrNoRows) {
		return caller{}, errNoToken
	}
	return c, err
}

func (s *Service) handleTokens(w http.ResponseWriter, r *http.Request) {
	list, err := s.tokens(r.Context(), httpx.UserID(r.Context()))
	if err != nil {
		app.WriteError(w, err)
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"tokens": list, "max": maxTokens})
}

func (s *Service) tokens(ctx context.Context, userID string) ([]Token, error) {
	rows, err := s.d.DB.Query(ctx, "select "+tokenColumns+" from access_tokens where user_id = $1 order by created_at desc, id", userID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[Token])
}

// handleCreate makes a token and answers with it, the only time it is seen.
func (s *Service) handleCreate(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Name  string `json:"name"`
		Scope string `json:"scope"`
		Days  *int   `json:"days"` // until it expires; absent: 90
	}
	if err := httpx.Decode(w, r, &in); err != nil {
		app.WriteError(w, &app.BadRequest{Msg: err.Error()})
		return
	}
	in.Name = strings.Join(strings.Fields(in.Name), " ")
	days := defaultDays
	if in.Days != nil {
		days = *in.Days
	}
	var bad string
	switch {
	case in.Name == "" || utf8.RuneCountInString(in.Name) > maxTokenName:
		bad = fmt.Sprintf("Give the token a name of 1 to %d characters.", maxTokenName)
	case in.Scope != ScopeRead && in.Scope != ScopePaper:
		bad = "scope must be read or paper."
	case days < 1 || days > maxDays:
		bad = fmt.Sprintf("days must be 1 to %d.", maxDays)
	}
	if bad != "" {
		app.WriteError(w, &app.BadRequest{Msg: bad})
		return
	}
	user := httpx.UserID(r.Context())
	if !s.making(user) {
		httpx.Error(w, http.StatusTooManyRequests, "rate_limited", "Too many new tokens. Try again in a few minutes.")
		return
	}
	session, _ := auth.TokenHash(r) // Require already proved it parses
	made, token, err := s.create(r.Context(), user, session, in.Name, in.Scope, days)
	if err != nil {
		app.WriteError(w, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	httpx.JSON(w, http.StatusOK, map[string]any{"token": made, "secret": token})
}

// create stores a token for user. The session that asks must still be live
// under the lock on the user's row: a password change that committed meanwhile
// ended it, and no token may outlive that.
func (s *Service) create(ctx context.Context, user string, session []byte, name, scope string, days int) (made Token, token string, err error) {
	token, hash := mint()
	err = pgx.BeginFunc(ctx, s.d.DB, func(tx pgx.Tx) error {
		var one int
		if err := tx.QueryRow(ctx, "select 1 from users where id = $1 and disabled_at is null for no key update", user).Scan(&one); err != nil {
			return err
		}
		if err := tx.QueryRow(ctx, "select 1 from sessions where user_id = $1 and token_hash = $2 and expires_at > now()", user, session).Scan(&one); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, "delete from access_tokens where user_id = $1 and expires_at < now() - interval '30 days'", user); err != nil {
			return err
		}
		var n int
		if err := tx.QueryRow(ctx, "select count(*) from access_tokens where user_id = $1", user).Scan(&n); err != nil {
			return err
		}
		if n >= maxTokens {
			return &app.Conflict{Msg: fmt.Sprintf("You can keep %d access tokens. Remove one first.", maxTokens)}
		}
		rows, err := tx.Query(ctx, `insert into access_tokens (user_id, name, token_hash, hint, scope, expires_at)
			values ($1, $2, $3, $4, $5, now() + make_interval(days => $6)) returning `+tokenColumns, user, name, hash, token[len(token)-4:], scope, days)
		if err != nil {
			return err
		}
		if made, err = pgx.CollectExactlyOneRow(rows, pgx.RowToStructByPos[Token]); err != nil {
			return err
		}
		return tell(ctx, tx, user, made)
	})
	return made, token, err
}

// tell says in the bell, and so on the user's channels, that t was made: it may not have been them. In the transaction
// that makes it, so there is no token its owner was not told of.
func tell(ctx context.Context, tx pgx.Tx, user string, t Token) error {
	can := "read your desk"
	if t.Scope == ScopePaper {
		can = "read your desk and trade on paper"
	}
	_, err := bell.Post(ctx, tx, bell.Item{UserID: user, Kind: bell.AccessToken, Key: t.ID, Link: "/account#access-tokens",
		Title: "New access token: “" + t.Name + "”",
		Body: fmt.Sprintf("Made on %s. An assistant that has it can %s until %s. If this wasn't you, remove it under Account, Security, Access tokens, and change your password.",
			t.CreatedAt.UTC().Format("2 Jan 2006, 15:04 UTC"), can, t.ExpiresAt.UTC().Format("2 Jan 2006"))})
	return err
}

// handleRevoke deletes one of the user's tokens: the next request with it is a 401.
func (s *Service) handleRevoke(w http.ResponseWriter, r *http.Request) {
	tag, err := s.d.DB.Exec(r.Context(), "delete from access_tokens where user_id = $1 and id::text = $2", httpx.UserID(r.Context()), strings.ToLower(r.PathValue("id")))
	if err == nil && tag.RowsAffected() == 0 {
		err = app.ErrNotFound
	}
	if err != nil {
		app.WriteError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
