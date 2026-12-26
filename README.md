# Foretrade

[![CI](https://github.com/vincenttanjaya/Foretrade/actions/workflows/ci.yml/badge.svg)](https://github.com/vincenttanjaya/Foretrade/actions/workflows/ci.yml)

A self-hosted AI desk for trading and forecasting markets, on paper money.

Foretrade is a web app you run on your own machine or server. You chat with an AI that researches the market and
proposes paper trades, then you confirm them. Around the chat sit a trade terminal, a forecast desk, a strategy
studio with backtests, AI-run arenas, AI portfolios and automations. Every order fills in a simulated ledger in
Postgres. You choose the AI: a cloud API key, a local model, your own ChatGPT plan, or the Codex CLI.

What is in the app:

- **Agent chat.** The AI reads live prices, news and your paper portfolio. You can attach files and images. Replies
  end in cards you confirm: a paper order, a price alert, a stop-loss or take-profit, a forecast, a strategy
  backtest or a portfolio.
- **Trade terminal.** Charts you can draw on, with stops, targets and alerts you can drag; an order ticket, trailing stops,
  staged entries, positions and open orders; and an AI copilot that drafts a trade plan.
  Go computes the analysis and checks the levels; the model picks the direction and writes the plan.
- **Perp exchange rules (opt-in).** Reset your paper account into this mode to practise leveraged stock perpetuals on
  rules modelled on PopDEX: its published taker fee, leverage caps and margin tiers, cross margin, liquidation and its
  hourly funding rates. The stocks PopDEX lists can be traded on paper too. This mode uses only PopDEX's
  public prices: it never sends an order there, and the app lists which figures are estimates.
- **Forecast desk.** A rough question becomes a resolvable one. Three specialist agents and an aggregator turn it
  into a probability with an audit trail, set next to Polymarket odds when a matching market exists.
- **Strategy studio.** Describe a strategy in plain words. The AI writes it as a JSON rule spec (never code), Go
  backtests it on candles, tracks how it does going forward, and can run it on your paper account (autopilot).
  You can also paste the source of a free chart script (TradingView's Pine or OpenMarket's wrun): its buy and sell signals
  become the same kind of rules, with a list of what could not be carried over. Any strategy can notify you when its
  signal turns long, short or flat. Strategies can be shared with other users.
- **Arena.** AI personas trade a past window bar by bar, seeing only bars that had closed, and are scored against
  benchmarks. An optional live arena runs the personas on a shared paper desk, and users can copy them.
- **AI portfolios.** Describe a portfolio in one sentence. The AI picks a weighted basket, Go backtests it against
  BTC or the S&P 500, and you can invest it on paper.
- **Automations.** Price, prediction-market odds and drawdown triggers; daily or weekly briefs and recurring buys;
  scheduled research. Notifications go to an in-app bell, and optionally to your phone, Telegram, Lark or email, with
  quiet hours that only a stop hit or a liquidation gets through.
  [How to get them on your phone](#notifications-on-your-phone).
- **Script alerts.** Give a chart script on OpenMarket or TradingView your private address, and each of its alerts
  shows up as a buy, sell or close signal. Nothing is ordered until you confirm a paper ticket.
  [How to set it up](#script-alerts).
- **My trades (your real positions, read-only).** Follow what you really hold: a PopDEX account by its public wallet
  address, a Binance or Bitget futures account with an API key that can only read, positions you enter by hand from any
  exchange, or a CSV file of your trades. You see how far each position is from liquidation, which have no stop, your real
  leverage and what funding costs you. Foretrade can read it and can never trade it: before it keeps a key it asks the
  exchange what the key may do, and refuses one that can trade, transfer or withdraw, or whose rights it can't tell. It
  has no code that sends an order, and refuses a wallet's private key or seed phrase if one is pasted.
- **Today.** The page to open first: positions in danger, your own rules, what happened overnight, what is coming up, and
  your watchlists.
- **A watch on every position.** Paper and real, it speaks up when liquidation comes close, a stop is missing or lies beyond
  the liquidation, or a weekend or a report is near. You choose how much it says, and can quiet it for one position.
- **Risk of everything together.** The worst past days replayed on all you hold at once: three chip stocks are one bet.
- **Perps board and the order's real cost.** All stock perps side by side with funding, leverage and distance to liquidation,
  and on the ticket what an order your size would cost on the real order book.
- **Conviction ideas and the holding planner.** Good businesses at a low price for their earnings, under pressure for a
  reason that looks temporary, with the case against each. The planner shows how often holding one at your leverage would
  have been liquidated in the past, and how much collateral would have carried it. *My reasons* keeps why you bought and
  checks the business against it later, and the Ideas page keeps a record of whether its ideas worked.
- **Practice.** Trade past charts bar by bar, without knowing which stock or when, and see how you did.
- **My rules.** Set your risk per trade, loss limits, a cool-down after losses and more. Each one reminds you or stops you
  on the paper account, and the ticket works out the size from your stop. On a real account they can only remind you.
- **Journal.** Every trade from its first fill to flat, paper and real apart, with your notes, your habits and a weekly
  review. It also asks two questions: was it the stock or the leverage, and how sure were you?
- **From the Codex CLI.** Foretrade is an MCP server too: ask Codex about your positions, rules and trades, and let it
  trade on paper if you allow it. [docs/CODEX.md](docs/CODEX.md).
- **Calendar.** Company results, central banks, exchange holidays and options expiry, next to the positions they touch.
- **Market views.** A news wire with an AI market brief, a momentum signals board, and an Asia stock screener.
- **Admin console.** Accounts, daily AI credits, usage, system health, an audit log, and the AI provider settings.

There is no public sign-up. The admin creates accounts in the admin console. People change their own password, and
sign out their other sessions, on the Account page. The two accounts set in `.env` (`ADMIN_EMAIL`, `DEMO_EMAIL`) are the
exception: change their passwords there and restart.

## Disclaimer

- **Paper trading only.** Foretrade never places a real order; every fill it makes is simulated. It can read a real
  exchange account, only if you add it (My trades): by its public address, or with a key that can only read. It keeps no
  key that could trade.
- **Not financial advice.** The AI can be wrong. Nothing the app shows is a recommendation to buy or sell anything.
- **Market data may be delayed or wrong.** Prices come from free public sources (Binance, Hyperliquid, PopDEX,
  Yahoo Finance, Polymarket). Many stock quotes are delayed.

## Just for me, with Codex

For one person who already pays for a ChatGPT plan: one script sets up everything and uses the Codex CLI as the AI. You
need git and Docker with the Compose plugin (Linux, macOS, or WSL on Windows).

```bash
git clone https://github.com/vincenttanjaya/Foretrade.git
cd Foretrade
./scripts/personal.sh --email you@example.com
```

It writes `.env`, builds the image with Codex in it, shows a link and a code to sign Codex in, starts the app, and checks
every part with one tiny question to the AI. At the end it prints the addresses and your login: one account, for both the
web app and the admin console. Run it again whenever you like; it keeps what is set and signs in only when it has to. The
web app answers on this machine only (`WEB_BIND=127.0.0.1`), you get 5000 AI credits a day (`AI_DAILY_CREDITS`; they are
Foretrade's own count, your plan's limits still apply), and the AI settings live in `.env`.

Something wrong? Ask the doctor. It says in one line each what works and what doesn't, and never prints a secret:

```bash
docker compose exec app /api doctor        # add --ai to ask the AI something too
```

To use Foretrade from inside Codex, see [docs/CODEX.md](docs/CODEX.md).

### On your phone

Installing the app on a phone and getting notifications need HTTPS. [Tailscale](https://tailscale.com) gives your machine
a private HTTPS address that only your own devices can open:

1. Install Tailscale on this machine and on the phone, with the same account. In its admin console, turn on MagicDNS and
   HTTPS certificates.
2. On this machine, run `tailscale serve --bg 8080`. It prints an address such as `https://desk.tailnet-name.ts.net`.
3. Run `./scripts/personal.sh --url https://desk.tailnet-name.ts.net` with that address. It sets these in `.env`:

   ```bash
   APP_URL=https://desk.tailnet-name.ts.net
   ALLOWED_ORIGINS=https://desk.tailnet-name.ts.net,http://localhost:8080,http://127.0.0.1:8080,http://localhost:8081,http://127.0.0.1:8081
   COOKIE_SECURE=true
   TRUSTED_PROXIES=172.16.0.0/12
   WEB_BIND=127.0.0.1
   ```

4. Open the address on the phone, sign in, add it to the Home Screen, then turn on notifications under **Account**.

Use `tailscale serve`, not `tailscale funnel`, which opens the app to the whole internet. Serve only port 8080: the admin
console on 8081 stays on this machine. With `COOKIE_SECURE=true`, Safari doesn't keep you signed in on
`http://localhost`; there, open the console in Chrome or Firefox.

## Quickstart (Docker)

You need git and Docker with the Compose plugin. On Windows, run the commands in WSL.

```bash
git clone https://github.com/vincenttanjaya/Foretrade.git
cd Foretrade
./scripts/setup.sh
docker compose up -d --build --wait --wait-timeout 180
```

`scripts/setup.sh` copies `.env.example` to `.env` and fills in the required values: a Postgres password, a
`SECRET_KEY`, and the admin login (`admin@example.com` and a random password). It prints the URLs and the admin
login when it is done. Running it again never changes a value that is already set.

From a source checkout, always pass `--build`. Without it, compose reuses an image it already has, which may not
match your code.

If the wait times out, read `docker compose logs app`; once it runs, `docker compose exec app /api doctor` checks the rest. The usual causes:

- `ADMIN_PASSWORD` in `.env` is shorter than 12 characters.
- The `foretrade_db` volume is left from an earlier install with a different `POSTGRES_PASSWORD`. Restore that
  install's `.env`, or delete the old data with `docker compose down -v`.
- Port 8080 or 8081 is already in use. Set `WEB_PORT` or `ADMIN_PORT` in `.env`.

Then:

| What | URL | Who can reach it |
|---|---|---|
| Web app | http://localhost:8080 | every network interface of the host (`WEB_PORT`) |
| Admin console | http://localhost:8081 | this machine only: published on 127.0.0.1 (`ADMIN_PORT`) |

You can sign in only at an origin listed in `ALLOWED_ORIGINS`, which defaults to localhost and 127.0.0.1. To open
the web app from another machine, set `ALLOWED_ORIGINS` in `.env` to the URL you use and keep the localhost entries
for the console, e.g. `ALLOWED_ORIGINS=http://203.0.113.5:8080,http://localhost:8081,http://127.0.0.1:8081`. Set
`APP_URL` to that URL too, then run `docker compose up -d --build`.

1. Open the admin console and sign in with the login `setup.sh` printed (it is also in `.env`).
2. Go to **Settings** and pick an AI provider. Enter a key or a local server URL, choose a model, then **Test
   connection** and **Save**.
3. Open the web app and sign in with the same account, or create accounts for other people under **Users**.

On a remote server, reach the console through an SSH tunnel:

```bash
ssh -L 8081:127.0.0.1:8081 your-server   # then open http://localhost:8081
```

Day to day:

```bash
docker compose up -d          # apply changes to .env
docker compose logs -f app    # follow the server log
docker compose down           # stop (the data volume stays)
docker compose down -v        # stop and delete all data
git pull && docker compose up -d --build --wait --wait-timeout 180   # update (migrations run at boot)
./scripts/backup.sh           # back up to backups/ (see below)
```

### Back up and restore

```bash
./scripts/backup.sh [DIR]                              # writes DIR/foretrade-<UTC time>.dump (default: backups/)
./scripts/restore.sh backups/foretrade-<UTC time>.dump # asks first; --yes skips the question
```

The backup is one consistent, compressed snapshot, taken while the app runs, readable by you only, and read back in
full before it gets its name: a dump that was cut short fails and leaves no file. Files made this way are yours to delete.

**A backup every night.** Add `COMPOSE_PROFILES=backup` to `.env` and run `docker compose up -d`. A small service then writes
one at 03:00 UTC, into `backups/daily` (the last 7 are kept) and `backups/weekly` (the last 4). `BACKUP_AT`,
`BACKUP_KEEP_DAILY`, `BACKUP_KEEP_WEEKLY` and `BACKUP_DIR` change that; another disk is better than the one the database is
on. `docker compose run --rm backup --once` makes one now, and `docker compose logs backup` says how it went.

The admin console's Overview shows when the last backup was made, and Today warns admins when it failed or is old. Foretrade
only knows of backups made by these scripts, and cannot see whether the files are still there.

**Keep a copy of `.env` with it**, on another machine. No backup copies that file: do it by hand. The dump holds the saved API keys and the ChatGPT sign-in
encrypted under `SECRET_KEY`: restored next to a different key, they cannot be read and must be entered again.
Everything else comes back either way.

The restore loads the dump beside the running database first, then stops the app, swaps the two and starts the app
again. If anything fails before the swap, your data is as it was. Afterwards the data it replaced is still in Postgres
under another name; the script prints how to drop it or go back to it. On a new machine, put the old `.env` in place,
run `docker compose up -d --build --wait --wait-timeout 180`, then restore. Use the version the backup came from or a
newer one: the app brings an older database up to date when it starts, but cannot take a newer one back.

## AI providers

Pick one in the admin console. The presets are defined in `api/internal/llm/settings.go`.

| Provider | ID | What you need | API it speaks |
|---|---|---|---|
| OpenAI (API key) | `openai` | API key | Responses |
| ChatGPT plan (sign in with ChatGPT) | `chatgpt` | Sign-in from the admin console | Responses |
| Codex CLI (`codex login` on the server) | `codex` | The Codex command-line tool, installed and signed in on the server | Codex app-server |
| Anthropic Claude (API key) | `anthropic` | API key | Messages |
| Amazon Bedrock (AWS credentials) | `bedrock` | AWS credentials and a region on the server | Converse |
| OpenRouter (many models, one key) | `openrouter` | API key | Chat Completions |
| Google Gemini (API key) | `gemini` | API key | Chat Completions |
| Groq | `groq` | API key | Chat Completions |
| DeepSeek | `deepseek` | API key | Chat Completions |
| xAI Grok | `xai` | API key | Chat Completions |
| Mistral AI | `mistral` | API key | Chat Completions |
| Ollama (local models) | `ollama` | A running Ollama server | Chat Completions |
| LM Studio (local models) | `lmstudio` | LM Studio's local server | Chat Completions |
| Other OpenAI-compatible server | `custom` | A base URL (vLLM, llama.cpp, LiteLLM, ...); a key if it needs one | Chat Completions |

The console's **Load models** button lists the provider's models. You can also type a model id. The agent uses tool
calling, so pick a model that supports it.

### Two ways to configure

- **Admin console (default).** The **AI provider** card under Settings. Saving runs a test call first and only
  saves if it works. API keys are stored in Postgres, encrypted with AES-256-GCM under `SECRET_KEY`. The API never
  returns a stored key; the console shows at most its last four characters. Changes apply at once, without a restart.
- **Environment.** Set `AI_PROVIDER` and `AI_MODEL` (and `AI_SMALL_MODEL`, `AI_API_KEY`, `AI_BASE_URL`, `AI_EFFORT`,
  `MODEL_KNOWLEDGE_CUTOFF` as needed) in `.env`. `AI_MODEL` is required unless the provider has a default model
  (`anthropic`, `bedrock`, `deepseek`, `mistral`) or picks one itself (`codex`). These variables are read only when
  `AI_PROVIDER` is set. The environment then controls the whole AI config, and the console shows it read-only. Instead
  of `AI_API_KEY` you can use the provider's own variable, such as `OPENAI_API_KEY` or `ANTHROPIC_API_KEY` (the full
  list is in `.env.example`).

### ChatGPT plan

Foretrade uses OpenAI's official "Sign in with ChatGPT" token sharing for open-source and self-hosted apps (OAuth 2
with PKCE). In Settings > AI provider, choose **ChatGPT plan (sign in with ChatGPT)**, click **Sign in with
ChatGPT** and approve in the OpenAI tab. Back in the console, click **Load models**, pick a model and click **Save**.
AI calls then run on the signed-in person's ChatGPT plan.

- **Owner-only mode.** A ChatGPT plan belongs to one person. While this provider is active, only admins can use AI
  features; other users get an "owner-only mode" message. Background AI (the news brief, signal rationales and, if
  `LIVE_ARENA=on`, the live arena) still runs on the plan, and every user sees its output. To share AI with other
  users, use an API key provider.
- **Open the console on a loopback address.** The sign-in returns to `http://127.0.0.1:<admin port>/auth/callback`,
  so the console must be open at `http://localhost:<port>` or `http://127.0.0.1:<port>`. From another machine, use
  the SSH tunnel above with the same port on both sides.
- **Tokens stay on the server.** They are stored encrypted under `SECRET_KEY`, refreshed by the server, and revoked
  when you sign out. Signing in needs `SECRET_KEY` to be set.

### Codex CLI

If you already use OpenAI's `codex` command, Foretrade can run every AI feature through it, on the account it is signed
in to. Foretrade uses it only as a model: Codex's own shell, file, web and MCP tools are off (see
[SECURITY.md](SECURITY.md)). It needs Codex 0.180.0 or newer; an older one is refused.

**With Docker.** The default image has no Codex in it. `compose.codex.yaml` builds one that does (about 317 MB more) and
keeps the sign-in in a volume of its own. Add this line to `.env` (on Windows, with `;` instead of `:`):

```bash
COMPOSE_FILE=compose.yaml:compose.codex.yaml
```

Then sign in and restart:

```bash
docker compose run --rm codex login --device-auth   # open the link it prints and enter the code
docker compose up -d --build
```

**Without Docker** (Linux and macOS; on Windows, use Docker). As the user that runs Foretrade:

```bash
npm install -g @openai/codex
codex login          # on a server without a browser: codex login --device-auth
```

The API finds `codex` on its `PATH` and the sign-in in `~/.codex`. If either is elsewhere, set `CODEX_BIN` (the full
path of the program) or `CODEX_HOME` (the folder that holds `auth.json`). A sign-in kept in the system keyring isn't
found: leave Codex's `cli_auth_credentials_store` at `file`.

Then, in Settings > AI provider, choose **Codex CLI**. The console shows whether the program is installed and signed in.
Leave the model blank for Codex's own default, and click **Save**.

- **Owner-only mode**, as with the ChatGPT plan: a `codex login` belongs to one person, so only admins can use AI
  features. Background AI still runs on it, and every user sees its output.
- **Limits.** Each model call runs in a short-lived Codex process of its own, at most four at a time; the rest wait, and
  what you ask for goes before background jobs. Usage counts against the plan's Codex limits, or is billed when you signed
  in with an API key. The console shows how much of the plan is used and when it resets, as far as Codex says. When the
  limit is reached the app says when it opens again, and background jobs wait.
- **Model and effort.** **Load models** lists what your account may use. **Model for small jobs** takes a cheaper one for
  short background texts, and **Reasoning effort** can be fixed for every call. In `.env`: `AI_MODEL`, `AI_SMALL_MODEL`
  and `AI_EFFORT`.
- **Files.** Documents are sent as text, so PDFs are refused with a message. Images work.
- **Sign out** with `docker compose run --rm codex logout` (or `codex logout`).

### Local models

Ollama and LM Studio run on the host, outside the container. Their default URLs in the presets,
`http://host.docker.internal:11434/v1` and `http://host.docker.internal:1234/v1`, reach the host from Docker.
Without Docker, use `http://localhost:11434/v1` or `http://localhost:1234/v1`.

On Linux, the server must listen beyond 127.0.0.1 for the container to reach it. Start Ollama with
`OLLAMA_HOST=0.0.0.0`; in LM Studio, turn on serving on the local network. Firewall that port if the machine is
reachable from the internet.

## Script alerts

Foretrade can receive alerts from a chart script on [OpenMarket](https://openmarket.xyz) or
[TradingView](https://www.tradingview.com), also from a script whose code is hidden.

1. Give Foretrade a public `https://` address (see [SECURITY.md](SECURITY.md#deploying-safely)), and set `APP_URL` to
   it. The alert is sent by the script's site, not by your browser, so `localhost` or an address inside your own
   network cannot work. The page tells you when `APP_URL` is one of those.
2. In the web app, open **Signals > Script alerts**, create your address and copy it. It is shown once.
3. In the alert, choose the webhook, paste the address, and paste the message the page gives you. Make one alert each
   for buy, sell and close.
4. **Send a test** on the page checks your message. Then send one real alert and check that it arrives.

**OpenMarket** sends only to `https://` addresses. Sources disagree on which plans can send a script's alerts to a
webhook, so check yours in OpenMarket. It wraps your message in its own details, and does not publish their format.
Foretrade looks for your message inside them; if it finds none, the signal shows up as "Not understood" with the full
text, so you can see what was sent.

**TradingView** needs a plan that includes webhooks and two-factor authentication on your account. It sends only to
ports 80 and 443, not to IPv6 addresses, waits about 3 seconds for an answer, and does not reliably try again, so an
alert sent while Foretrade is down is lost. See TradingView's own help for the rest. With a free account, and a script
whose source you can see, paste the source in the strategy studio instead.

An alert names a symbol and buy, sell or close. Common spellings work: `NVDAUSDT`, `NASDAQ:NVDA`, `NVDA/USD` and
`xyz:NVDA` are all NVDA. A symbol Foretrade does not list is kept and marked.

## Notifications on your phone

Open **Account > Notifications**. There are two ways, and you can use both.

**This phone or computer.** Press *Turn on for this device*. Browsers allow this only on a secure address: serve Foretrade
over HTTPS (localhost is the exception). On an iPhone or iPad, first add Foretrade to the Home Screen (Safari > Share > Add
to Home Screen), open it from there and sign in. Messages travel through your browser's own push service (Google, Mozilla,
Apple or Microsoft), encrypted so that only your device can read them.

**Telegram.** Works over plain HTTP too. Make a bot with [@BotFather](https://t.me/BotFather), paste its token, press Start
in the bot, then *Find my chat*. Telegram can read what a bot sends.

**When something does not arrive.** A message that fails is tried again for hours, and says so when it comes late. What is
given up is told in the bell and on your other channels. Account > Notifications shows for each channel when it last worked and
what went wrong, and *Send a test* tells you what really happened. "Sent" means Google, Apple, Telegram or your mail service took
it: whether your phone showed it, only you can see.

**When Foretrade itself is down** it cannot tell you. Two things help:

- *Tell me every day that Foretrade is running* (same page, off at first) sends one quiet message each morning. If it
  doesn't come, look.
- `HEARTBEAT_URL` in `.env` is the address of a check at a service such as [healthchecks.io](https://healthchecks.io). Foretrade
  fetches it every five minutes while alerts and stops are really being checked, and that service writes to you when it stops.
  Set its period to 5 minutes and its grace time to 10.

Once it is back, the bell says from when to when nothing was checked, and which price alerts were reached in that time.

Push and Telegram need `SECRET_KEY`, which `setup.sh` sets, and links that open on your phone need `APP_URL`. Notifications about fills
are about the paper account and say so.

## Configuration

`.env` holds the settings for Docker Compose. These are the main ones; `.env.example` documents them, and
[docs/API-CONTRACT.md](docs/API-CONTRACT.md) §5 lists every variable the API reads.

| Variable | Default (compose) | Notes |
|---|---|---|
| `POSTGRES_PASSWORD` | set by `setup.sh` | Fixed when the database volume is first created. |
| `SECRET_KEY` | set by `setup.sh` | 64 hex characters. Encrypts stored keys (exchange keys too), the ChatGPT sign-in, Telegram bot tokens and the push key. If it changes, re-enter them (and turn notifications on again on each device), or rotate it with `SECRET_KEY_PREVIOUS`. |
| `SECRET_KEY_PREVIOUS` | unset | Only to rotate `SECRET_KEY`: the old key. At start, what it opens is stored again under the new `SECRET_KEY`. Remove it afterwards. |
| `ADMIN_EMAIL` / `ADMIN_PASSWORD` | `admin@example.com` / random | The bootstrap admin. The password must be 12 to 72 characters. |
| `AI_PROVIDER`, `AI_MODEL`, `AI_API_KEY`, ... | unset | Set to configure AI from the environment (see above). |
| `AI_SMALL_MODEL` | unset (`AI_MODEL`) | A cheaper model for short background texts: the news brief and the reasons beside signals. |
| `AI_EFFORT` | the provider's | `on` (each feature decides), `off`, or one level for every call: `low`, `medium`, `high`, `xhigh`. |
| `COMPOSE_FILE` | unset | `compose.yaml:compose.codex.yaml` adds the Codex CLI to the image (see above). |
| `WEB_PORT` | `8080` | Host port of the web app, on every interface. |
| `WEB_BIND` | unset (every interface) | The one address the web app is published on. `127.0.0.1` keeps it on this machine, e.g. behind Tailscale or a proxy. |
| `ADMIN_PORT` | `8081` | Host port of the admin console, on 127.0.0.1 only. |
| `ALLOWED_ORIGINS` | localhost and 127.0.0.1 on `WEB_PORT` and `ADMIN_PORT` | Browser origins the API accepts. Set it when you open the app at any other host than localhost. |
| `ADMIN_ORIGINS` | localhost and 127.0.0.1 on `ADMIN_PORT` | The only origins the admin API answers. |
| `APP_URL` | `http://localhost:<WEB_PORT>` | Public URL of the web app. Built into the admin image: run `docker compose up -d --build` after changing it or `WEB_PORT`. |
| `HEARTBEAT_URL` | unset (off) | Fetched every five minutes while alerts and stops are being checked, so an outside service can tell you when Foretrade is down. |
| `COMPOSE_PROFILES` | unset | `backup` turns on the nightly backup (see above). |
| `COOKIE_SECURE` | `false` | Set `true` once the app is served over HTTPS. |
| `TRUSTED_PROXIES` | unset (loopback only) | Your reverse proxy's address as the container sees it, so sign-in limits apply per client. `172.16.0.0/12` for a proxy on the Docker host. |
| `AI_DAILY_CREDITS` | `500` | AI credits per user per day. The admin can override it per user. `0` turns AI off for users without their own limit. |
| `BRAVE_API_KEY` | unset | Brave Search key for news and web search. Without it, search is off. |
| `CRAWL_BASE` / `CRAWL_TOKEN` | unset | A crawl4ai server and its API token for reading web pages; both are required. Without them, pages are fetched directly. |
| `LIVE_ARENA` | `off` | `on` runs the live arena, which calls the model on a schedule. |
| `QUOTES_REALTIME` | unset (none) | Real-time quotes for Asian exchanges: any of `krx,hkex,hose,sgx,twse`. |
| `DEMO_EMAIL` / `DEMO_PASSWORD` | unset | A demo account, created at boot. |
| `NOTIFY_EMAIL_FROM` | unset (off) | Sender for notification emails through Amazon SES. Needs AWS credentials. |

The search settings can also be set in the admin console (Settings > Search). A value saved there wins over the
environment.

`QUOTES_REALTIME` is off by default. Each source reads public exchange or portal feeds, and their terms may not
allow automated use. Check them and decide for yourself before you turn one on. Without it, those stocks use
delayed Yahoo Finance quotes.

Outside Docker, a few defaults differ (see `api/internal/config/config.go`): `ALLOWED_ORIGINS` defaults to the two
dev servers (`http://localhost:5173,http://localhost:5174`) and `ADMIN_ORIGINS` to `http://localhost:5174`.

## Local development

Prerequisites:

- Go 1.27 (`api/go.mod`)
- Node 24.22.2 (`web/.node-version`, `admin/.node-version`). The root `.tool-versions` pins Go and Node for asdf
  or mise.
- Postgres (compose and CI use 18). The commands below run it in Docker.

**1. Postgres** on 127.0.0.1:55432, the address `api/.env.example` uses. Trust auth is fine here because the port
is bound to loopback.

```bash
docker run -d --name foretrade-db -p 127.0.0.1:55432:5432 \
  -e POSTGRES_USER=trade -e POSTGRES_DB=trade -e POSTGRES_HOST_AUTH_METHOD=trust \
  postgres:18-alpine
```

**2. API** on http://localhost:8080. It runs its migrations at boot and creates the demo user and the bootstrap
admin from `.env`.

```bash
cd api
cp .env.example .env        # set SECRET_KEY: openssl rand -hex 32
set -a; . ./.env; set +a    # the API reads environment variables, not .env itself
go run ./cmd/api
```

**3. Web app and admin console**, each in its own terminal:

```bash
cd web && npm ci && npm run dev      # http://localhost:5173, sign in as the demo user
cd admin && npm ci && npm run dev    # http://localhost:5174, sign in as the admin
```

Both dev servers call the API at `http://localhost:8080` by default (`VITE_API_URL`). The admin dev server proxies
`/auth` to the API, so ChatGPT sign-in works in development too.

### Tests

```bash
cd api
gofmt -l . && go vet ./...
go test ./...                                    # database tests skip without DATABASE_URL_TEST

docker exec foretrade-db createdb -U trade trade_test
export DATABASE_URL_TEST='postgres://trade@localhost:55432/trade_test?sslmode=disable'
go test -race ./...                              # everything except the integration suite
INTEGRATION_DATABASE_URL=$DATABASE_URL_TEST go test -race -count=1 ./cmd/api/   # the integration suite
```

Tests make no network calls: the model, market data, search and crawling are local fakes, and each database test
runs in its own throwaway schema.

```bash
scripts/personal_test.sh         # setup.sh and personal.sh, with a stand-in for docker
```

```bash
cd web    # or admin
npm run typecheck
npm test                         # Vitest
npm run test:coverage            # with the coverage thresholds CI enforces
npx playwright install chromium  # once
npm run e2e                      # Playwright against e2e/mock-api.ts
```

## Architecture

- **API.** Go 1.27 on the standard library's `net/http`, with pgx v5 and Postgres. SQL migrations are embedded and
  run at boot. Sessions use an HttpOnly cookie; passwords are hashed with bcrypt.
- **Frontends.** Two single-page apps, `web` (the trading app) and `admin` (the console): React 19, Vite,
  TypeScript, Tailwind CSS v4 and react-router 7.
- **One image, two ports.** The Go server serves both SPAs and the API. Port 8080 serves the web app and the API,
  and answers 404 for `/api/admin/*` and `/auth/*`. Port 8081 serves the admin console, the whole API and the
  ChatGPT sign-in callback. Without `ADMIN_PORT`, `PORT` serves the whole API and the web app (`WEB_DIR`); the
  admin console's files are not served (`api/cmd/api/serve.go`).
- **`internal/llm`.** One client the rest of the code calls, with five wires behind it: three written by hand on
  `net/http` with a shared SSE reader (OpenAI Chat Completions for most presets, Anthropic Messages, and OpenAI
  Responses for OpenAI keys and ChatGPT sign-in), Bedrock Converse through the AWS SDK, and the Codex CLI as a child
  process. A settings change swaps the provider atomically; calls already running finish on the old one.
- **`internal/aiconfig`.** The stored AI and search settings, their encryption, the environment's precedence, the
  ChatGPT sign-in, and the admin settings endpoints.
- **Background jobs.** Goroutines in the API process: the paper stop-loss and take-profit watcher, alerts and
  automations, the news wire, scheduled research, the signals board, forecast and arena recovery, the live arena,
  autopilots, the Asia screener, and quote feeds. While no provider is configured, the signals board, scheduled
  research and the live arena skip their model calls, and the news wire refreshes without AI.

```text
api/
  cmd/api/              server: config, migrations, routes, background jobs, SPA serving
  cmd/forecast-replay/  tool: regenerates the forecast desk's replay seed
  cmd/genlisted/        tool: regenerates the listed-stock universe
  internal/llm/         AI client, provider presets, agent loop
  internal/aiconfig/    AI and search settings, ChatGPT sign-in
  internal/...          features: paper, market, research, chat, copilot, forecast, strategy,
                        arena, aipf, autopilot, alerts, scriptalerts, live, signals, screener, admin, auth, usage,
                        hold, plan, value, reasons, guardian, stress, board, practice, journal, today, mcp
  internal/bell/        posting an item to the notifications bell from any feature
  internal/notify/      email, Lark, Telegram and Web Push
  internal/watchdog/    says when Foretrade itself was not watching
  internal/store/       Postgres pool and embedded migrations
  ci/                   CI's Go test-result checker (REQUIRED_TESTS)
  scripts/              smoke.sh, seed-demo.py, eval-outlook.sh
web/                    the trading app
admin/                  the admin console
docs/                   API contract and code layout
scripts/                setup.sh writes .env for Docker Compose; backup.sh, backup-nightly.sh and restore.sh
Dockerfile, compose.yaml
.github/workflows/      CI, and a release workflow that publishes ghcr.io/vincenttanjaya/foretrade on v* tags
```

More detail:

- [api/README.md](api/README.md): running and testing the API on its own
- [docs/API-CONTRACT.md](docs/API-CONTRACT.md): the HTTP API, the data model and every environment variable
- [docs/BACKEND-LAYOUT.md](docs/BACKEND-LAYOUT.md): the Go packages
- [docs/FRONTEND-LAYOUT.md](docs/FRONTEND-LAYOUT.md): the SPAs' layout and design tokens

## Security

- The admin console is published on 127.0.0.1 only. Keep it that way, or put it behind a VPN or an authenticating
  proxy.
- Keep `.env` private. It holds `SECRET_KEY`, the admin password and any provider keys.
- Set `COOKIE_SECURE=true` once you serve the app over HTTPS.
- Stored keys, exchange keys, the ChatGPT sign-in and Telegram bot tokens are encrypted under `SECRET_KEY`. The API never returns them.

See [SECURITY.md](SECURITY.md) for deployment guidance and how to report a vulnerability.

## Contributing

Issues and pull requests are welcome. See [CONTRIBUTING.md](CONTRIBUTING.md) for setup, the checks CI runs, and the
code style.

## License

[MIT](LICENSE) © 2026 Vincent Tanjaya

The apps bundle three fonts (Inter, JetBrains Mono and Newsreader) under the SIL Open Font License 1.1. Their notices
are in [web/public/font-licenses.txt](web/public/font-licenses.txt) and are served by both apps at `/font-licenses.txt`.
