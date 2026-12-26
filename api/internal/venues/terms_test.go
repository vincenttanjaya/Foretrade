package venues

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/vincenttanjaya/Foretrade/api/internal/app"
	"github.com/vincenttanjaya/Foretrade/api/internal/app/apptest"
	"github.com/vincenttanjaya/Foretrade/api/internal/bell"
	"github.com/vincenttanjaya/Foretrade/api/internal/market"
	"github.com/vincenttanjaya/Foretrade/api/internal/paper"
	"github.com/vincenttanjaya/Foretrade/api/internal/store/storetest"
)

type tiers = []paper.PerpTier

var (
	monday   = time.Date(2027, 1, 4, 9, 0, 0, 0, time.UTC)
	standard = tiers{{UpTo: 200e3, MaxLeverage: 20, MaintenanceRate: 0.03}, {UpTo: 500e3, MaxLeverage: 10, MaintenanceRate: 0.06}}
	strict   = tiers{{UpTo: 200e3, MaxLeverage: 10, MaintenanceRate: 0.05}, {UpTo: 500e3, MaxLeverage: 5, MaintenanceRate: 0.12}}
	loose    = tiers{{UpTo: 300e3, MaxLeverage: 20, MaintenanceRate: 0.03}, {UpTo: 500e3, MaxLeverage: 10, MaintenanceRate: 0.06}}
)

func terms(x tiers) *paper.ContractTerms { return &paper.ContractTerms{Tiers: x, FundingCap: 0.0225} }

func TestCompare(t *testing.T) {
	seen := monday.Add(-24 * time.Hour)
	was := func(status string, x tiers) map[string]known {
		k := known{Status: status, Since: seen, Seen: seen}
		if x != nil {
			k.Terms = terms(x)
		}
		return map[string]known{"NVDAUSDT": k}
	}
	is := func(status string, x tiers) reading {
		r := reading{Status: map[string]string{}, Terms: map[string]paper.ContractTerms{}}
		if status != "" {
			r.Status["NVDAUSDT"] = status
		}
		if x != nil {
			r.Terms["NVDAUSDT"] = *terms(x)
		}
		return r
	}
	for name, x := range map[string]struct {
		old   map[string]known
		got   reading
		first bool
		kinds string // of the changes once a second read agrees
		quiet bool   // nothing waits for a second read
	}{
		"nothing new":                {was(trading, standard), is(trading, standard), false, "", true},
		"other steps":                {was(trading, standard), is(trading, strict), false, "terms", false},
		"halted":                     {was(trading, standard), is(paper.Halted, standard), false, "halted", false},
		"halted, with other steps":   {was(trading, standard), is(paper.Halted, strict), false, "halted terms", false},
		"resumed":                    {was(paper.Halted, standard), is(trading, standard), false, "resumed", false},
		"gone from both lists":       {was(trading, standard), is("", nil), false, "delisted", false},
		"gone, but it has steps":     {was(trading, standard), is("", standard), false, "halted", false},
		"gone already":               {was(paper.Delisted, standard), is("", nil), false, "", true},
		"back":                       {was(paper.Delisted, standard), is(trading, standard), false, "listed", false},
		"new":                        {nil, is(trading, standard), false, "listed", false},
		"new to a server's first":    {nil, is(trading, standard), true, "", true},
		"recorded, first read":       {was("", standard), is(trading, standard), true, "", true},
		"recorded, other steps":      {was("", standard), is(trading, strict), true, "terms", false},
		"steps known for once":       {was(trading, nil), is(trading, standard), false, "", true},
		"no steps in an answer":      {was(trading, standard), is(trading, nil), false, "", true},
		"only the steps were read":   {was(trading, standard), reading{Terms: is("", strict).Terms}, false, "terms", false},
		"only the tickers were read": {was(trading, standard), reading{Status: is(paper.Halted, nil).Status}, false, "halted", false},
		"nothing was read":           {was(trading, standard), reading{}, false, "", true},
	} {
		next, changes, waiting := compare(x.old, x.got, nil, x.first, monday)
		if len(changes) != 0 || (len(waiting) == 0) != x.quiet {
			t.Errorf("%s, once: %+v, waiting %v", name, changes, waiting)
		}
		if k, stored := next["NVDAUSDT"]; !x.quiet && stored && x.old != nil && k.Terms != x.old["NVDAUSDT"].Terms && !k.Terms.Equal(*x.old["NVDAUSDT"].Terms) {
			t.Errorf("%s: believed at once", name)
		}
		_, changes, waiting = compare(x.old, x.got, waiting, x.first, monday)
		var kinds []string
		for _, c := range changes {
			kinds = append(kinds, c.Kind)
			if c.Symbol != "NVDA" || c.Contract != "NVDAUSDT" || !c.At.Equal(monday) || c.Kind == KindTerms && (c.Before == nil || c.After == nil || !c.BeforeAt.Equal(seen)) {
				t.Errorf("%s: %+v", name, c)
			}
		}
		if got := strings.Join(kinds, " "); got != x.kinds || len(waiting) != 0 {
			t.Errorf("%s, twice: %q, want %q; waiting %v", name, got, x.kinds, waiting)
		}
	}
	// A second read that says something else again is a first one.
	_, _, waiting := compare(was(trading, standard), is(trading, strict), nil, false, monday)
	if _, changes, _ := compare(was(trading, standard), is(trading, loose), waiting, false, monday); len(changes) != 0 {
		t.Errorf("two different answers: %+v", changes)
	}
	// What was confirmed today keeps its first day.
	next, _, _ := compare(was(trading, standard), is(trading, standard), nil, false, monday)
	if k := next["NVDAUSDT"]; !k.Since.Equal(seen) || !k.Seen.Equal(monday) {
		t.Errorf("%+v", k)
	}
}

