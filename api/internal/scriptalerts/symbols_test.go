package scriptalerts

import (
	"strings"
	"testing"

	"github.com/vincenttanjaya/Foretrade/api/internal/market"
)

func TestResolve(t *testing.T) {
	for _, tc := range []struct {
		exchange, ticker, want string
		match                  match
	}{
		// Coins, spot and perpetual.
		{"", "BTCUSDT", "BTC", matched},
		{"", "BTCUSD", "BTC", matched},
		{"", "BTCUSDT.P", "BTC", matched},
		{"", "btc", "BTC", matched},
		{"", "BINANCE:BTCUSDT", "BTC", matched},
		{"BINANCE", "BTCUSDT", "BTC", matched},
		{"KRAKEN", "XBTUSD", "BTC", matched},
		{"BITMEX", "XBTUSD", "BTC", matched},
		{"COINBASE", "ETH-USD", "ETH", matched},
		{"DERIBIT", "BTC-PERPETUAL", "BTC", matched},
		{"BINANCE", "LTC", "LTC", matched},
		{"", "LTCUSDT", "LTC", matched},
		{"", "PEPEUSDT", "", outside},
		{"", "ETHBTC", "", outside},
		{"BINANCE", "ETHBTC", "", outside},
		{"UPBIT", "BTCKRW", "", outside},
		// OpenMarket's names (openmarket.xyz/wrun/reference/symbol-format).
		{"BINANCE_FUTURES", "BTCUSDT", "BTC", matched},
		{"OKEX_SWAP", "BTC-USDT-SWAP", "BTC", matched},
		{"HYPERLIQUID_FUTURES", "BTC", "BTC", matched},
		{"POLYGON", "NVDA/USD", "NVDA", matched},
		{"", "POLYGON:AAPL/USD", "AAPL", matched},
		{"", "NVDA/USD", "NVDA", matched},
		{"POLYGON", "SPY/USD", "", outside},
		{"HYPERLIQUID_HIP3", "xyz:NVDA", "NVDA", matched},
		{"", "HYPERLIQUID_HIP3:xyz:NVDA", "NVDA", matched},
		// Stock perpetuals: the signal is for the stock.
		{"", "xyz:NVDA", "NVDA", matched},
		{"", "xyz:SMSN", "SMSN", matched},
		{"", "xyz:XYZ100", "XYZ100", matched},
		{"", "NVDA-PERP", "NVDA", matched},
		{"", "NVDAUSDT", "NVDA", matched},
		{"", "NVDA-USDT", "NVDA", matched},
		{"", "NVDAUSDT.P", "NVDA", matched},
		{"", "TSLAUSDT", "TSLA", matched},
		{"", "MUUSDT", "MU", matched},
		{"", "SNDKUSDT", "SNDK", matched},
		{"POPDEX", "NVDAUSDT", "NVDA", matched},
		{"BINANCE", "TSLAUSDT.P", "TSLA", matched},
		{"", "SAMSUNG", "SMSN", matched},
		{"", "SAMSUNGUSDT", "SMSN", matched},
		{"POPDEX", "SAMSUNG", "SMSN", matched},
		{"", "SKHYNIX", "SKHX", matched},
		{"", "SKHYNIXUSDT", "SKHX", matched},
		{"", "SKHYUSDT", "SKHY", matched}, // the Nasdaq ADS, not the KRX share
		{"", "US500", "SP500", matched},
		{"", "US500USDT", "SP500", matched},
		{"", "SPXUSDT", "", outside},        // the SPX6900 coin
		{"", "TECH100", "TECH100", matched}, // the Nasdaq-100, which XYZ100 is not
		{"", "TECH100USDT", "TECH100", matched},
		{"POPDEX", "TECH100", "TECH100", matched},
		{"", "NAS100", "TECH100", matched},
		{"", "NAS100USDT", "TECH100", matched},
		{"NASDAQ", "NDX", "TECH100", matched},
		{"TVC", "NI225", "JP225", matched},
		{"POPDEX", "VUSDT", "V", matched},
		{"NYSE", "V", "V", matched},
		{"POPDEX", "AVGOUSDT", "AVGO", matched},
		{"AMEX", "SOXL", "SOXL", matched},
		{"NASDAQ", "QQQ", "QQQ", matched},
		{"", "7203USDT", "", outside},
		{"", "GMEUSDT", "GME", matched},
		{"", "AMCUSDT", "", outside},
		// US stocks.
		{"NASDAQ", "NVDA", "NVDA", matched},
		{"", "NASDAQ:NVDA", "NVDA", matched},
		{"NASDAQ_DLY", "NVDA", "NVDA", matched},
		{"BATS", "AAPL", "AAPL", matched},
		{"", "NVDA", "NVDA", matched},
		{"", "TSMC", "TSM", matched},
		{"AMEX", "SPY", "", outside},
		{"NYSE", "BRK.B", "", outside},
		{"SP", "SPX", "SP500", matched},
		// A coin's name on a stock exchange is another company; bare, or as OpenMarket writes a stock, it may be either.
		{"NYSE", "LTC", "", outside},
		{"POLYGON", "LTC/USD", "", outside},
		{"", "LTC", "", unclear},
		{"", "LTC/USD", "", unclear},
		{"", "DASH/USD", "", unclear},
		{"KRAKEN", "LTC/USD", "LTC", matched},
		// Regional venues.
		{"IDX", "BBCA", "BBCA", matched},
		{"KRX", "005930", "SMSN", matched},
		{"KRX", "000660", "SKHX", matched},
		{"TSE", "9984", "SOFTBANK", matched},
		{"HKEX", "700", "TENCENT", matched},
		{"HKEX", "5", "0005.HK", matched},
		{"HKEX", "9988", "", outside},
		{"TWSE", "2317", "HONHAI", matched},
		{"TWSE", "2330", "", outside},
		{"SGX", "D05", "DBS", matched},
		{"SET", "PTT", "PTT", matched},
		{"MYX", "MAYBANK", "MAYBANK", matched},
		{"MYX", "1155", "MAYBANK", matched},
		{"HOSE", "FPT", "FPT", matched},
		{"SSE", "688825", "CXMT", matched},
		{"SSE", "600519", "", outside},
		{"SZSE", "300750", "", outside},
		{"SET", "DELTA", "DELTA.BK", matched},
		{"HOSE", "HDB", "HDB.VN", matched},
		// Bare names that could mean two listings, or a market Foretrade does not carry.
		{"", "7203", "", unclear},
		{"", "2308", "", unclear},
		{"", "600519", "", unclear},
		{"", "DELTA", "", unclear},
		{"", "HDB", "", unclear},
		{"", "KBANK", "", unclear},
		{"", "6501.T", "6501.T", matched},
		{"LSE", "VOD", "", outside},
		{"OANDA", "XAUUSD", "", outside},
		{"NSE", "HDBBANK", "", outside},
		{"", "", "", outside},
		{"", ":", "", outside},
		{"", "a:b:c:d", "", outside},
	} {
		got, m, reason := resolve(tc.exchange, tc.ticker)
		if got != tc.want || m != tc.match {
			t.Errorf("resolve(%q, %q) = %q, %d (%s), want %q, %d", tc.exchange, tc.ticker, got, m, reason, tc.want, tc.match)
		}
		if m == unclear && reason == "" {
			t.Errorf("resolve(%q, %q) is unclear without a reason", tc.exchange, tc.ticker)
		}
	}
}

