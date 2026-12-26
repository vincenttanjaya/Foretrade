#!/usr/bin/env bash
# Tests setup.sh's arguments and personal.sh with a stand-in for docker, which
# notes each command and plays the sign-in. Touches nothing outside a temporary
# folder. Run: scripts/personal_test.sh
set -euo pipefail
here=$(cd "$(dirname "$0")/.." && pwd)
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT

mkdir "$tmp/bin"
cat > "$tmp/bin/docker" <<'FAKE'
#!/usr/bin/env bash
echo "$*" >> "$FAKE/calls"
case "$*" in
*"codex login status") [ -f "$FAKE/signed-in" ] ;;
*"codex login --device-auth") [ ! -f "$FAKE/refuse" ] && touch "$FAKE/signed-in" ;;
info) [ ! -f "$FAKE/stopped" ] ;;
"compose up "*) [ ! -f "$FAKE/broken" ] ;;
*"/api doctor"*) [ ! -f "$FAKE/unwell" ] ;;
esac
FAKE
chmod +x "$tmp/bin/docker"
export PATH="$tmp/bin:$PATH" FAKE="$tmp"

fail() { echo "FAIL: $1" >&2; [ ! -f "$tmp/out" ] || sed 's/^/  | /' "$tmp/out" >&2; exit 1; }
fresh() { # a new checkout with nothing set up
	rm -rf "$tmp/app" "$tmp"/{calls,signed-in,refuse,stopped,broken,unwell}
	mkdir -p "$tmp/app/scripts"
	cp "$here"/scripts/{setup,personal}.sh "$tmp/app/scripts/"
	cp "$here/.env.example" "$tmp/app/"
}
run() { # run WANT_STATUS ARGS...: runs personal.sh
	local want=$1 got=0
	shift
	: > "$tmp/calls"
	"$tmp/app/scripts/personal.sh" "$@" > "$tmp/out" 2>&1 < /dev/null || got=$?
	[ "$got" = "$want" ] || fail "personal.sh $* ended with $got, not $want"
}
env_is() { [ "$(sed -n "s/^$1=//p" "$tmp/app/.env")" = "$2" ] || fail "$1 is not $2 (exactly once)"; }
said() { grep -qF -- "$1" "$tmp/out" || fail "it didn't say: $1"; }
not_said() { ! grep -qF -- "$1" "$tmp/out" || fail "it said what it should not"; }
called() { grep -qF -- "$1" "$tmp/calls" || fail "docker was not asked to: $1"; }
not_called() { ! grep -qF -- "$1" "$tmp/calls" || fail "docker was asked to: $1"; }

# From nothing: everything set, signed in, started, tried once for real.
fresh
run 0 --email me@example.com
env_is COMPOSE_FILE compose.yaml:compose.codex.yaml
env_is AI_PROVIDER codex
env_is AI_DAILY_CREDITS 5000
env_is WEB_BIND 127.0.0.1
env_is ADMIN_EMAIL me@example.com
[ "$(sed -n 's/^SECRET_KEY=//p' "$tmp/app/.env" | wc -c)" = 65 ] || fail "SECRET_KEY is not 64 characters"
[ -z "$(find "$tmp/app/.env" -perm /077)" ] || fail ".env is readable by others"
called "compose run --rm -T codex login --device-auth"
called "compose up -d --build --wait --wait-timeout 180"
called "compose exec -T app /api doctor --ai"
said "Web app:        http://localhost:8080"
said "me@example.com"
password=$(sed -n 's/^ADMIN_PASSWORD=//p' "$tmp/app/.env")
said "  $password"
order=$(grep -nE 'build app|device-auth|up -d|doctor' "$tmp/calls" | cut -d: -f1 | tr '\n' ' ')
[ "$order" = "$(echo "$order" | tr ' ' '\n' | sort -n | grep . | tr '\n' ' ')" ] || fail "out of order: $order"

# Again: nothing changes, and no second sign-in or model call.
cp "$tmp/app/.env" "$tmp/before"
run 0 --email me@example.com
cmp "$tmp/before" "$tmp/app/.env" || fail "a second run changed .env"
not_called device-auth
not_called "doctor --ai"
not_said "$password"
said "grep ADMIN_PASSWORD .env"

# A phone's address, set over what was there, and kept by the next plain run.
run 0 --url https://desk.tailnet-name.ts.net/
env_is APP_URL https://desk.tailnet-name.ts.net
env_is ALLOWED_ORIGINS https://desk.tailnet-name.ts.net,http://localhost:8080,http://127.0.0.1:8080,http://localhost:8081,http://127.0.0.1:8081
env_is COOKIE_SECURE true
env_is TRUSTED_PROXIES 172.16.0.0/12
said "tailscale serve --bg 8080"
cp "$tmp/app/.env" "$tmp/before"
run 0
cmp "$tmp/before" "$tmp/app/.env" || fail "a plain run changed the phone's settings"
said "Web app:        https://desk.tailnet-name.ts.net"

# What was set by hand stays: the ports, the credits, an address of its own.
fresh
printf 'WEB_PORT=9000\nAI_DAILY_CREDITS=50\nALLOWED_ORIGINS=http://192.168.1.5:9000\n' > "$tmp/app/.env"
run 0
env_is AI_DAILY_CREDITS 50
env_is ALLOWED_ORIGINS http://192.168.1.5:9000
env_is WEB_BIND ''
said "Web app:        http://localhost:9000"

# Another setup is left alone.
for line in COMPOSE_FILE=compose.yaml:mine.yaml AI_PROVIDER=openai ADMIN_EMAIL=other@example.com; do
	fresh
	echo "$line" > "$tmp/app/.env"
	run 1 --email me@example.com
	said "${line%%=*}"
	[ "$(cat "$tmp/app/.env")" = "$line" ] || fail "$line: .env was changed"
	not_called build
done

# What can go wrong is said, and stops there.
fresh; touch "$tmp/stopped"; run 1; said "Docker isn't running"; [ ! -f "$tmp/app/.env" ] || fail ".env written without docker"
fresh; touch "$tmp/refuse"; run 1; said "sign-in didn't finish"; not_called "up -d"
fresh; touch "$tmp/broken"; run 1; said "The app didn't start"; called "compose logs --tail 30 app"
fresh; touch "$tmp/unwell"; run 1; said "marked FAIL"; said "Web app:"
for bad in http://desk.example https://desk.example/app 'https://desk.example|x' https://; do fresh; run 1 --url "$bad"; said "--url needs an https address"; done
fresh; run 1 --email nobody; run 1 --email; run 1 --fast; run 0 --help; said "--url https://"

# setup.sh alone: arguments fill only what is empty, and odd ones are refused.
fresh
"$tmp/app/scripts/setup.sh" ADMIN_EMAIL=a@example.com WEB_PORT=81 > /dev/null
"$tmp/app/scripts/setup.sh" ADMIN_EMAIL=b@example.com > /dev/null
env_is ADMIN_EMAIL a@example.com
env_is WEB_PORT 81
# shellcheck disable=SC2016
for bad in 'A=x y' 'A=$HOME' 'a=1' 'A' 'A='; do
	! "$tmp/app/scripts/setup.sh" "$bad" > "$tmp/out" 2>&1 || fail "setup.sh took: $bad"
done

# Secrets stay with their owner: no command line carries one, and an .env others could read is closed.
fresh
cat > "$tmp/bin/sed" <<FAKE
#!/bin/sh
echo "\$*" >> "$tmp/sed-args"
exec $(command -v sed) "\$@"
FAKE
chmod +x "$tmp/bin/sed"
: > "$tmp/sed-args"
printf 'ADMIN_EMAIL=me@example.com\nSECRET_KEY=\n' > "$tmp/app/.env"
chmod 644 "$tmp/app/.env"
"$tmp/app/scripts/setup.sh" > /dev/null
rm "$tmp/bin/sed"
[ -s "$tmp/sed-args" ] || fail "the stand-in for sed was not used"
for key in SECRET_KEY POSTGRES_PASSWORD ADMIN_PASSWORD; do
	secret=$(sed -n "s/^$key=//p" "$tmp/app/.env")
	[ -n "$secret" ] || fail "$key was not filled"
	! grep -qF -- "$secret" "$tmp/sed-args" || fail "$key was on a command line"
done
chmod 644 "$tmp/app/.env"
"$tmp/app/scripts/setup.sh" > /dev/null
[ -z "$(find "$tmp/app/.env" -perm /077)" ] || fail "an .env that others could read was left so"

# Nor can others read the file the new values are written to first, even where an earlier one was left open to them.
fresh
printf '#!/bin/sh\nfind "$1" -perm /077 >> "%s/open"\nexec %s "$@"\n' "$tmp" "$(command -v mv)" > "$tmp/bin/mv"
chmod +x "$tmp/bin/mv"
: > "$tmp/open"
touch "$tmp/app/.env.tmp"
chmod 644 "$tmp/app/.env.tmp"
"$tmp/app/scripts/setup.sh" > /dev/null
touch "$tmp/app/.env.tmp"
chmod 644 "$tmp/app/.env.tmp"
printf 'APP_URL=\n' >> "$tmp/app/.env"
run 0 --url https://desk.tailnet-name.ts.net
rm "$tmp/bin/mv"
[ ! -s "$tmp/open" ] || fail "$(cat "$tmp/open") was readable by others"
[ -z "$(find "$tmp/app/.env" -perm /077)" ] || fail ".env took over the mode of an old .env.tmp"
echo "ok: personal.sh and setup.sh"
