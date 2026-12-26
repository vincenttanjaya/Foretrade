package market

import (
	"context"
	"errors"
	"sync"
	"time"
)

// SourceCheck is one price source asked once, straight, with no cache between.
type SourceCheck struct {
	Name  string
	For   string // what goes missing without it
	Extra bool   // the app does without it: another source covers it, or it is known to refuse some countries
	Err   error  // nil: it answered with usable data
}

// CheckSources asks each price source for one small thing and says which
// answered. yahooQuote reads one quote from Yahoo.
func (c *Client) CheckSources(ctx context.Context, yahooQuote func(context.Context) error) []SourceCheck {
	checks := []SourceCheck{{Name: "Binance", For: "crypto prices and charts"}, {Name: "Hyperliquid", For: "perpetuals on stocks and commodities, and funding"},
		{Name: "PopDEX", For: "PopDEX's perpetuals"}, {Name: "Yahoo Finance", For: "shares, currencies and their charts"}}
	ask := []func(context.Context) error{
		func(ctx context.Context) error { _, err := c.fetchCandles(ctx, "BTCUSDT", "1h", 1, 0); return err },
		func(ctx context.Context) error {
			m, err := c.fetchMeta(ctx, "")
			return some(len(m), err)
		},
		func(ctx context.Context) error {
			m, err := c.fetchPopdexTickers(ctx)
			return some(len(m), err)
		},
		yahooQuote,
	}
	if c.Futures != nil {
		checks = append(checks, SourceCheck{Name: "Binance futures", For: "the second price of stock perpetuals", Extra: true})
		ask = append(ask, func(ctx context.Context) error {
			m, _, err := c.Futures.Marks(ctx, 0)
			return some(len(m), err)
		})
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	var wg sync.WaitGroup
	for i := range ask {
		wg.Go(func() { checks[i].Err = ask[i](ctx) })
	}
	wg.Wait()
	return checks
}

func some(n int, err error) error {
	if err == nil && n == 0 {
		return errors.New("it answered with no prices")
	}
	return err
}
