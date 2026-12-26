#!/bin/sh
# Writes .env for docker compose: copies .env.example when .env is missing,
# then fills each required value that is still empty. Safe to rerun: it never
# changes a value that is set. KEY=VALUE arguments are filled in the same way:
#   scripts/setup.sh ADMIN_EMAIL=me@example.com
set -eu
cd "$(dirname "$0")/.."
umask 077 # .env holds secrets: readable by its owner only

for pair in "$@"; do
	case $pair in
	*[!A-Za-z0-9_.,:/@%+=-]*) echo "setup.sh: only plain characters in $pair: edit .env for this one" >&2; exit 2 ;;
	[A-Z]*=?*) ;;
	*) echo "setup.sh: expected KEY=VALUE, got $pair" >&2; exit 2 ;;
	esac
done

[ -f .env ] || cp .env.example .env
chmod 600 .env || echo "setup.sh: .env may be readable by others: close it yourself" >&2 # one made by hand

# hex N: N random bytes as lower-case hex.
hex() { od -An -tx1 -N"$1" /dev/urandom | tr -d ' \n'; }

# value KEY: KEY's value in .env, or "" (the last line wins, as in compose;
# single quotes, which keep a $ literal, are not part of it).
value() { sed -n "s/^$1=//p" .env | tail -n 1 | sed "s/^'\(.*\)'\$/\1/"; }

# fill KEY VALUE: sets KEY=VALUE when KEY is missing or empty.
fill() {
	[ -n "$(value "$1")" ] && return 0
	if grep -q "^$1=" .env; then
		rm -f .env.tmp # an old one would keep its mode: a new one is its owner's only (umask)
		# On standard input: a command line is readable by every user of this machine.
		printf 's|^%s=.*|%s=%s|\n' "$1" "$1" "$2" | sed -f /dev/stdin .env > .env.tmp && mv .env.tmp .env
	else
		printf '%s=%s\n' "$1" "$2" >> .env
	fi
}

for pair in "$@"; do fill "${pair%%=*}" "${pair#*=}"; done
fill POSTGRES_PASSWORD "$(hex 24)"
fill SECRET_KEY "$(hex 32)"
fill ADMIN_EMAIL admin@example.com
fill ADMIN_PASSWORD "$(hex 12)"

web=$(value WEB_PORT)
admin=$(value ADMIN_PORT)
cat <<MSG
.env is ready. Start Foretrade with:

  docker compose up -d --build --wait --wait-timeout 180

Web app:        http://localhost:${web:-8080}
Admin console:  http://localhost:${admin:-8081}  (this machine only)
Admin sign-in:  $(value ADMIN_EMAIL) / $(value ADMIN_PASSWORD)

Then open the admin console, Settings > AI provider, to connect a model.
MSG
