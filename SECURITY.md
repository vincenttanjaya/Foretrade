# Security

## Reporting a vulnerability

Please report security problems privately. Do not open a public issue or pull request.

Use GitHub's private vulnerability reporting: on
[vincenttanjaya/Foretrade](https://github.com/vincenttanjaya/Foretrade), open the **Security** tab and click
**Report a vulnerability** (or go straight to
<https://github.com/vincenttanjaya/Foretrade/security/advisories/new>).

Include:

- what an attacker can do, and what they need first (an account, admin access, network position)
- the steps or a request that shows it
- the commit or release you tested

I will confirm I received it, work on a fix in a private advisory, and credit you when the fix is published unless
you ask me not to. Fixes go to `main` and the next release. Only the latest release and `main` are supported.

## Scope

In scope: the code in this repository.

- the Go API (`api/`), including authentication, sessions, the admin API, the settings store and the ChatGPT sign-in
- the web app (`web/`) and the admin console (`admin/`)
- the `Dockerfile`, `compose.yaml` and the defaults and scripts in `scripts/`

Out of scope:

- bugs in AI providers, market data sources or other third-party services
- attacks that need control of the host, the database, `.env` or an admin account
- a deployment that ignores the guidance below, such as an admin console published to the internet with a weak
  password
- AI output being wrong, or prompt injection that only changes what the AI says to the user who asked. Report it if
  it lets someone act as another user, read another user's data, or reach secrets.
- denial of service through heavy but valid use, such as spending one's own AI credits

Foretrade only trades on paper. No code path can place a real order or move real money, so a finding cannot lead to a
real trade.

It can read a real exchange account, if a user adds one under My trades: a PopDEX account by its public wallet address,
which gives no control over it, or a Binance or Bitget account with an API key that can only read (see "Exchange keys"
below). A wallet's private key or seed phrase typed there is refused, not stored and not logged. What is stored (the
address, positions, trades and funding) shows what a person owns, so a way to read another user's is a serious finding.
Removing the account deletes it.

## Deploying safely

What the code does, and what you should do.

**Keep the admin console private.** `compose.yaml` publishes the admin port (8081) on 127.0.0.1 only. The admin API
(`/api/admin/*`) and the ChatGPT callback (`/auth/*`) answer only on that port: the public port returns 404 for them.
The admin API also requires an admin session, and rejects a request whose `Origin` header is present but not listed
in `ADMIN_ORIGINS`. Keep the port on loopback
and reach it through an SSH tunnel (`ssh -L 8081:127.0.0.1:8081 your-server`). If you must expose it, put it behind
a VPN or an authenticating reverse proxy.

**Use strong secrets.** `scripts/setup.sh` generates `POSTGRES_PASSWORD`, `SECRET_KEY` (32 random bytes as hex) and
`ADMIN_PASSWORD`, and writes `.env` readable by its owner only. If you set them yourself:

- `SECRET_KEY` must be 64 hex characters (`openssl rand -hex 32`). Without a valid key, the API still starts but
  refuses to save provider keys or the ChatGPT sign-in.
- `ADMIN_PASSWORD` must be 12 to 72 characters (bcrypt's limit is 72 bytes); the API refuses to start otherwise. Use
  a long random one.
- Never commit `.env`. It is in `.gitignore`.

**Serve over HTTPS on a public host.** Put a TLS-terminating reverse proxy in front of the web port, then set
`COOKIE_SECURE=true` so the session cookie is only sent over HTTPS. The cookie is already `HttpOnly` and
`SameSite=Lax`. Set `ALLOWED_ORIGINS` and `APP_URL` to your real origin. State-changing requests must be JSON and,
when they carry an `Origin`, come from an allowed origin. Set `TRUSTED_PROXIES` to the proxy's address as the API sees
it (`172.16.0.0/12` for a proxy on the Docker host), or every sign-in shares one rate limit.

**The browser is told what the apps may do.** The Go server sends each app a Content-Security-Policy: scripts only
from its own origin (no `unsafe-inline`, no `unsafe-eval`), no framing, and no connection to another host except, in the
web app, Binance's public price stream (`wss://data-stream.binance.vision`), which the trade chart opens for coins.
That stream is the only third party a visitor's browser contacts by itself; it sees the visitor's address and the
coin's name. If your reverse proxy adds a Content-Security-Policy of its own, both apply.

**Compression.** Replies that hold credentials or identity (`/api/auth/*`, `/api/admin/*`, `/auth/*`, `/api/me*`,
`/api/notifications/channels`) are never compressed, so their size says nothing about their content (BREACH). If a
proxy in front compresses too, exclude those paths there.

**Provider keys are encrypted and never returned.** Keys and tokens saved in the admin console (AI provider key,
Brave key, crawl4ai token, ChatGPT sign-in) are stored in Postgres encrypted with AES-256-GCM under `SECRET_KEY`.
The settings API returns only whether a key is set and a hint: the last 4 characters of a key at least 16
characters long. The audit log records which fields changed, never their values. If `SECRET_KEY` changes, the stored
secrets can no longer be decrypted and must be entered again, unless you rotate it as below.

**Exchange keys can only read.** For Binance and Bitget a user enters an API key. Before it is stored, the server asks the
exchange what the key may do, and refuses one that can trade, transfer or withdraw. It also refuses when the exchange does not
answer, or answers with a right this version does not know. The question is asked again every hour: a key that gained a right is
deleted here and its owner gets an urgent notification; while the exchange can't be asked, the last good answer counts for a day.
Until the next check a key that was widened at the exchange is still stored, so a leak in that time would be of a key that can trade.
Keys are encrypted under `SECRET_KEY`, bound to their account, never returned (the last 4 characters of the API key are), never logged,
and deleted with the account. All requests that use one go through one small package, `api/internal/live/readonly`: it can send
`GET` only, to `api.binance.com`, `fapi.binance.com` and `api.bitget.com`, on a fixed list of paths that read, follows no redirect,
and its tests fail if any other request could leave. Limit the key to your server's IP address at the exchange: then a stolen one
is of no use elsewhere. A way to make Foretrade store or use a key that can do more is a serious finding.

**Notifications outside the app.** The server's push key pair and each user's Telegram bot token are encrypted under
`SECRET_KEY` too. A token is never returned or logged (it is part of Telegram's URLs, so errors are stripped of them), and
a bot answers only the chat its owner connected: the one that sent a one-time code, or one the owner picked. The server
sends to `api.telegram.org`, `open.larksuite.com` / `open.feishu.cn`, and the browsers' push services
(`fcm.googleapis.com`, `updates.push.services.mozilla.com`, `web.push.apple.com`, `*.notify.windows.com`), over HTTPS and
without following redirects; a subscription that points anywhere else is refused. A push is encrypted for its device
(RFC 8291), so the push service sees only when it was sent and how large it is. Telegram and Lark can read their messages.
A lock screen can show them: signing out on a device ends its notifications, and any device can be removed under
Account > Notifications. A password change, *Sign out other sessions* and an admin disabling the account or resetting its password
end notifications on every other phone and browser too, and drop what was still waiting for them. They do not touch Telegram,
Lark and email: when a phone with Telegram on it is lost, sign that phone out of Telegram as well. The app's service worker shows notifications and an offline page and stores nothing.

**Access tokens.** A token made under Account > Security lets an assistant use `/mcp` as its owner, and opens nothing else: no page,
no other route and no admin action. It is 256 random bits, kept only as a SHA-256 hash, shown once, and ends within a year. `/mcp` takes
it from the `Authorization` header only, never a session cookie, so another site can't use a signed-in browser to call it. Whoever has
a session can make one, so its owner is told at once, in the bell and on every notification channel that is on. Removing it, a new
password, disabling or deleting the account and an admin revoking the user's sessions end it at once. *Sign out other sessions* does
**not**: look through the list as well, or change the password.
What a planted instruction could do through one is in `docs/CODEX.md`.

**The heartbeat.** With `HEARTBEAT_URL` set, the server fetches that address every five minutes while its checks work. The request
carries nothing about users or accounts, but its host learns your server's address and when it is up. The address is never logged:
whoever knows it can keep the alarm silent.

**Rotating `SECRET_KEY`.** In `.env`, move the old value to `SECRET_KEY_PREVIOUS`, set `SECRET_KEY` to a new one
(`openssl rand -hex 32`) and run `docker compose up -d`. At start the API stores every secret that only the old key
opens again under the new one, in one transaction, and logs which. Then remove `SECRET_KEY_PREVIOUS` and run the
command again. Old database backups still open with the old key: if it leaked, also replace the provider and exchange keys and
sign in to ChatGPT again. To restore such a backup, set `SECRET_KEY_PREVIOUS` to the key it was made under.

**Keys in the environment.** When `AI_PROVIDER` is set, the AI key comes from `.env`, and the console shows it
read-only, with the same hint. Anyone who can read `.env` or the container's environment can read those keys.

**ChatGPT tokens stay on the server.** The sign-in uses OAuth 2 with PKCE and a single-use `state`, and checks the
`id_token` signature against OpenAI's published keys. The access and refresh tokens are encrypted in the database,
refreshed by the server, and revoked on sign-out. The browser never receives them. While ChatGPT is the provider,
only admins can use AI features, because the plan belongs to the person who signed in. Background AI (the news brief,
signal rationales and, if `LIVE_ARENA=on`, the live arena) still runs on the plan, and every user sees its output.

**The Codex CLI runs as a model, not as an agent.** Codex normally has a shell, file, web and MCP tools of its own, and
Foretrade's prompts hold web pages anyone can write. So every call runs it in an isolated thread that offers the model
only Foretrade's own functions, which the API runs itself:

- Codex must confirm the isolation before any of the conversation is sent; a version that doesn't is refused. If any
  built-in tool shows up anyway, the call ends.
- Its shell, file, web search, browser, computer use, image generation, apps, plugins, hooks, memories and subagents are
  also turned off in its configuration, approvals are never given and its sandbox is read-only.
- It starts in an empty folder with a short list of environment variables (its own home, proxy and CA settings): never
  `SECRET_KEY`, `DATABASE_URL` or a provider key. It reads its own configuration in `<CODEX_HOME>/foretrade`, not your
  `config.toml`, rules, skills or MCP servers.
- Each process serves one call and one conversation, then ends. While the AI is working through several steps, the next
  process may be started early, without any conversation, to save time; it is dropped after a minute, or when the sign-in
  changes.
- Of your Codex folder it uses only `auth.json`, and writes to it when it refreshes the sign-in.

What remains: Codex runs under the same user as the API, so the operating system does not keep the program itself from
reading what the API can read. The walls above keep a *prompt* from making it do so; they do not protect you from a
tampered `codex` program. Install it from a source you trust; the Docker build pins its version and checksum.
`api/internal/llm/codex_real_test.go` checks the isolation against the real program: run it before moving to a newer
version.

The sign-in is not in Foretrade's database and not encrypted under `SECRET_KEY`: it is Codex's own `auth.json`, readable
by its owner only (in Docker, in the `codex` volume). Protect it like a password. The program's path and folder come
from the server's environment, never from the console. As with a ChatGPT plan, only admins can use AI features while
Codex is the provider.

**Local model servers.** On Linux, Ollama or LM Studio must listen beyond 127.0.0.1 for the container to reach them
(`OLLAMA_HOST=0.0.0.0`). Firewall that port if the machine is reachable from the internet: those servers have no
authentication.

**Page fetching.** When the AI reads a web page without crawl4ai, the server refuses private, loopback and other
non-public addresses. A `CRAWL_TOKEN` from the environment is sent only to `CRAWL_BASE`.

**Database and backups.** `compose.yaml` does not publish the Postgres port. Keep it that way. A dump from
`scripts/backup.sh` is readable by its owner only (mode 600) but is not encrypted as a whole: it holds every user's
email, password hash, chats and portfolio, and notification webhooks, in the clear. Encrypt it before it leaves your
machines. Provider keys, the ChatGPT sign-in, Telegram bot tokens and the push key inside it stay encrypted under `SECRET_KEY`, so back up `.env` too
(no backup script copies it, the nightly service included),
and store the two apart: together they open everything. Restoring also brings back the passwords, accounts,
sessions and access tokens of the time of the backup, so disable again anyone, and remove again any token, you have removed
since. Restore only a file you made and kept yourself: loading a dump runs the SQL in it as the database's superuser, so a
planted one can do anything the database container can.

**Script alerts: one public route.** `POST /api/hooks/alerts/{token}` takes alerts from OpenMarket or TradingView
without a session, and is the only route outside the `Origin` and JSON rule above. The token in the address stands in
for a sign-in: 256 random bits, stored only as a SHA-256 hash, shown once, and replaced or deleted by its owner on the
Signals page. An unknown, replaced or deleted token and one of a disabled account get the same 404. Whoever has the
address can add signals to that user's list and set off notifications, and nothing more: a signal never places an
order, its text is shown as text only, and it is never put in an AI prompt. A body is capped at 8 KB, a user at 60
alerts a minute, a network address at 300 requests a minute, and a user's list at the newest 500.

Foretrade's own log replaces the token with `[token]`. **Your reverse proxy does not**: its access log holds the full
address. Leave `/api/hooks/alerts/` out of that log, or keep it as private as `.env`. If an address leaks, replace it.

**Rate limits.** Sign-in is limited to 10 attempts per client IP per 10 minutes, and admin changes to 60 per admin
per 10 minutes. The counters live in memory, per process. The client IP is the TCP peer; behind a trusted proxy
(loopback or `TRUSTED_PROXIES`) it is the rightmost `X-Forwarded-For` address that is not a trusted proxy, so a
client cannot pick its own by sending the header.
