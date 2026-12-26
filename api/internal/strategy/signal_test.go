package strategy

import (
	"testing"
	"time"

	"github.com/vincenttanjaya/Foretrade/api/internal/app/apptest"
	"github.com/vincenttanjaya/Foretrade/api/internal/market"
)

// The signal on every bar is the position the backtest holds from the next
// one, dated at the close of the bar that gave it.
func TestSignalFollowsTheBacktest(t *testing.T) {
	const sec = 3600 // series are hourly bars
	c := randomWalk(3, 400)
	for _, s := range []Spec{flips(trail("supertrend", 10, 3)), flips(trail("atr_stop", 10, 1))} {
		s.Interval = "1h"
		full, err := Backtest(s, c)
		if err != nil {
			t.Fatal(err)
		}
		changes, prev := 0, ""
		for i := 30; i < len(c)-1; i++ {
			sig := signalOf(s, c[:i+1], nil)
			if sig == nil || sig.AsOf.Unix() != c[i].T+sec {
				t.Fatalf("bar %d: %+v", i, sig)
			}
			want, since := "flat", int64(0)
			for _, tr := range full.Trades { // the trade that spans the next bar
				if tr.EntryT <= c[i+1].T && (tr.ExitT > c[i+1].T || tr.Reason == "end") {
					want, since = tr.Side, tr.EntryT
				}
			}
			if sig.Side != want || want != "flat" && sig.Since.Unix() != since || want == "flat" && sig.Since != nil {
				t.Fatalf("bar %d: %+v, backtest %s since %d", i, sig, want, since)
			}
			if sig.Side != prev {
				changes++
			}
			prev = sig.Side
		}
		if changes < 5 {
			t.Fatalf("only %d changes: the test proves little", changes)
		}
	}
	if sig := signalOf(flips(trail("supertrend", 10, 3)), c[:8], nil); sig != nil {
		t.Errorf("too little history: %+v", sig)
	}
}

// A long closed by its stop is flat since the bar that hit it.
func TestSignalAfterAStop(t *testing.T) {
	s := Spec{Symbol: "BTC", Interval: "1h", Bars: 200, PositionPct: 100, StopLossPct: 5, LongEntry: all(when(price, "crosses_above", ind("sma", 2)))}
	var c []market.Candle
	for i, px := range []float64{100, 99, 98, 101, 102, 90, 89, 88} {
		c = append(c, market.Candle{T: int64(i) * 3600, O: px, H: px, L: px, C: px, V: 1})
	}
	if sig := signalOf(s, c[:5], nil); sig.Side != "long" || sig.Since.Unix() != 4*3600 {
		t.Fatalf("in the trade: %+v", sig)
	}
	if sig := signalOf(s, c, nil); sig.Side != "flat" || sig.Since == nil || sig.Since.Unix() != 5*3600 {
		t.Fatalf("stopped out: %+v", sig)
	}
}

func TestStrategyPageShowsTheSignal(t *testing.T) {
	e := apptest.New(t, Register, apptest.Options{})
	id := saved(t, e, e.User, "Cross", 5, 1, 400)
	s := apptest.JSON[got](t, e.Do("GET", "/api/strategies/"+id, nil)).Strategy
	if s.Signal == nil || s.Signal.Since == nil || time.Since(s.Signal.AsOf) < 0 {
		t.Fatalf("signal: %+v", s.Signal)
	}
	down := apptest.New(t, Register, apptest.Options{})
	id = saved(t, down, down.User, "Cross", 5, 1, 400)
	down.Binance.Down("", true)
	w := down.Do("GET", "/api/strategies/"+id, nil)
	if s := apptest.JSON[got](t, w).Strategy; w.Code != 200 || s.Signal != nil {
		t.Fatalf("no candles: %d %+v", w.Code, s.Signal)
	}
}
