package store

import (
	"os"
	"slices"
	"testing"
)

// 0052 was written after 0053 and up had run on some databases: there it still
// runs, once, and gives the schema a fresh database has.
func TestPracticeMigrationAfterLaterOnes(t *testing.T) {
	dsn := os.Getenv("DATABASE_URL_TEST")
	if dsn == "" {
		t.Skip("DATABASE_URL_TEST not set")
	}
	ctx := t.Context()
	db := schemaPool(t, dsn, "practice_late_")
	if err := Migrate(ctx, db); err != nil {
		t.Fatal(err)
	}
	const columns = "select column_name || ' ' || data_type from information_schema.columns where table_schema = current_schema() and table_name = 'practice_rounds' order by 1"
	fresh := catalog(t, db, columns)
	if _, err := db.Exec(ctx, "drop table practice_rounds; delete from schema_migrations where version = '0052_practice'"); err != nil {
		t.Fatal(err)
	}
	if got := ledger(t, db); slices.Contains(got, "0052_practice") || !slices.Contains(got, "0053_backtest") {
		t.Fatalf("ledger before %v", got)
	}
	for i := range 2 {
		if err := Migrate(ctx, db); err != nil {
			t.Fatalf("run %d: %v", i, err)
		}
	}
	if got := catalog(t, db, columns); len(got) == 0 || !slices.Equal(got, fresh) {
		t.Fatalf("columns %v, fresh %v", got, fresh)
	}
}
