package today

import (
	"context"
	"errors"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/vincenttanjaya/Foretrade/api/internal/alerts"
	"github.com/vincenttanjaya/Foretrade/api/internal/bell"
	"github.com/vincenttanjaya/Foretrade/api/internal/calendar"
	"github.com/vincenttanjaya/Foretrade/api/internal/guardian"
	"github.com/vincenttanjaya/Foretrade/api/internal/live"
	"github.com/vincenttanjaya/Foretrade/api/internal/market"
	"github.com/vincenttanjaya/Foretrade/api/internal/reasons"
	"github.com/vincenttanjaya/Foretrade/api/internal/value"
)

// sources is every source of the page. A new one is one line here and one
// function that returns Found; its Items need a stable Key, a Level, one sentence in Text, an Action,
// and a Rank or an At (see compare; in Coming, use soon for the Rank).
func (s *Service) sources() []Provider {
	return []Provider{
		{Now, "your real positions", s.realPositions},
		{Now, "your paper positions", s.paperPositions},
		{Now, "your position watch", s.watched},
		{Now, "how your positions did on past days", s.pastDays},
		{Now, "your rules", s.rules},
		{Now, "your alerts", s.fired},
		{Now, "your notification channels", s.delivery}, // health.go
		{Now, "the backups", s.backup},
		{Now, "your saved reasons", s.reasons},
		{Now, "the exchange's margin terms", s.terms},

		{Happened, "your real results", s.realResult},
		{Happened, "your paper result", s.paperResult},
		{Happened, "your notifications", s.news},
		{Happened, "the market brief", s.brief},

		{Coming, "market hours", s.hours},
		{Coming, "the calendar", s.events},
		{Coming, "your alerts", s.planned},
		{Coming, "your forecasts", s.due},

		{Ideas, "the ideas", s.ideas},
	}
}

const day = 24 * time.Hour

// calls are the bell's kinds that ask for a decision, with their level. Every other kind is told under Happened.
var calls = map[string]string{
	"alert": Info, "odds_alert": Info, "drawdown_alert": Info, "strategy_signal": Info, "script_alert": Info,
	"alert_failed": Careful, "drawdown_failed": Careful, "workflow_failed": Careful,
}

// fired is what the user asked to be told, in the last day: alerts, followed strategies and orders that failed.
func (s *Service) fired(ctx context.Context, userID string, now time.Time) (Found, error) {
	list, err := alerts.Recent(ctx, s.d.DB, userID)
	if err != nil {
		return Found{}, err
	}
	return Found{Items: bellItems(list, now, true), Checked: "your alerts of the last day"}, nil
}

// news is the rest of the bell's last day.
func (s *Service) news(ctx context.Context, userID string, now time.Time) (Found, error) {
	list, err := alerts.Recent(ctx, s.d.DB, userID)
	return Found{Items: bellItems(list, now, false)}, err
}

// bellItems turns the bell's items of the last day (newest first) into the
// page's: those that ask for a decision, or the others. Of one kind about one
// symbol only the newest is said, with how often it came.
func bellItems(list []alerts.Notification, now time.Time, call bool) []Item {
	var out []Item
	first := map[string]int{} // kind and symbol → its newest item's place in out
	times := map[int]int{}    // that place → how often it came
	for _, n := range list {
		level, isCall := calls[n.Kind]
		if unwatched[n.Kind] {
			level, isCall = Careful, true
		}
		// The watch's are said by the positions, as they are now; a reason's by its own source, until looked at.
		if isCall != call || now.Sub(n.At) > day || guardian.Kind(n.Kind) || n.Kind == reasons.KindBroken || n.Kind == reasons.KindDue {
			continue
		}
		i := Item{Key: "bell:" + n.ID, Kind: n.Kind, Level: level, Text: n.Title, Detail: n.Body, At: &n.At, Rank: 20, Action: &Action{"Open", n.Link}}
		failed := level == Careful && !unwatched[n.Kind]
		if failed {
			i.Kind = "order_failed"
		}
		if !call {
			i.Level = Info
		}
		if bell.Paper(n.Kind) || failed || n.Kind == "order_expired" {
			i.Account = Paper // every order Foretrade fills is a paper one
		}
		if n.Symbol != nil {
			if _, ok := market.Lookup(*n.Symbol); ok {
				i.Symbol = *n.Symbol
				if call && level == Info {
					i.Action = &Action{"Look at " + i.Symbol, "/trade/" + i.Symbol}
				}
			}
			same := n.Kind + ":" + *n.Symbol
			if at, seen := first[same]; seen {
				times[at]++
				continue
			}
			first[same], times[len(out)] = len(out), 1
		}
		out = append(out, i)
	}
	for at, n := range times {
		if n > 1 {
			out[at].Detail = strings.TrimSpace(fmt.Sprintf("%s (%d times in a day)", out[at].Detail, n))
		}
	}
	return out
}

