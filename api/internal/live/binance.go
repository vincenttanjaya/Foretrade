package live

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"math"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/vincenttanjaya/Foretrade/api/internal/live/readonly"
	"github.com/vincenttanjaya/Foretrade/api/internal/market"
)

// binance reads a USDⓈ-M futures account with the user's own read-only key.
// Coin-margined contracts, options and portfolio margin have other addresses
// and are not read.
//
// From documentation, not seen live: the paths, fields, weights and limits are
// those of Binance's own SDK (binance-sdk-derivatives-trading-usds-futures
// 19.1.0, whose method descriptions repeat developers.binance.com). Whether a
// key with "Enable Reading" alone may read futures is not settled by any of
// it; adding an account finds out.
type binance struct {
	ask    *readonly.Client
	market *market.Client
	key    readonly.Key
	seen   []held // what Positions found: the orders and trades to ask for
	before []held // what the last read found
}

const (
	binanceTrades = 1000 // rows a page of userTrades and income, their maximum
	// userTrades takes 7 days at most, less an hour to be clearly inside.
	binanceSpan = 7*24*time.Hour - time.Hour
	// Above this many symbols one request for all orders is cheaper than one each.
	binanceOneByOne = 20
)

func (b *binance) get(ctx context.Context, e readonly.Endpoint, q url.Values, out any) (time.Time, error) {
	return b.ask.Get(ctx, e, b.key, q, out)
}

func (b *binance) span() time.Duration { return binanceSpan }

func broken(venue, what string) error {
	return fmt.Errorf("%w: %s: malformed %s", market.ErrUpstream, venue, what)
}

// binanceSymbol is Foretrade's symbol for a contract: the row of a stock perp
// priced at Binance itself, or a coin. Anything else keeps its own name, also
// a stock while Foretrade does not know Binance's list.
func binanceSymbol(contract string) string {
	for _, f := range market.FuturesInstruments() {
		if f.Contract.Contract == contract {
			return f.Symbol
		}
	}
	return cmp.Or(coin(contract), contract)
}

// coin is the coin of a dollar contract on it, "" when it is no coin Foretrade
// has: SPXUSDT, a coin at both exchanges, is not the index.
func coin(contract string) string {
	base, ok := strings.CutSuffix(contract, "USDC")
	if ok {
		contract = base + "USDT"
	}
	for _, a := range market.Universe {
		if a.Class == market.Crypto && a.Pair == contract {
			return a.Symbol
		}
	}
	return ""
}

// dollarOf is the dollar a contract is settled in, "" when it is no dollar.
// One with an end day has it after a line: BTCUSDT_270326.
func dollarOf(contract string) (asset string) {
	contract, _, _ = strings.Cut(contract, "_")
	for _, d := range dollars {
		if len(d) > len(asset) && strings.HasSuffix(contract, d) {
			asset = d
		}
	}
	return asset
}

