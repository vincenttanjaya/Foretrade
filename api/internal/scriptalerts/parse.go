package scriptalerts

import (
	"encoding/json"
	"errors"
	"io"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

const (
	maxRaw      = 4000 // characters of a message kept to show
	maxNote     = 200
	maxTicker   = 40
	statusOK    = "ok"
	statusNoMap = "unknown_symbol"
	statusBad   = "not_understood"
)

// parsed is what one alert message says.
type parsed struct {
	Status   string // ok | unknown_symbol (not in Foretrade) | not_understood
	Symbol   string // Foretrade's symbol; "" unless ok
	Ticker   string // the symbol as the sender names it, prefix included; "" when none was read
	Action   string // buy | sell | close; "" when none was read
	Price    *float64
	Interval string
	Note     string
	SentAt   *time.Time
	Reason   string // why it is not ok, for the user
}

func notUnderstood(reason string) parsed { return parsed{Status: statusBad, Reason: reason} }

// clean makes a message safe to store and show: valid UTF-8 with no control
// characters but line breaks and tabs, and no bidirectional overrides, which
// can make text read as something else.
func clean(raw string) string {
	s := strings.Map(func(r rune) rune {
		switch {
		case r == '\n' || r == '\t':
			return r
		case unicode.IsControl(r), r >= 0x202A && r <= 0x202E, r >= 0x2066 && r <= 0x2069, r == 0xFEFF, r == 0x200E, r == 0x200F:
			return -1
		}
		return r
	}, strings.ToValidUTF8(raw, "\uFFFD"))
	return strings.TrimSpace(s)
}

// line is clean text on one line of at most n characters.
func line(s string, n int) string { return clip(strings.Join(strings.Fields(clean(s)), " "), n) }

func clip(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	return string([]rune(s)[:n-1]) + "…"
}

// placeholder is a sender's {{…}}. One that arrives was not filled in.
var placeholder = regexp.MustCompile(`\{\{[^{}]{1,60}\}\}`)

func unfilled(s string) (reason string, found bool) {
	p := placeholder.FindString(s)
	if p == "" {
		return "", false
	}
	why := p + " was not filled in. "
	switch name := strings.ToLower(strings.TrimSpace(strings.Trim(p, "{}"))); {
	case strings.HasPrefix(name, "strategy."):
		return why + "It works only in an alert on a TradingView strategy. In any other alert write buy, sell or close there.", true
	case name == "ticker" || name == "exchange":
		return why + "It is TradingView's. OpenMarket's name for the symbol is {{symbol}}.", true
	case name == "symbol":
		return why + "It is OpenMarket's. TradingView's name for it is {{ticker}}.", true
	}
	return why + "Check its spelling, and that the message is in the alert's own message or note.", true
}

const (
	maxDepth  = 5   // objects, lists and strings holding JSON, one inside the other
	maxValues = 200 // of one message
)

// parse reads one message, already clean: the documented JSON, JSON that has
// it or a clear line of text somewhere inside, or such a line itself. It
// guesses nothing.
func parse(message string) parsed {
	if message == "" {
		return notUnderstood("The message is empty.")
	}
	if !looksJSON(message) {
		return parseText(message)
	}
	v, err := decode(message)
	if err != nil {
		return badJSON(message)
	}
	f := finder{left: maxValues}
	f.walk(v, nil, "", 0)
	return f.result()
}

func looksJSON(s string) bool {
	return strings.HasPrefix(s, "[{") || strings.HasPrefix(s, "{") && !strings.HasPrefix(s, "{{")
}

func badJSON(message string) parsed {
	if reason, ok := unfilled(message); ok {
		return notUnderstood(reason)
	}
	return notUnderstood("This looks like JSON but can't be read. Copy the message from the setup steps again, and keep the quotes around every value.")
}

// decode is the one JSON value in s.
func decode(s string) (v any, err error) {
	dec := json.NewDecoder(strings.NewReader(s))
	dec.UseNumber()
	if err = dec.Decode(&v); err != nil {
		return nil, err
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return nil, errors.New("more than one JSON value")
	}
	return v, nil
}

// finder looks through a sender's own JSON for the user's message. OpenMarket
// puts an alert's text inside its own details (docs.traderspost.io/docs/learn/signal-sources/openmarket)
// and does not publish their names, so no field is known by name: a value
// counts only when it is itself the documented JSON or a clear line of text.
// ponytail: name the fields here once a real OpenMarket alert has shown them.
type finder struct {
	left    int
	signals []parsed // from the documented JSON
	texts   []parsed // from lines of text
	failed  []parsed // what tried to be either
}

// fieldNames are the documented JSON's, with the other names accepted for them.
var fieldNames = set("symbol", "ticker", "exchange", "action", "side", "price", "close", "interval", "timeframe", "time", "note")

// aboutAlert are the parts of a field's name that say it describes the alert or
// its script rather than what the user wrote to be sent: a script called "Long
// NVDA" is no signal.
var aboutAlert = []string{"name", "title", "script", "indicator", "strategy", "condition", "description", "author"}

// walk visits one value; outer is the nearest enclosing object that names a symbol.
func (f *finder) walk(v any, outer map[string]string, key string, depth int) {
	if f.left--; f.left < 0 || depth > maxDepth {
		return
	}
	switch v := v.(type) {
	case map[string]any:
		fields := scalars(v)
		ours := true
		for k := range fields {
			ours = ours && fieldNames[k]
		}
		if first(fields, "action", "side") != "" || ours && len(fields) > 0 {
			f.add(&f.signals, fromFields(fields, outer))
		}
		if first(fields, "symbol", "ticker") != "" {
			outer = fields
		}
		for _, k := range slices.Sorted(maps.Keys(v)) {
			f.walk(v[k], outer, strings.ToLower(k), depth+1)
		}
	case []any:
		for _, x := range v {
			f.walk(x, outer, key, depth+1)
		}
	case string:
		text := clean(v)
		if looksJSON(text) {
			if inner, err := decode(text); err == nil {
				f.walk(inner, outer, key, depth+1)
			} else {
				f.failed = append(f.failed, badJSON(text))
			}
			return
		}
		if fieldNames[key] && key != "note" || slices.ContainsFunc(aboutAlert, func(part string) bool { return strings.Contains(key, part) }) {
			return
		}
		if p := parseText(text); p.Status != statusBad {
			f.add(&f.texts, p)
		} else if _, ok := unfilled(text); ok {
			f.failed = append(f.failed, p)
		}
	}
}

// add keeps p once: the same symbol and action said twice is one signal.
func (f *finder) add(list *[]parsed, p parsed) {
	if p.Status == statusBad {
		f.failed = append(f.failed, p)
		return
	}
	i := slices.IndexFunc(*list, func(x parsed) bool {
		return x.Action == p.Action && x.Symbol == p.Symbol && (p.Symbol != "" || x.Ticker == p.Ticker)
	})
	if i < 0 {
		*list = append(*list, p)
	} else {
		(*list)[i] = p // the inner one is the user's own
	}
}

func (f *finder) result() parsed {
	found := f.signals
	if len(found) == 0 && len(f.failed) == 0 { // a broken message is not made up for by a sentence near it
		found = f.texts
	}
	switch {
	case f.left < 0:
		return notUnderstood("The message holds too many values to look through. Send only the JSON message from the setup steps.")
	case len(found) == 1:
		return found[0]
	case len(found) > 1:
		return notUnderstood("The message holds more than one signal. Send one signal per alert.")
	case len(f.failed) > 0:
		return f.failed[len(f.failed)-1]
	}
	return notUnderstood("No signal found in this JSON. Put the JSON message from the setup steps in the alert's own message or note.")
}

// fromFields reads the documented JSON. A message that names no symbol is about
// the one of the alert it came in (outer), as other receivers of OpenMarket's alerts read it.
func fromFields(fields, outer map[string]string) parsed {
	ticker, exchange := first(fields, "symbol", "ticker"), fields["exchange"]
	if ticker == "" && outer != nil {
		ticker, exchange = first(outer, "symbol", "ticker"), outer["exchange"]
	}
	action := first(fields, "action", "side")
	p := parsed{Interval: interval(first(fields, "interval", "timeframe")), Note: line(fields["note"], maxNote),
		Price: number(first(fields, "price", "close")), SentAt: when(fields["time"])}
	for _, v := range []string{ticker, exchange, action} {
		if reason, ok := unfilled(v); ok {
			p.Status, p.Reason = statusBad, reason
			return p
		}
	}
	p.Ticker = label(exchange, ticker)
	verb := actionOf(action)
	switch {
	case ticker == "":
		p.Status, p.Reason = statusBad, `The message has no "symbol".`
	case p.Ticker == "":
		p.Status, p.Reason = statusBad, `"symbol" and "exchange" do not make a symbol: `+line(exchange+" "+ticker, 60)
	case action == "":
		p.Status, p.Reason = statusBad, `The message has no "action". Write buy, sell or close.`
	case verb == "":
		p.Status, p.Reason = statusBad, `"action" must be buy, sell or close, not `+line(action, 60)
	default:
		p.Action = verb
		p.place(resolve(exchange, ticker))
	}
	return p
}

// place records the outcome of resolve on a message whose action was read.
func (p *parsed) place(symbol string, m match, reason string) {
	switch m {
	case matched:
		p.Status, p.Symbol = statusOK, symbol
	case unclear:
		p.Status, p.Reason = statusBad, reason
	default:
		p.Status, p.Reason = statusNoMap, reason
	}
}

// scalars are an object's own values as text under lower-case names.
func scalars(in map[string]any) map[string]string {
	out := make(map[string]string, len(in))
	for _, k := range slices.Sorted(maps.Keys(in)) { // sorted: "symbol" wins over "Symbol"
		switch v := in[k].(type) {
		case string:
			out[strings.ToLower(k)] = clean(v)
		case json.Number:
			out[strings.ToLower(k)] = v.String()
		}
	}
	return out
}

func first(fields map[string]string, names ...string) string {
	for _, n := range names {
		if v := fields[n]; v != "" {
			return v
		}
	}
	return ""
}

var tickerPattern = regexp.MustCompile(`^[0-9A-Z.:!_/&-]+$`)

// label is the symbol as the sender shows it, "BINANCE:BTCUSDT", or "" when
// it is not one.
func label(exchange, ticker string) string {
	exchange, ticker = split(exchange, ticker)
	if exchange != "" && ticker != "" {
		ticker = exchange + ":" + ticker
	}
	if len(ticker) > maxTicker || !tickerPattern.MatchString(ticker) {
		return ""
	}
	return ticker
}

// number reads a positive price; anything else (NaN from a script, a word, an
// unfilled placeholder) is no price.
func number(s string) *float64 {
	if grouped.MatchString(s) {
		s = strings.ReplaceAll(s, ",", "")
	}
	f, err := strconv.ParseFloat(s, 64)
	if err != nil || !(f >= 1e-12 && f <= 1e15) {
		return nil
	}
	return &f
}

var grouped = regexp.MustCompile(`^\d{1,3}(,\d{3})+(\.\d+)?$`)

var intervalPattern = regexp.MustCompile(`^[0-9A-Za-z]{1,10}$`)

func interval(s string) string {
	if !intervalPattern.MatchString(s) {
		return ""
	}
	return s
}

// when reads a time as RFC 3339 (TradingView's {{time}}) or Unix seconds or milliseconds.
func when(s string) *time.Time {
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		n, err := strconv.ParseInt(s, 10, 64)
		switch {
		case err != nil:
			return nil
		case n > 1e11:
			t = time.UnixMilli(n)
		default:
			t = time.Unix(n, 0)
		}
	}
	if t.Year() < 2000 || t.Year() > 2100 {
		return nil
	}
	t = t.UTC()
	return &t
}

