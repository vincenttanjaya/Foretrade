package market

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/vincenttanjaya/Foretrade/api/internal/market/markettest"
)

func TestPopdexQuotes(t *testing.T) {
	b := markettest.New(t)
	c := testMarketClient(b.URL)
	ctx := t.Context()
	assets, err := c.Assets(ctx)
	if err != nil {
		t.Fatal(err)
	}
	by := map[string]Asset{}
	for _, a := range assets {
		by[a.Symbol] = a
	}
	for _, a := range PopdexPerps {
		if x := by[a.Symbol]; !(x.Price > 0) || x.Venue != "popdex" || x.Range24hSource != "ticker" || !(x.Low24h <= x.Price && x.Price <= x.High24h) || x.Change24hPct == 0 || x.Session == nil {
			t.Errorf("%s: %+v", a.Symbol, x)
		}
	}
	if x := by["AVGO"]; x.Price != 396.94 || x.Pair != "popdex:AVGOUSDT" || x.Change24hPct != 2.041 || x.Volume24hUsd != 112_000 {
		t.Errorf("AVGO %+v", x)
	}
	// A suspended contract drops alone; an outage drops PopDEX's rows and nothing else.
	b.Down("popdex:AVGOUSDT", true)
	fresh, err := c.FreshAssets(ctx)
	if err != nil || len(fresh) != len(assets)-1 {
		t.Fatalf("suspended: %d of %d rows, %v", len(fresh), len(assets), err)
	}
	b.Down("popdex", true)
	if fresh, err = c.FreshAssets(ctx); err != nil || len(fresh) != len(assets)-len(PopdexPerps) || slices.ContainsFunc(fresh, func(a Asset) bool { return a.Venue == "popdex" }) {
		t.Fatalf("outage: %d of %d rows, %v", len(fresh), len(assets), err)
	}
	if _, err := c.Quote(ctx, "LLY"); !errors.Is(err, ErrUpstream) {
		t.Errorf("quote in an outage: %v", err)
	}
	if _, err := c.Candles(ctx, "LLY", "1h", 10); !errors.Is(err, ErrUpstream) {
		t.Errorf("candles in an outage: %v", err)
	}
	b.Down("popdex", false)
	b.Down("xyz", true)
	if fresh, err = c.FreshAssets(ctx); err != nil || !slices.ContainsFunc(fresh, func(a Asset) bool { return a.Symbol == "LLY" }) || slices.ContainsFunc(fresh, func(a Asset) bool { return a.Symbol == "NVDA" }) {
		t.Fatalf("a Hyperliquid outage: %d rows, %v", len(fresh), err)
	}
}

func TestPopdexCandles(t *testing.T) {
	b := markettest.New(t)
	c := testMarketClient(b.URL)
	ctx := t.Context()
	bars, err := c.Candles(ctx, "AVGO", "1h", 2500) // three pages
	if err != nil || len(bars) != 2500 || bars[2499].C != 396.94 {
		t.Fatalf("%d bars, %v", len(bars), err)
	}
	for i := 1; i < len(bars); i++ {
		if bars[i].T != bars[i-1].T+3600 {
			t.Fatalf("a gap or an overlap between pages at %d", i)
		}
	}
	if daily, err := c.Candles(ctx, "AVGO", "1d", 400); err != nil || len(daily) != 107 { // all it keeps
		t.Fatalf("%d daily bars, %v", len(daily), err)
	}
	end := markettest.End.Add(-30 * time.Hour)
	before, err := c.CandlesBefore(ctx, "AVGO", "4h", end, 5)
	if err != nil || len(before) != 5 || before[4].T >= end.Unix() || before[4].T < end.Unix()-14400 {
		t.Fatalf("before %v: %+v, %v", end, before, err)
	}
	if old, err := c.CandlesBefore(ctx, "AVGO", "1d", markettest.End.AddDate(-1, 0, 0), 5); err != nil || len(old) != 0 {
		t.Fatalf("before it listed: %+v, %v", old, err)
	}
	if weeks, err := c.candlesInCurrency(ctx, "AVGO", "1w", 100, false); err != nil || len(weeks) < 14 {
		t.Fatalf("%d weeks, %v", len(weeks), err)
	}
}

