package markettest

import (
	"encoding/json"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// The fake's fapi: Binance's USDⓈ-M futures market data, with the fields,
// types and rules of Binance's own documentation (its SDKs, December 2026).
// Pairs are "binance-futures:" and the contract for SetPrice, Down, Delist,
// SetFunding and SetRetention; Down("binance-futures") fails them all with 500
// and FuturesAnswer answers any status.

const futuresPrefix = "binance-futures:"

// futuresRow is one exchangeInfo row.
type futuresRow struct {
	contract, base, quote, kind, underlying, status string
	price                                           float64
	hours                                           int // 0: not in fundingInfo, so 8
}

var futuresRows = []futuresRow{
	{"BTCUSDT", "BTC", "USDT", "PERPETUAL", "COIN", "TRADING", 100_020, 0},
	{"BTCUSDT_270326", "BTC", "USDT", "CURRENT_QUARTER", "COIN", "TRADING", 101_000, 0},
	{"SPXUSDT", "SPX", "USDT", "PERPETUAL", "COIN", "TRADING", 0.62, 4}, // a memecoin, not the index
	{"NVDAUSDT", "NVDA", "USDT", "TRADIFI_PERPETUAL", "EQUITY", "TRADING", 235.4, 0},
	{"NVDAUSDC", "NVDA", "USDC", "TRADIFI_PERPETUAL", "EQUITY", "TRADING", 235.4, 0},
	{"AAPLUSDT", "AAPL", "USDT", "TRADIFI_PERPETUAL", "EQUITY", "TRADING", 332.3, 0},
	{"AVGOUSDT", "AVGO", "USDT", "TRADIFI_PERPETUAL", "EQUITY", "TRADING", 397.2, 0},
	{"SKHYNIXUSDT", "SKHYNIX", "USDT", "TRADIFI_PERPETUAL", "KR_EQUITY", "TRADING", 1327, 4},
	{"SAMSUNGUSDT", "SAMSUNG", "USDT", "TRADIFI_PERPETUAL", "KR_EQUITY", "TRADING", 91.2, 4}, // not the price of SMSN here: refused
	{"GIGADEVUSDT", "GIGADEV", "USDT", "TRADIFI_PERPETUAL", "HK_EQUITY", "TRADING", 34.1, 4},
	{"HK0700USDT", "HK0700", "USDT", "TRADIFI_PERPETUAL", "HK_EQUITY", "TRADING", 612, 4},
	{"TSMCUSDT", "TSMC", "USDT", "TRADIFI_PERPETUAL", "TW_EQUITY", "TRADING", 61.5, 0},
	{"XAUUSDT", "XAU", "USDT", "TRADIFI_PERPETUAL", "COMMODITY", "TRADING", 4400, 4},
	{"OPENAIUSDT", "OPENAI", "USDT", "TRADIFI_PERPETUAL", "PREMARKET", "TRADING", 900, 0},
	{"KOUSDT", "KO", "USDT", "TRADIFI_PERPETUAL", "EQUITY", "TRADING", 71.2, 0},
	{"SPYUSDT", "SPY", "USDT", "TRADIFI_PERPETUAL", "EQUITY", "TRADING", 771.5, 0},
	{"STXXUSDT", "STXX", "USDT", "TRADIFI_PERPETUAL", "EQUITY", "TRADING", 412, 0},
	{"LYTEUSDT", "LYTE", "USDT", "TRADIFI_PERPETUAL", "EQUITY", "TRADING", 18.4, 0}, // a company nothing here confirms
	{"KLACUSDT", "KLAC", "USDT", "TRADIFI_PERPETUAL", "EQUITY", "SETTLING", 1500, 0},
}

func init() {
	for _, r := range futuresRows {
		base[futuresPrefix+r.contract] = r.price
	}
}

// FuturesAnswer makes every fapi request answer code (451 for a location
// Binance does not serve, 429 or 418 to slow down) with retryAfter in the
// Retry-After header when it is not "", until called with 0.
func (b *Binance) FuturesAnswer(code int, retryAfter string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.futuresCode, b.futuresRetry = code, retryAfter
}

func (b *Binance) serveFutures(w http.ResponseWriter, r *http.Request) {
	q, what := r.URL.Query(), r.URL.Path[strings.LastIndex(r.URL.Path, "/")+1:]
	contract := q.Get("symbol")
	pair := futuresPrefix + contract
	b.mu.Lock()
	b.requests["futures"]++
	b.requests["futures:"+what]++
	code, retry := b.futuresCode, b.futuresRetry
	b.mu.Unlock()
	refuse := func(status, code int, msg string) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		json.NewEncoder(w).Encode(map[string]any{"code": code, "msg": msg})
	}
	if code != 0 {
		if retry != "" {
			w.Header().Set("Retry-After", retry)
		}
		refuse(code, 0, "Service unavailable from a restricted location according to 'b. Eligibility' in the terms.")
		return
	}
	if b.isDown("binance-futures") || b.isDown(pair) {
		http.Error(w, "down", http.StatusInternalServerError)
		return
	}
	var row *futuresRow
	for i := range futuresRows {
		if futuresRows[i].contract == contract {
			row = &futuresRows[i]
		}
	}
	if row == nil && contract != "" {
		refuse(400, -1121, "Invalid symbol.")
		return
	}
	limit, _ := strconv.Atoi(q.Get("limit"))
	ms := func(key string, or int64) int64 {
		if v, err := strconv.ParseInt(q.Get(key), 10, 64); err == nil {
			return v
		}
		return or
	}
	now := time.Now()
	var answer any
	switch what {
	case "exchangeInfo":
		symbols := []map[string]any{}
		for _, x := range futuresRows {
			status := x.status
			if b.gone(futuresPrefix + x.contract) {
				continue
			}
			symbols = append(symbols, map[string]any{"symbol": x.contract, "pair": x.base + x.quote, "contractType": x.kind, "deliveryDate": 4133404800000, "onboardDate": 1767600000000,
				"status": status, "maintMarginPercent": "2.5000", "requiredMarginPercent": "5.0000", "baseAsset": x.base, "quoteAsset": x.quote, "marginAsset": x.quote,
				"pricePrecision": 5, "quantityPrecision": 2, "baseAssetPrecision": 8, "quotePrecision": 8, "underlyingType": x.underlying, "underlyingSubType": []string{"TRADFI"},
				"triggerProtect": "0.0500", "liquidationFee": "0.012500", "marketTakeBound": "0.05",
				"filters": []map[string]any{
					{"filterType": "PRICE_FILTER", "minPrice": "0.01", "maxPrice": "100000", "tickSize": "0.01"},
					{"filterType": "LOT_SIZE", "stepSize": "0.01", "maxQty": "1000000", "minQty": "0.01"},
					{"filterType": "MARKET_LOT_SIZE", "stepSize": "0.01", "maxQty": "2000", "minQty": "0.01"},
					{"filterType": "MAX_NUM_ORDERS", "limit": 200},
					{"filterType": "MIN_NOTIONAL", "notional": "5"},
					{"filterType": "PERCENT_PRICE", "multiplierUp": "1.0500", "multiplierDown": "0.9500", "multiplierDecimal": "4"}},
				"orderTypes": []string{"LIMIT", "MARKET"}, "timeInForce": []string{"GTC", "IOC", "FOK", "GTX"}})
		}
		answer = map[string]any{"timezone": "UTC", "serverTime": now.UnixMilli(), "exchangeFilters": []any{}, "symbols": symbols,
			"rateLimits": []map[string]any{{"rateLimitType": "REQUEST_WEIGHT", "interval": "MINUTE", "intervalNum": 1, "limit": 2400}}}
	case "fundingInfo":
		rows := []map[string]any{}
		for _, x := range futuresRows {
			if x.hours > 0 {
				rows = append(rows, map[string]any{"symbol": x.contract, "adjustedFundingRateCap": "0.02000000", "adjustedFundingRateFloor": "-0.02000000",
					"fundingIntervalHours": x.hours, "disclaimer": false, "updateTime": nil})
			}
		}
		answer = rows
	case "premiumIndex":
		rows := []map[string]any{}
		for _, x := range futuresRows {
			p := futuresPrefix + x.contract
			if b.isDown(p) || b.gone(p) {
				continue
			}
			mark := b.last(p)
			rows = append(rows, map[string]any{"symbol": x.contract, "markPrice": num(mark), "indexPrice": num(mark / 1.001), "estimatedSettlePrice": num(mark),
				"lastFundingRate": "0.00012000", "interestRate": "0.00000000", "nextFundingTime": now.Truncate(8 * time.Hour).Add(8 * time.Hour).UnixMilli(), "time": now.UnixMilli()})
		}
		answer = rows
	case "24hr":
		rows := []map[string]any{}
		for _, x := range futuresRows {
			p := x.price
			rows = append(rows, map[string]any{"symbol": x.contract, "priceChange": num(p * 0.02), "priceChangePercent": "2.041", "weightedAvgPrice": num(p), "lastPrice": num(p), "lastQty": "1.0",
				"openPrice": num(p * 0.98), "highPrice": num(p * 1.02), "lowPrice": num(p * 0.97), "volume": "8900", "quoteVolume": "2100000", "openTime": now.Add(-24 * time.Hour).UnixMilli(),
				"closeTime": now.UnixMilli(), "firstId": 1, "lastId": 900, "count": 900})
		}
		answer = rows
	case "klines":
		interval := q.Get("interval")
		if _, ok := seconds[interval]; !ok && interval != "1w" && interval != "1M" {
			refuse(400, -1120, "Invalid interval.")
			return
		}
		if limit < 1 || limit > 1500 {
			refuse(400, -1130, "Data sent for parameter 'limit' is not valid.")
			return
		}
		answer = b.futuresKlines(pair, interval, limit, ms("endTime", math.MaxInt64))
	case "fundingRate":
		if limit < 1 || limit > 1000 {
			refuse(400, -1130, "Data sent for parameter 'limit' is not valid.")
			return
		}
		if b.isDown("funding") {
			http.Error(w, "down", http.StatusInternalServerError)
			return
		}
		b.mu.Lock()
		rate := b.funding[pair]
		b.mu.Unlock()
		hours := int64(8)
		if row != nil && row.hours > 0 {
			hours = int64(row.hours)
		}
		rows := []map[string]any{}
		start, end := ms("startTime", 0), min(ms("endTime", now.UnixMilli()), now.UnixMilli())
		for h := time.UnixMilli(start).Truncate(time.Hour); h.UnixMilli() <= end && len(rows) < limit; h = h.Add(time.Hour) { // oldest first
			at := h.UnixMilli() + 1 // stamped just after the hour
			if h.Unix()/3600%hours != 0 || at < start || at > end {
				continue
			}
			x, ok := 0.0001, true
			if rate != nil {
				x, ok = rate(h.UTC())
			}
			if ok {
				rows = append(rows, map[string]any{"symbol": contract, "fundingRate": num(x), "fundingTime": at, "markPrice": num(b.last(pair)), "rateType": "Regular"})
			}
		}
		answer = rows
	case "openInterest":
		answer = map[string]any{"symbol": contract, "openInterest": "4000", "time": now.UnixMilli()}
	case "depth":
		if limit != 5 && limit != 10 && limit != 20 && limit != 50 && limit != 100 && limit != 500 && limit != 1000 {
			refuse(400, -4021, "Invalid depth limit.")
			return
		}
		p := b.last(pair)
		bids, asks := [][2]string{}, [][2]string{}
		for i := range limit {
			off := p * 0.0001 * float64(i+1)
			bids, asks = append(bids, [2]string{num(p - off), "2.5"}), append(asks, [2]string{num(p + off), "2.5"})
		}
		answer = map[string]any{"lastUpdateId": 1027024, "E": now.UnixMilli(), "T": now.UnixMilli(), "bids": bids, "asks": asks}
	case "tradingSchedule":
		day := now.UTC().Truncate(24 * time.Hour)
		session := func(from, to int, kind string) map[string]any {
			return map[string]any{"startTime": day.Add(time.Duration(from) * time.Hour).UnixMilli(), "endTime": day.Add(time.Duration(to) * time.Hour).UnixMilli(), "type": kind}
		}
		answer = map[string]any{"updateTime": now.UnixMilli(), "marketSchedules": map[string]any{
			"EQUITY":    map[string]any{"sessions": []any{session(0, 8, "OVERNIGHT"), session(8, 14, "PRE_MARKET"), session(14, 21, "REGULAR"), session(21, 24, "AFTER_MARKET")}},
			"KR_EQUITY": map[string]any{"sessions": []any{session(0, 6, "REGULAR"), session(6, 24, "NO_TRADING")}}}}
	default:
		http.NotFound(w, r)
		return
	}
	w.Header().Set("X-MBX-USED-WEIGHT-1M", "50")
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(answer)
}

