# Roadmap

Open work, most urgent first. Move an item to Done when it is merged with tests. Items marked *needs you* wait on the
owner.

## Next

The goal: a partner for trading US and Asian stock perps with leverage, on PopDEX or Binance, from a phone. It plans with
you, watches the position, speaks up, and reviews afterwards. It never places a real order.

Being built, each on its own:

- Real positions, read-only: a PopDEX account by its public address, positions typed in by hand, fills from a CSV file.
- Rules you set for yourself (risk per trade, daily loss, cool-down), with the position size worked out from the stop.
- Conviction ideas: good businesses at a low price for their earnings, under pressure for a reason that looks temporary,
  with the case against each.
- Hold planner: how often a hold at a given leverage would have been liquidated, and the collateral that prevents it.
- Exits in the paper account: trailing stops, selling in parts, staged entries.
- A journal with an honest review of habits. Bar replay to practise on past charts.
- An event calendar (earnings, central banks), phone push and Telegram, a Today page, watchlists.
- What an order would cost on the real order book, and a board of all stock perps.
- Backtests with leverage, funding and liquidation. Drawings and draggable levels on the chart.
- Binance's stock perps as a second venue. (Its futures API refuses some server locations.)

Then: every feature as a tool of the agent chat, a watch on open positions that speaks up, and a full review of the
money maths, the security and the phone screens.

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
  says where its rules stand now (long, short or flat), and one button tells you when that changes: in the bell, by email
  or by Lark.
- Script alerts: a private webhook address turns an OpenMarket or TradingView alert into a buy, sell or close signal on the
  Signals page and in the bell. A signal opens a ticket; it never places an order.
- Leveraged stock perps: an account can be reset onto perp exchange rules modelled on PopDEX: 0.032% taker fee, cross
  margin, its published leverage caps and margin tiers, hourly funding and liquidation on the server. What is still an
  estimate (symbols PopDEX doesn't list) is marked in the app. The 32 stocks, ETFs and indices only PopDEX lists
  are instruments too, priced from its public market data. Other accounts keep their rules.
- Codex CLI as an AI provider, signed in on the server and for admins only. Foretrade uses it as a model: its shell, file
  and web tools are off, and it gets none of Foretrade's secrets.
- Web and admin in a real browser: text typed before a session expired comes back, an outage no longer signs people out,
  a failed reset or delete says so in its dialog, daily bars carry the right date west of UTC, and small text meets AA contrast.
- Audit leftovers: an autopilot's fill and its books commit together, so a crash can't enter twice, and it no longer trades
  against a position you hold the other way. An order sent again after a lost answer fills once. A forecast only you can
  resolve can't be archived with a stake on it. Portfolio volatility counts a stock's trading days, not the calendar's.
  A chat answer that hits the length limit says so.
- Notifications on the phone: Web Push to installed or open browsers and the user's own Telegram bot, with topics per
  channel, digests and quiet hours that only urgent items get through. Foretrade installs on a home screen.
- Encrypted settings: `SECRET_KEY` rotates without re-entering every key (`SECRET_KEY_PREVIOUS`).
