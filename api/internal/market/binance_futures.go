package market

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Binance's USDⓈ-M futures list perpetuals on stocks and ETFs ("TradFi"
// contracts, contractType TRADIFI_PERPETUAL) beside the coins. BinanceFutures
// reads their public market data without a key; nothing here signs in or sends
// an order. The fields, limits and weights are the ones of Binance's own SDKs
// (binance-sdk-derivatives-trading-usds-futures 19.1.0, read 2026-12-24).
//
// Binance answers HTTP 451 where it does not offer the service. That is a
// state here, not a failure to work around: the client says so once, stops
// asking for hours, and everything priced elsewhere carries on (Status).
type BinanceFutures struct {
	base string
	http *http.Client
	now  func() time.Time

	contracts cached[[]FuturesContract]
	marks     cached[futuresMarks]
	days      cached[map[string]futuresDay]
	schedule  cached[map[string][]FuturesSession]

	mu       sync.Mutex
	minute   int64 // the minute used counts, unix
	used     int   // request weight: ours, or the address's when Binance reports more
	window   int64 // the 5 minutes fundings counts
	fundings int
	status   FuturesStatus
	failures int // in a row, while State is FuturesDown
	interest map[string]openInterest
}

const (
	binanceFuturesBase = "https://fapi.binance.com"

	// Binance allows an address 2,400 weight a minute. Half is ours at most:
	// the rest is for the owner's own programs on it. Marks cost 10 and the 24h
	// tickers 40; reads nobody's balance depends on leave futuresReserve for them.
	futuresWeight  = 1200
	futuresReserve = 200
	// Funding reads have a limit of their own: 500 per 5 minutes an address, fundingInfo included.
	futuresFundings = 400

	contractsTTL = 24 * time.Hour
	dayTTL       = time.Minute
	scheduleTTL  = 6 * time.Hour
	// staleMarks is how long the last marks stand in when a read fails.
	staleMarks = 30 * time.Second

	restrictedFor = 6 * time.Hour // HTTP 451: a location does not change by the minute
	refusedFor    = time.Hour     // HTTP 403: the firewall in front of the API
)

// NewBinanceFutures reads base ("" is Binance's own address).
func NewBinanceFutures(base string) *BinanceFutures {
	return &BinanceFutures{base: strings.TrimSuffix(cmp.Or(base, binanceFuturesBase), "/"), http: &http.Client{Timeout: 10 * time.Second},
		now: time.Now, status: FuturesStatus{State: FuturesUnread}, interest: map[string]openInterest{}}
}

// The states of the source.
const (
	FuturesUnread     = "unread"     // nothing asked yet
	FuturesOK         = "ok"         // the last read worked
	FuturesRestricted = "restricted" // HTTP 451
	FuturesRefused    = "refused"    // HTTP 403
	FuturesLimited    = "limited"    // HTTP 429 or 418: asked to slow down, or banned for a while
	FuturesDown       = "down"       // no usable answer
)

// FuturesStatus is what the source last said about itself. While RetryAt is
// ahead no request is sent.
type FuturesStatus struct {
	State   string     `json:"state"`
	Message string     `json:"message"` // a sentence for the user; "" when unread or ok
	Since   time.Time  `json:"since"`
	RetryAt *time.Time `json:"retryAt"`
}

var futuresMessages = map[string]string{
	FuturesRestricted: "Binance doesn't serve this server's location.",
	FuturesRefused:    "Binance refuses this server's requests.",
	FuturesLimited:    "Binance asked this server to slow down, so its prices are paused.",
	FuturesDown:       "Binance futures can't be reached right now.",
}

// ErrVenueUnavailable is a source that answers nothing for now, with the
// reason in its text. It is an ErrUpstream too.
var ErrVenueUnavailable = fmt.Errorf("%w: venue unavailable", ErrUpstream)

// Status is the source's state now.
func (b *BinanceFutures) Status() FuturesStatus {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.status
}

