package market

import (
	"context"
	"math"
	"strconv"
	"strings"
	"time"
)

// PerpMarket is one stock, fund or index perpetual on the exchange that lists
// it, with that exchange's own numbers. nil is a number it did not give.
type PerpMarket struct {
	AssetInfo
	On              string // PopdexVenue or BinanceFuturesVenue: AssetInfo.Venue is who prices the symbol here
	Contract        string
	Price           *float64
	Change24hPct    *float64
	Volume24hUsd    *float64
	OpenInterestUsd *float64 // Binance gives it one contract at a time (FuturesOpenInterest), so nil here
	FundingRate     *float64 // the rate one settlement charges, a fraction
	FundingHours    int      // between settlements
	NextFundingAt   *time.Time
}

// PerpMarkets is every stock, ETF and index perpetual on PopDEX and on
// Binance, PopDEX's first, from the reads Assets shares. failed holds the
// venues that could not be read: their contracts are listed all the same,
// without numbers, when they are known from before.
func (c *Client) PerpMarkets(ctx context.Context) (rows []PerpMarket, failed map[string]error) {
	failed = map[string]error{}
	book, err := c.popdexMarkets(ctx, assetsTTL)
	if err != nil {
		failed[PopdexVenue] = err
	}
	for _, a := range StockPerps {
		if a.QuoteFeed() {
			continue
		}
		m := PerpMarket{AssetInfo: a, On: PopdexVenue, Contract: PopdexName(a.Symbol) + "USDT", FundingHours: 1}
		t, ok := book.by[m.Contract]
		if !ok {
			if err != nil {
				rows = append(rows, m) // whether PopDEX lists it is for the caller to know
			}
			continue
		}
		m.Price, m.Volume24hUsd, m.FundingRate = positive(num(t.MarkPrice)), given(t.Turnover24h), given(t.FundingRate)
		m.Change24hPct = changePct(num(t.MarkPrice), num(t.OpenPrice24h))
		if oi := given(t.OpenInterest); oi != nil {
			m.OpenInterestUsd = finitePtr(*oi * num(t.MarkPrice))
		}
		rows = append(rows, m)
	}
	list := FuturesInstruments()
	if c.Futures == nil || len(list) == 0 {
		return rows, failed
	}
	marks, _, err := c.Futures.Marks(ctx, assetsTTL)
	if err != nil {
		failed[BinanceFuturesVenue] = err
	}
	now := time.Now()
	for _, f := range list {
		if !f.current(now) {
			continue
		}
		m := PerpMarket{AssetInfo: f.AssetInfo, On: BinanceFuturesVenue, Contract: f.Contract.Contract, FundingHours: max(f.Contract.FundingHours, 1)}
		if x, ok := marks[m.Contract]; ok {
			rate := x.FundingRate
			m.Price, m.FundingRate, m.Change24hPct = positive(x.Mark), &rate, changePct(x.Mark, x.Open24h)
			if x.Open24h > 0 { // the day's numbers were read
				volume := x.Volume24hUsd
				m.Volume24hUsd = &volume
			}
			if !x.NextFunding.IsZero() {
				next := x.NextFunding
				m.NextFundingAt = &next
			}
		}
		rows = append(rows, m)
	}
	return rows, failed
}

// Kind is what a perp is on, for a reader: "index", "etf" or "stock".
func (a AssetInfo) Kind() string {
	switch {
	case a.Class == Index:
		return "index"
	case strings.HasSuffix(a.Name, "ETF") || leveragedFund.MatchString(a.Name) || a.Listing != nil && strings.Contains(a.Listing.Underlying, "ETF"):
		return "etf"
	}
	return "stock"
}

// LastClose is the end of venue's last regular session at or before t; false without a verified calendar for it.
func LastClose(venue string, t time.Time) (time.Time, bool) {
	c := calendars[venue]
	if c == nil {
		return time.Time{}, false
	}
	local := t.In(c.loc)
	for d := range 16 {
		day := time.Date(local.Year(), local.Month(), local.Day()-d, 0, 0, 0, 0, c.loc)
		if !c.verified(day) {
			break
		}
		if s := c.sessionsOn(day); len(s) > 0 && !s[len(s)-1][1].After(t) {
			return s[len(s)-1][1].UTC(), true
		}
	}
	return time.Time{}, false
}

func positive(x float64) *float64 {
	if !(x > 0) || !finite(x) {
		return nil
	}
	return &x
}

func finitePtr(x float64) *float64 {
	if !finite(x) {
		return nil
	}
	return &x
}

// given is a number the exchange sent, nil for an empty or unreadable one, where num gives 0.
func given(s string) *float64 {
	x, err := strconv.ParseFloat(s, 64)
	if err != nil || !finite(x) {
		return nil
	}
	return &x
}

func changePct(price, before float64) *float64 {
	if !(price > 0) || !(before > 0) {
		return nil
	}
	return finitePtr(math.Round((price/before-1)*100_000) / 1000)
}
