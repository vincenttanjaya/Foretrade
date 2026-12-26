package value

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/vincenttanjaya/Foretrade/api/internal/app/apptest"
	"github.com/vincenttanjaya/Foretrade/api/internal/llm/llmtest"
	"github.com/vincenttanjaya/Foretrade/api/internal/yahoo"
	"github.com/vincenttanjaya/Foretrade/api/internal/yahoo/yahootest"
)

func rising(x float64) float64 { return 100 + 100*x }

// grown is ch with closes added for every weekday up to a day, at the last
// close times by.
func grown(ch yahoo.Chart, to time.Time, by float64) yahoo.Chart {
	last := ch.Bars[len(ch.Bars)-1]
	ch.Bars = append([]yahoo.Bar{}, ch.Bars...)
	for d := last.T.AddDate(0, 0, 1); !d.After(to.Add(23 * time.Hour)); d = d.AddDate(0, 0, 1) {
		if d.Weekday() != time.Saturday && d.Weekday() != time.Sunday {
			c := last.C * by
			ch.Bars = append(ch.Bars, yahoo.Bar{T: d, O: c, H: c, L: c, C: c, Adj: c, V: 1})
		}
	}
	return ch
}

// twoStocks has PFE fitting and LLY judged but not picked, as of today.
func twoStocks(t *testing.T) (e env, pfe, lly, spx yahoo.Chart) {
	e = setup(t, apptest.Options{}, all())
	e.only(t, "PFE LLY")
	pfe, lly = named(bars(date("2026-12-23"), 5, "USD", soldOff), "PFE"), named(bars(date("2026-12-23"), 5, "USD", rising), "LLY")
	spx = named(bars(date("2026-12-23"), 5, "USD", rising), indexSymbol)
	e.Yahoo.Set(pfe)
	e.Yahoo.Set(lly)
	e.Yahoo.Set(spx)
	e.Yahoo.SetFundamentals("PFE", asYahoo(0.10)...)
	e.Yahoo.SetFundamentals("LLY", asYahoo(0.10)...)
	e.run(t)
	return e, pfe, lly, spx
}

func (e env) on(t *testing.T, day string) {
	t.Helper()
	e.s.clock = func() time.Time { return date(day).Add(23 * time.Hour) }
	e.run(t)
}