// Serving reports that Binance answered the last request.
func (b *BinanceFutures) Serving() bool { return b.Status().State == FuturesOK }

// admit takes weight from the minute's budget, or says why no request may go
// out. A read that is not urgent leaves the reserve.
func (b *BinanceFutures) admit(weight int, urgent, funding bool) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	now := b.now()
	if r := b.status.RetryAt; r != nil && now.Before(*r) {
		return fmt.Errorf("%w: %s", ErrVenueUnavailable, b.status.Message)
	}
	if m := now.Unix() / 60; m != b.minute {
		b.minute, b.used = m, 0
	}
	if w := now.Unix() / 300; w != b.window {
		b.window, b.fundings = w, 0
	}
	most := futuresWeight
	if !urgent {
		most -= futuresReserve
	}
	if b.used+weight > most || funding && b.fundings >= futuresFundings {
		return fmt.Errorf("%w: binance futures: this server's share of the request limit is spent, try again in a minute", ErrUpstream)
	}
	b.used += weight
	if funding {
		b.fundings++
	}
	return nil
}

// settle records what an answer (or its absence) says about the source. The
// log hears of a change of state once, not of every refused request.
func (b *BinanceFutures) settle(state string, retry time.Duration, cause error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	now := b.now().UTC()
	was := b.status.State
	if state == FuturesOK {
		b.failures = 0
	}
	if state == FuturesDown {
		b.failures++
		retry = min(5*time.Second<<min(b.failures-1, 10), 10*time.Minute)
	}
	if state != was {
		b.status = FuturesStatus{State: state, Message: futuresMessages[state], Since: now}
		switch {
		case state != FuturesOK:
			slog.Warn("market: binance futures "+state+", everything priced elsewhere carries on", "err", cause, "retry", retry)
		case was != FuturesUnread:
			slog.Info("market: binance futures answer again")
		}
	}
	if b.status.RetryAt = nil; retry > 0 {
		at := now.Add(retry)
		b.status.RetryAt = &at
	}
}

// get reads one public path into out.
func (b *BinanceFutures) get(ctx context.Context, path string, q url.Values, weight int, urgent bool, out any) error {
	if err := b.admit(weight, urgent, strings.HasSuffix(path, "/fundingRate") || strings.HasSuffix(path, "/fundingInfo")); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, b.base+path+"?"+q.Encode(), nil)
	if err != nil {
		return err
	}
	resp, err := b.http.Do(req)
	if errors.Is(err, context.Canceled) {
		return err // the caller gave up; Binance did not fail
	}
	if err != nil {
		b.settle(FuturesDown, 0, err)
		return fmt.Errorf("%w: binance futures: %w", ErrUpstream, err)
	}
	defer resp.Body.Close()
	if used, err := strconv.Atoi(resp.Header.Get("X-MBX-USED-WEIGHT-1M")); err == nil {
		b.mu.Lock()
		b.used = max(b.used, used-futuresWeight) // the half that is not ours is there to be used by others
		b.mu.Unlock()
	}
	err = fmt.Errorf("%w: binance futures: %s: status %d", ErrUpstream, path, resp.StatusCode)
	switch code := resp.StatusCode; {
	case code == http.StatusOK:
	case code == http.StatusUnavailableForLegalReasons:
		b.settle(FuturesRestricted, restrictedFor, err)
		return fmt.Errorf("%w: %s", ErrVenueUnavailable, futuresMessages[FuturesRestricted])
	case code == http.StatusForbidden:
		b.settle(FuturesRefused, refusedFor, err)
		return fmt.Errorf("%w: %s", ErrVenueUnavailable, futuresMessages[FuturesRefused])
	case code == http.StatusTooManyRequests, code == http.StatusTeapot:
		// 429 is a warning; 418 a ban of 2 minutes to 3 days for not heeding it.
		wait := time.Minute
		if code == http.StatusTeapot {
			wait = 10 * time.Minute
		}
		if s, e := strconv.Atoi(resp.Header.Get("Retry-After")); e == nil && s > 0 {
			wait = max(wait, min(time.Duration(s)*time.Second, 72*time.Hour))
		}
		b.settle(FuturesLimited, wait, err)
		return fmt.Errorf("%w: %s", ErrVenueUnavailable, futuresMessages[FuturesLimited])
	case code >= 400 && code < 500: // the request's own fault, such as a contract it does not know
		return err
	default:
		b.settle(FuturesDown, 0, err)
		return err
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 32<<20)).Decode(out); err != nil {
		if errors.Is(err, context.Canceled) {
			return err
		}
		err = fmt.Errorf("%w: binance futures: %s: %w", ErrUpstream, path, err)
		b.settle(FuturesDown, 0, err)
		return err
	}
	b.settle(FuturesOK, 0, nil)
	return nil
}

