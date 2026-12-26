// Package store opens the Postgres pool and applies the embedded migrations.
package store

import (
	"context"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"fmt"
	"io/fs"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

//go:embed migrations/*.sql
var migrations embed.FS

// migrateLock is an arbitrary advisory-lock key shared by everything that migrates.
const migrateLock = 7_241_070

// minPool is the least number of connections the pool may grow to, unless the
// URL sets pool_max_conns. The driver's own default is 4 on a small server,
// and three background jobs (the live arena, the signals board, autopilots)
// each keep one while they wait for a model or a venue and need a second to
// go on: one more request waiting for their lock then stopped everything.
const minPool = 16

func Open(ctx context.Context, url string) (*pgxpool.Pool, error) {
	if url == "" {
		return nil, fmt.Errorf("database url is empty")
	}
	cfg, err := pgxpool.ParseConfig(url)
	if err != nil {
		return nil, fmt.Errorf("open db: %w", err)
	}
	if !strings.Contains(url, "pool_max_conns") {
		cfg.MaxConns = max(cfg.MaxConns, minPool)
	}
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, fmt.Errorf("open db: %w", err)
	}
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		return nil, fmt.Errorf("ping db: %w", err)
	}
	return pool, nil
}

// Migrate applies each migrations/*.sql file once, in name order, each in its
// own transaction, recording it in schema_migrations.
func Migrate(ctx context.Context, pool *pgxpool.Pool) error { return migrate(ctx, pool, migrations) }

// MigrationsHash changes when any migration does; tests name the migrated database they copy by it.
func MigrationsHash() (string, error) {
	files, err := fs.Glob(migrations, "migrations/*.sql")
	if err != nil {
		return "", err
	}
	h := sha256.New()
	for _, file := range files {
		body, err := fs.ReadFile(migrations, file)
		if err != nil {
			return "", err
		}
		fmt.Fprintf(h, "%s %d\n%s", file, len(body), body)
	}
	return hex.EncodeToString(h.Sum(nil)[:8]), nil
}

// Pending compares the database with this build and changes nothing: the
// migrations still to apply, and applied ones this build doesn't know (it is
// older than the database).
func Pending(ctx context.Context, pool *pgxpool.Pool) (missing, unknown []string, err error) {
	files, err := fs.Glob(migrations, "migrations/*.sql")
	if err != nil {
		return nil, nil, err
	}
	var exists bool
	if err := pool.QueryRow(ctx, "select to_regclass('schema_migrations') is not null").Scan(&exists); err != nil {
		return nil, nil, err
	}
	var applied []string
	if exists {
		rows, err := pool.Query(ctx, "select version from schema_migrations order by version")
		if err != nil {
			return nil, nil, err
		}
		if applied, err = pgx.CollectRows(rows, pgx.RowTo[string]); err != nil {
			return nil, nil, err
		}
	}
	for _, file := range files {
		version := strings.TrimSuffix(strings.TrimPrefix(file, "migrations/"), ".sql")
		if i := slices.Index(applied, version); i >= 0 {
			applied = slices.Delete(applied, i, i+1)
		} else {
			missing = append(missing, version)
		}
	}
	return missing, applied, nil
}

// migrate is Migrate over any set of migrations/*.sql files (tests replay a
// release's subset to stand up the schema a deployed database has).
func migrate(ctx context.Context, pool *pgxpool.Pool, set fs.FS) error {
	conn, err := pool.Acquire(ctx)
	if err != nil {
		return fmt.Errorf("migrate: %w", err)
	}
	defer conn.Release()
	// Serializes concurrent boots and parallel test packages on one database.
	if _, err := conn.Exec(ctx, "select pg_advisory_lock($1)", migrateLock); err != nil {
		return fmt.Errorf("migrate: lock: %w", err)
	}
	defer conn.Exec(context.WithoutCancel(ctx), "select pg_advisory_unlock($1)", migrateLock)

	if _, err := conn.Exec(ctx, `create table if not exists schema_migrations (
		version text primary key, applied_at timestamptz not null default now())`); err != nil {
		return fmt.Errorf("migrate: %w", err)
	}
	files, err := fs.Glob(set, "migrations/*.sql") // sorted
	if err != nil {
		return err
	}
	rows, err := conn.Query(ctx, "select version from schema_migrations")
	if err != nil {
		return fmt.Errorf("migrate: %w", err)
	}
	applied, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return fmt.Errorf("migrate: %w", err)
	}
	for _, file := range files {
		version := strings.TrimSuffix(strings.TrimPrefix(file, "migrations/"), ".sql")
		if slices.Contains(applied, version) {
			continue
		}
		body, err := fs.ReadFile(set, file)
		if err != nil {
			return err
		}
		tx, err := conn.Begin(ctx)
		if err != nil {
			return fmt.Errorf("migrate %s: %w", version, err)
		}
		// Exec without arguments uses the simple protocol, so a file may hold many statements.
		if _, err := tx.Exec(ctx, string(body)); err != nil {
			tx.Rollback(ctx)
			return fmt.Errorf("migrate %s: %w", version, err)
		}
		if _, err := tx.Exec(ctx, "insert into schema_migrations (version) values ($1)", version); err != nil {
			tx.Rollback(ctx)
			return fmt.Errorf("migrate %s: %w", version, err)
		}
		if err := tx.Commit(ctx); err != nil {
			return fmt.Errorf("migrate %s: %w", version, err)
		}
	}
	return nil
}
