package live

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/vincenttanjaya/Foretrade/api/internal/app"
	"github.com/vincenttanjaya/Foretrade/api/internal/httpx"
	"github.com/vincenttanjaya/Foretrade/api/internal/market"
)

func bad(format string, args ...any) error { return &app.BadRequest{Msg: fmt.Sprintf(format, args...)} }

// SecretRefusal answers a private key or seed phrase typed where something
// public belongs. The text itself is never stored, logged or sent back.
const SecretRefusal = "That looks like a private key, an API secret or a seed phrase, so Foretrade refused it and did not keep it. Nothing like that belongs in this field: for PopDEX the public wallet address is enough. " +
	"If you have shared that key anywhere, treat it as exposed and move your funds to a new wallet."

var (
	addressPattern = regexp.MustCompile(`^0[xX][0-9a-fA-F]{40}$`)
	keyRun         = regexp.MustCompile(`[0-9A-Za-z]{48,}`)
)

// secretLike reports text that could be a private key (64 hex digits, or
// another chain's 51 to 88 letters and digits), an exchange's API secret, or a
// seed phrase (12 to 24 words, in any language).
func secretLike(text string) bool {
	words := 0
	for _, w := range strings.FieldsFunc(text, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsMark(r) }) {
		if n := len([]rune(w)); n <= 10 && (n >= 3 || len(w) > n) {
			words++
		}
	}
	return words >= 11 || keyRun.MatchString(text)
}

// parseAddress is the public address in text, lower case.
// ponytail: no checksum check. A mistyped address has no account at the venue, which adding it says.
func parseAddress(text string) (string, error) {
	text = strings.TrimSpace(text)
	switch {
	case addressPattern.MatchString(text):
		return strings.ToLower(text), nil
	case secretLike(text):
		return "", bad("%s", SecretRefusal)
	}
	return "", bad("A wallet address is 0x followed by 40 characters, 0 to 9 and a to f. Copy it from the exchange or your wallet.")
}

// defaultLabels name an account the user gave no name.
var defaultLabels = map[string]string{VenuePopdex: "PopDEX", VenueBinance: "Binance", VenueBitget: "Bitget", VenueManual: "By hand", VenueImport: "Imported"}

// parseLabel is a name the user gives an account.
func parseLabel(text, fallback string) (string, error) {
	text = strings.Join(strings.Fields(text), " ")
	switch {
	case secretLike(text):
		return "", bad("%s", SecretRefusal)
	case text == "":
		return fallback, nil
	case len([]rune(text)) > 40:
		return "", bad("The name can have 40 characters at most.")
	case strings.ContainsFunc(text, unicode.IsControl):
		return "", bad("The name has characters that can't be shown.")
	}
	return text, nil
}

func checkAmount(name string, x float64) error {
	if !finite(x) || x < 0 || x > 1e12 {
		return bad("%s must be a number from 0 to 1,000,000,000,000.", name)
	}
	return nil
}

func (s *Service) handleSnapshot(w http.ResponseWriter, r *http.Request) {
	ctx, uid := r.Context(), httpx.UserID(r.Context())
	if err := s.touch(ctx, uid); err != nil {
		app.WriteError(w, err)
		return
	}
	snap, err := s.Snapshot(ctx, uid)
	if err != nil {
		app.WriteError(w, err)
		return
	}
	httpx.JSON(w, http.StatusOK, snap)
}

// handleFills is GET /api/live/fills?account=&limit=: the newest fills, of one account or of all.
func (s *Service) handleFills(w http.ResponseWriter, r *http.Request) {
	limit, account := 50, r.URL.Query().Get("account")
	if v := r.URL.Query().Get("limit"); v != "" {
		var err error
		if limit, err = strconv.Atoi(v); err != nil || limit < 1 || limit > 200 {
			app.WriteError(w, bad("limit must be 1..200."))
			return
		}
	}
	rows, err := s.d.DB.Query(r.Context(), "select "+fillColumns+" from live_fills where user_id = $1 and ($2 = '' or account_id::text = $2) order by at desc, ext_id desc limit $3",
		httpx.UserID(r.Context()), account, limit)
	var fills []Fill
	if err == nil {
		fills, err = pgx.CollectRows(rows, pgx.RowToStructByPos[Fill])
	}
	if err != nil {
		app.WriteError(w, err)
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"fills": append([]Fill{}, fills...)})
}