// FuturesContract is one perpetual as exchangeInfo and fundingInfo describe it.
type FuturesContract struct {
	Contract       string    `json:"contract"` // "NVDAUSDT"
	Base           string    `json:"base"`     // "NVDA"
	Quote          string    `json:"quote"`
	Margin         string    `json:"margin"`
	Type           string    `json:"type"`           // PERPETUAL, or TRADIFI_PERPETUAL for stocks, ETFs, commodities and FX
	UnderlyingType string    `json:"underlyingType"` // COIN, EQUITY, KR_EQUITY, HK_EQUITY, CN_EQUITY, TW_EQUITY, COMMODITY, FX, PREMARKET …
	Status         string    `json:"status"`         // TRADING, else it takes no orders
	Onboard        time.Time `json:"onboard"`        // when it started trading
	TickSize       float64   `json:"tickSize"`
	StepSize       float64   `json:"stepSize"`
	MinQty         float64   `json:"minQty"`
	MaxMarketQty   float64   `json:"maxMarketQty"` // of one market order
	MinNotional    float64   `json:"minNotional"`
	LiquidationFee float64   `json:"liquidationFee"` // a share of what a liquidation closes
	FundingHours   int       `json:"fundingHours"`   // hours between fundings: 8 unless fundingInfo says otherwise
	FundingCap     float64   `json:"fundingCap"`     // the most one funding can be, as a share; 0 where Binance states none
	FundingFloor   float64   `json:"fundingFloor"`   // and the least, below 0
	AsOf           time.Time `json:"asOf"`           // when Binance listed it last
}

// TradFi reports a contract on something other than a coin.
func (f FuturesContract) TradFi() bool { return f.Type == futuresTradFi }

const (
	futuresPerpetual = "PERPETUAL"
	futuresTradFi    = "TRADIFI_PERPETUAL"
	futuresTrading   = "TRADING"
)

// Contracts is every perpetual Binance lists, whatever its status, read at most once a day.
func (b *BinanceFutures) Contracts(ctx context.Context) ([]FuturesContract, error) {
	list, err := b.contracts.get(ctx, contractsTTL, func() ([]FuturesContract, error) { return b.fetchContracts(ctx) })
	return slices.Clone(list), err
}

