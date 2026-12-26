package paper

import "strings"

// POPDEX TERMS, as published by the venue on perpTermsAsOf. They are where a
// new server starts, and what it falls back on: internal/venues reads the tiers
// and funding caps again every day and puts what it finds in force
// (perp_book.go). To refresh the table itself, read (no key needed)
//
//	https://api.popdex.xyz/api/v1/config/futures-tier?limit=100&cursor=0   the tiers; then follow the cursor
//	https://api.popdex.xyz/api/v1/config/symbols?category=Futures          fundingCap, fundingInterval, defaultLeverage
//	https://popdex.xyz/docs/product-docs/trading/fees                      the taker fee of VIP 0
//
// and change perpTermsAsOf with them. The rules built on them are in /trading/margining, /liquidations, /funding
// and /RWA-futures of the same documentation.
const (
	perpTermsAsOf = "2026-12-24"
	PerpFeeRate   = 0.00032 // taker, VIP 0; every paper fill takes
	// perpDefaultLeverage is a new position's when the order names none: the venue's default, or the cap where that is lower.
	perpDefaultLeverage = 20
)

// perpTier holds for the part of a position's value above the tier before it and up to UpTo.
type perpTier struct {
	UpTo            float64 `json:"upTo"`
	MaxLeverage     int     `json:"maxLeverage"`
	MaintenanceRate float64 `json:"maintenanceRate"` // the taker fee comes on top
}

// perpUnlisted are the terms of what PopDEX has no contract for: its most cautious table. ESTIMATE.
var perpUnlisted perpTerms

// perpContracts are the recorded contracts by the name before "USDT". Read the ones in force with InForce().
var perpContracts = map[string]perpTerms{}

func init() {
	for _, t := range perpTables {
		for name := range strings.FieldsSeq(t.contracts) {
			perpContracts[name] = perpTerms{MaxLeverage: t.tiers[0].MaxLeverage, Tiers: t.tiers, Contract: name + "USDT", fundingCap: t.fundingCap, AsOf: perpTermsAsOf, Since: perpTermsAsOf}
		}
	}
	perpUnlisted = perpContracts["GME"]
	perpUnlisted.Contract = ""
	SetTerms(nil)
}

var perpTables = []struct {
	contracts  string
	fundingCap float64 // on the 8-hour rate
	tiers      []perpTier
}{
	{"AAPL AMAT AMD AMZN ANT AVGO BE BZ COIN CRCL CRWV DRAM EWY GOOGL HOOD INTC KORU LITE LLY META MRVL MSFT MSTR MU NFLX NVDA ORCL QCOM QQQ SKHY SKHYNIX SNDK SNXX SOXL SOXS SPCX SQQQ TQQQ TSLA XAG " +
		"APT ARB ASTER BCH BGB FARTCOIN INJ KAITO LIT MON ONDO OP PENGU POL PUMP STRK UNI VVV WIF WLFI XMR XPL ZRO", 0.0225,
		[]perpTier{{200e3, 20, 0.03}, {500e3, 10, 0.06}, {1e6, 5, 0.12}, {2.5e6, 3, 0.2}, {5e6, 2, 0.3}, {10e6, 1, 0.6}}},
	{"AAOI CBRS CXMT GME JPM KIOXIA KR200 MINIMAX MRNA NBIS PFE SAMSUNG SMCI SOFTBANK UNH UNITREE V WMT XOM ZHIPU", 0.0225,
		[]perpTier{{200e3, 5, 0.12}, {500e3, 4, 0.15}, {1e6, 3, 0.2}, {5e6, 2, 0.3}, {10e6, 1, 0.6}}},
	{"AAVE AVAX BNB ENA GRAM LINK LTC NEAR TRX XLM kPEPE", 0.0075,
		[]perpTier{{10e3, 50, 0.01}, {100e3, 40, 0.013}, {250e3, 20, 0.03}, {1e6, 10, 0.06}, {3e6, 5, 0.12}, {5e6, 3, 0.2}, {10e6, 2, 0.3}, {20e6, 1, 0.6}}},
	{"CL JP225 TECH100 US500 XAU", 0.0225,
		[]perpTier{{200e3, 20, 0.03}, {1e6, 10, 0.06}, {3e6, 5, 0.12}, {5e6, 3, 0.2}, {7.5e6, 2, 0.3}, {10e6, 1, 0.6}}},
	{"ADA DOGE SUI XRP", 0.0075,
		[]perpTier{{50e3, 50, 0.01}, {100e3, 40, 0.013}, {200e3, 20, 0.03}, {1e6, 10, 0.06}, {3e6, 5, 0.12}, {5e6, 3, 0.2}, {10e6, 2, 0.3}, {20e6, 1, 0.6}}},
	{"TAO TRUMP WLD", 0.0225,
		[]perpTier{{200e3, 20, 0.03}, {500e3, 10, 0.06}, {2e6, 5, 0.12}, {4e6, 3, 0.2}, {7.5e6, 2, 0.3}, {10e6, 1, 0.6}}},
	{"CASHCAT MARSCOIN", 0.0225,
		[]perpTier{{5e3, 20, 0.03}, {50e3, 10, 0.06}, {100e3, 5, 0.12}, {200e3, 3, 0.2}, {500e3, 2, 0.3}, {1.25e6, 1, 0.6}}},
	{"ETH SOL", 0.003,
		[]perpTier{{100e3, 100, 0.004}, {500e3, 75, 0.007}, {1e6, 50, 0.01}, {3e6, 25, 0.02}, {5e6, 20, 0.03}, {10e6, 10, 0.06}, {30e6, 5, 0.12}, {50e6, 3, 0.2}, {100e6, 2, 0.3}, {200e6, 1, 0.6}}},
	{"BTC", 0.003,
		[]perpTier{{100e3, 100, 0.004}, {500e3, 75, 0.007}, {2e6, 50, 0.01}, {5e6, 25, 0.02}, {10e6, 20, 0.03}, {20e6, 10, 0.06}, {50e6, 5, 0.12}, {100e6, 3, 0.2}, {200e6, 2, 0.3}, {300e6, 1, 0.6}}},
	{"HYPE", 0.0075,
		[]perpTier{{50e3, 50, 0.01}, {200e3, 40, 0.013}, {500e3, 20, 0.03}, {1e6, 10, 0.06}, {3e6, 5, 0.12}, {10e6, 3, 0.2}, {20e6, 2, 0.3}, {50e6, 1, 0.6}}},
	{"PONS", 0.01875,
		[]perpTier{{5e3, 20, 0.025}, {15e3, 15, 0.034}, {50e3, 10, 0.05}, {100e3, 5, 0.1}, {200e3, 3, 0.2}, {500e3, 2, 0.3}, {1.25e6, 1, 0.6}}},
	{"ZEC", 0.0075,
		[]perpTier{{20e3, 50, 0.01}, {100e3, 40, 0.013}, {250e3, 20, 0.03}, {1e6, 10, 0.06}, {3e6, 5, 0.12}, {5e6, 3, 0.2}, {10e6, 2, 0.3}, {20e6, 1, 0.6}}},
}
