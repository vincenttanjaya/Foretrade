#!/bin/sh
# Backs up the database: a compressed dump, foretrade-<UTC time>.dump, in
# backups/ or the directory given. The app keeps running: the dump is one
# consistent snapshot. Fails, and leaves no file, unless the dump is whole.
#
#   scripts/backup.sh [DIR]
#
# For a Postgres outside compose, DB_EXEC is what to put before a client
# command instead of "docker compose exec -T db", and DB_NAME the database:
#   DB_EXEC='env PGHOST=127.0.0.1 PGPORT=55432' DB_NAME=trade scripts/backup.sh
set -eu
umask 077 # the dump holds everyone's data: readable by its owner only

die() { echo "backup failed: $*" >&2; exit 1; }
db() { ${DB_EXEC:-docker compose exec -T db} "$@"; } # split on purpose

case "${1:-}" in -*) echo "usage: scripts/backup.sh [DIR]" >&2; exit 2 ;; esac
dir=${1:-$(dirname "$0")/../backups}
mkdir -p "$dir"
dir=$(cd "$dir" && pwd)
cd "$(dirname "$0")/.."

file=$dir/foretrade-$(date -u +%Y%m%dT%H%M%SZ).dump
[ ! -e "$file" ] || die "$file exists"
trap 'rm -f "$file.partial"' EXIT
trap 'exit 1' HUP INT TERM

db pg_dump -U trade --format=custom "${DB_NAME:-trade}" > "$file.partial" || die "pg_dump stopped (above); no file was written"
# Read it back to the end: a dump cut short has a good start and no more.
db pg_restore --file=/dev/null < "$file.partial" || die "the dump is not whole; no file was written"
mv "$file.partial" "$file"

# The app warns when the last backup is old, and this line is all it knows of them. An older app has no such table.
db psql -U trade -d "${DB_NAME:-trade}" -qX -v ON_ERROR_STOP=1 \
	-c "insert into backup_runs (ok, nightly, bytes) values (true, ${BACKUP_NIGHTLY:-false}, $(($(wc -c < "$file"))))" > /dev/null 2>&1 < /dev/null ||
	echo "note: the backup is good, but the app could not be told of it" >&2

cat <<MSG
$file ($(du -h "$file" | cut -f1))

Keep a copy of .env with it, somewhere other than this machine: without its
SECRET_KEY, the stored API keys and ChatGPT sign-in cannot be read back.
Restore with: scripts/restore.sh $file
MSG