// closes and fillers are the words an action field may hold besides buy, long,
// sell and short: "exit long", "long entry", "sell_to_open", "close_position".
var (
	closes  = set("close", "exit", "cover", "flat", "flatten")
	fillers = set("enter", "entry", "open", "go", "to", "position", "order", "signal", "strong", "market")
)

// actionOf reads the "action" field, in which every word must be known. Any
// word for getting out makes it a close, whichever side it names ("buy to cover").
func actionOf(field string) string {
	action, out := "", false
	for _, w := range strings.FieldsFunc(strings.ToLower(field), func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) }) {
		switch v := verbs[w]; {
		case closes[w]:
			out = true
		case v != "" && action != "" && v != action:
			return ""
		case v != "":
			action = v
		case !fillers[w]:
			return ""
		}
	}
	if out {
		return "close"
	}
	return action
}

var (
	verbs = map[string]string{"buy": "buy", "long": "buy", "sell": "sell", "short": "sell"}
	// unsure are words that turn an action around, make it conditional or report
	// something already done ("don't buy", "long closed", "short squeeze"): with
	// one of them no action is read.
	unsure = set("not", "no", "don't", "dont", "never", "avoid", "ignore", "cancel", "canceled", "cancelled", "closed", "closing", "exited",
		"exiting", "stopped", "cover", "covered", "flat", "if", "when", "unless", "until", "or", "wait", "watch", "maybe", "squeeze", "interest", "term", "overbought", "oversold")
	// "Close" is an order before one of these or a symbol, or as the last word;
	// the bar's price around one of those; and unsure anywhere else.
	closeWhat   = set("long", "short", "position", "positions", "trade", "order", "all", "now")
	closeBefore = set("the", "at", "on", "daily", "weekly", "hourly", "monthly", "bar", "candle", "last", "previous", "prior", "above", "below", "over", "under")
	closeAfter  = set("above", "below", "over", "under", "is", "price", "crosses", "crossing", "crossed", "higher", "lower")

	textPrice = regexp.MustCompile(`(?i)\b(?:price|close)\s*[:=]?\s*\$?(\d[\d,]*(?:\.\d+)?)(%?)`)
)

