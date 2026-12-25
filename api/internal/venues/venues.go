// Package venues keeps the contracts of the optional price venues in force
// (API contract "Binance stock perps"): stored ones from boot on, a fresh list
// every day.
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
	return nil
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
	_, err = db.Exec(ctx, `insert into futures_contracts (contract, data) select x->>'contract', x from jsonb_array_elements($1::jsonb) x
		on conflict (contract) do update set data = excluded.data, seen_at = now()`, list)
	return err
}
