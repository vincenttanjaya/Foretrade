#!/usr/bin/env bash
# Foretrade for one person, with the Codex CLI as its AI: writes .env, builds,
# signs Codex in once, starts, and checks that everything works. Safe to run
# again: it changes no value you have set, except those --url is about, and
# signs in again only when the sign-in is gone. Linux, macOS and WSL.
#
#   scripts/personal.sh                                        # on this machine
#   scripts/personal.sh --email me@example.com                 # the address you sign in with
#   scripts/personal.sh --url https://desk.tailnet-name.ts.net # also from a phone (README, "On your phone")
set -euo pipefail
cd "$(dirname "$0")/.."
umask 077 # .env holds secrets: readable by its owner only

die() { printf '\npersonal.sh: %s\n' "$1" >&2; exit 1; }
say() { printf '\n==> %s\n' "$1"; }

email='' url=''
while [ $# -gt 0 ]; do
	case $1 in
	--email | --url)
		[ $# -ge 2 ] || die "$1 needs a value."
		if [ "$1" = --email ]; then email=$2; else url=${2%/}; fi
		shift 2
		;;
	-h | --help)
		sed -n '2,10s/^# \{0,1\}//p' "$0"
		exit 0
		;;
	*) die "unknown option $1. Try --help." ;;
	esac
done
if [ -n "$email" ] && ! [[ $email =~ ^[A-Za-z0-9_.%+-]+@[A-Za-z0-9.-]+$ ]]; then
	die "--email needs an email address."
fi
if [ -n "$url" ] && ! [[ $url =~ ^https://[a-z0-9.-]+(:[0-9]+)?$ ]]; then
	die "--url needs an https address in lower case and nothing after the host, such as https://desk.tailnet-name.ts.net."
fi

# value KEY: KEY's value in .env, or "" (as in setup.sh).
value() {
	[ -f .env ] || return 0
	sed -n "s/^$1=//p" .env | tail -n 1 | sed "s/^'\(.*\)'\$/\1/"
}
# put KEY VALUE: sets KEY in .env whatever it was.
put() {
	if grep -q "^$1=" .env; then
		rm -f .env.tmp # as in setup.sh
		sed "s|^$1=.*|$1=$2|" .env > .env.tmp && mv .env.tmp .env
	else
		printf '%s=%s\n' "$1" "$2" >> .env
	fi
}

command -v docker > /dev/null || die "Docker isn't installed. Get it at https://docs.docker.com/get-docker/ and run this again."
docker compose version > /dev/null 2>&1 || die "Docker's Compose plugin is missing. See https://docs.docker.com/compose/install/."
docker info > /dev/null 2>&1 || die "Docker isn't running, or this user may not use it. Start it (on Linux, your user must be in the docker group) and run this again."

# Another setup is not turned into this one behind your back.
files=$(value COMPOSE_FILE)
case $files in
'' | *compose.codex.yaml*) ;;
*) die ".env sets COMPOSE_FILE=$files. Add :compose.codex.yaml to it and run this again." ;;
esac
provider=$(value AI_PROVIDER)
case $provider in
'' | codex) ;;
*) die ".env sets AI_PROVIDER=$provider. Change it to codex to use the Codex CLI, or keep it and start with: docker compose up -d --build" ;;
esac
if [ -n "$email" ] && [ -n "$(value ADMIN_EMAIL)" ] && [ "$(value ADMIN_EMAIL)" != "$email" ]; then
	die ".env already has ADMIN_EMAIL=$(value ADMIN_EMAIL). That account holds your data: keep it, or change it in .env yourself."
fi

say "Settings (.env)"
set -- COMPOSE_FILE=compose.yaml:compose.codex.yaml AI_PROVIDER=codex AI_DAILY_CREDITS=5000
[ -z "$email" ] || set -- "$@" "ADMIN_EMAIL=$email"
# Published to this machine only, unless .env was already set up for another address.
if [ -n "$url" ] || [ -z "$(value ALLOWED_ORIGINS)" ]; then set -- "$@" WEB_BIND=127.0.0.1; fi
had_password=$(value ADMIN_PASSWORD)
scripts/setup.sh "$@" > /dev/null
web=$(value WEB_PORT)
web=${web:-8080}
admin=$(value ADMIN_PORT)
admin=${admin:-8081}
if [ -n "$url" ]; then
	put APP_URL "$url"
	put ALLOWED_ORIGINS "$url,http://localhost:$web,http://127.0.0.1:$web,http://localhost:$admin,http://127.0.0.1:$admin"
	put COOKIE_SECURE true
	# The proxy on this machine, so that the sign-in limit counts devices apart.
	[ -n "$(value TRUSTED_PROXIES)" ] || put TRUSTED_PROXIES 172.16.0.0/12
fi
echo "Written. Keep a copy of .env somewhere safe: it holds the key your saved secrets are encrypted with."

say "Build (a few minutes the first time)"
docker compose build app || die "The build failed. Its last lines above say why; a dropped download is fixed by running this again."

say "Codex sign-in"
notty=''
[ -t 0 ] || notty=-T
signed_in() { docker compose run --rm -T codex login status > /dev/null 2>&1 < /dev/null; }
fresh=''
if signed_in; then
	echo "Codex is signed in already."
else
	fresh=--ai
	echo "Open the link below on any device, sign in to ChatGPT and enter the code."
	# shellcheck disable=SC2086 # empty or one flag
	docker compose run --rm $notty codex login --device-auth ||
		die "The sign-in didn't finish. If ChatGPT refused the code, look for a device code setting under Security in ChatGPT's settings, then run this again."
	signed_in || die "Codex still isn't signed in. Run this again, or by hand: docker compose run --rm codex login --device-auth"
fi

say "Start"
if ! docker compose up -d --build --wait --wait-timeout 180; then
	docker compose logs --tail 30 app >&2 || true
	die "The app didn't start. Its log is above; the README's Quickstart lists the usual causes."
fi

say "Check"
checked=0
# shellcheck disable=SC2086
docker compose exec -T app /api doctor $fresh || checked=$?

case $(value APP_URL) in https://*) url=$(value APP_URL) ;; esac # from an earlier run
cat <<MSG

Web app:        ${url:-http://localhost:$web}
Admin console:  http://localhost:$admin  (this machine only)
MSG
if [ -z "$had_password" ]; then # made by this run: later ones don't put it on the screen again
	printf 'Sign in to both with %s and this password, kept in .env:\n\n  %s\n\n' "$(value ADMIN_EMAIL)" "$(value ADMIN_PASSWORD)"
else
	printf 'Sign in to both with %s and your password. To see it: grep ADMIN_PASSWORD .env\n\n' "$(value ADMIN_EMAIL)"
fi
if [ -n "$url" ]; then
	echo "If $url doesn't open yet, point it at this machine: tailscale serve --bg $web"
fi
if [ "$checked" -ne 0 ]; then
	die "It runs, but the check above found something. Look at the lines marked FAIL, then check again: docker compose exec app /api doctor --ai"
fi
