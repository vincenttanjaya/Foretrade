package journal

import (
	"testing"
	"time"

	"github.com/vincenttanjaya/Foretrade/api/internal/app/apptest"
	"github.com/vincenttanjaya/Foretrade/api/internal/market"
	"github.com/vincenttanjaya/Foretrade/api/internal/store/storetest"
)

type exitReply struct{ Exit ExitReview }

func setBars(e *apptest.Env, pair string, bars []market.Candle) {
	rows := []map[string]any{}
	for _, b := range bars {
		rows = append(rows, map[string]any{"t": b.T * 1000, "T": (b.T+3600)*1000 - 1, "s": pair, "i": "1h", "o": num(b.O), "h": num(b.H), "l": num(b.L), "c": num(b.C), "v": "1"})
	}
	e.Binance.SetCandleRows(pair, rows)
}

// n losing round trips of NVDA at 10×, four hours apart, before a climb that would have paid for all of them.
func exitEnv(t *testing.T, n int, real ...Source) (*apptest.Env, *Service, []string) {
	t.Helper()
	e, s := newEnv(t, apptest.Options{}, real...)
	bars := tape(point{0, 100}, point{110, 98}, point{24 * 25, 110})
	setBars(e, "xyz:NVDA", bars)
	var ids []string
	for i := range n {
		h := float64(4 * i)
		at := func(h float64) float64 { return 100 - h*2/110 }
		ids = append(ids, book(t, e, e.User, row{symbol: "NVDA", side: "buy", at: hoursIn(h + .5), qty: 10, price: at(h + .5)}, row{symbol: "NVDA", side: "sell", at: hoursIn(h + 2.5), qty: 10, price: at(h + 2.5)})[0])
	}
	if _, err := e.DB.Exec(t.Context(), "update trades set leverage = 10 where user_id = $1", e.User); err != nil {
		t.Fatal(err)
	}
	s.now = func() time.Time { return later }
	return e, s, ids
}

func TestExitSummaryReadsAMarketOnceAndKeepsIt(t *testing.T) {
	v := &venue{fills: map[string][]Fill{}}
	e, s, ids := exitEnv(t, 21, v)
	v.fills[e.User] = []Fill{{ID: "x:1", Symbol: "NVDA", Side: "buy", Qty: 1, Price: 100, At: hoursIn(.5), Book: "x", Leverage: new(5.0)}, {ID: "x:2", Symbol: "NVDA", Side: "sell", Qty: 1, Price: 100, At: hoursIn(1.5), Book: "x"}}
	reads := func() int { return e.Binance.Requests("candle:xyz:NVDA") }

	first := get[ExitSummary](t, e, "/api/journal/exits")
	if first.Closed != 21 || first.Pending != 21 || first.Judged != 0 || !first.Early || len(first.Verdicts) != 0 {
		t.Fatalf("before any read: %+v", first)
	}
	s.work.Wait()
	sum := get[ExitSummary](t, e, "/api/journal/exits")
	if sum.Judged != 21 || sum.Pending != 0 || sum.Early || sum.Verdicts[2].ID != "early" || sum.Verdicts[2].Trades != 21 || len(sum.Leverage) != 1 || sum.Leverage[0].Key != "6x-10x" || sum.Leverage[0].Verdicts["early"] != 21 {
		t.Fatalf("after it: %+v", sum)
	}
	if n := reads(); n != 1 {
		t.Errorf("%d reads for one market", n)
	}
	x := get[exitReply](t, e, "/api/journal/trades/"+ids[0]+"/exit").Exit
	if x.Verdict.ID != "early" || !x.Over || x.Own.Status != "survived" || len(x.Rungs) != 4 || reads() != 1 {
		t.Errorf("its page: %+v, %d reads", x, reads())
	}
	if one := get[ExitSummary](t, e, "/api/journal/exits?symbol=ETH"); one.Closed != 0 || one.Account != Paper {
		t.Errorf("a filter: %+v", one)
	}

	// The real account has its own trade and its own count.
	get[ExitSummary](t, e, "/api/journal/exits?account=real")
	s.work.Wait()
	if real := get[ExitSummary](t, e, "/api/journal/exits?account=real"); real.Account != Real || real.Closed != 1 || real.Judged != 1 || !real.Early || !real.Recent[0].Verdict.Estimate {
		t.Errorf("real: %+v", real)
	}

	// Someone else's trade is not there.
	other := book(t, e, storetest.User(t, e.DB), row{symbol: "NVDA", side: "buy", at: hoursIn(.5), qty: 1, price: 100}, row{symbol: "NVDA", side: "sell", at: hoursIn(1.5), qty: 1, price: 100})[0]
	do(t, e, "GET", "/api/journal/trades/"+other+"/exit", nil, 404)
	do(t, e, "GET", "/api/journal/exits?account=both", nil, 400)

	// A fill that changed makes a new review of that trade.
	before := reads()
	if _, err := e.DB.Exec(t.Context(), "update trades set leverage = 5 where user_id = $1 and created_at < $2", e.User, hoursIn(3)); err != nil {
		t.Fatal(err)
	}
	if x := get[exitReply](t, e, "/api/journal/trades/"+ids[0]+"/exit").Exit; reads() != before+1 || x.Verdict.ID != "early" {
		t.Errorf("after a change: %d reads, %+v", reads()-before, x.Verdict)
	}
}

