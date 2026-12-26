package journal

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/vincenttanjaya/Foretrade/api/internal/app"
	"github.com/vincenttanjaya/Foretrade/api/internal/app/apptest"
	"github.com/vincenttanjaya/Foretrade/api/internal/live"
	"github.com/vincenttanjaya/Foretrade/api/internal/store/storetest"
)

type realEnv struct {
	*apptest.Env
	*Service
	t *testing.T
}

func newReal(t *testing.T) realEnv {
	var s *Service
	e := apptest.New(t, func(mux *http.ServeMux, d *app.Deps) { s = New(d, Live{live.New(d)}); s.Register(mux) }, apptest.Options{})
	t.Cleanup(s.work.Wait)
	return realEnv{e, s, t}
}

func (e realEnv) account(user, venue, address string) (id string) {
	e.t.Helper()
	if err := e.DB.QueryRow(e.t.Context(), `insert into live_accounts (user_id, venue, label, address, synced_at) values ($1, $2, $2 || ' one', $3, now()) returning id::text`,
		user, venue, address).Scan(&id); err != nil {
		e.t.Fatal(err)
	}
	return id
}

type exec struct {
	id, side, position string
	ago                time.Duration
	qty, price         float64
	realized           *float64
	feeAsset, cause    string
}

func (e realEnv) fills(account string, fills ...exec) {
	e.t.Helper()
	for _, f := range fills {
		if _, err := e.DB.Exec(e.t.Context(), `insert into live_fills (account_id, user_id, ext_id, symbol, venue_symbol, side, position_side, qty, price, fee, fee_asset, realized_pnl, order_id, cause, at)
			select id, user_id, $2, 'ETH', 'ETHUSDT', $3, $4, $5, $6, 0.5, $7, $8, split_part($2, ':', 1), $9, now() - $10::interval from live_accounts where id = $1`,
			account, f.id, f.side, f.position, f.qty, f.price, f.feeAsset, f.realized, f.cause, f.ago.String()); err != nil {
			e.t.Fatal(err)
		}
	}
}

func (e realEnv) list() []Trade {
	e.t.Helper()
	return get[tradesReply](e.t, e.Env, "/api/journal/trades?account=real").Trades
}

const wallet = "0x1234567890abcdef1234567890abcdef12345678"

func TestRealNotesOutliveTheAccountAndItsHistory(t *testing.T) {
	e := newReal(t)
	zero := new(0.0)
	account := e.account(e.User, "popdex", wallet)
	late := []exec{{id: "102", side: "buy", ago: 20 * time.Hour, qty: 1, price: 3010, realized: zero}, {id: "103", side: "sell", ago: 10 * time.Hour, qty: 1, price: 3100, realized: new(90.0), cause: "stop"}}
	e.fills(account, late...)
	x := e.list()[0]
	if x.Status != "closed" || x.Venue != "popdex one" || x.ExitSource != "stop_order" || x.Source != "exchange" || strings.Contains(x.ID, wallet) || x.FundingMissing || x.Pnl != 89 {
		t.Fatalf("%+v", x)
	}
	path := "/api/journal/trades/" + x.ID
	do(t, e.Env, "PATCH", path+"/note", map[string]any{"text": "kept", "setup": "Breakout"}, 200)

	// The account is removed and followed again: another row of ours, the same trade.
	if _, err := e.DB.Exec(t.Context(), "delete from live_accounts where id = $1", account); err != nil {
		t.Fatal(err)
	}
	if n := len(e.list()); n != 0 {
		t.Fatalf("%d trades of a removed account", n)
	}
	account = e.account(e.User, "popdex", wallet)
	e.fills(account, late...)
	if y := e.list()[0]; y.ID != x.ID || y.Note == nil || y.Note.Text != "kept" {
		t.Fatalf("added back: %+v %+v", y, y.Note)
	}

	// An earlier piece of the past arrives, and the trade turns out to have begun before.
	e.fills(account, exec{id: "101", side: "buy", ago: 30 * time.Hour, qty: 1, price: 3000, realized: zero}, exec{id: "104", side: "sell", ago: 9 * time.Hour, qty: 1, price: 3100, realized: new(95.0)})
	y := e.list()[0]
	if y.ID == x.ID || y.Note == nil || y.Note.Text != "kept" || y.Status != "closed" {
		t.Fatalf("with more history: %+v %+v", y, y.Note)
	}
	if z := get[struct{ Trade Trade }](t, e.Env, path).Trade; z.ID != y.ID {
		t.Errorf("the old address leads to %s", z.ID)
	}
	do(t, e.Env, "PATCH", path+"/note", map[string]any{"rating": "good"}, 200)
	if z := e.list()[0]; z.Note.Text != "kept" || z.Note.Rating != "good" {
		t.Errorf("after writing under the new name: %+v", z.Note)
	}
	var names []string
	if err := e.DB.QueryRow(t.Context(), "select array_agg(trade_id) from journal_notes").Scan(&names); err != nil || len(names) != 1 || names[0] != y.ID {
		t.Errorf("notes under %v, %v", names, err)
	}
}

