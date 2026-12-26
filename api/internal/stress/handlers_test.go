package stress

import (
	"math"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/vincenttanjaya/Foretrade/api/internal/app/apptest"
	"github.com/vincenttanjaya/Foretrade/api/internal/live"
	"github.com/vincenttanjaya/Foretrade/api/internal/yahoo"
	"github.com/vincenttanjaya/Foretrade/api/internal/yahoo/yahootest"
)

// closes are n weekdays that swing by up to 1% and fall by drop on the bar that is back from the last.
func closes(n int, price, seed, drop float64, back int) []float64 {
	out := make([]float64, n)
	for i := range out {
		if i == n-back {
			price *= 1 - drop
		}
		out[i] = price * (1 + 0.01*math.Sin(float64(i)*seed))
	}
	return out
}

type env struct {
	*apptest.Env
	s *Service
}

// newEnv is a user on perp rules with $100,000 of paper money, the day after yahootest's newest bar.
func newEnv(t *testing.T) env {
	e := apptest.New(t, Register, apptest.Options{})
	live.New(e.Deps).Register(e.Mux)
	s := Of(e.Deps)
	s.clock = func() time.Time { return yahootest.End.AddDate(0, 0, 1) }
	// Chips fall 12% on the same bar in New York; Samsung, asleep then, opens 12% lower on the next.
	for _, c := range []yahoo.Chart{
		yahootest.Daily("NVDA", "USD", closes(700, 200, 1.3, 0.12, 100)...),
		yahootest.Daily("AMD", "USD", closes(700, 600, 1.3, 0.12, 100)...),
		yahootest.Daily("LLY", "USD", closes(700, 1300, 2.2, 0, 1)...),
		yahootest.Daily("^GSPC", "USD", closes(700, 6000, 1.3, 0.03, 100)...),
		yahootest.Daily("CRWV", "USD", closes(200, 90, 1, 0, 1)...), // under a year
	} {
		e.Yahoo.Set(c)
	}
	late := closes(700, 200, 1.3, 0.12, 100) // each New York day, one bar later
	seoul := yahootest.Daily("005930.KS", "USD", append(late[:1:1], late[:699]...)...)
	seoul.Meta.Timezone, seoul.Meta.ExchangeName = "Asia/Seoul", "KSC"
	for i := range seoul.Bars { // 09:00 in Seoul
		seoul.Bars[i].T = seoul.Bars[i].T.Add(-13*time.Hour - 30*time.Minute)
	}
	e.Yahoo.Set(seoul)
	if _, err := e.Paper.ResetTo(t.Context(), e.User, "perp"); err != nil {
		t.Fatal(err)
	}
	return env{e, s}
}

func (e env) buy(t *testing.T, symbol string, usd float64) {
	t.Helper()
	side := "buy"
	if usd < 0 {
		side, usd = "sell", -usd
	}
	if w := e.Do("POST", "/api/orders", map[string]any{"symbol": symbol, "side": side, "notional": usd}); w.Code >= 300 {
		t.Fatalf("order: %d %s", w.Code, w.Body)
	}
}

type answer struct {
	Books []Book `json:"books"`
}

