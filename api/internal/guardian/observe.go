package guardian

import (
	"context"
	"time"

	"github.com/vincenttanjaya/Foretrade/api/internal/live"
	"github.com/vincenttanjaya/Foretrade/api/internal/market"
	"github.com/vincenttanjaya/Foretrade/api/internal/paper"
)

// Whose money a position is.
const (
	Real  = "real"
	Paper = "paper"
)

// stale is how old a followed account may be: one with open positions is read every minute.
const stale = 5 * time.Minute

// Why a position's distance to its liquidation can't be told.
const (
	noPrice    = "There is no live price for it."
	oldPrice   = "Its price has stopped moving, so it may be wrong."
	noAnswer   = "The exchange is not answering, so what is shown is old."
	noAccount  = "The exchange no longer finds this account, so what is shown is old. Check its address on My trades."
	noLeverage = "Its leverage is not known. State the account's balance on My trades to have it estimated."
	noOthers   = "Another position on the same balance has no price, so what is left of the balance is not known."
	noAnswerTo = "The exchange gives no liquidation price for it now. Look at its margin there."
	noPrices   = "Prices can't be read right now."
)

// realPositions are the open positions of the user's real accounts.
func realPositions(snap live.Snapshot, now time.Time) []Seen {
	var out []Seen
	for _, a := range snap.Accounts {
		byHand := !a.Synced()
		for _, p := range a.Positions {
			x := Seen{Key: Real + ":" + a.ID + ":" + p.VenueSymbol + ":" + p.Side, Account: Real, AccountID: a.ID, ByHand: byHand, EntryID: p.ID, MarginMode: p.MarginMode,
				Symbol: p.Symbol, Contract: p.VenueSymbol, Known: p.Known, Side: p.Side, Liquidation: p.LiquidationPrice, Estimated: p.LiquidationEstimated,
				Stops: p.Stops, Margin: p.Margin, Paid: negative(p.FundingPaid), PerDay: negative(p.FundingPerDay)}
			if p.ID != "" { // by hand, one contract can be held more than once
				x.Key = Real + ":" + a.ID + ":" + p.ID + ":" + p.Side
			}
			if p.ID == "" && p.MarginMode == "isolated" { // beside the same one on shared margin
				x.Key += ":isolated"
			}
			if len(snap.Accounts) > 1 {
				x.Label = a.Label
			}
			if p.Leverage != nil {
				x.Leverage = *p.Leverage
			}
			if p.LiquidationMovePct != nil {
				x.Away = live.Against(*p.LiquidationMovePct, p.Side)
			}
			if p.Stop != nil {
				x.Stop, x.StopBeyond = &p.Stop.Price, p.Stop.PastLiquidation
				x.Covers = !x.StopBeyond && p.Stop.CoversPct > 99.9
			}
			switch {
			case !byHand && a.Problem == "no_account" && a.Venue == live.VenuePopdex:
				x.Blind, x.Stale = noAccount, true
			case !byHand && a.Stopped():
				x.Blind, x.Stale = a.ProblemText()+" What is shown is old.", true
			case !byHand && (a.SyncedAt == nil || now.Sub(*a.SyncedAt) > stale):
				x.Blind, x.Stale = noAnswer, true
			case p.Mark == nil:
				x.Blind = noPrice
			case p.Stopped:
				x.Blind = oldPrice
			case p.LiquidationUnknown == live.UnknownLeverage:
				x.Blind = noLeverage
			case p.LiquidationUnknown == live.UnknownOthers:
				x.Blind = noOthers
			case p.LiquidationUnknown == live.UnknownExchange:
				x.Blind = noAnswerTo
			}
			out = append(out, x)
		}
	}
	return out
}

// paperPositions are the paper account's. While one of them has no live price, none can be told: they share one margin.
// perDay is what a dollar held long costs in a day, by symbol.
func paperPositions(p paper.Portfolio, perDay func(symbol string) *float64) []Seen {
	var out []Seen
	for _, h := range p.Positions {
		x := Seen{Account: Paper, Symbol: h.Symbol, Contract: h.Symbol, Known: true, Side: live.Long, Leverage: 1, Stops: "none", Stop: h.StopLoss}
		long := h.Qty > 0
		if !long {
			x.Side = live.Short
		}
		x.Key = Paper + ":" + h.Symbol + ":" + x.Side
		if h.StopLoss != nil {
			x.Stops = "set"
		}
		if h.Perp != nil {
			x.Leverage, x.Margin, x.Estimated = float64(h.Perp.Leverage), &h.Perp.MarginUsed, true
			x.Paid = new(-h.Perp.Funding)
			switch {
			case p.Perp != nil && p.Perp.Paused != nil:
				x.Blind = p.Perp.Waiting() + " Until that changes nothing in the paper account is liquidated, even where a real exchange would do it."
			case !(h.MarkPrice > 0):
				x.Blind = noPrice
			case h.Stopped:
				x.Blind = oldPrice
			default:
				if rate := perDay(h.Symbol); rate != nil {
					x.PerDay = new(*rate * h.MarketValue) // MarketValue is below 0 for a short
				}
				if liq := h.Perp.LiquidationPrice; liq != nil {
					x.Liquidation, x.Away = liq, live.Against((*liq/h.MarkPrice-1)*100, x.Side)
					x.StopBeyond = h.StopLoss != nil && long == (*h.StopLoss <= *liq)
				}
			}
			x.Covers = h.StopLoss != nil && !x.StopBeyond
		}
		out = append(out, x)
	}
	return out
}

func negative(x *float64) *float64 {
	if x == nil {
		return nil
	}
	return new(-*x)
}

// prices is what one pass reads of the market, once for every user.
type prices struct {
	market *market.Client
	rates  map[string]*float64
}

func (s *Service) prices() *prices {
	return &prices{market: s.d.Market, rates: map[string]*float64{}}
}

// perDay is what a dollar held long in symbol pays a day at the current rate of
// the contract a paper account is charged for; nil when it can't be read.
func (p *prices) perDay(ctx context.Context) func(string) *float64 {
	return func(symbol string) *float64 {
		if r, ok := p.rates[symbol]; ok {
			return r
		}
		var rate *float64
		info, _ := market.Lookup(symbol)
		if info.Venue != market.BinanceFuturesVenue {
			if _, hourly, ok, err := p.market.PopdexContract(ctx, market.PopdexName(info.Symbol)+"USDT"); err == nil && ok {
				rate = new(hourly * 24)
			}
		}
		if rate == nil {
			if d, err := p.market.Derivatives(ctx, symbol); err == nil && d != nil {
				rate = new(d.FundingRatePct / 100 * 24)
			}
		}
		p.rates[symbol] = rate
		return rate
	}
}
