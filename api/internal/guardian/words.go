package guardian

import (
	"cmp"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/vincenttanjaya/Foretrade/api/internal/bell"
	"github.com/vincenttanjaya/Foretrade/api/internal/calendar"
	"github.com/vincenttanjaya/Foretrade/api/internal/paper"
)

// kinds are the bell's kinds of the checks.
var kinds = map[string]string{Liquidation: "watch_liquidation", NoStop: "watch_no_stop", StopBeyond: "watch_stop_beyond", Break: "watch_break",
	Results: "watch_results", Paid: "watch_funding", Dear: "watch_funding", Blind: "watch_blind"}

// Kind reports whether a bell item's kind is the watch's.
func Kind(kind string) bool { return strings.HasPrefix(kind, "watch_") }

// message is what the watch says about one or more positions: the bell's title and body.
type message struct {
	check, key, title, body, symbol, link string
}

func (m message) item(userID, key string) bell.Item {
	it := bell.Item{UserID: userID, Kind: kinds[m.check], Key: key, Title: m.title, Body: m.body, Symbol: m.symbol, Link: m.link, Topic: bell.Positions, Urgency: bell.Normal}
	if m.check == Liquidation {
		it.Urgency = bell.Urgent
	}
	return it
}

// about gathers the checks to speak of into messages. Liquidation, a stop that
// can't work and funding are each about one position. A missing stop, a coming
// closure and a price that can't be read are said once for an account, and
// results once for the company, whoever's money holds it.
func about(set Settings, spoken map[string][]Seen, now time.Time) []message {
	var out []message
	for _, check := range []string{Liquidation, StopBeyond, Paid, Dear} {
		for _, x := range spoken[check] {
			out = append(out, tell(check, []Seen{x}, now))
		}
	}
	for _, check := range []string{NoStop, Break, Blind, Results} {
		groups, order := map[string][]Seen{}, []string{}
		for _, x := range spoken[check] {
			key := x.Account + x.AccountID
			switch check {
			case Break:
				key += x.Break.From.String() + x.Break.Venue
			case Blind:
				key += x.Blind
			case Results:
				key = x.Report.ID
			}
			if groups[key] == nil {
				order = append(order, key)
			}
			groups[key] = append(groups[key], x)
		}
		for _, key := range order {
			out = append(out, tell(check, groups[key], now))
		}
	}
	return out
}

// tell is one message about list, which share their account (their company, for results).
func tell(check string, list []Seen, now time.Time) message {
	x := list[0]
	title, body := words(check, list, now)
	m := message{check: check, key: check + ":" + x.Key, title: whose(list) + title, link: "/live"}
	if x.Account == Paper {
		m.link = "/account"
	}
	if check == Results {
		m.key, m.link = x.Report.ID, "/calendar"
	}
	if one := !slices.ContainsFunc(list, func(y Seen) bool { return y.Symbol != x.Symbol }); one && x.Known {
		m.symbol = x.Symbol
	}
	if x.Label != "" && check != Results {
		body = append(body, "Account: "+x.Label+".")
	}
	m.body = strings.Join(body, " ")
	return m
}

// whose says first whether it is real money or paper.
func whose(list []Seen) string {
	r := slices.ContainsFunc(list, func(x Seen) bool { return x.Account == Real })
	p := slices.ContainsFunc(list, func(x Seen) bool { return x.Account == Paper })
	switch {
	case r && p:
		return "Real and paper: "
	case p:
		return "Paper: "
	}
	return "Real: "
}

// onExchange follows the one thing to do about a real position: Foretrade can't do it.
const onExchange = "Do this on the exchange; Foretrade can't."

