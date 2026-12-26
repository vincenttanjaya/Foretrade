package plan

import (
	"strings"
	"testing"
	"time"

	"github.com/vincenttanjaya/Foretrade/api/internal/paper"
)

// A limit that was reached stays reached for the day, whatever the price does next, and never holds up a way out.
func TestLossLimitLatches(t *testing.T) {
	r := newRig(t, "standard")
	r.rules(Rule{Key: DayLoss, Mode: Stop, Value: 2, Unit: "pct"}, Rule{Key: WeekLoss, Mode: Remind, Value: 2_000, Unit: "usd"})
	r.price("BTCUSDT", 100_000)
	r.must("buy", "BTC", 50_000, nil)
	r.price("BTCUSDT", 95_000)
	r.watch(t.Context()) // nobody is looking, and nobody orders
	r.price("BTCUSDT", 101_000)

	_, err := r.order("buy", "ETH", 1_000, p(3000))
	no := r.refused(err, false, "dayLoss")
	if !strings.HasPrefix(no.Msg, "You were down $2,5") || !strings.HasSuffix(no.Msg, "earlier today, past your limit of $2,000. A limit stays reached, so nothing new until tomorrow. Closing or reducing still works.") {
		t.Errorf("%q", no.Msg)
	}
	for _, source := range []string{"autopilot", "copy", "alert"} {
		if _, _, err := r.paper.Order(t.Context(), r.user, paper.OrderRequest{Symbol: "ETH", Side: "buy", Notional: p(1_000), Source: source}); err == nil {
			t.Errorf("%s got past the limit", source)
		}
	}
	today, err := r.Today(t.Context(), r.user)
	if err != nil || !today.Day.Hit || today.Day.ReachedAt == nil || !(*today.Day.Pnl > 0) || !today.Week.Hit || today.Week.Mode != Remind {
		t.Errorf("%+v %v", today, err)
	}
	ask := func() Verdict {
		t.Helper()
		got, err := r.CheckOrder(t.Context(), r.user, OrderCheck{Symbol: "ETH", Side: "buy", Notional: p(1_000)})
		if err != nil {
			t.Fatal(err)
		}
		return got.Verdict
	}
	if v := ask(); v.Level != Blocked || line(t, v, WeekLoss).Level != Careful || strings.Contains(line(t, v, WeekLoss).Text, "nothing new") {
		t.Errorf("%+v", v)
	}
	r.rules(Rule{Key: DayLoss, Mode: Stop, Value: 50, Unit: "pct"}, Rule{Key: WeekLoss, Mode: Remind, Value: 2_000, Unit: "usd"}) // from tomorrow
	if v := ask(); v.Level != Blocked {
		t.Errorf("loosening opened it: %+v", v)
	}
	r.must("sell", "BTC", 10_000, nil)
	if _, _, err := r.paper.Close(t.Context(), r.user, "BTC", "manual"); err != nil {
		t.Fatalf("closing: %v", err)
	}

	// The next day the limit starts again; the week's is still reached until Monday, unless it is Monday.
	real := r.now
	r.now = func() time.Time { return nextDay(real(), location("Asia/Jakarta")).Add(time.Minute) }
	monday := r.now().In(location("Asia/Jakarta")).Weekday() == time.Monday
	st := AccountState{At: r.now(), Zone: location("Asia/Jakarta")}
	for _, x := range []struct {
		key  Key
		want bool
	}{{DayLoss, false}, {WeekLoss, !monday}} {
		if got, err := reachedAt(t.Context(), r.db, r.user, x.key, st.At); err != nil || (got != nil) != x.want {
			t.Errorf("%s tomorrow: %+v %v", x.key, got, err)
		}
	}
}

