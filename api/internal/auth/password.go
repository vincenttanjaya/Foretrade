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

// SignOut deletes the user's sessions except keep (a TokenHash; nil keeps
// none; it returns how many were still live), and with them the phones and
// browsers that get the user's notifications, except keepDevice ("" keeps
// none): whoever loses the account must not go on reading its alerts.
func SignOut(ctx context.Context, tx pgx.Tx, userID string, keep []byte, keepDevice string) (sessions, devices int64, err error) {
	// The lock a device is added under (alerts.addDevice): one on its way in
	// is either here to be deleted, or finds its session gone.
	if _, err = tx.Exec(ctx, "select 1 from users where id = $1 for no key update", userID); err != nil {
		return 0, 0, err
	}
	if err = tx.QueryRow(ctx, `
		with gone as (delete from sessions where user_id = $1 and token_hash is distinct from $2 returning expires_at)
		select count(*) from gone where expires_at > now()`, userID, keep).Scan(&sessions); err != nil {
		return 0, 0, err
	}
	tag, err := tx.Exec(ctx, "delete from push_subscriptions where user_id = $1 and id::text <> $2", userID, keepDevice)
	return sessions, tag.RowsAffected(), err
}

// handlePassword changes the caller's own password and signs out their other
// sessions and devices. A wrong current password is a 400: a 401 would tell the web app
// that the session ended.
func (s *Service) handlePassword(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Current string `json:"currentPassword"`
		New     string `json:"newPassword"`
		Device  string `json:"keepDevice"` // the browser it is changed in, when it gets notifications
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
	var revoked, devices int64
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
		revoked, devices, err = SignOut(ctx, tx, userID, keep, req.Device)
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
	httpx.JSON(w, http.StatusOK, map[string]any{"revoked": revoked, "devices": devices})
}

// handleRevokeOthers signs out the caller's sessions and devices except this one.
func (s *Service) handleRevokeOthers(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Device string `json:"keepDevice"`
	}
	if err := httpx.Decode(w, r, &req); err != nil {
		httpx.Error(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	keep, _ := TokenHash(r)
	var revoked, devices int64
	err := pgx.BeginFunc(r.Context(), s.db, func(tx pgx.Tx) (err error) {
		revoked, devices, err = SignOut(r.Context(), tx, httpx.UserID(r.Context()), keep, req.Device)
		return err
	})
	if err != nil {
		httpx.ServerError(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"revoked": revoked, "devices": devices})
}
