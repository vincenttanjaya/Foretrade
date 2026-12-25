package alerts

import (
	"errors"
	"fmt"
	"math"
	"strings"
	"sync"
	"testing"
	"time"
	"uuid"

	"github.com/vincenttanjaya/Foretrade/api/internal/app"
	"github.com/vincenttanjaya/Foretrade/api/internal/app/apptest"
	"github.com/vincenttanjaya/Foretrade/api/internal/paper"
	"github.com/vincenttanjaya/Foretrade/api/internal/store/storetest"
)

// check runs one pass of the alerts loop.
func check(t *testing.T, e *apptest.Env) {
	t.Helper()
	if err := Check(ctx, e.Deps); err != nil {
		t.Fatal(err)
	}
}

func bellLines(t *testing.T, e *apptest.Env) (out []string) {
	t.Helper()
	items, _, err := feed(ctx, e.DB, e.User)
	if err != nil {
		t.Fatal(err)
	}
	for _, n := range items {
		out = append(out, n.Kind+": "+n.Title+": "+n.Body)
	}
	return out
}

// A resting order, long or short, sets its stop, targets and trail on the
// position it opens, with R measured when it was placed.
func TestOrderCarriesItsExits(t *testing.T) {
	for _, c := range []struct {
		side, op                        string
		at, stop, first, second, beyond float64
	}{{"buy", "below", 190, 180, 200, 210, 189}, {"sell", "above", 210, 220, 200, 190, 211}} {
		t.Run(c.side, func(t *testing.T) {
			e := apptest.New(t, Register, apptest.Options{})
			a := create(t, e, fmt.Sprintf(`{"symbol":"SOL","op":%q,"price":%v,"action":%q,"notional":1000,"stopLoss":%v,"expiresAt":%q,
				"exits":{"targets":[{"r":2,"sharePct":25},{"r":1,"sharePct":50}],"breakEven":true,"trail":{"atr":2,"interval":"4h","armPct":3,"distance":1}}}`,
				c.op, c.at, c.side, c.stop, time.Now().Add(time.Hour).Format(time.RFC3339)))
			if x := a.Exits; x == nil || len(x.Targets) != 2 || math.Abs(x.Targets[0].Price-c.first) > 1e-9 || math.Abs(x.Targets[1].Price-c.second) > 1e-9 || x.Targets[0].R != 0 ||
				!x.BreakEven || x.Trail.ATR != 2 || x.Trail.Distance <= 1 || a.ExpiresAt == nil {
				t.Fatalf("placed %+v %+v", a, x)
			}
			price(e, "SOLUSDT", c.beyond)
			check(t, e)
			if a := load(t, e, a.ID); a.Status != "fired" {
				t.Fatalf("%s: %s", a.Status, deref(a.Error))
			}
			pos, err := e.Paper.Exits(ctx, e.User, "SOL")
			if err != nil || pos.Exits == nil || len(pos.Exits.Targets) != 2 || pos.Exits.Targets[0].SharePct != 50 || pos.Exits.Trail == nil || pos.Exits.Trail.Armed || *pos.StopLoss != c.stop {
				t.Fatalf("%+v %+v %v", pos, pos.Exits, err)
			}
		})
	}
}

func TestEntryRefusals(t *testing.T) {
	e := apptest.New(t, Register, apptest.Options{})
	in := func(d time.Duration) string { return time.Now().Add(d).UTC().Format(time.RFC3339) }
	for body, want := range map[string]string{
		`{"symbol":"SOL","op":"below","price":190,"exits":{"breakEven":true}}`:                                                                         "takes exits or an expiry",
		`{"symbol":"SOL","op":"below","price":190,"expiresAt":"` + in(time.Hour) + `"}`:                                                                "takes exits or an expiry",
		`{"symbol":"SOL","trigger":"schedule","every":"day","at":"08:00","action":"buy","notional":100,"expiresAt":"` + in(time.Hour) + `"}`:           "takes exits or an expiry",
		`{"symbol":"SOL","op":"below","price":190,"action":"buy","notional":100,"expiresAt":"` + in(-time.Hour) + `"}`:                                 "between a minute and a year",
		`{"symbol":"SOL","op":"below","price":190,"action":"buy","notional":100,"expiresAt":"` + in(9000*time.Hour) + `"}`:                             "between a minute and a year",
		`{"symbol":"SOL","op":"below","price":190,"action":"buy","notional":100,"exits":{"targets":[{"price":180,"sharePct":50}]}}`:                    "must be above the price ($190.00)",
		`{"symbol":"SOL","op":"below","price":190,"action":"buy","notional":100,"exits":{"targets":[{"r":2,"sharePct":50}]}}`:                          "needs a stop",
		`{"symbol":"SOL","op":"below","price":190,"action":"buy","notional":100,"exits":{"breakEven":true,"targets":[{"price":190.1,"sharePct":50}]}}`: "not past your break-even",
	} {
		if code, msg := errMsg(t, e, "POST", "/api/alerts", body); code != 400 || !strings.Contains(msg, want) {
			t.Errorf("%s: %d %q, want %q", body, code, msg, want)
		}
	}
	if list, err := List(ctx, e.Deps, e.User, "all", 0); err != nil || len(list) != 0 {
		t.Errorf("stored %+v %v", list, err)
	}
}

