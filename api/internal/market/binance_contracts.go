package market

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
)

// Venue rows: instruments outside the named Universe (so no prompt, tool enum
// or batch job grows) that Lookup, Assets, candles, funding and paper orders
// all take.
//
//   - Binance's perp on an instrument priced elsewhere here, named
//     "NVDA@BINANCE". It is an instrument of its own: a position in it is
//     marked, funded and margined by Binance for as long as it is open, so
//     choosing another venue later can't move its price.
//   - A stock or ETF only Binance lists here, under its own ticker ("KO").
//
// They exist once Binance has served its list (RefreshFutures) or a stored copy
// of it was restored (RestoreFutures). Where it never answers, nothing here
// changes.

// BinanceFuturesVenue is AssetInfo.Venue of a Binance stock perp, whose Pair
// is "binance-futures:" and its contract. Venue "binance" is the spot market of the coins.
const (
	BinanceFuturesVenue  = "binance-futures"
	binanceFuturesPrefix = BinanceFuturesVenue + ":"

	atBinance = "@BINANCE"

	// futuresApart is how far a contract's mark may be from the price Foretrade
	// already has when it is first offered as another venue for the same share.
	// Further means another unit, currency or share class than the table says.
	futuresApart = 0.15
	// futuresCurrent is how long a contract Binance last listed counts as listed.
	futuresCurrent = 7 * 24 * time.Hour
)

// OfInstrument is the instrument a venue row prices on another venue
// ("NVDA@BINANCE" → "NVDA"), and symbol itself for every other one.
func OfInstrument(symbol string) string {
	of, _, _ := strings.Cut(symbol, "@")
	return of
}

// VenueRow reports an instrument outside the named Universe and Listed.
func (a AssetInfo) VenueRow() bool {
	return a.Venue == BinanceFuturesVenue || strings.Contains(a.Symbol, "@")
}

// FuturesContractName is a's Binance futures contract, "" when it is priced elsewhere.
func (a AssetInfo) FuturesContractName() string {
	name, _ := strings.CutPrefix(a.Pair, binanceFuturesPrefix)
	if a.Venue != BinanceFuturesVenue {
		return ""
	}
	return name
}

