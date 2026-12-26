package mcp

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"slices"
	"strings"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"

	"github.com/vincenttanjaya/Foretrade/api/internal/alerts"
	"github.com/vincenttanjaya/Foretrade/api/internal/paper"
	"github.com/vincenttanjaya/Foretrade/api/internal/plan"
)

const (
	draftLife = 5 * time.Minute // the prices a preview shows are not worth more
	maxDrafts = 20              // open at once, per user
	maxDrift  = 1.0             // percent the fill may be off the one shown, either way
	draftNote = "Placed with an access token"
)

// writes change the paper account and what belongs to it; every one needs ScopePaper.
func (s *Service) writes() []tool {
	list := []tool{
		{name: "preview_paper_order", title: "Preview a paper order", outside: true,
			description: "Step 1 of a PAPER order (simulated money): checks a market order against the account and the user's rules and shows its fill, fee, margin, liquidation and result at the stop and target. Nothing is placed. Returns a draft_id for place_paper_order, valid for five minutes, or why it can't be placed.",
			schema: object(m{"symbol": symbolArg, "side": choice("long buys, short sells. The opposite side of an open position reduces it.", "long", "short"),
				"value_usd": number("Order value in USD, at least 10. Give this or qty."), "qty": number("Size in units. Give this or value_usd."),
				"stop_loss": number("Stop price in USD."), "target": number("Take-profit price in USD."),
				"leverage": whole("Leverage setting; only for a paper account on perpetual exchange rules.", 1, 125)}, "symbol", "side"),
			run: bind(s.runPreview)},
		{name: "place_paper_order", title: "Place a previewed paper order", outside: true, again: true, destructive: true,
			description: "Step 2 of a PAPER order: places exactly the previewed order, once, at the price now. Call it only after the user saw the preview and said yes. Calling it again with the same draft_id never places a second order. It refuses when the price moved more than 1% from the preview.",
			schema: object(m{"draft_id": text("From preview_paper_order."),
				"accept_rules": several("Rules the preview says the order breaks and the user explicitly agreed to go past, by their rule name.", 20, text("Rule."))}, "draft_id"),
			run: bind(s.runPlace)},
		{name: "set_paper_exits", title: "Set a paper stop or target", outside: true, again: true, destructive: true,
			description: "Sets, moves or clears the stop and the final target of an open PAPER position. What is left out stays; partial targets and a trailing stop stay too. Never touches a real account.",
			schema: object(m{"symbol": symbolArg, "stop_loss": number("New stop price in USD."), "target": number("New target price in USD."),
				"clear_stop": flag("Remove the stop."), "clear_target": flag("Remove the target.")}, "symbol"),
			run: bind(s.runExits)},
		{name: "close_paper_position", title: "Close a paper position", outside: true, destructive: true,
			description: "Closes an open PAPER position, or a part of it, at the price now. Ask the user first. Never touches a real account.",
			schema: object(m{"symbol": symbolArg, "qty_now": number("The position's size as positions shows it. The close is refused when it is another by now, so a repeated call closes nothing twice."),
				"pct": number("Part to close in percent. 100 when left out.")}, "symbol", "qty_now"),
			run: bind(s.runClose)},
		{name: "add_alert", title: "Add a price alert", outside: true,
			description: "Tells the user when a market's price goes above or below a level. It only notifies and never trades.",
			schema: object(m{"symbol": symbolArg, "when": choice("Which way the price must cross.", "above", "below"), "price": number("Level in USD."),
				"note": text("What to remind the user of, at most 500 characters.")}, "symbol", "when", "price"),
			run: bind(s.runAlert)},
		{name: "add_to_watchlist", title: "Watch a market", again: true,
			description: "Puts a market on the user's first watchlist, or changes its note and target there.",
			schema:      object(m{"symbol": symbolArg, "note": text("Why it is watched, at most 200 characters. Left out, a note already there stays."), "target": number("A price to compare with, in the market's own currency.")}, "symbol"),
			run:         bind(s.runWatch)},
		{name: "add_journal_note", title: "Add to a trade's note",
			description: "Adds text under the user's journal note on one of their own PAPER trades. What they wrote stays.",
			schema:      object(m{"trade_id": text("From journal, starting with p_."), "text": text("What to add.")}, "trade_id", "text"),
			run:         bind(s.runNote)},
	}
	for i, t := range list {
		list[i].paper = true
		list[i].run = func(ctx context.Context, c caller, args json.RawMessage) (any, error) {
			v, err := t.run(ctx, c, args)
			slog.Info("mcp: paper tool", "tool", t.name, "user", c.user, "token", c.token, "ok", err == nil)
			return v, err
		}
	}
	return list
}