func (e env) books(t *testing.T) []Book {
	t.Helper()
	w := e.Do("GET", "/api/risk", nil)
	if w.Code != 200 {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	return apptest.JSON[answer](t, w).Books
}

func TestBooks(t *testing.T) {
	e := newEnv(t)
	e.Paper.Register(e.Mux, e.Auth.Require)
	if b := e.books(t); len(b) != 1 || b[0].Account != Paper || len(b[0].Positions) != 0 || len(b[0].Answer) != 0 || b[0].Past.Days != 0 || b[0].RoomPct != nil {
		t.Fatalf("nothing held: %+v", b)
	}
	e.buy(t, "NVDA", 400_000)
	e.buy(t, "AMD", 200_000)
	e.buy(t, "SMSN", 200_000)
	e.buy(t, "CRWV", 10_000)
	b := e.books(t)[0]

	w := b.Past.WorstDays[0]
	// The bar 100 back is a day in New York; Samsung's fall is in its next open, and still the same day here.
	if len(w.Moves) != 3 || w.Fate != Liquidated || w.On != w.From || b.Past.Liquidated == 0 {
		t.Fatalf("worst day %+v", w)
	}
	for _, m := range w.Moves {
		if m.MovePct > -10 || m.MovePct < -14 {
			t.Errorf("%s moved %.1f%% that day, want about -12%%", m.Symbol, m.MovePct)
		}
	}
	sum := 0.0
	for _, m := range w.Moves {
		sum += m.Pnl
	}
	near(t, "the moves add up", sum, w.Pnl)
	if w.EquityPct == nil || w.Need <= 0 || b.Past.Need < w.Need {
		t.Errorf("%+v", w)
	}
	if k := b.Bets.Clusters; len(k) != 1 || len(k[0].Symbols) != 3 || b.Bets.Effective > 1.3 {
		t.Errorf("bets %+v", b.Bets)
	}
	if !strings.HasPrefix(b.Answer[0], "3 positions, about 1.") || !strings.Contains(b.Answer[0], "move together: ") || !strings.Contains(b.Answer[1], "It ends in a liquidation; $") {
		t.Errorf("answer %q", b.Answer)
	}
	if b.Market == nil || b.Market.Usd < 800_000 {
		t.Errorf("market %+v", b.Market)
	}
	i := slices.IndexFunc(b.Positions, func(p Position) bool { return p.Symbol == "CRWV" })
	if p := b.Positions[i]; p.LeftOut != leftShort || p.Sessions != 200 || p.RiskPct != nil || math.Abs(b.LeftOutPct-10.0/8.1) > 0.1 {
		t.Errorf("a short history: %+v, left out %v%%", p, b.LeftOutPct)
	}
	if p := b.Positions[0]; p.Symbol != "NVDA" || !p.Estimated || p.Group != Chips || p.RiskPct == nil {
		t.Errorf("%+v", p)
	}
	if b.Cut == nil || len(b.Cuts) != 3 || b.Cut.PerDollar < b.Cuts[2].PerDollar || b.Cut.Saves <= 0 {
		t.Errorf("cut %+v of %+v", b.Cut, b.Cuts)
	}
	if b.RoomPct == nil || !b.RoomKnown || *b.RoomPct <= 0 || *b.RoomPct > 12 {
		t.Errorf("room %v", b.RoomPct)
	}
	if !slices.ContainsFunc(b.Notes, func(n string) bool { return strings.Contains(n, "Asian stock") }) {
		t.Errorf("notes %q", b.Notes)
	}

	// A history that can't be read is said and doesn't take the page with it.
	e.s.series = map[string]*read{}
	e.Yahoo.SetErr("AMD", yahoo.ErrUnavailable)
	b = e.books(t)[0]
	i = slices.IndexFunc(b.Positions, func(p Position) bool { return p.Symbol == "AMD" })
	if b.Positions[i].LeftOut != leftUnread || b.LeftOutPct < 20 || b.Past.Days == 0 {
		t.Errorf("%+v, left out %v%%", b.Positions[i], b.LeftOutPct)
	}
}

// A real account is a book of its own: it never changes the paper one, and nothing of it can be ordered.
func TestRealIsApart(t *testing.T) {
	e := newEnv(t)
	e.Paper.Register(e.Mux, e.Auth.Require)
	e.buy(t, "LLY", 10_000)
	before := e.books(t)[0]
	for _, p := range []map[string]any{
		{"symbol": "NVDA", "side": "long", "qty": 100, "entry": 235, "leverage": 20},
		{"symbol": "MYSTERY", "side": "long", "qty": 1, "entry": 100, "leverage": 10},
	} {
		if w := e.Do("POST", "/api/live/positions", p); w.Code != 201 {
			t.Fatalf("%d %s", w.Code, w.Body)
		}
	}
	got := e.books(t)
	if len(got) != 2 || got[1].Account != Real || !got[1].Estimated || got[1].Equity != nil || got[0].Gross != before.Gross || len(got[0].Positions) != 1 {
		t.Fatalf("%+v", got)
	}
	r := got[1]
	i := slices.IndexFunc(r.Positions, func(p Position) bool { return p.Symbol == "MYSTERY" })
	if p := r.Positions[i]; p.LeftOut != leftUnpriced || p.Value != nil {
		t.Errorf("without a price: %+v", p)
	}
	// Without a balance each stands on its own margin: 5% of the entry, liquidated by a 12% fall.
	if w := r.Past.WorstDays[0]; w.Fate != Liquidated || !slices.Equal(w.Lost, []string{"NVDA"}) || w.EquityPct != nil {
		t.Errorf("%+v", w)
	}
	other := e.Session(newUser(t, e))
	if b := apptest.JSON[answer](t, e.DoAs(other, "GET", "/api/risk", nil)).Books; len(b) != 1 || len(b[0].Positions) != 0 {
		t.Errorf("another user sees %+v", b)
	}
	if w := e.DoAs(other, "GET", "/api/risk/what-if?chips=-10&book="+r.ID, nil); w.Code != 404 {
		t.Errorf("another user's account: %d", w.Code)
	}
}

func newUser(t *testing.T, e env) string {
	t.Helper()
	var id string
	if err := e.DB.QueryRow(t.Context(), `insert into users (email, name, password_hash) values ('other@example.com', 'Other', 'x') returning id::text`).Scan(&id); err != nil {
		t.Fatal(err)
	}
	return id
}

func TestWhatIf(t *testing.T) {
	e := newEnv(t)
	e.Paper.Register(e.Mux, e.Auth.Require)
	e.buy(t, "NVDA", 200_000)
	e.buy(t, "LLY", 100_000)
	get := func(q string) Trial {
		t.Helper()
		w := e.Do("GET", "/api/risk/what-if?"+q, nil)
		if w.Code != 200 {
			t.Fatalf("%s: %d %s", q, w.Code, w.Body)
		}
		return apptest.JSON[Trial](t, w)
	}
	size := func(symbol string) float64 {
		for _, p := range e.books(t)[0].Positions {
			if p.Symbol == symbol {
				return *p.Value
			}
		}
		return 0
	}
	nvda, lly := size("NVDA"), size("LLY")

	x := get("chips=-10&stocks=-5")
	if x.After != nil || x.Before.Shock == nil || x.Before.Shock.Fate != Kept {
		t.Fatalf("%+v", x.Before.Shock)
	}
	near(t, "chips -10%, stocks -5%", x.Before.Shock.Pnl, -0.10*nvda-0.05*lly)
	if x = get("chips=-60"); x.Before.Shock.Fate != Liquidated || x.Before.Shock.Need <= 0 {
		t.Errorf("%+v", x.Before.Shock)
	}
	if x = get("coins=-90"); x.Before.Shock.Pnl != 0 {
		t.Errorf("coins move an account without coins: %+v", x.Before.Shock)
	}

	x = get("symbol=AMD&side=long&size=300000&leverage=20")
	a := x.After
	if a == nil || a.Trade.Fits == nil || !*a.Trade.Fits || a.Trade.Leverage != 20 {
		t.Fatalf("%+v", a)
	}
	near(t, "the fee", a.Trade.Fee, 96)
	near(t, "gross", a.Gross, nvda+lly+300_000)
	near(t, "equity", *a.Equity, *x.Before.Equity-96)
	if a.Past.WorstDays[0].Pnl >= x.Before.Past.WorstDays[0].Pnl-30_000 || *a.RoomPct >= *x.Before.RoomPct {
		t.Errorf("one more chip stock makes the worst day %v from %v and the room %v from %v", a.Past.WorstDays[0].Pnl, x.Before.Past.WorstDays[0].Pnl, *a.RoomPct, *x.Before.RoomPct)
	}
	// Selling what is held shrinks it, and closing it leaves the other alone.
	if x = get("symbol=NVDA&side=short&size=100000"); math.Abs(x.After.Gross-(nvda+lly-100_000)) > 1e-6 {
		t.Errorf("gross after a part is sold: %v", x.After.Gross)
	}
	if x = get("symbol=AMD&side=long&size=9000000&leverage=20"); *x.After.Trade.Fits {
		t.Error("$9,000,000 is said to fit")
	}
	if b := e.books(t)[0]; len(b.Positions) != 2 {
		t.Error("a question placed an order")
	}
	for _, q := range []string{"", "chips=x", "chips=-95", "symbol=NOSUCH&size=10", "symbol=NVDA", "symbol=NVDA&size=10&side=up", "symbol=NVDA&size=10&leverage=21", "symbol=NVDA&size=10&leverage=x", "symbol=NVDA&size=1e12"} {
		if w := e.Do("GET", "/api/risk/what-if?"+q, nil); w.Code != 400 {
			t.Errorf("%q: %d %s", q, w.Code, w.Body)
		}
	}
	if w := e.DoAs(nil, "GET", "/api/risk", nil); w.Code != 401 {
		t.Errorf("without a session: %d", w.Code)
	}
}

// Only a position at PopDEX is on PopDEX's steps whatever its leverage: 50× is not on offer there.
func TestARealAccountElsewhereIsNotOnPopdexSteps(t *testing.T) {
	rate := func(venue string) float64 {
		b := realBook(live.Account{Venue: venue, Estimated: !live.Synced(venue), Equity: new(1000.0), Positions: []live.Position{{Symbol: "NVDA", VenueSymbol: "NVDAUSDT", Side: live.Long, Notional: new(5000.0), Leverage: new(50.0), MarginMode: "cross"}}})
		return b.h.legs[0].terms.Maintenance(5000)
	}
	typed := rate(live.VenueManual)
	if there := rate(live.VenuePopdex); there == typed {
		t.Fatalf("the test tells nothing: %v", there)
	}
	for _, venue := range []string{live.VenueBinance, live.VenueBitget} {
		if got := rate(venue); got != typed {
			t.Errorf("%s: %v, want %v as for one typed in", venue, got, typed)
		}
	}
}