func (b *BinanceFutures) fetchContracts(ctx context.Context) ([]FuturesContract, error) {
	var info struct {
		Symbols []struct {
			Symbol, ContractType, Status, BaseAsset, QuoteAsset, MarginAsset, UnderlyingType, LiquidationFee string

			OnboardDate int64
			Filters     []struct{ FilterType, TickSize, StepSize, MinQty, MaxQty, Notional string }
		}
	}
	if err := b.get(ctx, "/fapi/v1/exchangeInfo", nil, 1, true, &info); err != nil {
		return nil, err
	}
	var funding []struct {
		Symbol, AdjustedFundingRateCap, AdjustedFundingRateFloor string
		FundingIntervalHours                                     int
	}
	if err := b.get(ctx, "/fapi/v1/fundingInfo", nil, 1, true, &funding); err != nil {
		return nil, err
	}
	out, at := make([]FuturesContract, 0, len(info.Symbols)), map[string]int{}
	for _, s := range info.Symbols {
		if s.ContractType != futuresPerpetual && s.ContractType != futuresTradFi {
			continue // a dated contract
		}
		if _, dup := at[s.Symbol]; dup || s.Symbol == "" || s.BaseAsset == "" || s.OnboardDate < 0 {
			return nil, fmt.Errorf("%w: binance futures: malformed or repeated contract %q", ErrUpstream, s.Symbol)
		}
		c := FuturesContract{Contract: s.Symbol, Base: s.BaseAsset, Quote: s.QuoteAsset, Margin: s.MarginAsset, Type: s.ContractType,
			UnderlyingType: s.UnderlyingType, Status: s.Status, Onboard: time.UnixMilli(s.OnboardDate).UTC(),
			LiquidationFee: num(s.LiquidationFee), FundingHours: 8, AsOf: b.now().UTC()}
		for _, f := range s.Filters {
			switch f.FilterType {
			case "PRICE_FILTER":
				c.TickSize = num(f.TickSize)
			case "LOT_SIZE":
				c.StepSize, c.MinQty = num(f.StepSize), num(f.MinQty)
			case "MARKET_LOT_SIZE":
				c.MaxMarketQty = num(f.MaxQty)
			case "MIN_NOTIONAL":
				c.MinNotional = num(f.Notional)
			}
		}
		at[c.Contract] = len(out)
		out = append(out, c)
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("%w: binance futures: exchangeInfo lists no perpetual", ErrUpstream)
	}
	for _, f := range funding {
		i, ok := at[f.Symbol]
		if !ok {
			continue
		}
		if h := f.FundingIntervalHours; h >= 1 && h <= 24 {
			out[i].FundingHours = h
		}
		out[i].FundingCap, out[i].FundingFloor = max(num(f.AdjustedFundingRateCap), 0), min(num(f.AdjustedFundingRateFloor), 0)
	}
	return out, nil
}

// FuturesMark is one contract's prices.
type FuturesMark struct {
	Contract     string
	Mark, Index  float64
	FundingRate  float64 // the rate the next funding would settle at now, for its whole interval
	NextFunding  time.Time
	At           time.Time // Binance's own time of the mark
	Open24h      float64   // the last 24 hours, up to dayTTL old; 0 while unread
	High24h      float64
	Low24h       float64
	Volume24hUsd float64
}

type futuresDay struct{ open, high, low, volume float64 }

type futuresMarks struct {
	by map[string]FuturesMark
	at time.Time
}

// Marks is every priced contract's marks by name, at most ttl old, and when
// they were read. A failed read serves the last ones for staleMarks more.
func (b *BinanceFutures) Marks(ctx context.Context, ttl time.Duration) (map[string]FuturesMark, time.Time, error) {
	book, err := b.marks.get(ctx, ttl, func() (futuresMarks, error) { return b.fetchMarks(ctx) })
	if err != nil && ctx.Err() == nil && ttl > 0 { // ttl 0 asks for the price now, not a recent one
		b.marks.mu.Lock()
		last := b.marks.val
		b.marks.mu.Unlock()
		if last.by != nil && b.now().Sub(last.at) <= max(ttl, assetsTTL)+staleMarks {
			book, err = last, nil
		}
	}
	return book.by, book.at, err
}

