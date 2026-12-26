package paper

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/vincenttanjaya/Foretrade/api/internal/market"
)

// BINANCE TERMS of the stock perps priced there (market.BinanceFuturesVenue).
// Binance shows its leverage brackets only to a signed-in account
// (GET /fapi/v1/leverageBracket), which Foretrade never is. The public
// exchangeInfo has a maintMarginPercent and a requiredMarginPercent for each
// contract, but Binance's own documentation marks both "ignore": they are the same
// for every contract and say nothing about its brackets. So nothing keyless can
// tell that Binance changed them, and everywhere they are shown the date is too.
// These are the ones
// a public project recorded from it on binanceTermsAsOf: the freqtrade 2026.11
// package, freqtrade/exchange/binance_leverage_tiers.json. To refresh them,
// read that file in a newer package and change the date with them.
//
// The rules differ from PopDEX's in three ways, all in perpTerms:
//   - The leverage set must be one the bracket of the whole position allows, so
//     its margin is value ÷ leverage at that bracket's cap (WholeTier), not a sum over brackets.
//   - Maintenance adds up over the brackets without a fee on top (NoClosingFee).
//   - Funding is settled every 8 hours, or 4, at the rate of the moment.
const (
	binanceTermsAsOf = "2026-11-30"
	// BinanceTermsAsOf is that day, for the pages that show these terms.
	BinanceTermsAsOf = binanceTermsAsOf
	// BinanceFeeRate is the taker fee of a regular user. Stock perps cost less, 0.04%, until 2026-12-30 (a promotion).
	BinanceFeeRate = 0.0005
	// binanceFundingBound is past any settlement of a stock perp: 2% of regular funding and a large special dividend. More is a misread.
	binanceFundingBound = 0.25
)

// binanceEstimates follow perpEstimates once Binance's contracts are offered.
var binanceEstimates = []string{
	"Stocks priced at Binance follow its terms: its marks, a 0.05% taker fee, and the leverage brackets a public project recorded on " + binanceTermsAsOf + ". Binance shows them only to its own customers and can change them at any time.",
	"Binance's brackets are small for many stocks: 20x on KO holds up to $5,000, 10x up to $10,000 and 5x up to $50,000. A bigger position takes the lower leverage as a whole.",
	"Binance settles funding every 8 hours, every 4 on some contracts, at the rate it set for that moment. Foretrade books the rate Binance published, dividends included.",
	"When a Binance position is liquidated, Binance also charges a liquidation fee. It isn't simulated.",
}

// binanceRules is what a model is told of them.
const binanceRules = `- Symbols ending in @BINANCE, and US stocks only Binance prices here, follow Binance's terms instead: 0.05% taker fee, funding every 4 or 8 hours, and brackets that can be small (20x on a thinly traded stock holds only up to $5,000, 5x up to $50,000). A position past a bracket takes that lower leverage as a whole. Read perp.maxLeverage and perp.liquidationPrice from get_portfolio.`

// binanceTerms are a Binance contract's terms. A contract without a recorded
// bracket gets the most cautious table, marked Estimated.
func binanceTerms(info market.AssetInfo) perpTerms {
	contract := info.FuturesContractName()
	tiers, known := binanceBrackets[strings.TrimSuffix(contract, "USDT")]
	if !known {
		tiers = binanceBrackets["KO"]
	}
	return perpTerms{MaxLeverage: tiers[0].MaxLeverage, Tiers: tiers, Contract: contract, Venue: info.VenueName(), AsOf: binanceTermsAsOf,
		FeeRate: BinanceFeeRate, Estimated: !known, WholeTier: true, NoClosingFee: true}
}

