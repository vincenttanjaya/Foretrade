package journal

import (
	"math"
	"strings"
	"testing"
	"time"

	"github.com/vincenttanjaya/Foretrade/api/internal/app/apptest"
	"github.com/vincenttanjaya/Foretrade/api/internal/paper"
	"github.com/vincenttanjaya/Foretrade/api/internal/store/storetest"
)

// answered are n closed trades said to work with chance pct, of which won did.
func answered(pct, won, n int) (out []Trade) {
	for i := range n {
		t := Trade{Status: "closed", Pnl: -5, Sure: &Sure{Pct: pct}}
		if i < won {
			t.Pnl = 5
		}
		out = append(out, t)
	}
	return out
}

func TestCalibration(t *testing.T) {
	t.Run("held back under 20", func(t *testing.T) {
		ts := append(answered(80, 3, 19), Trade{Status: "closed", Pnl: 3}, // without an answer
			Trade{Status: "open", Pnl: 9, Sure: &Sure{Pct: 80}}, Trade{Status: "reset", Sure: &Sure{Pct: 80}}, Trade{Status: "partial", Sure: &Sure{Pct: 80}})
		c := calibrate(ts)
		if c.Trades != 19 || c.Need != 20 || c.Open != 1 || c.NoResult != 2 || c.All != nil || len(c.Levels) != 0 || c.Score != nil || c.Headline != "" || c.Detail != "" {
			t.Fatalf("%+v", c)
		}
		if c = calibrate(append(ts, answered(80, 1, 1)...)); c.Trades != 20 || c.All == nil || c.Score == nil {
			t.Fatalf("at 20: %+v", c)
		}
	})
	t.Run("the sentence", func(t *testing.T) {
		c := calibrate(append(answered(80, 11, 20), answered(60, 12, 22)...))
		if c.Headline != "When you said 80%, it worked 55% of the time (11 of 20)." || !strings.Contains(c.Detail, "less often than you said") {
			t.Fatalf("%q %q", c.Headline, c.Detail)
		}
		if len(c.Levels) != 2 || c.Levels[0].Said != 80 || c.Levels[0].Verdict != "over" || c.Levels[1].Verdict != "unclear" || c.All.Worked != 23 || math.Abs(c.All.Said-(80*20+60*22)/42.0) > 1e-9 {
			t.Fatalf("%+v %+v", c.Levels, c.All)
		}
		if low, high := *c.Levels[0].Rate.Low, *c.Levels[0].Rate.High; math.Abs(low-34.2) > .1 || math.Abs(high-74.2) > .1 {
			t.Errorf("Wilson of 11 in 20: %v to %v", low, high)
		}
	})
	t.Run("a win of nothing did not work", func(t *testing.T) {
		ts := answered(50, 0, 20)
		for i := range ts {
			ts[i].Pnl = 0
		}
		if c := calibrate(ts); c.All.Worked != 0 {
			t.Fatalf("%+v", c.All)
		}
	})
	t.Run("costs that are not known are said", func(t *testing.T) {
		ts := answered(50, 10, 20)
		ts[0].FeesMissing, ts[1].FundingMissing = true, true
		if c := calibrate(ts); c.CostsMissing != 2 {
			t.Fatalf("%+v", c)
		}
	})
}

func TestSureVerdicts(t *testing.T) {
	for _, c := range []struct {
		pct, won, n int
		want        string
	}{
		{80, 0, 9, "early"}, // however bad: nine trades
		{80, 6, 10, "unclear"},
		{80, 5, 10, "over"},
		{30, 7, 10, "under"},
		{80, 16, 20, "unclear"}, // spot on, but 58 to 92 says little
		{80, 80, 100, "fits"},
		{90, 20, 20, "fits"},
		{50, 0, 10, "over"},
	} {
		if r := sureRow(float64(c.pct), c.won, c.n); r.Verdict != c.want {
			t.Errorf("%d%%, %d of %d: %s (%v to %v), want %s", c.pct, c.won, c.n, r.Verdict, *r.Rate.Low, *r.Rate.High, c.want)
		}
	}
}