// realResult is what the real accounts stand at, and what was traded in the last day.
func (s *Service) realResult(ctx context.Context, userID string, now time.Time) (Found, error) {
	svc := live.New(s.d)
	snap, err := svc.Snapshot(ctx, userID)
	if err != nil || len(snap.Accounts) == 0 {
		return Found{}, err
	}
	fills, err := svc.Fills(ctx, userID, now.Add(-day))
	if err != nil {
		return Found{}, err
	}
	return Found{Items: realItems(snap, fills)}, nil
}

func realItems(snap live.Snapshot, fills []live.Fill) []Item {
	var pnl, funding, realized float64
	open, priced, funded, told := 0, true, false, 0
	for _, a := range snap.Accounts {
		for _, p := range a.Positions {
			open++
			if p.UnrealizedPnl == nil {
				priced = false
				continue
			}
			pnl += *p.UnrealizedPnl
		}
		if a.FundingPerDay != nil && len(a.Positions) > 0 {
			funding, funded = funding+*a.FundingPerDay, true
		}
	}
	for _, f := range fills {
		if f.RealizedPnl != nil && *f.RealizedPnl != 0 { // exchanges write 0 on an order that only opened
			realized, told = realized+*f.RealizedPnl, told+1
		}
	}
	to := &Action{"Open My trades", "/live"}
	var out []Item
	if open > 0 && priced {
		i := Item{Key: "real:open", Kind: "result", Level: Info, Account: Real, Value: signed(pnl), Action: to,
			Text: fmt.Sprintf("Your %s %s.", strings.TrimPrefix(count(open, "real position"), "1 "), move(open, pnl)), Detail: "Not closed yet, before fees."}
		if funded && math.Abs(funding) >= 0.01 {
			does := "costs"
			if funding > 0 {
				does = "pays you"
			}
			i.Detail += fmt.Sprintf(" At today's rates funding %s about %s a day.", does, usd(funding))
		}
		out = append(out, i)
	}
	if len(fills) > 0 {
		last := fills[len(fills)-1].At
		i := Item{Key: "real:fills", Kind: "result", Level: Info, Account: Real, At: &last, Action: to, Rank: 0.5,
			Text: count(len(fills), "real trade") + " in the last day."}
		if told > 0 {
			i.Value, i.Detail = signed(realized), "Closed trades came to "+signed(realized)+", before fees."
		}
		out = append(out, i)
	}
	return out
}

// paperResult is the paper account's change since the user's day began.
func (s *Service) paperResult(ctx context.Context, userID string, _ time.Time) (Found, error) {
	if s.d.Plan == nil {
		return Found{}, nil
	}
	t, err := s.d.Plan.Today(ctx, userID)
	if err != nil || t.Day.Pnl == nil || math.Abs(*t.Day.Pnl) < 0.005 {
		return Found{}, err
	}
	i := Item{Key: "paper:day", Kind: "result", Level: Info, Account: Paper, Value: signed(*t.Day.Pnl), Action: &Action{"Open the paper account", "/account"},
		Text: "Your paper account " + move(1, *t.Day.Pnl) + " today."}
	if t.Day.PnlPct != nil {
		i.Detail = fmt.Sprintf("That is %s of its value when your day began, open positions included.", percent(math.Abs(*t.Day.PnlPct)))
	}
	return Found{Items: []Item{i}}, nil
}

