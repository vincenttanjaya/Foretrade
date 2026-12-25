package alerts

import (
	"context"
	"crypto/rand"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/vincenttanjaya/Foretrade/api/internal/app"
	"github.com/vincenttanjaya/Foretrade/api/internal/httpx"
	"github.com/vincenttanjaya/Foretrade/api/internal/notify"
)

// Telegram through the user's own bot (contract "Notification channels"). A
// bot is public: anyone who finds its name can write to it. So Foretrade asks
// for a one-time code in the first message, and otherwise lets the user pick
// the chat by name; it never takes whichever chat wrote first.

type telegramLink struct {
	token            string // "" when it can't be opened
	hint, bot, code  string
	chatID, chatName *string
	enabled          bool
	since            time.Time
}

func telegramAAD(userID string) string { return "telegram:" + userID }

// readTelegram is the user's link; nil when they have none.
func readTelegram(ctx context.Context, d *app.Deps, userID string) (*telegramLink, error) {
	var l telegramLink
	var sealed []byte
	err := d.DB.QueryRow(ctx, "select token, token_hint, bot, code, chat_id, chat_name, enabled, since from telegram_links where user_id = $1", userID).
		Scan(&sealed, &l.hint, &l.bot, &l.code, &l.chatID, &l.chatName, &l.enabled, &l.since)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if plain, _, err := d.Secrets.Open(sealed, telegramAAD(userID)); err == nil {
		l.token = string(plain)
	}
	return &l, nil
}

func telegramClient(d *app.Deps) *notify.Telegram {
	if d.Telegram != nil {
		return d.Telegram
	}
	return &notify.Telegram{}
}

// writeTelegramError answers a failed call in words the user can act on.
func writeTelegramError(w http.ResponseWriter, err error) {
	var t *notify.TelegramError
	if !errors.As(err, &t) {
		slog.Warn("telegram", "err", err)
		httpx.Error(w, http.StatusBadGateway, "upstream", "Telegram can't be reached from this server right now. Try again shortly.")
		return
	}
	msg := "Telegram refused: " + t.Description
	switch {
	case t.Code == 401 || t.Code == 404:
		msg = "Telegram doesn't know this token. Copy it again from @BotFather."
	case t.Code == 409:
		msg = "Another program is already reading this bot's messages. Make a new bot for Foretrade, or enter the chat ID yourself."
	case strings.Contains(t.Description, "chat not found"), t.Code == 403:
		msg = "The bot can't write to this chat. Open the bot in Telegram, press Start, then try again."
	}
	app.WriteError(w, bad("%s", msg))
}

// saveTelegram takes a new bot's token, or a chat ID the user entered or picked.
func (h *handler) saveTelegram(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Token  string `json:"token"`
		ChatID string `json:"chatId"`
	}
	if err := httpx.Decode(w, r, &in); err != nil {
		app.WriteError(w, bad("%s", err.Error()))
		return
	}
	ctx, uid := r.Context(), httpx.UserID(r.Context())
	token, chat := strings.TrimSpace(in.Token), strings.TrimSpace(in.ChatID)
	switch {
	case !h.d.Secrets.Ready():
		app.WriteError(w, bad(noSecretKey))
		return
	case token == "" && chat == "":
		app.WriteError(w, bad("Paste the token @BotFather gave you, or enter a chat ID."))
		return
	case token != "" && !notify.ValidTelegramToken(token):
		app.WriteError(w, bad("Paste the whole token @BotFather gave you. It looks like 1234567890:AAH…"))
		return
	case chat != "" && !notify.ValidTelegramChat(chat):
		app.WriteError(w, bad("A chat ID is a number, like 123456789 or -1001234567890."))
		return
	case !allow("telegram "+uid, time.Second):
		tooSoon(w)
		return
	}
	if token != "" {
		bot, err := telegramClient(h.d).Bot(ctx, token)
		if err != nil {
			writeTelegramError(w, err)
			return
		}
		sealed, err := h.d.Secrets.Seal([]byte(token), telegramAAD(uid))
		if err != nil {
			app.WriteError(w, err)
			return
		}
		if _, err := h.d.DB.Exec(ctx, `insert into telegram_links (user_id, token, token_hint, bot, code) values ($1, $2, $3, $4, $5)
			on conflict (user_id) do update set token = excluded.token, token_hint = excluded.token_hint, bot = excluded.bot, code = excluded.code,
				chat_id = null, chat_name = null, enabled = false`, uid, sealed, "…"+token[len(token)-4:], bot, rand.Text()); err != nil {
			app.WriteError(w, err)
			return
		}
	}
	if chat != "" {
		l, ok := h.openTelegram(w, r)
		if !ok || !h.connectTelegram(w, r, l, chat) {
			return
		}
	}
	h.getChannels(w, r)
}

// findTelegram looks for the chat that sent the bot its code and connects it.
// Without one it lists who has written, for the user to say which is theirs.
func (h *handler) findTelegram(w http.ResponseWriter, r *http.Request) {
	ctx, uid := r.Context(), httpx.UserID(r.Context())
	if !allow("telegram "+uid, time.Second) {
		tooSoon(w)
		return
	}
	l, ok := h.openTelegram(w, r)
	if !ok {
		return
	}
	list, mine, err := telegramClient(h.d).Chats(ctx, l.token, l.code)
	if err != nil {
		writeTelegramError(w, err)
		return
	}
	if mine != nil {
		if !h.connectTelegram(w, r, l, mine.ID) {
			return
		}
		list = nil
	}
	c, err := h.channels(ctx, uid)
	if err != nil {
		app.WriteError(w, err)
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"channels": c, "chats": append([]notify.TelegramChat{}, list[:min(len(list), 10)]...)})
}

// openTelegram is the caller's link with a token that opens; it answers when there is none.
func (h *handler) openTelegram(w http.ResponseWriter, r *http.Request) (*telegramLink, bool) {
	l, err := readTelegram(r.Context(), h.d, httpx.UserID(r.Context()))
	switch {
	case err != nil:
		app.WriteError(w, err)
	case l == nil:
		app.WriteError(w, bad("Paste your bot's token first."))
	case l.token == "":
		app.WriteError(w, bad("The saved bot token can't be read any more. Paste it again."))
	default:
		return l, true
	}
	return nil, false
}

// connectTelegram writes a first message to chat and, once it arrives, turns
// Telegram on from now. A token replaced meanwhile wins.
func (h *handler) connectTelegram(w http.ResponseWriter, r *http.Request, l *telegramLink, chat string) bool {
	ctx := r.Context()
	to, err := telegramClient(h.d).Send(ctx, l.token, chat, message(h.d, "Foretrade is connected", "Your notifications will arrive here.", "/account"))
	if err != nil {
		writeTelegramError(w, err)
		return false
	}
	tag, err := h.d.DB.Exec(ctx, "update telegram_links set chat_id = $3, chat_name = $4, enabled = true, since = clock_timestamp() where user_id = $1 and code = $2",
		httpx.UserID(ctx), l.code, chat, to.Name)
	if err == nil && tag.RowsAffected() == 0 {
		err = &app.Conflict{Msg: "The bot was changed meanwhile. Reload the page."}
	}
	if err != nil {
		app.WriteError(w, err)
		return false
	}
	return true
}

func (h *handler) removeTelegram(w http.ResponseWriter, r *http.Request) {
	if _, err := h.d.DB.Exec(r.Context(), "delete from telegram_links where user_id = $1", httpx.UserID(r.Context())); err != nil {
		app.WriteError(w, err)
		return
	}
	h.getChannels(w, r)
}
