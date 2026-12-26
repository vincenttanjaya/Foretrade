package stress

import (
	"strings"

	"github.com/vincenttanjaya/Foretrade/api/internal/market"
	"github.com/vincenttanjaya/Foretrade/api/internal/value"
)

// Groups a slider moves.
const (
	Chips  = "chips"
	Stocks = "stocks" // every other stock, fund and index
	Coins  = "coins"
	Other  = "other" // gold
)

// chips are the chip companies and funds outside value's table: the ones only
// Binance lists here, the index constituents, and the funds.
// ponytail: a hand-kept list; a name missing here moves with the stocks slider.
var chips = words(`ALAB ARM ASML CRDO KLAC LRCX TER TXN ADI NXPI ON SMH SOXX SOXL SOXS DRAM SNXX MUU NVDL AMDL INTW HANMI
	042700.KS 0981.HK 1347.HK 2330.TW 2454.TW 2303.TW 3034.TW 3443.TW 3661.TW 3711.TW 2379.TW 2408.TW 6857.T 8035.T 6146.T 6920.T 6723.T 285A.T`)

// times are the funds that move by a multiple of their group each day.
// The others move by their full slider too, whatever their own habit is.
var times = map[string]float64{"SOXL": 3, "SOXS": -3, "TQQQ": 3, "SQQQ": -3, "KORU": 3, "SNXX": 2, "MUU": 2, "NVDL": 2, "AMDL": 2, "INTW": 2, "TSLL": 2, "MSTU": 2, "TZA": -3}

func words(s string) map[string]bool {
	out := map[string]bool{}
	for w := range strings.FieldsSeq(s) {
		out[w] = true
	}
	return out
}

func groupOf(symbol string) string {
	info, ok := market.Lookup(symbol)
	of := market.OfInstrument(info.Symbol)
	switch sector := value.SectorOf(of); {
	case !ok:
		return Stocks
	case of == "PAXG" || of == "XAUT":
		return Other
	case info.Class == market.Crypto:
		return Coins
	case chips[of] || sector == "Chips" || sector == "Memory chips" || sector == "Chip equipment":
		return Chips
	}
	return Stocks
}

// multiple is how far symbol goes when its group moves by 1.
func multiple(symbol string) float64 {
	if x, ok := times[market.OfInstrument(symbol)]; ok {
		return x
	}
	return 1
}
