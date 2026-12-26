# Handover

Written 25 December 2026, at the end of the "trading partner" work. For whoever picks this up next, person or AI.
What the app does and how to run it is in [README.md](README.md). All open work is in [docs/ROADMAP.md](docs/ROADMAP.md).

## What it is meant to be

A partner for someone who trades US and Asian **stock perps with leverage**, on PopDEX or Binance, from a **phone**. It plans
with them, watches, speaks up at the right moment and reviews honestly afterwards.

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
| My rules | Risk per trade, loss limits, cool-down and more. Each reminds you or stops you. **Paper account only** | `internal/plan` |
| Calendar | Results, central banks, holidays, and how far each position is from liquidation | `internal/calendar` |
| Journal | Every paper trade from first fill to flat, your notes, your habits, a weekly review | `internal/journal` |
| Strategies | Backtests with leverage, funding and liquidation; a scan over all stock perps; Pine and wrun import | `internal/strategy` |
| Notifications | Phone push and Telegram, with topics, digests and quiet hours | `internal/push`, `internal/bell` |
| Paper account | PopDEX's or Binance's own prices, fees, margin steps and funding | `internal/paper`, `internal/venues` |

## What was started and is not in this branch

Six features were cut off half-way. Each is one or more commits on top of `a3b53be` or `1f55668`, **not reviewed and not
fully tested**. They are not on GitHub: they are in the file `unfinished-features.bundle`, handed over in the chat this
work came from. To get them back, with that file beside the repository:

```bash
git fetch ../unfinished-features.bundle 'refs/heads/unfinished/*:refs/heads/unfinished/*'
```

| Branch | What it is for | How far it got |
|---|---|---|
| `unfinished/chat-tools` | The agent chat using every new feature ("can I hold NVDA 20×?") | Seven reading tools done, with tests. The cards that change something are begun; the last commit does not compile (`sideOf` is declared twice) |
| `unfinished/position-watch` | Speaks up when liquidation is close, a stop is missing, or a weekend is coming | About 1,900 lines of server code, no tests, no screens; does not compile yet (`guardian.go:170`) |
| `unfinished/real-journal` | Real trades in the journal, your rules checked against the real account | The journal's server side is nearly there; its new test does not compile. The other parts were not started |
| `unfinished/order-cost` | What an order costs on the real order book, and a board of all stock perps | Cost on the ticket done with tests. The board is written; its browser test was never run |
| `unfinished/reasons` | "Is my reason still true?": a saved idea's business, then against now | Server code written and compiling, no tests of its own, no screens |
| `unfinished/practice` | Practice on past charts, bar by bar | Server side done with tests. Screens written, without tests and never looked at |

To finish one: merge this branch into it, fix the pinned counts (see "Good to know"), run its tests, read the whole
diff, then merge. Suggested order: `chat-tools`, `position-watch`, `real-journal`, `order-cost`, `reasons`, `practice`.

## Never seen working for real

The machine this was built on could not reach these, so they were written from documentation and tested against fakes.
Compare each with its source on first use:

- **Binance futures.** It refuses the build machine's location (HTTP 451). On a server it also refuses, the app says so and
  goes on without Binance. Its leverage steps are a recorded table from 30 November 2026, not read live.
- **A PopDEX account that has open positions.** The reader was checked against PopDEX's documentation and public data.
- **A Binance or Bitget account under My trades.** Neither exchange was reachable. Most of all: whether Binance shows futures
  to a key with only "Enable Reading" ticked is not settled by its documentation. If it does not, Foretrade says so when
  you add the key, and a CSV file is the way. Never tick "Enable Futures" for it: that key could trade.
- **Phone push and Telegram** on a real phone.
- **Alerts from OpenMarket and TradingView.** OpenMarket does not publish its message format. One real alert would settle it.
- **Yahoo's report dates**, and **company filings from the SEC** (the US regulator every listed company reports to).
  The SEC asks for a contact address with each request, so that reader is off unless `SEC_USER_AGENT` is set. Without it
  the ideas use Yahoo's figures alone.

## Know this before trusting it with money

- **20× on PopDEX is about 2% from liquidation** on a new position with only its own margin behind it: 5% margin, 3%
  maintenance. Over 12 weekends, 70 of 304 stock-weekends dipped at least that far while US markets were shut, and 51 of
  those were back above that level by Monday's open. These are trade prices; PopDEX liquidates on a smoothed price, so it
  would have been fewer. It is a small sample.
- PopDEX's margin steps are typed into `internal/paper/perp_terms.go`, as they were on 24 December 2026. Nothing notices
  yet when PopDEX changes them.
- The rules guard paper orders only. Nothing checks a real position against them yet.
- The journal shows paper trades only.
- The daily loss limit opens again if the account recovers the same day.
- Whether the "Ideas" rules pick winners has **not** been tested on the past.
- While Binance cannot be reached, a paper position on it cannot be closed.
- Changing the password does not sign old phones out of notifications.

## Decisions for the owner

1. **The first release.** `release.yml` publishes the image when a version tag is pushed. Nothing has been tagged.

## Ideas worth doing next

After the six above, most useful first:

1. A warning when PopDEX changes a stock's leverage or margin.
2. "Was it the stock or the leverage?": the price 1, 5 and 20 days after each exit, and whether less leverage would have survived.
3. The worst past days replayed on everything held together. Three chip stocks are one bet.
4. A public score of the app's own "Why is it down?" verdicts.
5. "How sure are you?" before a trade, compared later with what happened.

Not worth building: a weekend signal for Monday (studies disagree), copying other traders, more alerts about price moves,
an AI that places real trades.

## Good to know

- **Run every check:** the commands are in the README under "Tests" and in `.github/workflows/ci.yml`. The whole set takes
  about 15 minutes on 4 cores. Tests make no network calls. The web unit tests time out on an overloaded machine.
- **Pinned counts.** Adding a route or a migration means updating a number in `api/cmd/api/integration_flows_test.go` and
  the lists in `api/internal/store/*_test.go`. That is on purpose: nothing gets added unnoticed.
- **Migrations** run once each, by full file name, in name order. The next free number is **0060**; 0052, 0057, 0058 and
  0059 belong to the unfinished features.
- **The browser tests use their own build:** `npm run e2e:build`, not `npm run build`.
- Conventions are in [CONTRIBUTING.md](CONTRIBUTING.md). Where things live: `docs/BACKEND-LAYOUT.md`,
  `docs/FRONTEND-LAYOUT.md`. The API: `docs/API-CONTRACT.md`, updated with every change.