// An order past its time never fills, not even in the pass that ends it; it
// says so in the bell once, and can't be cancelled any more.
func TestOrderExpires(t *testing.T) {
	e := apptest.New(t, Register, apptest.Options{})
	soon := time.Now().Add(time.Hour).Format(time.RFC3339)
	a := create(t, e, `{"symbol":"SOL","op":"below","price":190,"action":"buy","notional":1000,"expiresAt":"`+soon+`"}`)
	kept := create(t, e, `{"symbol":"SOL","op":"below","price":150,"action":"buy","notional":1000}`)
	if _, err := e.DB.Exec(ctx, "update alerts set expires_at = now() - interval '1 second' where id = $1", a.ID); err != nil {
		t.Fatal(err)
	}
	price(e, "SOLUSDT", 189)
	if err := fire(ctx, e.Deps, a.ID, 189); err != nil { // a pass that had read it just before
		t.Fatal(err)
	}
	if a := load(t, e, a.ID); a.Status != "active" || len(tradeIDs(t, e)) != 0 {
		t.Fatalf("filled past its time: %+v", a)
	}
	check(t, e)
	check(t, e)
	if a := load(t, e, a.ID); a.Status != "expired" || a.FiredAt == nil || a.TradeID != nil || len(tradeIDs(t, e)) != 0 {
		t.Fatalf("%+v", a)
	}
	if a := load(t, e, kept.ID); a.Status != "active" {
		t.Fatalf("the other one: %+v", a)
	}
	if got := bellLines(t, e); len(got) != 1 || got[0] != "order_expired: Order expired · SOL: Buy $1,000 at $190.00: the price never got there." {
		t.Fatalf("bell %q", got)
	}
	if code, msg := errMsg(t, e, "DELETE", "/api/alerts/"+a.ID, ""); code != 409 || !strings.Contains(msg, "already expired") {
		t.Fatalf("%d %s", code, msg)
	}
}

type pair struct{ Alerts []Alert }

