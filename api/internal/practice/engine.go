// Package practice is trading on past charts, bar by bar (contract
// "Practice"): the server picks a stretch of real history, hides what and when
// it was, and shows one bar at a time. engine.go plays a round as a pure
// function of its bars and of what the user did; history.go picks the
// stretch; score.go measures a finished round; service.go stores rounds and
// http.go serves them. Nothing here reads or writes the paper account, the
// journal or the rules, except that a round notes the user's risk rule.
package practice

import (
	"math"

	"github.com/vincenttanjaya/Foretrade/api/internal/app"
	"github.com/vincenttanjaya/Foretrade/api/internal/market"
	"github.com/vincenttanjaya/Foretrade/api/internal/paper"
	"github.com/vincenttanjaya/Foretrade/api/internal/plan"
	"github.com/vincenttanjaya/Foretrade/api/internal/strategy"
)

// StartUSD is what every round begins with.
const StartUSD = 10_000

// Setup is what a round is played on.
type Setup struct {
	Bars  []market.Candle
	Sec   int64 // a bar's length
	Start int   // the last bar the user knows before the first step
	Terms paper.PerpMargin
}

// Kinds of Action.
const (
	Buy    = "buy"
	Sell   = "sell"
	Close  = "close"
	Levels = "levels"
)

// Action is one thing the user did once bar At had closed, as it was filled.
type Action struct {
	At       int     `json:"at"`
	Kind     string  `json:"kind"`
	Opens    bool    `json:"opens,omitempty"`    // buy, sell: there was no position before it
	Leverage int     `json:"leverage,omitempty"` // buy, sell
	Usd      float64 `json:"usd,omitempty"`      // buy, sell: the order's value
	Share    float64 `json:"share,omitempty"`    // buy, sell: its margin as a share of the equity then
	Stop     float64 `json:"stop,omitempty"`     // the position's levels from here on; 0 = none
	Target   float64 `json:"target,omitempty"`
}

// position is what is open. The whole account stands behind it (cross margin), as in the paper perp account.
type position struct {
	side         int // +1 long, -1 short
	qty, entry   float64
	leverage     int
	stop, target float64
	trade        Trade // what is known of it so far
	from         float64
}

// Fill is one execution.
type Fill struct {
	Bar   int      `json:"bar"`  // the index of its bar
	Side  string   `json:"side"` // buy | sell
	Kind  string   `json:"kind"` // open | add | close | stop | target | liquidation | end
	Price float64  `json:"price"`
	Usd   float64  `json:"usd"`
	Fee   float64  `json:"fee"`
	Pnl   *float64 `json:"pnl"` // of the whole trade, costs and funding included; null while it goes on
}

// Trade is one position from its first fill to flat.
type Trade struct {
	Side      string  `json:"side"` // long | short
	Leverage  int     `json:"leverage"`
	OpenBar   int     `json:"openBar"`
	CloseBar  int     `json:"closeBar"`
	Entry     float64 `json:"entry"` // average
	Exit      float64 `json:"exit"`
	Adds      int     `json:"adds"`
	Pnl       float64 `json:"pnl"`
	PnlPct    float64 `json:"pnlPct"`    // of the equity when it was opened
	End       string  `json:"end"`       // a closing Fill's kind
	StopFirst bool    `json:"stopFirst"` // it had a stop from its first order on
	Further   int     `json:"further"`   // times the stop was moved further away or taken off
	RiskPct   float64 `json:"riskPct"`   // the most an order of it put at risk, of the equity then
}

// Game is a round being played: everything follows from Setup and the actions.
type Game struct {
	Setup
	now          int     // the last bar that is known
	cash         float64 // the equity but for the open position's P&L
	pos          *position
	fills        []Fill
	trades       []Trade
	curve        []float64 // the equity at each close from Start on
	peak         float64
	worst        float64 // percent below the highest close so far, lows inside bars included
	fees         float64
	funding      float64 // < 0 = paid
	liquidations int
}

func newGame(s Setup) *Game {
	return &Game{Setup: s, now: s.Start, cash: StartUSD, peak: StartUSD, curve: []float64{StartUSD}}
}

