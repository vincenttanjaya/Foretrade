package scriptalerts

import (
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/vincenttanjaya/Foretrade/api/internal/market"
)

func TestParse(t *testing.T) {
	const template = `{"symbol":"NVDA","action":"buy","price":"180.5"}`
	for name, tc := range map[string]struct {
		message, status, symbol, action string
		reason                          string // part of it
	}{
		// The documented JSON.
		"template":             {`{"symbol":"BTCUSDT","exchange":"BINANCE","action":"buy","price":"65000.5","interval":"60","time":"2026-10-20T10:00:00Z","note":"cross"}`, statusOK, "BTC", "buy", ""},
		"numbers and unknowns": {`{"ticker":"NASDAQ:NVDA","side":"SELL","price":180.5,"qty":3,"x":{"y":1},"z":null}`, statusOK, "NVDA", "sell", ""},
		"other key case":       {`{"Symbol":"NVDA","Action":"Buy"}`, statusOK, "NVDA", "buy", ""},
		"long":                 {`{"symbol":"NVDA","action":"long"}`, statusOK, "NVDA", "buy", ""},
		"short":                {`{"symbol":"NVDA","action":"SHORT"}`, statusOK, "NVDA", "sell", ""},
		"long entry":           {`{"symbol":"NVDA","action":"Long Entry"}`, statusOK, "NVDA", "buy", ""},
		"enter short":          {`{"symbol":"NVDA","action":"enter_short"}`, statusOK, "NVDA", "sell", ""},
		"entry long":           {`{"symbol":"NVDA","action":"entry-long"}`, statusOK, "NVDA", "buy", ""},
		"long exit":            {`{"symbol":"NVDA","action":"long_exit"}`, statusOK, "NVDA", "close", ""},
		"exit":                 {`{"symbol":"NVDA","action":"exit"}`, statusOK, "NVDA", "close", ""},
		"close position":       {`{"symbol":"NVDA","action":"close_position"}`, statusOK, "NVDA", "close", ""},
		"buy to cover":         {`{"symbol":"NVDA","action":"buy_to_cover"}`, statusOK, "NVDA", "close", ""},
		"sell to open":         {`{"symbol":"NVDA","action":"sell_to_open"}`, statusOK, "NVDA", "sell", ""},
		"entry alone":          {`{"symbol":"NVDA","action":"entry"}`, statusBad, "", "", "must be buy, sell or close"},
		"buy sell":             {`{"symbol":"NVDA","action":"buy/sell"}`, statusBad, "", "", "must be buy, sell or close"},
		"do not buy":           {`{"symbol":"NVDA","action":"do not buy"}`, statusBad, "", "", "must be buy, sell or close"},
		"hold":                 {`{"symbol":"NVDA","action":"hold"}`, statusBad, "", "", "not hold"},
		"no symbol":            {`{"action":"buy"}`, statusBad, "", "", `no "symbol"`},
		"no action":            {`{"symbol":"NVDA"}`, statusBad, "", "", `no "action"`},
		"nested symbol":        {`{"symbol":{"a":1},"action":"buy"}`, statusBad, "", "", `no "symbol"`},
		"sentence as symbol":   {`{"symbol":"buy this now","action":"buy"}`, statusBad, "", "", "do not make a symbol"},
		"unknown symbol":       {`{"symbol":"GME","exchange":"NYSE","action":"buy"}`, statusNoMap, "", "buy", ""},
		"another index":        {`{"symbol":"TECH100","action":"buy"}`, statusNoMap, "", "buy", "different index"},
		"two companies":        {`{"symbol":"LTC","action":"buy"}`, statusBad, "", "buy", "LTC Properties"},
		"ticker placeholder":   {`{"symbol":"{{ticker}}","action":"buy"}`, statusBad, "", "", "{{ticker}} was not filled in"},
		"symbol placeholder":   {`{"symbol":"{{symbol}}","action":"buy"}`, statusBad, "", "", "TradingView's name for it is {{ticker}}"},
		"strategy placeholder": {`{"symbol":"NVDA","action":"{{strategy.order.action}}"}`, statusBad, "", "", "only in an alert on a TradingView strategy"},
		"bare placeholder":     {`{"symbol":"NVDA","action":"buy","price":{{close}}}`, statusBad, "", "", "{{close}} was not filled in"},
		"price placeholder":    {`{"symbol":"NVDA","action":"buy","price":"{{close}}"}`, statusOK, "NVDA", "buy", ""},
		"broken JSON":          {`{"symbol":"NVDA","action":"buy"`, statusBad, "", "", "can't be read"},
		"two values":           {`{"symbol":"NVDA","action":"buy"} {"symbol":"TSLA","action":"buy"}`, statusBad, "", "", "can't be read"},
		"empty object":         {`{}`, statusBad, "", "", "No signal found"},

		// A sender's own JSON around the user's message. These shapes are made up: OpenMarket does not publish its own.
		"template in a string":     {`{"event":"alert","alert":{"id":7,"symbol":"NVDA/USD","price":181,"note":"{\"symbol\":\"NVDA\",\"action\":\"sell\"}"}}`, statusOK, "NVDA", "sell", ""},
		"template in any field":    {`{"whatever":"{\"symbol\":\"xyz:TSLA\",\"action\":\"exit long\"}"}`, statusOK, "TSLA", "close", ""},
		"template as an object":    {`{"data":{"payload":{"symbol":"SKHYNIX","action":"buy"}}}`, statusOK, "SKHX", "buy", ""},
		"in a list":                {`[{"text":"{\"symbol\":\"NVDA\",\"action\":\"buy\"}"}]`, statusOK, "NVDA", "buy", ""},
		"text in a field":          {`{"content":"Buy NVDA now","embeds":[]}`, statusOK, "NVDA", "buy", ""},
		"symbol of the alert":      {`{"symbol":"NVDAUSDT","exchange":"BINANCE_FUTURES","note":"{\"action\":\"buy\"}"}`, statusOK, "NVDA", "buy", ""},
		"the message's own symbol": {`{"symbol":"AAPL","exchange":"POLYGON","note":"{\"symbol\":\"NVDA\",\"action\":\"buy\"}"}`, statusOK, "NVDA", "buy", ""},
		"envelope with an action":  {`{"symbol":"AAPL","action":"fired","note":"{\"symbol\":\"NVDA\",\"action\":\"buy\"}"}`, statusOK, "NVDA", "buy", ""},
		"said twice":               {`{"symbol":"NVDA/USD","side":"buy","note":"{\"symbol\":\"NVDA\",\"action\":\"buy\"}"}`, statusOK, "NVDA", "buy", ""},
		"two signals":              {`{"symbol":"NVDA","side":"sell","note":"{\"symbol\":\"NVDA\",\"action\":\"buy\"}"}`, statusBad, "", "", "more than one signal"},
		"two texts":                {`{"a":"Buy NVDA","b":"Sell NVDA"}`, statusBad, "", "", "more than one signal"},
		"script's name only":       {`{"scriptName":"Long NVDA","alert":{"title":"Buy NVDA"},"symbol":"NVDA","price":180}`, statusBad, "", "", "No signal found"},
		"condition only":           {`{"condition":"NVDA close above 180","symbol":"NVDA"}`, statusBad, "", "", "No signal found"},
		"related fields only":      {`{"symbol":"NVDA","price":180,"direction":"up","type":"crossing","message":"NVDA crossed 180"}`, statusBad, "", "", "No signal found"},
		"placeholder in a string":  {`{"event":"x","note":"{\"symbol\":\"{{ticker}}\",\"action\":\"buy\"}"}`, statusBad, "", "", "OpenMarket's name for the symbol is {{symbol}}"},
		"text placeholder inside":  {`{"event":"x","note":"buy {{ticker}}"}`, statusBad, "", "", "{{ticker}} was not filled in"},
		"broken JSON inside":       {`{"event":"x","note":"{\"symbol\":\"NVDA\" \"action\":\"buy\"}"}`, statusBad, "", "", "can't be read"},
		"bad action, clear text":   {`{"symbol":"NVDA","action":"hold","note":"Buy NVDA"}`, statusBad, "", "", "not hold"},
		"note of a signal":         {`{"symbol":"NVDA","action":"buy","note":"Sell TSLA"}`, statusOK, "NVDA", "buy", ""},
		"too deep":                 {strings.Repeat(`{"a":`, 6) + template + strings.Repeat("}", 6), statusBad, "", "", "No signal found"},
		"too many":                 {`{"a":[` + strings.Repeat(`1,`, 300) + `1],"b":` + template + `}`, statusBad, "", "", "too many values"},

		// Plain text.
		"text":                {"Buy NVDA", statusOK, "NVDA", "buy", ""},
		"text with a pair":    {"btcusdt: go LONG!", statusOK, "BTC", "buy", ""},
		"text stock perp":     {"NVDAUSDT short", statusOK, "NVDA", "sell", ""},
		"text hip-3":          {"exit long xyz:NVDA", statusOK, "NVDA", "close", ""},
		"text exchange":       {"IDX:BBCA buy at 9000", statusOK, "BBCA", "buy", ""},
		"text strategy":       {"MA Cross (9, 21): order buy @ 1 filled on BTCUSDT. New strategy position is 1", statusOK, "BTC", "buy", ""},
		"close a symbol":      {"Close NVDA", statusOK, "NVDA", "close", ""},
		"close a pair":        {"close nvdausdt", statusOK, "NVDA", "close", ""},
		"symbol then close":   {"NVDA close", statusOK, "NVDA", "close", ""},
		"close long":          {"NVDA: close long position", statusOK, "NVDA", "close", ""},
		"bar's close":         {"NVDA close above 180", statusBad, "", "", "No action found"},
		"buy, bar's close":    {"Buy NVDA, daily close 180.50", statusOK, "NVDA", "buy", ""},
		"close half":          {"Buy NVDA then close half", statusBad, "", "", "more than one action"},
		"close at":            {"NVDA close at market", statusBad, "", "", "more than one action"},
		"both sides":          {"Buy/Sell NVDA", statusBad, "", "", "more than one action"},
		"don't":               {"Don’t buy NVDA", statusBad, "", "", "more than one action"},
		"if":                  {"Buy NVDA if it breaks 200", statusBad, "", "", "more than one action"},
		"short squeeze":       {"NVDA short squeeze", statusBad, "", "", "more than one action"},
		"sell-off":            {"NVDA sell-off", statusBad, "", "", "No action found"},
		"part of a word":      {"NVDA buyers are longing", statusBad, "", "", "No action found"},
		"two symbols":         {"Buy NVDA and TSLA", statusBad, "", "", "more than one symbol"},
		"one said twice":      {"Buy NVDA (NASDAQ:NVDA)", statusOK, "NVDA", "buy", ""},
		"word, not a symbol":  {"BUY SIGNAL NEAR SUPPORT", statusBad, "", "buy", "NEAR can also be a word"},
		"lower-case bare":     {"buy nvda", statusBad, "", "", "No symbol found"},
		"no symbol in text":   {"buy now", statusBad, "", "", "No symbol found"},
		"unknown in text":     {"buy LSE:VOD", statusNoMap, "", "buy", ""},
		"amount":              {"Buy NVDA for 100USD", statusOK, "NVDA", "buy", ""},
		"placeholder in text": {"buy {{ticker}}", statusBad, "", "", "{{ticker}} was not filled in"},
		"empty":               {"", statusBad, "", "", "empty"},
		"chat":                {"hello", statusBad, "", "", "No action found"},
	} {
		t.Run(name, func(t *testing.T) {
			p := parse(clean(tc.message))
			if p.Status != tc.status || p.Symbol != tc.symbol || p.Action != tc.action || !strings.Contains(p.Reason, tc.reason) {
				t.Errorf("parse(%s) = %+v", tc.message, p)
			}
			if p.Status == statusOK && p.Reason != "" || p.Status == statusBad && p.Reason == "" {
				t.Errorf("status %s with reason %q", p.Status, p.Reason)
			}
		})
	}
}

