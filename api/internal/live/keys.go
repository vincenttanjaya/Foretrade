package live

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/vincenttanjaya/Foretrade/api/internal/app"
	"github.com/vincenttanjaya/Foretrade/api/internal/bell"
	"github.com/vincenttanjaya/Foretrade/api/internal/httpx"
	"github.com/vincenttanjaya/Foretrade/api/internal/live/readonly"
)

// The venues read with the user's own API key. Before one is kept the exchange
// is asked what it may do (rights.go), and it is kept only if it can read and
// do nothing else. It is asked again every hour.
const (
	VenueBinance = "binance"
	VenueBitget  = "bitget"

	rightsEvery = time.Hour
	// rightsLast is how long the last good answer counts while the exchange can't be asked.
	rightsLast = 24 * time.Hour
)

// The problems an account with a key can have, besides unreachable and no_account.
const (
	problemRestricted = "restricted"
	problemRefused    = "key_refused"
	problemRights     = "key_rights"
	problemUnclear    = "key_unclear"
	problemUnreadable = "key_unreadable"
)

func withKey(venue string) bool { return venue == VenueBinance || venue == VenueBitget }

// KeyInfo is what is told about a stored key.
type KeyInfo struct {
	Hint      string    `json:"hint"`      // its last characters
	IPBound   *bool     `json:"ipBound"`   // it works from chosen addresses only; nil = the exchange did not say
	CheckedAt time.Time `json:"checkedAt"` // when the exchange last said that it can only read
}

// stored is a key with what is known of it.
type stored struct {
	readonly.Key
	rights
	hint      string
	checkedAt time.Time
}

func sealedFor(accountID string) string { return "live-key:" + accountID }

// saveKey seals k for account a, in place of one it may have.
func (s *Service) saveKey(ctx context.Context, q execer, accountID, userID, venue string, k stored) error {
	if !s.d.Secrets.Ready() {
		return &app.Conflict{Msg: noSecretKey}
	}
	plain, err := json.Marshal([]string{k.Key.Key, k.Secret, k.Passphrase})
	if err != nil {
		return err
	}
	sealed, err := s.d.Secrets.Seal(plain, sealedFor(accountID))
	if err != nil {
		return err
	}
	_, err = q.Exec(ctx, `insert into live_keys (account_id, user_id, venue, sealed, hint, ref, unified, ip_bound, checked_at) values ($1, $2, $3, $4, $5, $6, $7, $8, now())
		on conflict (account_id) do update set sealed = excluded.sealed, hint = excluded.hint, ref = excluded.ref, unified = excluded.unified, ip_bound = excluded.ip_bound, checked_at = now()`,
		accountID, userID, venue, sealed, k.hint, k.ref, k.unified, k.ipBound)
	return err
}

const noSecretKey = "This server can't store a key safely yet: SECRET_KEY is not set. Add 64 hex characters (openssl rand -hex 32) to .env and restart. Until then, import a file."

// openKey is a's stored key. Its error is a keyProblem when there is none to use.
func (s *Service) openKey(ctx context.Context, a row) (*stored, error) {
	var k stored
	var sealed []byte
	err := s.d.DB.QueryRow(ctx, "select sealed, hint, ref, unified, ip_bound, checked_at from live_keys where account_id = $1 and user_id = $2", a.ID, a.UserID).
		Scan(&sealed, &k.hint, &k.ref, &k.unified, &k.ipBound, &k.checkedAt)
	if errors.Is(err, pgx.ErrNoRows) || err == nil && sealed == nil {
		return nil, &keyProblem{problemRights, "no key is kept"}
	}
	if err != nil {
		return nil, err
	}
	if !s.d.Secrets.Ready() {
		return nil, &keyProblem{problemUnreadable, "SECRET_KEY is not set"}
	}
	plain, _, err := s.d.Secrets.Open(sealed, sealedFor(a.ID))
	var parts []string
	if err != nil || json.Unmarshal(plain, &parts) != nil || len(parts) != 3 {
		return nil, &keyProblem{problemUnreadable, "SECRET_KEY does not open it"}
	}
	k.Key = readonly.Key{Key: parts[0], Secret: parts[1], Passphrase: parts[2]}
	return &k, nil
}

