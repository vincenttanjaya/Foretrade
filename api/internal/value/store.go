package value

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/vincenttanjaya/Foretrade/api/internal/app"
	"github.com/vincenttanjaya/Foretrade/api/internal/yahoo"
)

// Statuses of a company's last read.
const (
	statusReady       = "ready"
	statusUnavailable = "unavailable" // Yahoo serves nothing recent for it
	statusFailed      = "failed"      // could not be read this time; the last measurement is kept
)

// row is a company as stored, without its facts.
type row struct {
	Symbol      string
	Status      string
	Reason      *string
	Attempted   time.Time
	Currency    string
	AccountsAt  *time.Time
	AccountsErr *string
	SECAt       *time.Time
	CIK         int64
	SECCurrency string
	Filings     *filings
	Splits      []yahoo.Split
	SplitsAt    *time.Time

	Price      float64 // of the measurement held, on PriceDate; 0 without one
	PriceDate  time.Time
	MeasuredAt *time.Time
}

func loadRow(ctx context.Context, d *app.Deps, symbol string) (row, error) {
	r := row{Symbol: symbol}
	var fil, spl []byte
	err := d.DB.QueryRow(ctx, `select status, reason, attempted_at, currency, accounts_at, accounts_error, sec_at, cik, sec_currency,
			filings, splits, splits_at, coalesce((measured->>'price')::float8, 0), coalesce((measured->>'priceDate')::date, 'epoch'), measured_at
		from value_companies where symbol = $1`, symbol).
		Scan(&r.Status, &r.Reason, &r.Attempted, &r.Currency, &r.AccountsAt, &r.AccountsErr, &r.SECAt, &r.CIK, &r.SECCurrency, &fil, &spl,
			&r.SplitsAt, &r.Price, &r.PriceDate, &r.MeasuredAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return r, nil
	}
	if err != nil {
		return r, err
	}
	if fil != nil {
		if err := json.Unmarshal(fil, &r.Filings); err != nil {
			return r, err
		}
	}
	return r, json.Unmarshal(spl, &r.Splits)
}

func loadFacts(ctx context.Context, d *app.Deps, symbol, source string) ([]Fact, error) {
	rows, err := d.DB.Query(ctx, `select concept, period_start, period_end, value, filed, estimated, basis, form, accession, tag
		from value_facts where symbol = $1 and source = $2 order by concept, period_end, period_start, filed`, symbol, source)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (f Fact, err error) {
		err = r.Scan(&f.Concept, &f.Start, &f.End, &f.Value, &f.Filed, &f.Estimated, &f.Basis, &f.Form, &f.Accession, &f.SourceName)
		return f, err
	})
}

// save stores one company's read: its row, its measurement when there is one
// (an earlier one is kept otherwise), and the facts of each source that was
// read again. All of it or nothing.
func save(ctx context.Context, d *app.Deps, r row, m *record, facts map[string][]Fact, now time.Time) error {
	var measured []byte
	var at *time.Time
	if m != nil {
		var err error
		if measured, err = json.Marshal(m); err != nil {
			return err
		}
		at = &now
	}
	splits := r.Splits
	if splits == nil {
		splits = []yahoo.Split{}
	}
	tx, err := d.DB.Begin(ctx)
	if err != nil {
		return err
	}
	defer app.Rollback(ctx, tx)
	if _, err := tx.Exec(ctx, `insert into value_companies as c (symbol, status, reason, attempted_at, currency, accounts_at, accounts_error,
			sec_at, cik, sec_currency, filings, splits, splits_at, measured, measured_at)
		values ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15)
		on conflict (symbol) do update set status = excluded.status, reason = excluded.reason, attempted_at = excluded.attempted_at,
			currency = excluded.currency, accounts_at = excluded.accounts_at, accounts_error = excluded.accounts_error,
			sec_at = excluded.sec_at, cik = excluded.cik, sec_currency = excluded.sec_currency, filings = excluded.filings,
			splits = excluded.splits, splits_at = excluded.splits_at, measured = coalesce(excluded.measured, c.measured),
			measured_at = coalesce(excluded.measured_at, c.measured_at)`,
		r.Symbol, r.Status, r.Reason, now, r.Currency, r.AccountsAt, r.AccountsErr, r.SECAt, r.CIK, r.SECCurrency, r.Filings, splits,
		r.SplitsAt, measured, at); err != nil {
		return err
	}
	for source, list := range facts {
		if _, err := tx.Exec(ctx, "delete from value_facts where symbol = $1 and source = $2", r.Symbol, source); err != nil {
			return err
		}
		if _, err := tx.CopyFrom(ctx, pgx.Identifier{"value_facts"},
			[]string{"symbol", "source", "concept", "period_start", "period_end", "value", "filed", "estimated", "basis", "form", "accession", "tag"},
			pgx.CopyFromSlice(len(list), func(i int) ([]any, error) {
				f := list[i]
				return []any{r.Symbol, source, f.Concept, f.Start, f.End, f.Value, f.Filed, f.Estimated, f.Basis, f.Form, f.Accession, f.SourceName}, nil
			})); err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}