func (b *binance) Overview(ctx context.Context) (o overview, at time.Time, err error) {
	var config struct{ MultiAssetsMargin *bool }
	if _, err := b.get(ctx, readonly.BinanceConfig, nil, &config); err != nil {
		return o, at, err
	}
	var d struct {
		TotalMarginBalance, AvailableBalance, TotalCrossWalletBalance, TotalCrossUnPnl string
		Assets                                                                         []struct{ Asset, MarginBalance, AvailableBalance, CrossWalletBalance, CrossUnPnl, MaintMargin string }
		Positions                                                                      []struct{ Symbol, IsolatedMargin, IsolatedWallet, MaintMargin string }
	}
	if at, err = b.get(ctx, readonly.BinanceAccount, nil, &d); err != nil {
		return o, at, err
	}
	n := numbers{true}
	if config.MultiAssetsMargin == nil || d.TotalMarginBalance == "" {
		return o, at, broken("binance", "account")
	}
	// Maintenance of the isolated positions, by the asset they are in: their margin stands apart.
	apart, all := map[string]float64{}, 0.0
	for _, p := range d.Positions {
		m := n.of(p.MaintMargin)
		if n.of(p.IsolatedMargin) != 0 || n.of(p.IsolatedWallet) != 0 {
			apart[dollarOf(p.Symbol)] += m
			continue
		}
		all += m
	}
	ratio, free := 0.0, 0.0
	used := func(maintenance, behind float64) {
		switch {
		case maintenance <= 1e-9:
		case behind <= 0:
			ratio = max(ratio, 10) // nothing is left behind it
		default:
			ratio = max(ratio, maintenance/behind)
		}
	}
	if *config.MultiAssetsMargin { // every asset stands behind every position, in dollars
		o.Equity, free = n.of(d.TotalMarginBalance), n.of(d.AvailableBalance)
		used(all, n.of(d.TotalCrossWalletBalance)+n.of(d.TotalCrossUnPnl))
	} else { // USDT stands behind USDT contracts and USDC behind USDC ones: the worse one counts. Another coin lying there backs nothing.
		for _, a := range d.Assets {
			if !slices.Contains(dollars, a.Asset) {
				continue
			}
			if v := n.of(a.MarginBalance); v != 0 {
				o.OneDollar = o.Equity == 0
				o.Equity += v
			}
			free += n.of(a.AvailableBalance)
			used(n.of(a.MaintMargin)-apart[a.Asset], n.of(a.CrossWalletBalance)+n.of(a.CrossUnPnl))
		}
	}
	o.FreeMargin, o.MarginRatio = &free, &ratio
	if !n.ok {
		return o, at, broken("binance", "account")
	}
	return o, at, nil
}

func (b *binance) Positions(ctx context.Context) ([]held, error) {
	var rows []struct {
		Symbol, PositionSide, PositionAmt, EntryPrice, MarkPrice, UnRealizedProfit, LiquidationPrice string
		IsolatedWallet, PositionInitialMargin, MarginAsset                                           string
		UpdateTime                                                                                   int64
	}
	if _, err := b.get(ctx, readonly.BinancePositions, nil, &rows); err != nil {
		return nil, err
	}
	type setting struct {
		Symbol, MarginType string
		Leverage           float64
	}
	settings, asked := map[string]setting{}, false
	out := []held{}
	for _, r := range rows {
		n := numbers{true}
		h := held{VenueSymbol: r.Symbol, Symbol: binanceSymbol(r.Symbol), Side: strings.ToLower(r.PositionSide), Hedged: r.PositionSide != "BOTH", Qty: n.of(r.PositionAmt), Entry: n.of(r.EntryPrice)}
		if h.Qty == 0 && n.ok {
			continue // only orders wait there
		}
		if !h.Hedged {
			if h.Side = Long; h.Qty < 0 {
				h.Side = Short
			}
		}
		h.Qty = math.Abs(h.Qty)
		mark, unrealized, liquidation, wallet, initial := n.of(r.MarkPrice), n.of(r.UnRealizedProfit), n.of(r.LiquidationPrice), n.of(r.IsolatedWallet), n.of(r.PositionInitialMargin)
		if !n.ok || r.Symbol == "" || h.Entry <= 0 || mark <= 0 || h.Side != Long && h.Side != Short {
			return nil, broken("binance", "position")
		}
		if !asked { // positionRisk has neither the leverage nor the margin mode
			var list []setting
			if _, err := b.get(ctx, readonly.BinanceSymbols, nil, &list); err != nil {
				return nil, err
			}
			for _, s := range list {
				settings[s.Symbol] = s
			}
			asked = true
		}
		if s := settings[r.Symbol]; s.Leverage > 0 {
			h.Leverage = &s.Leverage
		}
		h.MarginMode = map[string]string{"CROSSED": "cross", "ISOLATED": "isolated"}[strings.ToUpper(settings[r.Symbol].MarginType)]
		if wallet != 0 {
			h.MarginMode = "isolated"
		}
		margin := initial
		if h.MarginMode == "isolated" {
			margin = wallet // without the open profit, as elsewhere
		}
		if margin > 0 {
			h.Margin = &margin
		}
		if liquidation > 0 {
			h.Liquidation = &liquidation
		}
		if r.UpdateTime > 0 {
			h.UpdatedAt = new(time.UnixMilli(r.UpdateTime).UTC())
		}
		if slices.Contains(dollars, r.MarginAsset) { // ETHBTC, say, is priced in bitcoin: its worth in dollars is unknown here
			h.Mark, h.Unrealized, h.Rate = &mark, &unrealized, b.rate(ctx, r.Symbol)
		}
		out = append(out, h)
	}
	b.seen = out
	return out, nil
}

