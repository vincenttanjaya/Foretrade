package strategy

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/vincenttanjaya/Foretrade/api/internal/app"
	"github.com/vincenttanjaya/Foretrade/api/internal/research"
)

// Imported is where a strategy read from a pasted script came from and how
// faithful it is (contract StrategyImport). It holds the script's title,
// author and licence line, never its source, and only the owner sees it.
type Imported struct {
	Language string   `json:"language"` // pine | wrun
	Title    string   `json:"title"`    // "" when the script does not say
	Author   string   `json:"author"`
	License  string   `json:"license"`
	Carried  []string `json:"carried"` // the script's signals the rules keep
	Left     []string `json:"left"`    // what they simplify or leave out
}

const (
	maxScript     = 40 << 10
	maxScriptBody = 256 << 10 // the script with its JSON escapes, and room to say it is too long
	maxNotes      = 12
	maxNote       = 300
)

var (
	scriptComment = regexp.MustCompile(`//[^\n]*`)
	pineVersion   = regexp.MustCompile(`//\s*@version\s*=`)
	pineDeclares  = regexp.MustCompile(`\b(?:indicator|study|strategy)\s*\(`)
	wrunHook      = regexp.MustCompile(`\bon(?:Bar|Start)\s*\(\s*\)`)
	link          = regexp.MustCompile(`(?i)https?://|\b(?:tradingview\.com|openmarket\.xyz)\b`)

	scriptTitle   = regexp.MustCompile(`\b(?:indicator|study|strategy)\s*\([^()"']*(?:"([^"\n]+)"|'([^'\n]+)')`)
	scriptAuthor  = regexp.MustCompile(`(?im)^[ \t]*//[ \t]*(?:©|\(c\)|@?author[: \t])[ \t]*(\S[^\n]*)$`)
	scriptLicense = regexp.MustCompile(`(?im)^[ \t]*//[ \t]*(\S[^\n]*\blicen[cs]e\b[^\n]*)$`)

	// The one way each language reads anything but the chart's own bars, and
	// how a note on it reads.
	moreData = map[string]*regexp.Regexp{
		"pine": regexp.MustCompile(`\brequest\.\w+\s*\(|\bsecurity\s*\(`),
		"wrun": regexp.MustCompile(`\binput\s*\(\s*["']`),
	}
	saysMoreData = regexp.MustCompile(`(?i)time ?frame|interval|symbol|exchange|venue|\bdata\b|daily|weekly|\d ?h(?:our)?\b|order.?(?:flow|book)|delta|(?:buy|sell|taker) .{0,20}volume`)
)

// readScript checks a pasted script before any model call and returns it
// cleaned, with what its header says about it. It is only ever read, never run.
func readScript(raw string) (string, *Imported, error) {
	if len(raw) > maxScript {
		return "", nil, fmt.Errorf("The script is %d KB; the limit is %d KB. Remove the parts that only draw (tables, labels, colors) and keep the settings and the buy and sell conditions.",
			(len(raw)+1023)>>10, maxScript>>10)
	}
	script := strings.TrimSpace(plain(strings.ReplaceAll(raw, "\r\n", "\n")))
	code := scriptComment.ReplaceAllString(script, "")
	src := &Imported{Language: "pine", Carried: []string{}, Left: []string{}}
	switch {
	case pineVersion.MatchString(script) && pineDeclares.MatchString(code):
	case wrunHook.MatchString(code):
		src.Language = "wrun"
	case pineDeclares.MatchString(code):
	case link.MatchString(script) && len(script) < 500:
		return "", nil, errors.New("That is a link, and Foretrade does not open script pages. Open it yourself, copy the whole source code and paste that here. A protected or invite-only script shows no source, so it cannot be imported.")
	default:
		return "", nil, errors.New("This does not look like a Pine or wrun script: there is no indicator(…), study(…) or strategy(…) line and no onBar() function. Paste the whole source code, or describe the idea in words instead.")
	}
	if m := scriptTitle.FindStringSubmatch(code); m != nil {
		src.Title = clip(strings.TrimSpace(m[1]+m[2]), 100)
	}
	if m := scriptAuthor.FindStringSubmatch(script); m != nil {
		src.Author = clip(strings.TrimSpace(m[1]), 60)
	}
	if m := scriptLicense.FindStringSubmatch(script); m != nil {
		src.License = clip(strings.TrimSpace(m[1]), 160)
	}
	return script, src, nil
}

func (i *Imported) language() string {
	return map[string]string{"pine": "Pine", "wrun": "wrun"}[i.Language]
}

// line is what is saved in place of the trader's words.
func (i *Imported) line() string {
	s := i.language() + " script"
	if i.Title != "" {
		s += " “" + i.Title + "”"
	}
	if i.Author != "" {
		s += " by " + i.Author
	}
	return s
}