func TestRealTradesSayWhatIsMissing(t *testing.T) {
	e := newReal(t)
	other := e.account(storetest.User(t, e.DB), "import", "")
	e.fills(other, exec{id: "aa", side: "buy", ago: time.Hour, qty: 1, price: 1}, exec{id: "ab", side: "sell", ago: time.Minute, qty: 1, price: 2})

	file := e.account(e.User, "import", "")
	e.fills(file,
		exec{id: "a0", side: "sell", ago: 90 * time.Hour, qty: 1, price: 3000, realized: new(50.0)},                                                                         // older than the file
		exec{id: "a1", side: "buy", ago: 80 * time.Hour, qty: 1, price: 3000}, exec{id: "a2", side: "sell", ago: 79 * time.Hour, qty: 1, price: 3100, realized: new(400.0)}, // part of one
		exec{id: "a3", side: "buy", ago: 70 * time.Hour, qty: 1, price: 3000, feeAsset: "BNB"}, exec{id: "a4", side: "sell", ago: 69 * time.Hour, qty: 1, price: 3100}, // no result in the file, a fee in BNB
		exec{id: "a5", side: "buy", ago: 60 * time.Hour, qty: 1, price: 3000}, exec{id: "a6", side: "sell", ago: 59 * time.Hour, qty: 1, price: 2900, realized: new(-100.0)}) // whole
	st, err := e.Stats(t.Context(), e.User, Filter{Account: Real})
	if err != nil || st.Trades != 2 || st.Pnl != 100-.5-100-1 || st.Partial != 1 || st.Skipped != 1 || st.FeesMissing != 1 || st.FundingMissing != 2 || st.Unverified != 1 {
		t.Fatalf("%+v %v", st, err)
	}
	if len(st.Accounts) != 1 || st.Accounts[0].Name != "import one" || st.Accounts[0].Since == nil || st.Accounts[0].Reading {
		t.Errorf("accounts %+v", st.Accounts)
	}
	if p, err := e.Stats(t.Context(), e.User, Filter{}); err != nil || p.Trades != 0 || p.Skipped != 0 || len(p.Accounts) != 0 {
		t.Errorf("paper got some of it: %+v %v", p, err)
	}
}

func TestRealOpenTradesAreHeldAgainstTheAccount(t *testing.T) {
	e := newReal(t)
	account := e.account(e.User, "popdex", wallet)
	hold := func(qty string) {
		t.Helper()
		positions := "[]"
		if qty != "" {
			positions = `[{"VenueSymbol":"ETHUSDT","Symbol":"ETH","Side":"long","Qty":` + qty + `,"Entry":3000,"Leverage":10}]`
		}
		if _, err := e.DB.Exec(t.Context(), `update live_accounts set synced_at = now(), state = jsonb_build_object('positions', $2::jsonb, 'Positions', $2::jsonb) where id = $1`, account, positions); err != nil {
			t.Fatal(err)
		}
	}
	e.fills(account, exec{id: "1", side: "buy", ago: 5 * time.Hour, qty: 1, price: 3000, realized: new(0.0)})
	for _, c := range []struct {
		qty, status string
		partial     bool
	}{{"1", "open", false}, {"3", "open", true}, {"", "partial", true}} {
		hold(c.qty)
		x := e.list()[0]
		if x.Status != c.status || x.Partial != c.partial || c.qty != "" && (x.Leverage == nil || *x.Leverage != 10) {
			t.Errorf("held %q: %+v", c.qty, x)
		}
	}
	e.fills(account, exec{id: "2", side: "buy", ago: -time.Minute, qty: 1, price: 3000, realized: new(0.0)}) // newer than what is known of the position
	if x := e.list()[0]; x.Status != "open" || x.Partial {
		t.Errorf("newer fill than the account's state: %+v", x)
	}
}

func TestHandEnteredPositionsStayApart(t *testing.T) {
	e := newReal(t)
	account := e.account(e.User, "manual", "")
	ids := make([]string, 2)
	for i := range ids {
		if err := e.DB.QueryRow(t.Context(), `insert into live_manual (account_id, user_id, symbol, venue_symbol, side, qty, entry, leverage, opened_at, closed_at)
			values ($1, $2, 'ETH', 'ETHUSDT', 'long', $3::float8, 3000, $4, now() - interval '3 hours', case when $3::float8 = 0 then now() end) returning id::text`, account, e.User, i, 5+i).Scan(&ids[i]); err != nil {
			t.Fatal(err)
		}
	}
	at := 3 * time.Hour
	e.fills(account, exec{id: ids[0] + ":open", side: "buy", position: "long", ago: at, qty: 1, price: 3000, realized: new(0.0)}, exec{id: ids[1] + ":open", side: "buy", position: "long", ago: at, qty: 1, price: 3000, realized: new(0.0)},
		exec{id: ids[0] + ":close:1", side: "sell", position: "long", ago: at, qty: 1, price: 3100, realized: new(100.0)})
	got := e.list()
	if len(got) != 2 || got[0].Status != "open" || got[1].Status != "closed" || got[1].Leverage == nil || *got[1].Leverage != 5 || *got[0].Leverage != 6 || got[1].Pnl != 99 || got[1].Source != "manual" || !got[1].FundingMissing {
		t.Fatalf("%+v", got)
	}
	// The question after a close asks about it, once, and only while it is fresh.
	ask := func() *Trade { return get[struct{ Trade *Trade }](t, e.Env, "/api/journal/prompt").Trade }
	if x := ask(); x == nil || x.ID != got[1].ID || x.Account != Real {
		t.Errorf("asked about %+v", x)
	}
	do(t, e.Env, "PATCH", "/api/journal/trades/"+got[1].ID+"/note", map[string]any{"skipped": true}, 200)
	if x := ask(); x != nil {
		t.Errorf("asked again about %+v", x)
	}
	if w := e.DoAs(e.Session(storetest.User(t, e.DB)), "GET", "/api/journal/trades/"+got[1].ID, nil); w.Code != 404 {
		t.Errorf("another user: %d", w.Code)
	}
}