// errDry undoes a fill that was only made to see what it does.
var errDry = errors.New("mcp: dry run")

func (s *Service) runPreview(ctx context.Context, c caller, in struct {
	Symbol   string   `json:"symbol"`
	Side     string   `json:"side"`
	Value    *float64 `json:"value_usd"`
	Qty      *float64 `json:"qty"`
	StopLoss *float64 `json:"stop_loss"`
	Target   *float64 `json:"target"`
	Leverage *int     `json:"leverage"`
}) (any, error) {
	if s.d.Plan == nil {
		return nil, errNoPlan
	}
	info, err := known(in.Symbol)
	if err != nil {
		return nil, err
	}
	side, err := orderSide(in.Side)
	if err != nil {
		return nil, err
	}
	if (in.Value == nil) == (in.Qty == nil) {
		return nil, bad("Give value_usd or qty, one of them.")
	}
	if in.Value != nil && !(*in.Value >= 10) {
		return nil, bad("A paper order is worth at least $10.")
	}
	check, err := s.d.Plan.CheckOrder(ctx, c.user, plan.OrderCheck{Symbol: info.Symbol, Side: side, Notional: in.Value, Qty: in.Qty, StopLoss: in.StopLoss, TakeProfit: in.Target, Leverage: in.Leverage})
	if err != nil {
		return nil, err
	}
	out := m{"account": "paper", "symbol": info.Symbol, "side": map[string]string{"buy": "long", "sell": "short"}[side], "rules_check": verdict(check), "can_be_placed": false}
	if check.Level == plan.Blocked {
		out["why_not"] = "The user's own rules block this order. They can change a rule in the web app; it can't be gone past here."
		return out, nil
	}
	accept := []string{}
	for _, l := range check.Broken(plan.Careful) {
		accept = append(accept, string(l.Key))
	}

	// The engine itself fills the order and takes it back, so the preview can't differ from what placing it would do.
	req := paper.OrderRequest{Symbol: info.Symbol, Side: side, Notional: in.Value, Qty: in.Qty, StopLoss: in.StopLoss, TakeProfit: in.Target, Leverage: in.Leverage, Source: "agent", Note: draftNote, Accept: accept, ByHand: true}
	var fill paper.Trade
	var after paper.Portfolio
	_, _, err = s.d.Paper.OrdersTx(ctx, c.user, []paper.OrderRequest{req}, func(_ pgx.Tx, trades []paper.Trade, p paper.Portfolio) error {
		fill, after = trades[0], p
		return errDry
	})
	if !errors.Is(err, errDry) {
		return nil, err
	}
	if fill.Notional < 10 {
		return nil, bad("A paper order is worth at least $10.")
	}
	req.Notional, req.Qty, req.Accept = nil, &fill.Qty, nil
	id, expires, err := s.draft(ctx, c, req, fill.Price)
	if err != nil {
		return nil, err
	}

	order := m{"basis": estimate, "fill_price": fill.Price, "qty": fill.Qty, "value_usd": fill.Notional, "fee_usd": fill.Fee}
	out["can_be_placed"], out["draft_id"], out["expires_at"], out["order"] = true, id, expires, order
	i := slices.IndexFunc(after.Positions, func(p paper.Position) bool { return p.Symbol == info.Symbol })
	if i < 0 {
		order["result_usd"] = fill.RealizedPnl
		out["after"] = "This closes the paper position."
	} else {
		p := after.Positions[i]
		view := paperPosition(p)
		view["result_at_stop_usd"], view["result_at_target_usd"] = stopResult(after, p), resultAt(after, p, p.TakeProfit)
		view["result_basis"] = "estimate: the whole position from its entry to that price, closing fee and slippage included, the opening fee not; a gap can fill worse"
		if p.StopLoss == nil {
			view["warning"] = "No stop: nothing limits the loss before " + map[bool]string{true: "liquidation.", false: "the position is worth nothing."}[p.Perp != nil]
			if p.Perp == nil && p.Qty < 0 {
				view["warning"] = "No stop on a short: nothing limits the loss."
			}
		}
		out["after"] = view
	}
	out["account_after"] = m{"equity": after.Equity, "cash": after.Cash, "buying_power": after.BuyingPower}
	if after.Perp != nil {
		out["account_after"].(m)["free_margin"], out["account_after"].(m)["margin_ratio_pct"] = after.Perp.FreeMargin, after.Perp.MarginRatioPct
	}
	out["next"] = "Show this to the user. Call place_paper_order with draft_id only after they say yes."
	if len(accept) > 0 {
		out["rules_to_accept"] = accept
		out["next"] = "Show this to the user, with the rules it breaks. Call place_paper_order with draft_id only after they say yes, and with accept_rules only for rules they agreed to go past."
	}
	return out, nil
}

