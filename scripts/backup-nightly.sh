#!/bin/sh
# The "backup" service of compose.yaml (off unless COMPOSE_PROFILES=backup):
# runs scripts/backup.sh every night, keeps the last ones of each kind and
# deletes the rest. Only its own two directories are ever cleaned; what you put
# in backups/ yourself stays.
#
#   backups/daily/foretrade-<UTC time>.dump     BACKUP_KEEP_DAILY, 7
#   backups/weekly/foretrade-<year>-W<week>.dump  BACKUP_KEEP_WEEKLY, 4: the week's first
#
#   docker compose run --rm backup --once       one backup now
#
# BACKUP_AT is the time, HH:MM in UTC (03:00). A machine that was off then
# backs up when it is back; a backup that fails is tried again in an hour.
set -eu
umask 077
here=$(cd "$(dirname "$0")" && pwd)
out=${BACKUP_OUT:-/backups}
at=${BACKUP_AT:-03:00}
daily=${BACKUP_KEEP_DAILY:-7}
weekly=${BACKUP_KEEP_WEEKLY:-4}

die() { echo "nightly backup: $*" >&2; exit 2; }
case $at in [01][0-9]:[0-5][0-9] | 2[0-3]:[0-5][0-9]) ;; *) die "BACKUP_AT must be HH:MM, got $at" ;; esac
for n in "$daily" "$weekly"; do
	case $n in '' | 0* | *[!0-9]*) die "BACKUP_KEEP_DAILY and BACKUP_KEEP_WEEKLY must be whole numbers above 0" ;; esac
done

# backups DIR: the backups in DIR, oldest first. Their names sort by time.
backups() { find "$1" -maxdepth 1 -type f -name 'foretrade-*.dump' | sort; }

# keep N DIR: deletes all but the newest N backups in DIR.
keep() {
	backups "$2" | sort -r | tail -n "+$(($1 + 1))" | while read -r old; do rm -f "$old"; done
}

# The files belong to whoever owns the checkout, not to the container's root:
# they are for you to copy away.
own() { [ "$(id -u)" != 0 ] || chown "$(stat -c %u:%g "$here")" "$@"; }

once() {
	mkdir -p "$out/daily" "$out/weekly" || return 1
	rm -f "$out"/daily/*.partial "$out"/weekly/*.partial # of a run that was killed
	BACKUP_NIGHTLY=true "$here/backup.sh" "$out/daily" || return 1
	new=$(backups "$out/daily" | tail -n 1)
	week=$out/weekly/foretrade-$(date -u +%G-W%V).dump
	if [ ! -e "$week" ]; then
		cp "$new" "$week.partial" && mv "$week.partial" "$week" || return 1
		own "$week"
	fi
	own "$out" "$out/daily" "$out/weekly" "$new"
	keep "$daily" "$out/daily"
	keep "$weekly" "$out/weekly"
}

# run is once, and tells the app when it failed (backup.sh tells it of one that worked).
run() {
	once && return 0
	echo "nightly backup failed (above)" >&2
	${DB_EXEC:-env} psql -U trade -d "${DB_NAME:-trade}" -qX -c "insert into backup_runs (ok, nightly) values (false, true)" > /dev/null 2>&1 || true
	return 1
}

# until_next sleeps to the next BACKUP_AT, a minute at a time: a machine that slept wakes up late, not a day late.
until_next() {
	h=${at%:*} m=${at#*:}
	now=$(date -u +%s)
	next=$((now - now % 86400 + ${h#0} * 3600 + ${m#0} * 60))
	[ "$next" -gt "$now" ] || next=$((next + 86400))
	while [ "$(date -u +%s)" -lt "$next" ]; do sleep 60; done
}

case "${1:-}" in
--once) run; exit ;;
'') ;;
*) die "usage: backup-nightly.sh [--once]" ;;
esac

echo "nightly backup: every day at $at UTC, keeping $daily daily and $weekly weekly"
# Straight away when there is none from the last day: the first start, or a night it was off.
if [ -d "$out/daily" ] && find "$out/daily" -name 'foretrade-*.dump' -mmin -1440 | grep -q .; then until_next; fi
while :; do
	if run; then until_next; else sleep 3600; fi
done
