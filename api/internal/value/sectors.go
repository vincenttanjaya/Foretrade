package value

import (
	"strings"

	"github.com/vincenttanjaya/Foretrade/api/internal/market"
)

// company is how an instrument's business is judged.
type company struct {
	Sector   string // the peer group; "" when we have not sorted it
	Cyclical bool   // profits swing with a cycle, so a peak makes a P/E look low
	Bank     bool   // debt is the raw material: no EV, net debt or interest cover
	Coins    bool   // its result is mostly the price of the coins it holds
}

type sector struct {
	name     string
	cyclical bool
	bank     bool
	symbols  string
}

// sectors are our own coarse peer groups over the named universe: no free feed
// states a sector for all of these listings. Listed index constituents are not
// sorted, so they are compared with their own past only.
// ponytail: a hand-kept table; a symbol missing here loses the peer checks, nothing else.
var sectors = []sector{
	{"Chips", true, false, "NVDA AMD INTC AVGO QCOM MRVL TSM UMC ASX MEDIATEK NOVATEK REALTEK HIMX SIMO GIGADEV CBRS"},
	{"Memory chips", true, false, "MU SNDK SMSN SKHX SKHY KIOXIA CXMT NANYATECH"},
	{"Chip equipment", true, false, "AMAT TOKYOELEC ADVANTEST KLIC"},
	{"Hardware & electronics", true, false, "AAPL SMCI LITE AAOI SONY HONHAI QUANTA WISTRON WIWYNN ASUS ACCTON DELTA LARGAN UNIMICRON ELITEMAT ADVANTECH LGE LPL SEMCO VENTURE XIAOMI KEYENCE SAMSDI LGES"},
	{"Software & internet", false, false, "MSFT GOOGL META PLTR ORCL NFLX CRWV NBIS ANT BIDU NTES BILI TME TENCENT NAVER KAKAO KRAFTON HYBE NINTENDO GRAB SE INFY FPT KARO MINIMAX ZHIPU"},
	{"Online retail", false, false, "AMZN BABA JD PDD VIPS CPNG MEITUAN BEKE TCOM"},
	{"Cars", true, false, "TSLA TM HMC HYUNDAI KIA MOBIS NIO LI XPEV BYD"},
	{"Consumer & retail", false, false, "WMT GME YUMC FASTRETAIL CPALL THAIBEV WILMAR GENTING"},
	{"Health care", false, false, "LLY UNH PFE MRNA SAMBIO CELLTRION"},
	{"Banks", true, true, "JPM MUFG SMFG KB SHG HANA HDB IBN DBS OCBC UOB BBCA BBRI BMRI MAYBANK PBBANK VCB FUBON CATHAY CTBC ESUN MEGA CHAILEASE"},
	{"Insurance", false, true, "AIA SAMLIFE"},
	{"Brokers & payments", true, false, "V COIN HOOD FUTU CRCL SGXL"},
	{"Energy", true, false, "XOM PTT SKINNO BE"},
	{"Power & utilities", false, false, "KEP TENAGA SEMBCORP KEPPEL"},
	{"Telecom", false, false, "PHI TLK TLKM ADVANC SINGTEL CHT SKM KT"},
	{"Materials", true, false, "PKX LGCHEM KOREAZINC FORMOSA NANYAPLAS CHINASTEEL"},
	{"Industry & shipping", true, false, "HANWHAAERO HDHHI HDKSOE HANWHAOCEAN DOOSANENER STENG YZJ SEATRIUM EVERGREEN ZTO SIA SATS AOT UNITREE"},
	{"Property & holdings", true, false, "SOFTBANK SAMCT SKINC CAPLAND CITYDEV UOL HKLAND JARDINE JARDINESEA VHM"},
	{"Coin holders", true, false, "MSTR HSDT"},
}

// funds are baskets and leveraged products: nothing to value.
var funds = set("EWJ EWY EWT KSTR QQQ TQQQ SQQQ SOXL SOXS DRAM SNXX KORU")

func set(symbols string) map[string]bool {
	out := map[string]bool{}
	for _, s := range strings.Fields(symbols) {
		out[s] = true
	}
	return out
}

var companies = func() map[string]company {
	out := map[string]company{}
	for _, s := range sectors {
		for _, sym := range strings.Fields(s.symbols) {
			out[sym] = company{Sector: s.name, Cyclical: s.cyclical, Bank: s.bank, Coins: s.name == "Coin holders"}
		}
	}
	return out
}()

// SectorOf is our own coarse group of a company ("Chips"), "" when it is not sorted.
func SectorOf(symbol string) string { return companies[symbol].Sector }

// covered are the instruments with a business behind them: stocks that are not
// funds and have a listing Yahoo knows, those with a perpetual first.
func covered() []market.AssetInfo {
	var perps, named, listed []market.AssetInfo
	for _, a := range market.Instruments() {
		switch {
		case a.Class != market.Stock || funds[a.Symbol] || a.Listing == nil || a.Listing.Yahoo == "":
		case hasPerp(a):
			perps = append(perps, a)
		case !a.IsListed():
			named = append(named, a)
		default:
			listed = append(listed, a)
		}
	}
	return append(append(perps, named...), listed...)
}

// hasPerp: the instrument trades here as a perpetual, not only as a Yahoo quote.
func hasPerp(a market.AssetInfo) bool { return a.Perp() && !a.QuoteFeed() }
