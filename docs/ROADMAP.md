# Roadmap

Open work, most urgent first. Move an item to Done when it is merged with tests. Items marked *needs you* wait on the
owner.

## In progress

| Area | What | Why |
|---|---|---|
| History | Page past the newest 200 trades and forecasts, and export trades as CSV | Older rows are stored but unreachable |
| Audit: ledger | paper, strategy, autopilot, aipf, arena | Correctness review with a failing test per fix |
| Audit: web | web and admin in a real browser: phone, dark theme, keyboard, error states | Fix what a user would hit |
| TradingView scripts | Paste a free, open-source Pine script and get a strategy Foretrade can backtest and run; SuperTrend and ATR-stop indicators | Owner's request |
| TradingView alerts | A private webhook address that turns a TradingView alert into a signal in the app | Owner's request; for scripts whose source is hidden (needs a TradingView plan with webhooks) |
| Codex CLI | The Codex command-line tool as an AI provider | Owner's request |

## Next

- *Needs you, before 5 February 2027:* SGX's 2027 half-days (5 February, 24 and 31 December are expected) from
  <https://www.sgx.com/stock-exchange/trading>. Add them to SGX's `short` list and remove its `until` in
  `api/internal/market/session.go`. Until then SGX's session is "unknown" from that day.
- Forecast desk leftovers from the jobs audit: a forecast resolved by hand and archived with an open stake keeps that
  cash locked; one database error in `resolveDue` skips the rest until the next pass; a run archived while running and
  then lost to a crash is not refunded.
- AI leftovers from its audit: a NUL character in a chat message fails with a 500 (credits are refunded); an answer the
  chat agent runs out of tokens on ends without saying so; a very large `Retry-After` overflows.

## Done

- Verified 2027 calendars for SSE, SET and TWSE, and two special SET holidays added during 2026.
- The Go fixtures no longer expire: the unit suite passes with the clock 30 and 400 days ahead, the integration suite at
  30. (At 400 days, in 2028, two integration tests need the 2028 exchange calendars, which are not published yet.)
- Users change their own password and sign out their other sessions (Account > Security). The audit behind it fixed a
  sign-in limit clients could dodge, changes a just-demoted admin could still finish, and stalled uploads that held
  connections open.
- Alerts, scheduled orders and forecast stakes survive a crash: an order and the alert that fired it commit together,
  so neither can vanish or double. Also fixed: a deadlock between resolving and staking, lost credits on interrupted
  runs, order alerts that failed for good when a venue was closed, and a hung email that held up every alert.
- The integration suite makes no network calls, and fails if a test tries.
- AI providers: an API key is never sent on to another host by a redirect, nor shown in an error. A refused answer says
  so instead of coming back empty, and a small spreadsheet can no longer exhaust the server's memory.
- Delivery: fonts ship with the apps instead of coming from Google, pages and data go out compressed (the main script is
  78 kB, from 254), and a Content-Security-Policy limits what a page may load. `scripts/backup.sh` and
  `scripts/restore.sh` back up and restore the database; CI runs the round trip.
- Encrypted settings: `SECRET_KEY` rotates without re-entering every key (`SECRET_KEY_PREVIOUS`).