// resultAt is what position p makes, or loses, when it is closed at price; nil without one.
func resultAt(of paper.Portfolio, p paper.Position, price *float64) *float64 {
	if price == nil {
		return nil
	}
	f := paper.BookAt(p.Qty, p.AvgPrice, -p.Qty, paper.FillPrice(*price, p.Qty < 0), of.FeeRateOn(p.Symbol))
	return new(round2(f.Realized))
}

// stopResult is the result at the position's stop; nil when it is liquidated first.
func stopResult(of paper.Portfolio, p paper.Position) *float64 {
	if stopTooLate(p) {
		return nil
	}
	return resultAt(of, p, p.StopLoss)
}

// draft stores a previewed order for the token that asked, and clears away old ones.
func (s *Service) draft(ctx context.Context, c caller, req paper.OrderRequest, price float64) (id string, expires time.Time, err error) {
	if _, err = s.d.DB.Exec(ctx, "delete from paper_drafts where user_id = $1 and created_at < now() - interval '1 day'", c.user); err != nil {
		return "", expires, err
	}
	var open int
	if err = s.d.DB.QueryRow(ctx, "select count(*) from paper_drafts where user_id = $1 and trade is null and expires_at > now()", c.user).Scan(&open); err != nil {
		return "", expires, err
	}
	if open >= maxDrafts {
		return "", expires, bad("%d previewed orders are waiting already. Place one, or wait until they expire in a few minutes.", open)
	}
	err = s.d.DB.QueryRow(ctx, `insert into paper_drafts (token_id, user_id, input, price, expires_at) values ($1, $2, $3, $4, now() + $5::interval) returning id::text, expires_at`,
		c.token, c.user, req, price, draftLife).Scan(&id, &expires)
	return id, expires, err
}

// moved is the refusal of a fill too far from the one shown.
type moved struct{ shown, now float64 }

func (e *moved) Error() string {
	return fmt.Sprintf("The price moved: the preview showed a fill at %s and it would be %s now. Nothing was placed. Preview it again.", paper.Money(e.shown), paper.Money(e.now))
}

var errDraftGone = errors.New("mcp: draft gone")