// words is a check about list: a title that says it in five seconds, then the
// numbers, then one thing to do.
func words(check string, list []Seen, now time.Time) (title string, body []string) {
	x := list[0]
	say := func(format string, args ...any) { body = append(body, fmt.Sprintf(format, args...)) }
	do := func(what string) {
		if body = append(body, what); x.Account == Real {
			body = append(body, onExchange)
		}
	}
	switch check {
	case Liquidation:
		if *x.Away <= 0 {
			title = x.name() + " is past its liquidation price"
			say("The price has gone through %s%s.", paper.Money(*x.Liquidation), x.estimated())
			say("Look at the exchange now: it may already be closed.")
			return title, body
		}
		title = x.fall() + " liquidates " + x.name()
		if x.Liquidation != nil {
			say("Liquidation at %s%s.", paper.Money(*x.Liquidation), x.estimated())
		}
		if x.Day != nil {
			say("A normal day moves %s by %s, so that is %s away.", x.Symbol, percent(*x.Day), days(*x.Away / *x.Day))
		}
		if x.Covers {
			say("Your stop at %s comes first, unless the price jumps over it.", paper.Money(*x.Stop))
		}
		do("Making the position smaller moves the liquidation away.")
	case NoStop:
		if len(list) == 1 {
			title = x.name() + " has no stop"
			if x.Away != nil && x.Blind == "" {
				say("%s liquidates it, and nothing closes it before that.", x.fall())
			} else {
				say("Nothing closes it before its liquidation does.")
			}
		} else {
			title = fmt.Sprintf("%d leveraged positions have no stop", len(list))
			say("%s. Nothing closes them before liquidation does.", names(list))
		}
		switch {
		case x.Account == Paper:
			say("Set a stop from the paper account.")
		case x.ByHand:
			say("Set a stop on the exchange, then add it on My trades: Foretrade sees only what you enter there.")
		default:
			do("Set a stop.")
		}
	case StopBeyond:
		title = "liquidation comes before the stop on " + x.name()
		side := "above"
		if x.Side == "short" {
			side = "below"
		}
		say("The stop at %s is beyond the liquidation at %s%s, so it can't save the position.", paper.Money(*x.Stop), paper.Money(*x.Liquidation), x.estimated())
		do(fmt.Sprintf("Move the stop %s %s.", side, paper.Money(*x.Liquidation)))
	case Break:
		b := x.Break
		what := "a market holiday"
		if b.Weekend {
			what = "a weekend"
		}
		title = what + " is coming with " + x.name()
		if len(list) > 1 {
			title = fmt.Sprintf("%s is coming with %d leveraged positions", what, len(list))
		}
		say("%s closes in %s and opens again in %s.", b.City, about1(b.From.Sub(now)), about1(b.To.Sub(now)))
		for _, y := range list[:min(len(list), 3)] {
			body = append(body, y.overBreak())
		}
		if n := len(list) - 3; n > 0 {
			say("And %d more.", n)
		}
		do("If you can't watch it, make it smaller before the close.")
	case Results:
		r := x.Report
		name := r.Name
		if !strings.Contains(name, "(") {
			name += " (" + x.Symbol + ")"
		}
		switch left := r.Start.Sub(now); {
		case r.Certainty == calendar.Estimated:
			title = name + " may report results soon, and you hold it"
			say("Nobody Foretrade reads lists the date. Going by last year it falls between %s and %s.", short(r.From), short(r.To))
		case left <= 0 || r.When == calendar.AllDay && left < 24*time.Hour:
			title = name + " reports results on " + short(r.Day) + ", and you hold it"
		default:
			title = name + " reports results in " + about1(left) + ", and you hold it"
			say("%s.", capital(moment(r)))
		}
		for _, y := range list[:min(len(list), 4)] {
			s := capital(y.Account) + " " + y.name()
			if y.Away != nil && *y.Away > 0 && y.Blind == "" {
				s += ": " + y.fall() + " liquidates it"
			}
			body = append(body, s+".")
		}
		if r.N > 0 {
			say("One of its last %d reports moved it by %s, and a jump can pass a stop.", r.N, percent(r.Largest))
		}
		say("Decide now how much to hold through it.")
	case Paid:
		title = "funding has taken " + percent(x.paidPct()) + " of the margin of " + x.name()
		say("%s paid since it opened.", usd(*x.Paid))
		if x.PerDay != nil && *x.PerDay > 0 {
			say("At the current rate it costs %s a day more.", usd(*x.PerDay))
		}
		do("If your reason to hold it has not paid for that yet, close a part.")
	case Dear:
		title = "holding " + x.name() + " costs " + percent(*x.PerDay / *x.Margin * 100) + " of its margin a day"
		say("Funding is %s a day at the current rate. The rate changes every hour.", usd(*x.PerDay))
		do("Close a part if you don't expect to win that back.")
	case Blind:
		title = "the watch can't see " + x.name()
		if len(list) > 1 {
			title = fmt.Sprintf("the watch can't see %d positions", len(list))
			say("%s.", names(list))
		}
		say("%s", x.Blind)
		say("Until it can, no warning about liquidation can reach you.")
		if x.Account == Real {
			say("Look at the exchange yourself.")
		}
	}
	return title, body
}