// play is the round as it stands at bar to, after actions.
func play(s Setup, actions []Action, to int) *Game {
	g := newGame(s)
	for {
		for len(actions) > 0 && actions[0].At == g.now {
			g.redo(actions[0])
			actions = actions[1:]
		}
		if g.now >= to {
			return g
		}
		g.next()
	}
}

// redo is one recorded action again.
func (g *Game) redo(a Action) {
	switch a.Kind {
	case Buy, Sell:
		g.fill(a, a.Usd)
	case Close:
		g.close(g.price(), "close")
	case Levels:
		g.level(a.Stop, a.Target)
	}
}

// playAtOne is the same trades without leverage: every order posts the same
// share of the account, every exit is at the same price or by the same hand.
// A position that was liquidated lives on here, until its stop, its target,
// the next trade or the end.
func playAtOne(s Setup, actions []Action, to int) *Game {
	g := newGame(s)
	for {
		for len(actions) > 0 && actions[0].At == g.now {
			a := actions[0]
			actions = actions[1:]
			if a.Kind != Buy && a.Kind != Sell {
				g.redo(a)
				continue
			}
			if a.Opens && g.pos != nil {
				g.close(g.price(), "close")
			}
			a.Leverage = 1
			if usd := strategy.OrderValue(g.Terms, 1, g.equity(), g.value(), a.Share*g.equity(), paper.Slippage); usd >= strategy.MinOrderUSD {
				g.fill(a, usd)
			}
		}
		if g.now >= to {
			g.end()
			return g
		}
		g.next()
	}
}

// hold is all of the account in the market at the start, without leverage, and kept.
func hold(s Setup, to int) *Game {
	return playAtOne(s, []Action{{At: s.Start, Kind: Buy, Opens: true, Share: 1}}, to)
}

func (g *Game) price() float64 { return g.Bars[g.now].C }

func (g *Game) equity() float64 {
	if g.pos == nil {
		return g.cash
	}
	return g.cash + float64(g.pos.side)*g.pos.qty*(g.price()-g.pos.entry)
}

// value is what the position is worth now, unsigned.
func (g *Game) value() float64 {
	if g.pos == nil {
		return 0
	}
	return g.pos.qty * g.price()
}

// liquidation is the price at which the position's maintenance margin takes
// all that stands behind it; 0 when no price does.
func (g *Game) liquidation() float64 {
	if p := g.pos; p != nil {
		if q := g.Terms.LiquidationPrice(g.cash, float64(p.side)*p.qty, p.entry); q != nil {
			return *q
		}
	}
	return 0
}

// risk is what an order leaves to be lost, in percent of the equity: down to the stop, or to
// the liquidation where that comes first. paid is the order's own fee.
func (g *Game) risk(equity, paid float64) float64 {
	p := g.pos
	level, liq := p.stop, g.liquidation()
	if d := float64(p.side); liq > 0 && (level == 0 || d*(liq-level) > 0) {
		level = liq
	}
	if level == 0 { // a long at 1x with no stop: all of it
		return min(p.qty*p.entry/equity*100, 100)
	}
	loss := plan.LossAt(float64(p.side)*p.qty, p.entry, level, g.Terms.FeeRate, paper.Slippage)
	return min(max(loss+paid, 0)/equity*100, 100)
}

// Over reports that nothing can be done any more: the bars ran out, or the account did.
func (g *Game) Over() bool {
	return g.now == len(g.Bars)-1 || g.pos == nil && g.cash < strategy.MinOrderUSD
}

