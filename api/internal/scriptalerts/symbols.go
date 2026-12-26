package scriptalerts

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
	"sync"

	"github.com/vincenttanjaya/Foretrade/api/internal/market"
)

// venues maps the senders' stock-exchange prefixes to the suffix of the same
// listing's Yahoo ticker, which is how market.Universe and market.Listed name
// a listing ("" is a US one). They are TradingView's, plus POLYGON, which is
// OpenMarket's for every US stock (openmarket.xyz/wrun/reference/symbol-format).
var venues = map[string]string{
	"NASDAQ": "", "NYSE": "", "AMEX": "", "ARCA": "", "NYSEARCA": "", "BATS": "", "CBOE": "", "POLYGON": "",
	"TSE": ".T", "KRX": ".KS", "HKEX": ".HK", "TWSE": ".TW", "TPEX": ".TWO", "SGX": ".SI", "IDX": ".JK",
	"SET": ".BK", "MYX": ".KL", "HOSE": ".VN", "SSE": ".SS", "SZSE": ".SZ",
}

// prefixOf is TradingView's prefix for a session venue, for the hint that asks for one.
var prefixOf = map[string]string{
	market.TSE: "TSE", market.KRX: "KRX", market.HKEX: "HKEX", market.TWSE: "TWSE", market.SGX: "SGX", market.IDX: "IDX",
	market.SET: "SET", market.BURSA: "MYX", market.HOSE: "HOSE", market.SSE: "SSE",
}

// bursa is TradingView's short names on MYX, which the universe lists by code.
var bursa = map[string]string{
	"99SMART": "5326", "AMBANK": "1015", "AXIATA": "6888", "CDB": "6947", "CIMB": "1023", "GAMUDA": "5398", "HLBANK": "5819",
	"IHH": "5225", "IOICORP": "1961", "IOIPG": "5249", "KLK": "2445", "MAXIS": "6012", "MAYBANK": "1155", "MISC": "3816",
	"MRDIY": "5296", "NESTLE": "4707", "PBBANK": "1295", "PCHEM": "5183", "PETDAG": "5681", "PETGAS": "6033", "PMETAL": "8869",
	"PPB": "4065", "RHBBANK": "1066", "SDG": "5285", "SUNWAY": "5211", "TENAGA": "5347", "TM": "4863", "YTL": "4677", "YTLPOWR": "6742",
}

// perpVenues are prefixes of crypto exchanges, where a coin's name can only be
// the coin and a stock's is a perpetual on that stock. XYZ, FLX, KM and CASH
// are Hyperliquid's HIP-3 markets ("xyz:NVDA").
var perpVenues = set("BINANCE", "BINANCEUS", "BYBIT", "COINBASE", "KRAKEN", "OKX", "OKEX", "BITSTAMP", "BITFINEX", "BITGET", "BITMEX",
	"KUCOIN", "GATEIO", "MEXC", "HTX", "DERIBIT", "GEMINI", "CRYPTOCOM", "UPBIT", "BITHUMB", "HYPERLIQUID", "POPDEX", "CRYPTO",
	"XYZ", "FLX", "KM", "CASH")

// perpNames are other names perpetual exchanges give an instrument Foretrade
// has. SPX is not one: SPXUSDT is a coin.
// The Nasdaq-100 is TECH100; XYZ100 is a different index.
var perpNames = map[string]string{"SAMSUNG": "SMSN", "SKHYNIX": "SKHX", "US500": "SP500", "SPX500": "SP500",
	"NAS100": "TECH100", "US100": "TECH100", "USTEC": "TECH100", "NDX": "TECH100", "NDX100": "TECH100", "JPN225": "JP225"}

// indexTickers are the cash indices behind Foretrade's index perps, as stock
// exchanges and TradingView name them.
var indexTickers = map[string]string{"SP:SPX": "SP500", "TVC:SPX": "SP500", "NASDAQ:NDX": "TECH100", "TVC:NDX": "TECH100", "TVC:NI225": "JP225"}

// otherVenues are prefixes of markets Foretrade does not carry. They matter in
// plain text only, where "LSE:VOD" is a symbol and "Signal:VOD" is not.
var otherVenues = set("LSE", "XETR", "FWB", "EURONEXT", "SIX", "MIL", "BME", "OMXSTO", "TSX", "TSXV", "NEO", "ASX", "NSE", "BSE", "NZX", "JSE",
	"BIST", "TADAWUL", "BMFBOVESPA", "BMV", "OTC", "HNX", "UPCOM", "PSE", "CME", "CME_MINI", "CBOT", "CBOT_MINI", "COMEX", "NYMEX", "EUREX",
	"FX", "FX_IDC", "OANDA", "FOREXCOM", "CAPITALCOM", "PEPPERSTONE", "SAXO", "ICMARKETS", "TVC", "SP", "DJ", "INDEX", "CRYPTOCAP")

