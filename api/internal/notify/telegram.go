package notify

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf16"
)

// Telegram writes to a chat as the user's own bot (made with @BotFather). The
// bot's token is part of every address, so no error may quote one.
type Telegram struct{ Client *http.Client } // nil uses a 10 s client

const telegramHost = "https://api.telegram.org"

var (
	telegramToken = regexp.MustCompile(`^[0-9]{5,20}:[A-Za-z0-9_-]{30,80}$`)
	telegramChat  = regexp.MustCompile(`^(-?[0-9]{1,20}|@[A-Za-z][A-Za-z0-9_]{3,31})$`)
)

func ValidTelegramToken(s string) bool { return telegramToken.MatchString(s) }

// ValidTelegramChat reports whether s is a chat's id, or a public channel's @name.
func ValidTelegramChat(s string) bool { return telegramChat.MatchString(s) }

// TelegramError is Telegram's refusal, in its own words ("Bad Request: chat not found").
type TelegramError struct {
	Code        int
	Description string
	After       time.Duration // how long it asked to wait (429), else 0
}

func (e *TelegramError) Error() string {
	return fmt.Sprintf("telegram: %s (code %d)", e.Description, e.Code)
}

// TelegramChat is where a bot can write.
type TelegramChat struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type telegramChatJSON struct {
	ID        int64  `json:"id"`
	Title     string `json:"title"`
	FirstName string `json:"first_name"`
	LastName  string `json:"last_name"`
	Username  string `json:"username"`
}

func (c telegramChatJSON) chat() TelegramChat {
	name := strings.TrimSpace(c.Title + " " + c.FirstName + " " + c.LastName)
	if c.Username != "" {
		name = strings.TrimSpace(name + " (@" + c.Username + ")")
	}
	return TelegramChat{strconv.FormatInt(c.ID, 10), clipText(strings.Join(strings.Fields(name), " "), 80)}
}

// call makes one Bot API request. Whatever goes wrong, the error is free of the token.
func (t *Telegram) call(ctx context.Context, token, method string, in, out any) error {
	if !ValidTelegramToken(token) {
		return errors.New("not a Telegram bot token")
	}
	body, err := json.Marshal(in)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, telegramHost+"/bot"+token+"/"+method, bytes.NewReader(body))
	if err != nil {
		return errors.New("telegram: could not make the request")
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := pinned(t.Client).Do(req)
	if err != nil {
		err = withoutURL(err)
		return &linkError{"telegram: " + scrub(err.Error(), token), err}
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		err = withoutURL(err)
		return &linkError{"telegram: " + scrub(err.Error(), token), err}
	}
	var reply struct {
		OK          bool            `json:"ok"`
		Result      json.RawMessage `json:"result"`
		Code        int             `json:"error_code"`
		Description string          `json:"description"`
		Parameters  struct {
			RetryAfter int `json:"retry_after"` // seconds
		} `json:"parameters"`
	}
	if json.Unmarshal(raw, &reply) != nil || !reply.OK && reply.Code == 0 {
		if resp.StatusCode == http.StatusOK {
			return fmt.Errorf("telegram: %w", errUnreadable)
		}
		return &StatusError{Service: "telegram", Code: max(resp.StatusCode, http.StatusInternalServerError), Detail: "unreadable reply"} // not Telegram itself: something on the way
	}
	if !reply.OK {
		after := pause(time.Duration(min(max(reply.Parameters.RetryAfter, 0), 1<<20)) * time.Second)
		return &TelegramError{reply.Code, clipText(scrub(reply.Description, token), 200), after}
	}
	if json.Unmarshal(reply.Result, out) != nil {
		return fmt.Errorf("telegram: %w", errUnreadable)
	}
	return nil
}

func scrub(s, token string) string { return strings.ReplaceAll(s, token, "…") }

// Bot is the username of the bot token belongs to.
func (t *Telegram) Bot(ctx context.Context, token string) (string, error) {
	var me struct {
		Username string `json:"username"`
	}
	if err := t.call(ctx, token, "getMe", struct{}{}, &me); err != nil {
		return "", err
	}
	if me.Username == "" {
		return "", errors.New("telegram: the reply names no bot")
	}
	return me.Username, nil
}

// Chats are the chats that wrote to the bot in the last 24 hours (as long as
// Telegram keeps them), newest first, and the one whose message holds code.
// The bot is public, so only that one is known to be the user's.
// ponytail: reads the oldest 100 waiting messages and marks none as read, so another program on the same bot still
// gets them; a bot with more waiting needs its chat id typed in.
func (t *Telegram) Chats(ctx context.Context, token, code string) (list []TelegramChat, mine *TelegramChat, err error) {
	type message struct {
		Text string           `json:"text"`
		Chat telegramChatJSON `json:"chat"`
	}
	var updates []struct {
		Message *message `json:"message"`
		Post    *message `json:"channel_post"`
		Member  *message `json:"my_chat_member"` // the bot was added to a group
	}
	if err := t.call(ctx, token, "getUpdates", map[string]any{"limit": 100, "timeout": 0}, &updates); err != nil {
		return nil, nil, err
	}
	seen := map[string]bool{}
	for i := len(updates) - 1; i >= 0; i-- {
		for _, m := range []*message{updates[i].Message, updates[i].Post, updates[i].Member} {
			if m == nil || m.Chat.ID == 0 {
				continue
			}
			c := m.Chat.chat()
			if code != "" && strings.Contains(m.Text, code) && mine == nil {
				mine = &c
			}
			if !seen[c.ID] {
				seen[c.ID] = true
				list = append(list, c)
			}
		}
	}
	return list, mine, nil
}

// Send writes m to chat as plain text (no markup is parsed, so nothing in a
// title or body can turn into any), its title bold and its link last. It
// returns the chat, named.
func (t *Telegram) Send(ctx context.Context, token, chat string, m Message) (TelegramChat, error) {
	if !ValidTelegramChat(chat) {
		return TelegramChat{}, errors.New("not a Telegram chat id")
	}
	title := clipText(m.Title, 200)
	text := title
	if m.Body != "" {
		text += "\n" + clipText(m.Body, 1500) // Telegram's limit is 4,096 for all of it
	}
	if m.Link != "" {
		text += "\n\n" + m.Link
	}
	var sent struct {
		Chat telegramChatJSON `json:"chat"`
	}
	err := t.call(ctx, token, "sendMessage", map[string]any{
		"chat_id":              chat,
		"text":                 text,
		"entities":             []map[string]any{{"type": "bold", "offset": 0, "length": len(utf16.Encode([]rune(title)))}},
		"link_preview_options": map[string]bool{"is_disabled": true},
		"disable_notification": m.Urgency == "low",
	}, &sent)
	return sent.Chat.chat(), err
}
