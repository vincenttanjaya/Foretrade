package autopilot

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/vincenttanjaya/Foretrade/api/internal/app"
	"github.com/vincenttanjaya/Foretrade/api/internal/market"
	"github.com/vincenttanjaya/Foretrade/api/internal/paper"
	"github.com/vincenttanjaya/Foretrade/api/internal/strategy"
)

// Run checks every running autopilot every 30 s until ctx ends; main starts
// it once at boot. A bar is decided on once, within 30 s of its close.
func Run(ctx context.Context, d *app.Deps) {
	t := time.NewTicker(30 * time.Second)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-t.C:
			Check(ctx, d, now)
		}
	}
}

// Check steps the running autopilots one after another (Run's 30 s tick; the
// integration test calls it directly); a failed step is logged and retried on
// the next tick.
func Check(ctx context.Context, d *app.Deps, now time.Time) {
	rows, _ := d.DB.Query(ctx, "select id from autopilots where status = 'running' order by started_at")
	ids, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		if ctx.Err() == nil {
			slog.Error("autopilot tick", "err", err)
		}
		return
	}
	for _, id := range ids {
		release, ok, err := hold(ctx, d, true)
		if ok { // else another instance is acting; this tick skips the row
			err = load(ctx, d, id, now)
			release()
		}
		if err != nil && !errors.Is(err, pgx.ErrNoRows) && ctx.Err() == nil { // no rows: stopped meanwhile
			slog.Warn("autopilot step", "id", id, "err", err)
		}
	}
}

// load steps the running autopilot id, or stops it when an admin disabled
// its account (an account disabled before StopForDisabled existed, or by
// hand): the position stays in the account, the books close at the mark when
// market data answers.
func load(ctx context.Context, d *app.Deps, id string, now time.Time) error {
	p, err := scan(d.DB.QueryRow(ctx, "select "+columns+" from autopilots where id = $1 and status = 'running'", id))
	if err != nil {
		return err
	}
	var disabled bool
	if err := d.DB.QueryRow(ctx, "select disabled_at is not null from users where id = $1", p.UserID).Scan(&disabled); err != nil {
		return err
	}
	if !disabled {
		_, _, err = step(ctx, d, &p, now)
		return err
	}
	var mark *float64
	if m, err := d.Market.Price(ctx, p.Spec.Symbol); err == nil {
		mark = &m
	}
	p.disable(mark, now)
	return p.save(ctx, d.DB)
}