// verbOf is the one action a text names in whole words. "Close long" and "exit
// short" are closes; any other mix is ambiguous.
func verbOf(text string) (verb string, ambiguous bool) {
	words := strings.FieldsFunc(strings.ReplaceAll(text, "’", "'"), func(r rune) bool { // "sell-off" and "long-term" are other words
		return !unicode.IsLetter(r) && !unicode.IsDigit(r) && r != '-' && r != '\''
	})
	at := func(i int) string {
		if i < 0 || i >= len(words) {
			return ""
		}
		return strings.ToLower(words[i])
	}
	seen, out := map[string]bool{}, false
	for i := range words {
		w, next := at(i), at(i+1)
		switch {
		case unsure[w]:
			return "", true
		case w == "exit":
			out = true
		case w == "close":
			switch {
			case closeBefore[at(i-1)], closeAfter[next], next != "" && next[0] >= '0' && next[0] <= '9' && !strings.ContainsFunc(next, unicode.IsLetter):
				// the bar's close
			case next == "", closeWhat[next], len(next) > 1 && words[i+1] == strings.ToUpper(next), isPair(next):
				out = true
			default:
				return "", true
			}
		case verbs[w] != "":
			seen[w] = true
		}
	}
	if out {
		if seen["buy"] || seen["sell"] || seen["long"] && seen["short"] {
			return "", true
		}
		return "close", false
	}
	for w := range seen {
		if verb != "" && verbs[w] != verb {
			return "", true
		}
		verb = verbs[w]
	}
	return verb, false
}

