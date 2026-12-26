package readonly

const (
	binanceFutures = "fapi.binance.com"
	binanceWallet  = "api.binance.com"
	bitget         = "api.bitget.com"
)

// Endpoint is one address that may be asked. Its fields are this package's
// alone, so there are no others than the ones below.
type Endpoint struct {
	host, path string
	weight     int  // what it costs of the exchange's limit
	whole      int  // when it costs more without a symbol
	past       bool // it reads history, which can wait
	public     bool // it needs no key
}

// USDⓈ-M futures, and what a key may do.
var (
	BinanceRights     = Endpoint{host: binanceWallet, path: "/sapi/v1/account/apiRestrictions", weight: 1}
	BinanceOwner      = Endpoint{host: binanceWallet, path: "/api/v3/account", weight: 20}
	BinanceAccount    = Endpoint{host: binanceFutures, path: "/fapi/v3/account", weight: 5}
	BinanceConfig     = Endpoint{host: binanceFutures, path: "/fapi/v1/accountConfig", weight: 5}
	BinancePositions  = Endpoint{host: binanceFutures, path: "/fapi/v3/positionRisk", weight: 5}
	BinanceSymbols    = Endpoint{host: binanceFutures, path: "/fapi/v1/symbolConfig", weight: 5}
	BinanceOrders     = Endpoint{host: binanceFutures, path: "/fapi/v1/openOrders", weight: 1, whole: 40}
	BinanceAlgoOrders = Endpoint{host: binanceFutures, path: "/fapi/v1/openAlgoOrders", weight: 1, whole: 40}
	BinanceTrades     = Endpoint{host: binanceFutures, path: "/fapi/v1/userTrades", weight: 5, past: true}
	BinanceIncome     = Endpoint{host: binanceFutures, path: "/fapi/v1/income", weight: 30, past: true}
)

// Bitget's USDT-M futures: v2 for a classic account, v3 for a unified one.
var (
	BitgetRights    = Endpoint{host: bitget, path: "/api/v2/spot/account/info", weight: 1}
	BitgetAccounts  = Endpoint{host: bitget, path: "/api/v2/mix/account/accounts", weight: 1}
	BitgetPositions = Endpoint{host: bitget, path: "/api/v2/mix/position/all-position", weight: 1}
	BitgetPlans     = Endpoint{host: bitget, path: "/api/v2/mix/order/orders-plan-pending", weight: 1}
	BitgetFills     = Endpoint{host: bitget, path: "/api/v2/mix/order/fills", weight: 1, past: true}
	BitgetBills     = Endpoint{host: bitget, path: "/api/v2/mix/account/bill", weight: 1, past: true}

	UnifiedRights    = Endpoint{host: bitget, path: "/api/v3/account/info", weight: 1}
	UnifiedAssets    = Endpoint{host: bitget, path: "/api/v3/account/assets", weight: 1}
	UnifiedPositions = Endpoint{host: bitget, path: "/api/v3/position/current-position", weight: 1}
	UnifiedPlans     = Endpoint{host: bitget, path: "/api/v3/trade/unfilled-strategy-orders", weight: 1}
	UnifiedFills     = Endpoint{host: bitget, path: "/api/v3/trade/fills", weight: 1, past: true}
	UnifiedRecords   = Endpoint{host: bitget, path: "/api/v3/account/financial-records", weight: 1, past: true}
)

// clocks are the public addresses that tell each host's time.
var clocks = map[string]Endpoint{
	binanceFutures: {host: binanceFutures, path: "/fapi/v1/time", weight: 1, public: true},
	binanceWallet:  {host: binanceWallet, path: "/api/v3/time", weight: 1, public: true},
	bitget:         {host: bitget, path: "/api/v2/public/time", weight: 1, public: true},
}

// endpoints is everything that may leave: what the gate checks.
var endpoints = []Endpoint{
	BinanceRights, BinanceOwner, BinanceAccount, BinanceConfig, BinancePositions, BinanceSymbols, BinanceOrders, BinanceAlgoOrders, BinanceTrades, BinanceIncome,
	BitgetRights, BitgetAccounts, BitgetPositions, BitgetPlans, BitgetFills, BitgetBills,
	UnifiedRights, UnifiedAssets, UnifiedPositions, UnifiedPlans, UnifiedFills, UnifiedRecords,
	clocks[binanceFutures], clocks[binanceWallet], clocks[bitget],
}

// clock is a code that means our time is off; Get handles it.
const clock Kind = "clock"

// codes are the exchanges' own error codes that say something about the key,
// the place or the time. Binance's are negative, Bitget's have five digits.
var codes = map[string]Kind{
	"-1003": Busy,
	"-1021": clock,
	"-1022": BadSecret, // the signature is wrong
	"-2008": BadKey,    // seen by others, not documented
	"-2014": BadKey,
	"-2015": BadKey, // "Invalid API-key, IP, or permissions for action"

	"429":   Busy,
	"40004": clock,
	"40005": clock,
	"40008": clock,
	"40006": BadKey,
	"40037": BadKey,
	"40009": BadSecret,
	"40010": BadSecret,
	"40011": BadPhrase,
	"40012": BadPhrase, // "apikey/password is incorrect"
	"40014": NoRight,
	"40018": BadAddress,
	"40085": Unified,
}
