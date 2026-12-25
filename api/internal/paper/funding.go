package paper

import (
	"context"
	"log/slog"
	"maps"
	"net/http"
	"slices"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/vincenttanjaya/Foretrade/api/internal/httpx"
	"github.com/vincenttanjaya/Foretrade/api/internal/market"
)

// Funding of perp accounts. Every hour an open position is charged
// −qty × price × rate: longs pay shorts when the rate is positive. The rate is
// the one PopDEX settled for its contract, or, as an ESTIMATE (perp.go),
// Hyperliquid's where PopDEX has none; the price is the close of the hourly
// candle that ends there on the venue the symbol is priced at. The quantity is the one held at the top of the hour,
// rebuilt from the trades, so booking a minute late or after a restart changes
// nothing: each account carries the last hour it settled (accounts.funded_to),
// and an hour moves it, the cash and the rows of perp_cash in one transaction.
const (
	// fundingGrace: an hour is settled once it is this old, so the venue has
	// published it and every order stamped before it has committed.
	fundingGrace = time.Minute
	// fundingGiveUp: an hour with no published rate or price this long after it
	// passed never gets one (a coin neither venue has a perp for, a delisting).
	fundingGiveUp = 10 * time.Minute
	// fundingCatchUp bounds the hours made up after the server was off. Older
	// ones, like those with no rate, are not charged; accounts.funding_missed counts them.
	fundingCatchUp = 7 * 24 * time.Hour
	// maxFundingReads: symbols read per pass (a minute). Each costs about 50 of
	// Hyperliquid's 1,200 weight a minute, which the live marks need most of.
	maxFundingReads = 10
)

// hourRate is one symbol-hour's funding terms; !priced = nothing can be charged.
type hourRate struct {
	rate, price float64
	priced      bool
	free        bool // the venue settles nothing at this hour
}

// fundingSeries is one symbol's settled rates and hourly closes up to the hour `to`.
type fundingSeries struct {
	to     time.Time
	rates  map[int64]float64 // by unix hour
	prices []Point           // candle close time → close
	free   map[int64]bool    // hours without a settlement, where a venue has them (perp_binance.go)
}

// runFunding settles the hours that have passed, at once (the server may have
// been off for some) and then every minute, until ctx ends.
func (e *Engine) runFunding(ctx context.Context) {
	t := time.NewTicker(time.Minute)
	defer t.Stop()
	for ctx.Err() == nil {
		if err := e.settleFunding(ctx, time.Now()); err != nil && ctx.Err() == nil {
			slog.Error("paper funding", "err", err)
		}
		select {
		case <-ctx.Done():
		case <-t.C:
		}
	}
}

// settleFunding books every hour due at now for every perp account that held
// something. A symbol whose rate cannot be read waits for the next pass, and
// its account's later hours with it: hours are booked in order.
func (e *Engine) settleFunding(ctx context.Context, now time.Time) error {
	e.fundingMu.Lock()
	defer e.fundingMu.Unlock()
	due := now.UTC().Add(-fundingGrace).Truncate(time.Hour)
	rows, err := e.db.Query(ctx, `select user_id::text from accounts a where mode = 'perp' and funded_to < $1
		and (exists (select 1 from positions p where p.user_id = a.user_id)
			or exists (select 1 from trades t where t.user_id = a.user_id and t.created_at >= a.funded_to)) order by user_id`, due)
	if err != nil {
		return err
	}
	users, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return err
	}
	read := map[string]bool{} // each symbol is read at most once a pass
	for _, user := range users {
		for {
			need, done, err := e.bookFunding(ctx, user, due, func(symbol string, hour time.Time) (hourRate, bool) {
				return e.funding[symbol].at(hour, now)
			})
			if err != nil {
				if ctx.Err() != nil {
					return ctx.Err()
				}
				slog.Error("paper funding", "user", user, "err", err)
			}
			if err != nil || done {
				break
			}
			ready := true
			for _, symbol := range need {
				if read[symbol] || len(read) >= maxFundingReads {
					ready = false
					continue
				}
				read[symbol] = true
				series, err := e.readFunding(ctx, symbol, due)
				if err != nil {
					slog.Warn("paper funding: rate unavailable, trying again next minute", "symbol", symbol, "err", err)
					ready = false
					continue
				}
				if e.funding == nil {
					e.funding = map[string]*fundingSeries{}
				}
				e.funding[symbol] = series
			}
			if !ready {
				break
			}
		}
	}
	return nil
}