func TestParseFields(t *testing.T) {
	p := parse(clean(`{"symbol":"btcusdt","exchange":"binance","action":"buy","price":"65,000.50","interval":"1D","time":"2026-10-20T10:00:00+07:00","note":" two\n lines\u0000\u202e ` + strings.Repeat("x", 500) + `"}`))
	if p.Ticker != "BINANCE:BTCUSDT" || p.Price == nil || *p.Price != 65000.5 || p.Interval != "1D" || p.SentAt == nil || !p.SentAt.Equal(time.Date(2026, 10, 20, 3, 0, 0, 0, time.UTC)) {
		t.Errorf("fields = %+v", p)
	}
	if !strings.HasPrefix(p.Note, "two lines xxx") || utf8.RuneCountInString(p.Note) != maxNote || !strings.HasSuffix(p.Note, "…") {
		t.Errorf("note = %q", p.Note)
	}
	for raw, want := range map[string]float64{"65000": 65000, "1,234.5": 1234.5, "1e3": 1000, "": 0, "NaN": 0, "Inf": 0, "-5": 0, "0": 0, "1e300": 0, "1,2": 0, "12abc": 0} {
		if got := number(raw); (got == nil) != (want == 0) || got != nil && *got != want {
			t.Errorf("number(%q) = %v, want %v", raw, got, want)
		}
	}
	for raw, want := range map[string]string{"1760954400": "2025-10-20T10:00:00Z", "1760954400000": "2025-10-20T10:00:00Z", "2025-10-20T10:00:00Z": "2025-10-20T10:00:00Z", "5": "", "soon": "", "9999999999999999": ""} {
		got := ""
		if at := when(raw); at != nil {
			got = at.Format(time.RFC3339)
		}
		if got != want {
			t.Errorf("when(%q) = %q, want %q", raw, got, want)
		}
	}
	if got := clean("a\x00b\x1b[31m\u202ec\xff\r\n\td "); got != "ab[31mc\uFFFD\n\td" {
		t.Errorf("clean = %q", got)
	}
}