// step advances one running autopilot at now and saves it: sync with the
// paper position, decide on a newly closed bar (never the same bar twice),
// then mark equity and enforce the drawdown cap. It returns its fills and
// the latest portfolio it saw. The caller holds the autopilot lock (hold).
func step(ctx context.Context, d *app.Deps, p *pilot, now time.Time) (fills []paper.Trade, pf *paper.Portfolio, err error) {
	defer func() {
		if errors.Is(err, paper.ErrCommit) {
			return // the fills and the books after them may be stored: the next tick reads which
		}
		saveCtx, cancel := app.Cleanup(ctx)
		defer cancel()
		if serr := p.save(saveCtx, d.DB); err == nil {
			err = serr
		}
	}()
	s := p.Spec
	cur, err := d.Paper.Portfolio(ctx, p.UserID)
	if err != nil {
		return nil, nil, err
	}
	pf = &cur
	if err := p.sync(ctx, d, now); err != nil {
		return nil, pf, err
	}
	candles, err := d.Market.Candles(ctx, s.Symbol, s.Interval, min(1000, s.Bars))
	if err != nil {
		return nil, pf, err
	}
	mark, err := d.Market.Price(ctx, s.Symbol)
	if err != nil {
		return nil, pf, err
	}
	iv := market.BarSeconds(s.Interval)
	closed := candles
	for len(closed) > 0 && closed[len(closed)-1].T+iv > now.Unix() {
		closed = closed[:len(closed)-1]
	}
	if n := len(closed); n > 0 && (p.LastBarT == nil || closed[n-1].T > *p.LastBarT) {
		from := n - 1 // a fresh autopilot starts on the last close
		if p.LastBarT != nil {
			for from > 0 && closed[from-1].T > *p.LastBarT { // closes missed while the API or the feed was down
				from--
			}
		}
		others, err := filters(ctx, d, s, closed)
		if err != nil {
			// No decision without its filters. The bar stays open for the next tick, and
			// the stop and the drawdown cap below still hold.
			slog.Warn("autopilot filters", "id", p.ID, "err", err)
			if len(p.Log) == 0 || p.Log[0].Text != noFilters { // once, not every tick
				p.log(now, "error", noFilters)
			}
		} else {
			want, prev, t := strategy.DecideWith(s, closed, others, p.side(), from), p.LastBarT, closed[n-1].T
			p.LastBarT = &t // stored with the fills, so a crash never decides the bar twice
			if want != p.side() {
				trades, after, err := p.trade(ctx, d, want, mark, now)
				if err != nil {
					p.LastBarT = prev // the bar is retried next tick
					return nil, pf, err
				}
				fills = append(fills, trades...)
				if after != nil {
					pf = after
				}
			}
		}
	}

	if t := s.TrailingStopPct; t > 0 && p.Qty != 0 {
		// ponytail: trails on the 30 s mark (the backtest trails on prior bar highs/lows), and moves aren't logged; log once per bar if users ask
		dir := math.Copysign(1, p.Qty)
		want := mark * (1 - dir*t/100)
		if pos := position(*pf, s.Symbol); pos != nil && (pos.StopLoss == nil || dir*(want-*pos.StopLoss*(1+dir*0.001)) > 0) {
			if err := d.Paper.SetStop(ctx, p.UserID, s.Symbol, want); err != nil {
				slog.Warn("autopilot trailing stop", "id", p.ID, "err", err)
			}
		}
	}

	eq := p.equity(mark)
	p.Peak = max(p.Peak, eq)
	if dd := (p.Peak - eq) / p.Peak * 100; dd >= p.MaxDD {
		text := fmt.Sprintf("Max drawdown %g%% hit: autopilot stopped.", p.MaxDD)
		if p.Qty != 0 {
			trades, after, err := p.trade(ctx, d, "flat", mark, now)
			if err != nil {
				return fills, pf, err
			}
			if p.Qty != 0 {
				return fills, pf, nil // the close was refused and logged; the next tick tries again
			}
			fills = append(fills, trades...)
			pf = after
			text = fmt.Sprintf("Max drawdown %g%% hit: position closed, autopilot stopped.", p.MaxDD)
		}
		p.stop("max_drawdown", now)
		p.log(now, "stop", text)
	}
	return fills, pf, nil
}

const noFilters = "The other market or timeframe these rules read is unavailable right now, so nothing is decided. The next check retries."

// filters are the other bars the rules read, had quickly or not at all: every autopilot waits for this one.
func filters(ctx context.Context, d *app.Deps, s strategy.Spec, closed []market.Candle) (strategy.Others, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	return strategy.LoadOthers(ctx, d, s, closed)
}