func isPair(s string) bool { _, ok := pairBase(strings.ToUpper(s)); return ok }

func parseText(message string) parsed {
	reason, hadPlaceholder := unfilled(message)
	text := placeholder.ReplaceAllString(message, " ")
	fail := func(why string) parsed {
		if hadPlaceholder { // the likelier cause
			why = reason
		}
		return notUnderstood(why)
	}
	verb, ambiguous := verbOf(text)
	switch {
	case ambiguous:
		return fail("The text can be read as more than one action. Use the JSON message from the setup steps.")
	case verb == "":
		return fail("No action found. Say buy, sell or close, or use the JSON message from the setup steps.")
	}
	p := parsed{Action: verb}
	if m := textPrice.FindStringSubmatch(text); m != nil && m[2] == "" {
		p.Price = number(m[1])
	}
	names := symbolsIn(text)
	switch len(names) {
	case 0:
		return fail("No symbol found. Write it with its exchange, for example NASDAQ:NVDA or BINANCE:BTCUSDT, or use the JSON message from the setup steps.")
	case 1:
		p.Ticker = names[0].ticker
		p.place(names[0].symbol, names[0].match, names[0].reason)
		return p
	}
	return fail("The text names more than one symbol. Use the JSON message from the setup steps.")
}

// named is a symbol found in plain text.
type named struct {
	ticker, symbol, reason string
	match                  match
}

