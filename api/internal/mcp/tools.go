package mcp

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/vincenttanjaya/Foretrade/api/internal/app"
	"github.com/vincenttanjaya/Foretrade/api/internal/httpx"
	"github.com/vincenttanjaya/Foretrade/api/internal/market"
	"github.com/vincenttanjaya/Foretrade/api/internal/paper"
	"github.com/vincenttanjaya/Foretrade/api/internal/plan"
	"github.com/vincenttanjaya/Foretrade/api/internal/research"
)

// tool is one thing a program can ask for.
type tool struct {
	name, title, description string
	schema                   map[string]any
	paper                    bool // needs ScopePaper: it changes something
	destructive              bool // it takes something away: a program asks its user first
	again                    bool // calling it twice is the same as once
	outside                  bool // it reads markets or news, not only the user's own records
	run                      func(ctx context.Context, c caller, args json.RawMessage) (any, error)
}

func (t tool) allowed(scope string) bool { return !t.paper || scope == ScopePaper }

func (t tool) describe() map[string]any {
	hints := map[string]any{"title": t.title, "readOnlyHint": !t.paper, "openWorldHint": t.outside}
	if t.paper {
		hints["destructiveHint"], hints["idempotentHint"] = t.destructive, t.again
	}
	return map[string]any{"name": t.name, "title": t.title, "description": t.description, "inputSchema": t.schema, "annotations": hints}
}

type content struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

// result is a tools/call answer: the same object as text, for a client that reads only that.
type result struct {
	Content    []content       `json:"content"`
	Structured json.RawMessage `json:"structuredContent,omitempty"`
	IsError    bool            `json:"isError"`
}

// call runs t. What goes wrong is an answer the model can read and act on, not
// a protocol error; the error is only the client leaving.
func (t tool) call(ctx context.Context, c caller, args json.RawMessage) (any, error) {
	refuse := func(msg string) (any, error) { return result{Content: []content{{"text", msg}}, IsError: true}, nil }
	if !t.allowed(c.scope) {
		return refuse("This access token can only read. To let a program change the paper account, make a token that allows paper changes on the web app's Account page, under Security.")
	}
	if len(args) == 0 || string(args) == "null" {
		args = json.RawMessage("{}")
	}
	if httpx.HasNUL(args) {
		return refuse("Text can't contain a NUL character.")
	}
	v, err := t.run(ctx, c, args)
	if err != nil {
		if errors.Is(err, context.Canceled) {
			return nil, err
		}
		return refuse(explain(err))
	}
	b, err := json.Marshal(v)
	if err != nil {
		return refuse(explain(err))
	}
	b = shorten(b)
	return result{Content: []content{{"text", string(b)}}, Structured: b}, nil
}

// bind reads a tool's arguments into T, refusing a name it doesn't know.
func bind[T any](f func(ctx context.Context, c caller, in T) (any, error)) func(context.Context, caller, json.RawMessage) (any, error) {
	return func(ctx context.Context, c caller, args json.RawMessage) (any, error) {
		var in T
		dec := json.NewDecoder(bytes.NewReader(args))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&in); err != nil {
			var typ *json.UnmarshalTypeError
			switch {
			case errors.As(err, &typ) && typ.Field != "":
				return nil, bad("%s has the wrong type.", typ.Field)
			case strings.HasPrefix(err.Error(), "json: unknown field"):
				return nil, bad("There is no argument called %s.", strings.TrimPrefix(err.Error(), "json: unknown field "))
			}
			return nil, bad("The arguments must be one JSON object that fits the tool's schema.")
		}
		return f(ctx, c, in)
	}
}

func bad(format string, a ...any) error { return &app.BadRequest{Msg: fmt.Sprintf(format, a...)} }

// explain is err in words for the model: what the same error says on the web.
func explain(err error) string {
	var size *plan.BadRequest
	switch {
	case errors.As(err, &size):
		return size.Msg
	case errors.Is(err, paper.ErrNoPosition):
		return "There is no open paper position in that market."
	case errors.Is(err, paper.ErrPositionChanged), errors.Is(err, paper.ErrLevelsChanged):
		return "The paper position changed in the meantime. Read positions again."
	case errors.Is(err, context.DeadlineExceeded):
		return "This took too long and was stopped. Try again shortly."
	}
	w := &sink{h: http.Header{}}
	app.WriteError(w, err)
	var body struct{ Error struct{ Message string } }
	if json.Unmarshal(w.body.Bytes(), &body) != nil || body.Error.Message == "" {
		return "Something went wrong."
	}
	return body.Error.Message
}