func TestExitReviewMovesOnWithTheDays(t *testing.T) {
	e, s, ids := exitEnv(t, 1)
	path := "/api/journal/trades/" + ids[0] + "/exit"
	now := day1.Add(2 * time.Hour)
	s.now = func() time.Time { return now }

	if sum := get[ExitSummary](t, e, "/api/journal/exits"); sum.Soon != 1 || sum.Pending != 0 || e.Binance.Requests("candle:xyz:NVDA") != 0 {
		t.Errorf("in the window the summary reads nothing: %+v", sum)
	}
	x := get[exitReply](t, e, path).Exit
	if x.Verdict.ID != "soon" || x.Days[0].Status != "measured" || x.Days[1].Status != "later" || x.Over {
		t.Fatalf("day 1: %+v", x)
	}
	now = now.Add(time.Hour)
	get[exitReply](t, e, path)
	if n := e.Binance.Requests("candle:xyz:NVDA"); n != 1 {
		t.Errorf("%d reads within the hour", n)
	}
	now = later
	if x = get[exitReply](t, e, path).Exit; x.Verdict.ID != "early" || x.Days[2].Status != "measured" || !x.Over {
		t.Errorf("after day 20: %+v", x)
	}
}

func TestExitReviewWhenPricesCannotBeRead(t *testing.T) {
	e, s, ids := exitEnv(t, 1)
	path := "/api/journal/trades/" + ids[0] + "/exit"
	e.Binance.Down("xyz:NVDA", true)
	x := get[exitReply](t, e, path).Exit
	if x.Status != "pending" || x.Days[2].Status != "unknown" || x.Days[2].Price != nil || x.Verdict.ID != "unknown" {
		t.Errorf("down: %+v", x)
	}
	get[ExitSummary](t, e, "/api/journal/exits")
	s.work.Wait()
	if sum := get[ExitSummary](t, e, "/api/journal/exits"); sum.Pending != 0 || sum.Unknown != 1 || sum.Judged != 0 {
		t.Errorf("summary: %+v", sum)
	}
	e.Binance.Down("xyz:NVDA", false)
	if x = get[exitReply](t, e, path).Exit; x.Status != "measured" || x.Verdict.ID != "early" {
		t.Errorf("back up: %+v", x)
	}

	open := book(t, e, e.User, row{symbol: "NVDA", side: "buy", at: hoursIn(200), qty: 1, price: 99})[0]
	if x = get[exitReply](t, e, "/api/journal/trades/"+open+"/exit").Exit; x.Reason != "open" {
		t.Errorf("open: %+v", x)
	}
}