// WHAT EACH BINANCE CONTRACT TRACKS, as read on 2026-12-24 and 2026-12-25 from
// Binance's launch announcements ("… Common Stock (NYSE: DIS)") and, for the
// plain US tickers, its rule that a US share's contract is its ticker and
// "USDT" (one exception below). The names come from the leverage brackets
// recorded on 2026-11-30 (paper/perp_binance.go). exchangeInfo itself could
// not be read from the machine this was written on.
//
// A contract is matched only when it is in these tables and Binance calls its
// underlying what the table expects; the rest are offered as contracts whose
// company Foretrade has not confirmed. Nothing is matched by likeness of name.
var (
	// futuresAlso: another venue for an instrument Foretrade already has. By
	// underlying type; "SAMSUNG=SMSN" is Binance's name and Foretrade's.
	futuresAlso = parseFuturesAlso(map[string]string{
		// US listings, ADSs and ETFs among them. Not EWJ-style indices: SPY is an ETF, SP500 the index; SPXUSDT is a coin.
		"EQUITY": "NVDA TSLA AAPL MSFT AMZN GOOGL META TSM BABA EWJ EWY PLTR COIN HOOD MSTR INTC AMD ORCL NFLX CRCL MU SNDK CRWV SKHY EWT KSTR " +
			"AVGO LLY JPM V WMT XOM UNH PFE MRNA GME QCOM AMAT MRVL SMCI LITE AAOI BE NBIS CBRS ANT SPCX QQQ TQQQ SQQQ SOXL SOXS DRAM SNXX KORU " +
			"NIO PDD JD SONY",
		"KR_EQUITY": "SAMSUNG=SMSN SKHYNIX=SKHX HYUNDAI NAVER SAMSUNGEM=SEMCO LGELECTRONICS=LGE HANMI=042700.KS",
		"HK_EQUITY": "TENCENT MINIMAX ZHIPU MEITUAN BYD KUAISHOU=1024.HK POPMART=9992.HK",
		"TW_EQUITY": "MEDIATEK FOXCONN=HONHAI",
		"CN_EQUITY": "CXMT UNITREE",
	})

	// futuresNotThese would pass for an instrument they are not.
	futuresNotThese = map[string]string{
		"GIGADEV": "HKEX 3986, GigaDevice's H share: GIGADEV here is the Shanghai A share, at another price",
		"TSMC":    "TWSE 2330, the Taipei share: TSMC here means the New York ADS (TSM), which is five of them",
	}

	// futuresOwn: stocks and ETFs priced nowhere else here. "ticker|name", or
	// "contract=Yahoo ticker|name"; a name ending in ETF, or with a multiple, is a fund.
	futuresOwn = parseFuturesOwn(map[string]string{
		"EQUITY": `ABBV|AbbVie
ACN|Accenture
ADBE|Adobe
AKAM|Akamai Technologies
ALAB|Astera Labs
AMC|AMC Entertainment
AMDL|GraniteShares 2x Long AMD
AMGN|Amgen
ANET|Arista Networks
APLD|Applied Digital
APP|AppLovin
ARM|Arm Holdings
ASML|ASML Holding
ASTS|AST SpaceMobile
AXTI|AXT Inc
BAC|Bank of America
BILL|BILL Holdings
BITO|ProShares Bitcoin ETF
BMNR|BitMine Immersion Technologies
BRKB=BRK-B|Berkshire Hathaway (Class B)
BX|Blackstone
CAT|Caterpillar
CCJ|Cameco
CEG|Constellation Energy
CIEN|Ciena
COHR|Coherent
COST|Costco
CRDO|Credo Technology
CRM|Salesforce
CRML|Critical Metals
CRWD|CrowdStrike
CSCO|Cisco
CVNA|Carvana
DDOG|Datadog
DELL|Dell Technologies
DIS|Walt Disney
DJT|Trump Media & Technology
DKNG|DraftKings
EBAY|eBay
EIDO|iShares MSCI Indonesia ETF
EQT|EQT Corporation
ETN|Eaton
EWZ|iShares MSCI Brazil ETF
FLEX|Flex
FLNC|Fluence Energy
FRHC|Freedom Holding
FTNT|Fortinet
GDX|VanEck Gold Miners ETF
GEV|GE Vernova
GLW|Corning
GPRO|GoPro
GS|Goldman Sachs
GTLB|GitLab
HD|Home Depot
HIMS|Hims & Hers Health
HPE|Hewlett Packard Enterprise
HUT|Hut 8
IBIT|iShares Bitcoin Trust ETF
IBKR|Interactive Brokers
IBM|IBM
IGV|iShares Expanded Tech-Software ETF
INTW|GraniteShares 2x Long INTC
IONQ|IonQ
IREN|IREN
IVV|iShares Core S&P 500 ETF
IWM|iShares Russell 2000 ETF
JNJ|Johnson & Johnson
KLAC|KLA
KO|Coca-Cola
LRCX|Lam Research
MARA|MARA Holdings
MCD|McDonald's
MDB|MongoDB
MDT|Medtronic
MELI|MercadoLibre
MP|MP Materials
MRK|Merck
MSTU|T-Rex 2X Long MSTR
MUU|Direxion Micron Bull 2X
NET|Cloudflare
NKE|Nike
NOK|Nokia
NOW|ServiceNow
NU|Nu Holdings
NVDL|GraniteShares 2x Long NVDA
NVO|Novo Nordisk
OKLO|Oklo
ONDS|Ondas
OXY|Occidental Petroleum
PANW|Palo Alto Networks
PATH|UiPath
PYPL|PayPal
RBLX|Roblox
RDDT|Reddit
RDW|Redwire
RIVN|Rivian
RKLB|Rocket Lab
RUM|Rumble
SHOP|Shopify
SMH|VanEck Semiconductor ETF
SMR|NuScale Power
SNOW|Snowflake
SNPS|Synopsys
SOFI|SoFi Technologies
SOXX|iShares Semiconductor ETF
SPY|SPDR S&P 500 ETF
STM|STMicroelectronics
STXX=STX|Seagate Technology
TBT|ProShares UltraShort 20+ Year Treasury (-2x)
TEAM|Atlassian
TEM|Tempus AI
TER|Teradyne
TMF|Direxion 20+ Year Treasury Bull 3X
TSLL|Direxion TSLA Bull 2X
TTWO|Take-Two Interactive
TWST|Twist Bioscience
TXN|Texas Instruments
TZA|Direxion Small Cap Bear 3X
UBER|Uber
URNM|Sprott Uranium Miners ETF
USAR|USA Rare Earth
UVXY|ProShares Ultra VIX Short-Term Futures (1.5x)
VKTX|Viking Therapeutics
VRT|Vertiv
VST|Vistra
WDC|Western Digital
XBI|SPDR S&P Biotech ETF
XLE|Energy Select Sector SPDR ETF
ZM|Zoom Communications
ZS|Zscaler`,
		"KR_EQUITY": "KODEX200=069500.KS|KODEX 200 ETF",
		"HK_EQUITY": "ZHONGJI=3308.HK|Zhongji Innolight (H share)",
		"TW_EQUITY": "ASE=3711.TW|ASE Technology (Taipei share)",
	})
)