func TestSound(t *testing.T) {
	old, raw := map[string]known{}, func() market.PopdexTerms {
		out := market.PopdexTerms{Status: map[string]string{}, Tiers: map[string][]market.PopdexTier{}, FundingCaps: map[string]float64{}}
		for i := range 20 {
			c := fmt.Sprintf("C%dUSDT", i)
			out.Status[c], out.FundingCaps[c] = market.PopdexTrading, 0.0225
			out.Tiers[c] = []market.PopdexTier{{UpTo: 200e3, MaxLeverage: 20, MaintenanceRate: 0.03}}
		}
		return out
	}
	for c := range raw().Status {
		old[c] = known{Status: trading, Terms: terms(standard)}
	}
	for name, x := range map[string]struct {
		spoil    func(*market.PopdexTerms)
		status   int // contracts believed
		terms    int
		problems int
		cap      float64
	}{
		"whole": {func(*market.PopdexTerms) {}, 20, 20, 0, 0.0225},
		"no answer": {func(r *market.PopdexTerms) {
			*r = market.PopdexTerms{StatusErr: errors.New("x"), TiersErr: errors.New("y")}
		}, 0, 0, 2, 0},
		"half of the tickers":     {func(r *market.PopdexTerms) { drop(r.Status, 10) }, 0, 20, 1, 0.0225},
		"half of the steps":       {func(r *market.PopdexTerms) { drop(r.Tiers, 10) }, 20, 0, 1, 0},
		"two contracts gone":      {func(r *market.PopdexTerms) { drop(r.Status, 2); drop(r.Tiers, 2) }, 18, 18, 0, 0.0225},
		"one contract is garbled": {func(r *market.PopdexTerms) { r.Tiers["C1USDT"][0].MaintenanceRate = 3 }, 20, 19, 0, 0.0225},
		"a third are garbled": {func(r *market.PopdexTerms) {
			for i := range 7 {
				r.Tiers[fmt.Sprintf("C%dUSDT", i)][0].MaxLeverage = 0
			}
		}, 20, 0, 1, 0},
		"no funding caps": {func(r *market.PopdexTerms) { r.FundingCaps, r.FundingCapsErr = nil, errors.New("z") }, 20, 20, 1, 0.0225},
		"funding caps in another unit": {func(r *market.PopdexTerms) {
			for c := range r.FundingCaps {
				r.FundingCaps[c] = 0.0225 / 8
			}
		}, 20, 20, 1, 0.0225},
		"a contract in another coin": {func(r *market.PopdexTerms) { r.Status["C1USDC"] = "Trading"; r.Tiers["C1USDC"] = r.Tiers["C1USDT"] }, 20, 20, 0, 0.0225},
	} {
		r := raw()
		x.spoil(&r)
		got, problems := sound(old, r)
		if len(got.Status) != x.status || len(got.Terms) != x.terms || len(problems) != x.problems || (got.Terms == nil) != (x.terms == 0) || got.Terms["C5USDT"].FundingCap != x.cap && got.Terms["C19USDT"].FundingCap != x.cap {
			t.Errorf("%s: %d listed, %d with terms, %v", name, len(got.Status), len(got.Terms), problems)
		}
	}
}

