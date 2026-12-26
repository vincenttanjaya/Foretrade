package live

import (
	"cmp"
	"context"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/vincenttanjaya/Foretrade/api/internal/live/readonly"
)

// bitget reads a USDT-M futures account with the user's own read-only key.
// Bitget has two kinds of account with paths of their own: the classic one
// (v2, here) and the unified trading account it moves everybody to (v3,
// bitget_unified.go). USDC-M and coin-margined contracts are not read.
//
// From documentation, not seen live: paths, fields and limits are those of
// www.bitget.com/api-doc and of the SDKs written from it (BitgetLimited/
// v3-bitget-api-sdk, npm bitget-api 3.4.1). What they leave open is left
// unknown here and said so where it is.
type bitget struct {
	ask  *readonly.Client
	key  readonly.Key
	seen []held
}

const (
	bitgetPage    = 100
	bitgetSpan    = 7*24*time.Hour - time.Hour // fills take more, the bills do not say; clearly inside, as at Binance
	bitgetProduct = "USDT-FUTURES"
)

func (b *bitget) get(ctx context.Context, e readonly.Endpoint, q url.Values, out any) (time.Time, error) {
	return b.ask.Get(ctx, e, b.key, q, out)
}

func (b *bitget) span() time.Duration { return bitgetSpan }

// bitgetStocks are the stock contracts Bitget's own guides and announcements
// name with the company they follow. It lists more; those keep Bitget's name
// here until somebody has looked, because a ticker alone does not say what a
// contract follows.
var bitgetStocks = map[string]string{
	"AAPLUSDT": "AAPL", "AMZNUSDT": "AMZN", "COINUSDT": "COIN", "CRCLUSDT": "CRCL", "GMEUSDT": "GME", "GOOGLUSDT": "GOOGL", "HOODUSDT": "HOOD",
	"METAUSDT": "META", "MSTRUSDT": "MSTR", "NVDAUSDT": "NVDA", "ORCLUSDT": "ORCL", "TSLAUSDT": "TSLA",
}

// bitgetSymbol is Foretrade's symbol for a contract, else the contract.
func bitgetSymbol(contract string) string {
	return cmp.Or(bitgetStocks[contract], coin(contract), contract)
}

func (b *bitget) Overview(ctx context.Context) (o overview, at time.Time, err error) {
	var rows []struct {
		MarginCoin, AccountEquity, CrossedMaxAvailable, CrossedRiskRate, AssetMode string
		UnionTotalMagin, UnionAvailable, UnionMm                                   string // spelled as it answers
	}
	if at, err = b.get(ctx, readonly.BitgetAccounts, url.Values{"productType": {bitgetProduct}}, &rows); err != nil {
		return o, at, err
	}
	for _, r := range rows {
		if r.MarginCoin != "USDT" {
			continue
		}
		n := numbers{true}
		free, ratio, equity := n.of(r.CrossedMaxAvailable), n.of(r.CrossedRiskRate), r.AccountEquity
		if r.AssetMode == "union" { // other coins stand behind the positions too
			equity, free, ratio = r.UnionTotalMagin, n.of(r.UnionAvailable), 0
			if all, m := n.of(equity), n.of(r.UnionMm); all > 0 {
				ratio = m / all
			}
		}
		o = overview{Equity: n.of(equity), FreeMargin: &free, MarginRatio: &ratio, OneDollar: r.AssetMode == "single"}
		if !n.ok || equity == "" {
			return o, at, broken("bitget", "account")
		}
		return o, at, nil
	}
	return o, at, errNoAccount
}

func (b *bitget) Positions(ctx context.Context) ([]held, error) {
	var rows []struct {
		Symbol, HoldSide, MarginSize, Total, Leverage, OpenPriceAvg, MarginMode, PosMode string
		UnrealizedPL, LiquidationPrice, MarkPrice, CTime, UTime                          string
	}
	if _, err := b.get(ctx, readonly.BitgetPositions, url.Values{"productType": {bitgetProduct}, "marginCoin": {"USDT"}}, &rows); err != nil {
		return nil, err
	}
	out := []held{}
	for _, r := range rows {
		// totalFee and deductedFee may be the funding and the fees so far; no source says so with their sign, so both stay unknown.
		h, ok := bitgetHeld(bitgetPosition{r.Symbol, r.HoldSide, r.PosMode, r.MarginMode, r.Total, r.OpenPriceAvg, r.MarkPrice, r.Leverage, r.MarginSize, r.UnrealizedPL, r.LiquidationPrice, r.CTime, r.UTime})
		if !ok {
			return nil, broken("bitget", "position")
		}
		if h.Qty > 0 {
			out = append(out, h)
		}
	}
	b.seen = out
	return out, nil
}

// bitgetPosition is what both kinds of account say of a position.
type bitgetPosition struct {
	symbol, side, mode, margin                                         string
	qty, entry, mark, leverage, own, unrealized, liquidation, from, at string
}

