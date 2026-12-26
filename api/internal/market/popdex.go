package market

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
)

// PopDEX (popdex.xyz) lists perpetuals on US stocks, ETFs and three indices
// that have no row on the xyz dex here: they trade at its marks. Only its public
// market data is read, without a key; nothing here signs in or sends an order.
// Its limit is 1,200 weight a minute per address: the tickers cost 4 every
// assetsTTL (24 a minute), a candle page 2, a funding read 10.
//
// While a stock's market is closed (weekends and holidays; US stocks trade
// around the clock from Sunday to Friday evening) PopDEX keeps the mark within
// 5% of the last price before the close.

// PopdexVenue is AssetInfo.Venue of a PopDEX perp, whose Pair is "popdex:" and its contract.
const (
	PopdexVenue  = "popdex"
	popdexPrefix = PopdexVenue + ":"
)

// popdexNames are the symbols PopDEX calls something else.
var popdexNames = map[string]string{"SP500": "US500", "SMSN": "SAMSUNG", "SKHX": "SKHYNIX"}

// PopdexName is PopDEX's name for symbol, its contract without the "USDT". It
// says nothing about whether PopDEX lists one.
func PopdexName(symbol string) string { return cmp.Or(popdexNames[symbol], symbol) }

// PopdexPerps are appended to Universe after the xyz perps, in this order:
// every stock, ETF and index PopDEX listed on 2026-12-24 that had no row yet.
// Oil and metals are left out: no session calendar here covers their markets.
var PopdexPerps = []AssetInfo{
	popdexUS("AVGO", "Broadcom", "Nasdaq: AVGO common share"),
	popdexUS("LLY", "Eli Lilly", "NYSE: LLY common share"),
	popdexUS("JPM", "JPMorgan Chase", "NYSE: JPM common share"),
	popdexUS("V", "Visa", "NYSE: V Class A common share"),
	popdexUS("WMT", "Walmart", "Nasdaq: WMT common share"),
	popdexUS("XOM", "ExxonMobil", "NYSE: XOM common share"),
	popdexUS("UNH", "UnitedHealth Group", "NYSE: UNH common share"),
	popdexUS("PFE", "Pfizer", "NYSE: PFE common share"),
	popdexUS("MRNA", "Moderna", "Nasdaq: MRNA common share"),
	popdexUS("GME", "GameStop", "NYSE: GME Class A common share"),
	popdexUS("QCOM", "Qualcomm", "Nasdaq: QCOM common share"),
	popdexUS("AMAT", "Applied Materials", "Nasdaq: AMAT common share"),
	popdexUS("MRVL", "Marvell Technology", "Nasdaq: MRVL common share"),
	popdexUS("SMCI", "Super Micro Computer", "Nasdaq: SMCI common share"),
	popdexUS("LITE", "Lumentum", "Nasdaq: LITE common share"),
	popdexUS("AAOI", "Applied Optoelectronics", "Nasdaq: AAOI common share"),
	popdexUS("BE", "Bloom Energy", "NYSE: BE Class A common share"),
	popdexUS("NBIS", "Nebius Group", "Nasdaq: NBIS Class A ordinary share"),
	popdexUS("CBRS", "Cerebras Systems", "Nasdaq: CBRS Class A common share, listed 2026-05-14"),
	popdexUS("ANT", "Anthropic", "Nasdaq: ANT Class A common share, listed 2026-11-19"),
	// No Yahoo ticker: SPCX was another fund's until 2026, and that history must not read as SpaceX's.
	{"SPCX", "popdex:SPCXUSDT", "SpaceX", Stock, PopdexVenue, &Listing{"us", NYSE, "Nasdaq: SPCX Class A common share, listed 2026-06-12", "USD", ""}},
	popdexUS("QQQ", "Invesco QQQ ETF", "Nasdaq: QQQ, the Nasdaq-100 ETF"),
	popdexUS("TQQQ", "ProShares UltraPro QQQ (3x)", "Nasdaq: TQQQ, three times the Nasdaq-100's daily move"),
	popdexUS("SQQQ", "ProShares UltraPro Short QQQ (-3x)", "Nasdaq: SQQQ, minus three times the Nasdaq-100's daily move"),
	popdexUS("SOXL", "Direxion Semiconductor Bull 3X", "NYSE Arca: SOXL, three times a US chip index's daily move"),
	popdexUS("SOXS", "Direxion Semiconductor Bear 3X", "NYSE Arca: SOXS, minus three times a US chip index's daily move"),
	popdexUS("DRAM", "Roundhill Memory ETF", "Cboe: DRAM, an ETF of memory chip makers"),
	popdexUS("SNXX", "Tradr 2X Long SNDK (2x)", "Cboe: SNXX, twice SanDisk's daily move"),
	popdexUS("KORU", "Direxion South Korea Bull 3X", "NYSE Arca: KORU, three times a South Korea index's daily move"),
	{"TECH100", "popdex:TECH100USDT", "US Tech 100 (perp)", Index, PopdexVenue, &Listing{"us", NYSE, "US technology 100 index level (USD)", "USD", "^NDX"}},
	// The mark is the index level taken as dollars: no yen or won is converted, so a converted Yahoo history would mislead.
	{"JP225", "popdex:JP225USDT", "Japan 225 (perp)", Index, PopdexVenue, &Listing{"asia", TSE, "Japan 225 index level, one dollar a point", "USD", ""}},
	{"KR200", "popdex:KR200USDT", "Korea 200 (perp)", Index, PopdexVenue, &Listing{"asia", KRX, "Korea 200 index level, one dollar a point", "USD", ""}},
}