// keyFor readies a's key for a read, and asks the exchange about its rights
// when that is due. A key that gained rights is thrown away here.
func (s *Service) keyFor(ctx context.Context, a row) (*stored, error) {
	k, err := s.openKey(ctx, a)
	if err != nil {
		return nil, err
	}
	age := time.Since(k.checkedAt)
	if age < rightsEvery {
		return k, nil
	}
	r, err := s.rightsOf(ctx, a.Venue, k.Key)
	var p *keyProblem
	switch {
	case errors.As(err, &p) && p.problem == problemRights:
		if gone := s.dropKey(ctx, a, k, p); gone != nil {
			return nil, gone // not used either way; the next read tries again
		}
		return nil, err
	case errors.As(err, &p):
		if p.problem == problemUnclear {
			s.tell(ctx, s.d.DB, a, k, "Foretrade stopped reading "+venueNames[a.Venue], p.msg+" The key stays stored, and Foretrade asks again every hour.", bell.Normal)
		}
		return nil, err
	case err != nil && age < rightsLast: // it can't be asked now: the last answer still counts
		return k, nil
	case err != nil:
		return nil, err
	}
	asked := k.checkedAt
	k.unified, k.ipBound, k.checkedAt = r.unified, r.ipBound, time.Now()
	// Not when another key was entered meanwhile: this answer is not about that one.
	return k, s.keep(ctx, "update live_keys set checked_at = now(), unified = $2, ip_bound = $3 where account_id = $1 and checked_at = $4", a.ID, k.unified, k.ipBound, asked)
}

// dropKey throws a key away that can do more than read, and tells the user.
func (s *Service) dropKey(ctx context.Context, a row, k *stored, why *keyProblem) error {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	slog.Warn("live: a key gained rights and was deleted", "venue", a.Venue, "account", a.ID)
	return pgx.BeginFunc(ctx, s.d.DB, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, "update live_keys set sealed = null where account_id = $1 and checked_at = $2", a.ID, k.checkedAt); err != nil {
			return err
		}
		name := venueNames[a.Venue]
		return s.tell(ctx, tx, a, k, "Real: your "+name+" key can now do more than read",
			why.msg+" Foretrade deleted its copy and stopped reading “"+a.Label+"”. If you did not change the key yourself, delete it at "+name+" now.", bell.Urgent)
	})
}

// tell puts one item in the bell for each time a key was last found good.
func (s *Service) tell(ctx context.Context, db bell.DB, a row, k *stored, title, body, urgency string) error {
	_, err := bell.Post(ctx, db, bell.Item{UserID: a.UserID, Kind: "exchange_key", Key: fmt.Sprintf("%s:%d:%s", a.ID, k.checkedAt.Unix(), urgency), Title: title, Body: body, Link: "/live", Urgency: urgency})
	return err
}

// problemOf is how an account whose read failed shows it, and how long to wait
// before the next one; stop is for a key that must not be used again.
func problemOf(err error, failures int) (problem string, wait time.Duration, stop bool) {
	if p := (*keyProblem)(nil); errors.As(err, &p) {
		return p.problem, rightsEvery, p.problem == problemRights
	}
	if errors.Is(err, errNoAccount) {
		return "no_account", idleEvery, false
	}
	switch readonly.KindOf(err) {
	case readonly.Restricted:
		return problemRestricted, rightsEvery, false
	case readonly.BadKey, readonly.BadSecret, readonly.BadPhrase, readonly.BadAddress, readonly.NoRight:
		return problemRefused, idleEvery, false
	}
	return "unreachable", min(watchedEvery<<min(failures, 8), 5*time.Minute), false
}

// VenueName is the exchange as a user knows it, "" for an account no exchange answers for.
func (a Account) VenueName() string { return venueNames[a.Venue] }

// Stopped reports a problem that waiting does not end: the user has to do something.
func (a Account) Stopped() bool {
	return a.Problem != "" && a.Problem != "unreachable" && a.Problem != problemRestricted
}

// ProblemText is the last read's failure as a sentence, "" when there was none.
func (a Account) ProblemText() string {
	name := venueNames[a.Venue]
	switch a.Problem {
	case "":
		return ""
	case "no_account":
		return name + " no longer finds this account."
	case problemRestricted:
		return name + " doesn't serve this server's location."
	case problemRefused:
		return name + " no longer accepts the key. It may have been deleted, have run out, or work from other addresses only."
	case problemRights:
		return "The key could do more than read, so Foretrade deleted its copy. Enter a key that can only read."
	case problemUnclear:
		return name + " did not say clearly what the key may do, so Foretrade does not use it."
	case problemUnreadable:
		return "The stored key can't be opened because this server's SECRET_KEY changed. Enter the key again."
	}
	return name + " is not answering."
}