// runPlace fills a draft once. The trade carries the draft's id under a unique
// index and the draft is marked in the same transaction, so two calls at once,
// or one repeated after a lost answer, end in one trade.
func (s *Service) runPlace(ctx context.Context, c caller, in struct {
	ID     string   `json:"draft_id"`
	Accept []string `json:"accept_rules"`
}) (any, error) {
	in.ID = strings.ToLower(strings.TrimSpace(in.ID))
	req, price, expired, placed, err := s.drafted(ctx, c, in.ID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, bad("There is no such draft for this access token. Preview the order first.")
	}
	switch {
	case err != nil:
		return nil, err
	case placed != nil:
		return already(placed), nil
	case expired:
		return nil, bad("This preview has expired. Nothing was placed. Preview the order again.")
	}
	req.ProposalID, req.Accept, req.ByHand = &in.ID, in.Accept, true
	trades, p, err := s.d.Paper.OrdersTx(ctx, c.user, []paper.OrderRequest{req}, func(tx pgx.Tx, trades []paper.Trade, _ paper.Portfolio) error {
		if math.Abs(trades[0].Price/price-1)*100 > maxDrift {
			return &moved{price, trades[0].Price}
		}
		tag, err := tx.Exec(ctx, "update paper_drafts set trade = $4 where id = $1 and token_id = $2 and user_id = $3 and trade is null and expires_at > clock_timestamp()", in.ID, c.token, c.user, trades[0])
		if err == nil && tag.RowsAffected() == 0 {
			return errDraftGone // it expired, or its token was removed, meanwhile
		}
		return err
	})
	var off *moved
	var rule *paper.RuleError
	switch {
	case errors.Is(err, paper.ErrProposalFilled): // by a call that ran beside this one
		if _, _, _, placed, err = s.drafted(ctx, c, in.ID); err != nil {
			return nil, err
		}
		if placed == nil {
			return nil, bad("This order was already placed.")
		}
		return already(placed), nil
	case errors.Is(err, paper.ErrCommit):
		slog.Error("mcp: place", "err", err)
		return nil, bad("Whether the order was stored is not known. Call place_paper_order again with the same draft_id: it never places a second one.")
	case errors.Is(err, errDraftGone):
		return nil, bad("This preview has expired. Nothing was placed. Preview the order again.")
	case errors.As(err, &off):
		return nil, bad("%s", off.Error())
	case errors.As(err, &rule) && rule.Remind:
		return nil, bad("Nothing was placed: the order breaks a rule the user asked to be reminded of. %s Ask them. If they want to go past it, call again with accept_rules %s.", rule.Msg, strings.Join(rule.Rules, ", "))
	case err != nil:
		return nil, err
	}
	out := m{"account": "paper", "placed": true, "already_placed": false, "trade": tradeView(trades[0]), "equity": p.Equity}
	if i := slices.IndexFunc(p.Positions, func(x paper.Position) bool { return x.Symbol == req.Symbol }); i >= 0 {
		out["position"] = paperPosition(p.Positions[i])
	}
	return out, nil
}

// drafted reads the draft id of c's own token; placed is its fill, nil before.
func (s *Service) drafted(ctx context.Context, c caller, id string) (req paper.OrderRequest, price float64, expired bool, placed *paper.Trade, err error) {
	err = s.d.DB.QueryRow(ctx, "select input, price, expires_at <= now(), trade from paper_drafts where id::text = $1 and token_id = $2 and user_id = $3", id, c.token, c.user).
		Scan(&req, &price, &expired, &placed)
	return req, price, expired, placed, err
}

func already(t *paper.Trade) m {
	return m{"account": "paper", "placed": true, "already_placed": true, "note": "This draft was placed before. Nothing new was placed.", "trade": tradeView(*t)}
}

func tradeView(t paper.Trade) m {
	return m{"account": "paper", "symbol": t.Symbol, "side": t.Side, "qty": t.Qty, "fill_price": t.Price, "value_usd": t.Notional, "fee_usd": t.Fee, "realized_pnl": t.RealizedPnl, "at": t.CreatedAt}
}

func (s *Service) runExits(ctx context.Context, c caller, in struct {
	Symbol      string   `json:"symbol"`
	StopLoss    *float64 `json:"stop_loss"`
	Target      *float64 `json:"target"`
	ClearStop   bool     `json:"clear_stop"`
	ClearTarget bool     `json:"clear_target"`
}) (any, error) {
	info, err := known(in.Symbol)
	if err != nil {
		return nil, err
	}
	var stop, target paper.Level
	switch {
	case in.ClearStop && in.StopLoss != nil, in.ClearTarget && in.Target != nil:
		return nil, bad("Set a level or clear it, not both.")
	case !in.ClearStop && !in.ClearTarget && in.StopLoss == nil && in.Target == nil:
		return nil, bad("Give stop_loss, target, clear_stop or clear_target.")
	}
	if in.StopLoss != nil || in.ClearStop {
		stop = paper.LevelAt(in.StopLoss)
	}
	if in.Target != nil || in.ClearTarget {
		target = paper.LevelAt(in.Target)
	}
	p, err := s.d.Paper.SetLevels(ctx, c.user, info.Symbol, stop, target)
	if err != nil {
		return nil, err
	}
	i := slices.IndexFunc(p.Positions, func(x paper.Position) bool { return x.Symbol == info.Symbol })
	if i < 0 {
		return nil, paper.ErrNoPosition
	}
	return m{"account": "paper", "position": paperPosition(p.Positions[i])}, nil
}