// readBinanceFunding is readFunding for a Binance contract. It settles every 4
// or 8 hours and says nothing of the hours between, which are free. An hour it
// could have settled at and shows no rate for is still to come.
func (e *Engine) readBinanceFunding(ctx context.Context, f market.FuturesInstrument, to time.Time) (*fundingSeries, error) {
	s := &fundingSeries{to: to, rates: map[int64]float64{}, free: map[int64]bool{}}
	from := to.Add(-fundingCatchUp)
	rates, err := e.market.FuturesFunding(ctx, f.AssetInfo, from, to)
	if errors.Is(err, market.ErrVenueUnavailable) && e.market.FuturesClosed() {
		return s, nil // it won't answer this server: the hour counts as missed, and the account's other positions go on
	}
	if err != nil {
		return s, err
	}
	last := from
	for _, r := range rates {
		s.rates[r.Hour.Unix()] = r.Rate
		last = r.Hour
	}
	for h := from; !h.After(to); h = h.Add(time.Hour) {
		if _, settled := s.rates[h.Unix()]; !settled && (h.Before(last) || f.Contract.FundingHours > 1 && h.UTC().Hour()%f.Contract.FundingHours != 0) {
			s.free[h.Unix()] = true
		}
	}
	if len(rates) == 0 {
		return s, nil // nothing to price
	}
	s.prices, err = e.hourlyCloses(ctx, f.Symbol, to)
	return s, err
}

var binanceBrackets = map[string][]perpTier{}

func init() {
	for _, t := range binanceTables {
		for name := range strings.FieldsSeq(t.contracts) {
			binanceBrackets[name] = t.tiers
		}
	}
}