// bitgetHeld is p as a position; ok is false when it makes no sense. A size of 0 is one closed a moment ago.
func bitgetHeld(p bitgetPosition) (h held, ok bool) {
	n := numbers{true}
	h = held{VenueSymbol: p.symbol, Symbol: bitgetSymbol(p.symbol), Side: strings.ToLower(p.side), Hedged: p.mode == "hedge_mode", Qty: n.of(p.qty), Entry: n.of(p.entry),
		MarginMode: map[string]string{"crossed": "cross", "isolated": "isolated"}[p.margin]}
	mark, leverage, own, unrealized, liquidation := n.of(p.mark), n.of(p.leverage), n.of(p.own), n.of(p.unrealized), n.of(p.liquidation)
	if h.Qty == 0 && n.ok {
		return h, true
	}
	if !n.ok || p.symbol == "" || h.Qty < 0 || h.Entry <= 0 || mark <= 0 || h.Side != Long && h.Side != Short {
		return h, false
	}
	h.Mark = &mark
	if p.unrealized != "" {
		h.Unrealized = &unrealized
	}
	if leverage > 0 {
		h.Leverage = &leverage
	}
	if own > 0 {
		h.Margin = &own
	}
	if liquidation > 0 { // 0 or less: no price would
		h.Liquidation = &liquidation
	}
	if t := (numbers{true}); p.from != "" {
		if at := t.at(p.from); t.ok {
			h.OpenedAt = &at
		}
	}
	if t := (numbers{true}); p.at != "" {
		if at := t.at(p.at); t.ok {
			h.UpdatedAt = &at
		}
	}
	return h, true
}

// closing is the position an order on Bitget would close, by the side it is
// for, or in one-way mode the only one there is. It goes by that and not by
// the order's buy or sell, which in hedge mode tells the position's side.
func closing(seen []held, symbol, side string) (h held, ok bool) {
	of := slices.DeleteFunc(slices.Clone(seen), func(h held) bool {
		return h.VenueSymbol != symbol || (side == Long || side == Short) && h.Side != side
	})
	if len(of) != 1 {
		return h, false
	}
	return of[0], true
}

// against is an exit that closes h.
func against(h held, qty float64) exit {
	x := exit{VenueSymbol: h.VenueSymbol, OrderSide: "sell", PositionSide: h.Side, Qty: qty}
	if h.Side == Short {
		x.OrderSide = "buy"
	}
	return x
}

// Stops are what Bitget calls plan orders. A resting limit order that would
// take a profit is not among them, and is not read.
func (b *bitget) Stops(ctx context.Context) ([]exit, error) {
	out := []exit{}
	if len(b.seen) == 0 {
		return out, nil
	}
	for _, plan := range []string{"profit_loss", "normal_plan", "track_plan"} {
		q := url.Values{"productType": {bitgetProduct}, "planType": {plan}, "limit": {strconv.Itoa(bitgetPage)}}
		for range 5 { // pages
			var d struct {
				EntrustedList []struct{ PlanType, Symbol, Size, TriggerPrice, PlanStatus, Side, PosSide, TradeSide string }
				EndID         string
			}
			if _, err := b.get(ctx, readonly.BitgetPlans, q, &d); err != nil {
				return nil, err
			}
			for _, r := range d.EntrustedList {
				n := numbers{true}
				price, qty := n.of(r.TriggerPrice), n.of(r.Size)
				if !n.ok || r.Symbol == "" {
					return nil, broken("bitget", "plan order")
				}
				h, ok := closing(b.seen, r.Symbol, strings.ToLower(r.PosSide))
				if !ok {
					if slices.ContainsFunc(b.seen, func(h held) bool { return h.VenueSymbol == r.Symbol && (r.PosSide == "" || r.PosSide == "net") }) {
						out = append(out, exit{VenueSymbol: r.Symbol})
					}
					continue
				}
				x := against(h, qty)
				switch {
				case r.PlanStatus != "" && r.PlanStatus != "live" || price <= 0:
				case r.PlanType == "pos_loss" || r.PlanType == "pos_profit": // for the whole position, whatever it grows to
					x.Qty, x.Price, x.Target = 0, price, r.PlanType == "pos_profit"
				case r.PlanType == "loss_plan" || r.PlanType == "profit_plan":
					if qty > 0 {
						x.Price, x.Target = price, r.PlanType == "profit_plan"
					}
				case r.PlanType == "normal_plan" && h.Hedged && strings.Contains(r.TradeSide, "open"):
					continue // it adds
				case r.PlanType == "normal_plan" && !h.Hedged && r.Side != "" && r.Side != x.OrderSide:
					continue
				case r.PlanType == "normal_plan" && h.Hedged && strings.Contains(r.TradeSide, "close") && qty > 0:
					// It does not say from which side the price has to come: the price now does.
					x.Price, x.Target = price, (price > *h.Mark) == (h.Side == Long)
				}
				if x.Price == 0 { // a trailing stop, or what this reading does not cover
					x = exit{VenueSymbol: r.Symbol}
				}
				out = append(out, x)
			}
			if len(d.EntrustedList) < bitgetPage || d.EndID == "" || d.EndID == q.Get("idLessThan") {
				break
			}
			q.Set("idLessThan", d.EndID)
		}
	}
	return out, nil
}