func (b *BinanceFutures) fetchMarks(ctx context.Context) (futuresMarks, error) {
	var rows []struct {
		Symbol, MarkPrice, IndexPrice, LastFundingRate string
		NextFundingTime, Time                          int64
	}
	if err := b.get(ctx, "/fapi/v1/premiumIndex", nil, 10, true, &rows); err != nil {
		return futuresMarks{}, err
	}
	// The day's numbers are decoration: a failed read leaves the marks alone.
	days, _ := b.days.get(ctx, dayTTL, func() (map[string]futuresDay, error) { return b.fetchDays(ctx) })
	out := futuresMarks{make(map[string]FuturesMark, len(rows)), b.now().UTC()}
	for _, r := range rows {
		m := FuturesMark{Contract: r.Symbol, Mark: num(r.MarkPrice), Index: num(r.IndexPrice), FundingRate: num(r.LastFundingRate), At: time.UnixMilli(r.Time).UTC()}
		if !(m.Mark > 0) {
			continue
		}
		if r.NextFundingTime > 0 {
			m.NextFunding = time.UnixMilli(r.NextFundingTime).UTC()
		}
		if d, ok := days[r.Symbol]; ok {
			m.Open24h, m.High24h, m.Low24h, m.Volume24hUsd = d.open, d.high, d.low, d.volume
		}
		out.by[r.Symbol] = m
	}
	if len(out.by) == 0 {
		return futuresMarks{}, fmt.Errorf("%w: binance futures: premiumIndex prices nothing", ErrUpstream)
	}
	return out, nil
}

func (b *BinanceFutures) fetchDays(ctx context.Context) (map[string]futuresDay, error) {
	var rows []struct{ Symbol, OpenPrice, HighPrice, LowPrice, QuoteVolume string }
	if err := b.get(ctx, "/fapi/v1/ticker/24hr", nil, 40, true, &rows); err != nil {
		return nil, err
	}
	out := make(map[string]futuresDay, len(rows))
	for _, r := range rows {
		out[r.Symbol] = futuresDay{num(r.OpenPrice), num(r.HighPrice), num(r.LowPrice), num(r.QuoteVolume)}
	}
	return out, nil
}

// Candles is the newest limit bars of contract that opened at or before end
// (unix ms; 0 is now), oldest first, 1,000 a page. Weeks start on Monday and
// months on the 1st, both UTC, as on every chart here.
func (b *BinanceFutures) Candles(ctx context.Context, contract, interval string, limit int, end int64) ([]Candle, error) {
	const page = 1000
	if !validChartInterval(interval) {
		return nil, fmt.Errorf("unknown interval %q", interval)
	}
	var out []Candle
	for cursor := end; len(out) < limit; {
		want := min(limit-len(out), page)
		q := url.Values{"symbol": {contract}, "interval": {interval}, "limit": {strconv.Itoa(want)}}
		if cursor > 0 {
			q.Set("endTime", strconv.FormatInt(cursor, 10))
		}
		var rows [][]any
		if err := b.get(ctx, "/fapi/v1/klines", q, klineWeight(want), false, &rows); err != nil {
			return nil, err
		}
		bars := make([]Candle, 0, len(rows))
		for _, r := range rows {
			bar, ok := futuresBar(r, interval)
			if !ok || len(bars) > 0 && bar.T <= bars[len(bars)-1].T {
				return nil, fmt.Errorf("%w: malformed binance futures candle for %s", ErrUpstream, contract)
			}
			bars = append(bars, bar)
		}
		full := len(bars) >= want
		bars = slices.DeleteFunc(bars, func(x Candle) bool {
			return end > 0 && x.T*1000 > end || len(out) > 0 && x.T >= out[0].T
		})
		if len(bars) == 0 {
			break
		}
		out = append(bars, out...)
		if !full {
			break // the start of the contract's history
		}
		cursor = out[0].T*1000 - 1
	}
	if len(out) == 0 && end == 0 {
		return nil, fmt.Errorf("%w: no candles for %s %s", ErrUpstream, contract, interval)
	}
	return out[max(len(out)-limit, 0):], nil
}

func klineWeight(limit int) int {
	switch {
	case limit < 100:
		return 1
	case limit < 500:
		return 2
	case limit <= 1000:
		return 5
	}
	return 10
}