// next plays one more bar over the position: funding for the time since the
// last close, then the worst of the bar, then its target.
func (g *Game) next() {
	last := g.Bars[g.now]
	g.now++
	c := g.Bars[g.now]
	inBar := g.cash
	if p := g.pos; p != nil {
		side := float64(p.side)
		span := market.Candle{T: last.T + g.Sec, O: last.C, C: c.C}
		due := side * p.qty * strategy.BarFunding([]market.Candle{span}, c.T-last.T, func(int64) float64 { return g.Terms.BaseFunding })[0]
		if due > 0 { // received only if the position lasts through the bar, as in the backtester
			g.cash, g.funding = g.cash-due, g.funding-due
		}
		if px, liquidated, hit := strategy.AdverseExit(p.side, c, p.stop, g.liquidation()); liquidated {
			g.close(px, "liquidation")
		} else if hit {
			g.close(px, "stop")
		}
		if g.pos == nil {
			inBar = g.cash // the fill is the worst of the bar: the price went on without the position
		} else {
			worst := c.L
			if p.side < 0 {
				worst = c.H
			}
			inBar = max(g.cash+side*p.qty*(worst-p.entry), 0)
			if px, hit := strategy.TargetExit(p.side, c, p.target); hit {
				g.close(px, "target")
			}
		}
		if g.pos != nil && due < 0 {
			g.cash, g.funding = g.cash-due, g.funding-due
		}
	}
	g.curve = append(g.curve, 0)
	g.worst = max(g.worst, (g.peak-inBar)/g.peak*100)
	g.mark()
	g.peak = max(g.peak, g.equity())
}

// mark notes the equity at the close now.
func (g *Game) mark() {
	e := g.equity()
	g.curve[len(g.curve)-1] = e
	g.worst = max(g.worst, (g.peak-e)/g.peak*100)
}

// fill buys or sells usd at the last close, with slippage and the fee.
func (g *Game) fill(a Action, usd float64) {
	side, before := 1, g.equity()
	if a.Kind == Sell {
		side = -1
	}
	px := g.price() * (1 + float64(side)*paper.Slippage)
	fee, qty := usd*g.Terms.FeeRate, usd/px
	g.cash -= fee
	g.fees += fee
	kind := "add"
	if g.pos == nil {
		kind = "open"
		g.pos = &position{side: side, leverage: a.Leverage, from: before,
			trade: Trade{Side: map[int]string{1: "long", -1: "short"}[side], Leverage: a.Leverage, OpenBar: g.now, StopFirst: a.Stop > 0}}
		g.pos.stop, g.pos.target = a.Stop, a.Target
	} else {
		g.pos.trade.Adds++
		g.level(a.Stop, a.Target)
	}
	p := g.pos
	p.entry = (p.entry*p.qty + px*qty) / (p.qty + qty)
	p.qty += qty
	p.trade.RiskPct = max(p.trade.RiskPct, g.risk(before, fee))
	g.fills = append(g.fills, Fill{Bar: g.now, Side: a.Kind, Kind: kind, Price: px, Usd: usd, Fee: fee})
	g.mark()
}

// level sets the position's stop and target.
func (g *Game) level(stop, target float64) {
	p := g.pos
	if p == nil {
		return
	}
	if p.stop > 0 && (stop == 0 || float64(p.side)*(p.stop-stop) > 0) {
		p.trade.Further++
	}
	p.stop, p.target = stop, target
}

// close ends the position at px, with slippage and the fee. A loss past the
// account is written off, as the venue's insurance fund would.
func (g *Game) close(px float64, kind string) {
	p := g.pos
	if p == nil {
		return
	}
	side := float64(p.side)
	px *= 1 - side*paper.Slippage
	value := p.qty * px
	fee := value * g.Terms.FeeRate
	if kind == "liquidation" {
		fee += value * g.Terms.LiquidationRate
		g.liquidations++
	}
	g.cash = max(g.cash+side*p.qty*(px-p.entry)-fee, 0)
	g.fees += fee
	t := p.trade
	t.CloseBar, t.Entry, t.Exit, t.End = g.now, p.entry, px, kind
	t.Pnl = g.cash - p.from
	t.PnlPct = t.Pnl / p.from * 100
	g.trades = append(g.trades, t)
	g.fills = append(g.fills, Fill{Bar: g.now, Side: map[int]string{1: Sell, -1: Buy}[p.side], Kind: kind, Price: px, Usd: value, Fee: fee, Pnl: &t.Pnl})
	g.pos = nil
	if kind == "close" || kind == "end" {
		g.mark()
	}
}

// end closes what is open at the last close.
func (g *Game) end() { g.close(g.price(), "end") }

// Order is what the user asks for.
type Order struct {
	Kind      string
	Leverage  int
	MarginPct float64 // of the equity, posted as margin; or
	RiskPct   float64 // of the equity, lost if the stop is hit
	Stop      float64 // 0 = none
	Target    float64
}