// trade moves the autopilot from its side to want in one atomic basket:
// close what it holds, then open the new side with allocation × positionPct
// and the spec's stop and target around mark. The fills and p's books after
// them are stored in one transaction. A refusal (buying power, validation, a
// halted pair, a position the user holds the other way) is logged and returns
// no error; err is a market or database failure, or paper.ErrPositionChanged
// when the position moved since sync: nothing filled, and the next check syncs
// and tries again.
func (p *pilot) trade(ctx context.Context, d *app.Deps, want string, mark float64, now time.Time) ([]paper.Trade, *paper.Portfolio, error) {
	s := p.Spec
	note := "Autopilot · " + p.Name
	var legs []paper.OrderRequest
	// Reduce-only: sync saw the quantity a moment ago, and a stop, a reset or a sale by
	// hand since then would turn the close into a position the autopilot never decided on.
	if p.Qty != 0 {
		side := "sell"
		if p.Qty < 0 {
			side = "buy"
		}
		legs = append(legs, paper.OrderRequest{Symbol: s.Symbol, Side: side, Qty: ptr(math.Abs(p.Qty)), Source: "autopilot", Note: note, ReduceOnly: true})
	}
	if want != "flat" {
		notional := p.Allocation * s.PositionPct / 100
		dir := map[string]float64{"long": 1, "short": -1}[want]
		leg := paper.OrderRequest{Symbol: s.Symbol, Side: "buy", Notional: &notional, Source: "autopilot", Note: note}
		if dir < 0 {
			leg.Side = "sell"
		}
		if s.StopLossPct > 0 {
			leg.StopLoss = ptr(mark * (1 - dir*s.StopLossPct/100))
		}
		if trail := mark * (1 - dir*s.TrailingStopPct/100); s.TrailingStopPct > 0 && (leg.StopLoss == nil || dir*(trail-*leg.StopLoss) > 0) {
			leg.StopLoss = &trail // the tighter one, as in the backtest
		}
		if s.TakeProfitPct > 0 {
			leg.TakeProfit = ptr(mark * (1 + dir*s.TakeProfitPct/100))
		}
		if notional < minOrder {
			p.log(now, "error", fmt.Sprintf("Each entry is %s, under the $10 minimum order; entry skipped.", usd(notional)))
		} else {
			legs = append(legs, leg)
		}
	}
	if len(legs) == 0 {
		return nil, nil, nil
	}
	before := *p
	trades, pf, err := d.Paper.OrdersTx(ctx, p.UserID, legs, func(tx pgx.Tx, trades []paper.Trade, pf paper.Portfolio) error {
		p.book(trades, pf, now)
		// The account nets both: entering against the user's own position would only shrink theirs.
		if pos := position(pf, s.Symbol); p.Qty != 0 && (pos == nil || pos.Qty/p.Qty < 1-1e-9) {
			return errOpposed
		}
		return p.save(ctx, tx)
	})
	if err != nil {
		*p = before
	}
	var invalid *paper.ValidationError
	var halted *paper.HaltedError
	var rule *paper.RuleError
	switch {
	case errors.As(err, &rule): // the user's daily loss limit
		p.log(now, "error", "Entry skipped: "+rule.Msg)
		if p.Qty != 0 {
			return p.trade(ctx, d, "flat", mark, now) // the close still stands
		}
		return nil, nil, nil
	case errors.Is(err, paper.ErrInsufficient):
		p.log(now, "error", "Not enough buying power; skipped.")
		return nil, nil, nil
	case errors.As(err, &invalid):
		p.log(now, "error", "Order refused: "+invalid.Msg+".")
		return nil, nil, nil
	case errors.As(err, &halted):
		p.log(now, "error", "Order refused: "+halted.Error())
		return nil, nil, nil
	case errors.Is(err, errOpposed):
		p.log(now, "error", fmt.Sprintf("Entry skipped: your account already holds %s the other way.", s.Symbol))
		if p.Qty != 0 {
			return p.trade(ctx, d, "flat", mark, now) // the close still stands
		}
		return nil, nil, nil
	case err != nil:
		return nil, nil, err
	}
	return trades, &pf, nil
}

// errOpposed refuses an entry against a position the user holds the other way.
var errOpposed = errors.New("the account holds the other side")

// book takes the autopilot's own fills into its books and its log.
func (p *pilot) book(trades []paper.Trade, pf paper.Portfolio, now time.Time) {
	s := p.Spec
	for _, t := range trades {
		was, wasAvg := p.Qty, p.Avg
		signed := t.Qty
		if t.Side == "sell" {
			signed = -t.Qty
		}
		// ponytail: the autopilot's own average cost; account-level P&L differs
		// if you also trade the symbol by hand.
		f := paper.BookAt(p.Qty, p.Avg, signed, t.Price, pf.FeeRateOn(s.Symbol))
		p.Qty, p.Avg, p.Realized = f.Qty, f.AvgPrice, p.Realized+f.Realized
		if was != 0 && f.Qty == 0 {
			// The round trip: this fill's P&L net of its fee, less the entry fees booked when it opened
			// (on the average cost), so the exits add up to the card's P&L.
			net := f.Realized - math.Abs(was)*wasAvg*pf.FeeRateOn(s.Symbol)
			p.log(now, "exit", fmt.Sprintf("Closed %s at %s: %s net of fees.", holding(was, s.Symbol), usd(t.Price), signedUSD(net)))
		} else {
			text := fmt.Sprintf("Opened %s at %s", holding(f.Qty, s.Symbol), usd(t.Price))
			if pos := position(pf, s.Symbol); pos != nil && (pos.StopLoss != nil || pos.TakeProfit != nil) {
				text += levels(pos.StopLoss, pos.TakeProfit)
			}
			p.log(now, "entry", text+".")
		}
	}
}