func popdexUS(symbol, name, underlying string) AssetInfo {
	return AssetInfo{symbol, popdexPrefix + symbol + "USDT", name, Stock, PopdexVenue, &Listing{"us", NYSE, underlying, "USD", symbol}}
}

type popdexTicker struct {
	Symbol, Status                                                 string
	MarkPrice, IndexPrice, OpenPrice24h, HighPrice24h, LowPrice24h string
	Turnover24h, FundingRate, OpenInterest                         string
}

// popdexBook is every trading, priced contract by name ("AVGOUSDT") and when
// it was read, or the error reading them: both are cached, as in dexBook.
type popdexBook struct {
	by  map[string]popdexTicker
	at  time.Time
	err error
}

func (c *Client) popdexMarkets(ctx context.Context, ttl time.Duration) (popdexBook, error) {
	book, err := c.popdex.get(ctx, ttl, func() (popdexBook, error) {
		by, err := c.fetchPopdexTickers(ctx)
		if errors.Is(err, context.Canceled) {
			return popdexBook{}, err // the caller gave up: not worth caching
		}
		return popdexBook{by, time.Now().UTC(), err}, nil
	})
	return book, cmp.Or(err, book.err)
}

func (c *Client) fetchPopdexTickers(ctx context.Context) (map[string]popdexTicker, error) {
	const page = 100 // its maximum
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	by, cursor := map[string]popdexTicker{}, "0"
	for range 10 {
		var rows []popdexTicker
		next, err := c.popdexGet(ctx, "tickers", url.Values{"category": {"Futures"}, "limit": {strconv.Itoa(page)}, "cursor": {cursor}}, &rows)
		if err != nil {
			return nil, err
		}
		for _, t := range rows {
			if t.Status == "Trading" && num(t.MarkPrice) > 0 {
				by[t.Symbol] = t
			}
		}
		if len(rows) < page || next == "" || next == cursor {
			break
		}
		cursor = next
	}
	return by, nil
}

// ctx is the ticker in the shape of a Hyperliquid market's numbers.
func (t popdexTicker) ctx() perpCtx {
	premium := 0.0
	if index := num(t.IndexPrice); index > 0 {
		premium = num(t.MarkPrice)/index - 1
	}
	return perpCtx{Funding: t.FundingRate, OpenInterest: t.OpenInterest, Premium: strconv.FormatFloat(premium, 'f', -1, 64),
		MarkPx: t.MarkPrice, PrevDayPx: t.OpenPrice24h, DayNtlVlm: t.Turnover24h}
}

// popdexQuotes is the PopDEX rows of Assets, nil when PopDEX fails.
func (c *Client) popdexQuotes(ctx context.Context, fresh bool) map[string]Asset {
	ttl := assetsTTL
	if fresh {
		ttl = 0
	}
	book, err := c.popdexMarkets(ctx, ttl)
	if err != nil {
		slog.Warn("market: PopDEX perps dropped, popdex failed", "err", err)
		return nil
	}
	out := map[string]Asset{}
	for _, a := range PopdexPerps {
		t, ok := book.by[strings.TrimPrefix(a.Pair, popdexPrefix)]
		if !ok {
			continue
		}
		as, ok := perpAsset(a, t.ctx())
		if !ok {
			continue
		}
		if hi, lo := num(t.HighPrice24h), num(t.LowPrice24h); lo > 0 && hi >= lo {
			as.High24h, as.Low24h, as.Range24hSource = max(hi, as.Price), min(lo, as.Price), "ticker"
		}
		out[a.Symbol] = as
	}
	return out
}