type futuresOwnRow struct{ kind, name, yahoo string }

func parseFuturesAlso(by map[string]string) map[string][2]string { // contract's base → underlying type, symbol here
	out := map[string][2]string{}
	for kind, names := range by {
		for n := range strings.FieldsSeq(names) {
			base, symbol, renamed := strings.Cut(n, "=")
			if !renamed {
				symbol = base
			}
			out[base] = [2]string{kind, symbol}
		}
	}
	return out
}

func parseFuturesOwn(by map[string]string) map[string]futuresOwnRow {
	out := map[string]futuresOwnRow{}
	for kind, rows := range by {
		for line := range strings.Lines(rows) {
			id, name, _ := strings.Cut(strings.TrimSpace(line), "|")
			base, yahoo, renamed := strings.Cut(id, "=")
			if !renamed {
				yahoo = base
			}
			out[base] = futuresOwnRow{kind, name, yahoo}
		}
	}
	return out
}

// futuresMarkets are the underlying types offered: the ones whose sessions
// Foretrade has a calendar for. Commodities, currencies and companies not yet
// listed (PREMARKET) are left out, as PopDEX's oil and metals are.
var futuresMarkets = map[string]Listing{
	"EQUITY":    {Region: "us", SessionVenue: NYSE, LocalCurrency: "USD"},
	"KR_EQUITY": {Region: "asia", SessionVenue: KRX, LocalCurrency: "KRW"},
	"HK_EQUITY": {Region: "asia", SessionVenue: HKEX, LocalCurrency: "HKD"},
	"TW_EQUITY": {Region: "asia", SessionVenue: TWSE, LocalCurrency: "TWD"},
	"CN_EQUITY": {Region: "asia", SessionVenue: SSE, LocalCurrency: "CNY"},
}

var (
	futuresSymbol = regexp.MustCompile(`^[A-Z][0-9A-Z]{0,14}$`)
	// quantoSymbol: HK0700USDT is priced in Hong Kong dollars and settled as if they were USDT.
	quantoSymbol = regexp.MustCompile(`^HK[0-9]+$`)
)

// FuturesInstrument is a Binance contract as an instrument here.
type FuturesInstrument struct {
	AssetInfo
	Contract  FuturesContract
	Confirmed bool // Foretrade knows which share or fund it tracks
}

// Of is the instrument here it is another venue for, "" for one priced nowhere else.
func (f FuturesInstrument) Of() string {
	if of := OfInstrument(f.Symbol); of != f.Symbol {
		return of
	}
	return ""
}

// current reports that Binance lists it for trading, as far as is known at now.
func (f FuturesInstrument) current(now time.Time) bool {
	return f.Contract.Status == futuresTrading && now.Sub(f.Contract.AsOf) < futuresCurrent
}