// fundingRates are PopDEX's own for a contract it lists. Hyperliquid's stand in
// for the other symbols, and while PopDEX can't be read.
func (e *Engine) fundingRates(ctx context.Context, symbol string, from, to time.Time) ([]market.FundingRate, bool, error) {
	if perpTermsFor(symbol).Contract != "" {
		rates, listed, err := e.market.PopdexFunding(ctx, symbol, from, to)
		if err == nil && listed {
			return rates, true, nil
		}
		slog.Warn("paper funding: no rate from PopDEX, using Hyperliquid's", "symbol", symbol, "err", err)
	}
	return e.market.FundingHistory(ctx, symbol, from, to)
}

// readFunding reads symbol's rates and hourly closes for the catch-up window ending at the hour to.
func (e *Engine) readFunding(ctx context.Context, symbol string, to time.Time) (*fundingSeries, error) {
	if f, ok := market.FuturesOf(symbol); ok {
		return e.readBinanceFunding(ctx, f, to)
	}
	s := &fundingSeries{to: to, rates: map[int64]float64{}}
	rates, listed, err := e.fundingRates(ctx, symbol, to.Add(-fundingCatchUp), to)
	if err != nil || !listed {
		return s, err
	}
	for _, r := range rates {
		s.rates[r.Hour.Unix()] = r.Rate
	}
	s.prices, err = e.hourlyCloses(ctx, symbol, to)
	return s, err
}

// hourlyCloses are symbol's hourly closes over the catch-up window ending at the hour to.
func (e *Engine) hourlyCloses(ctx context.Context, symbol string, to time.Time) (closes []Point, err error) {
	bars, err := e.market.CandlesBefore(ctx, symbol, "1h", to, int(fundingCatchUp/time.Hour)+2)
	for _, b := range bars {
		closes = append(closes, Point{b.T + 3600, b.C})
	}
	return closes, err
}

// at is the terms of one hour; ok is false while they can still turn up.
func (s *fundingSeries) at(hour, now time.Time) (r hourRate, ok bool) {
	if s == nil || hour.After(s.to) {
		return r, false
	}
	if s.free[hour.Unix()] {
		return hourRate{free: true}, true
	}
	rate, published := s.rates[hour.Unix()]
	price := closeAt(s.prices, hour.Unix())
	if published && price > 0 {
		return hourRate{rate: rate, price: price, priced: true}, true
	}
	return r, now.Sub(hour) >= fundingGiveUp
}

// bookFunding settles the user's next unsettled hour with a position, up to
// due, under the account lock. need names the symbols whose terms it lacks
// (nothing is booked then); done means no hour is left.
// ponytail: reads the account's trades again for each hour booked; keep the
// quantities per hour if one account's history or catch-up grows large.
func (e *Engine) bookFunding(ctx context.Context, userID string, due time.Time, terms func(symbol string, hour time.Time) (hourRate, bool)) (need []string, done bool, err error) {
	err = pgx.BeginFunc(ctx, e.db, func(tx pgx.Tx) error {
		acct, positions, err := load(ctx, tx, userID, true)
		if err != nil {
			return err
		}
		if acct.Mode != ModePerp { // reset to standard meanwhile
			done = true
			return nil
		}
		var from time.Time
		if err := tx.QueryRow(ctx, "select funded_to from accounts where user_id = $1", userID).Scan(&from); err != nil {
			return err
		}
		rows, err := tx.Query(ctx, `select symbol, side, qty, created_at from trades where user_id = $1 order by created_at, seq`, userID)
		if err != nil {
			return err
		}
		trades, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (t Trade, err error) {
			return t, r.Scan(&t.Symbol, &t.Side, &t.Qty, &t.CreatedAt)
		})
		if err != nil {
			return err
		}
		// Skip the hours nothing was held, and the ones past the catch-up.
		settled, missed := from.UTC(), 0
		var held map[string]float64
		hour := settled.Add(time.Hour)
		for ; !hour.After(due); hour = hour.Add(time.Hour) {
			held = maps.Clone(holdings(trades, hour))
			maps.DeleteFunc(held, func(_ string, q float64) bool { return q == 0 })
			if len(held) > 0 {
				if !hour.Before(due.Add(-fundingCatchUp)) {
					break
				}
				missed += len(held)
			}
			settled = hour
		}
		done = hour.After(due)
		type charge struct {
			symbol             string
			qty, rate, px, usd float64
		}
		var charges []charge
		total := 0.0
		if !done {
			hourMissed := 0
			for _, symbol := range slices.Sorted(maps.Keys(held)) {
				r, ok := terms(symbol, hour)
				switch {
				case !ok:
					need = append(need, symbol)
				case r.free:
				case !r.priced:
					hourMissed++
				default:
					most := perpTermsFor(symbol).fundingBound()
					rate := max(-most, min(r.rate, most))
					c := charge{symbol, held[symbol], rate, r.price, -held[symbol] * r.price * rate}
					charges = append(charges, c)
					total += c.usd
				}
			}
			if len(need) > 0 {
				charges, total = nil, 0
			} else {
				settled, missed = hour, missed+hourMissed
			}
		}
		if settled.Equal(from) {
			return nil
		}
		for _, c := range charges {
			if _, err := tx.Exec(ctx, `insert into perp_cash (user_id, kind, symbol, at, qty, price, rate, amount)
				values ($1, 'funding', $2, $3, $4, $5, $6, $7)`, userID, c.symbol, hour, c.qty, c.px, c.rate, c.usd); err != nil {
				return err
			}
			if heldSince(trades, c.symbol, hour) {
				if _, err := tx.Exec(ctx, "update positions set funding = funding + $3 where user_id = $1 and symbol = $2", userID, c.symbol, c.usd); err != nil {
					return err
				}
			}
		}
		if _, err := tx.Exec(ctx, `update accounts set funded_to = $2, funding = funding + $3, funding_missed = funding_missed + $4 where user_id = $1`,
			userID, settled, total, missed); err != nil {
			return err
		}
		if len(charges) == 0 && missed == 0 {
			return nil // only the clock moved: no new account state
		}
		if err := addCash(ctx, tx, userID, &acct, total); err != nil {
			return err
		}
		return coverShortfall(ctx, tx, userID, &acct, positions)
	})
	return need, done, err
}