// rate is the hourly funding rate of a contract, from the public prices
// Foretrade reads at Binance anyway; nil when those are off or silent.
func (b *binance) rate(ctx context.Context, contract string) *float64 {
	if b.market == nil || b.market.Futures == nil {
		return nil
	}
	marks, _, err := b.market.Futures.Marks(ctx, time.Minute)
	m, ok := marks[contract]
	if err != nil || !ok {
		return nil
	}
	list, err := b.market.Futures.Contracts(ctx)
	i := slices.IndexFunc(list, func(c market.FuturesContract) bool { return c.Contract == contract })
	if err != nil || i < 0 || list[i].FundingHours < 1 {
		return nil
	}
	return new(m.FundingRate / float64(list[i].FundingHours))
}

// binanceOrder is a resting order: an ordinary one, or since December 2025 a
// conditional one, which lives apart as an "algo order".
type binanceOrder struct {
	Symbol, Side, PositionSide     string
	Type, OrigQty, ExecutedQty     string // ordinary
	StopPrice, Price               string
	OrderType, Quantity            string // conditional
	AlgoType, AlgoStatus           string
	TriggerPrice                   string
	TpTriggerPrice, SlTriggerPrice string
	ReduceOnly, ClosePosition      bool
}

func (b *binance) Stops(ctx context.Context) ([]exit, error) {
	symbols := symbolsHeld(b.seen)
	if len(symbols) == 0 {
		return []exit{}, nil
	}
	if len(symbols) > binanceOneByOne {
		symbols = []string{""}
	}
	out := []exit{}
	for _, symbol := range symbols {
		q := url.Values{}
		if symbol != "" {
			q.Set("symbol", symbol)
		}
		for _, e := range []readonly.Endpoint{readonly.BinanceOrders, readonly.BinanceAlgoOrders} {
			var rows []binanceOrder
			if _, err := b.get(ctx, e, q, &rows); err != nil {
				return nil, err
			}
			for _, r := range rows {
				xs, err := b.exits(r)
				if err != nil {
					return nil, err
				}
				out = append(out, xs...)
			}
		}
	}
	return out, nil
}

func symbolsHeld(lists ...[]held) []string {
	out := []string{}
	for _, h := range slices.Concat(lists...) {
		out = append(out, h.VenueSymbol)
	}
	slices.Sort(out)
	return slices.Compact(out)
}

// exits are the stop and target r is for a position held: none when it opens
// or adds to one, and an exit without a price when it can't be told.
func (b *binance) exits(r binanceOrder) ([]exit, error) {
	n := numbers{true}
	x := exit{VenueSymbol: r.Symbol, OrderSide: strings.ToLower(r.Side)}
	unknown := []exit{{VenueSymbol: r.Symbol}}
	if side := strings.ToLower(r.PositionSide); side == Long || side == Short {
		x.PositionSide = side
	}
	i := slices.IndexFunc(b.seen, func(h held) bool { return h.closedBy(x) })
	if i < 0 {
		return nil, nil // it is no exit of anything held
	}
	kind := cmp.Or(r.OrderType, r.Type)
	conditional := r.OrderType != "" || r.AlgoType != ""
	// In hedge mode the side tells; in one-way mode only these two say that it can't turn the position around.
	if !r.ClosePosition && !r.ReduceOnly && !b.seen[i].Hedged {
		if kind == "LIMIT" {
			return nil, nil
		}
		return unknown, nil
	}
	if !r.ClosePosition {
		if x.Qty = n.of(r.Quantity); !conditional {
			x.Qty = n.of(r.OrigQty) - n.of(r.ExecutedQty)
		}
		if n.ok && x.Qty <= 0 {
			return unknown, nil
		}
	}
	price := n.of(r.StopPrice)
	if conditional {
		price = n.of(r.TriggerPrice)
	}
	both := []exit{}
	add := func(price float64, target bool) {
		if price > 0 {
			x.Price, x.Target = price, target
			both = append(both, x)
		}
	}
	switch {
	case conditional && r.AlgoStatus != "" && r.AlgoStatus != "NEW": // it is triggering now, or is something new
	case kind == "STOP" || kind == "STOP_MARKET":
		add(price, false)
	case kind == "TAKE_PROFIT" || kind == "TAKE_PROFIT_MARKET":
		add(price, true)
	case kind == "LIMIT" && !conditional:
		add(n.of(r.Price), true)
	case kind == "TRAILING_STOP_MARKET": // its price moves with the market
	default:
		add(n.of(r.SlTriggerPrice), false)
		add(n.of(r.TpTriggerPrice), true)
	}
	if !n.ok {
		return nil, broken("binance", "order")
	}
	if len(both) == 0 {
		return unknown, nil
	}
	return both, nil
}