var popdexIntervals = map[string]string{"15m": "15m", "1h": "1H", "4h": "4H", "1d": "1Dutc"}

// fetchPopdexCandles reads the newest limit bars of contract that opened at or
// before endTime (unix ms; 0 = now), 1,000 a page, oldest first.
func (c *Client) fetchPopdexCandles(ctx context.Context, contract, interval string, limit int, endTime int64) ([]Candle, error) {
	const page = 1000 // its maximum
	bar := BarSeconds(interval)
	if popdexIntervals[interval] == "" {
		return nil, fmt.Errorf("unknown interval %q", interval)
	}
	var out []Candle
	for end := endTime; len(out) < limit; {
		q := url.Values{"category": {"Futures"}, "symbol": {contract}, "interval": {popdexIntervals[interval]}, "limit": {strconv.Itoa(min(limit-len(out), page))}}
		if end > 0 && end < time.Now().UnixMilli() { // a time to come is refused
			q.Set("endTime", strconv.FormatInt(end, 10))
		}
		var rows [][]string
		if _, err := c.popdexGet(ctx, "candles", q, &rows); err != nil {
			return nil, err
		}
		bars := make([]Candle, 0, len(rows))
		for _, r := range rows {
			if len(r) < 6 {
				return nil, fmt.Errorf("%w: malformed popdex candle", ErrUpstream)
			}
			ms, err := strconv.ParseInt(r[0], 10, 64)
			var v [5]float64
			for i := range v {
				f, e := strconv.ParseFloat(r[i+1], 64)
				if e != nil || !finite(f) || f < 0 || i < 4 && f == 0 {
					err = cmp.Or(err, fmt.Errorf("value %d", i))
				}
				v[i] = f
			}
			b := Candle{T: ms / 1000, O: v[0], H: v[1], L: v[2], C: v[3], V: v[4]}
			if err != nil || ms <= 0 || ms%(bar*1000) != 0 || b.H < max(b.O, b.C) || b.L > min(b.O, b.C) || len(bars) > 0 && b.T <= bars[len(bars)-1].T {
				return nil, fmt.Errorf("%w: malformed popdex candle for %s", ErrUpstream, contract)
			}
			bars = append(bars, b)
		}
		short := len(bars) < min(limit-len(out), page)
		bars = slices.DeleteFunc(bars, func(b Candle) bool { return endTime > 0 && b.T*1000 > endTime || len(out) > 0 && b.T >= out[0].T })
		if len(bars) == 0 {
			break
		}
		out = append(bars, out...)
		if short {
			break // the start of the contract's history
		}
		end = out[0].T*1000 - 1
	}
	if len(out) == 0 && endTime == 0 {
		return nil, fmt.Errorf("%w: no candles for %s %s", ErrUpstream, contract, interval)
	}
	return out, nil
}