// keyInfos are the user's stored keys by account.
func (s *Service) keyInfos(ctx context.Context, userID string) (map[string]*KeyInfo, error) {
	rows, err := s.d.DB.Query(ctx, "select account_id::text, hint, ip_bound, checked_at from live_keys where user_id = $1 and sealed is not null", userID)
	if err != nil {
		return nil, err
	}
	out := map[string]*KeyInfo{}
	var id string
	var k KeyInfo
	_, err = pgx.ForEachRow(rows, []any{&id, &k.Hint, &k.IPBound, &k.CheckedAt}, func() error {
		out[id] = new(k)
		k = KeyInfo{}
		return nil
	})
	return out, err
}

// keyInput is a key as the user types it.
type keyInput struct{ Key, Secret, Passphrase string }

func (k keyInput) empty() bool { return k == keyInput{} }

var (
	keyShape    = regexp.MustCompile(`^[0-9A-Za-z_-]{12,128}$`)
	phraseShape = regexp.MustCompile(`^[!-~]{1,64}$`)
	walletKey   = regexp.MustCompile(`^0[xX][0-9a-fA-F]{64}$`)
)

// parseKey is what can be told without asking. No error repeats what was typed.
func parseKey(venue string, in keyInput) (k readonly.Key, err error) {
	k = readonly.Key{Key: strings.TrimSpace(in.Key), Secret: strings.TrimSpace(in.Secret), Passphrase: strings.TrimSpace(in.Passphrase)}
	name := venueNames[venue]
	for _, text := range []string{k.Key, k.Secret, k.Passphrase} {
		if walletKey.MatchString(text) || len(strings.Fields(text)) >= 11 {
			return k, bad("That looks like a wallet's private key or a seed phrase, so Foretrade refused it and did not keep it. Never enter one here. "+
				"What belongs here is an API key you make at %s. If you have shared that secret anywhere, move your funds to a new wallet.", name)
		}
	}
	switch {
	case k.Key == "" || k.Secret == "":
		return k, bad("Enter both the API key and the secret key %s showed you.", name)
	case strings.Contains(k.Secret, "BEGIN"):
		return k, bad("That is a key file. At Binance, choose a system-generated key instead: it gives you an API key and a secret key to copy.")
	case !keyShape.MatchString(k.Key) || !keyShape.MatchString(k.Secret):
		return k, bad("An API key and a secret key are letters and digits without spaces. Copy each one whole from %s.", name)
	case venue == VenueBitget && !phraseShape.MatchString(k.Passphrase):
		return k, bad("Enter the passphrase you chose when you made the key at Bitget.")
	case venue == VenueBinance && k.Passphrase != "":
		return k, bad("A Binance key has no passphrase. Check that you chose the right exchange.")
	}
	return k, nil
}

// tryKey asks the exchange about a key the user entered: what it may do, and
// whether it shows a futures account. Only a key that passed both comes back.
func (s *Service) tryKey(ctx context.Context, uid, venue string, in keyInput) (*stored, error) {
	key, err := parseKey(venue, in)
	if err != nil {
		return nil, err
	}
	if !s.d.Secrets.Ready() {
		return nil, &app.Conflict{Msg: noSecretKey}
	}
	if !s.adding(uid) {
		return nil, &app.Conflict{Msg: "That was a lot of tries. Wait a minute, then enter the key again."}
	}
	ctx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	r, err := s.rightsOf(ctx, venue, key)
	if err != nil {
		return nil, refusedKey(venue, err, false)
	}
	k := &stored{Key: key, rights: r, hint: key.Key[len(key.Key)-4:]}
	if _, _, err := s.readers[venue](row{UserID: uid, Venue: venue, key: k}).Overview(ctx); err != nil {
		return nil, refusedKey(venue, err, true)
	}
	if venue == VenueBinance {
		owner, err := s.ownerOf(ctx, key)
		if err != nil {
			return nil, refusedKey(venue, err, true)
		}
		k.ref = cmp.Or(owner, k.ref)
	}
	return k, nil
}