func drop[V any](m map[string]V, n int) {
	for i := range n {
		delete(m, fmt.Sprintf("C%dUSDT", i))
	}
}

func TestSays(t *testing.T) {
	for name, x := range map[string]struct {
		c         Change
		says      []string
		direction string
	}{
		"stricter": {Change{Kind: KindTerms, Before: terms(standard), After: terms(strict)}, []string{"Maximum leverage 20× → 10×", "Maintenance margin 3% → 5% on the first $200K",
			"10× now up to $200K, was $500K", "New step: 5× up to $500K, 12% maintenance"}, "tighter"},
		"looser": {Change{Kind: KindTerms, Before: terms(standard), After: terms(loose)}, []string{"20× now up to $300K, was $200K"}, "looser"},
		"funding only": {Change{Kind: KindTerms, Before: terms(standard), After: &paper.ContractTerms{Tiers: standard, FundingCap: 0.03}},
			[]string{"Highest funding 2.25% → 3% per 8 hours"}, ""},
		"a new contract":          {Change{Kind: KindListed, Venue: PopDEX, After: terms(standard)}, []string{"New on PopDEX, up to 20×"}, ""},
		"a new one without terms": {Change{Kind: KindListed, Venue: Binance}, []string{"New on Binance"}, ""},
		"halted":                  {Change{Kind: KindHalted, Venue: PopDEX}, []string{"PopDEX takes no orders in it for now"}, ""},
	} {
		if got := x.c.Says(); !slices.Equal(got, x.says) || x.c.Direction() != x.direction {
			t.Errorf("%s: %q %q", name, got, x.c.Direction())
		}
	}
	var many tiers
	for i := range 12 {
		many = append(many, paper.PerpTier{UpTo: float64(i+1) * 1e5, MaxLeverage: 50 - i, MaintenanceRate: 0.01 + float64(i)/1e4})
	}
	if got := (Change{Kind: KindTerms, Before: terms(standard), After: terms(many)}).Says(); len(got) != mostSays || !strings.Contains(got[mostSays-1], "more changes") {
		t.Errorf("%q", got)
	}
}

// exchange is a fake of PopDEX's public lists over markettest's prices.
type exchange struct {
	mu     sync.Mutex
	status map[string]string
	tiers  map[string]tiers
	down   bool
	garble func(rows []map[string]any) []map[string]any // of the steps
	asked  int
}

func (x *exchange) set(f func()) {
	x.mu.Lock()
	defer x.mu.Unlock()
	f()
}

func newExchange(t *testing.T, d *app.Deps) *exchange {
	x := &exchange{status: map[string]string{}, tiers: map[string]tiers{}}
	recorded, _ := paper.Recorded()
	for c, r := range recorded {
		x.status[c], x.tiers[c] = market.PopdexTrading, r.Tiers
	}
	up, err := url.Parse(d.Market.PopdexBase)
	if err != nil {
		t.Fatal(err)
	}
	other := httputil.NewSingleHostReverseProxy(up)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		x.mu.Lock()
		defer x.mu.Unlock()
		var rows []map[string]any
		switch path := strings.TrimPrefix(r.URL.Path, "/api/v1/"); path {
		case "market/tickers":
			for c, s := range x.status {
				rows = append(rows, map[string]any{"symbol": c, "status": s, "markPrice": "235"})
			}
		case "config/symbols":
			for c := range x.tiers {
				rows = append(rows, map[string]any{"symbol": c, "fundingCap": fmt.Sprint(recorded[c].FundingCap + map[bool]float64{true: 0.0225}[recorded[c].FundingCap == 0])})
			}
		case "config/futures-tier":
			x.asked++
			for c, list := range x.tiers {
				from := 0.0
				for _, s := range list {
					rows = append(rows, map[string]any{"symbol": c, "minTierValue": fmt.Sprint(from), "maxTierValue": fmt.Sprint(s.UpTo), "leverage": fmt.Sprint(s.MaxLeverage), "mmr": fmt.Sprint(s.MaintenanceRate)})
					from = s.UpTo
				}
			}
			if x.garble != nil {
				rows = x.garble(rows)
			}
		default:
			other.ServeHTTP(w, r)
			return
		}
		if x.down {
			http.Error(w, "down", http.StatusBadGateway)
			return
		}
		json.NewEncoder(w).Encode(map[string]any{"code": "200", "cursor": "", "data": rows})
	}))
	t.Cleanup(srv.Close)
	d.Market.PopdexBase = srv.URL
	return x
}