func TestSureScore(t *testing.T) {
	// By hand: 20 at 80% of which 11 worked: (11×0.04 + 9×0.64)/20 = 0.31; the average, 55%, scores 0.55×0.45 = 0.2475.
	s := calibrate(answered(80, 11, 20)).Score
	if math.Abs(s.Brier-.31) > 1e-9 || math.Abs(s.Average-.2475) > 1e-9 || math.Abs(s.AveragePct-55) > 1e-9 || s.Verdict != "too_few" || s.Need != 50 {
		t.Fatalf("%+v", s)
	}
	// Chances that tell good trades from bad ones beat the average; loud ones that don't lose to it.
	if s = calibrate(append(answered(90, 36, 40), answered(30, 12, 40)...)).Score; s.Verdict != "ahead" || s.Brier >= s.Average {
		t.Fatalf("%+v", s)
	}
	if s = calibrate(append(answered(90, 20, 40), answered(30, 20, 40)...)).Score; s.Verdict != "behind" {
		t.Fatalf("%+v", s)
	}
	if s = calibrate(answered(80, 60, 60)).Score; s.Average != 0 || math.IsNaN(s.Brier) { // every one worked
		t.Fatalf("%+v", s)
	}
}

func TestSureOnATrade(t *testing.T) {
	e, _ := newEnv(t, apptest.Options{})
	ctx := t.Context()
	type reply struct{ Trade Trade }
	open := func(sure *int) string {
		t.Helper()
		x, _, err := e.Paper.Order(ctx, e.User, paper.OrderRequest{Symbol: "ETH", Side: "buy", Qty: new(1.0), Sure: sure})
		if err != nil {
			t.Fatal(err)
		}
		return "p_" + x.ID
	}
	shut := func() {
		t.Helper()
		if _, _, err := e.Paper.Close(ctx, e.User, "ETH", ""); err != nil {
			t.Fatal(err)
		}
	}
	read := func(id string) Trade { t.Helper(); return get[reply](t, e, "/api/journal/trades/"+id).Trade }
	put := func(id, body string, code int) string {
		t.Helper()
		return do(t, e, "PUT", "/api/journal/trades/"+id+"/sure", body, code)
	}

	id := open(new(70))
	x := read(id)
	if x.Sure == nil || x.Sure.Pct != 70 || x.SureUntil == nil || !x.SureUntil.Equal(x.OpenedAt.Add(5*time.Minute)) {
		t.Fatalf("%+v until %v", x.Sure, x.SureUntil)
	}
	put(id, `{"pct":80}`, 200)
	put(id, `{"pct":null}`, 200)
	if x = read(id); x.Sure != nil {
		t.Fatalf("taken back: %+v", x.Sure)
	}
	put(id, `{"pct":60}`, 200)
	for body, want := range map[string]string{`{}`: "Send pct", `{"pct":55}`: "sure must be", `{"pct":"60"}`: "Send pct", `{"pct":60.5}`: "Send pct", `{"other":1}`: ""} {
		if got := put(id, body, 400); !strings.Contains(got, want) {
			t.Errorf("%s: %s", body, got)
		}
	}
	put("p_6f0f1f1e-3d55-4c53-9b1c-6a3f0c1d2e3f", `{"pct":60}`, 404)

	shut()
	if got := put(id, `{"pct":90}`, 409); !strings.Contains(got, "first 5 minutes") {
		t.Error(got)
	}
	if x = read(id); x.Status != "closed" || x.Sure == nil || x.Sure.Pct != 60 || x.SureUntil != nil {
		t.Fatalf("closed: %+v", x)
	}

	// Its time over, while it is still open.
	id = open(new(50))
	for _, q := range []string{"update trades set created_at = created_at - interval '6 minutes'", "update trade_sure set at = at - interval '6 minutes'"} {
		if _, err := e.DB.Exec(ctx, q+" where user_id = $1", e.User); err != nil {
			t.Fatal(err)
		}
	}
	put(id, `{"pct":90}`, 409)
	shut()

	// Too often.
	id = open(nil)
	for range sureMost {
		put(id, `{"pct":40}`, 200)
	}
	if got := put(id, `{"pct":50}`, 409); !strings.Contains(got, "too often") {
		t.Error(got)
	}

	// A reset cuts it off, keeps what was said, and counts it nowhere.
	if _, err := e.Paper.Reset(ctx, e.User); err != nil {
		t.Fatal(err)
	}
	if x = read(id); x.Status != "reset" || x.Sure == nil || x.Sure.Pct != 40 || x.SureUntil != nil {
		t.Fatalf("after a reset: %+v", x)
	}
	c := get[struct{ Sure Calibration }](t, e, "/api/journal/stats").Sure
	if c.Trades != 2 || c.NoResult != 1 || c.All != nil {
		t.Fatalf("%+v", c)
	}

	// Another user's.
	other := storetest.User(t, e.DB)
	y, _, err := e.Paper.Order(ctx, other, paper.OrderRequest{Symbol: "ETH", Side: "buy", Qty: new(1.0), Sure: new(90)})
	if err != nil {
		t.Fatal(err)
	}
	put("p_"+y.ID, `{"pct":30}`, 404)
}

