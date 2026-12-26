package backups

import (
	"context"
	"testing"
	"time"

	"github.com/vincenttanjaya/Foretrade/api/internal/store/storetest"
)

func TestProblem(t *testing.T) {
	now := time.Date(2026, 7, 20, 12, 0, 0, 0, time.UTC)
	ago := func(d time.Duration) *time.Time { return new(now.Add(-d)) }
	for name, c := range map[string]struct {
		last            *time.Time
		failed, nightly bool
		since           *time.Time
		want            string
	}{
		"a new server":         {nil, false, false, ago(24 * time.Hour), ""},
		"never":                {nil, false, false, ago(9 * 24 * time.Hour), Never},
		"no users yet":         {nil, false, false, nil, ""},
		"by hand, in the week": {ago(7 * 24 * time.Hour), false, false, ago(900 * time.Hour), ""},
		"by hand, old":         {ago(9 * 24 * time.Hour), false, false, ago(900 * time.Hour), Old},
		"nightly, last night":  {ago(30 * time.Hour), false, true, ago(900 * time.Hour), ""},
		"nightly, missed":      {ago(50 * time.Hour), false, true, ago(900 * time.Hour), Old},
		"failed last":          {ago(time.Hour), true, true, ago(900 * time.Hour), Failed},
		"failed, new server":   {nil, true, true, ago(time.Hour), Failed},
	} {
		if got := problem(c.last, c.failed, c.nightly, c.since, now); got != c.want {
			t.Errorf("%s: %q, want %q", name, got, c.want)
		}
	}
}

func TestRead(t *testing.T) {
	db, ctx := storetest.Schema(t), context.Background()
	now := time.Now()
	if s, err := Read(ctx, db, now); err != nil || s != (Status{}) {
		t.Fatalf("empty: %+v %v", s, err)
	}
	if _, err := db.Exec(ctx, `insert into backup_runs (at, ok, nightly, bytes) values (now() - interval '3 days', true, false, 7), (now() - interval '1 day', true, true, 42)`); err != nil {
		t.Fatal(err)
	}
	s, err := Read(ctx, db, now)
	if err != nil || s.LastAt == nil || *s.Bytes != 42 || !s.Nightly || s.Problem != "" {
		t.Fatalf("%+v %v", s, err)
	}
	if _, err := db.Exec(ctx, "insert into backup_runs (ok, nightly) values (false, true)"); err != nil {
		t.Fatal(err)
	}
	if s, err := Read(ctx, db, now); err != nil || s.Problem != Failed || *s.Bytes != 42 {
		t.Fatalf("%+v %v", s, err)
	}
}