// symbolsIn lists the different symbols a text names. A name with its
// exchange, its quote currency or a listing's suffix counts in any case; a bare
// ticker only in capitals, and one that could be a word or another company
// only when nothing clearer is there.
func symbolsIn(text string) []named {
	var clear, vague []named
	add := func(list *[]named, n named) {
		if !slices.ContainsFunc(*list, func(x named) bool {
			return x.ticker == n.ticker || n.match == matched && x.symbol == n.symbol
		}) {
			*list = append(*list, n)
		}
	}
	for tok := range strings.FieldsFuncSeq(text, func(r rune) bool { return unicode.IsSpace(r) || strings.ContainsRune(`,;()[]{}<>"'|`, r) }) {
		tok = strings.TrimLeft(strings.TrimRight(tok, ".:!?-/_"), "$#.:-/_")
		up := strings.ToUpper(tok)
		if len(up) < 2 || label("", up) == "" {
			continue
		}
		ex, rest, prefix := strings.Cut(up, ":")
		base, pair := pairBase(up)
		switch {
		case prefix:
			ex = feedSuffix.ReplaceAllString(ex, "")
			if _, stock := venues[ex]; !stock && !perpVenues[ex] && !otherVenues[ex] || rest == "" {
				continue // "Price:65000", "Signal:BUY"
			}
		case pair:
			if _, m, _ := resolve("", up); m != matched && (tok != up || !strings.ContainsFunc(base, unicode.IsLetter)) {
				continue // "100USD" is an amount
			}
		case strings.Contains(up, "."):
			if _, m, _ := bare(up); m != matched {
				continue // a decimal, an abbreviation
			}
		default:
			if tok != up {
				continue
			}
			sym, m, reason := bare(up)
			if m == matched && !words[up] {
				add(&clear, named{up, sym, reason, m})
			} else if m == matched {
				add(&vague, named{up, "", up + " can also be a word. Write it with its exchange, for example " + prefixed(listings()[up][0]) + ".", unclear})
			} else if m == unclear && isLetters(up) {
				add(&vague, named{up, "", reason, m})
			}
			continue
		}
		sym, m, reason := resolve("", up)
		add(&clear, named{label("", up), sym, reason, m})
	}
	if len(clear) > 0 {
		return clear
	}
	return vague
}

func isLetters(s string) bool {
	return strings.IndexFunc(s, func(r rune) bool { return r < 'A' || r > 'Z' }) < 0
}