// bitgetWindow is the query of a page of history; the cursor's name differs.
func bitgetWindow(from, to time.Time, name, cursor string) url.Values {
	q := url.Values{"startTime": {strconv.FormatInt(from.UnixMilli(), 10)}, "endTime": {strconv.FormatInt(to.UnixMilli(), 10)}, "limit": {strconv.Itoa(bitgetPage)}}
	if cursor != "" {
		q.Set(name, cursor)
	}
	return q
}

// further is the cursor to go on with, "" after the last page.
func further(next, cursor string, rows int) string {
	if rows < bitgetPage || next == cursor {
		return ""
	}
	return next
}

// bitgetCause reads a forced close out of tradeSide: reduce_, burst_ and
// offset_ are parts of a liquidation, delivery_ a settlement, dte_sys_adl_ an
// auto-deleveraging (Get Historical Transaction Details).
func bitgetCause(tradeSide string) string {
	for _, c := range []struct{ part, cause string }{{"adl", "adl"}, {"burst", "liquidation"}, {"offset", "liquidation"}, {"reduce", "liquidation"}, {"delivery", "delisting"}} {
		if strings.Contains(tradeSide, c.part) {
			return c.cause
		}
	}
	return ""
}

func (b *bitget) Fills(ctx context.Context, from, to time.Time, cursor string) ([]Fill, string, error) {
	q := bitgetWindow(from, to, "idLessThan", cursor)
	q.Set("productType", bitgetProduct)
	var d struct {
		FillList []struct {
			TradeID, Symbol, OrderID, Price, BaseVolume, Side, Profit, TradeSide, PosMode, TradeScope, CTime string
			FeeDetail                                                                                        []struct{ FeeCoin, TotalFee string }
		}
		EndID string
	}
	if _, err := b.get(ctx, readonly.BitgetFills, q, &d); err != nil {
		return nil, "", err
	}
	out := make([]Fill, 0, len(d.FillList))
	for _, r := range d.FillList {
		n := numbers{true}
		f := Fill{ExtID: r.TradeID, Symbol: bitgetSymbol(r.Symbol), VenueSymbol: r.Symbol, Side: strings.ToLower(r.Side), Qty: n.of(r.BaseVolume), Price: n.of(r.Price),
			OrderID: r.OrderID, Cause: bitgetCause(r.TradeSide), At: n.at(r.CTime)}
		if r.PosMode == "hedge_mode" { // here side is the position's: a long is opened and closed with "buy"
			f.PositionSide = map[string]string{"buy": Long, "sell": Short}[f.Side]
			switch {
			case strings.Contains(r.TradeSide, "long"):
				f.PositionSide = Long
			case strings.Contains(r.TradeSide, "short"):
				f.PositionSide = Short
			}
			opens := strings.Contains(r.TradeSide, "open")
			if !opens && !strings.Contains(r.TradeSide, "close") {
				return nil, "", broken("bitget", "trade")
			}
			if f.Side = "sell"; opens == (f.PositionSide == Long) {
				f.Side = "buy"
			}
		}
		if r.Profit != "" {
			f.RealizedPnl = new(n.of(r.Profit))
		}
		if r.TradeScope != "" {
			f.Maker = new(strings.EqualFold(r.TradeScope, "maker"))
		}
		for _, fee := range r.FeeDetail {
			if f.FeeAsset == "" || f.FeeAsset == fee.FeeCoin {
				f.FeeAsset = fee.FeeCoin
				f.Fee -= n.of(fee.TotalFee) // negative when paid
			}
		}
		if !n.ok || !f.whole() {
			return nil, "", broken("bitget", "trade")
		}
		out = append(out, f)
	}
	return out, further(d.EndID, cursor, len(d.FillList)), nil
}

// whole reports that f has everything a stored fill must have.
func (f Fill) whole() bool {
	return f.ExtID != "" && f.VenueSymbol != "" && f.Qty > 0 && f.Price > 0 && (f.Side == "buy" || f.Side == "sell")
}

func (b *bitget) Funding(ctx context.Context, from, to time.Time, cursor string) ([]Funding, string, error) {
	q := bitgetWindow(from, to, "idLessThan", cursor)
	q.Set("productType", bitgetProduct)
	q.Set("businessType", "contract_settle_fee")
	var d struct {
		Bills []struct{ BillID, Symbol, Amount, BusinessType, Coin, CTime string }
		EndID string
	}
	if _, err := b.get(ctx, readonly.BitgetBills, q, &d); err != nil {
		return nil, "", err
	}
	out := make([]Funding, 0, len(d.Bills))
	for _, r := range d.Bills {
		n := numbers{true}
		f := Funding{ExtID: r.BillID, Symbol: bitgetSymbol(r.Symbol), VenueSymbol: r.Symbol, Amount: n.of(r.Amount), At: n.at(r.CTime)}
		if !n.ok || r.BillID == "" || r.Symbol == "" || r.Amount == "" || r.BusinessType != "contract_settle_fee" {
			return nil, "", broken("bitget", "funding payment")
		}
		if slices.Contains(dollars, r.Coin) {
			out = append(out, f)
		}
	}
	return out, further(d.EndID, cursor, len(d.Bills)), nil
}