// between is a window as Binance takes it.
func (b *binance) between(from, to time.Time) url.Values {
	return url.Values{"startTime": {strconv.FormatInt(from.UnixMilli(), 10)}, "endTime": {strconv.FormatInt(to.UnixMilli(), 10)}, "limit": {strconv.Itoa(binanceTrades)}}
}

// trades is where Fills stands in a window. userTrades wants a symbol and
// Binance has no list of the ones traded, so the income is read first: every
// commission and every result names its symbol.
type trades struct {
	Income  int64    `json:"i,omitempty"` // the income is still being read, from here
	Symbols []string `json:"s,omitempty"` // to ask for, the first one now
	From    int64    `json:"f,omitempty"` // its next trade's id, after a full page
}

// Fills can miss one kind of trade: one that cost no fee and won or lost
// nothing, in a contract that is no longer held when its week is read.
func (b *binance) Fills(ctx context.Context, from, to time.Time, cursor string) ([]Fill, string, error) {
	at := trades{Income: from.UnixMilli(), Symbols: symbolsHeld(b.seen, b.before)} // one just closed may not be in the income yet
	if cursor != "" {
		at = trades{}
		if err := json.Unmarshal([]byte(cursor), &at); err != nil {
			return nil, "", err
		}
	}
	next := func(at trades) string {
		if at.Income == 0 && len(at.Symbols) == 0 {
			return ""
		}
		text, _ := json.Marshal(at)
		return string(text)
	}
	if at.Income > 0 {
		var rows []struct {
			Symbol string
			Time   int64
		}
		if _, err := b.get(ctx, readonly.BinanceIncome, b.between(time.UnixMilli(at.Income), to), &rows); err != nil {
			return nil, "", err
		}
		last := int64(0)
		for _, r := range rows {
			if last = max(last, r.Time); r.Symbol != "" {
				at.Symbols = append(at.Symbols, r.Symbol)
			}
		}
		slices.Sort(at.Symbols)
		at.Symbols = slices.Compact(at.Symbols)
		if len(rows) < binanceTrades {
			last = 0
		} else if last <= at.Income {
			last = at.Income + 1 // a thousand rows in one moment
		}
		at.Income = last
		return nil, next(at), nil
	}
	if len(at.Symbols) == 0 {
		return nil, "", nil
	}
	symbol := at.Symbols[0]
	q := b.between(from, to)
	if at.From > 0 { // an id and times don't go together
		q = url.Values{"fromId": {strconv.FormatInt(at.From, 10)}, "limit": {strconv.Itoa(binanceTrades)}}
	}
	q.Set("symbol", symbol)
	var rows []struct {
		ID, OrderID, Time                                                                int64
		Symbol, Side, PositionSide, Price, Qty, Commission, CommissionAsset, RealizedPnl string
		MarginAsset                                                                      string
		Maker                                                                            *bool
	}
	if _, err := b.get(ctx, readonly.BinanceTrades, q, &rows); err != nil {
		return nil, "", err
	}
	out, last, past := make([]Fill, 0, len(rows)), int64(0), false
	for _, r := range rows {
		n := numbers{true}
		f := Fill{ExtID: symbol + ":" + strconv.FormatInt(r.ID, 10), // an id counts within its symbol
			Symbol: binanceSymbol(symbol), VenueSymbol: symbol, Side: strings.ToLower(r.Side), PositionSide: strings.ToLower(r.PositionSide), Qty: n.of(r.Qty), Price: n.of(r.Price),
			Fee: n.of(r.Commission), FeeAsset: r.CommissionAsset, OrderID: strconv.FormatInt(r.OrderID, 10), Maker: r.Maker, At: time.UnixMilli(r.Time).UTC()}
		if f.PositionSide != Long && f.PositionSide != Short {
			f.PositionSide = ""
		}
		if r.RealizedPnl != "" {
			f.RealizedPnl = new(n.of(r.RealizedPnl))
		}
		if !n.ok || r.Symbol != symbol || r.ID <= 0 || r.Time <= 0 || f.Qty <= 0 || f.Price <= 0 || f.Side != "buy" && f.Side != "sell" {
			return nil, "", broken("binance", "trade")
		}
		if last = max(last, r.ID); f.At.After(to) {
			past = true
			continue
		}
		if slices.Contains(dollars, cmp.Or(r.MarginAsset, dollarOf(symbol), "none")) { // the price and result of ETHBTC are in bitcoin
			out = append(out, f)
		}
	}
	if at.From = 0; len(rows) >= binanceTrades && !past {
		at.From = last + 1
	} else {
		at.Symbols = at.Symbols[1:]
	}
	return out, next(at), nil
}