// alsoStocks are Foretrade symbols that are also the US ticker of a different
// company, which Foretrade does not carry: sent bare, either could be meant.
// ponytail: a hand-kept list of the companies known to clash (no US listings
// directory here); add one when a user's alert lands on the wrong symbol.
var alsoStocks = map[string]string{
	"APT": "Alpha Pro Tech", "AR": "Antero Resources", "ATOM": "Atomera", "AXS": "AXIS Capital", "BCH": "Banco de Chile",
	"BYD": "Boyd Gaming", "CAKE": "Cheesecake Factory", "DASH": "DoorDash", "FET": "Forum Energy", "LINK": "Interlink Electronics",
	"LTC": "LTC Properties", "NMR": "Nomura", "OP": "OceanPal", "SEI": "Solaris Energy", "STX": "Seagate", "SUI": "Sun Communities",
	"TRX": "TRX Gold",
}

// words are Foretrade symbols that are also ordinary words: in a sentence
// ("BUY SIGNAL NEAR SUPPORT") they count only with an exchange or a quote currency.
var words = set("ACE", "ANT", "BE", "CAKE", "COIN", "DASH", "DELTA", "DOT", "DRAM", "EVERGREEN", "GRAB", "HOOD", "LI", "LINK", "LITE", "NEAR", "NIL",
	"OP", "RAY", "RENDER", "SAGA", "SAND", "SE", "V", "VIRTUAL")

func set(keys ...string) map[string]bool {
	m := make(map[string]bool, len(keys))
	for _, k := range keys {
		m[k] = true
	}
	return m
}

// match is how a sender's symbol relates to Foretrade's universe.
type match int

const (
	matched match = iota
	outside       // names one instrument, which Foretrade does not carry
	unclear       // could be more than one listing: never guessed
)

// feedSuffix is what a sender adds to an exchange's name for one of its feeds:
// TradingView's delayed NASDAQ_DLY, OpenMarket's BINANCE_FUTURES and HYPERLIQUID_HIP3.
var feedSuffix = regexp.MustCompile(`_(DLY|DL|EOD|SPOT|FUTURES|SWAP|PERP|HIP3)$`)

// pairPattern is a name quoted in dollars, spot or perpetual, or marked as a
// perpetual: BTCUSDT, BTC-USD, NVDA/USD, BTCUSDT.P, BTC-USDT-SWAP, NVDA-PERP, BTC-PERPETUAL.
// BUSD and TUSD are no quotes here: ARBUSD would read as AR.
var pairPattern = regexp.MustCompile(`^([0-9A-Z]{1,15}?)(?:[-/_]?(?:USDT|USDC|FDUSD|USD)(?:\.P|[-_]?PERP|-SWAP)?|\.P|[-_]PERP(?:ETUAL)?)$`)

// pairBase is what a pair is on: "BTC", "NVDA".
func pairBase(ticker string) (string, bool) {
	m := pairPattern.FindStringSubmatch(ticker)
	if m == nil {
		return "", false
	}
	if m[1] == "XBT" { // Kraken's and BitMEX's name for it
		return "BTC", true
	}
	return m[1], true
}

// resolve maps an exchange prefix ("" when none came) and a ticker, either of
// which may hold the other ("BINANCE:BTCUSDT"), to Foretrade's symbol. reason
// explains any other outcome when there is more to say than its kind does.
func resolve(exchange, ticker string) (symbol string, m match, reason string) {
	exchange, ticker = split(exchange, ticker)
	if ticker == "" || strings.Contains(ticker, ":") {
		return "", outside, ""
	}
	if index, ok := indexTickers[exchange+":"+ticker]; ok {
		return index, matched, ""
	}
	if suffix, ok := venues[exchange]; ok {
		return onVenue(exchange, ticker, suffix)
	}
	base, pair := pairBase(ticker)
	switch {
	case exchange == "" && pair && strings.HasSuffix(ticker, "/USD") && alsoStocks[base] != "":
		return "", unclear, fmt.Sprintf("%s could be the coin or %s, a stock Foretrade does not have. Add the exchange, for example BINANCE or POLYGON.",
			ticker, alsoStocks[base]) // OpenMarket writes a US stock as AAPL/USD, Kraken a coin as LTC/USD
	case perpVenues[exchange], exchange == "" && pair:
		if !pair {
			base = ticker
		}
		return onPerpVenue(base)
	case exchange != "":
		return "", outside, ""
	}
	return bare(ticker)
}

// split upper-cases both and moves the prefixes written in the ticker to the
// exchange; the innermost one names the market ("HYPERLIQUID_HIP3:xyz:NVDA").
func split(exchange, ticker string) (string, string) {
	exchange, ticker = strings.ToUpper(strings.TrimSpace(exchange)), strings.ToUpper(strings.TrimSpace(ticker))
	for range 2 {
		if ex, rest, ok := strings.Cut(ticker, ":"); ok {
			exchange, ticker = ex, rest
		}
	}
	return feedSuffix.ReplaceAllString(exchange, ""), ticker
}