// The trade closes after it was read and before the answer is stored.
func TestSureLosesToAClose(t *testing.T) {
	e, s := newEnv(t, apptest.Options{})
	ctx := t.Context()
	x, _, err := e.Paper.Order(ctx, e.User, paper.OrderRequest{Symbol: "ETH", Side: "buy", Qty: new(1.0), Sure: new(70)})
	if err != nil {
		t.Fatal(err)
	}
	h, err := s.load(ctx, e.User, Paper)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := e.Paper.Close(ctx, e.User, "ETH", ""); err != nil {
		t.Fatal(err)
	}
	if err := s.saySure(ctx, e.User, h.find("p_"+x.ID), new(90)); err == nil || !strings.Contains(err.Error(), "changed just now") {
		t.Fatal(err)
	}
	if got := get[struct{ Trade Trade }](t, e, "/api/journal/trades/p_"+x.ID).Trade; got.Sure.Pct != 70 {
		t.Fatalf("%+v", got.Sure)
	}
}

// A real trade is asked about in its first hour. What was said after a close nobody had read yet is hindsight: the
// answer before it stands. The two accounts are never counted together.
func TestSureOnARealTrade(t *testing.T) {
	e := newReal(t)
	zero := new(0.0)
	account := e.account(e.User, "popdex", wallet)
	hold := func(positions string) { // what the exchange says is held now
		t.Helper()
		if _, err := e.DB.Exec(t.Context(), `update live_accounts set synced_at = now(), state = jsonb_build_object('positions', $2::jsonb, 'Positions', $2::jsonb) where id = $1`, account, positions); err != nil {
			t.Fatal(err)
		}
	}
	hold(`[{"VenueSymbol":"ETHUSDT","Symbol":"ETH","Side":"long","Qty":1,"Entry":3010,"Leverage":10}]`)
	e.fills(account, exec{id: "102", side: "buy", ago: 50 * time.Minute, qty: 1, price: 3010, realized: zero})
	x := e.list()[0]
	path := "/api/journal/trades/" + x.ID + "/sure"
	if x.Status != "open" || x.SureUntil == nil {
		t.Fatalf("%+v", x)
	}
	do(t, e.Env, "PUT", path, `{"pct":60}`, 200)
	if _, err := e.DB.Exec(t.Context(), "update trade_sure set at = now() - interval '40 minutes'"); err != nil {
		t.Fatal(err)
	}
	do(t, e.Env, "PUT", path, `{"pct":90}`, 200)
	hold("[]")
	e.fills(account, exec{id: "103", side: "sell", ago: 10 * time.Minute, qty: 1, price: 3100, realized: new(90.0)})
	if x = e.list()[0]; x.Status != "closed" || x.Sure == nil || x.Sure.Pct != 60 {
		t.Fatalf("%+v %+v", x, x.Sure)
	}
	if r, p := get[struct{ Sure Calibration }](t, e.Env, "/api/journal/stats?account=real").Sure, get[struct{ Sure Calibration }](t, e.Env, "/api/journal/stats").Sure; r.Trades != 1 || p.Trades != 0 {
		t.Fatalf("real %+v paper %+v", r, p)
	}
	do(t, e.Env, "PUT", path, `{"pct":90}`, 409)

	hold(`[{"VenueSymbol":"ETHUSDT","Symbol":"ETH","Side":"long","Qty":1,"Entry":3010,"Leverage":10}]`)
	e.fills(account, exec{id: "104", side: "buy", ago: 5 * time.Minute, qty: 1, price: 3010, realized: zero})
	// The past arrives in pieces: the trade began earlier than was known, and keeps what was said.
	do(t, e.Env, "PUT", "/api/journal/trades/"+e.list()[0].ID+"/sure", `{"pct":80}`, 200)
	hold(`[{"VenueSymbol":"ETHUSDT","Symbol":"ETH","Side":"long","Qty":2,"Entry":3010,"Leverage":10}]`)
	e.fills(account, exec{id: "1039", side: "buy", ago: 6 * time.Minute, qty: 1, price: 3010, realized: zero})
	if y := e.list()[0]; y.Sure == nil || y.Sure.Pct != 80 || y.Fills != 2 {
		t.Fatalf("%+v %+v", y, y.Sure)
	}
}