func oco(t *testing.T, e *apptest.Env, first, second string) []Alert {
	t.Helper()
	w := e.Do("POST", "/api/alerts/oco", `{"orders":[`+first+`,`+second+`]}`)
	if w.Code != 201 {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	list := apptest.JSON[pair](t, w).Alerts
	if len(list) != 2 || list[0].Group == nil || list[1].Group == nil || list[0].Group.ID != list[1].Group.ID || list[0].Group.Kind != "oco" || list[1].Group.Step != 2 {
		t.Fatalf("%+v", list)
	}
	return list
}

const (
	dip      = `{"symbol":"SOL","op":"below","price":190,"action":"buy","notional":1000}`
	breakout = `{"symbol":"SOL","op":"above","price":210,"action":"buy","notional":1000}`
)

func TestOneCancelsOther(t *testing.T) {
	t.Run("the first to fill cancels the other", func(t *testing.T) {
		e := apptest.New(t, Register, apptest.Options{})
		list := oco(t, e, dip, breakout)
		price(e, "SOLUSDT", 211)
		check(t, e)
		a, b := load(t, e, list[0].ID), load(t, e, list[1].ID)
		if b.Status != "fired" || a.Status != "cancelled" || deref(a.Error) != "The other order of the pair filled first." {
			t.Fatalf("%+v\n%+v", a, b)
		}
		price(e, "SOLUSDT", 180)
		check(t, e)
		if n := len(tradeIDs(t, e)); n != 1 {
			t.Fatalf("%d trades", n)
		}
	})
	t.Run("a refused order leaves the other working", func(t *testing.T) {
		e := apptest.New(t, Register, apptest.Options{})
		list := oco(t, e, strings.Replace(dip, "1000", "9000000", 1), breakout)
		price(e, "SOLUSDT", 189)
		check(t, e)
		if a, b := load(t, e, list[0].ID), load(t, e, list[1].ID); a.Status != "failed" || b.Status != "active" {
			t.Fatalf("%s %s", a.Status, b.Status)
		}
	})
	t.Run("cancelling one leaves the other", func(t *testing.T) {
		e := apptest.New(t, Register, apptest.Options{})
		list := oco(t, e, dip, breakout)
		if w := e.Do("DELETE", "/api/alerts/"+list[0].ID, nil); w.Code != 204 {
			t.Fatal(w.Code, w.Body)
		}
		price(e, "SOLUSDT", 211)
		check(t, e)
		if a, b := load(t, e, list[0].ID), load(t, e, list[1].ID); a.Status != "cancelled" || a.Error != nil || b.Status != "fired" {
			t.Fatalf("%+v\n%+v", a, b)
		}
	})
	t.Run("both reached at once fill one, on two servers", func(t *testing.T) {
		for range 4 {
			e := apptest.New(t, Register, apptest.Options{})
			oco(t, e, dip, strings.Replace(dip, "190", "185", 1))
			price(e, "SOLUSDT", 180)
			one, _ := process(t, e, "one "+e.User)
			two, _ := process(t, e, "two "+e.User)
			var wg sync.WaitGroup
			for _, d := range []*app.Deps{one, two, one, two} {
				wg.Go(func() {
					if err := Check(ctx, d); err != nil {
						t.Error(err)
					}
				})
			}
			wg.Wait()
			var fired, cancelled int
			if err := e.DB.QueryRow(ctx, "select count(*) filter (where status = 'fired'), count(*) filter (where status = 'cancelled') from alerts where user_id = $1", e.User).
				Scan(&fired, &cancelled); err != nil || fired != 1 || cancelled != 1 || len(tradeIDs(t, e)) != 1 {
				t.Fatalf("%d fired, %d cancelled, %d trades %v", fired, cancelled, len(tradeIDs(t, e)), err)
			}
		}
	})
	t.Run("a crash between the fill and the cancel keeps neither", func(t *testing.T) {
		e := apptest.New(t, Register, apptest.Options{})
		list := oco(t, e, dip, breakout)
		price(e, "SOLUSDT", 189)
		restore := failWrites(t, e, "update of status on alerts", "when (new.status = 'cancelled')")
		check(t, e)
		restore()
		if a := load(t, e, list[0].ID); a.Status != "active" || len(tradeIDs(t, e)) != 0 {
			t.Fatalf("%+v", a)
		}
		check(t, e)
		if a, b := load(t, e, list[0].ID), load(t, e, list[1].ID); a.Status != "fired" || b.Status != "cancelled" || len(tradeIDs(t, e)) != 1 {
			t.Fatalf("%s %s", a.Status, b.Status)
		}
	})
	t.Run("bad pairs", func(t *testing.T) {
		e := apptest.New(t, Register, apptest.Options{})
		for body, want := range map[string]string{
			`{"orders":[` + dip + `]}`: "exactly two",
			`{"orders":[` + dip + `,{"symbol":"SOL","op":"above","price":210}]}`:         "Both orders",
			`{"orders":[` + dip + `,{"symbol":"SOL","op":"above","price":190}]}`:         "already above",
			`{"orders":[` + dip + `,` + strings.Replace(breakout, "1000", "5", 1) + `]}`: "at least $10",
		} {
			if code, msg := errMsg(t, e, "POST", "/api/alerts/oco", body); code != 400 || !strings.Contains(msg, want) {
				t.Errorf("%s: %d %q", body, code, msg)
			}
		}
		if list, _ := List(ctx, e.Deps, e.User, "all", 0); len(list) != 0 {
			t.Errorf("half a pair was stored: %+v", list)
		}
	})
}

func stage(t *testing.T, e *apptest.Env, body string) StagedEntry {
	t.Helper()
	w := e.Do("POST", "/api/alerts/staged", body)
	if w.Code != 201 {
		t.Fatalf("%s: %d %s", body, w.Code, w.Body)
	}
	return apptest.JSON[StagedEntry](t, w)
}

func steps(t *testing.T, e *apptest.Env, list []Alert) (out string) {
	t.Helper()
	for _, a := range list {
		out += load(t, e, a.ID).Status + " "
	}
	return strings.TrimSpace(out)
}

// The steps fill in their order, each with the plan's stop and targets, and
// the position after each is the one the preview showed.
func TestStagedEntry(t *testing.T) {
	for _, mode := range []string{paper.ModeStandard, paper.ModePerp} {
		t.Run(mode, func(t *testing.T) {
			e := apptest.New(t, Register, apptest.Options{})
			if _, err := e.Paper.ResetTo(ctx, e.User, mode); err != nil {
				t.Fatal(err)
			}
			body := `{"symbol":"SOL","side":"buy","now":true,"to":170,"steps":4,"notional":8000,"weighting":"rising","stopLoss":160,
				"exits":{"targets":[{"r":2,"sharePct":50}],"breakEven":true}}`
			w := e.Do("POST", "/api/alerts/staged/preview", body)
			if w.Code != 200 || len(tradeIDs(t, e)) != 0 {
				t.Fatalf("preview: %d %s", w.Code, w.Body)
			}
			shown := apptest.JSON[struct{ Preview paper.StagedPreview }](t, w).Preview
			got := stage(t, e, body)
			if got.Trade == nil || got.Trade.Note != "Step 1 of 4" || len(got.Alerts) != 3 || got.Alerts[0].Group.Step != 2 || got.Alerts[2].Group.Size != 4 || *got.Alerts[0].Price != 190 {
				t.Fatalf("%+v", got)
			}
			price(e, "SOLUSDT", 190)
			check(t, e)
			for i, s := range shown.Steps[1:] {
				price(e, "SOLUSDT", s.Price)
				check(t, e)
				pos, err := e.Paper.Exits(ctx, e.User, "SOL")
				if err != nil || math.Abs(pos.Qty-s.Qty) > 1e-6 || math.Abs(pos.AvgPrice-s.AvgPrice) > 1e-6 || *pos.StopLoss != 160 || len(pos.Exits.Targets) != 1 {
					t.Fatalf("after step %d: %+v %v, shown %+v", i+2, pos, err, s)
				}
			}
			if s := steps(t, e, got.Alerts); s != "fired fired fired" {
				t.Fatal(s)
			}
			trades, err := e.Paper.Trades(ctx, e.User, 10)
			if err != nil || trades[0].Note != "Alert: SOL below $170.00 · step 4 of 4" || trades[0].Source != "alert" {
				t.Fatalf("%+v %v", trades, err)
			}
			// 2R from the average of all four.
			last := shown.Steps[3]
			pos, _ := e.Paper.Exits(ctx, e.User, "SOL")
			if want := last.AvgPrice + 2*(last.AvgPrice-160); math.Abs(pos.Exits.Targets[0].Price-want) > 1e-6 {
				t.Fatalf("target %v, want %v", pos.Exits.Targets[0].Price, want)
			}
		})
	}
}

// Once the position ends, however it ends, the steps that would have built it
// further are cancelled in the same transaction; before the first fill they wait on.
func TestStepsEndWithThePosition(t *testing.T) {
	const plan = `{"symbol":"SOL","side":"buy","from":195,"to":165,"steps":4,"notional":4000,"stopLoss":160}`
	const reason = "The position these steps were building was closed."
	open := func(t *testing.T) (*apptest.Env, []Alert) {
		e := apptest.New(t, Register, apptest.Options{})
		list := stage(t, e, plan).Alerts
		price(e, "SOLUSDT", 194)
		check(t, e)
		if s := steps(t, e, list); s != "fired active active active" {
			t.Fatal(s)
		}
		return e, list
	}
	ended := func(t *testing.T, e *apptest.Env, list []Alert) {
		t.Helper()
		if s := steps(t, e, list); s != "fired cancelled cancelled cancelled" {
			t.Fatal(s)
		}
		if a := load(t, e, list[3].ID); deref(a.Error) != reason {
			t.Fatalf("%+v", a)
		}
	}
	t.Run("closed by hand", func(t *testing.T) {
		e, list := open(t)
		if _, _, err := e.Paper.ClosePart(ctx, e.User, paper.CloseRequest{Symbol: "SOL", Pct: new(50.0)}); err != nil {
			t.Fatal(err)
		}
		if s := steps(t, e, list); s != "fired active active active" {
			t.Fatalf("a partial close ended the steps: %s", s)
		}
		if _, _, err := e.Paper.Close(ctx, e.User, "SOL", "manual"); err != nil {
			t.Fatal(err)
		}
		ended(t, e, list)
	})
	t.Run("turned the other way", func(t *testing.T) {
		e, list := open(t)
		if _, _, err := e.Paper.Order(ctx, e.User, paper.OrderRequest{Symbol: "SOL", Side: "sell", Notional: new(5000.0)}); err != nil {
			t.Fatal(err)
		}
		ended(t, e, list)
	})
	t.Run("a reset", func(t *testing.T) {
		e, list := open(t)
		waiting := stage(t, e, strings.Replace(plan, "195", "190", 1)).Alerts
		if _, err := e.Paper.Reset(ctx, e.User); err != nil {
			t.Fatal(err)
		}
		if got := []string{steps(t, e, list), steps(t, e, waiting)}; got[0] != "fired cancelled cancelled cancelled" || got[1] != "active active active active" {
			t.Fatal(got)
		}
	})
	t.Run("another symbol's position", func(t *testing.T) {
		e, list := open(t)
		if _, _, err := e.Paper.Order(ctx, e.User, paper.OrderRequest{Symbol: "BTC", Side: "buy", Notional: new(100.0)}); err != nil {
			t.Fatal(err)
		}
		if _, _, err := e.Paper.Close(ctx, e.User, "BTC", "manual"); err != nil {
			t.Fatal(err)
		}
		if s := steps(t, e, list); s != "fired active active active" {
			t.Fatal(s)
		}
	})
}

// One request sent twice places one entry, and a failure while the steps are
// stored takes the first step's market order back.
func TestStagedEntryIsAtomic(t *testing.T) {
	e := apptest.New(t, Register, apptest.Options{})
	for _, now := range []string{`"now":true`, `"from":195`} {
		before := len(tradeIDs(t, e))
		body := `{"symbol":"SOL","side":"buy",` + now + `,"to":170,"steps":3,"notional":3000,"proposalId":"` + uuid.NewV4().String() + `"}`
		restore := failWrites(t, e, "insert on alerts", "when (new.group_step = 3)")
		if w := e.Do("POST", "/api/alerts/staged", body); w.Code != 500 {
			t.Fatalf("%d %s", w.Code, w.Body)
		}
		restore()
		if list, _ := List(ctx, e.Deps, e.User, "active", 0); len(tradeIDs(t, e)) != before || len(list) != 0 {
			t.Fatalf("half an entry: %d trades, %+v", len(tradeIDs(t, e)), list)
		}
		list := stage(t, e, body).Alerts
		if code, msg := errMsg(t, e, "POST", "/api/alerts/staged", body); code != 409 || !strings.Contains(msg, "already") {
			t.Fatalf("sent again: %d %s", code, msg)
		}
		if active, _ := List(ctx, e.Deps, e.User, "active", 0); len(active) != len(list) {
			t.Fatalf("%d resting, want %d", len(active), len(list))
		}
		if err := CancelGroup(ctx, e.Deps, e.User, list[0].Group.ID); err != nil {
			t.Fatal(err)
		}
	}
}

func TestCancelGroup(t *testing.T) {
	e := apptest.New(t, Register, apptest.Options{})
	list := stage(t, e, `{"symbol":"SOL","side":"sell","from":205,"to":230,"steps":3,"notional":3000}`).Alerts
	path := "/api/alerts/groups/" + list[0].Group.ID
	other := e.Session(storetest.User(t, e.DB))
	if w := e.DoAs(other, "DELETE", path, nil); w.Code != 404 {
		t.Fatalf("someone else's: %d", w.Code)
	}
	if w := e.DoAs(nil, "DELETE", path, nil); w.Code != 401 {
		t.Fatalf("signed out: %d", w.Code)
	}
	price(e, "SOLUSDT", 206)
	check(t, e)
	if w := e.Do("DELETE", path, nil); w.Code != 204 {
		t.Fatal(w.Code, w.Body)
	}
	if s := steps(t, e, list); s != "fired cancelled cancelled" {
		t.Fatal(s)
	}
	if code, msg := errMsg(t, e, "DELETE", path, ""); code != 409 || !strings.Contains(msg, "still working") {
		t.Fatalf("%d %s", code, msg)
	}
	for _, id := range []string{"nope", uuid.NewV4().String()} {
		if err := CancelGroup(ctx, e.Deps, e.User, id); !errors.Is(err, app.ErrNotFound) {
			t.Errorf("%s: %v", id, err)
		}
	}
}

// A group counts each of its orders against the cap, whole or not at all.
func TestGroupsAndTheCap(t *testing.T) {
	e := apptest.New(t, Register, apptest.Options{})
	for range 15 {
		create(t, e, dip)
	}
	if code, msg := errMsg(t, e, "POST", "/api/alerts/staged", `{"symbol":"SOL","side":"buy","from":190,"to":170,"steps":6,"notional":600}`); code != 409 || !strings.Contains(msg, "this adds 6") {
		t.Fatalf("%d %s", code, msg)
	}
	stage(t, e, `{"symbol":"SOL","side":"buy","from":190,"to":170,"steps":5,"notional":600}`)
	if list, _ := List(ctx, e.Deps, e.User, "active", 0); len(list) != maxActive {
		t.Fatalf("%d active", len(list))
	}
}

// Fills, closes, cancels, expiries and new groups of one account at once, from
// two servers: nothing deadlocks and no pair fills twice.
func TestConcurrentGroups(t *testing.T) {
	e := apptest.New(t, Register, apptest.Options{})
	var ids []string
	for i := range 4 {
		ids = append(ids, oco(t, e, dip, strings.Replace(dip, "190", fmt.Sprint(180+i), 1))[0].Group.ID)
	}
	ids = append(ids, stage(t, e, `{"symbol":"SOL","side":"buy","from":195,"to":170,"steps":5,"notional":600}`).Alerts[0].Group.ID)
	if _, err := e.DB.Exec(ctx, "update alerts set expires_at = now() + interval '300 milliseconds' where user_id = $1 and price = 180", e.User); err != nil {
		t.Fatal(err)
	}
	price(e, "SOLUSDT", 175)
	one, _ := process(t, e, "one "+e.User)
	two, _ := process(t, e, "two "+e.User)
	var wg sync.WaitGroup
	for w := range 8 {
		d := []*app.Deps{one, two}[w%2]
		wg.Go(func() {
			for i := range 6 {
				var err error
				switch (w + i) % 4 {
				case 0, 1:
					err = Check(ctx, d)
				case 2:
					_, _, err = d.Paper.Close(ctx, e.User, "SOL", "manual")
				default:
					err = CancelGroup(ctx, d, e.User, ids[(w+i)%len(ids)])
				}
				var conflict *app.Conflict
				if err != nil && !errors.Is(err, paper.ErrNoPosition) && !errors.As(err, &conflict) {
					t.Error(err)
				}
			}
		})
	}
	wg.Wait()
	var twice int
	if err := e.DB.QueryRow(ctx, `select count(*) from (select group_id from alerts where user_id = $1 and group_kind = 'oco' and status = 'fired'
		group by group_id having count(*) > 1) x`, e.User).Scan(&twice); err != nil || twice != 0 {
		t.Fatalf("%d pairs filled twice %v", twice, err)
	}
	var unmatched int
	if err := e.DB.QueryRow(ctx, "select count(*) from alerts where user_id = $1 and (status = 'fired') <> (trade_id is not null)", e.User).Scan(&unmatched); err != nil || unmatched != 0 {
		t.Fatalf("%d fired without their trade %v", unmatched, err)
	}
}

// The bell says which exit closed a position, or part of one.
func TestBellNamesTheExit(t *testing.T) {
	e := apptest.New(t, Register, apptest.Options{})
	if _, _, err := e.Paper.Order(ctx, e.User, paper.OrderRequest{Symbol: "BTC", Side: "buy", Notional: new(1000.0)}); err != nil {
		t.Fatal(err)
	}
	for note, source := range map[string]string{paper.TargetNote(1, 3): "take_profit", paper.NoteTarget: "take_profit", paper.NoteTrail: "stop_loss", paper.NoteBreakEven: "stop_loss", paper.NoteStop: "stop_loss"} {
		if _, err := e.DB.Exec(ctx, `insert into trades (user_id, symbol, side, qty, price, notional, fee, realized_pnl, source, note)
			values ($1, 'SOL', 'sell', 1, 200, 200, 0.2, 5, $2, $3)`, e.User, source, note); err != nil {
			t.Fatal(err)
		}
	}
	got := strings.Join(bellLines(t, e), "\n")
	for _, want := range []string{"Target 1 of 3 hit · SOL", "take_profit: Target hit · SOL", "Trailing stop hit · SOL", "Break-even stop hit · SOL", "stop_loss: Stop loss hit · SOL"} {
		if !strings.Contains(got, want) {
			t.Errorf("no %q in\n%s", want, got)
		}
	}
}
