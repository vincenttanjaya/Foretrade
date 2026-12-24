# Roadmap

Open work, most urgent first. Move an item to Done when it is merged with tests. Items marked *needs you* wait on the
owner.

## Next

- Forecast desk leftovers from the jobs audit: a forecast resolved by hand and archived with an open stake keeps that
  cash locked; one database error in `resolveDue` skips the rest until the next pass; a run archived while running and
  then lost to a crash is not refunded.
- Ledger leftovers from its audit: a crash between an autopilot's fill and saving its books can enter twice on one bar;
  portfolio review annualises volatility as if session-only stocks traded every day (about 20% too high); an autopilot
  that meets the user's own opposite position in the same symbol logs "account reset".
- AI leftovers from its audit: a NUL character in a chat message fails with a 500 (credits are refunded); an answer the
  chat agent runs out of tokens on ends without saying so; a very large `Retry-After` overflows.
- *Needs you:* PopDEX's own margin tables. Its site could not be opened from where this was built, so most leverage caps,
  the maintenance margin and the funding rate are estimates (`api/internal/paper/perp.go`, "PERP TERMS").
- *Needs you:* a real alert from OpenMarket. Its message format is not published, so the reader was written from the
  documentation of others.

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
- History: trades and forecasts load past the newest 200, and the whole trade history exports as CSV.
- Script import: paste a Pine or wrun script and get a strategy that can be backtested and run, with a list of what was
  carried over and what was left out. New indicators: SuperTrend, ATR stop, WMA, HMA, stochastic, ADX. A strategy's page
  says where its rules stand now (long, short or flat).
- Script alerts: a private webhook address turns an OpenMarket or TradingView alert into a buy, sell or close signal on the
  Signals page and in the bell. A signal opens a ticket; it never places an order.
- Leveraged stock perps: an account can be reset onto perp exchange rules modelled on PopDEX: 0.032% taker fee, cross
  margin, leverage caps, hourly funding and liquidation on the server. Figures that could not be read from PopDEX itself
  are marked as estimates in the app. Other accounts keep their rules.
- Codex CLI as an AI provider, signed in on the server and for admins only. Foretrade uses it as a model: its shell, file
  and web tools are off, and it gets none of Foretrade's secrets.
- Web and admin in a real browser: text typed before a session expired comes back, an outage no longer signs people out,
  a failed reset or delete says so in its dialog, daily bars carry the right date west of UTC, and small text meets AA contrast.
- Encrypted settings: `SECRET_KEY` rotates without re-entering every key (`SECRET_KEY_PREVIOUS`).