// onPerpVenue is what a crypto exchange's market is on: a coin first, else a
// stock or index named by Foretrade, a US ticker or a name in perpNames. The
// signal is for that instrument, not for the exchange's own contract.
func onPerpVenue(base string) (string, match, string) {
	if name, ok := perpNames[base]; ok {
		base = name
	}
	if info, ok := market.Lookup(base); ok && info.Symbol == base && (info.Listing == nil || ownName(info) || info.Listing.SessionVenue == market.NYSE) {
		return base, matched, ""
	}
	return "", outside, ""
}

// PerpSymbol is Foretrade's symbol for a contract as a perpetual exchange
// names it ("NVDAUSDT", "SAMSUNG"), "" when it has none.
func PerpSymbol(contract string) string {
	symbol, m, _ := resolve("CRYPTO", contract)
	if m != matched {
		return ""
	}
	return symbol
}

// ownName reports whether a is one of the instruments Foretrade gives a name of its own.
func ownName(a market.AssetInfo) bool {
	return slices.ContainsFunc(market.Universe, func(u market.AssetInfo) bool { return u.Symbol == a.Symbol })
}

// onVenue is the instrument that references ticker's listing on a stock
// exchange. A crypto coin is never one: NYSE:LTC is LTC Properties.
func onVenue(exchange, ticker, suffix string) (string, match, string) {
	code := strings.TrimSuffix(ticker, suffix)
	if suffix == "" { // POLYGON:NVDA/USD
		code = strings.TrimSuffix(ticker, "/USD")
	}
	switch exchange {
	case "HKEX": // HKEX:700 is 0700.HK
		if code = strings.TrimLeft(code, "0"); len(code) < 4 {
			code = strings.Repeat("0", 4-len(code)) + code
		}
	case "MYX":
		if c, ok := bursa[code]; ok {
			code = c
		}
	}
	if suffix == "" && strings.Contains(code, ".") { // BRK.B; never a local listing's own suffix
		return "", outside, ""
	}
	if info, ok := market.ByYahoo(code + suffix); ok {
		return info.Symbol, matched, ""
	}
	why, _ := market.ListedExcluded(code + suffix)
	return "", outside, why
}

// listings are the instruments each bare name could mean: Foretrade's own
// symbol, or the code of a listing without its exchange.
var listings = sync.OnceValue(func() map[string][]market.AssetInfo {
	out := map[string][]market.AssetInfo{}
	for _, a := range market.Instruments() {
		out[a.Symbol] = append(out[a.Symbol], a)
		if a.Listing != nil {
			if code, _, local := strings.Cut(a.Listing.Yahoo, "."); local && code != a.Symbol {
				out[code] = append(out[code], a)
			}
		}
	}
	return out
})

// bare resolves a ticker that came with no exchange: only one that can mean
// one thing. A listing's code ("7203", "KBANK") always needs its exchange,
// since markets Foretrade does not carry reuse them.
func bare(ticker string) (string, match, string) {
	if strings.Contains(ticker, ".") {
		if info, ok := market.ByYahoo(ticker); ok { // Foretrade's own form: 6501.T, BBCA.JK
			return info.Symbol, matched, ""
		}
	}
	if name, ok := perpNames[ticker]; ok {
		return name, matched, ""
	}
	if company, ok := alsoStocks[ticker]; ok {
		pair := "write the exchange too"
		if _, crypto := market.LookupCrypto(ticker); crypto {
			pair = fmt.Sprintf("write %sUSDT for the coin, or the exchange for the stock", ticker)
		}
		return "", unclear, fmt.Sprintf("%s is also the ticker of %s: %s.", ticker, company, pair)
	}
	found := listings()[ticker]
	switch {
	case len(found) > 1:
		return "", unclear, fmt.Sprintf("%s is listed on more than one exchange. Add the exchange, for example %s.", ticker, prefixed(found[0]))
	case len(found) == 1 && found[0].Symbol != ticker:
		return "", unclear, fmt.Sprintf("%s could be a listing on more than one exchange. Add the exchange, for example %s.", ticker, prefixed(found[0]))
	case strings.Trim(ticker, "0123456789") == "":
		return "", unclear, fmt.Sprintf("%s could be a listing on more than one exchange. Add the exchange in front of it.", ticker)
	}
	if info, ok := market.Lookup(ticker); ok { // also resolves TSMC
		return info.Symbol, matched, ""
	}
	return "", outside, ""
}

// prefixed is a's listing with its exchange: "TSE:7203", "BINANCE:BTCUSDT".
func prefixed(a market.AssetInfo) string {
	if a.Listing == nil {
		return "BINANCE:" + a.Pair
	}
	code, suffix, _ := strings.Cut(a.Listing.Yahoo, ".")
	switch where, _, _ := strings.Cut(a.Listing.Underlying, ":"); {
	case suffix == "TWO":
		return "TPEX:" + code
	case a.Listing.SessionVenue != market.NYSE:
		return prefixOf[a.Listing.SessionVenue] + ":" + code
	case where == "NYSE":
		return "NYSE:" + code
	case where == "NYSE Arca":
		return "AMEX:" + code
	}
	return "NASDAQ:" + code
}