// handleAdd is POST /api/live/accounts: follow a venue's account, or open one to fill by hand.
func (s *Service) handleAdd(w http.ResponseWriter, r *http.Request) {
	ctx, uid := r.Context(), httpx.UserID(r.Context())
	var in struct {
		Venue, Address, Label string
		Balance               *float64
		keyInput
	}
	if err := httpx.Decode(w, r, &in); err != nil {
		app.WriteError(w, bad("%s", err))
		return
	}
	account, subaccounts, err := s.add(ctx, uid, in.Venue, in.Address, in.Label, in.Balance, in.keyInput)
	if err != nil {
		app.WriteError(w, err)
		return
	}
	httpx.JSON(w, http.StatusCreated, map[string]any{"account": account, "subaccounts": subaccounts})
}

func (s *Service) add(ctx context.Context, uid, venue, address, label string, balance *float64, key keyInput) (*Account, []string, error) {
	a := row{UserID: uid, Venue: venue}
	open, read := s.readers[venue]
	var err error
	if a.Label, err = parseLabel(label, defaultLabels[venue]); err != nil {
		return nil, nil, err
	}
	if !withKey(venue) && !key.empty() {
		return nil, nil, bad("%s", SecretRefusal)
	}
	switch {
	case withKey(venue):
		if address != "" || balance != nil {
			return nil, nil, bad("A %s account needs its API key and nothing else.", venueNames[venue])
		}
		if err := s.room(ctx, s.d.DB, a); err != nil {
			return nil, nil, err
		}
		if a.key, err = s.tryKey(ctx, uid, venue, key); err != nil {
			return nil, nil, err
		}
	case read:
		if a.Address, err = parseAddress(address); err != nil {
			return nil, nil, err
		}
		if !s.adding(uid) {
			return nil, nil, &app.Conflict{Msg: "That was a lot of tries. Wait a minute, then add the account."}
		}
		if err := s.room(ctx, s.d.DB, a); err != nil { // before the venue is asked; insert checks again
			return nil, nil, err
		}
		asking, cancel := context.WithTimeout(ctx, 20*time.Second)
		defer cancel()
		if _, _, err := open(a).Overview(asking); errors.Is(err, errNoAccount) {
			return nil, nil, bad("%s has no account at this address. Check that it is the wallet you trade with there, and that it has made a deposit.", venueNames[venue])
		} else if errors.Is(err, market.ErrUpstream) {
			return nil, nil, &app.Conflict{Msg: venueNames[venue] + " is not answering right now, so the address could not be checked. Try again in a minute."}
		} else if err != nil {
			return nil, nil, err
		}
	case venue != VenueManual && venue != VenueImport:
		return nil, nil, bad("venue must be popdex, binance, bitget, manual or import.")
	case secretLike(address):
		return nil, nil, bad("%s", SecretRefusal)
	case balance != nil:
		if err := checkAmount("The balance", *balance); err != nil {
			return nil, nil, err
		}
		a.Balance = balance
	}
	if a.ID, err = s.insert(ctx, a, read); err != nil {
		return nil, nil, err
	}
	subaccounts := []string{}
	if read {
		asking, cancel := context.WithTimeout(ctx, 20*time.Second)
		defer cancel()
		// Its positions at once; the past follows in the background.
		if claimed, err := s.claim(asking, a.ID, 1); err == nil && len(claimed) == 1 {
			s.sync(asking, claimed[0], false) // a failure shows as the account's problem
		}
		if p, ok := open(a).(popdex); ok {
			subaccounts = p.subaccounts(asking)
		}
	}
	snap, err := s.snapshot(ctx, uid, a.ID)
	if err != nil {
		return nil, nil, err
	}
	if len(snap.Accounts) == 0 {
		return nil, nil, app.ErrNotFound // removed in the same moment
	}
	return &snap.Accounts[0], subaccounts, nil
}

