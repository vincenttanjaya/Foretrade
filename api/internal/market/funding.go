package market

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"time"
)

// FundingRate is one hour's settled funding on Hyperliquid: longs pay shorts
// Rate (a fraction of the position's value) when it is positive.
type FundingRate struct {
	Hour time.Time // UTC, the top of the hour it was charged at
	Rate float64
}

// maxFundingHours is what one fundingHistory answer holds.
const maxFundingHours = 500

// FundingHistory is symbol's settled hourly funding from the hour from through
// the hour to, oldest first, read from its Hyperliquid perp: the xyz contract
// for a stock or index, Hyperliquid's own for a coin (a PopDEX perp: its
// contract there). listed is false, with no
// error, when no live perp is listed for it, so there is no rate to charge. An
// hour Hyperliquid has not published yet is simply absent. Each call weighs
// about 20 of Hyperliquid's 1,200 a minute, plus 1 per 20 rows.
func (c *Client) FundingHistory(ctx context.Context, symbol string, from, to time.Time) (rates []FundingRate, listed bool, err error) {
	info, _ := Lookup(symbol)
	switch info.Venue {
	case PopdexVenue:
		return c.PopdexFunding(ctx, info.Symbol, from, to)
	case BinanceFuturesVenue: // only the hours it settled at, every 4 or 8
		return c.futuresFunding(ctx, info, from, to)
	}
	if d, err := c.Derivatives(ctx, symbol); err != nil || d == nil {
		return nil, false, err
	}
	coin := info.Symbol
	if info.Perp() {
		coin = info.Pair
	}
	if hours := to.Sub(from).Hours(); hours < 0 || hours >= maxFundingHours {
		return nil, true, fmt.Errorf("funding history of %v hours", hours)
	}
	select {
	case c.historySlots <- struct{}{}:
	case <-ctx.Done():
		return nil, true, ctx.Err()
	}
	defer func() { <-c.historySlots }()
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	// Rows are stamped within a second or so after the hour they settle.
	body, err := json.Marshal(map[string]any{"type": "fundingHistory", "coin": coin,
		"startTime": from.UnixMilli(), "endTime": to.Add(time.Minute).UnixMilli()})
	if err != nil {
		return nil, true, err
	}
	var rows []struct {
		Coin        string `json:"coin"`
		FundingRate string `json:"fundingRate"`
		Time        int64  `json:"time"`
	}
	if err := c.info(ctx, string(body), &rows); err != nil {
		return nil, true, err
	}
	for _, r := range rows {
		rate, err := strconv.ParseFloat(r.FundingRate, 64)
		if err != nil || !finite(rate) || rate < -1 || rate > 1 || r.Coin != coin || r.Time <= 0 {
			return nil, true, fmt.Errorf("%w: malformed hyperliquid funding history for %s", ErrUpstream, coin)
		}
		rates = append(rates, FundingRate{Hour: time.UnixMilli(r.Time).UTC().Truncate(time.Hour), Rate: rate})
	}
	slices.SortFunc(rates, func(a, b FundingRate) int { return cmp.Compare(a.Hour.Unix(), b.Hour.Unix()) })
	return rates, true, nil
}
