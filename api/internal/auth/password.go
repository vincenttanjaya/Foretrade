package auth

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"golang.org/x/crypto/bcrypt"

	"github.com/vincenttanjaya/Foretrade/api/internal/httpx"
)

// PasswordRule is ValidPassword in words, for "<field> must be …" messages.
const PasswordRule = "12..72 bytes and not only spaces"

const msgManaged = "This account's password is set in the server's environment (.env). Change it there, then restart the server."

// ValidPassword is the rule for every password a person chooses, here and in
// the admin console: 12..72 bytes (bcrypt's limit), not only whitespace.
func ValidPassword(p string) bool {
	return len(p) >= 12 && len(p) <= 72 && strings.TrimSpace(p) != ""
}

// matches reports whether password is the one hash was made from. The length
// check is not redundant: bcrypt compares only a password's first 72 bytes.
func matches(hash, password string) bool {
	return len(password) <= 72 && bcrypt.CompareHashAndPassword([]byte(hash), []byte(password)) == nil
}

// managedEmail reports whether the environment owns the account's password.
func (s *Service) managedEmail(email string) bool { return slices.Contains(s.managed, email) }

// RevokeSessions deletes the user's sessions except keep (a TokenHash; nil
// keeps none) and returns how many of them were still live.
func RevokeSessions(ctx context.Context, db interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}, userID string, keep []byte) (n int64, err error) {
	err = db.QueryRow(ctx, `
		with gone as (delete from sessions where user_id = $1 and token_hash is distinct from $2 returning expires_at)
		select count(*) from gone where expires_at > now()`, userID, keep).Scan(&n)
	return n, err
}

// handlePassword changes the caller's own password and signs out their other
// sessions. A wrong current password is a 400: a 401 would tell the web app
// that the session ended.
func (s *Service) handlePassword(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Current string `json:"currentPassword"`
		New     string `json:"newPassword"`
	}
	if err := httpx.Decode(w, r, &req); err != nil {
		httpx.Error(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	ctx, userID := r.Context(), httpx.UserID(r.Context())
	var email, old string
	err := s.db.QueryRow(ctx, "select email, password_hash from users where id = $1", userID).Scan(&email, &old)
	if errors.Is(err, pgx.ErrNoRows) { // deleted since Require
		httpx.Error(w, http.StatusUnauthorized, "unauthorized", "Please sign in.")
		return
	}
	if err != nil {
		httpx.ServerError(w, r, err)
		return
	}
	switch {
	case s.managedEmail(email): // boot would put the environment's password back
		httpx.Error(w, http.StatusConflict, "conflict", msgManaged)
		return
	case req.Current == "":
		httpx.Error(w, http.StatusBadRequest, "bad_request", "currentPassword is required.")
		return
	case !ValidPassword(req.New):
		httpx.Error(w, http.StatusBadRequest, "bad_request", "newPassword must be "+PasswordRule+".")
		return
	case req.New == req.Current:
		httpx.Error(w, http.StatusBadRequest, "bad_request", "The new password must be different from the current one.")
		return
	case !s.change.allow(userID, time.Now()): // before the compare, so parallel guesses count too
		httpx.Error(w, http.StatusTooManyRequests, "rate_limited", "Too many attempts to change the password. Try again in a few minutes.")
		return
	case !matches(old, req.Current):
		httpx.Error(w, http.StatusBadRequest, "wrong_password", "The current password is wrong.")
		return
	}
	hash, err := HashPassword(req.New) // before the transaction: bcrypt is slow, row locks should not be
	if err != nil {
		httpx.ServerError(w, r, err)
		return
	}
	keep, _ := TokenHash(r) // Require already proved it parses
	var revoked int64
	err = pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		// Only over the hash just verified, on an enabled account: an admin's
		// reset or disable that committed meanwhile wins.
		tag, err := tx.Exec(ctx, "update users set password_hash = $2 where id = $1 and password_hash = $3 and disabled_at is null", userID, hash, old)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return pgx.ErrNoRows
		}
		revoked, err = RevokeSessions(ctx, tx, userID, keep)
		return err
	})
	if errors.Is(err, pgx.ErrNoRows) {
		httpx.Error(w, http.StatusConflict, "conflict", "The account changed in the meantime. Try again.")
		return
	}
	if err != nil {
		httpx.ServerError(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"revoked": revoked})
}

// handleRevokeOthers signs out the caller's sessions except this one.
func (s *Service) handleRevokeOthers(w http.ResponseWriter, r *http.Request) {
	keep, _ := TokenHash(r)
	revoked, err := RevokeSessions(r.Context(), s.db, httpx.UserID(r.Context()), keep)
	if err != nil {
		httpx.ServerError(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"revoked": revoked})
}
