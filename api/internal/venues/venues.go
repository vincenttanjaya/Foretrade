// Package venues keeps what the exchanges offer in force, stored ones from
// boot on and a fresh read every day: Binance's contracts (API contract
// "Binance stock perps") and PopDEX's margin terms (terms.go). It records what
// they changed and tells whom it concerns (tell.go; "What changed on the exchanges").
package venues

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/vincenttanjaya/Foretrade/api/internal/market"
	"github.com/vincenttanjaya/Foretrade/api/internal/paper"
)

const (
	daily      = 24*time.Hour + time.Minute // past the client's own day-long copy
	unmatched  = 15 * time.Minute           // some contracts wait for a price here to be compared with
	afterError = time.Minute                // when the venue named no time to come back
)

// Restore puts the stored contracts in force. Call it before anything reads
// positions: one held in such a contract has no name or terms without it, also
// on a server that no longer reads Binance.
func Restore(ctx context.Context, db *pgxpool.Pool) error {
	rows, err := db.Query(ctx, "select data from futures_contracts order by contract")
	if err != nil {
		return err
	}
	list, err := pgx.CollectRows(rows, pgx.RowTo[[]byte])
	if err != nil {
		return err
	}
	stored := make([]market.FuturesContract, 0, len(list))
	for _, data := range list {
		var c market.FuturesContract
		if err := json.Unmarshal(data, &c); err != nil {
			slog.Error("venues: stored binance contract skipped", "err", err) // the next read replaces it
			continue
		}
		stored = append(stored, c)
	}
	market.RestoreFutures(stored)
	return restoreTerms(ctx, db)
}

// Run reads the contracts now and every day, until ctx ends. It returns at
// once where Binance is turned off.
func Run(ctx context.Context, db *pgxpool.Pool, mkt *market.Client) {
	if mkt.Futures == nil {
		return
	}
	for ctx.Err() == nil {
		t := time.NewTimer(refresh(ctx, db, mkt))
		select {
		case <-ctx.Done():
		case <-t.C:
		}
		t.Stop()
	}
}

// refresh reads and stores the contracts once and says when to do it again: not
// before the venue will be asked again when it turned this server away.
func refresh(ctx context.Context, db *pgxpool.Pool, mkt *market.Client) (wait time.Duration) {
	offered, waiting, err := mkt.RefreshFutures(ctx)
	if err != nil {
		if ctx.Err() == nil && !errors.Is(err, market.ErrVenueUnavailable) { // that one is logged once, where it is found
			slog.Warn("venues: binance contracts not read", "err", err)
		}
		wait = afterError
		if at := mkt.Futures.Status().RetryAt; at != nil {
			wait = max(wait, time.Until(*at)+time.Second)
		}
		return wait
	}
	if err := save(ctx, db, offered); err != nil && ctx.Err() == nil {
		slog.Error("venues: binance contracts not stored", "err", err)
	}
	if waiting > 0 {
		return unmatched
	}
	return daily
}

func save(ctx context.Context, db *pgxpool.Pool, offered []market.FuturesContract) error {
	if len(offered) == 0 {
		return nil
	}
	list, err := json.Marshal(offered)
	if err != nil {
		return err
	}
	return pgx.BeginFunc(ctx, db, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, "select contract, coalesce(data->>'status', ''), seen_at from futures_contracts for update")
		if err != nil {
			return err
		}
		old := map[string]known{}
		var c string
		var k known
		if _, err := pgx.ForEachRow(rows, []any{&c, &k.Status, &k.Seen}, func() error { old[c] = k; return nil }); err != nil {
			return err
		}
		if err := record(ctx, tx, compareBinance(old, offered, time.Now().UTC())); err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `insert into futures_contracts (contract, data) select x->>'contract', x from jsonb_array_elements($1::jsonb) x
			on conflict (contract) do update set data = excluded.data, seen_at = now()`, list)
		return err
	})
}

// newListing is how recently a contract must have started trading for its
// first sight here to be news: others were there and only now matched.
const newListing = 7 * 24 * time.Hour

// compareBinance is which stock perps Binance listed, dropped, halted or
// resumed since old. Its margin terms are not among them: it shows those to
// its own customers only (paper/perp_binance.go).
func compareBinance(old map[string]known, offered []market.FuturesContract, now time.Time) (changes []Change) {
	symbols := map[string]string{}
	for _, f := range market.FuturesInstruments() {
		symbols[f.Contract.Contract] = f.Symbol
	}
	state := func(s string) string {
		switch s {
		case "TRADING":
			return trading
		case "DELISTED": // market.RefreshFutures' word for one that left the list
			return paper.Delisted
		}
		return paper.Halted
	}
	for _, x := range offered {
		was, seen := old[x.Contract]
		c := Change{Venue: Binance, Contract: x.Contract, Symbol: symbols[x.Contract], BeforeAt: was.Seen, At: now}
		is, before := state(x.Status), state(was.Status)
		switch {
		case !seen:
			if len(old) > 0 && is == trading && !x.Onboard.IsZero() && now.Sub(x.Onboard) < newListing {
				c.Kind, c.BeforeAt = KindListed, x.Onboard
			}
		case is == before:
		case is == paper.Delisted:
			c.Kind = KindDelisted
		case is == paper.Halted:
			c.Kind = KindHalted
		case before == paper.Delisted:
			c.Kind = KindListed
		default:
			c.Kind = KindResumed
		}
		if c.Kind != "" {
			changes = append(changes, c)
		}
	}
	return changes
}