func TestPopdexFundingAndDerivatives(t *testing.T) {
	b := markettest.New(t)
	c := testMarketClient(b.URL)
	ctx := t.Context()
	h := time.Now().UTC().Truncate(time.Hour).Add(-5 * time.Hour)
	b.SetFunding("popdex:US500USDT", func(at time.Time) (float64, bool) { return 0.00002, !at.Equal(h.Add(time.Hour)) })
	got, listed, err := c.PopdexFunding(ctx, "SP500", h, h.Add(2*time.Hour)) // under PopDEX's name, whoever prices it here
	if err != nil || !listed || len(got) != 2 || !got[0].Hour.Equal(h) || !got[1].Hour.Equal(h.Add(2*time.Hour)) || got[0].Rate != 0.00002 {
		t.Fatalf("%+v %v %v", got, listed, err)
	}
	if got, listed, err := c.FundingHistory(ctx, "AVGO", h, h); err != nil || !listed || len(got) != 1 {
		t.Fatalf("a PopDEX perp's own history: %+v %v %v", got, listed, err)
	}
	if _, listed, err := c.PopdexFunding(ctx, "PLTR", h, h); err != nil || listed {
		t.Fatalf("PLTR has no contract there: %v %v", listed, err)
	}
	d, err := c.Derivatives(ctx, "AVGO")
	if err != nil || d == nil || d.Venue != "PopDEX" || d.MarkPrice != 396.94 || d.OpenInterestUsd != 300*396.94 || d.FundingRatePct != 0.00063 || d.PremiumPct < 0.0999 || d.PremiumPct > 0.1001 {
		t.Fatalf("%+v %v", d, err)
	}
	for query, want := range map[string]string{"symbol=NVDA": `"venue":"Hyperliquid"`, "symbol=NVDA&venue=popdex": `"venue":"PopDEX","markPrice":235.2`,
		"symbol=PLTR&venue=popdex": `"derivatives":null`, "symbol=NVDA&venue=nyse": `"bad_request"`} {
		w := httptest.NewRecorder()
		c.handleDerivatives(w, httptest.NewRequest("GET", "/api/market/derivatives?"+query, nil))
		if !strings.Contains(w.Body.String(), want) {
			t.Errorf("%s: %s", query, w.Body)
		}
	}
}

// Answers no price or candle may be taken from.
func TestPopdexMalformed(t *testing.T) {
	answer := ""
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, answer) }))
	defer srv.Close()
	c := testMarketClient(srv.URL)
	ctx := context.Background()
	for _, rows := range []string{
		`[["1790000000000","1","1","1","1"]]`,                                                   // no volume
		`[["1789200000000","1","1","1","NaN","1","1"]]`,                                         // no number
		`[["1789200000000","1","1","1","0","1","1"]]`,                                           // no price
		`[["1789200000000","1","2","1.5","1.2","1","1"]]`,                                       // a low above the open
		`[["1789200001000","1","1","1","1","1","1"]]`,                                           // off the hour
		`[["1789203600000","1","1","1","1","1","1"],["1789200000000","1","1","1","1","1","1"]]`, // newest first
		`{}`, `null`, `[]`,
	} {
		answer = `{"code":"200","data":` + rows + `}`
		if bars, err := c.fetchPopdexCandles(ctx, "AVGOUSDT", "1h", 10, 0); !errors.Is(err, ErrUpstream) {
			t.Errorf("%s: %+v %v", rows, bars, err)
		}
	}
	for _, body := range []string{`{"code":"50017","msg":"The trading pair does not exist."}`, `<html>`, ``} {
		answer = body
		if _, err := c.fetchPopdexTickers(ctx); !errors.Is(err, ErrUpstream) {
			t.Errorf("%q: %v", body, err)
		}
	}
	answer = `{"code":"200","data":[{"symbol":"AVGOUSDT","status":"Trading","markPrice":""},{"symbol":"LLYUSDT","status":"PreTrading","markPrice":"5"},{"symbol":"VUSDT","status":"Trading","markPrice":"5"}]}`
	if by, err := c.fetchPopdexTickers(ctx); err != nil || len(by) != 1 || by["VUSDT"].MarkPrice != "5" {
		t.Errorf("unpriced or not trading: %+v %v", by, err)
	}
}