// refusedKey says why a key was not taken. known: the exchange had already told its rights, so it knows the key.
func refusedKey(venue string, err error, known bool) error {
	name := venueNames[venue]
	if p := (*keyProblem)(nil); errors.As(err, &p) {
		return bad("%s Foretrade did not keep the key.", p.msg)
	}
	if errors.Is(err, errNoAccount) {
		return bad("%s shows no USDT futures account for this key. Open the futures account there first. Foretrade did not keep the key.", name)
	}
	switch kind := readonly.KindOf(err); kind {
	case readonly.Restricted:
		return &app.Conflict{Msg: name + " doesn't serve this server's location, so the key could not be checked and was not kept. Import a file of your trades instead."}
	case readonly.BadKey, readonly.NoRight:
		if known && venue == VenueBinance {
			return bad("The key can only read, which is right, but Binance does not show it your futures account. If the key is older than your futures account, delete it and make a new one. " +
				"Do not tick Enable Futures: that also lets a key trade. If a new key fails too, import a file of your trades instead. Foretrade did not keep the key.")
		}
		if known || kind == readonly.NoRight {
			return bad("%s does not let this key read futures. Edit the key and allow it to read futures orders and holdings, read-only. Foretrade did not keep the key.", name)
		}
		return bad("%s does not accept this key. Check that you copied it whole. If the key works from chosen IP addresses only, this server's address must be one of them. Foretrade did not keep it.", name)
	case readonly.BadSecret:
		return bad("The secret key does not belong to this API key. Copy both again from %s; the secret is shown only once. Foretrade did not keep them.", name)
	case readonly.BadPhrase:
		return bad("The passphrase is wrong. It is the one you chose when you made this key, not your %s password. Foretrade did not keep the key.", name)
	case readonly.BadAddress:
		return bad("The key works from other IP addresses only. Add this server's address to the key at %s. Foretrade did not keep the key.", name)
	case "":
		return err
	}
	return &app.Conflict{Msg: name + " is not answering right now, so the key could not be checked and was not kept. Try again in a minute."}
}

// handleKey is PUT /api/live/accounts/{id}/key: another key for the same
// account, whose history stays. The old one is overwritten.
func (s *Service) handleKey(w http.ResponseWriter, r *http.Request) {
	ctx, uid, id := r.Context(), httpx.UserID(r.Context()), r.PathValue("id")
	var in keyInput
	if err := httpx.Decode(w, r, &in); err != nil {
		app.WriteError(w, bad("%s", err))
		return
	}
	err := func() error {
		var venue string
		var ref *string
		if err := s.d.DB.QueryRow(ctx, "select a.venue, k.ref from live_accounts a left join live_keys k on k.account_id = a.id where a.id::text = $1 and a.user_id = $2", id, uid).Scan(&venue, &ref); err != nil {
			return err
		}
		if !withKey(venue) {
			return bad("This account is read without a key.")
		}
		k, err := s.tryKey(ctx, uid, venue, in)
		if err != nil {
			return err
		}
		if ref != nil && other(venue, *ref, k.ref) {
			return bad("This key belongs to another %s account. Add that one as a new account, so the two histories stay apart. Foretrade did not keep the key.", venueNames[venue])
		}
		return pgx.BeginFunc(ctx, s.d.DB, func(tx pgx.Tx) error {
			var same *string
			if _, err := tx.Exec(ctx, "select from users where id = $1 for no key update", uid); err != nil { // as insert does: two can come at once
				return err
			}
			if err := tx.QueryRow(ctx, "select min(a.label) from live_keys k join live_accounts a on a.id = k.account_id where k.user_id = $1 and k.venue = $2 and k.ref = $3 and k.account_id::text <> $4", uid, venue, k.ref, id).Scan(&same); err != nil {
				return err
			}
			if same != nil {
				return &app.Conflict{Msg: "You already read this account, as “" + *same + "”."}
			}
			if err := s.saveKey(ctx, tx, id, uid, venue, *k); err != nil {
				return removed(err)
			}
			_, err := tx.Exec(ctx, "update live_accounts set failures = 0, problem = '', next_sync_at = now() where id = $1", id)
			return err
		})
	}()
	if err != nil {
		app.WriteError(w, err)
		return
	}
	asking, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	if claimed, err := s.claim(asking, id, 1); err == nil && len(claimed) == 1 {
		s.sync(asking, claimed[0], false) // a failure shows as the account's problem
	}
	s.writeAccount(w, r, http.StatusOK, id, nil)
}

// hashed names a key without telling it.
func hashed(key string) string {
	sum := sha256.Sum256([]byte("live-key:" + key))
	return hex.EncodeToString(sum[:])
}

var fieldName = regexp.MustCompile(`^[A-Za-z][0-9A-Za-z_]{0,39}$`)

// named is a word from the exchange's answer, if it is fit to show.
func named(words []string) string {
	words = slices.DeleteFunc(slices.Clone(words), func(w string) bool { return !fieldName.MatchString(w) })
	slices.Sort(words)
	words = slices.Compact(words)
	if len(words) > 5 {
		words = words[:5]
	}
	return strings.Join(words, ", ")
}
