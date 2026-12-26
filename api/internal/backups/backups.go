// Package backups says how old the last database backup is. The files are out
// of the app's reach on purpose; scripts/backup.sh leaves a line in
// backup_runs, and that is all there is to go by: a copy made any other way, or
// a file deleted since, is not known here.
package backups

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
)

const (
	nightlyLate = 48 * time.Hour     // compose's backup service missed a night, and the next one
	manualLate  = 8 * 24 * time.Hour // by hand or by cron: weekly is common
	newInstall  = 7 * 24 * time.Hour // until then there is little to lose
)

// What is wrong, for Status.Problem.
const (
	Never  = "never"  // no backup is known, and the server is no longer new
	Failed = "failed" // the last try did not work
	Old    = "old"
)

// Status is what is known of the backups.
type Status struct {
	LastAt  *time.Time `json:"lastAt"`  // the last good one, nil when none is known
	Bytes   *int64     `json:"bytes"`   // its size
	Nightly bool       `json:"nightly"` // the last run was by the nightly service
	Problem string     `json:"problem"` // never | failed | old, "" when there is none
}

// Read is the status at now.
func Read(ctx context.Context, db interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}, now time.Time) (s Status, err error) {
	var ok *bool
	var nightly *bool
	var since *time.Time
	err = db.QueryRow(ctx, `select g.at, g.bytes, l.ok, l.nightly, (select min(created_at) from users)
		from (select 1) one left join lateral (select at, bytes from backup_runs where ok order by at desc limit 1) g on true
		left join lateral (select ok, nightly from backup_runs order by at desc, id desc limit 1) l on true`).Scan(&s.LastAt, &s.Bytes, &ok, &nightly, &since)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return s, err
	}
	s.Nightly = nightly != nil && *nightly
	s.Problem = problem(s.LastAt, ok != nil && !*ok, s.Nightly, since, now)
	return s, nil
}

func problem(last *time.Time, failed, nightly bool, since *time.Time, now time.Time) string {
	late := manualLate
	if nightly {
		late = nightlyLate
	}
	switch {
	case failed:
		return Failed
	case last == nil && since != nil && now.Sub(*since) > newInstall:
		return Never
	case last != nil && now.Sub(*last) > late:
		return Old
	}
	return ""
}