// subaccounts are the wallet's own on PopDEX, each with an address and positions apart from it.
func (p popdex) subaccounts(ctx context.Context) []string {
	out := []string{}
	var got []string
	if _, _, err := p.read(ctx, "subaccounts", nil, popdexNow, &got); err != nil {
		return out // only a hint
	}
	for _, a := range got {
		if addressPattern.MatchString(a) && !strings.EqualFold(a, p.wallet) && len(out) < maxAccounts {
			out = append(out, strings.ToLower(a))
		}
	}
	return out
}

type querier interface {
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

// room refuses a when the user has it already, or as many as they can have.
func (s *Service) room(ctx context.Context, q querier, a row) error {
	var n int
	var same, opened *string
	ref := ""
	if a.key != nil {
		ref = a.key.ref
	}
	if err := q.QueryRow(ctx, `select count(*), min(a.label) filter (where a.venue = $2 and a.address = $3 and $3 <> ''), min(a.label) filter (where k.venue = $2 and k.ref = $4)
		from live_accounts a left join live_keys k on k.account_id = a.id where a.user_id = $1`,
		a.UserID, a.Venue, a.Address, ref).Scan(&n, &same, &opened); err != nil {
		return err
	}
	if opened != nil {
		return &app.Conflict{Msg: "You already read this account, as “" + *opened + "”. To use another key for it, choose Manage there."}
	}
	if same != nil {
		return &app.Conflict{Msg: "You already follow this address, as “" + *same + "”."}
	}
	if n >= maxAccounts {
		return &app.Conflict{Msg: fmt.Sprintf("You can have %d accounts here. Remove one first.", maxAccounts)}
	}
	return nil
}

// insert stores a new account under the user's lock, so the cap holds when two
// come at once. add reads it at once; the background only if add did not.
func (s *Service) insert(ctx context.Context, a row, read bool) (id string, err error) {
	err = pgx.BeginFunc(ctx, s.d.DB, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, "select from users where id = $1 for no key update", a.UserID); err != nil {
			return err
		}
		if err := s.room(ctx, tx, a); err != nil {
			return err
		}
		if err := tx.QueryRow(ctx, `insert into live_accounts (user_id, venue, label, address, balance, balance_at, next_sync_at, seen_at)
			values ($1, $2, $3, $4, $5, case when $5::float8 is not null then now() end, case when $6 then now() + interval '5 seconds' end, now()) returning id::text`,
			a.UserID, a.Venue, a.Label, a.Address, a.Balance, read).Scan(&id); err != nil || a.key == nil {
			return err
		}
		return s.saveKey(ctx, tx, id, a.UserID, a.Venue, *a.key)
	})
	return id, err
}