// futuresInstrument is what c is here, or why it is not offered.
func futuresInstrument(c FuturesContract) (f FuturesInstrument, why string) {
	market, known := futuresMarkets[c.UnderlyingType]
	named := func(symbol string) (AssetInfo, bool) {
		if i := slices.IndexFunc(Universe, func(a AssetInfo) bool { return a.Symbol == symbol }); i >= 0 {
			return Universe[i], true
		}
		return lookupListed(symbol)
	}
	switch {
	case !c.TradFi():
		return f, "a coin"
	case !known:
		return f, "no session calendar for " + c.UnderlyingType
	case c.Quote != "USDT" || c.Margin != "USDT" || c.Contract != c.Base+"USDT":
		return f, "not the USDT contract"
	case quantoSymbol.MatchString(c.Base):
		return f, "priced in Hong Kong dollars, settled as if they were USDT"
	case futuresNotThese[c.Base] != "":
		return f, futuresNotThese[c.Base]
	}
	f = FuturesInstrument{Contract: c, Confirmed: true, AssetInfo: AssetInfo{Pair: binanceFuturesPrefix + c.Contract, Class: Stock, Venue: BinanceFuturesVenue}}
	if also, ok := futuresAlso[c.Base]; ok {
		if also[0] != c.UnderlyingType {
			return f, fmt.Sprintf("Binance calls it %s, not %s as expected of %s", c.UnderlyingType, also[0], also[1])
		}
		a, ok := named(also[1])
		if !ok {
			return f, also[1] + " is not an instrument here"
		}
		f.Symbol, f.Name, f.Class, f.Listing = a.Symbol+atBinance, a.Name, a.Class, a.Listing
		return f, ""
	}
	if _, taken := named(cmp.Or(aliases[c.Base], c.Base)); taken || !futuresSymbol.MatchString(c.Base) {
		return f, "its name is another instrument's here, or no ticker"
	}
	l := market
	f.Symbol, f.Listing = c.Base, &l
	own, ok := futuresOwn[c.Base]
	if !ok || own.kind != c.UnderlyingType {
		f.Confirmed = false
		f.Name = c.Base + " (unconfirmed)"
		l.Underlying = "Binance " + c.Contract + ": Foretrade has not confirmed which share or fund it tracks"
		return f, ""
	}
	f.Name, l.Yahoo = own.name, own.yahoo
	what := "share"
	if strings.HasSuffix(own.name, "ETF") || leveragedFund.MatchString(own.name) {
		what = "fund"
	}
	switch c.UnderlyingType {
	case "EQUITY":
		l.Underlying = "US-listed " + what + " " + own.yahoo
	default:
		code, _, _ := strings.Cut(own.yahoo, ".")
		l.Underlying = fmt.Sprintf("%s %s %s, %s→USD by Binance", l.SessionVenue, code, what, l.LocalCurrency)
	}
	return f, ""
}

var leveragedFund = regexp.MustCompile(`(?i)\b[0-9.]+x\b`)

// futuresRegistry is every Binance contract offered, by symbol.
type futuresRegistry struct {
	list []FuturesInstrument // by symbol
	by   map[string]int
}

var futuresInForce atomic.Pointer[futuresRegistry]

func setFutures(rows []FuturesInstrument) {
	rows = slices.Clone(rows)
	slices.SortFunc(rows, func(a, b FuturesInstrument) int { return cmp.Compare(a.Symbol, b.Symbol) })
	r := &futuresRegistry{rows, make(map[string]int, len(rows))}
	for i, f := range rows {
		r.by[f.Symbol] = i
	}
	futuresInForce.Store(r)
}

// FuturesInstruments is every Binance contract offered now, by symbol.
func FuturesInstruments() []FuturesInstrument {
	if r := futuresInForce.Load(); r != nil {
		return slices.Clone(r.list)
	}
	return nil
}

// FuturesOf is the Binance contract behind symbol ("NVDA@BINANCE", "KO").
func FuturesOf(symbol string) (FuturesInstrument, bool) {
	if r := futuresInForce.Load(); r != nil {
		if i, ok := r.by[symbol]; ok {
			return r.list[i], true
		}
	}
	return FuturesInstrument{}, false
}

// lookupVenue is the venue row of an upper-case symbol.
func lookupVenue(symbol string) (AssetInfo, bool) {
	if of, at, ok := strings.Cut(symbol, "@"); ok {
		symbol = cmp.Or(aliases[of], of) + "@" + at
	}
	f, ok := FuturesOf(symbol)
	return f.AssetInfo, ok
}

// currentFutures are the stocks and funds only Binance prices here, while it lists them.
func currentFutures() (out []AssetInfo) {
	now := time.Now()
	for _, f := range FuturesInstruments() {
		if f.Of() == "" && f.current(now) {
			out = append(out, f.AssetInfo)
		}
	}
	return out
}

// RestoreFutures puts a stored copy of Binance's contracts in force until
// RefreshFutures reads the list again, so what is held in them keeps its name
// and terms while Binance can't be reached.
func RestoreFutures(contracts []FuturesContract) {
	var rows []FuturesInstrument
	for _, c := range contracts {
		if f, why := futuresInstrument(c); why == "" {
			rows = append(rows, f)
		}
	}
	setFutures(rows)
}