func (b *Binance) gone(pair string) bool { b.mu.Lock(); defer b.mu.Unlock(); return b.delisted[pair] }

func (b *Binance) futuresKlines(pair, interval string, limit int, end int64) [][]any {
	b.mu.Lock()
	retained, ok := b.retention[pair]
	b.mu.Unlock()
	if !ok {
		retained = map[string]int{"1d": 200, "1w": 29, "1M": 7}[interval]
		if retained == 0 {
			retained = history
		}
	}
	open := func(k int) time.Time {
		switch interval {
		case "1M":
			return time.Date(End.Year(), End.Month()-time.Month(k), 1, 0, 0, 0, 0, time.UTC)
		case "1w":
			return End.AddDate(0, 0, -(int(End.Weekday())+6)%7-7*k)
		}
		return End.Add(-time.Duration(k) * time.Duration(seconds[interval]) * time.Second)
	}
	rows := [][]any{}
	for k := 0; k < retained && len(rows) < limit; k++ {
		at := open(k)
		if at.UnixMilli() > end {
			continue
		}
		o, c := Close(pair, k+1), Close(pair, k)
		rows = append(rows, []any{at.UnixMilli(), num(o), num(max(o, c) * 1.005), num(min(o, c) * 0.995), num(c), "1000", open(k-1).UnixMilli() - 1, num(1000 * c), 308, "500", num(500 * c), "0"})
	}
	for i, j := 0, len(rows)-1; i < j; i, j = i+1, j-1 {
		rows[i], rows[j] = rows[j], rows[i]
	}
	return rows
}
