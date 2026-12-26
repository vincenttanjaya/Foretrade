#!/bin/sh
# Replaces the database with a dump from scripts/backup.sh. The dump is
# loaded beside the running database and takes its place only once all of it
# is in, so a restore that fails changes nothing. The data it replaces stays
# in Postgres, under another name, until you drop it.
#
# Restore only a file you made and kept yourself. A dump is a program: loading
# it runs whatever SQL it holds as the database's superuser.
#
#   scripts/restore.sh [--yes] FILE
#
# DB_EXEC and DB_NAME as in backup.sh. With DB_EXEC set, the app is not
# compose's: stop it first and start it afterwards yourself.
set -eu
usage() { echo "usage: scripts/restore.sh [--yes] FILE" >&2; exit 2; }
die() { echo "restore failed: $*" >&2; exit 1; }
db() { ${DB_EXEC:-docker compose exec -T db} "$@"; } # split on purpose
drop_new() { db psql -U trade -d postgres -qX -c 'set client_min_messages = warning' -c "drop database if exists \"$new\""; }

yes=
if [ "${1:-}" = --yes ]; then yes=1; shift; fi
[ $# = 1 ] || usage
case $1 in
-*) usage ;;
/*) file=$1 ;;
*) file=$PWD/$1 ;;
esac
[ -f "$file" ] && [ -r "$file" ] || die "cannot read $file"
cd "$(dirname "$0")/.."

name=${DB_NAME:-trade}
new=${name}_restoring
old=${name}_before_$(date -u +%Y%m%dt%H%M%Sz)

[ -n "${DB_EXEC:-}" ] || docker compose up -d --wait db
db pg_restore --file=/dev/null < "$file" || die "$file is not a whole dump from scripts/backup.sh. Nothing was changed."

if [ -z "$yes" ]; then
	printf 'This replaces all of Foretrade'\''s data (accounts, chats, portfolios, settings)\nwith %s.\nType yes to go on: ' "$file" >&2
	read -r answer || answer=
	[ "$answer" = yes ] || die "not confirmed. Nothing was changed."
fi

stopped=
cleanup() {
	status=$?
	trap - EXIT
	if [ $status != 0 ]; then
		drop_new || true
		[ -z "$stopped" ] || docker compose start app || true
	fi
	exit $status
}
trap cleanup EXIT
trap 'exit 1' HUP INT TERM

drop_new # left by a restore that was killed
db createdb -U trade --template=template0 "$new"
db pg_restore -U trade --dbname="$new" --no-owner --no-privileges --single-transaction --exit-on-error < "$file" ||
	die "the dump did not load (above). Your data is as it was."
# The time since the dump was not an outage, and what waited to be sent then is no news now. An older dump has neither.
db psql -U trade -d "$new" -qX -v ON_ERROR_STOP=1 -c "do \$\$ begin
	if to_regclass('server_pulse') is not null then
		delete from server_pulse;
		delete from notification_outbox where state in ('queued', 'sending');
	end if;
end \$\$" || die "could not tidy up the restored data (above). Your data is as it was."

if [ -z "${DB_EXEC:-}" ]; then
	stopped=1
	docker compose stop app
fi
# Both renames or neither. Postgres refuses while anything is still connected.
db psql -U trade -d postgres -qX -v ON_ERROR_STOP=1 --single-transaction \
	-c "alter database \"$name\" rename to \"$old\"" -c "alter database \"$new\" rename to \"$name\"" ||
	die "could not swap the databases (above). Your data is as it was."
trap - EXIT

exec_db=${DB_EXEC:-docker compose exec -T db}
cat <<MSG

Restored $file.

SECRET_KEY in .env must be the one this backup was made under. If it is not,
the stored API keys and ChatGPT sign-in cannot be read: put the old key back,
or enter them again in the admin console.

The data it replaced is still in Postgres, as $old.
Once all is well, drop it:
  $exec_db dropdb -U trade $old
To go back to it, stop the app, then:
  $exec_db dropdb -U trade $name
  $exec_db psql -U trade -d postgres -c 'alter database $old rename to $name'

MSG
if [ -z "${DB_EXEC:-}" ]; then
	docker compose up -d --wait --wait-timeout 180 app || die "the data is in, but the app did not come up: docker compose logs app"
fi