// What was reached is in the database: a restart, a rule turned off and on again, and a new time zone don't open it.
func TestLatchOutlivesTheServerAndTheRules(t *testing.T) {
	r := newRig(t, "standard")
	now := weekStart(r.now(), location("Asia/Jakarta")).Add(26 * time.Hour) // Tuesday
	r.now = func() time.Time { return now }
	week := Rule{Key: WeekLoss, Mode: Stop, Value: 1_000, Unit: "usd"}
	r.rules(week)
	r.price("BTCUSDT", 100_000)
	r.must("buy", "BTC", 50_000, nil)
	r.price("BTCUSDT", 95_000)
	r.watch(t.Context())
	r.price("BTCUSDT", 101_000)
	reached := func(when string, s *Service) {
		t.Helper()
		got, err := s.CheckOrder(t.Context(), r.user, OrderCheck{Symbol: "ETH", Side: "buy", Notional: p(1_000)})
		if err != nil {
			t.Fatal(err)
		}
		if l := line(t, got.Verdict, WeekLoss); l.Level != Blocked || !strings.Contains(l.Text, "earlier this week") {
			t.Errorf("%s: %+v", when, l)
		}
	}
	restarted := New(r.db, r.market, r.paper)
	restarted.now = r.now
	reached("after a restart", restarted)
	r.rules() // off, from tomorrow
	reached("turned off", r.Service)
	now = now.Add(24 * time.Hour)
	if rules, err := r.Rules(t.Context(), r.user); err != nil || len(rules) != 0 {
		t.Fatalf("%+v %v", rules, err)
	}
	r.rules(week)
	reached("on again", r.Service)
	for _, zone := range []string{"Pacific/Pago_Pago", "Pacific/Kiritimati"} { // the last and the first to begin a day
		if _, err := r.Save(t.Context(), r.user, zone, []Rule{week}); err != nil {
			t.Fatal(err)
		}
		now = now.Add(24 * time.Hour)
		if s, err := r.Settings(t.Context(), r.user); err != nil || s.TimeZone != zone {
			t.Fatalf("%+v %v", s, err)
		}
		reached("in "+zone, r.Service)
	}
}

func TestLatchBelongsToOneAccount(t *testing.T) {
	r := newRig(t, "standard")
	r.rules(Rule{Key: DayLoss, Mode: Stop, Value: 1_000, Unit: "usd"})
	r.price("BTCUSDT", 100_000)
	r.must("buy", "BTC", 50_000, nil)
	r.price("BTCUSDT", 95_000)
	_, err := r.order("buy", "ETH", 1_000, nil) // refused, which rolls back; the limit is remembered all the same
	r.refused(err, false, "dayLoss")
	if n := r.count("select count(*) from plan_latches"); n != 1 {
		t.Fatalf("%d latches", n)
	}
	st, p0, err := r.read(t.Context(), r.user)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.paper.Reset(t.Context(), r.user); err != nil {
		t.Fatal(err)
	}
	st.DayReached = nil
	rules, _ := r.Rules(t.Context(), r.user)
	if err := r.latch(t.Context(), r.user, &st, rules, p0.Revision); err != nil || st.DayReached != nil { // read before the reset, written after
		t.Errorf("the old account's loss counts against the new one: %+v %v", st.DayReached, err)
	}
	if _, err := r.order("buy", "ETH", 1_000, nil); err != nil {
		t.Errorf("a new account: %v", err)
	}
}

// A price that is missing for a moment is not a loss.
func TestNoLatchWithoutAPrice(t *testing.T) {
	r := newRig(t, "standard")
	st := AccountState{At: r.now(), Zone: time.UTC, Day: &Pnl{From: 100_000, Change: -5_000}, Positions: []Position{{Symbol: "NOSUCH", Qty: 1, Entry: 1, Mark: 1}}}
	rules := []Rule{{Key: DayLoss, Mode: Stop, Value: 1_000, Unit: "usd"}}
	if err := r.latch(t.Context(), r.user, &st, rules, 0); err != nil || r.count("select count(*) from plan_latches") != 0 || st.DayReached != nil {
		t.Errorf("%+v %v", st.DayReached, err)
	}
}

func TestReachedAgainstTheLimitNow(t *testing.T) {
	in := Intent{Symbol: "ETH", Side: "buy", Qty: 1, Price: 100}
	for name, c := range map[string]struct {
		rule  Rule
		day   *Pnl
		level string
	}{
		"made back":                           {Rule{Key: DayLoss, Mode: Stop, Value: 2, Unit: "pct"}, &Pnl{100_000, 500}, Blocked},
		"a reminder stays a reminder":         {Rule{Key: DayLoss, Mode: Remind, Value: 2, Unit: "pct"}, &Pnl{100_000, 500}, Careful},
		"the day can't be worked out now":     {Rule{Key: DayLoss, Mode: Stop, Value: 2, Unit: "pct"}, nil, Blocked},
		"a limit raised past the loss":        {Rule{Key: DayLoss, Mode: Stop, Value: 5, Unit: "pct"}, &Pnl{100_000, 500}, OK},
		"the same in dollars, not worked out": {Rule{Key: DayLoss, Mode: Stop, Value: 2_600, Unit: "usd"}, nil, Unknown},
	} {
		st := AccountState{Equity: 100_000, Day: c.day, DayReached: &Reached{Loss: 2_500, Limit: 2_000}}
		if got := line(t, Check([]Rule{c.rule}, st, in), DayLoss); got.Level != c.level {
			t.Errorf("%s: %+v", name, got)
		}
	}
}