func bad(msg string) error { return &app.BadRequest{Msg: msg} }

// act checks an order against the round, fills it and returns it as recorded.
// Every price it can be refused over is one the user has seen.
func (g *Game) act(o Order) (Action, error) {
	a := Action{At: g.now, Kind: o.Kind, Stop: o.Stop, Target: o.Target}
	for _, x := range []float64{o.Stop, o.Target, o.MarginPct, o.RiskPct} {
		if math.IsNaN(x) || math.IsInf(x, 0) || x < 0 {
			return a, bad("Every number must be a positive one.")
		}
	}
	switch o.Kind {
	case Close:
		if g.pos == nil {
			return a, bad("There is nothing to close.")
		}
		a.Stop, a.Target = 0, 0
		g.close(g.price(), "close")
		return a, nil
	case Levels:
		if g.pos == nil {
			return a, bad("There is no position to put a stop or a target on.")
		}
		if err := g.sides(g.pos.side, o); err != nil {
			return a, err
		}
		g.level(o.Stop, o.Target)
		return a, nil
	case Buy, Sell:
	default:
		return a, bad("action must be next, buy, sell, close, levels or finish.")
	}

	side := map[string]int{Buy: 1, Sell: -1}[o.Kind]
	a.Opens, a.Leverage = g.pos == nil, o.Leverage
	switch {
	case g.pos != nil && g.pos.side != side:
		return a, bad("Close the position first. Then you can trade the other way.")
	case g.pos != nil:
		a.Leverage = g.pos.leverage // set when it was opened
	case o.Leverage < 1 || o.Leverage > g.Terms.MaxLeverage:
		return a, bad("Leverage must be a whole number from 1 to " + num(float64(g.Terms.MaxLeverage)) + ".")
	}
	if err := g.sides(side, o); err != nil {
		return a, err
	}
	equity, held := g.equity(), g.value()
	px := g.price() * (1 + float64(side)*paper.Slippage)
	needs := func(usd float64) float64 {
		return g.Terms.Initial(held+usd, a.Leverage) + usd*(g.Terms.FeeRate+paper.Slippage)
	}
	switch {
	case (o.RiskPct > 0) == (o.MarginPct > 0):
		return a, bad("Give the size as marginPct or as riskPct, one of them.")
	case o.RiskPct > 0:
		if o.Stop == 0 {
			return a, bad("A size from your risk needs a stop.")
		}
		if o.RiskPct > 100 {
			return a, bad("The risk must be up to 100% of the account.")
		}
		loss := plan.LossAt(float64(side), px, o.Stop, g.Terms.FeeRate, paper.Slippage) + px*g.Terms.FeeRate
		a.Usd = equity * o.RiskPct / 100 / loss * px
		if needs(a.Usd) > equity {
			return a, bad("That risk with a stop this close needs a bigger position than " + num(float64(a.Leverage)) + "× allows. Use a wider stop, more leverage or less risk.")
		}
	case o.MarginPct > 100:
		return a, bad("The margin must be up to 100% of the account.")
	default:
		a.Usd = strategy.OrderValue(g.Terms, a.Leverage, equity, held, equity*o.MarginPct/100, paper.Slippage)
	}
	if a.Usd < strategy.MinOrderUSD {
		if held > 0 && o.MarginPct > 0 {
			return a, bad("The account has no margin left to add with.")
		}
		return a, bad("That is under the smallest order, $10.")
	}
	a.Share = (g.Terms.Initial(held+a.Usd, a.Leverage) - g.Terms.Initial(held, a.Leverage)) / equity
	g.fill(a, a.Usd)
	return a, nil
}

// sides checks that a stop and a target are on their own side of the price.
func (g *Game) sides(side int, o Order) error {
	d, px := float64(side), g.price()
	name, below, above := "long", "below", "above"
	if side < 0 {
		name, below, above = "short", above, below
	}
	if o.Stop > 0 && d*(px-o.Stop) <= 0 {
		return bad("For a " + name + ", the stop must be " + below + " the price.")
	}
	if o.Target > 0 && d*(o.Target-px) <= 0 {
		return bad("For a " + name + ", the target must be " + above + " the price.")
	}
	return nil
}