// env is a server with the watch, whose clock the test turns.
type env struct {
	*apptest.Env
	x     *exchange
	watch *termsWatch
	now   time.Time
}

func setup(t *testing.T) *env {
	e := &env{Env: apptest.New(t, Register, apptest.Options{}), now: monday}
	e.x = newExchange(t, e.Deps)
	t.Cleanup(func() { paper.SetTerms(nil) })
	paper.SetTerms(nil)
	e.start()
	return e
}

func (e *env) start() { e.watch = &termsWatch{d: e.Deps, clock: func() time.Time { return e.now }} }

// day reads once a day has passed, and again as often as the watch asks to be sure.
func (e *env) day(t *testing.T) {
	t.Helper()
	e.now = e.now.Add(24 * time.Hour)
	for range 4 {
		wait := e.watch.read(t.Context())
		if wait != confirmAfter {
			return
		}
		e.now = e.now.Add(wait)
	}
	t.Fatal("it never settled")
}

func (e *env) bell(t *testing.T, user string) (out []bell.Posted) {
	t.Helper()
	if err := e.watch.tell(t.Context()); err != nil {
		t.Fatal(err)
	}
	list, err := bell.List(t.Context(), e.DB, user)
	if err != nil {
		t.Fatal(err)
	}
	return list
}