func (s *Service) runClose(ctx context.Context, c caller, in struct {
	Symbol string   `json:"symbol"`
	QtyNow float64  `json:"qty_now"`
	Pct    *float64 `json:"pct"`
}) (any, error) {
	info, err := known(in.Symbol)
	if err != nil {
		return nil, err
	}
	p, err := s.d.Paper.Portfolio(ctx, c.user)
	if err != nil {
		return nil, err
	}
	i := slices.IndexFunc(p.Positions, func(x paper.Position) bool { return x.Symbol == info.Symbol })
	if i < 0 {
		return nil, paper.ErrNoPosition
	}
	held, want := math.Abs(p.Positions[i].Qty), math.Abs(in.QtyNow)
	if math.Abs(held-want) > 1e-6*held { // results carry nine digits
		return nil, bad("The paper position holds %s now, not %s. Nothing was closed. Read positions again and ask the user.", trim(held), trim(want))
	}
	// Two calls that saw the same account name the same trade, so only one of them fills.
	trade, after, err := s.d.Paper.ClosePart(ctx, c.user, paper.CloseRequest{Symbol: info.Symbol, Pct: in.Pct, ProposalID: new(closeID(c.user, info.Symbol, p.Revision))})
	switch {
	case errors.Is(err, paper.ErrProposalFilled):
		return nil, bad("This close was already made. Read positions again.")
	case errors.Is(err, paper.ErrCommit):
		slog.Error("mcp: close", "err", err)
		return nil, bad("Whether the close was stored is not known. Read positions before you try again.")
	case err != nil:
		return nil, err
	}
	out := m{"account": "paper", "closed": tradeView(trade), "equity": after.Equity, "left": nil}
	if i := slices.IndexFunc(after.Positions, func(x paper.Position) bool { return x.Symbol == info.Symbol }); i >= 0 {
		out["left"] = paperPosition(after.Positions[i])
	}
	return out, nil
}

// closeID names the close of symbol in user's account as it stood at revision.
func closeID(user, symbol string, revision int64) string {
	sum := sha256.Sum256(fmt.Appendf(nil, "close/%s/%s/%d", user, symbol, revision))
	id := uuid.UUID(sum[:16])
	id[6], id[8] = id[6]&0x0f|0x80, id[8]&0x3f|0x80 // version 8: made from what it names
	return id.String()
}

func trim(x float64) string { return fmt.Sprintf("%.9g", x) }

func (s *Service) runAlert(ctx context.Context, c caller, in struct {
	Symbol string  `json:"symbol"`
	When   string  `json:"when"`
	Price  float64 `json:"price"`
	Note   string  `json:"note"`
}) (any, error) {
	info, err := known(in.Symbol)
	if err != nil {
		return nil, err
	}
	a, err := alerts.Create(ctx, s.d, c.user, alerts.Input{Symbol: info.Symbol, Trigger: "price", Op: in.When, Price: in.Price, Action: "notify", Note: in.Note, Source: "agent"})
	if err != nil {
		return nil, err
	}
	return m{"alert": alertView(a)}, nil
}

func (s *Service) runWatch(ctx context.Context, c caller, in struct {
	Symbol string   `json:"symbol"`
	Note   *string  `json:"note"`
	Target *float64 `json:"target"`
}) (any, error) {
	l, err := s.today.Watch(ctx, c.user, "default", in.Symbol, in.Note, in.Target)
	if err != nil {
		return nil, err
	}
	symbols := []string{}
	for _, i := range l.Items {
		symbols = append(symbols, i.Symbol)
	}
	return m{"list": theirs(l.Name, 60), "symbols": symbols}, nil
}

func (s *Service) runNote(ctx context.Context, c caller, in struct {
	TradeID string `json:"trade_id"`
	Text    string `json:"text"`
}) (any, error) {
	if err := s.journal.AppendNote(ctx, c.user, in.TradeID, in.Text); err != nil {
		return nil, err
	}
	return m{"account": "paper", "trade_id": in.TradeID, "added": true}, nil
}