func FuzzParse(f *testing.F) {
	for _, s := range []string{"Buy NVDA", "{}", `{"symbol":"BTCUSDT","action":"buy","price":1}`, `{"a":"{\"symbol\":\"NVDA\",\"action\":\"exit\"}"}`,
		"close xyz:NVDA 180", "{{ticker}}", `[{"text":"sell HKEX:700"}]`, "BINANCE:BTCUSDT.P long \u202e\x00"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, raw string) {
		if len(raw) > maxBody {
			return
		}
		p := parse(clean(raw))
		if (p.Status == statusOK) != (p.Symbol != "") || p.Status != statusBad && p.Action == "" {
			t.Fatalf("%q: %+v", raw, p)
		}
		if p.Status == statusOK {
			if a, ok := market.Lookup(p.Symbol); !ok || a.Symbol != p.Symbol {
				t.Fatalf("%q: symbol %q is not in Foretrade", raw, p.Symbol)
			}
		}
		if p.Action != "" && p.Action != "buy" && p.Action != "sell" && p.Action != "close" {
			t.Fatalf("%q: action %q", raw, p.Action)
		}
		for _, s := range []string{p.Ticker, p.Note, p.Reason, p.Interval} {
			if strings.ContainsRune(s, 0) || !utf8.ValidString(s) || utf8.RuneCountInString(s) > 400 {
				t.Fatalf("%q: unsafe text %q", raw, s)
			}
		}
	})
}
