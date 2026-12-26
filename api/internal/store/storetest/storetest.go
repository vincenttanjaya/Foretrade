// Package storetest gives DB tests a migrated pool on DATABASE_URL_TEST (or a
// database of their own) and a throwaway user. Tests skip when the variable is unset.
package storetest

import (
	"context"
	"crypto/rand"
	"net/url"
	"os"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/vincenttanjaya/Foretrade/api/internal/store"
)

func Pool(t testing.TB) *pgxpool.Pool {
	t.Helper()
	url := os.Getenv("DATABASE_URL_TEST")
	if url == "" {
		t.Skip("DATABASE_URL_TEST not set")
	}
	ctx := context.Background()
	pool, err := store.Open(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if err := store.Migrate(ctx, pool); err != nil {
		t.Fatal(err)
	}
	return pool
}

// Schema is a pool on a freshly migrated database of the test's own, dropped
// on cleanup, so packages running in parallel cannot see each other's rows or
// wait for each other's locks. It is a copy of a migrated template: running
// every migration per test cost five times as much, and queued for one lock.
func Schema(t testing.TB) *pgxpool.Pool {
	t.Helper()
	base := os.Getenv("DATABASE_URL_TEST")
	if base == "" {
		t.Skip("DATABASE_URL_TEST not set")
	}
	ctx := context.Background()
	admin, err := pgx.Connect(ctx, base)
	if err != nil {
		t.Fatal(err)
	}
	defer admin.Close(ctx)
	from, err := template(ctx, admin, base)
	if err != nil {
		t.Fatal(err)
	}
	name := "test_" + strings.ToLower(rand.Text())
	if _, err := admin.Exec(ctx, "create database "+name+" template "+from); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		c, err := pgx.Connect(ctx, base)
		if err != nil {
			t.Errorf("drop %s: %v", name, err)
			return
		}
		defer c.Close(ctx)
		if _, err := c.Exec(ctx, "drop database "+name+" with (force)"); err != nil {
			t.Errorf("drop %s: %v", name, err)
		}
	})
	pool, err := store.Open(ctx, on(base, name))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close) // runs before the drop: cleanups are last in, first out
	return pool
}

// templateLock lets one test process build the template while the others wait.
const templateLock = 7_203_118

// template names the migrated database that Schema copies, and makes it the
// first time a set of migrations is seen. Old ones stay: another checkout may
// be using them.
func template(ctx context.Context, admin *pgx.Conn, base string) (string, error) {
	sum, err := store.MigrationsHash()
	if err != nil {
		return "", err
	}
	name := "template_" + sum
	ready := func() (ok bool, err error) {
		err = admin.QueryRow(ctx, "select exists(select 1 from pg_database where datname = $1)", name).Scan(&ok)
		return ok, err
	}
	if ok, err := ready(); ok || err != nil {
		return name, err
	}
	if _, err := admin.Exec(ctx, "select pg_advisory_lock($1)", templateLock); err != nil {
		return "", err
	}
	defer admin.Exec(ctx, "select pg_advisory_unlock($1)", templateLock)
	if ok, err := ready(); ok || err != nil {
		return name, err
	}
	building := name + "_building" // renamed when whole, so a killed run leaves no half-made template
	for _, q := range []string{"drop database if exists " + building + " with (force)", "create database " + building} {
		if _, err := admin.Exec(ctx, q); err != nil {
			return "", err
		}
	}
	pool, err := store.Open(ctx, on(base, building))
	if err != nil {
		return "", err
	}
	err = store.Migrate(ctx, pool)
	pool.Close()
	if err != nil {
		return "", err
	}
	// Nobody may connect: a copy fails while anyone is in the template.
	for _, q := range []string{"alter database " + building + " allow_connections false", "alter database " + building + " rename to " + name} {
		if _, err := admin.Exec(ctx, q); err != nil {
			return "", err
		}
	}
	return name, nil
}

// on is base with another database.
func on(base, name string) string {
	u, err := url.Parse(base)
	if err != nil {
		panic(err)
	}
	u.Path = "/" + name
	return u.String()
}

// User inserts a user with a unique email and deletes it (cascading) on cleanup.
func User(t testing.TB, pool *pgxpool.Pool) string {
	t.Helper()
	var id string
	email := "test-" + strings.ToLower(rand.Text()) + "@example.test"
	if err := pool.QueryRow(context.Background(),
		"insert into users (email, name, password_hash) values ($1, 'Test', 'x') returning id",
		email).Scan(&id); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { pool.Exec(context.Background(), "delete from users where id = $1", id) })
	return id
}