// futuresBar is one kline row: [openTime, "open", "high", "low", "close", "volume", closeTime, …].
func futuresBar(r []any, interval string) (Candle, bool) {
	if len(r) < 6 {
		return Candle{}, false
	}
	ms, ok := r[0].(float64)
	var v [5]float64
	for i := range v {
		s, str := r[i+1].(string)
		f, err := strconv.ParseFloat(s, 64)
		ok = ok && str && err == nil && finite(f) && (f > 0 || i == 4 && f == 0)
		v[i] = f
	}
	c := Candle{T: int64(ms) / 1000, O: v[0], H: v[1], L: v[2], C: v[3], V: v[4]}
	open := time.Unix(c.T, 0)
	return c, ok && ms > 0 && int64(ms)%1000 == 0 && c.H >= max(c.O, c.C) && c.L <= min(c.O, c.C) && chartPeriodStart(open, interval).Equal(open)
}

// FuturesFunding is one settled funding: longs pay shorts Rate of the
// position's value at Mark when it is positive.
type FuturesFunding struct {
	At   time.Time
	Rate float64
	Mark float64 // 0 where Binance recorded none
	// Special is a rate charged beside the regular one at the same time, for a stock's dividend.
	Special bool
}

// Funding is what contract settled from from through to, oldest first.
func (b *BinanceFutures) Funding(ctx context.Context, contract string, from, to time.Time) ([]FuturesFunding, error) {
	const page = 200 // more than that per request has a tighter limit
	var out []FuturesFunding
	for start := from.UnixMilli(); start <= to.UnixMilli(); {
		if len(out) >= 50*page {
			return nil, fmt.Errorf("funding history from %v to %v is too long", from, to)
		}
		var rows []struct {
			Symbol, FundingRate, MarkPrice, RateType string
			FundingTime                              int64
		}
		q := url.Values{"symbol": {contract}, "startTime": {strconv.FormatInt(start, 10)}, "endTime": {strconv.FormatInt(to.UnixMilli(), 10)}, "limit": {strconv.Itoa(page)}}
		if err := b.get(ctx, "/fapi/v1/fundingRate", q, 1, true, &rows); err != nil {
			return nil, err
		}
		last := start
		for _, r := range rows {
			rate, err := strconv.ParseFloat(r.FundingRate, 64)
			if err != nil || !finite(rate) || math.Abs(rate) > 1 || r.Symbol != contract || r.FundingTime < last {
				return nil, fmt.Errorf("%w: malformed binance futures funding for %s", ErrUpstream, contract)
			}
			last = r.FundingTime
			if r.FundingTime > to.UnixMilli() {
				continue
			}
			f := FuturesFunding{At: time.UnixMilli(r.FundingTime).UTC(), Rate: rate, Mark: num(r.MarkPrice), Special: strings.EqualFold(r.RateType, "special")}
			if !slices.Contains(out[max(len(out)-4, 0):], f) { // a page begins at the time the last one ended on
				out = append(out, f)
			}
		}
		if len(rows) < page || last == start {
			break
		}
		start = last // not last+1: a regular and a special rate share one time
	}
	return out, nil
}

// FuturesLevel is one price of an order book, and what is offered there in units of the contract's base.
type FuturesLevel struct{ Price, Qty float64 }

// FuturesBook is an order book, best prices first.
type FuturesBook struct {
	Bids, Asks []FuturesLevel
	At         time.Time
}