func (x Seen) overBreak() string {
	b := x.Break
	s := x.name() + ": "
	switch {
	case x.Away == nil || x.Blind != "":
		s += "how close it is to liquidation is unknown"
	default:
		s += x.fall() + " liquidates it"
	}
	switch {
	case b.N == 0:
		return s + "; how far it moved over past closures is unknown."
	case x.Away == nil || x.Blind != "":
		return fmt.Sprintf("%s; the worst of the last %d closures went %s against it.", s, b.N, percent(b.Worst))
	}
	return fmt.Sprintf("%s; %d of its last %d closures went that far, the worst %s.", s, b.Reached, b.N, percent(b.Worst))
}

// paidPct is the funding paid, in percent of the most margin the position stood on.
func (x Seen) paidPct() float64 {
	if x.Paid == nil || !(x.Most > 0) {
		return 0
	}
	return *x.Paid / x.Most * 100
}

// name is "SMSN long 20×".
func (x Seen) name() string {
	s := x.Symbol + " " + x.Side
	if x.Leverage > 1 {
		s += " " + strconv.FormatFloat(x.Leverage, 'f', -1, 64) + "×"
	}
	return s
}

func (x Seen) estimated() string {
	if x.Estimated {
		return " (estimated)"
	}
	return ""
}

// fall is "a 2.1% fall", for a short "a 2.1% rise".
func (x Seen) fall() string {
	way := " fall"
	if x.Side == "short" {
		way = " rise"
	}
	n := percent(max(*x.Away, 0))
	if strings.HasPrefix(n, "8") || strings.HasPrefix(n, "11%") || strings.HasPrefix(n, "18%") {
		return "an " + n + way
	}
	return "a " + n + way
}

func names(list []Seen) string {
	var s []string
	for _, x := range list {
		s = append(s, x.name())
	}
	if extra := len(s) - 6; extra > 0 {
		return strings.Join(s[:6], ", ") + fmt.Sprintf(" and %d more", extra)
	}
	return strings.Join(s, ", ")
}

// moment is when a report comes, for one whose date is known.
func moment(r *Report) string {
	at := "on " + short(r.Day)
	city := cmp.Or(r.City, "the exchange")
	switch r.When {
	case calendar.Before:
		at = "before " + city + " opens " + at
	case calendar.After:
		at = "after " + city + " closes " + at
	}
	if r.Certainty == calendar.Listed {
		at += ", by Yahoo Finance; the company can move it"
	}
	return at
}

// about1 is "about 5 hours", "about 3 days".
func about1(d time.Duration) string {
	switch h := int(math.Round(d.Hours())); {
	case d < 50*time.Minute:
		return fmt.Sprintf("about %d minutes", max(int(math.Round(d.Minutes())), 1))
	case h <= 1:
		return "about an hour"
	case h < 48:
		return fmt.Sprintf("about %d hours", h)
	}
	return fmt.Sprintf("about %d days", int(math.Round(d.Hours()/24)))
}

// days is "0.4 normal days", "1 normal day".
func days(n float64) string {
	s := strings.TrimSuffix(strconv.FormatFloat(n, 'f', 1, 64), ".0")
	if s == "1" {
		return "1 normal day"
	}
	return s + " normal days"
}

func short(day string) string {
	d, err := time.Parse(time.DateOnly, day)
	if err != nil {
		return day
	}
	return d.Format("Mon Jan 2")
}

func capital(s string) string {
	if s == "" {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:]
}

// percent is "3.2%", "14%": one decimal under 10.
func percent(x float64) string {
	digits := 1
	if math.Abs(x) >= 9.95 {
		digits = 0
	}
	return strings.TrimSuffix(strconv.FormatFloat(x, 'f', digits, 64), ".0") + "%"
}

func usd(x float64) string { return paper.Money(math.Round(math.Abs(x)*100) / 100) }