func (e *env) changes(t *testing.T) (n int) {
	t.Helper()
	if err := e.DB.QueryRow(t.Context(), "select count(*) from venue_changes").Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func (e *env) exec(t *testing.T, sql string, args ...any) {
	t.Helper()
	if _, err := e.DB.Exec(t.Context(), sql, args...); err != nil {
		t.Fatal(err)
	}
}

// buy opens a paper position on perp rules.
func (e *env) buy(t *testing.T, user, symbol string, notional float64, leverage int) paper.Portfolio {
	t.Helper()
	if mode, _ := e.Paper.Mode(t.Context(), user); mode != paper.ModePerp {
		if _, err := e.Paper.ResetTo(t.Context(), user, paper.ModePerp); err != nil {
			t.Fatal(err)
		}
	}
	_, p, err := e.Paper.Order(t.Context(), user, paper.OrderRequest{Symbol: symbol, Side: "buy", Notional: &notional, Leverage: &leverage})
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func cap(symbol string) int {
	m, _ := paper.PopdexMargin(symbol)
	return m.MaxLeverage
}

// The whole way: a first read that changes nothing, a cut that two reads
// agree on, what each user is told of it, once, and a restart.
func TestTermsWatch(t *testing.T) {
	e, ctx := setup(t), t.Context()
	holder, watcher, nobody, standardUser := e.User, storetest.User(t, e.DB), storetest.User(t, e.DB), storetest.User(t, e.DB)
	e.buy(t, holder, "NVDA", 90_000, 20)
	e.exec(t, "update accounts set cash = cash - 92000 where user_id = $1", holder) // $8,000 behind it
	before, err := e.Paper.Portfolio(ctx, holder)
	if err != nil || before.Positions[0].Perp.LiquidationPrice == nil {
		t.Fatalf("%+v %v", before, err)
	}
	e.exec(t, `with l as (insert into watchlists (user_id, name, place) values ($1, 'Mine', 0) returning id) insert into watchlist_items (list_id, symbol, place) select id, s, 0 from l, unnest(array['NVDA', 'TSLA']) s`, watcher)
	qty := 1.0
	if _, _, err := e.Paper.Order(ctx, standardUser, paper.OrderRequest{Symbol: "NVDA", Side: "buy", Qty: &qty}); err != nil {
		t.Fatal(err)
	}

	e.day(t)
	if n := e.changes(t); n != 0 || !paper.InForce().ReadAt().Equal(e.now) || e.x.asked != 1 {
		t.Fatalf("the first read: %d changes, read at %v, asked %d times", n, paper.InForce().ReadAt(), e.x.asked)
	}
	if got := PopdexTerms(e.now); got.Old || !got.Read || got.AsOf != "2027-01-05" {
		t.Errorf("%+v", got)
	}

	// PopDEX cuts NVDA to 10×.
	e.x.set(func() { e.x.tiers["NVDAUSDT"] = strict })
	e.now = e.now.Add(24 * time.Hour)
	if wait := e.watch.read(ctx); wait != confirmAfter || cap("NVDA") != 20 || e.changes(t) != 0 {
		t.Fatalf("one read alone was believed: again in %v, cap %d", wait, cap("NVDA"))
	}
	e.now = e.now.Add(confirmAfter)
	if wait := e.watch.read(ctx); wait < termsEvery || cap("NVDA") != 10 || cap("TSLA") != 20 || e.changes(t) != 1 {
		t.Fatalf("two that agree: again in %v, cap %d", wait, cap("NVDA"))
	}

	got := e.bell(t, holder)
	after, err := e.Paper.Portfolio(ctx, holder)
	if err != nil || len(got) != 1 {
		t.Fatalf("%+v %v", got, err)
	}
	liq := func(p paper.Portfolio) string { return paper.Money(*p.Positions[0].Perp.LiquidationPrice) }
	n := got[0]
	if n.Urgency != bell.Urgent || n.Topic != bell.Positions || n.Link != "/account" || *n.Symbol != "NVDA" || !strings.HasPrefix(n.Title, "Paper NVDA long: PopDEX's new terms bring liquidation closer") ||
		!strings.Contains(n.Body, liq(before)+" before, "+liq(after)+" now") || !strings.Contains(n.Body, "20× is above the new maximum of 10×") || !strings.Contains(n.Body, "Maximum leverage 20× → 10×") {
		t.Errorf("the holder, %s before and %s after:\n%+v", liq(before), liq(after), n)
	}
	for user, name := range map[string]string{watcher: "the watcher", standardUser: "a holder without leverage"} {
		if got := e.bell(t, user); len(got) != 1 || got[0].Kind != kindWatched || got[0].Urgency != bell.Low || got[0].Topic != "" || got[0].Title != "PopDEX changed its terms for NVDA" {
			t.Errorf("%s: %+v", name, got)
		}
	}
	if got := e.bell(t, nobody); len(got) != 0 {
		t.Errorf("a user it does not concern: %+v", got)
	}

	// A restart: the same terms from the table, nothing told again, though the server died before it noted that it had.
	paper.SetTerms(nil)
	e.exec(t, "update venue_changes set told_at = null")
	if err := Restore(ctx, e.DB); err != nil || cap("NVDA") != 10 || paper.InForce().AsOf() != "2027-01-06" {
		t.Fatalf("restored: %v, cap %d, as of %s", err, cap("NVDA"), paper.InForce().AsOf())
	}
	e.start()
	for _, u := range []string{holder, watcher, standardUser} {
		if got := e.bell(t, u); len(got) != 1 {
			t.Errorf("told %d times", len(got))
		}
	}
	e.day(t)
	if n := e.changes(t); n != 1 {
		t.Errorf("%d changes after a restart", n)
	}
	m, _ := paper.PopdexMargin("NVDA")
	if m.AsOf != "2027-01-07" || m.Tiers[0] != strict[0] {
		t.Errorf("%+v", m)
	}
	// The history has both sides in full.
	var was, is paper.ContractTerms
	if err := e.DB.QueryRow(ctx, "select before, after from venue_changes").Scan(&was, &is); err != nil || was.Tiers[0].MaxLeverage != 20 || len(was.Tiers) != 6 || !is.Same(*terms(strict)) {
		t.Errorf("%v %+v %+v", err, was, is)
	}
}

// No answer that is partial, garbled or absent changes a term or tells anyone.
func TestTermsKeptThroughBadAnswers(t *testing.T) {
	e := setup(t)
	e.buy(t, e.User, "NVDA", 10_000, 20)
	e.day(t)
	good := paper.InForce().AsOf()
	for name, spoil := range map[string]func(){
		"no answer": func() { e.x.down = true },
		"half the list": func() {
			e.x.garble = func(rows []map[string]any) []map[string]any {
				return slices.DeleteFunc(rows, func(r map[string]any) bool { return r["symbol"].(string) > "M" })
			}
		},
		"maintenance in percent": func() {
			e.x.garble = func(rows []map[string]any) []map[string]any {
				for _, r := range rows {
					r["mmr"] = "3"
				}
				return rows
			}
		},
		"another name for a field": func() {
			e.x.garble = func(rows []map[string]any) []map[string]any {
				for _, r := range rows {
					r["cap"] = r["leverage"]
					delete(r, "leverage")
				}
				return rows
			}
		},
	} {
		e.x.set(func() { e.x.down, e.x.garble = false, nil; spoil() })
		var waits []time.Duration
		for range 7 {
			e.now = e.now.Add(12 * time.Hour)
			waits = append(waits, e.watch.read(t.Context()))
		}
		if cap("NVDA") != 20 || e.changes(t) != 0 || paper.InForce().AsOf() != good || len(e.bell(t, e.User)) != 0 {
			t.Errorf("%s: cap %d, %d changes, as of %s", name, cap("NVDA"), e.changes(t), paper.InForce().AsOf())
		}
		if waits[0] != retryFirst || waits[1] != 2*retryFirst || waits[6] != retryMost {
			t.Errorf("%s: asked again after %v", name, waits)
		}
		if got := PopdexTerms(e.now); !got.Old || got.AsOf != good || !strings.Contains(got.Says, "could not be read since") {
			t.Errorf("%s: %+v", name, got)
		}
		e.watch.failures = 0
	}
	// One contract garbled: only that one waits.
	e.x.set(func() {
		e.x.down = false
		e.x.garble = func(rows []map[string]any) []map[string]any {
			for _, r := range rows {
				if r["symbol"] == "NVDAUSDT" {
					r["leverage"] = "many"
				}
			}
			return rows
		}
		e.x.tiers["TSLAUSDT"] = strict
	})
	e.day(t)
	nvda, _ := paper.PopdexMargin("NVDA")
	if cap("TSLA") != 10 || nvda.MaxLeverage != 20 || nvda.AsOf != good {
		t.Errorf("TSLA %d; NVDA %d as of %s, not %s", cap("TSLA"), nvda.MaxLeverage, nvda.AsOf, good)
	}
}

// Listings, halts and contracts that go, and what a real account is told.
func TestTermsOfRealPositions(t *testing.T) {
	e := setup(t)
	manual := storetest.User(t, e.DB)
	// On PopDEX itself: a cross short of AAPL at 20× and an isolated long of GME.
	state := `{"at": "2027-01-04T09:00:00Z", "overview": {"equity": 3000}, "stops": [], "positions": [
		{"venueSymbol": "AAPLUSDT", "symbol": "AAPL", "side": "short", "qty": 100, "entry": 330, "mark": 332, "leverage": 20, "marginMode": "cross", "margin": 1660, "unrealized": -200, "liquidation": 341.5},
		{"venueSymbol": "GMEUSDT", "symbol": "GME", "side": "long", "qty": 100, "entry": 22, "mark": 22, "leverage": 4, "marginMode": "isolated", "margin": 550, "unrealized": 0}]}`
	e.exec(t, `insert into live_accounts (user_id, venue, label, address, synced_at, state) values ($1, 'popdex', 'Main', '0xabc', now(), $2)`, e.User, state)
	e.exec(t, `with a as (insert into live_accounts (user_id, venue, label, balance, balance_at) values ($1, 'manual', 'By hand', 9000, now()) returning id)
		insert into live_manual (account_id, user_id, symbol, venue_symbol, side, qty, entry, leverage, opened_at) select id, $1, 'AAPL', 'AAPL', 'long', 100, 332, 20, now() from a`, manual)
	e.day(t)

	e.x.set(func() {
		e.x.tiers["AAPLUSDT"] = strict
		delete(e.x.status, "GMEUSDT")
		delete(e.x.tiers, "GMEUSDT")
		e.x.status["PLTRUSDT"], e.x.tiers["PLTRUSDT"] = market.PopdexTrading, standard
		e.x.status["TSLAUSDT"] = "Suspended"
	})
	e.day(t)
	kinds := map[string]string{}
	rows, _ := e.DB.Query(t.Context(), "select "+changeColumns+" from venue_changes")
	for rows.Next() {
		c, err := scanChange(rows)
		if err != nil {
			t.Fatal(err)
		}
		kinds[c.Symbol] += c.Kind
	}
	if len(kinds) != 4 || kinds["AAPL"] != KindTerms || kinds["GME"] != KindDelisted || kinds["PLTR"] != KindListed || kinds["TSLA"] != KindHalted {
		t.Fatalf("%v", kinds)
	}
	if cap("PLTR") != 20 {
		t.Errorf("a new contract's own terms: %d", cap("PLTR"))
	}

	list := e.bell(t, e.User)
	if len(list) != 2 {
		t.Fatalf("%+v", list)
	}
	for _, n := range list {
		if n.Topic != bell.Positions || n.Link != "/live" || n.Kind != kindHeld {
			t.Errorf("%+v", n)
		}
		switch *n.Symbol {
		case "AAPL": // 2450 behind the cross short: liquidated at (33200+2450)/(100×1.03032) before, and closer at 5%
			if n.Urgency != bell.Urgent || !strings.HasPrefix(n.Title, "Real AAPL short: PopDEX's new terms bring liquidation closer") || !strings.Contains(n.Body, "$346.01 before, $339.42 now; the price is $332.00") ||
				!strings.Contains(n.Body, "PopDEX itself last gave $341.50.") {
				t.Errorf("%+v", n)
			}
		case "GME":
			if n.Urgency != bell.Normal || n.Title != "Real GME long: PopDEX no longer lists it" || !strings.Contains(n.Body, "open positions") {
				t.Errorf("%+v", n)
			}
		}
	}
	// Typed in, so it may be anywhere: said as a condition, and never urgent.
	if list := e.bell(t, manual); len(list) != 1 || list[0].Urgency != bell.Normal || list[0].Title != "Real AAPL long: PopDEX changed its margin terms" || !strings.HasPrefix(list[0].Body, "If this position (By hand) is on PopDEX:") || !strings.Contains(list[0].Body, "before, ") {
		t.Errorf("%+v", list)
	}

	// The page: the changes newest first, the user's own marked, and how old each exchange's terms are.
	w := e.Do("GET", "/api/market/terms-changes", nil)
	got := apptest.JSON[struct {
		Exchanges []Terms
		Changes   []changeView
	}](t, w)
	if w.Code != 200 || len(got.Changes) != 4 || len(got.Exchanges) != 1 || got.Exchanges[0].AsOf != "2027-01-06" {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	for _, c := range got.Changes {
		if c.Mine != (c.Symbol == "AAPL" || c.Symbol == "GME") || len(c.Says) == 0 || c.From.After(c.At) || c.Direction != map[string]string{"AAPL": "tighter"}[c.Symbol] {
			t.Errorf("%+v", c)
		}
	}
	if w := e.Do("GET", "/api/market/terms-changes?limit=1", nil); strings.Count(w.Body.String(), `"contract"`) != 1 {
		t.Errorf("%s", w.Body)
	}
	for _, bad := range []string{"0", "201", "x"} {
		if w := e.Do("GET", "/api/market/terms-changes?limit="+bad, nil); w.Code != 400 {
			t.Errorf("limit %s: %d", bad, w.Code)
		}
	}
	if w := e.DoAs(nil, "GET", "/api/market/terms-changes", nil); w.Code != 401 {
		t.Errorf("signed out: %d", w.Code)
	}
}

// The same contract at three exchanges: a change at one is news to who holds it there, and to nobody else.
func TestTermsReachWhoHoldsItAtThatExchange(t *testing.T) {
	e := setup(t)
	users := map[string]string{}
	for venue, symbol := range map[string]string{"popdex": "NVDA", "binance": "NVDA@BINANCE", "bitget": "NVDA"} {
		users[venue] = storetest.User(t, e.DB)
		// Binance's has no price: nothing is worked out for it, so nobody waits for one.
		e.exec(t, `insert into live_accounts (user_id, venue, label, address, synced_at, state) values ($1, $2, 'Main', '0xabc', now(), jsonb_build_object('overview', '{"equity": 9000}'::jsonb, 'positions',
			jsonb_build_array(jsonb_build_object('venueSymbol', 'NVDAUSDT', 'symbol', $3::text, 'side', 'long', 'qty', 10, 'entry', 100, 'mark', case $2 when 'binance' then null else 100 end, 'leverage', 5, 'marginMode', 'cross'))))`, users[venue], venue, symbol)
	}
	e.day(t)
	e.x.set(func() { e.x.tiers["NVDAUSDT"] = strict })
	e.day(t)
	told := func(want map[string]int) {
		t.Helper()
		for venue, user := range users {
			if list := e.bell(t, user); len(list) != want[venue] {
				t.Errorf("%s: %+v", venue, list)
			}
		}
	}
	told(map[string]int{"popdex": 1})
	e.exec(t, `insert into venue_changes (venue, contract, symbol, kind, before_at, at) values ('Binance', 'NVDAUSDT', 'NVDA@BINANCE', 'delisted', $1, $1)`, e.now)
	told(map[string]int{"popdex": 1, "binance": 1})
	for venue, want := range map[string]int{"popdex": 1, "binance": 1, "bitget": 0} {
		list, err := (&termsWatch{d: e.Deps}).audience(t.Context(), []what{{Change: Change{Venue: PopDEX, Contract: "NVDAUSDT", Symbol: "NVDA"}}, {Change: Change{Venue: Binance, Contract: "NVDAUSDT", Symbol: "NVDA@BINANCE"}}}, users[venue])
		if err != nil || len(list) != want {
			t.Errorf("%s: %v %v", venue, list, err)
		}
	}
}

// Many at once are one notice for who only watches them; a position without a
// price is told of after a while, with its number called unknown.
func TestTellLateAndTogether(t *testing.T) {
	e := setup(t)
	e.buy(t, e.User, "NVDA", 10_000, 20)
	for _, s := range []string{"TSLA", "AAPL", "MSFT"} {
		e.exec(t, "insert into value_saves (user_id, symbol) values ($1, $2)", e.User, s)
	}
	e.day(t)
	e.x.set(func() {
		for _, s := range []string{"TSLA", "AAPL", "MSFT", "NVDA"} {
			e.x.tiers[s+"USDT"] = loose
		}
	})
	e.day(t)
	e.Binance.Down("xyz:NVDA", true)
	if _, err := e.Market.FreshAssets(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := e.watch.tell(t.Context()); !errors.Is(err, errNoNumbers) {
		t.Fatalf("without a price: %v", err)
	}
	e.now = e.now.Add(tellPatience + time.Minute)
	list := e.bell(t, e.User)
	if len(list) != 2 {
		t.Fatalf("%+v", list)
	}
	for _, n := range list {
		switch n.Kind {
		case kindHeld:
			if n.Urgency != bell.Normal || !strings.Contains(n.Body, "is unknown") || !strings.Contains(n.Body, "20× now up to $300K") {
				t.Errorf("%+v", n)
			}
		case kindWatched:
			if n.Title != "PopDEX changed 3 markets you watch" || n.Symbol != nil || !strings.Contains(n.Body, "AAPL: 20× now up to $300K") {
				t.Errorf("%+v", n)
			}
		}
	}
}

func TestCompareBinance(t *testing.T) {
	seen := monday.Add(-24 * time.Hour)
	old := map[string]known{"AUSDT": {Status: "TRADING", Seen: seen}, "BUSDT": {Status: "TRADING", Seen: seen}, "CUSDT": {Status: "SETTLING", Seen: seen}, "DUSDT": {Status: "TRADING", Seen: seen}}
	offered := []market.FuturesContract{{Contract: "AUSDT", Status: "TRADING"}, {Contract: "BUSDT", Status: "DELISTED"}, {Contract: "CUSDT", Status: "TRADING"}, {Contract: "DUSDT", Status: "PENDING_TRADING"},
		{Contract: "EUSDT", Status: "TRADING", Onboard: monday.Add(-time.Hour)}, {Contract: "FUSDT", Status: "TRADING", Onboard: monday.AddDate(-1, 0, 0)}}
	var got []string
	for _, c := range compareBinance(old, offered, monday) {
		got = append(got, c.Contract+" "+c.Kind)
	}
	if want := []string{"BUSDT delisted", "CUSDT resumed", "DUSDT halted", "EUSDT listed"}; !slices.Equal(got, want) {
		t.Errorf("%q, want %q", got, want)
	}
	if got := compareBinance(nil, offered, monday); len(got) != 0 {
		t.Errorf("a server's first list: %+v", got)
	}
}

func TestRunTermsStops(t *testing.T) {
	e := setup(t)
	ctx, stop := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() { RunTerms(ctx, e.Deps); close(done) }()
	stop()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("still running")
	}
}