// RefreshFutures reads Binance's contracts and puts the ones Foretrade offers
// in force. It returns them, for storing, and how many could not be compared
// with the price here and wait for the next read. A contract already in force
// stays when Binance drops it, marked as no longer trading, so a position in
// it can still be looked up.
func (c *Client) RefreshFutures(ctx context.Context) (offered []FuturesContract, waiting int, err error) {
	if c.Futures == nil {
		return nil, 0, errors.New("binance futures are off")
	}
	contracts, err := c.Futures.Contracts(ctx)
	if err != nil {
		return nil, 0, err
	}
	marks, _, err := c.Futures.Marks(ctx, assetsTTL)
	if err != nil {
		return nil, 0, err
	}
	here := map[string]float64{}
	if assets, err := c.Assets(ctx); err != nil {
		slog.Warn("market: no prices to compare Binance's stock contracts with", "err", err)
	} else {
		for _, a := range assets {
			here[a.Symbol] = a.Price
		}
	}
	rows, skipped := map[string]FuturesInstrument{}, map[string]string{}
	for _, x := range contracts {
		f, why := futuresInstrument(x)
		if _, before := FuturesOf(f.Symbol); why == "" && f.Of() != "" && !before {
			there := marks[x.Contract].Mark
			switch price := here[f.Of()]; {
			case !(price > 0) || !(there > 0):
				waiting++
				why = "no price to compare it with yet"
			case math.Abs(there/price-1) > futuresApart:
				why = fmt.Sprintf("Binance's mark %s is too far from %s's price here %s to be the same share",
					strconv.FormatFloat(there, 'g', 6, 64), f.Of(), strconv.FormatFloat(price, 'g', 6, 64))
			}
		}
		if why != "" {
			if x.TradFi() {
				skipped[x.Contract] = why
			}
			continue
		}
		rows[f.Symbol] = f
	}
	for _, f := range FuturesInstruments() {
		if _, listed := rows[f.Symbol]; !listed && skipped[f.Contract.Contract] == "" {
			if f.Contract.Status == futuresTrading {
				f.Contract.Status = "DELISTED"
			}
			rows[f.Symbol] = f
		}
	}
	list := slices.Collect(maps.Values(rows))
	setFutures(list)
	c.assets.expire() // the snapshot of a moment ago lacks them
	other, unconfirmed := 0, 0
	for _, f := range list {
		offered = append(offered, f.Contract)
		if f.Of() != "" {
			other++
		} else if !f.Confirmed {
			unconfirmed++
		}
	}
	slices.SortFunc(offered, func(a, b FuturesContract) int { return cmp.Compare(a.Contract, b.Contract) })
	slog.Info("market: binance stock perps", "also priced elsewhere", other, "only there", len(list)-other, "of them unconfirmed", unconfirmed, "left out", len(skipped))
	for _, name := range slices.Sorted(maps.Keys(skipped)) {
		slog.Debug("market: binance contract left out", "contract", name, "why", skipped[name])
	}
	return offered, waiting, nil
}

// futuresQuotes is the Binance rows of Assets, nil when it is off, offers nothing or fails.
func (c *Client) futuresQuotes(ctx context.Context, fresh bool) map[string]Asset {
	rows := FuturesInstruments()
	if c.Futures == nil || len(rows) == 0 {
		return nil
	}
	ttl := assetsTTL
	if fresh {
		ttl = 0
	}
	marks, _, err := c.Futures.Marks(ctx, ttl)
	if err != nil {
		return nil // the source said why once, when its state changed
	}
	out := make(map[string]Asset, len(rows))
	for _, f := range rows {
		m, ok := marks[f.Contract.Contract]
		if !ok {
			continue
		}
		as, ok := perpAsset(f.AssetInfo, m.ctx(f.Contract, 0))
		if !ok {
			continue
		}
		if m.Low24h > 0 && m.High24h >= m.Low24h {
			as.High24h, as.Low24h, as.Range24hSource = max(m.High24h, as.Price), min(m.Low24h, as.Price), "ticker"
		}
		as.Halted = f.Contract.Status != futuresTrading
		out[f.Symbol] = as
	}
	return out
}

// ctx is the mark in the shape of a Hyperliquid market's numbers, whose funding is per hour.
func (m FuturesMark) ctx(c FuturesContract, openInterest float64) perpCtx {
	text := func(x float64) string { return strconv.FormatFloat(x, 'f', -1, 64) }
	premium := 0.0
	if m.Index > 0 {
		premium = m.Mark/m.Index - 1
	}
	return perpCtx{Funding: text(m.FundingRate / float64(max(c.FundingHours, 1))), OpenInterest: text(openInterest), Premium: text(premium),
		MarkPx: text(m.Mark), PrevDayPx: text(m.Open24h), DayNtlVlm: text(m.Volume24hUsd)}
}