// brief is the newest written market brief, when it is of the last day.
func (s *Service) brief(ctx context.Context, _ string, now time.Time) (Found, error) {
	b, err := s.d.Research.LatestBrief(ctx)
	if err != nil || b == nil || now.Sub(b.CreatedAt) > day {
		return Found{}, err
	}
	return Found{Items: []Item{{Key: "brief:" + b.ID, Kind: "brief", Level: Info, Rank: 30, Text: b.Headline, Detail: clip(b.Summary, 200),
		At: &b.CreatedAt, Action: &Action{"Read the brief", "/news"}}}}, nil
}

// venues are the exchanges whose hours the page shows: where the stocks behind the perps trade.
var venues = []string{market.NYSE, market.TSE, market.KRX, market.HKEX, market.TWSE}

// hours is when those exchanges next open or close.
func (s *Service) hours(_ context.Context, _ string, now time.Time) (Found, error) {
	var out Found
	for _, v := range venues {
		if h, known := market.HoursAt(v, now); known {
			out.Markets = append(out.Markets, h)
		}
	}
	return out, nil
}

// events is the week's reports of what the user holds or watches, and the releases that move every market.
func (s *Service) events(ctx context.Context, userID string, now time.Time) (Found, error) {
	c, err := calendar.Of(s.d).For(ctx, userID, calendar.Query{Mine: true,
		From: now.UTC().AddDate(0, 0, -1).Format(time.DateOnly), To: now.UTC().AddDate(0, 0, 7).Format(time.DateOnly)})
	if err != nil {
		return Found{}, err
	}
	var out Found
	for _, e := range c.Events {
		if i, ok := eventItem(e, now); ok {
			out.Items = append(out.Items, i)
		}
	}
	return out, nil
}

// late is how long after the close a report may still come.
const late = 6 * time.Hour

func eventItem(e calendar.Event, now time.Time) (Item, bool) {
	i := Item{Key: "event:" + e.ID, Kind: e.Kind, Level: Info, Rank: soon(now, e.At), Text: e.Title, Action: &Action{"Open the calendar", "/calendar"}}
	if e.At.After(now) && e.When != calendar.AllDay {
		i.At = &e.At
	}
	on := func(date string) string {
		d, _ := time.Parse(time.DateOnly, date)
		return d.Format("Mon, Jan 2")
	}
	switch {
	case e.Kind == calendar.Macro:
		return i, e.Major && i.At != nil // the big ones all have an hour
	case e.Kind != calendar.Earnings:
		return Item{}, false // holidays are in the exchanges' hours
	}
	i.Symbol = e.Symbol
	name := e.Name
	if !strings.Contains(name, "(") {
		name += " (" + e.Symbol + ")"
	}
	var say []string
	var over time.Time
	switch {
	case e.Certainty == calendar.Estimated:
		from, _ := time.Parse(time.DateOnly, e.From)
		to, _ := time.Parse(time.DateOnly, e.To)
		over, i.At, i.Rank = to.Add(day), nil, soon(now, from)
		i.Text = fmt.Sprintf("%s may report between %s and %s", name, on(e.From), on(e.To))
		say = append(say, "An estimate from last year's dates: check the company's own page.")
	case e.When == calendar.AllDay:
		over = e.At.Add(day)
		i.Text = name + " reports on " + on(e.Day)
		say = append(say, "The hour isn't known.")
	case e.When == calendar.Before:
		over = e.At
		i.Text = name + " reports before the market opens"
	default:
		over = e.At.Add(late)
		i.Text = name + " reports after the market closes"
	}
	if m, l := e.Moves, e.Liquidation; m != nil && l != nil && l.Held != "" && math.Abs(m.LargestPct) >= l.Pct {
		i.Level = Careful
		say = append(say, fmt.Sprintf("One of its last %d reports moved it by %.1f%%. Your %s %s is liquidated %.1f%% away.", m.N, math.Abs(m.LargestPct), l.Held, l.Side, l.Pct))
	} else if m != nil {
		say = append(say, fmt.Sprintf("Its last %d reports moved it by %.1f%% on the median.", m.N, m.MedianPct))
	}
	i.Detail = strings.Join(say, " ")
	return i, over.After(now)
}

