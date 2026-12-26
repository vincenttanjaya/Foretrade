package market

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/vincenttanjaya/Foretrade/api/internal/market/markettest"
)

func TestOrderBook(t *testing.T) {
	m := markettest.New(t)
	c := testMarketClient(m.URL)
	c.Futures = NewBinanceFutures(m.URL)
	t.Cleanup(func() { setFutures(nil) })
	if _, _, err := c.RefreshFutures(t.Context()); err != nil {
		t.Fatal(err)
	}
	m.SetDepth("popdex:NVDAUSDT", [][2]string{{"235.1", "2"}, {"235", "0"}, {"234.9", "7"}}, [][2]string{{"235.2", "1.5"}})
	b, err := c.OrderBook(t.Context(), "NVDA") // priced at Hyperliquid here, traded on PopDEX's terms
	if err != nil || b.Venue != PopdexVenue || b.Contract != "NVDAUSDT" || b.Depth != popdexDepth || b.ReadAt.IsZero() || b.ChangedAt.IsZero() {
		t.Fatalf("%+v %v", b, err)
	}
	if len(b.Bids) != 2 || b.Bids[1] != (FuturesLevel{234.9, 7}) || len(b.Asks) != 1 {
		t.Errorf("an empty level is no level: %+v", b)
	}
	b, err = c.OrderBook(t.Context(), "NVDA@BINANCE")
	if err != nil || b.Venue != BinanceFuturesVenue || len(b.Bids) != binanceDepth || b.Depth != binanceDepth || b.ChangedAt.IsZero() {
		t.Fatalf("Binance: %d levels, %v", len(b.Bids), err)
	}
	for range 3 {
		c.OrderBook(t.Context(), "NVDA")
	}
	if n := m.Requests("popdex:orderbook"); n != 1 {
		t.Errorf("%d requests for one book within its time", n)
	}
	if _, err := c.OrderBook(t.Context(), "NESN"); err == nil {
		t.Error("a symbol without a contract has a book")
	}
	m.SetDepth("popdex:AAPLUSDT", nil, nil)
	if b, err := c.OrderBook(t.Context(), "AAPL"); err != nil || len(b.Bids)+len(b.Asks) != 0 {
		t.Errorf("an empty book is an answer: %+v %v", b, err)
	}
	c.Futures = nil
	if _, err := c.OrderBook(t.Context(), "KO"); !errors.Is(err, ErrVenueUnavailable) {
		t.Errorf("Binance off: %v", err)
	}
	b2 := testMarketClient("")
	if _, err := b2.OrderBook(t.Context(), "NVDA"); !errors.Is(err, ErrUpstream) {
		t.Errorf("PopDEX down: %v", err)
	}
}

// Every answer that isn't the expected shape is unknown, never an empty or a free book.
func TestPopdexBookShapes(t *testing.T) {
	var answer string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write([]byte(answer)) }))
	t.Cleanup(srv.Close)
	c := testMarketClient(srv.URL)
	for body, ok := range map[string]bool{
		`{"a":[["101","1"]],"b":[["100","1"]],"ts":"1760000000000"}`:     true,
		`{"asks":[["101","1"]],"bids":[["100","1"]],"ts":1760000000000}`: true,
		`{"a":[],"b":[]}`:                           true,
		`{}`:                                        false,
		`{"a":[["101","1"]]}`:                       false,
		`{"a":[["101"]],"b":[["100","1"]]}`:         false,
		`{"a":[["x","1"]],"b":[["100","1"]]}`:       false,
		`{"a":[["101","-1"]],"b":[["100","1"]]}`:    false,
		`{"a":[["NaN","1"]],"b":[["100","1"]]}`:     false,
		`{"a":[["102","1"],["101","1"]],"b":[]}`:    false, // not best first
		`{"a":[],"b":[["100","1"],["101","1"]]}`:    false,
		`{"a":[{"p":"101","q":"1"}],"b":[["1",1]]}`: false,
	} {
		answer = `{"code":"200","msg":"success","data":` + body + `}`
		b, err := c.fetchPopdexBook(t.Context(), "NVDAUSDT")
		if (err == nil) != ok || err != nil && !errors.Is(err, ErrUpstream) {
			t.Errorf("%s: %v", body, err)
		}
		if ok && strings.Contains(body, "ts") && b.ChangedAt.UnixMilli() != 1760000000000 {
			t.Errorf("%s: changed at %v", body, b.ChangedAt)
		}
	}
}

func TestPopdexBookLimit(t *testing.T) {
	m := markettest.New(t)
	c := testMarketClient(m.URL)
	for range popdexBooks + 5 {
		c.fetchBook(t.Context(), PopdexVenue, "NVDAUSDT")
	}
	if n := m.Requests("popdex:orderbook"); n > 2*popdexBooks || n < popdexBooks { // the minute can turn on the way
		t.Errorf("%d requests", n)
	}
	if n := m.Requests("popdex:orderbook"); n == popdexBooks {
		if _, err := c.fetchBook(t.Context(), PopdexVenue, "AAPLUSDT"); !errors.Is(err, ErrUpstream) {
			t.Errorf("over the limit: %v", err)
		}
	}
}