// PopdexFunding is FundingHistory on PopDEX's own contract for symbol, whichever
// venue prices it here. listed is false when PopDEX trades none.
func (c *Client) PopdexFunding(ctx context.Context, symbol string, from, to time.Time) (rates []FundingRate, listed bool, err error) {
	book, err := c.popdexMarkets(ctx, assetsTTL)
	if err != nil {
		return nil, false, err
	}
	contract := PopdexName(symbol) + "USDT"
	if _, ok := book.by[contract]; !ok {
		return nil, false, nil
	}
	if hours := to.Sub(from).Hours(); hours < 0 || hours >= maxFundingHours {
		return nil, true, fmt.Errorf("funding history of %v hours", hours)
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	var rows []struct{ Symbol, FundingRate, FundingRateTimestamp string }
	if _, err := c.popdexGet(ctx, "history/funding-rate", url.Values{"symbol": {contract}, "limit": {"1000"}, "startTime": {strconv.FormatInt(from.UnixMilli(), 10)},
		"endTime": {strconv.FormatInt(min(to.Add(time.Minute).UnixMilli(), time.Now().UnixMilli()), 10)}}, &rows); err != nil {
		return nil, true, err
	}
	for _, r := range rows {
		ms, err := strconv.ParseInt(r.FundingRateTimestamp, 10, 64)
		rate, err2 := strconv.ParseFloat(r.FundingRate, 64)
		if cmp.Or(err, err2) != nil || !finite(rate) || rate < -1 || rate > 1 || ms <= 0 || r.Symbol != contract {
			return nil, true, fmt.Errorf("%w: malformed popdex funding history for %s", ErrUpstream, contract)
		}
		rates = append(rates, FundingRate{Hour: time.UnixMilli(ms).UTC().Truncate(time.Hour), Rate: rate})
	}
	slices.SortFunc(rates, func(a, b FundingRate) int { return cmp.Compare(a.Hour.Unix(), b.Hour.Unix()) })
	return rates, true, nil
}

// popdexDerivatives is PopDEX's own context for symbol, nil when it trades no contract for it.
func (c *Client) popdexDerivatives(ctx context.Context, symbol string) (*Derivatives, error) {
	book, err := c.popdexMarkets(ctx, assetsTTL)
	if err != nil {
		return nil, err
	}
	if t, ok := book.by[PopdexName(symbol)+"USDT"]; ok {
		if d, ok := derivativesOf(symbol, "PopDEX", t.ctx(), book.at); ok {
			return &d, nil
		}
	}
	return nil, nil
}

// popdexGet reads one public market-data path and decodes its "data" into out.
func (c *Client) popdexGet(ctx context.Context, path string, q url.Values, out any) (cursor string, err error) {
	cursor, _, err = c.popdexRead(ctx, "market/"+path, q, out)
	return cursor, err
}

// popdexError is a request PopDEX answered with a refusal.
type popdexError struct {
	status    int
	code, msg string        // of a 200 answer's body
	retry     time.Duration // the Retry-After header
}

func (e *popdexError) Error() string {
	if e.status != http.StatusOK {
		return fmt.Sprintf("status %d", e.status)
	}
	return fmt.Sprintf("code %s %s", e.code, e.msg)
}

// popdexRead reads one public path below /api/v1/ and decodes its "data" into
// out. at is the chain's time, zero where the answer states none. Errors name
// the path's last part only: an account's address stays out of the log.
func (c *Client) popdexRead(ctx context.Context, path string, q url.Values, out any) (cursor string, at time.Time, err error) {
	name := path
	if parts := strings.SplitN(path, "/", 3); parts[0] == "account" {
		name = "account " + parts[len(parts)-1]
	} else {
		name = strings.TrimPrefix(path, "market/")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, cmp.Or(c.PopdexBase, "https://api.popdex.xyz")+"/api/v1/"+path+"?"+q.Encode(), nil)
	if err != nil {
		return "", at, err
	}
	resp, err := c.http.Do(req)
	if errors.Is(err, context.Canceled) {
		return "", at, err // the caller gave up; PopDEX did not fail
	}
	if err != nil {
		if e := (*url.Error)(nil); errors.As(err, &e) {
			err = e.Err // without the URL
		}
		return "", at, fmt.Errorf("%w: popdex: %s: %w", ErrUpstream, name, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		seconds, _ := strconv.Atoi(resp.Header.Get("Retry-After"))
		return "", at, fmt.Errorf("%w: popdex: %s: %w", ErrUpstream, name,
			&popdexError{status: resp.StatusCode, retry: time.Duration(min(max(seconds, 0), 900)) * time.Second})
	}
	var answer struct {
		Code, Msg, Cursor, BlockTime string
		Data                         json.RawMessage
	}
	err = json.NewDecoder(io.LimitReader(resp.Body, 8<<20)).Decode(&answer)
	if err == nil && answer.Code != "200" {
		if strings.Contains(answer.Msg, "0x") {
			answer.Msg = "" // it may repeat the address
		}
		err = &popdexError{status: http.StatusOK, code: answer.Code, msg: answer.Msg}
	}
	if err == nil {
		err = json.Unmarshal(answer.Data, out)
	}
	if err != nil {
		return "", at, fmt.Errorf("%w: popdex: %s: %w", ErrUpstream, name, err)
	}
	if ms, err := strconv.ParseInt(answer.BlockTime, 10, 64); err == nil && ms > 0 {
		at = time.UnixMilli(ms).UTC()
	}
	return answer.Cursor, at, nil
}