// scriptSignal is one buy or sell the model found in the script and the part
// of the spec that carries it.
type scriptSignal struct {
	What string `json:"what"`
	Rule string `json:"rule"`
}

// ruleEffects are the spec parts a script's signal can become, in the order
// they are listed.
var ruleEffects = []struct {
	rule, effect string
	in           func(Spec) bool
}{
	{"longEntry", "opens a long", func(s Spec) bool { return s.LongEntry != nil }},
	{"longExit", "closes the long", func(s Spec) bool { return s.LongExit != nil }},
	{"shortEntry", "opens a short", func(s Spec) bool { return s.ShortEntry != nil }},
	{"shortExit", "closes the short", func(s Spec) bool { return s.ShortExit != nil }},
	{"stopLossPct", "stop loss", func(s Spec) bool { return s.StopLossPct != 0 }},
	{"takeProfitPct", "take profit", func(s Spec) bool { return s.TakeProfitPct != 0 }},
	{"trailingStopPct", "trailing stop", func(s Spec) bool { return s.TrailingStopPct != 0 }},
}

// checkSignals holds the model to its own list: every signal it found is in
// the spec, and the spec has no rule the script did not call for.
func (g *generated) checkSignals() error {
	claimed := map[string]bool{}
	for _, s := range g.Signals {
		claimed[s.Rule] = true
	}
	for _, r := range ruleEffects {
		if in := r.in(g.Spec); in != claimed[r.rule] {
			if in {
				return fmt.Errorf("the spec has %s but no entry of signals names it: remove it, or list the script's signal it comes from", r.rule)
			}
			return fmt.Errorf("signals names %s but the spec does not have it", r.rule)
		}
		delete(claimed, r.rule)
	}
	for rule := range claimed {
		return fmt.Errorf("signals names an unknown rule %q", rule)
	}
	return nil
}

// notes fills in what the reply says was carried over and left out.
func (i *Imported) notes(g generated, script string) {
	code := scriptComment.ReplaceAllString(script, "")
	add := func(list *[]string, s, instead, suffix string) {
		if s = strings.TrimRight(strings.TrimSpace(plain(s)), "."); s == "" || len(*list) == maxNotes {
			return
		}
		if quotes(s, code) {
			s = instead
		}
		*list = append(*list, clip(s, maxNote)+suffix)
	}
	for _, r := range ruleEffects {
		for _, s := range g.Signals {
			if s.Rule == r.rule {
				add(&i.Carried, s.What, "One of the script's signals", " ("+r.effect+")")
			}
		}
	}
	others := len(g.Spec.sources())
	if len(moreData[i.Language].FindAllString(code, -1)) > others && !saysMoreData.MatchString(strings.Join(g.Left, "\n")) {
		add(&i.Left, "The script also reads data beyond this chart's own bars, such as another timeframe or symbol or order flow, and these rules do not read all of it", "", "")
	}
	if others > 0 {
		add(&i.Left, "A longer timeframe or another market counts here once its bar has closed; the script may act on one that is still open", "", "")
	}
	for _, s := range g.Left {
		add(&i.Left, s, "Part of the script's code", "")
	}
}

// quotes reports whether text repeats a line of the script: the source is
// someone else's, and a published strategy's name and description are public.
// ponytail: whole lines of 24+ characters; a paraphrase or half a line passes.
func quotes(text, script string) bool {
	squeeze := func(s string) string { return strings.Join(strings.Fields(s), " ") }
	text = squeeze(text)
	for line := range strings.Lines(script) {
		if line = squeeze(line); utf8.RuneCountInString(line) >= 24 && strings.Contains(text, line) {
			return true
		}
	}
	return false
}

// unusable ends an import that a second try cannot fix. Its message is shown
// and, since nothing usable came back, the credits are refunded.
type unusable struct{ msg string }

func (u *unusable) Error() string { return u.msg }
func (u *unusable) Unwrap() error { return &app.BadRequest{Msg: u.msg} }

func refused(why string) error {
	why = clip(strings.TrimSpace(plain(why)), maxNote)
	if !strings.HasSuffix(why, ".") {
		why += "."
	}
	return &unusable{"This script cannot become a Foretrade strategy. " + why + " You can describe the idea in your own words instead."}
}

// plain is s as valid UTF-8 without control characters but newlines and tabs:
// Postgres refuses a NUL in text and jsonb.
func plain(s string) string {
	return strings.Map(func(r rune) rune {
		if r != '\n' && r != '\t' && unicode.IsControl(r) {
			return -1
		}
		return r
	}, strings.ToValidUTF8(s, ""))
}

func importPrompt(src *Imported, script, symbol, interval string) string {
	return fmt.Sprintf("Selected market: %s %s (always use it).\nThe %s script:\n%s", symbol, interval, src.language(), research.Untrusted(script))
}