// binanceFunding are the kinds of income that are funding; the second is what
// a stock contract charges for a dividend.
var binanceFunding = []string{"FUNDING_FEE", "SPECIAL_FUNDING_FEE"}

// Funding says neither the rate nor the size it was paid on: Binance's income does not.
func (b *binance) Funding(ctx context.Context, from, to time.Time, cursor string) ([]Funding, string, error) {
	kind, start := binanceFunding[0], from
	if k, ms, ok := strings.Cut(cursor, " "); ok {
		v, err := strconv.ParseInt(ms, 10, 64)
		if err != nil || !slices.Contains(binanceFunding, k) {
			return nil, "", broken("binance", "place in the funding")
		}
		kind, start = k, time.UnixMilli(v)
	}
	q := b.between(start, to)
	q.Set("incomeType", kind)
	var rows []struct {
		Symbol, IncomeType, Income, Asset string
		Time                              int64
		TranID                            json.Number
	}
	if _, err := b.get(ctx, readonly.BinanceIncome, q, &rows); err != nil {
		return nil, "", err
	}
	out, last := make([]Funding, 0, len(rows)), int64(0)
	for _, r := range rows {
		n := numbers{true}
		f := Funding{ExtID: kind + ":" + r.TranID.String() + ":" + r.Symbol, // unique within its kind
			Symbol: binanceSymbol(r.Symbol), VenueSymbol: r.Symbol, Amount: n.of(r.Income), At: time.UnixMilli(r.Time).UTC()}
		if !n.ok || r.Symbol == "" || r.IncomeType != kind || r.Income == "" || r.TranID == "" || r.Time <= 0 {
			return nil, "", broken("binance", "funding payment")
		}
		last = max(last, r.Time)
		if slices.Contains(dollars, r.Asset) { // one in bitcoin (ETHBTC) can't be added to the others
			out = append(out, f)
		}
	}
	if len(rows) >= binanceTrades {
		if last <= start.UnixMilli() {
			last = start.UnixMilli() + 1
		}
		return out, kind + " " + strconv.FormatInt(last, 10), nil
	}
	if i := slices.Index(binanceFunding, kind) + 1; i < len(binanceFunding) {
		return out, binanceFunding[i] + " " + strconv.FormatInt(from.UnixMilli(), 10), nil
	}
	return out, "", nil
}