func (e env) proof(t *testing.T) Proof {
	t.Helper()
	w := e.Do("GET", "/api/value/record", nil)
	if w.Code != 200 {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	return apptest.JSON[Proof](t, w)
}

func TestAPickIsKeptAsItWasShown(t *testing.T) {
	e, _, _, _ := twoStocks(t)
	ctx := context.Background()
	p := e.proof(t)
	if f := p.Forward; f.Count != 1 || f.Since != "2026-12-24" || f.Status != tooFew || len(f.Lines) != 4 || len(f.Picks) != 1 {
		t.Fatalf("%+v", f)
	}
	if q := p.Forward.Picks[0]; q.Symbol != "PFE" || q.Price == nil || !about(*q.Price, 75) || q.To != "" || q.Change != nil || q.IndexOf != "S&P 500" {
		t.Fatalf("nothing has happened to it yet: %+v", q)
	}
	var verdict, on, version string
	e.scan(t, &verdict, "select scores->'business'->>'verdict' from value_picks")
	e.scan(t, &on, "select price_on::text from value_picks")
	e.scan(t, &version, "select rules from value_picks")
	if verdict != pass || on != "2026-12-23" || version != rulesVersion {
		t.Fatalf("%s %s %s", verdict, on, version)
	}
	var members []string
	e.scan(t, &members, "select symbols from value_cohorts where region = 'us'")
	if strings.Join(members, " ") != "LLY PFE" {
		t.Fatalf("the list that day: %v", members)
	}
	// It cannot be made better afterwards, or taken away.
	for _, sql := range []string{"update value_picks set price = 1", "delete from value_picks", "update value_cohorts set symbols = '{}'", "delete from value_cohorts"} {
		if _, err := e.DB.Exec(ctx, sql); err == nil || !strings.Contains(err.Error(), "never changed") {
			t.Errorf("%s: %v", sql, err)
		}
	}
	e.on(t, "2026-12-28") // it still fits: the same pick
	if p := e.proof(t); p.Forward.Count != 1 {
		t.Fatalf("picked twice: %+v", p.Forward)
	}
}

func TestResultsFallDue(t *testing.T) {
	e, pfe, lly, spx := twoStocks(t)
	set := func(to string, a, b, i float64) {
		e.Yahoo.Set(grown(pfe, date(to), a))
		e.Yahoo.Set(grown(lly, date(to), b))
		e.Yahoo.Set(grown(spx, date(to), i))
	}
	// The first close after the page showed it is the 24th's: up 10%, from which all of this counts.
	pfe, lly, spx = grown(pfe, date("2026-12-24"), 1.1), grown(lly, date("2026-12-24"), 1), grown(spx, date("2026-12-24"), 1)
	pfe, lly, spx = grown(pfe, date("2026-12-25"), 1), grown(lly, date("2026-12-25"), 1), grown(spx, date("2026-12-25"), 1)
	set("2027-01-20", 1.2, 0.9, 1.05)
	e.on(t, "2027-01-20")
	if l := e.proof(t).Forward; l.Lines[0].N != 0 || l.Picks[0].Change == nil || !about(*l.Picks[0].Change, 20) || !about(*l.Picks[0].Index, 5) {
		t.Fatalf("four weeks on: %+v %+v", l.Lines[0], l.Picks[0])
	}
	set("2027-01-25", 1.2, 0.9, 1.05)
	e.on(t, "2027-01-25")
	l := e.proof(t).Forward.Lines[0]
	if l.N != 1 || !about(*l.Median, 20) || !about(*l.Index.Median, 15) || l.List.N != 1 || !about(*l.List.Average, 15) || l.Index.Status != tooFew {
		t.Fatalf("against the index +5%% and a list of +20%% and −10%%: %+v", l)
	}
	if _, err := e.DB.Exec(context.Background(), "update value_pick_outcomes set price_pct = 99"); err == nil {
		t.Fatal("a result was changed")
	}
}

// A stock Yahoo stops serving is not dropped: it counts at its last price, in
// the picks and in the list, once a month has passed.
func TestADelistedPickStillCounts(t *testing.T) {
	e, pfe, lly, spx := twoStocks(t)
	e.Yahoo.Set(grown(pfe, date("2027-01-08"), 0.4))
	e.Yahoo.Set(grown(lly, date("2027-01-08"), 1))
	e.Yahoo.Set(grown(spx, date("2027-01-08"), 1))
	e.on(t, "2027-01-08")
	e.Yahoo.SetErr("PFE", yahootest.NotFound("PFE"))
	e.Yahoo.Set(grown(lly, date("2027-03-01"), 1))
	e.Yahoo.Set(grown(spx, date("2027-03-01"), 1))
	e.on(t, "2027-02-05")
	if l := e.proof(t).Forward.Lines[0]; l.N != 0 {
		t.Fatalf("it may still come back: %+v", l)
	}
	e.on(t, "2027-03-01")
	f := e.proof(t).Forward
	if l := f.Lines[0]; l.N != 1 || l.Gone != 1 || !about(*l.Median, 0) || !f.Picks[0].Gone {
		t.Fatalf("%+v %+v", l, f.Picks[0])
	}
	var gone int
	e.scan(t, &gone, "select list_gone from value_pick_outcomes")
	if gone != 1 {
		t.Fatalf("%d gone in the list", gone)
	}
}

// Yahoo failing on a stock is not the stock being gone.
func TestAFailingReadIsNotADelisting(t *testing.T) {
	e, _, lly, spx := twoStocks(t)
	e.Yahoo.SetErr("PFE", yahootest.Down)
	e.Yahoo.Set(grown(lly, date("2027-03-01"), 1))
	e.Yahoo.Set(grown(spx, date("2027-03-01"), 1))
	e.on(t, "2027-03-01")
	if l := e.proof(t).Forward.Lines[0]; l.N != 0 {
		t.Fatalf("%+v", l)
	}
}

func TestVerdictsAreKeptAndTested(t *testing.T) {
	e := noteEnv(t, func(llmtest.Request) llmtest.Reply { return llmtest.Reply{Text: goodNote} })
	for range 2 { // asking again adds nothing
		e.settled(t, apptest.JSON[started](t, e.Do("POST", "/api/value/notes", map[string]string{"symbol": "PFE"})).Note.ID)
	}
	v := e.proof(t).Verdicts
	if v.Count != 1 || v.Waiting != 1 || v.Other != 0 || len(v.Lines) != 2 || v.Lines[0].Temporary.N != 0 || !strings.Contains(v.Rule, "at least half") {
		t.Fatalf("%+v", v)
	}
	if _, err := e.DB.Exec(context.Background(), "update value_verdicts set verdict = 'structural'"); err == nil {
		t.Fatal("a verdict was changed")
	}
	pfe := named(bars(date("2026-12-23"), 5, "USD", soldOff), "PFE")
	e.Yahoo.Set(grown(pfe, date("2027-06-25"), 1.35)) // 75 → 101, of a high near 126
	e.on(t, "2027-06-25")
	v = e.proof(t).Verdicts
	if v.Waiting != 0 || v.Lines[0].Temporary != (Tally{1, 1}) || v.Lines[1].Temporary.N != 0 || v.Lines[0].Status != tooFew {
		t.Fatalf("%+v", v)
	}
}

func TestReplayJob(t *testing.T) {
	e, _, _, _ := twoStocks(t)
	ctx := context.Background()
	end := date("2026-12-23")
	e.Yahoo.Set(fell(end, "PFE"))
	e.Yahoo.Set(named(bars(end, 10, "USD", rising), "LLY"))
	e.Yahoo.Set(named(bars(end, 10, "USD", rising), indexSymbol))
	if p := e.proof(t).Past; p.State != pastWaiting || p.Status != tooFew || len(p.Lines) != 0 || len(p.Biases) != 0 {
		t.Fatalf("%+v", p)
	}
	// The indexes of Asia are not there yet: the run stops, and keeps what it has.
	if err := e.s.replay(ctx); err == nil {
		t.Fatal("finished without its indexes")
	}
	if p := e.proof(t).Past; p.State != pastRunning || p.Read != 2 || p.Of != 2 {
		t.Fatalf("%+v", p)
	}
	for ticker := range indexNames {
		e.Yahoo.Set(named(bars(end, 10, "USD", rising), ticker))
	}
	e.Yahoo.SetErr("PFE", yahootest.Down) // it was read before: it is not asked for again
	if err := e.s.replay(ctx); err != nil {
		t.Fatal(err)
	}
	p := e.proof(t).Past
	if p.State != pastDone || p.Companies != 2 || p.Judged < 10 || p.Dated != 0 || p.Unread != 0 || p.Picks < 1 || len(p.Lines) != 4 || p.FinishedAt == nil {
		t.Fatalf("%+v", p)
	}
	if p.Biases[0].Leans != "flatters" || !strings.Contains(p.Biases[0].Text, "still exist") || p.Status != tooFew {
		t.Fatalf("%+v", p)
	}
	var rows, runs int
	e.scan(t, &rows, "select count(*) from value_replay_rows")
	if err := e.s.replay(ctx); err != nil {
		t.Fatal(err)
	}
	e.scan(t, &runs, "select count(*) from value_replays")
	if rows != 0 || runs != 1 {
		t.Fatalf("%d rows left, %d runs", rows, runs)
	}
	e.s.clock = func() time.Time { return today.Add(replayEvery + day) }
	e.Yahoo.SetErr("PFE", nil)
	if err := e.s.replay(ctx); err != nil {
		t.Fatal(err)
	}
	if e.scan(t, &runs, "select count(*) from value_replays"); runs != 2 {
		t.Fatalf("%d runs a quarter later", runs)
	}
}

func TestRecordNeedsASession(t *testing.T) {
	e := setup(t, apptest.Options{}, Options{})
	if w := e.DoAs(nil, http.MethodGet, "/api/value/record", nil); w.Code != 401 {
		t.Fatal(w.Code)
	}
	p := e.proof(t)
	if p.Past.State != pastOff || p.Forward.Count != 0 || p.Forward.Text != "Not enough to say: no 6-month result yet." || p.Forward.Picks == nil || p.Rule == "" {
		t.Fatalf("%+v", p)
	}
}

// A market we have no index for is said to have none.
func TestHomeIndex(t *testing.T) {
	for sym, want := range map[string]string{"PFE": "^GSPC", "TSM": "^TWII", "SMSN": "^KS11", "MAYBANK": "", "INFY": "", "TENCENT": "^HSI", "DBS": "^STI"} {
		if got := homeIndex(asset(t, sym)); got != want {
			t.Errorf("%s: %q, want %q", sym, got, want)
		}
	}
	for _, a := range covered() {
		if i := homeIndex(a); i != "" && indexNames[i] == "" {
			t.Fatalf("%s: %s has no name", a.Symbol, i)
		}
	}
}