// binanceTables are the recorded brackets by the contract's name before "USDT".
var binanceTables = []struct {
	contracts string
	tiers     []perpTier
}{
	{"ABBV ACN AKAM AMC AMDL AMGN ANET APLD BAC BILL BYD CCJ CEG CRML CVNA CXMT DDOG DJT EIDO EQT ETN FRHC GDX GPRO GS GTLB HANMI HUT IBIT IBKR IGV IONQ JNJ " +
		"KO KODEX200 KUAISHOU LGELECTRONICS MARA MCD MDB MDT MEITUAN MELI MP MRK MRNA MSTU NAVER NET NIO NKE NU NVDL OKLO OXY PATH PDD PFE PYPL RDDT RDW RUM " +
		"SAMSUNGEM SHOP SMR SNPS SOXX STM TEAM TEM TSLL TWST UNH UNITREE VKTX VST XOM ZHONGJI ZS",
		[]perpTier{{5e3, 20, 0.025}, {10e3, 10, 0.05}, {50e3, 5, 0.1}, {100e3, 4, 0.125}, {250e3, 3, 0.1667}, {2.5e6, 2, 0.25}, {5e6, 1, 0.5}}},
	{"AAOI ADBE ALAB AMAT AMZN ANT ARM ASML ASTS AVGO AXTI BABA BRKB BX CIEN COIN COST CRDO CRM CSCO DELL DIS DKNG EBAY EWJ EWT EWZ FLNC GLW GME HD HIMS " +
		"HOOD HPE IBM IWM JPM KLAC LLY LRCX META MSFT NFLX NOK NOW NVO ONDS ORCL PLTR QCOM RIVN RKLB SMCI SONY SQQQ STXX TQQQ TSM UBER URNM USAR UVXY V WDC WMT " +
		"XLE ZM",
		[]perpTier{{100e3, 20, 0.025}, {500e3, 15, 0.0333}, {2e6, 10, 0.05}, {5e6, 5, 0.1}, {10e6, 4, 0.125}, {25e6, 3, 0.1667}, {50e6, 2, 0.25}, {100e6, 1, 0.5}}},
	{"APP BITO CAT FLEX GEV HYUNDAI INTC INTW KORU KSTR MINIMAX MUU PANW POPMART SAMSUNG SNOW SNXX SOFI SOXS TBT TENCENT TER TMF TTWO TXN TZA VRT XBI ZHIPU",
		[]perpTier{{250e3, 25, 0.02}, {1e6, 20, 0.025}, {2e6, 15, 0.0333}, {5e6, 10, 0.05}, {8e6, 5, 0.1}, {15e6, 4, 0.125}, {25e6, 3, 0.1667}, {50e6, 2, 0.25}, {200e6, 1, 0.5}}},
	{"AAPL CBRS COHR CRWV LITE NBIS",
		[]perpTier{{100e3, 25, 0.02}, {200e3, 20, 0.025}, {500e3, 15, 0.0333}, {2e6, 10, 0.05}, {5e6, 5, 0.1}, {10e6, 4, 0.125}, {25e6, 3, 0.1667}, {50e6, 2, 0.25}, {100e6, 1, 0.5}}},
	{"MRVL MU SKHY SKHYNIX SOXL",
		[]perpTier{{50e3, 50, 0.01}, {200e3, 40, 0.0125}, {500e3, 25, 0.02}, {1e6, 20, 0.025}, {2e6, 15, 0.0333}, {5e6, 10, 0.05}, {8e6, 5, 0.1}, {20e6, 4, 0.125}, {50e6, 3, 0.1667}, {100e6, 2, 0.25}, {200e6, 1, 0.5}}},
	{"BE BMNR CRWD IREN",
		[]perpTier{{50e3, 25, 0.02}, {100e3, 20, 0.025}, {500e3, 15, 0.0333}, {2e6, 10, 0.05}, {5e6, 5, 0.1}, {10e6, 4, 0.125}, {25e6, 3, 0.1667}, {50e6, 2, 0.25}, {100e6, 1, 0.5}}},
	{"DRAM EWY GOOGL SPY",
		[]perpTier{{50e3, 50, 0.01}, {200e3, 25, 0.02}, {400e3, 20, 0.025}, {1e6, 15, 0.0333}, {5e6, 10, 0.05}, {15e6, 5, 0.1}, {20e6, 4, 0.125}, {30e6, 3, 0.1667}, {50e6, 2, 0.25}, {100e6, 1, 0.5}}},
	{"AMD QQQ TSLA",
		[]perpTier{{150e3, 25, 0.02}, {300e3, 20, 0.025}, {750e3, 15, 0.0333}, {3e6, 10, 0.05}, {10e6, 5, 0.1}, {15e6, 4, 0.125}, {25e6, 3, 0.1667}, {50e6, 2, 0.25}, {100e6, 1, 0.5}}},
	{"CRCL MSTR",
		[]perpTier{{50e3, 50, 0.01}, {150e3, 25, 0.02}, {300e3, 20, 0.025}, {750e3, 15, 0.0333}, {3e6, 10, 0.05}, {10e6, 5, 0.1}, {15e6, 4, 0.125}, {25e6, 3, 0.1667}, {50e6, 2, 0.25}, {100e6, 1, 0.5}}},
	{"SNDK SPCX",
		[]perpTier{{50e3, 75, 0.0065}, {250e3, 50, 0.01}, {500e3, 25, 0.02}, {1.5e6, 20, 0.025}, {5e6, 15, 0.0333}, {10e6, 10, 0.05}, {25e6, 5, 0.1}, {50e6, 4, 0.125}, {100e6, 3, 0.1667}, {200e6, 2, 0.25}, {400e6, 1, 0.5}}},
	{"NVDA",
		[]perpTier{{50e3, 50, 0.01}, {250e3, 25, 0.02}, {1e6, 20, 0.025}, {2e6, 15, 0.0333}, {5e6, 10, 0.05}, {8e6, 5, 0.1}, {15e6, 4, 0.125}, {25e6, 3, 0.1667}, {50e6, 2, 0.25}, {200e6, 1, 0.5}}},
	{"SMH",
		[]perpTier{{10e3, 20, 0.025}, {50e3, 15, 0.0333}, {200e3, 10, 0.05}, {500e3, 5, 0.1}, {1e6, 4, 0.125}, {2.5e6, 3, 0.1667}, {5e6, 2, 0.25}, {20e6, 1, 0.5}}},
}