// Every instrument resolves to itself under its exchange, and each name in the
// hand-kept tables is one the universe has.
func TestResolveUniverse(t *testing.T) {
	for _, a := range market.Instruments() {
		if a.Listing != nil && (a.Listing.Yahoo == "" || strings.HasPrefix(a.Listing.Yahoo, "^")) {
			continue // XYZ100 and the S&P 500 are no exchange's listing
		}
		name := prefixed(a)
		if sym, m, _ := resolve("", name); m != matched || sym != a.Symbol {
			// Two instruments on one listing resolve to the named one.
			if by, ok := market.ByYahoo(a.Listing.Yahoo); !ok || by.Symbol != sym {
				t.Errorf("%s: %s resolves to %q", a.Symbol, name, sym)
			}
		}
		if a.Listing != nil && a.Listing.SessionVenue != market.NYSE && prefixOf[a.Listing.SessionVenue] == "" {
			t.Errorf("%s: no prefix for venue %v", a.Symbol, a.Listing.SessionVenue)
		}
	}
	for _, a := range market.Universe {
		if a.Listing != nil && a.Venue != "hyperliquid" {
			continue // a quote feed has no perpetual
		}
		for _, quoted := range []string{"USDT", "USD", "USDC", "-USDT", "/USDT", "USDT.P", "-PERP", "-USDT-SWAP"} {
			if sym, m, _ := resolve("", a.Symbol+quoted); m != matched || sym != a.Symbol {
				t.Errorf("%s%s resolves to %q", a.Symbol, quoted, sym)
			}
		}
	}
	for name, code := range bursa {
		if _, ok := market.ByYahoo(code + ".KL"); !ok {
			t.Errorf("bursa %s: %s.KL is not in the universe", name, code)
		}
	}
	for name, symbol := range perpNames {
		if _, ok := market.Lookup(symbol); !ok {
			t.Errorf("perpNames %s: %s is not in the universe", name, symbol)
		}
	}
	for symbol := range alsoStocks {
		if len(listings()[symbol]) == 0 {
			t.Errorf("alsoStocks: %s is not in the universe", symbol)
		}
	}
	for symbol := range words {
		if len(listings()[symbol]) == 0 {
			t.Errorf("words: %s is not in the universe", symbol)
		}
	}
}