// Book is the best limit levels of contract's order book (at most 1,000), read now.
func (b *BinanceFutures) Book(ctx context.Context, contract string, limit int) (FuturesBook, error) {
	size, weight := 1000, 20
	for _, x := range [][2]int{{500, 10}, {100, 5}, {50, 2}, {20, 2}, {10, 2}, {5, 2}} {
		if limit <= x[0] {
			size, weight = x[0], x[1]
		}
	}
	var raw struct {
		T          int64 `json:"T"`
		Bids, Asks [][2]string
	}
	if err := b.get(ctx, "/fapi/v1/depth", url.Values{"symbol": {contract}, "limit": {strconv.Itoa(size)}}, weight, false, &raw); err != nil {
		return FuturesBook{}, err
	}
	out := FuturesBook{At: time.UnixMilli(raw.T).UTC()}
	side := func(rows [][2]string, better func(a, b float64) bool) (levels []FuturesLevel, ok bool) {
		for i, r := range rows {
			l := FuturesLevel{num(r[0]), num(r[1])}
			if !(l.Price > 0) || !(l.Qty > 0) || i > 0 && !better(levels[i-1].Price, l.Price) {
				return nil, false
			}
			levels = append(levels, l)
		}
		return levels[:min(len(levels), max(limit, 1))], true
	}
	var bids, asks bool
	out.Bids, bids = side(raw.Bids, func(a, b float64) bool { return a > b })
	out.Asks, asks = side(raw.Asks, func(a, b float64) bool { return a < b })
	if !bids || !asks || len(out.Bids) > 0 && len(out.Asks) > 0 && out.Bids[0].Price >= out.Asks[0].Price {
		return FuturesBook{}, fmt.Errorf("%w: malformed binance futures book for %s", ErrUpstream, contract)
	}
	return out, nil
}

type openInterest struct {
	qty float64
	at  time.Time
}

// OpenInterest is contract's open positions in units of its base, at most a minute old.
func (b *BinanceFutures) OpenInterest(ctx context.Context, contract string) (float64, error) {
	b.mu.Lock()
	last := b.interest[contract]
	b.mu.Unlock()
	if b.now().Sub(last.at) < derivativesTTL {
		return last.qty, nil
	}
	var row struct{ Symbol, OpenInterest string }
	if err := b.get(ctx, "/fapi/v1/openInterest", url.Values{"symbol": {contract}}, 1, false, &row); err != nil {
		return 0, err
	}
	qty, err := strconv.ParseFloat(row.OpenInterest, 64)
	if err != nil || !finite(qty) || qty < 0 || row.Symbol != contract {
		return 0, fmt.Errorf("%w: malformed binance futures open interest for %s", ErrUpstream, contract)
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if len(b.interest) > 1000 {
		clear(b.interest)
	}
	b.interest[contract] = openInterest{qty, b.now()}
	return qty, nil
}

// FuturesSession is a stretch of an underlying market's week as Binance's
// index follows it: PRE_MARKET, REGULAR, AFTER_MARKET, OVERNIGHT or
// NO_TRADING, when the index stands still and the mark follows the contract.
type FuturesSession struct {
	Start, End time.Time
	Type       string
}

// Schedule is the sessions of a week back and a week ahead, by underlying market
// (EQUITY for US stocks, KR_EQUITY, HK_EQUITY, CN_EQUITY, TW_EQUITY, COMMODITY, FX).
func (b *BinanceFutures) Schedule(ctx context.Context) (map[string][]FuturesSession, error) {
	return b.schedule.get(ctx, scheduleTTL, func() (map[string][]FuturesSession, error) {
		var raw struct {
			MarketSchedules map[string]struct {
				Sessions []struct {
					StartTime, EndTime int64
					Type               string
				}
			}
		}
		if err := b.get(ctx, "/fapi/v1/tradingSchedule", nil, 5, false, &raw); err != nil {
			return nil, err
		}
		out := make(map[string][]FuturesSession, len(raw.MarketSchedules))
		for market, m := range raw.MarketSchedules {
			for _, s := range m.Sessions {
				if s.EndTime <= s.StartTime || s.StartTime <= 0 {
					return nil, fmt.Errorf("%w: malformed binance futures trading schedule", ErrUpstream)
				}
				out[market] = append(out[market], FuturesSession{time.UnixMilli(s.StartTime).UTC(), time.UnixMilli(s.EndTime).UTC(), s.Type})
			}
		}
		return out, nil
	})
}

// SessionAt is the session of an underlying market at t, "" when the schedule does not cover it.
func SessionAt(schedule []FuturesSession, t time.Time) string {
	for _, s := range schedule {
		if !t.Before(s.Start) && t.Before(s.End) {
			return s.Type
		}
	}
	return ""
}
