package notify

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/vincenttanjaya/Foretrade/api/internal/notify/notifytest"
)

const token = notifytest.Token

func TestTelegramShapes(t *testing.T) {
	for s, ok := range map[string]bool{token: true, "": false, "1234567890": false, token + "/../x": false, "a" + token: false, token + "?": false, token + "\n": false} {
		if ValidTelegramToken(s) != ok {
			t.Errorf("token %q", s)
		}
	}
	for s, ok := range map[string]bool{"42": true, "-1001234567890": true, "@my_channel": true, "": false, "me": false, "@x": false, "4 2": false} {
		if ValidTelegramChat(s) != ok {
			t.Errorf("chat %q", s)
		}
	}
}

// The bot names itself, finds the chat that sent the code among strangers',
// and writes plain text whose markup-looking parts stay text.
func TestTelegram(t *testing.T) {
	ctx, fake := context.Background(), notifytest.NewTelegram(t)
	tg := &Telegram{Client: fake.Client}
	if bot, err := tg.Bot(ctx, token); err != nil || bot != "foretrade_test_bot" {
		t.Fatalf("bot %q %v", bot, err)
	}
	fake.Write(7, "Stranger", "/start")
	fake.Write(42, "Sam", "/start c0de")
	fake.Write(7, "Stranger", "hello?")
	list, mine, err := tg.Chats(ctx, token, "c0de")
	if err != nil || len(list) != 2 || list[0].Name != "Stranger" || mine == nil || mine.ID != "42" || mine.Name != "Sam" {
		t.Fatalf("chats %v %v %v", list, mine, err)
	}
	if _, mine, _ := tg.Chats(ctx, token, "other"); mine != nil {
		t.Fatalf("no chat sent that code, got %v", mine)
	}
	if _, mine, _ := tg.Chats(ctx, token, ""); mine != nil {
		t.Fatalf("no code is nobody's, got %v", mine)
	}

	m := Message{Title: "📈 <b>SOL</b> *fell*", Body: "Now $1 & _more_", Link: "https://trade.example.com/automations?a=1&b=2", Urgency: "low"}
	if chat, err := tg.Send(ctx, token, "42", m); err != nil || chat.Name != "Sam" {
		t.Fatalf("send %v %v", chat, err)
	}
	got := fake.Take()
	if len(got) != 1 || got[0]["text"] != m.Title+"\n"+m.Body+"\n\n"+m.Link || got[0]["parse_mode"] != nil || got[0]["disable_notification"] != true || got[0]["chat_id"] != "42" {
		t.Fatalf("message %v", got)
	}
	if bold := got[0]["entities"].([]any)[0].(map[string]any); bold["offset"] != 0.0 || bold["length"] != 20.0 { // UTF-16: the emoji is two
		t.Fatalf("bold %v", bold)
	}
	if _, err := tg.Send(ctx, token, "42/../x", m); err == nil {
		t.Fatal("a chat that is none")
	}
}

// The token is in every request's address: no error may repeat it.
func TestTelegramErrors(t *testing.T) {
	ctx, fake := context.Background(), notifytest.NewTelegram(t)
	tg := &Telegram{Client: fake.Client}
	fake.Refuse("Forbidden: bot was blocked by the user")
	var refused *TelegramError
	if _, err := tg.Send(ctx, token, "42", Message{Title: "x"}); !errors.As(err, &refused) || refused.Code != 403 || !strings.Contains(err.Error(), "blocked by the user") {
		t.Fatalf("blocked: %v", err)
	}
	other := "9876543210:BBothertokenothertokenothertoken00"
	if _, err := tg.Bot(ctx, other); !errors.As(err, &refused) || refused.Code != 401 || strings.Contains(err.Error(), other) {
		t.Fatalf("unknown token: %v", err)
	}
	for name, rt := range map[string]roundTrip{
		"down": func(r *http.Request) (*http.Response, error) {
			return nil, errors.New("dial " + r.URL.String() + ": refused")
		},
		"redirect": func(r *http.Request) (*http.Response, error) {
			return &http.Response{StatusCode: 302, Header: http.Header{"Location": {"https://evil.example" + r.URL.Path}}, Body: http.NoBody}, nil
		},
	} {
		calls := 0
		down := &Telegram{Client: &http.Client{Transport: roundTrip(func(r *http.Request) (*http.Response, error) { calls++; return rt(r) })}}
		if _, err := down.Bot(ctx, token); err == nil || strings.Contains(err.Error(), token) || calls != 1 {
			t.Errorf("%s: %v after %d calls", name, err, calls)
		}
	}
	if _, err := tg.Bot(ctx, "not a token"); err == nil {
		t.Error("a malformed token was sent")
	}
}

// A Lark webhook that cannot be reached is not written into the logs either.
func TestLarkErrorHidesTheWebhook(t *testing.T) {
	l := &Lark{Client: &http.Client{Transport: roundTrip(func(*http.Request) (*http.Response, error) { return nil, errors.New("connection refused") })}}
	err := l.Send(context.Background(), "https://open.larksuite.com/open-apis/bot/v2/hook/0a1b2c3d-4e5f", "", Message{Title: "x"})
	if err == nil || strings.Contains(err.Error(), "0a1b2c3d") || !strings.Contains(err.Error(), "connection refused") {
		t.Fatalf("%v", err)
	}
}

// Nor is a message carried on to another host: a 307 would repeat its body there.
func TestLarkFollowsNoRedirect(t *testing.T) {
	var hosts []string
	l := &Lark{Client: &http.Client{Transport: roundTrip(func(r *http.Request) (*http.Response, error) {
		hosts = append(hosts, r.URL.Host)
		return &http.Response{StatusCode: 307, Header: http.Header{"Location": {"https://evil.example/"}}, Body: http.NoBody, Request: r}, nil
	})}}
	err := l.Send(context.Background(), "https://open.larksuite.com/open-apis/bot/v2/hook/0a1b2c3d-4e5f", "", Message{Title: "x"})
	if err == nil || len(hosts) != 1 {
		t.Fatalf("%v after asking %v", err, hosts)
	}
}
