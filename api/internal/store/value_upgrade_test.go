package store

import (
	"context"
	"io/fs"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"
	"uuid"
)

// 0063 on a database that already has picks and notes: a pick keeps its day,
// its unknown price stays unknown, and each stock's first verdict is carried
// over without its user. After that nothing can be edited.
func TestValueProofMigrationKeepsWhatWasSaid(t *testing.T) {
	dsn := os.Getenv("DATABASE_URL_TEST")
	if dsn == "" {
		t.Skip("DATABASE_URL_TEST not set")
	}
	ctx := t.Context()
	admin, err := Open(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(admin.Close)
	name := "value_upgrade_" + strings.ReplaceAll(uuid.NewV4().String(), "-", "")
	if _, err = admin.Exec(ctx, "create schema "+name); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		clean, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		admin.Exec(clean, "drop schema "+name+" cascade")
	})
	u, err := url.Parse(dsn)
	if err != nil {
		t.Fatal(err)
	}
	q := u.Query()
	q.Set("search_path", name)
	u.RawQuery = q.Encode()
	db, err := Open(ctx, u.String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(db.Close)
	exec := func(sql string) {
		t.Helper()
		if _, err := db.Exec(ctx, sql); err != nil {
			t.Fatal(err)
		}
	}
	files, err := fs.Glob(migrations, "migrations/*.sql")
	if err != nil {
		t.Fatal(err)
	}
	const mine = "migrations/0063_value_proof.sql"
	for _, file := range files {
		if file < mine {
			body, err := migrations.ReadFile(file)
			if err != nil {
				t.Fatal(err)
			}
			exec(string(body))
		}
	}
	exec(`insert into value_picks (symbol, fit, picked_on, change_pct, last_on) values ('PFE', 'fits', '2026-12-01', 3, '2026-12-20')`)
	exec(`insert into users (id, email, name, password_hash) values ('00000000-0000-4000-8000-000000000001', 'a@example.com', 'A', 'x')`)
	for _, n := range []string{ // two on one stock, one that failed, one on another stock
		`'PFE', 'done', '{"priceDate":"2026-12-01","measures":[{"key":"pe","value":9},{"key":"from52w","value":-31.5}]}', '{"verdict":"temporary"}', '2026-12-02'`,
		`'PFE', 'done', '{"priceDate":"2026-12-08","measures":[]}', '{"verdict":"structural"}', '2026-12-09'`,
		`'LLY', 'failed', '{"priceDate":"2026-12-08"}', null, '2026-12-09'`,
		`'MRK', 'done', '{"priceDate":"2026-12-08","measures":[]}', '{"verdict":"unclear"}', '2026-12-09'`,
	} {
		exec(`insert into value_notes (symbol, status, measured, note, created_at, user_id, credits, charged_on) select v.*, '00000000-0000-4000-8000-000000000001', 3, '2026-12-01'
			from (values (` + n + `)) as x(a, b, c, d, e), lateral (select a, b, c::jsonb, d::jsonb, e::timestamptz) v`)
	}
	body, err := migrations.ReadFile(mine)
	if err != nil {
		t.Fatal(err)
	}
	exec(string(body))

	var got string
	if err := db.QueryRow(ctx, `select (select string_agg(symbol || ' ' || picked_on || ' ' || coalesce(price::text, 'unknown'), ',') from value_picks) || ' | ' ||
		(select string_agg(symbol || ' ' || verdict || ' ' || judged_on || ' ' || coalesce(fall_pct::text, 'unknown'), ', ' order by symbol) from value_verdicts)`).Scan(&got); err != nil {
		t.Fatal(err)
	}
	if got != "PFE 2026-12-01 unknown | MRK unclear 2026-12-08 unknown, PFE temporary 2026-12-01 -31.5" {
		t.Fatal(got)
	}
	for _, sql := range []string{"update value_picks set price = 1", "delete from value_picks", "update value_verdicts set verdict = 'mixed'", "delete from value_verdicts"} {
		if _, err := db.Exec(ctx, sql); err == nil || !strings.Contains(err.Error(), "never changed or removed") {
			t.Errorf("%s: %v", sql, err)
		}
	}
	exec("delete from users") // the account goes, the verdict stays
	var left int
	if err := db.QueryRow(ctx, "select count(*) from value_verdicts").Scan(&left); err != nil || left != 2 {
		t.Fatal(left, err)
	}
}
