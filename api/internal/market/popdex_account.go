package market

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

// PopDEX's account data is on a public chain: its REST API answers for any
// wallet address, without a key or a sign-in. Nothing here can trade.

var (
	// ErrPopdexNoAccount: PopDEX knows no account at this address.
	ErrPopdexNoAccount = errors.New("popdex: no account at this address")
	// ErrPopdexBusy: the read was not sent, so that the market data keeps its share of the limit.
	ErrPopdexBusy = fmt.Errorf("%w: popdex: account reads are over their share of the rate limit", ErrUpstream)
)

// Account reads may use this much of PopDEX's 1,200 weight a minute, and
// history pages (weight 20) stop earlier, so the state of a position never
// waits for a backfill.
// ponytail: counted per process; two servers behind one address do not know of each other.
const (
	popdexAccountWeight = 500
	popdexHistoryWeight = 380
	popdexHistoryPage   = 20 // the weight of a history page
)

// popdexBudget counts the weight of account reads in the current minute.
type popdexBudget struct {
	mu     sync.Mutex
	minute time.Time
	used   int
	paused time.Time // told to stop (429) until then
}

func (b *popdexBudget) take(weight int, now time.Time) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	if m := now.Truncate(time.Minute); !m.Equal(b.minute) {
		b.minute, b.used = m, 0
	}
	limit := popdexAccountWeight
	if weight >= popdexHistoryPage {
		limit = popdexHistoryWeight
	}
	if now.Before(b.paused) || b.used+weight > limit {
		return false
	}
	b.used += weight
	return true
}

func (b *popdexBudget) pause(until time.Time) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if until.After(b.paused) {
		b.paused = until
	}
}

// PopdexAccount reads one public account path of wallet ("positions",
// "trade/fills") and decodes its "data" into out. weight is the path's on
// PopDEX's rate-limit page. cursor is the next page's, at the chain's time.
func (c *Client) PopdexAccount(ctx context.Context, wallet, path string, q url.Values, weight int, out any) (cursor string, at time.Time, err error) {
	if !c.popdexAccounts.take(weight, time.Now()) {
		return "", at, ErrPopdexBusy
	}
	cursor, at, err = c.popdexRead(ctx, "account/"+url.PathEscape(wallet)+"/"+path, q, out)
	var refused *popdexError
	if errors.As(err, &refused) {
		switch {
		case refused.code == "11100" || refused.code == "60003":
			return "", at, ErrPopdexNoAccount
		case refused.status == http.StatusTooManyRequests || refused.code == "50009":
			c.popdexAccounts.pause(time.Now().Add(max(refused.retry, time.Minute)))
		}
	}
	return cursor, at, err
}

// PopdexContract is a PopDEX contract's mark and hourly funding rate (a
// fraction; longs pay when positive). ok is false when it lists no such contract.
func (c *Client) PopdexContract(ctx context.Context, contract string) (mark, rate float64, ok bool, err error) {
	book, err := c.popdexMarkets(ctx, assetsTTL)
	if err != nil {
		return 0, 0, false, err
	}
	t, ok := book.by[contract]
	return num(t.MarkPrice), num(t.FundingRate), ok, nil
}

// popdexSymbols are Foretrade's symbols by PopDEX's name for them, perps only.
var popdexSymbols = sync.OnceValue(func() map[string]string {
	by := map[string]string{}
	for _, a := range Universe {
		if !a.QuoteFeed() {
			by[PopdexName(a.Symbol)] = a.Symbol
		}
	}
	return by
})

// PopdexSymbol is Foretrade's symbol for a PopDEX contract ("SAMSUNGUSDT" is
// SMSN), "" when Foretrade has none.
func PopdexSymbol(contract string) string {
	for _, quote := range []string{"USDT", "USDC"} {
		if name, ok := strings.CutSuffix(contract, quote); ok {
			return popdexSymbols()[name]
		}
	}
	return ""
}