// handleUpdate is PATCH /api/live/accounts/{id}: the name, and for an account
// without a venue its balance (null: unknown again).
func (s *Service) handleUpdate(w http.ResponseWriter, r *http.Request) {
	ctx, uid, id := r.Context(), httpx.UserID(r.Context()), r.PathValue("id")
	var in struct {
		Label   *string
		Balance json.RawMessage
	}
	if err := httpx.Decode(w, r, &in); err != nil {
		app.WriteError(w, bad("%s", err))
		return
	}
	err := func() error {
		if in.Label != nil {
			label, err := parseLabel(*in.Label, "")
			if err != nil {
				return err
			}
			if label == "" {
				return bad("Give the account a name.")
			}
			in.Label = &label
		}
		var balance *float64
		if len(in.Balance) > 0 {
			if err := json.Unmarshal(in.Balance, &balance); err != nil {
				return bad("The balance must be a number.")
			}
			if balance != nil {
				if err := checkAmount("The balance", *balance); err != nil {
					return err
				}
			}
		}
		var venue string
		if err := s.d.DB.QueryRow(ctx, "select venue from live_accounts where id::text = $1 and user_id = $2", id, uid).Scan(&venue); err != nil {
			return err
		}
		if _, read := s.readers[venue]; read && len(in.Balance) > 0 {
			return bad("This account's balance is read from %s.", venueNames[venue])
		}
		_, err := s.d.DB.Exec(ctx, `update live_accounts set label = coalesce($3, label), balance = case when $4 then $5 else balance end,
			balance_at = case when $4 then case when $5::float8 is not null then now() end else balance_at end where id::text = $1 and user_id = $2`,
			id, uid, in.Label, len(in.Balance) > 0, balance)
		return err
	}()
	if err != nil {
		app.WriteError(w, err)
		return
	}
	s.writeAccount(w, r, http.StatusOK, id, nil)
}

// writeAccount answers with the account as it is now, and extra beside it.
func (s *Service) writeAccount(w http.ResponseWriter, r *http.Request, status int, id string, extra map[string]any) {
	snap, err := s.snapshot(r.Context(), httpx.UserID(r.Context()), id)
	if err == nil && len(snap.Accounts) == 0 {
		err = app.ErrNotFound
	}
	if err != nil {
		app.WriteError(w, err)
		return
	}
	body := map[string]any{"account": snap.Accounts[0]}
	for k, v := range extra {
		body[k] = v
	}
	httpx.JSON(w, status, body)
}

// handleRemove is DELETE /api/live/accounts/{id}: the account and everything stored for it.
func (s *Service) handleRemove(w http.ResponseWriter, r *http.Request) {
	tag, err := s.d.DB.Exec(r.Context(), "delete from live_accounts where id::text = $1 and user_id = $2", r.PathValue("id"), httpx.UserID(r.Context()))
	if err == nil && tag.RowsAffected() == 0 {
		err = app.ErrNotFound
	}
	if err != nil {
		app.WriteError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// own is the user's account id of venue. Without an id it is a new one named
// label, or with no label either their first one, made when they have none.
func (s *Service) own(ctx context.Context, uid, id, venue, label string) (row, error) {
	label, err := parseLabel(label, "")
	switch {
	case err != nil:
		return row{}, err
	case id == "" && label != "":
		if id, err = s.insert(ctx, row{UserID: uid, Venue: venue, Label: label}, false); err != nil {
			return row{}, err
		}
	case id == "":
		err := s.d.DB.QueryRow(ctx, "select id::text from live_accounts where user_id = $1 and venue = $2 order by created_at, id limit 1", uid, venue).Scan(&id)
		if errors.Is(err, pgx.ErrNoRows) {
			id, err = s.insert(ctx, row{UserID: uid, Venue: venue, Label: defaultLabels[venue]}, false)
		}
		if err != nil {
			return row{}, err
		}
	}
	rows, err := s.d.DB.Query(ctx, "select "+rowColumns+" from live_accounts where id::text = $1 and user_id = $2", id, uid)
	if err != nil {
		return row{}, err
	}
	a, err := pgx.CollectExactlyOneRow(rows, scanRow)
	if err == nil && a.Venue != venue {
		err = map[string]error{
			VenueManual: bad("Positions by hand go into an account made for them, not into one that is read or imported."),
			VenueImport: bad("Choose an account made from a file: what an exchange answers and what a file holds would count twice."),
		}[venue]
	}
	return a, err
}

// removed turns a write for an account deleted in the same moment into a 404.
func removed(err error) error {
	if gone := (*pgconn.PgError)(nil); errors.As(err, &gone) && gone.Code == "23503" {
		return app.ErrNotFound
	}
	return err
}