// heldSince reports that the position symbol held at `at` is still the one
// held now: never flat or on the other side since. Funding booked late counts
// toward the position it was charged on only.
func heldSince(trades []Trade, symbol string, at time.Time) bool {
	qty, side := 0.0, 0.0
	for _, t := range trades {
		if t.Symbol != symbol {
			continue
		}
		if side == 0 && !t.CreatedAt.Before(at) {
			side = qty
		}
		if qty += signedQty(t); flat(qty, t.Qty) {
			qty = 0
		}
		if side != 0 && qty*side <= 0 {
			return false
		}
	}
	return qty != 0
}

// coverShortfall is the simulated insurance fund: once a perp account holds
// nothing, a loss beyond its collateral is written off, so it ends at zero.
func coverShortfall(ctx context.Context, tx pgx.Tx, userID string, acct *account, positions map[string]position) error {
	if acct.Mode != ModePerp || len(positions) > 0 || acct.Cash >= 0 {
		return nil
	}
	// Stamped now, after the fill or funding that caused it.
	if _, err := tx.Exec(ctx, `insert into perp_cash (user_id, kind, at, amount) values ($1, 'insurance', clock_timestamp(), $2)`, userID, -acct.Cash); err != nil {
		return err
	}
	return addCash(ctx, tx, userID, acct, -acct.Cash)
}

// CashEntry is one perp_cash row: GET /api/portfolio/funding.
type CashEntry struct {
	Kind   string    `json:"kind"`   // funding | insurance
	Symbol string    `json:"symbol"` // "" for insurance
	At     time.Time `json:"at"`     // the hour a funding payment is for
	Qty    float64   `json:"qty"`    // signed, held at that hour
	Price  float64   `json:"price"`
	Rate   float64   `json:"rate"`   // hourly, as a fraction
	Amount float64   `json:"amount"` // the change in cash: < 0 = paid
}

// Funding is the newest entries first; limit is clamped to 1..500.
func (e *Engine) Funding(ctx context.Context, userID string, limit int) ([]CashEntry, error) {
	rows, err := e.db.Query(ctx, `select kind, symbol, at, qty, price, rate, amount from perp_cash
		where user_id = $1 order by at desc, kind, symbol limit $2`, userID, min(max(limit, 1), 500))
	if err != nil {
		return nil, err
	}
	out, err := pgx.CollectRows(rows, pgx.RowToStructByPos[CashEntry])
	if out == nil {
		out = []CashEntry{}
	}
	return out, err
}

func (e *Engine) handleFunding(w http.ResponseWriter, r *http.Request) {
	limit := 100
	if s := r.URL.Query().Get("limit"); s != "" {
		n, err := strconv.Atoi(s)
		if err != nil || n < 1 || n > 500 {
			writeErr(w, r, invalid("limit must be 1..500."))
			return
		}
		limit = n
	}
	entries, err := e.Funding(r.Context(), httpx.UserID(r.Context()), limit)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"entries": entries})
}