// sync reconciles the autopilot with the account's position in its symbol.
// Every fill since its own last one that left the account holding less than
// the autopilot on its side (a stop, a target, the user selling) took that
// much off the autopilot at that fill's price and books its P&L. A reset
// deletes the trades, so what it took away books nothing.
func (p *pilot) sync(ctx context.Context, d *app.Deps, now time.Time) error {
	if p.Qty == 0 {
		return nil
	}
	type outside struct {
		signed, price, fee float64
		source             string
	}
	// One statement, so the position and the fills are the same instant's.
	rows, _ := d.DB.Query(ctx, `
		select coalesce(h.qty, 0), t.qty is not null, coalesce(case when t.side = 'sell' then -t.qty else t.qty end, 0),
			coalesce(t.price, 0), coalesce(t.fee, 0), coalesce(t.source, '')
		from (select (select qty from positions where user_id = $1 and symbol = $2) as qty) h
		left join trades t on t.user_id = $1 and t.symbol = $2 and t.source <> 'autopilot' and t.created_at > coalesce(
			(select max(created_at) from trades where user_id = $1 and symbol = $2 and source = 'autopilot'), $3)
		order by t.created_at, t.seq`, p.UserID, p.Spec.Symbol, p.StartedAt)
	var held float64
	var f outside
	var fills []outside
	var some bool
	if _, err := pgx.ForEachRow(rows, []any{&held, &some, &f.signed, &f.price, &f.fee, &f.source}, func() error {
		if some {
			fills = append(fills, f)
		}
		return nil
	}); err != nil {
		return err
	}
	was, how := p.Qty, ""
	// keep leaves the autopilot at most the account's holding on its side and
	// reports how much that took off; a billionth is float rounding of the sums.
	keep := func(holding float64, source string) (cut float64) {
		same := holding*p.Qty > 0
		switch share := math.Abs(holding / p.Qty); {
		case same && share > 1-1e-9:
			return 0
		case !same || share < 1e-9:
			holding = 0
		}
		cut, p.Qty, how = p.Qty-holding, holding, source
		return cut
	}
	after := make([]float64, len(fills)+1) // the account's holding before each fill, then now
	after[len(fills)] = held
	for i := len(fills) - 1; i >= 0; i-- {
		after[i] = after[i+1] - fills[i].signed
	}
	keep(after[0], "account reset")
	for i, f := range fills {
		if p.Qty == 0 {
			break
		}
		cut := keep(after[i+1], strings.ReplaceAll(f.source, "_", " "))
		p.Realized += (f.price-p.Avg)*cut - f.fee*min(1, math.Abs(cut/f.signed))
	}
	switch {
	case p.Qty == was:
	case p.Qty == 0:
		p.Avg = 0
		p.log(now, "sync", fmt.Sprintf("Position closed outside the autopilot (%s).", how))
	default:
		p.log(now, "sync", fmt.Sprintf("Position reduced outside the autopilot; now %s.", holding(p.Qty, p.Spec.Symbol)))
	}
	return nil
}

func position(pf paper.Portfolio, symbol string) *paper.Position {
	for i := range pf.Positions {
		if pf.Positions[i].Symbol == symbol {
			return &pf.Positions[i]
		}
	}
	return nil
}

func levels(stop, target *float64) string {
	var parts []string
	if stop != nil {
		parts = append(parts, "stop "+usd(*stop))
	}
	if target != nil {
		parts = append(parts, "target "+usd(*target))
	}
	return " · " + strings.Join(parts, " · ")
}

func signedUSD(x float64) string {
	if x >= 0 {
		return "+" + usd(x)
	}
	return usd(x)
}
