# Roadmap

Open work, most urgent first. Move an item to Done when it is merged with tests. Items marked *needs you* wait on the
owner.

## In progress

| Area | What | Why |
|---|---|---|
| History | Page past the newest 200 trades and forecasts, and export trades as CSV | Older rows are stored but unreachable |
| Audit: web | web and admin in a real browser: phone, dark theme, keyboard, error states | Fix what a user would hit |
| Script import | Paste a Pine script (TradingView) or a wrun script (OpenMarket) and get a strategy Foretrade can backtest and run; SuperTrend and ATR-stop indicators | Owner's request |
| Script alerts | A private webhook address that turns an alert from OpenMarket or TradingView into a signal in the app | Owner's request; also covers scripts whose source is hidden |
| Leveraged stock perps | Fees, funding, cross-margin liquidation and leverage caps modelled on PopDEX, as an opt-in account mode | The owner trades stock perps there; today's paper trades use other fees, no funding and a ticket-side liquidation |
| Codex CLI | The Codex command-line tool as an AI provider | Owner's request |

## Next

- Forecast desk leftovers from the jobs audit: a forecast resolved by hand and archived with an open stake keeps that
  cash locked; one database error in `resolveDue` skips the rest until the next pass; a run archived while running and
  then lost to a crash is not refunded.
- Ledger leftovers from its audit: a crash between an autopilot's fill and saving its books can enter twice on one bar;
  portfolio review annualises volatility as if session-only stocks traded every day (about 20% too high); an autopilot
  that meets the user's own opposite position in the same symbol logs "account reset".
- AI leftovers from its audit: a NUL character in a chat message fails with a 500 (credits are refunded); an answer the
  chat agent runs out of tokens on ends without saying so; a very large `Retry-After` overflows.

## Done

- 2027 calendars for SSE, SET, TWSE and SGX, and two special SET holidays added during 2026. (SGX's three half-days come
  from secondary sources that agree; compare them with SGX's own page once it lists 2027.)
- The Go fixtures no longer expire: the unit suite passes with the clock 30 and 400 days ahead, the integration suite at
  30. (At 400 days, in 2028, two integration tests need the 2028 exchange calendars, which are not published yet.)
- Users change their own password and sign out their other sessions (Account > Security). The audit behind it fixed a
  sign-in limit clients could dodge, changes a just-demoted admin could still finish, and stalled uploads that held
  connections open.
- Alerts, scheduled orders and forecast stakes survive a crash: an order and the alert that fired it commit together,
  so neither can vanish or double. Also fixed: a deadlock between resolving and staking, lost credits on interrupted
  runs, order alerts that failed for good when a venue was closed, and a hung email that held up every alert.
- The integration suite makes no network calls, and fails if a test tries.
- Paper ledger: closing an autopilot's position by hand books its profit or loss (it used to vanish), bars missed while
  the server was down are decided in order, a close can only close, a backtested short cannot lose more than the account,
  and settling a forecast during a reset no longer deadlocks. A seeded random run checks the ledger against a second one.
- AI providers: an API key is never sent on to another host by a redirect, nor shown in an error. A refused answer says
  so instead of coming back empty, and a small spreadsheet can no longer exhaust the server's memory.
- Delivery: fonts ship with the apps instead of coming from Google, pages and data go out compressed (the main script is
  78 kB, from 254), and a Content-Security-Policy limits what a page may load. `scripts/backup.sh` and
  `scripts/restore.sh` back up and restore the database; CI runs the round trip.
- Encrypted settings: `SECRET_KEY` rotates without re-entering every key (`SECRET_KEY_PREVIOUS`).
