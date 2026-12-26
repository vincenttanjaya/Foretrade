# Handover

Written 26 December 2026, after everything the "trading partner" work left half-done was finished and reviewed. For whoever
picks this up next, person or AI. What the app does and how to run it is in [README.md](README.md). Open work is in
[docs/ROADMAP.md](docs/ROADMAP.md).

## What it is meant to be

A partner for someone who trades US and Asian **stock perps with leverage**, on PopDEX, Binance or Bitget, from a **phone** or
the Codex CLI. It plans with them, watches, speaks up at the right moment and reviews honestly afterwards.

Three promises hold everywhere, so keep them:

1. It never places a real order, and never keeps a key that could: it asks only for a key that can read, checks with the
   exchange before storing it, and refuses any other.
2. Paper and real are never mixed or confusable.
3. A number is measured, marked as an estimate, or called unknown. Never guessed, and unknown is never shown as fine.

## What is finished

| Where in the app | What it does | Code |
|---|---|---|
| Today | What needs attention now, what happened, what is coming, and your watchlists | `internal/today` |
| Trade | Chart you can draw on, with a stop, target and alerts you can drag; size worked out from your stop | `internal/chartnotes`, `web/src/pages/trade/chart` |
| Trade, open position | Trailing stop, break-even, up to four targets, buying in steps, one order cancelling another | `internal/paper/exits.go`, `staged.go` |
| My trades | Your real PopDEX positions by public address, Binance and Bitget futures with a read-only key, or typed in, or from a CSV file. Read-only | `internal/live` |
| Hold | How often a hold at a given leverage was liquidated in the past, and the collateral that would have carried it | `internal/hold` |
| Ideas | Good businesses at a low price for their earnings, with the case against each | `internal/value` |
| Ideas, My reasons | Why you bought, and whether the business still says so | `internal/reasons` |
| Ideas, the record | Whether the ideas did better than the index: a test on the past, and every pick from now on | `internal/value/replay.go`, `proof.go` |
| Any position | The watch: liquidation close, no stop, a stop beyond liquidation, a weekend or a report ahead | `internal/guardian` |
| Risk | The worst past days replayed on everything held together | `internal/stress` |
| Perps | Every stock perp side by side, and what an order costs on the real order book | `internal/board`, `internal/venues` |
| Practice | Past charts bar by bar, without being told what they are | `internal/practice` |
| My rules | Risk per trade, loss limits, cool-down and more. They remind you or stop you on paper, and remind you on a real account | `internal/plan`, `internal/realrules` |
| Calendar | Results, central banks, holidays, and how far each position is from liquidation | `internal/calendar` |
| Journal | Every trade from first fill to flat, paper and real apart; your notes, habits and a weekly review; whether it was the stock or the leverage; how sure you were | `internal/journal` |
| Strategies | Backtests with leverage, funding and liquidation; a check against luck; longer timeframes and index filters; a scan over all stock perps; Pine and wrun import | `internal/strategy` |
| Notifications | Phone push and Telegram, with topics, digests and quiet hours. A failed message is tried again, and an outage is told afterwards | `internal/bell`, `internal/alerts`, `internal/watchdog` |
| Paper account | PopDEX's or Binance's own prices, fees, margin steps and funding, with a notice when an exchange changes a stock's terms | `internal/paper`, `internal/venues` |
| Agent | The chat reads all of the above, and offers cards that change something only when you press them | `internal/chat` |
| Codex | An MCP server at `/mcp` with access tokens, read-only or paper trading ([docs/CODEX.md](docs/CODEX.md)) | `internal/mcp` |
| Your own server | One script sets it up with Codex as the AI, a doctor says what doesn't work, backups run every night | `scripts/personal.sh`, `api doctor`, `scripts/backup.sh` |

## Never seen working for real

The machine this was built on could not reach these, so they were written from documentation and tested against fakes.
Compare each with its source on first use:

- **Binance futures.** It refuses the build machine's location (HTTP 451). On a server it also refuses, the app says so and
  goes on without Binance. Its leverage steps are a recorded table from 30 November 2026, not read live.
