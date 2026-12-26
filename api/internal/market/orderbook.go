package market

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

// OrderBook is the public order book of the exchange whose terms a symbol
// trades under here: Binance's for its own rows, else PopDEX's own contract,
// whichever venue prices the symbol. Best prices first.
type OrderBook struct {
	Venue    string // PopdexVenue or BinanceFuturesVenue
	Contract string
	Bids     []FuturesLevel
	Asks     []FuturesLevel
	ReadAt   time.Time
	// ChangedAt is the exchange's own time of the book, zero where it states none.
	ChangedAt time.Time
	// Depth is how many levels a side were asked for: a side that long goes on past what was read.
	Depth int
}

// ErrNoContract is a symbol neither exchange lists.
var ErrNoContract = errors.New("no contract with an order book")

const (
	bookTTL = 5 * time.Second
	// Binance's 500 levels weigh 10 of the 1,200 a minute it gives this server.
	binanceDepth = 500
	popdexDepth  = 100
	maxBooks     = 200 // contracts kept
	// popdexBooks is how many PopDEX books this server reads a minute at most, whoever asks.
	popdexBooks = 60
)

type bookRead struct {
	book OrderBook
	err  error
}

// orderBooks is a Client's short-lived copies, by contract, with the errors
// reading them: a page that asks every few seconds makes one request.
type orderBooks struct {
	mu     sync.Mutex
	by     map[string]*cached[bookRead]
	minute int64
	spent  int
	failed bool // PopDEX's last read did, and the log knows
}

// OrderBook is symbol's book, at most bookTTL old. The error is ErrNoContract
// where no exchange here lists it, ErrVenueUnavailable with the reason where
// one turns this server away, else an ErrUpstream.
func (c *Client) OrderBook(ctx context.Context, symbol string) (OrderBook, error) {
	info, ok := Lookup(symbol)
	if !ok {
		return OrderBook{}, fmt.Errorf("unknown symbol %q", symbol)
	}
	venue, contract := PopdexVenue, PopdexName(info.Symbol)+"USDT"
	if name := info.FuturesContractName(); name != "" {
		venue, contract = BinanceFuturesVenue, name
		if c.Futures == nil {
			return OrderBook{}, fmt.Errorf("%w: Binance's stock perps are turned off on this server", ErrVenueUnavailable)
		}
	} else {
		listed, err := c.popdexMarkets(ctx, assetsTTL)
		if err != nil {
			return OrderBook{}, err
		}
		if _, ok := listed.by[contract]; !ok {
			return OrderBook{}, ErrNoContract
		}
	}
	key := venue + ":" + contract
	b := &c.books
	b.mu.Lock()
	entry := b.by[key]
	if entry == nil {
		if b.by == nil || len(b.by) >= maxBooks {
			b.by = map[string]*cached[bookRead]{}
		}
		entry = &cached[bookRead]{}
		b.by[key] = entry
	}
	b.mu.Unlock()
	got, err := entry.get(ctx, bookTTL, func() (bookRead, error) {
		book, err := c.fetchBook(ctx, venue, contract)
		if errors.Is(err, context.Canceled) {
			return bookRead{}, err
		}
		book.Venue, book.Contract, book.ReadAt = venue, contract, time.Now().UTC()
		return bookRead{book, err}, nil
	})
	return got.book, cmp.Or(err, got.err)
}

func (c *Client) fetchBook(ctx context.Context, venue, contract string) (OrderBook, error) {
	if venue == BinanceFuturesVenue {
		b, err := c.Futures.Book(ctx, contract, binanceDepth)
		out := OrderBook{Bids: b.Bids, Asks: b.Asks, Depth: binanceDepth}
		if b.At.Unix() > 0 {
			out.ChangedAt = b.At
		}
		return out, err
	}
	b := &c.books
	b.mu.Lock()
	if m := time.Now().Unix() / 60; m != b.minute {
		b.minute, b.spent = m, 0
	}
	b.spent++
	over := b.spent > popdexBooks
	b.mu.Unlock()
	if over {
		return OrderBook{}, fmt.Errorf("%w: popdex: too many order books this minute", ErrUpstream)
	}
	out, err := c.fetchPopdexBook(ctx, contract)
	if errors.Is(err, context.Canceled) {
		return out, err
	}
	b.mu.Lock()
	was := b.failed
	b.failed = err != nil
	b.mu.Unlock()
	if err != nil && !was {
		slog.Warn("market: popdex order book not read, trading costs are shown as unknown", "err", err)
	}
	return out, err
}

// fetchPopdexBook reads one contract's order book.
//
// FROM DOCUMENTATION OF THIS API'S FAMILY, NOT SEEN LIVE: neither the path nor the fields could be
// checked against PopDEX from the machine this was written on, and nothing
// else in this repository confirms them. They are the ones the family of
// exchange APIs its other paths follow uses: market/orderbook, sides "a" and
// "b" (or "asks" and "bids") of [price, size] as text, best first, and "ts" in
// milliseconds. Any other answer is an error, so the cost reads unknown and
// not wrong. Compare it with a real answer on first use.
func (c *Client) fetchPopdexBook(ctx context.Context, contract string) (OrderBook, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	var raw struct {
		A, B, Asks, Bids [][]string
		TS               json.RawMessage
	}
	if _, err := c.popdexGet(ctx, "orderbook", url.Values{"category": {"Futures"}, "symbol": {contract}, "limit": {strconv.Itoa(popdexDepth)}}, &raw); err != nil {
		return OrderBook{}, err
	}
	malformed := fmt.Errorf("%w: malformed popdex order book for %s", ErrUpstream, contract)
	if raw.A == nil {
		raw.A = raw.Asks
	}
	if raw.B == nil {
		raw.B = raw.Bids
	}
	if raw.A == nil || raw.B == nil { // an empty side is [], a missing one is another format
		return OrderBook{}, malformed
	}
	side := func(rows [][]string, better func(a, b float64) bool) (levels []FuturesLevel, ok bool) {
		for _, r := range rows {
			if len(r) < 2 {
				return nil, false
			}
			price, err := strconv.ParseFloat(r[0], 64)
			qty, err2 := strconv.ParseFloat(r[1], 64)
			if err != nil || err2 != nil || !finite(price) || !finite(qty) || price <= 0 || qty < 0 {
				return nil, false
			}
			if n := len(levels); n > 0 && !better(levels[n-1].Price, price) {
				return nil, false
			}
			if qty > 0 { // 0 is a level just taken
				levels = append(levels, FuturesLevel{price, qty})
			}
		}
		return levels, true
	}
	out := OrderBook{Depth: popdexDepth}
	var asks, bids bool
	out.Asks, asks = side(raw.A, func(a, b float64) bool { return a < b })
	out.Bids, bids = side(raw.B, func(a, b float64) bool { return a > b })
	if !asks || !bids {
		return OrderBook{}, malformed
	}
	if ms, err := strconv.ParseInt(strings.Trim(string(raw.TS), `"`), 10, 64); err == nil && ms > 0 {
		out.ChangedAt = time.UnixMilli(ms).UTC()
	}
	return out, nil
}