// soon is the Rank of something that happens at at.
func soon(now, at time.Time) float64 { return 10 + max(at.Sub(now).Hours(), 0) }

// nearPct is how close to its level a price is, in percent, for an alert to be said to be near.
const nearPct = 2.0

// planned is the alerts whose level is near, and the schedules of the next day.
func (s *Service) planned(ctx context.Context, userID string, now time.Time) (Found, error) {
	list, err := alerts.List(ctx, s.d, userID, "active", 0)
	if err != nil || len(list) == 0 {
		return Found{}, err
	}
	prices, local := map[string]market.Asset{}, []string{}
	assets, failed := s.d.Market.Assets(ctx)
	for _, a := range assets {
		prices[a.Symbol] = a
	}
	for _, a := range list {
		if a.Currency != nil && !slices.Contains(local, a.Symbol) { // a level in the listing's own currency
			local = append(local, a.Symbol)
		}
	}
	if len(local) > 0 {
		fresh, err := s.d.Market.FillAssets(ctx, local)
		failed = errors.Join(failed, err)
		for _, a := range fresh {
			prices[a.Symbol] = a
		}
	}
	var out Found
	for _, a := range list {
		if i, ok := plannedItem(a, prices, now); ok {
			out.Items = append(out.Items, i)
		}
	}
	return out, failed // the schedules are known without a price
}

func plannedItem(a alerts.Alert, prices map[string]market.Asset, now time.Time) (Item, bool) {
	i := Item{Key: "alert:" + a.ID, Level: Info, Symbol: a.Symbol, Detail: clip(a.Note, 120), Action: &Action{"Open Automations", "/automations"}}
	if a.Action == "buy" || a.Action == "sell" {
		i.Account = Paper
	}
	switch a.Trigger {
	case "schedule":
		if a.NextRunAt == nil || a.NextRunAt.Sub(now) > day {
			return i, false
		}
		i.Kind, i.At, i.Rank = "schedule", a.NextRunAt, soon(now, *a.NextRunAt)
		about := ""
		if a.Symbol != "" {
			about = " on " + a.Symbol
		}
		switch a.Action {
		case "buy", "sell":
			i.Text = "A scheduled paper " + a.Action + " of " + a.Symbol + "."
		case "research":
			i.Text = "Your scheduled research" + about + " runs."
		default:
			i.Text = "Your scheduled brief" + about + " arrives."
		}
		return i, true
	case "price", "drawdown":
		level, ccy := 0.0, ""
		switch {
		case a.Drawdown != nil:
			level, ccy = a.Drawdown.Threshold, a.Drawdown.Currency
		case a.Price != nil:
			level = *a.Price
			if a.Currency != nil {
				ccy = *a.Currency
			}
		}
		x, ok := prices[a.Symbol]
		if !ok || x.Halted {
			return i, false
		}
		at := x.Price
		if ccy != "" && ccy != "USD" {
			if x.QuoteFeed == nil || x.QuoteFeed.Currency != ccy {
				return i, false
			}
			at = x.QuoteFeed.LocalPrice
		}
		away := math.Abs(level/at-1) * 100
		if !(at > 0) || !(level > 0) || away > nearPct {
			return i, false
		}
		i.Kind, i.Rank, i.Value = "alert_near", away, percent(away)
		i.Text = fmt.Sprintf("%s is %s from your alert at %s.", a.Symbol, i.Value, alerts.InCurrency(level, ccy))
		if a.Action == "buy" || a.Action == "sell" {
			i.Text = fmt.Sprintf("%s is %s from your paper %s order at %s.", a.Symbol, i.Value, a.Action, alerts.InCurrency(level, ccy))
		}
		i.Action = &Action{"Look at " + a.Symbol, "/trade/" + a.Symbol}
		return i, true
	}
	return i, false
}