- **PopDEX's order book and margin list.** Their field names are guesses. If one is wrong the log says so at the first start, and
  the figure shows as unknown.
- **A PopDEX account that has open positions.** The reader was checked against PopDEX's documentation and public data.
- **A Binance or Bitget account under My trades.** Neither exchange was reachable. Most of all: whether Binance shows futures
  to a key with only "Enable Reading" ticked is not settled by its documentation. If it does not, Foretrade says so when
  you add the key, and a CSV file is the way. Never tick "Enable Futures" for it: that key could trade. Compare the first
  positions, stops, margin and liquidation with the exchange's own app. Not settled either: the sign of a trading fee at
  Bitget, positions held both ways at once, and an account moved to Bitget's unified kind.
- **Phone push and Telegram**, and the screens themselves, on a real phone. They were checked in a phone-sized browser.
- **The Ideas' test on the past.** The code is there; without Yahoo it has no result yet. Read it before you trust an idea.
- **Codex on a real plan.** Codex 0.180.0 was run here against a stand-in for OpenAI.
- **Alerts from OpenMarket and TradingView.** OpenMarket does not publish its message format. One real alert would settle it.
- **Yahoo's report dates**, and **company filings from the SEC** (the US regulator every listed company reports to).
  The SEC asks for a contact address with each request, so that reader is off unless `SEC_USER_AGENT` is set. Without it
  the ideas use Yahoo's figures alone.

## Know this before trusting it with money

- **20× on PopDEX is about 2% from liquidation** on a new position with only its own margin behind it: 5% margin, 3%
  maintenance. Over 12 weekends, 70 of 304 stock-weekends dipped at least that far while US markets were shut, and 51 of
  those were back above that level by Monday's open. These are trade prices; PopDEX liquidates on a smoothed price, so it
  would have been fewer. It is a small sample.
- Real loss limits only remind, since Foretrade can't stop you at an exchange. Once reached they stay reached for the day or
  week, but not for positions typed in by hand, nor for ones older than the history an exchange gives.
- Until an account's history is read in full, or while a fee or funding is missing, the real record says it is not whole.
- The luck check still passes about 1 in 20 rules on made-up prices when you scan many, and more for rules that buy dips. A
  pass means "not obviously luck".
- While Binance cannot be reached, a paper position on it cannot be closed, and liquidation is paused and says so.
- Removing an exchange key deletes it here, not from older backups, where it stays encrypted. Delete it at the exchange too.
- Restoring a backup brings back the access tokens it held. Remove the ones you don't want.

## Decisions for the owner

1. **The first release.** `release.yml` publishes the image when a version tag is pushed. Nothing has been tagged.

2. **Reset of paper.** It clears paper's reached loss limits too. If that makes it too easy to start over, keep them.

## Ideas worth doing next

1. A week with the real accounts connected, and a fix for each figure that differs from the exchange's app.
2. A public score of the app's own "Why is it down?" verdicts.
3. The company's accounts beside the chart on the trade page.

Not worth building: a weekend signal for Monday (studies disagree), copying other traders, more alerts about price moves,
an AI that places real trades.

## Good to know

- **Run every check:** the commands are in the README under "Tests" and in `.github/workflows/ci.yml`. The whole set takes
  about 15 minutes on 4 cores. Tests make no network calls. The web unit tests time out on an overloaded machine.
- **Pinned counts.** Adding a route or a migration means updating a number in `api/cmd/api/integration_flows_test.go` and
  the lists in `api/internal/store/*_test.go`. That is on purpose: nothing gets added unnoticed.
- **Migrations** run once each, by full file name, in name order. The next free number is **0074**; the gaps below it
  are numbers that were set aside and not used.
- **The browser tests use their own build:** `npm run e2e:build`, not `npm run build`.
- Conventions are in [CONTRIBUTING.md](CONTRIBUTING.md). Where things live: `docs/BACKEND-LAYOUT.md`,
  `docs/FRONTEND-LAYOUT.md`. The API: `docs/API-CONTRACT.md`, updated with every change.