// futuresDerivatives is Binance's own context for a, nil when it does not price it.
func (c *Client) futuresDerivatives(ctx context.Context, a AssetInfo) (*Derivatives, error) {
	f, ok := FuturesOf(a.Symbol)
	if !ok || c.Futures == nil {
		return nil, nil
	}
	marks, at, err := c.Futures.Marks(ctx, assetsTTL)
	if err != nil {
		return nil, err
	}
	m, ok := marks[f.Contract.Contract]
	if !ok {
		return nil, nil
	}
	open, err := c.Futures.OpenInterest(ctx, f.Contract.Contract)
	if err != nil && !errors.Is(err, ErrVenueUnavailable) {
		slog.Warn("market: binance open interest", "contract", f.Contract.Contract, "err", err)
	}
	d, ok := derivativesOf(a.Symbol, "Binance", m.ctx(f.Contract, open), at)
	if !ok {
		return nil, nil
	}
	d.FundingIntervalHours = f.Contract.FundingHours
	if !m.NextFunding.IsZero() {
		d.NextFundingAt = &m.NextFunding
	}
	return &d, nil
}

// FuturesClosed reports that Binance's contracts are off here, or that Binance
// turns this server away: what is asked of it is not a matter of trying again soon.
func (c *Client) FuturesClosed() bool {
	if c.Futures == nil {
		return true
	}
	state := c.Futures.Status().State
	return state == FuturesRestricted || state == FuturesRefused
}

// FuturesFunding is what a Binance contract settled from the hour from through
// the hour to, oldest first: only the hours it settled at, every 4 or 8, each
// with the whole rate charged then, a dividend's special rate included.
func (c *Client) FuturesFunding(ctx context.Context, a AssetInfo, from, to time.Time) (rates []FundingRate, err error) {
	if c.Futures == nil {
		return nil, fmt.Errorf("%w: binance futures are off", ErrVenueUnavailable)
	}
	if hours := to.Sub(from).Hours(); hours < 0 || hours >= maxFundingHours {
		return nil, fmt.Errorf("funding history of %v hours", hours)
	}
	rows, err := c.Futures.Funding(ctx, a.FuturesContractName(), from, to.Add(time.Minute)) // a rate is stamped just after its hour
	if err != nil {
		return nil, err
	}
	for _, r := range rows {
		hour := r.At.Truncate(time.Hour)
		if n := len(rates); n > 0 && rates[n-1].Hour.Equal(hour) {
			rates[n-1].Rate += r.Rate
		} else {
			rates = append(rates, FundingRate{Hour: hour, Rate: r.Rate})
		}
	}
	return rates, nil
}

// futuresFundingHourly is FundingHistory of a Binance contract: each
// settlement spread evenly over the hours it was for, so its rates compare with
// the venues that settle hourly. The hours since the last one are absent.
func (c *Client) futuresFundingHourly(ctx context.Context, a AssetInfo, from, to time.Time) (rates []FundingRate, listed bool, err error) {
	settled, err := c.FuturesFunding(ctx, a, from, to)
	if err != nil {
		return nil, true, err
	}
	every := 8
	if f, ok := FuturesOf(a.Symbol); ok && f.Contract.FundingHours > 0 {
		every = f.Contract.FundingHours
	}
	last := time.Time{}
	for _, s := range settled {
		hours := every
		if gap := int(s.Hour.Sub(last).Hours()); !last.IsZero() && gap < hours {
			hours = gap // the interval was shorter then
		}
		for h := hours - 1; h >= 0; h-- {
			if at := s.Hour.Add(-time.Duration(h) * time.Hour); !at.Before(from) {
				rates = append(rates, FundingRate{Hour: at, Rate: s.Rate / float64(hours)})
			}
		}
		last = s.Hour
	}
	return rates, true, nil
}

// VenueRow reports a row outside the named universe that a perp venue prices.
func (a Asset) VenueRow() bool {
	return a.Venue == BinanceFuturesVenue || strings.Contains(a.Symbol, "@")
}

// futuresAssets are the priced venue rows, by symbol.
func futuresAssets(rows map[string]Asset) []Asset {
	return slices.SortedFunc(maps.Values(rows), func(a, b Asset) int { return cmp.Compare(a.Symbol, b.Symbol) })
}