// due is the user's forecasts that resolve within a week.
func (s *Service) due(ctx context.Context, userID string, now time.Time) (Found, error) {
	rows, err := s.d.DB.Query(ctx, `select id::text, question, resolution_date from forecasts f
		where user_id = $1 and status = 'completed' and outcome is null and seeded_from is null
		  and resolution_date between $2::date and $2::date + 7
		  and not exists (select 1 from forecasts c where c.parent_id = f.id and c.status = 'completed') -- a re-run stands for the one before it
		order by resolution_date, created_at desc limit 20`, userID, now)
	if err != nil {
		return Found{}, err
	}
	items, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (Item, error) {
		var id, question string
		var on time.Time
		err := r.Scan(&id, &question, &on)
		end := on.Add(day - time.Second) // it is decided when the day is over, UTC
		return Item{Key: "forecast:" + id, Kind: "forecast", Level: Info, At: &end, Rank: soon(now, end), Text: "Your forecast is decided: " + clip(question, 120),
			Action: &Action{"Open the forecast", "/forecasts/" + id}}, err
	})
	return Found{Items: items}, err
}

var fits = map[string]string{"fits": "Fits", "fits_warnings": "Fits, with warnings", "close": "Close"}

// ideas is the head of the conviction ideas: what trades as a perpetual, else any.
func (s *Service) ideas(ctx context.Context, _ string, _ time.Time) (Found, error) {
	svc := value.Of(s.d)
	b, err := svc.Ideas(ctx, value.Filter{Fit: "ideas", Perp: true, Limit: limits[Ideas]})
	if err == nil && b.Total == 0 {
		b, err = svc.Ideas(ctx, value.Filter{Fit: "ideas", Limit: limits[Ideas]})
	}
	if err != nil {
		return Found{}, err
	}
	var out Found
	for n, x := range b.Ideas {
		out.Items = append(out.Items, idea(x, n))
	}
	return out, nil
}

func idea(x value.Idea, n int) Item {
	var parts []string
	if x.PE != nil {
		p := "P/E " + ratio(*x.PE)
		if x.PEMedian != nil {
			p += ", usually " + ratio(*x.PEMedian)
		}
		parts = append(parts, p)
	}
	if x.From52w != nil && *x.From52w < 0 {
		parts = append(parts, percent(-*x.From52w)+" below its 52-week high")
	}
	if x.EPSGrowth != nil {
		way := "up "
		if *x.EPSGrowth < 0 {
			way = "down "
		}
		parts = append(parts, "earnings "+way+percent(math.Abs(*x.EPSGrowth))+" in a year")
	}
	if n := len(x.Warnings); n > 0 {
		parts = append(parts, count(n, "warning"))
	}
	return Item{Key: "idea:" + x.Symbol, Kind: "idea", Level: Info, Symbol: x.Symbol, Text: x.Name, Detail: strings.Join(parts, " · "),
		Value: fits[x.Fit], Rank: float64(n), Action: &Action{"Read the case", "/ideas/" + x.Symbol}}
}

// signed is "+$194.00" or "−$12.30".
func signed(x float64) string {
	if x < 0 {
		return "−" + usd(x)
	}
	return "+" + usd(x)
}

// move is "is up $12" or "are down $3".
func move(n int, pnl float64) string {
	verb, way := "are", "up "
	if n == 1 {
		verb = "is"
	}
	if pnl < 0 {
		way = "down "
	}
	return verb + " " + way + usd(pnl)
}

// ratio is "12.3", "184": one decimal under 100.
func ratio(x float64) string {
	digits := 1
	if math.Abs(x) >= 99.95 {
		digits = 0
	}
	return strings.TrimSuffix(strconv.FormatFloat(x, 'f', digits, 64), ".0")
}

func clip(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return strings.TrimSpace(string(r[:n-1])) + "…"
	}
	return s
}