// sink catches the error body app.WriteError writes, so one place words every error.
type sink struct {
	h    http.Header
	body bytes.Buffer
}

func (s *sink) Header() http.Header         { return s.h }
func (s *sink) WriteHeader(int)             {}
func (s *sink) Write(b []byte) (int, error) { return s.body.Write(b) }

// shorten rounds every number of valid JSON to nine significant digits:
// 0.30000000000000004 costs the model more than it tells. Text stays as it is.
func shorten(b []byte) []byte {
	out := make([]byte, 0, len(b))
	for i := 0; i < len(b); {
		switch c := b[i]; {
		case c == '"':
			j := i + 1
			for b[j] != '"' {
				if b[j] == '\\' {
					j++
				}
				j++
			}
			out, i = append(out, b[i:j+1]...), j+1
		case c == '-' || c >= '0' && c <= '9':
			j := i + 1
			for j < len(b) && strings.IndexByte("+-.eE0123456789", b[j]) >= 0 {
				j++
			}
			n := b[i:j]
			if x, err := strconv.ParseFloat(string(n), 64); err == nil && len(n) > 10 && bytes.ContainsAny(n, ".eE") {
				if x, err = strconv.ParseFloat(strconv.FormatFloat(x, 'g', 9, 64), 64); err == nil {
					n, _ = json.Marshal(x)
				}
			}
			out, i = append(out, n...), j
		default:
			out, i = append(out, c), i+1
		}
	}
	return out
}

// Schema helpers.

func object(props map[string]any, required ...string) map[string]any {
	s := map[string]any{"type": "object", "properties": props, "additionalProperties": false}
	if len(required) > 0 {
		s["required"] = required
	}
	return s
}

func text(about string) map[string]any { return map[string]any{"type": "string", "description": about} }
func number(about string) map[string]any {
	return map[string]any{"type": "number", "description": about}
}
func whole(about string, low, high int) map[string]any {
	return map[string]any{"type": "integer", "minimum": low, "maximum": high, "description": about}
}
func flag(about string) map[string]any {
	return map[string]any{"type": "boolean", "description": about}
}
func choice(about string, of ...string) map[string]any {
	return map[string]any{"type": "string", "enum": of, "description": about}
}
func several(about string, most int, item map[string]any) map[string]any {
	return map[string]any{"type": "array", "maxItems": most, "items": item, "description": about}
}

var symbolArg = text("A market's symbol in Foretrade, such as NVDA, SMSN, BTC or SP500.")

// known is the market called symbol.
func known(symbol string) (market.AssetInfo, error) {
	info, ok := market.Lookup(symbol)
	if !ok {
		return info, bad("Foretrade has no market called %q.", clip(strings.TrimSpace(symbol), 20))
	}
	return info, nil
}

// orderSide is side as an order names it; a program may say it either way.
func orderSide(side string) (string, error) {
	switch strings.ToLower(side) {
	case "long", "buy":
		return "buy", nil
	case "short", "sell":
		return "sell", nil
	}
	return "", bad("side must be long or short.")
}

// theirs marks text others wrote, or that may hold theirs, as data. "" stays "".
func theirs(s string, most int) string {
	if s = strings.TrimSpace(s); s == "" {
		return ""
	}
	return research.Untrusted(clip(s, most))
}

// link is an article's address, "" where it is too long to be only that.
func link(url string) string {
	if len(url) > 1000 {
		return ""
	}
	return url
}

func clip(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	return string([]rune(s)[:n-1]) + "…"
}

func round2(x float64) float64 { return math.Round(x*100) / 100 }

// pct is the move from a to b in percent, nil where it can't be said.
func pct(a, b float64) *float64 {
	if !(a > 0) || math.IsNaN(b) || math.IsInf(b, 0) {
		return nil
	}
	return new(round2((b/a - 1) * 100))
}

func side(qty float64) string {
	if qty < 0 {
		return "short"
	}
	return "long"
}

// limit is n, or def without one, up to most.
func limit(n, def, most int) (int, error) {
	if n < 0 || n > most {
		return 0, bad("limit must be 1 to %d.", most)
	}
	return cmp.Or(n, def), nil
}
