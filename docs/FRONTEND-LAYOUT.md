# Frontend layout & design system (`web`)

Vite + React 19 + TypeScript (strict) + Tailwind v4 (`@tailwindcss/vite`) + react-router 7 (`react-router`
package, data-less `<BrowserRouter>`), `lightweight-charts` v5, `react-markdown` + `remark-gfm`.
Node 24 (`.node-version` pins 24.22.2).
API base: `import.meta.env.VITE_API_URL` (dev default `http://localhost:8080`; the Docker image builds with `/`, since
the Go server serves the app and the API on one origin).
HTTP contract: [API-CONTRACT.md](API-CONTRACT.md).

## Product framing
"Foretrade" — one workspace with an AI **Agent** (research chat that ends in a confirmable trade card),
a **Trade** terminal with **Copilot** (Ask Long / Ask Short → plan card → pre-filled paper ticket), a
**Forecast desk** (rough idea → AI-drafted question → probability estimates from three specialist
agents + aggregator), a **Strategy studio** (one sentence → rule spec → backtest, plus a "Top strategies"
leaderboard), **AI portfolios** (one sentence → weighted basket + actual-window backtest → Invest), and a paper
**Account**. The web app's copy never names other products or AI vendors/models: it says "AI".
Persistent trust cues: a "PAPER TRADING" badge in the top bar and a small "Simulated · not financial advice"
line on every AI card.

The forecast specialists are personas on one configured model, not separate models. Describe the output as
probability estimates. They are scored (`api/internal/forecast/track.go`, `TrackRecord.tsx`): a binary question with
a price rule resolves itself from Binance daily closes, any other completed forecast when its owner marks what
happened, and the Track record card reads the Brier score with its 90% range, the volatility-only formula beside it
and a reliability chart. The card shows a score only when the server's `claim` is `ahead` (50 or more questions, better
over the whole 90% range); otherwise it says how far the record has come. The record measures calibration; it does
not adjust any probability.

## Visual direction
Editorial-fintech: warm paper light theme by default (dark theme toggle), serif display headlines, mono
uppercase micro-labels with letter-spacing (`CREDIT BALANCE · DAILY`), tabular numbers, generous whitespace,
cards with 1px borders and soft radius, one gold accent, green/red only for gains/losses (always paired with ▲/▼).

Tokens (CSS variables on `:root` / `[data-theme="dark"]`, exposed to Tailwind via `@theme inline`):

| token | light | dark | use |
|---|---|---|---|
| `--bg` | `#F7F5F0` | `#0B0D12` | page |
| `--surface` | `#FFFFFF` | `#12151C` | cards |
| `--surface-2` | `#F1EEE6` | `#181C25` | inset, hover, table header |
| `--border` | `#E6E1D6` | `#252A35` | hairlines |
| `--text` | `#14161B` | `#ECEDEF` | primary text |
| `--muted` | `#62666F` | `#8B91A0` | secondary text |
| `--ink` | `#0F1B2D` | `#ECEDEF` | primary button bg / hero card bg |
| `--ink-fg` | `#FFFFFF` | `#0B0D12` | text on ink |
| `--accent` | `#C8962E` | `#E0B252` | gold accent fills |
| `--accent-ink` | `#8A6516` | `#E0B252` | gold text, links, focus ring (AA on light surfaces) |
| `--accent-soft` | `#F6ECD6` | `#2A2414` | accent backgrounds |
| `--up` | `#166534` | `#22C55E` | gains |
| `--down` | `#B91C1C` | `#F87171` | losses |

Tailwind utility names: `bg-bg bg-surface bg-surface-2 border-border text-text text-muted bg-ink text-ink-fg
text-accent bg-accent-soft text-up text-down`. Fonts (self-hosted: `src/fonts.css`, from the
`@fontsource-variable/*` packages; no page loads anything from a font host): `font-display` =
"Newsreader" (headlines, big numbers on hero cards), `font-sans` = "Inter" (UI), `font-mono` =
"JetBrains Mono" (micro-labels, tickers, prices; use `tabular-nums`). Theme is stored in localStorage
(try/catch) and applied as `data-theme` on `<html>`; default follows `prefers-color-scheme`.

## App shell
- **The map of the app is one array**, `src/components/layout/nav.ts`: every area once, in the groups Start, Trade, Research,
  Automate and Me, with its label, page title and icon. The rail, the phone's bottom bar, its "More" sheet and the page titles
  are all drawn from it. A new page is one line there and one route in `App.tsx`; pages that are being built stand there as
  comments. The area with the longest matching path is the current one (`/account/rules` is My rules, `/account` is Account).
- From 768 px a left rail (76 px, labels under icons, grouped, active item highlighted), the logo mark at its top (three gold
  candlesticks in a gold-bordered navy square, the favicon's mark; "FORETRADE" under it on wide screens). The top bar reads
  "Foretrade / <page title>"; `document.title` is "<page title> · Foretrade".
- Below 768 px a bottom bar of four tabs (`TABS`) and **More**: a native modal `<dialog>` with every page, grouped, so nothing is
  more than two taps away; its tab is highlighted while a page that has no tab of its own is open. The bar is 56 px + 1 px
  border: the trade page's order bar and the toasts stand on that height. The agent chat is one tap away on every page, at
  the left of the top bar.
- **Home is Today.** Opening the bare address signed out leads to `/today` after signing in, and so do the logo and the
  app on a phone's home screen (`start_url`). `/` stays the agent chat: links, bookmarks and "Ask the agent" everywhere
  open it, and a session that ends there comes back to it, with the text that was being written.
- A page about real money (`money: 'real'`: `/live`) shows `REAL` in the top bar and neither the paper badge nor the paper
  balance; one about both (`money: 'both'`: `/today`, `/journal`, `/account/rules`) shows none of them and labels every figure itself.
- Top bar (56 px): page title slot (left), then right side: `PAPER TRADING` badge, paper equity pill
  (`$100,000.00` + ▲/▼ total P&L %, links to /account), credits pill (`● 482 cr`, tooltip "Daily AI credits,
  resets 00:00 UTC"), theme toggle, user menu (name/email, Log out).
- Content area scrolls; pages set their own max-width.
- Toasts: a minimal `toast(msg, kind)` provider for success/error.
- The top bar's **notifications bell**
  (`NotificationsBell.tsx`, desktop and mobile) polls `GET /api/notifications` every 30 s and on focus, swallows errors
  (no badge, no toast), badge = unread (99+); its dropdown lists 20 items (kind icon, title, body, time, link; an
  `alert` item adds "Ask the agent"), POSTs `/seen` on open and links "All automations →".
  `/?bell=open` opens it (where a digest on the phone leads).
- **Installable** (`public/manifest.json`, icons drawn from the logo). `public/sw.js` shows pushes, opens what they point to
  in the window that is there, and has an offline page; it stores nothing. It is registered only once this browser takes
  notifications or runs from the home screen (`src/lib/push.ts`, `usePush.ts`). `theme-color` follows the theme in use.
- **Fresh numbers** (`src/components/layout/freshness.tsx`). Polls rest while the app is hidden and read at once on return.
  A strip under the top bar says "Prices are 3 h old. Reading new ones…" whenever the last prices are over 45 s old. After
  half an hour away the page starts over, except a conversation, an open dialog or a page with something typed on it. A pull
  down from the top does the same by hand. A live chart price that has been silent for 30 s gives way to the polled one.

## Phones
The owner mostly uses a phone, so each page is made for 360 px first.
- **Tables become cards.** `phone-cards` on a `<table>` shows each row as a two-column card below 768 px; a cell names itself
  with `data-label`, and takes the whole line with `max-md:col-span-2`. The header row stays only where it sorts. Open
  positions have their own card (`pages/trade/PositionCards.tsx`, chosen by `usePhone()`): result first, distance to the
  liquidation, stop and target, and Close, which asks once more.
- No text under 12 px (`index.css` lifts the smaller sizes), no field under 16 px (iOS zooms into it), no control under 40 px
  (`tap` gives a small one a larger target), and no number cut off.
- `dialog-foot` on the buttons of a dialog that can be taller than the screen keeps them in sight.
- **`e2e/phone.spec.ts` measures all this** with `e2e/phone-measures.ts` on every page of `nav.ts` and every route of
  `App.tsx`, light at 375 px and dark at 360 px, and in the dialogs named there. A new page is covered without a line; a new
  route with a parameter needs an example address there, and the test says so.

## Shared code
```
src/main.tsx, src/App.tsx            routes (below), providers, auth guard (redirect to /login)
src/index.css                        tailwind import, tokens, base styles, .card/.label helpers
src/lib/types.ts                     ALL contract types (User, Credits, Asset, Candle, Analysis, PriceOutlook, Position,
                                     Portfolio, Trade, Card, ChatMessage, Plan, ForecastDraft, Forecast, ForecastSummary,
                                     StrategySpec, Strategy, StrategySummary, Metrics, Point, AIPortfolio, …)
src/lib/api.ts                       ApiError {status, code, message}; one typed function per endpoint, e.g.
                                     api.login, api.logout, api.me, api.assets, api.candles, api.analysis, api.portfolio,
                                     api.trades, api.placeOrder, api.closePosition, api.resetPortfolio, api.chats, api.chat,
                                     api.deleteChat, api.copilotPlan, api.draftForecast, api.createForecast, api.forecasts,
                                     api.forecast, api.deleteForecast, api.generateStrategy, api.backtest, api.strategies,
                                     api.strategy, api.deleteStrategy, api.buildPortfolio, api.aiPortfolios, api.aiPortfolio,
                                     api.investPortfolio;
                                     streamChat(body, onEvent: (ev: ChatStreamEvent) => void, signal?) — fetch POST +
                                     ReadableStream SSE parser (handles chunk boundaries); ChatStreamEvent is a
                                     discriminated union {event:'chat'|'tool_call'|'tool_result'|'delta'|'card'|'done'|'error', data}
                                     401 anywhere → AuthProvider sends the user to /login.
src/lib/exits.ts                     position exits and grouped orders: exitsApi (partial close, exits, pairs, staged entries), the
                                     exits form's reading of what is typed (readExits), a position's ladder (rungsOf). Shown by
                                     pages/trade/: PositionExits (row, partial close), ExitsFields (the form, useTicketExits),
                                     LimitTerms (expiry, second price), StagedEntry (the ticket's "Steps")
src/lib/format.ts                    fmtUsd(n, opts?), fmtPrice(n) (precision by magnitude: ≥1000 → 2dp with commas, ≥1 → 2–4dp,
                                     <1 → 4–6 significant), fmtPct(n, {sign}), fmtCompact(n), fmtProb(p) ("62%"), timeAgo(iso),
                                     fmtDate(iso)
src/lib/auth.tsx                     AuthProvider/useAuth(): { user, credits, setCredits, refresh, login, logout }
src/lib/portfolio.tsx                PortfolioProvider/usePortfolio(): { portfolio, refresh, readAt, misses } (polls 30 s; PortfolioNotice says when it fails)
src/lib/assets.tsx                   AssetsProvider/useAssets(): { assets, bySymbol } (polls /api/market/assets every 10 s);
                                     readAt = when the newest prices came
src/lib/theme.tsx                    ThemeProvider/useTheme()
src/lib/useQuery.ts                  the address's filters; two quick picks both stay
src/lib/useArrive.ts                 stays with a linked section (/account#notifications) while the page above it loads
src/lib/usePhone.ts                  usePhone() (below 768 px), useMedia(query): for a layout that is another structure, not a style
src/components/ui/Button.tsx         variants: primary (ink), secondary (outline), ghost, accent (gold), danger; sizes sm/md/lg; loading
src/components/ui/Card.tsx           Card, CardHeader (title + optional mono label + actions)
src/components/ui/Badge.tsx          Badge (neutral/accent/up/down/outline)
src/components/ui/Tabs.tsx           segmented Tabs<T extends string>({value, onChange, items})
src/components/ui/Input.tsx          Input, Textarea (auto-grow), Select, Label (mono micro-label)
src/components/ui/Spinner.tsx        Spinner, Skeleton
src/components/ui/EmptyState.tsx
src/components/ui/Fields.tsx         Slider, NumberField, Choice, Chip, SymbolField: 44 px controls of the pages that answer while you type
src/components/ui/Stat.tsx           Stat({label, value, sub, tone})
src/components/ui/PriceChange.tsx    ▲ 2.31% / ▼ 1.02% coloured
src/components/ui/ProbabilityBars.tsx  horizontal outcome bars: label · bar · % (highlight top outcome in accent);
                                     props {items: {label, p}[], compact?}
src/components/ui/Sparkline.tsx      tiny SVG line, coloured by first→last
src/components/ui/LineChart.tsx      lightweight-charts wrapper: series [{name, points: Point[], color?}], theme-aware, resizes
src/components/ui/AssetIcon.tsx      bundled logo per symbol from src/assets/{coins,stocks} (provenance in each LICENSE.md),
                                     else a monogram from the name
src/components/ui/Disclaimer.tsx     "Simulated · not financial advice"
src/components/ui/Markdown.tsx       react-markdown + remark-gfm with styled tables/lists/code
src/components/layout/AppShell.tsx   rail + top bar + <Outlet/>; PageHeader({title, subtitle, actions}) export
src/components/layout/nav.ts         the map of the app: every page, its group, label, title and icon
src/components/toast.tsx             ToastProvider/useToast()
src/pages/LoginPage.tsx              split layout: left editorial hero ("Trade with an AI desk." + three feature bullets),
                                     right login card (email, password, Sign in); errors inline
```

## Routes
| route | component (file) |
|---|---|
| `/login` | `LoginPage` (`src/pages/LoginPage.tsx`) |
| `/today` (what needs the user now, the last 24 hours, what is coming, ideas, the watchlists; each card in `cards.tsx` reads its own section; its client and types are `src/lib/today.ts`, its mock `e2e/mock-today.ts`. The watchlists: `WatchCard.tsx`, and in `watching.tsx` the provider, the dialog and the star, which the trade page's header and market picker mount too; client `src/lib/watch.ts`, mock `e2e/mock-watch.ts`) | `TodayPage` (`src/pages/today/TodayPage.tsx`) |
| `/`, `/chat/:chatId` | `AgentPage` (`src/pages/agent/AgentPage.tsx`) |
| `/trade` → redirect `/trade/BTC`, `/trade/:symbol` (`?side=buy` or `sell` opens the manual ticket on that side; `from=hold&size=&lev=&stop=&take=&limit=` fills it from a holding plan) | `TradePage` (`src/pages/trade/TradePage.tsx`) |
| `/account` | `AccountPage` (`src/pages/account/AccountPage.tsx`) |
| `/account/rules` (the user's own trading rules, a position sizer, the rules past trades went by) | `RulesPage` (`src/pages/plan/RulesPage.tsx`) |
| `/forecasts`, `/forecasts/new`, `/forecasts/:id` | `ForecastsPage`, `NewForecastPage`, `ForecastDetailPage` (`src/pages/forecasts/*.tsx`) |
| `/strategies`, `/strategies/:id` | `StrategiesPage`, `StrategyDetailPage` (`src/pages/strategies/*.tsx`) |
| `/portfolios`, `/portfolios/:id` | `PortfoliosPage`, `PortfolioDetailPage` (`src/pages/portfolios/*.tsx`) |
| `/automations` (`?symbol=SOL` preselects; `?create=drawdown&symbol=SOL` opens the Drawdown form) | `AutomationsPage` (`src/pages/automations/AutomationsPage.tsx`) |
| `/journal` (`?tab=patterns` or `reviews`, `?account=real`), `/journal/trades/:id` | `JournalPage`, `JournalTradePage` (`src/pages/journal/*.tsx`) |
| `/live` ("My trades": real positions, the closest to liquidation first; its client and types are `src/lib/live.ts`, its mock `e2e/mock-live.ts`; `KeyForm.tsx` takes a Binance or Bitget key that can only read, mock `e2e/mock-exchange-keys.ts`) | `LivePage` (`src/pages/live/LivePage.tsx`) |
| `/screener` (`?filter=&market=&q=&sort=`) | `ScreenerPage` (`src/pages/screener/ScreenerPage.tsx`) |
| `/ideas/reasons` (`?show=closed`), `/ideas/reasons/:id` (my reasons: the list, one then and now) | `ReasonsPage`, `ReasonPage` (`src/pages/ideas/reasons/*.tsx`) |
| `/ideas` (`?show=&region=&sector=&q=&sort=&perp=`), `/ideas/:symbol` (conviction ideas: the ranked list, one company in full) | `IdeasPage`, `IdeaPage` (`src/pages/ideas/*.tsx`) |
| `/news` (the market wire and brief, by region) | `NewsPage` (`src/pages/news/NewsPage.tsx`) |
| `/signals` (the shared signals board, a momentum screen: its exits and track record; `?tab=alerts` shows the user's script alerts, `ScriptAlerts.tsx`) | `SignalsPage` (`src/pages/signals/SignalsPage.tsx`) |
| `/calendar` (`?show=mine\|earnings\|macro\|holidays&from=`, defaults left out) | `CalendarPage` (`src/pages/calendar/CalendarPage.tsx`) |
| `/board` (`?q=&region=us\|asia&venue=popdex\|binance-futures&open=1&mine=1&sort=&order=high\|low`, defaults left out) | `BoardPage` (`src/pages/board/BoardPage.tsx`) |
| `/hold` (`?symbol=&side=&days=&money=&lev=&times=&mode=&target=&wrong=&steps=&down=`, defaults left out) | `HoldPage` (`src/pages/hold/HoldPage.tsx`) |
| `/risk` (`?book=&chips=&stocks=&coins=&other=&symbol=&side=&size=&lev=`, defaults left out) | `RiskPage` (`src/pages/risk/RiskPage.tsx`) |
| `/practice`, `/practice/:id` | `PracticePage` (`src/pages/practice/PracticePage.tsx`) |
| `/strategies/arena/:id` (one AI backtest arena run) | `ArenaRunPage` (`src/pages/arena/ArenaRunPage.tsx`) |

Each area keeps its files in its own `src/pages/<area>/` folder and imports the shared code above.

The journal's client, types and words are in `src/lib/journal.ts`, its test data (used by the unit tests and the mock)
in `src/test/journal.ts`. "How sure are you?" is `src/lib/sure.ts`: asked by `pages/trade/HowSure.tsx` on the ticket and answered by
`pages/journal/HowSure.tsx` on a trade's page and in Patterns. A Paper / Real switch is always there; what only real accounts need said (how far a history goes, what the
figures leave out) is in `Real.tsx`. `Exit.tsx` is "Was it the stock or the leverage?": the card on a closed trade's page and the
panel on the Patterns tab; its test data is in `src/test/exits.ts`. `JournalPrompt` is mounted next to the shell in `App.tsx`: it asks three questions after a
trade closes, on whatever page the user is, and shows nothing when the journal can't be reached.
After AI calls, pages call `setCredits(res.credits)`; after orders, `usePortfolio().refresh()`.

## Page specs (summary)
- **Agent** — Empty state: serif headline "Which market is on your mind?", composer (textarea, ⌘/Ctrl+Enter
  to send; Answer mode and Answer lens selects, Lens: Auto / Investor / Trader, kept in localStorage and sent as
  `mode` and `lens` with every message), prompt chips by tab (Trending / Crypto / Macro / Trade ideas). Left panel: chat history list +
  New chat. Conversation: user bubbles right, assistant markdown left; live tool-call chips ("Analyzing BTC (4h)" →
  ✓ summary); cards rendered inline (`trade_proposal` with Confirm (paper) → api.placeOrder source "agent" and
  Edit amount; `price_outlook` with ProbabilityBars + p5/p50/p95). Stop button aborts the stream.
  `ActionCards.tsx`: `forecast_draft` (Run the desk · 5 cr → running, polled every 3 s → headline + Open
  report; Open Forecast desk carries the draft) and `build_action` (Build portfolio / Generate & backtest · 2 cr →
  result inline with Open & invest / Open in Studio); trade cards show the desk's stance badge (agrees / leans against
  / split); the sources header names the provenance (market wire / live search / both); a Portfolio prompt tab and a
  "Market now" movers row on the empty state (`src/pages/agent/Welcome.tsx`).
  `DeskCards.tsx`: the cards about the user's own desk (`hold_plan`, `exits`, `close`, `watch`, `rule`, `journal_note`), each
  labelled paper or real where it concerns a position or a trade. `lib/deskCards.ts` holds their types and what each button
  sends, with the checks that refuse a card made for something that has changed since. The "My desk" prompt tab asks for them.
- **Trade** — Asset header (icon, name, price, 24h change/high/low/volume), interval tabs, candlestick chart
  (lightweight-charts; crypto live last candle from Binance WS `wss://data-stream.binance.vision/ws/<pair>@kline_<iv>`,
  graceful if blocked; stock/index candles use abortable visible 30s API polling, with at most one flight). Header/order
  price is the venue mark, distinct from a candle close. Stock/index groups show Perp and known US session or unknown;
  unavailable range bounds render unavailable using range24hSource. Market list includes the full 277 configured assets. Quote-feed stocks (venue `yahoo`; rows in `src/pages/strategies/quoteFeeds.ts`, spread into `SYMBOLS` after the perps) show a Quote feed badge, their listing's session, "vs prev. close" and Session high/low/volume, and on the header and ticket a note that fills use the last close outside the listing's hours, plus the Yahoo FX rate for a non-USD listing; HSDT groups under US, the ADRs and local listings under Asia. Right panel tabs **Copilot** (style Scalp/Day/Swing, Ask Long / Ask
  Short / Auto → plan card: direction, entry/SL/TP, R:R, confidence meter, rationale bullets, invalidation,
  price-outlook ProbabilityBars → "Use plan" pre-fills the ticket) and **Manual** (buy/sell, USD amount with
  25/50/100% of buying power, optional SL/TP, Confirm (paper)). Bottom: Positions (close button) / Trade history.
  **On the chart** (`src/pages/trade/chart/`, client `src/lib/chartnotes.ts`): `CandleChart` draws the bars and takes `tools`
  and `events` as optional props; without `tools` it only shows. `ChartLayer.tsx` lays HTML over the canvas and puts it back on
  its prices after every redraw (`view.ts`, which also paints the drawings): the stop, target, alerts, limit orders and the
  ticket's own levels as labels (`levels.ts`: what each is, what it costs, why it can't go there). A mouse drags the label; a
  finger taps it, then uses a 44 px handle; the level moves after one question. The ticket's levels change at once. A tap on
  the chart offers what can go at that price; the Levels panel does the same for a typed one. Drawings are kept by the API
  per symbol. Indicators (`indicators.ts`, the Go formulas) and hidden levels are kept on the device per account (`prefs.ts`).
  Where Binance's stock perps are on (`GET /api/market/venues`), a stock two exchanges price gets a switch between them in
  the header (`VenueSwitch.tsx`, helpers in `src/lib/binance.ts`): `/trade/NVDA` and `/trade/NVDA@BINANCE` are two
  instruments with their own position. Where Binance turns the server away the header says so in one line.
- **Automations** — create form (asset, rises above / falls below, price with its % from live, Notify me / Buy /
  Sell with amount and optional SL/TP, note), Active / History tabs, each alert a node graph Trigger → Action → status
  chip (Active / Fired … → Filled / Failed: … / Cancelled), Cancel on active ones; empty state chips prefill the form
  from live prices. The agent's `price_alert` card (`AlertCard.tsx`) sets one with `source: "agent"`; the Trade
  ticket's Limit mode places buy/sell alerts (`source: "ticket"`) listed under it as **Open orders** with Cancel.
  A **Drawdown** trigger tab (% below the all-time high from `GET /api/alerts/ath`: the high, its date, source
  label and current drawdown, the threshold; Notify me / Notify + sell 1–100% of the paper long) reviewed once in a
  confirmation that warns when the price is already past it; rows show the high, threshold, current drawdown, source
  and outcome. The trade page header links "Set drawdown alert"; the agent's `set_drawdown_alert` card is the same
  `price_alert` card with `trigger: "drawdown"`.
- **Stock perps** — `GET /api/board` (client, sorting and filters in `src/lib/board.ts`; mock `e2e/mock-board.ts`): a table
  from 1280 px, cards below it; a row opens its trade page. An unknown number is a dash that says why. The market ticket's
  `OrderCost.tsx` (`GET /api/market/order-cost`, `src/lib/orderCost.ts`) prices the size on the exchange's real order book
  and says the paper fill doesn't use it.
- **Holding planner** — `GET /api/hold/plan` (client `src/lib/hold.ts`): the answer in a sentence, the curve of past holds
  liquidated against effective leverage (`SurvivalChart.tsx`), the inputs (all in the URL, sent 350 ms after the last
  change), the same idea put on in five or six ways, what it took to last and what the time costs. "Use this plan on
  paper" opens the ticket filled in (`ticket.ts`). `HoldCheck.tsx` (`<HoldCheck symbol side leverage days size>`) is the
  one-line version, in the trade ticket once a leveraged order has a size and for any other page to mount.
- **Risk** — `GET /api/risk` and `/api/risk/what-if` (client `src/lib/risk.ts`, wording `src/pages/risk/words.ts`, mock
  `e2e/mock-risk.ts`): one account at a time, paper or real, never added up. The answer in two sentences, the worst past days,
  weeks and closures as bars that open into what moved (`PastDays.tsx`), each position's share of the size beside its share of
  the risk, the one half-close that changes the worst day most, what had too little history. `WhatIf.tsx` moves a group by
  slider and adds a trade, sent 350 ms after the last change; nothing is ordered there. The trade ticket links to it with the
  order filled in, and then the question stands above the answer on a phone. An unknown is always written "Unknown".
- **What changed on the exchanges** (contract section of that name; client and words in `src/lib/exchanges.ts`, mock
  `e2e/mock-exchanges.ts`) — `ExchangeChanges.tsx`, the last part of `/calendar`; notices and Today link to
  `/calendar#exchanges`. `termsOf` is the date next to every leverage cap: use it wherever terms are shown.
- **Event calendar** (contract "Event calendar"; types, client, days and wording in `src/lib/calendar.ts`; mock
  `e2e/mock-calendar.ts`, whose recorded events start on 2027-01-04, so a test sets the clock) — two weeks at a time from a
  Monday: an agenda by the reader's own day below 1024 px (`EventRow.tsx`), a Monday-to-Sunday grid from there
  (`WeekGrid.tsx`). A report nobody has a date for is named above it, with "Add date" (`DateDialog.tsx`); an estimate always
  shows its window and stands on the day of it closest to the likeliest one. An event opens into `EventDetails.tsx`: past
  moves with their number, how far away the liquidation is, the source. One switch turns reminders on. Schedules that end
  are named at the foot. The page is not in the navigation of `AppShell.tsx` yet. `UpcomingEvents.tsx` has two parts for
  other pages: `<UpcomingEvents symbols? days? limit?>`, a short list (without `symbols`: what the user holds or watches) and
  `<EventNotice symbol>`, one line on the trade page when a report or a major release is within 7 days, or when the
  user holds the symbol and its date is unknown.
- **Asia screener** — `GET /api/screener/asia` as a mungbeans.io-style table: filter tabs All / Below / Deep value /
  Distressed / Approaching / Oversold with counts, a market select, debounced search and sortable column headers, all in
  the URL; columns stock, market · index, local price + USD (FX pair in the tooltip), % vs 200WMA, direction ↓/↑, RSI 14w,
  drawdown from the ATH with its week, updated (Pending / No data feed / Stale badges). "Load more" follows `nextCursor`.
  A row with `tradableSymbol` offers **Set drawdown alert** (`/automations?create=drawdown&symbol=X`) and **Trade**
  ("via ADR" when through the US listing); others **View**, which opens the agent with an analysis prompt of the row's
  measured facts. Footer: not-financial-advice note, data as-of, last/next run, price and FX sources, each index list's
  source and as-of. On phones each row is a card: ticker and market, price, distance from the average, direction.
- **Practice** (contract "Practice"; client and types in `src/lib/practice.ts`, the ticket's sums in `src/lib/practiceQuote.ts`)
  — `Start` picks a hidden stretch of the past and shows the record so far, `Play` is a round (Next, Buy, Sell, Close in a row
  that stays at the bottom; space, B, S, C), `Score` a finished one. The API sends only the bars the user has come to:
  never ask it for more. `PracticeChart` puts bars a "day" apart because a round has no dates; it draws the Trade chart's
  indicators with the user's own settings. The top bar says PRACTICE instead of PAPER (`money: 'practice'` in `nav.ts`)
- **Conviction ideas** (contract "Conviction ideas"; types, client and formatters in `src/lib/value.ts`) — a ranked list with
  views Ideas / Do not fit / Not enough data / All / Saved, filters in the URL (folded away on phones), and for each company
  three separate answers (Good business, Cheap, Under pressure: Yes / Partly / No / Unknown with the checks passed), its P/E
  against its own usual one, and its warnings. Under it: "Has this worked?" (`Proof.tsx`, loads itself: real picks and the
  test on the past in two tabs, each period against the rest of the list and the home indexes with its 90% range, the server's
  wording of what may be claimed, the test's biases beside its result, and the verdicts' score; mock numbers in
  `e2e/fixtures/value-proof.ts` are invented) and how the list is made. A company's page (`IdeaPage.tsx`) has every check with its numbers;
  "Is it cheap for a good reason?" (the trap check, with what could not be measured under "Look these up yourself");
  "Why is it down?" (`WhyDown.tsx`: the 3-credit AI note, polled every 4 s while it is written, cited, and its thesis
  tracked in one tap as a weekly scheduled review); "Holding it with leverage" (said once, with the stock's own dips, and
  `HoldCheck`); P/E and price history; reports; every number with its date and source.
  `<Fundamentals symbol>` (`Fundamentals.tsx`) is the same company in one card for the trade page: it loads itself and shows
  nothing for a coin, fund or index. The page is not in the navigation of `AppShell.tsx` yet.
- **My reasons** (contract "My reasons"; types and client in `src/lib/reasons.ts`, mock `e2e/mock-reasons.ts`) — the second tab of
  Ideas. The list says the state first (Broken / Weakening / Can't tell / Still true), then why; closed ones are a record with how
  often the reason was right. A reason's page sets each figure then beside now, says how each "I'm wrong if" stands, and has
  "I looked at it", the AI's words about the change (1 credit) and Close. `<SaveReason symbol side? origin />`
  (`src/pages/ideas/reasons/SaveReason.tsx`) is the button with its dialog: on an idea's page, on real position cards, under Manage in the paper
  positions table and, without a symbol, on the list. A reason from a position carries the Paper or Real badge.
- **Account** — in this order: equity hero, open positions and predictions, performance, health, plans, fills, and the settings
  forms last (the header's Settings link jumps to them). Replayed performance and P&L by source, open cash-asset positions,
  prediction positions/stakes, active and recent copy plans, every simulated fill and confirmed Reset portfolio.
  Account revisions refresh fill history without redundant close/reset reloads; copy fills and Stop remain visible.
  **Portfolio health** (`src/pages/account/PortfolioHealth.tsx`) below the positions reads the free,
  caller-owned `GET /api/portfolio/review` on account revisions and every 60 seconds while visible. Loading,
  refreshing, retained stale facts, error/Retry and recovery are explicit; request generations, aborts and revision/
  request-time ordering reject older results. Concentration remains useful for one holding; prediction-only books
  retain stake facts and agent access. Known gross/net exposure, concentration and stop facts remain visible when
  whole-book beta/volatility/VaR/stress is unavailable, with server coverage, missing support and actual shared-day
  counts. Labels distinguish requested daily returns from observed samples, the limited BTC reference, current-book
  hypothetical worst day from observed account drawdown, and outcome stakes excluded from daily asset risk.
  Supplied directional groups and raw pair correlations never imply independence from missing measurements.
  Stop labels expose valid/dormant/crossed/missing/unknown status and covered-only distance before fees/slippage.
  "Review with the agent" sends the existing plain router prompt; the server reads fresh `review_portfolio` facts,
  separating measurements from interpretation and offering at most one warranted action with ordinary confirmation.
  AI portfolio detail adds private **Overlap with what you hold** near allocation, with caller gross weights,
  basket weights, direction, supported pair correlations and coverage/revision/request time. Revisions, investment
  success/partial failure and visible 60-second polling refresh it; Account outages preserve saved static allocation/
  backtest and detail error/Retry while withholding unqualified overlap. Caller facts stay response-local.
  **Notifications** (`NotificationSettings.tsx`): this device (`PushSettings.tsx`: turn on, what stands in the way, the
  iPhone's Home Screen steps, the devices with Test and Remove), Telegram in three steps (`TelegramSettings.tsx`), email,
  Lark; under each channel that is on, what it sends, and quiet hours for all of them (`DeliverySettings.tsx`); how
  the channel is doing, what a test came to and the daily "still running" switch (`DeliveryHealth.tsx`).
  `/account#notifications` opens there.
  **Position watch** (`src/pages/watch/`, client and limits in `src/lib/positionWatch.ts`, mock `e2e/mock-position-watch.ts`):
  `WatchCard.tsx`, above the notifications (`/account#position-watch`), sets which checks speak up and when. `WatchChip.tsx` says
  how the watch sees one position, with what is true of it now and "Quiet for", on My trades' cards and under the paper
  positions on Account (`PositionsTable`'s `under`); both read `usePositionWatch.ts`. What it can't tell is said, never shown as fine.
  **Security** (`src/pages/account/Security.tsx`), below the notification settings: current/new/confirm password with
  inline errors and a show/hide button each, and "Sign out other sessions" behind a confirm dialog. A wrong current
  password is a 400 on its field, never a sign-out. For a `managed` account the card says the server's environment
  sets the password instead of showing the form; signing out other sessions still works. Below them **Access tokens**
  (`AccessTokens.tsx`, client and wording in `src/lib/tokens.ts`): the tokens a terminal assistant uses at `/mcp` (docs/CODEX.md),
  with name, scope, end and last use, removed after a yes; a new one is shown once, beside the address to connect to.
  A password change ends them all, so the list is read again.
- **My rules** (`src/pages/plan/`, client and wording in `src/lib/plan.ts`) — `/account/rules`, reached from a card on
  Account (`RulesCard.tsx`) and the ticket's Risk block. Where the paper account stands today, what the real accounts
  break (`RealRules.tsx`, "Real money": it only tells, it holds nothing back), then the twelve rules
  (`RulesForm.tsx`): Off / Remind me / Stop me with one number each, all off until the user turns one on, one time zone
  for the day. A change says whether it counts now or from tomorrow before it is saved, and a waiting one keeps the old
  value in sight. **How big?** (`Sizer.tsx`) sizes from equity, stop and risk for the paper account, or for another
  account from typed numbers, marked "Calculation only" with no way to order. **Rules you went past** lists the ticked
  reminders with their result.
  The trade ticket mounts `RiskBlock.tsx` above its confirm button: today against the daily limit (only while one is
  set), a risk % that fills in the amount from the stop (never over an amount the user typed), stop ideas when there is
  none, and `RuleCheck.tsx`, which holds the order to the rules. Blocked disables Confirm; a reminder needs a tick, tied
  to that exact order, and goes along as `accept`; a check that fails leaves the order to the server, which decides
  either way. The agent's trade card shows the same check once a rule has refused its order.
- **Forecasts** — dashboard like a research desk: hero "Your forecasts." + counts (In flight / Completed / Total),
  filter chips (status + shape), list rows with question, shape badge, headline probability, status, dates.
  **New**: big serif "Point it at the future.", rough-idea textarea (0/400) → Draft with AI → editable review
  form (shape cards Binary/Ordered/Categorical, question, outcomes list editable/reorderable, resolution criteria,
  resolution date) → Run forecast (5 cr). Example idea cards (Markets / Crypto / Macro / Tech).
  **Detail**: question as serif headline, status (running → animated "Specialists at work" with 3 specialist
  rows; poll every 3 s), final distribution (binary: huge "62%" YES with bar; ordered/categorical: ProbabilityBars),
  summary, specialists side by side with their own bars + reasoning, ensemble vs final, drivers (▲/▼ chips),
  evidence list with stance badges, flags, "What would change our mind", resolution criteria + date, knowledge note.
  `src/pages/forecasts/DeskView.tsx` (numeric hero, RangeStrip, MedianDots), `Scenarios.tsx` (What has to
  happen, input chips, id links), `MeasuredHistory.tsx` (H1, `#measured`); readers and the ported bucket maths in `forecast.ts`.
- **Strategies** — tabs **Studio** (headline "Turn ideas into strategies.", prompt box + symbol/interval selects,
  example prompts, recent "My strategies") and **Top strategies** ("Measured honestly." multi-line cumulative return
  chart of the top 8 + table: rank, name, author, symbol·interval, Ann. return, Total, Sharpe, Max DD, Trades).
  **Detail**: metrics row, equity vs buy-and-hold LineChart, spec rendered as readable rules ("Enter long when
  EMA(20) crosses above EMA(50)…"), editable params (stop/take-profit/position %) with Re-run backtest (free),
  trades table, explanation. Under the chart "Could this be luck?" (`src/pages/strategies/check.tsx`, `src/lib/check.ts`): the verdict
  in one sentence, then random dates on a line, the earlier and later part side by side, the best trades left out, a 5×5 grid of
  nearby settings and doubled costs; asked again for every run shown, and folded inside the leverage card for a leveraged one.
  The scan marks what goes "beyond luck" for that many markets.
- **Portfolios** — prompt ("Describe a portfolio… e.g. 'Layer-1s with less drawdown than BTC'"), example chips;
  result/detail card: name, thesis, prompt as a quote bubble, donut or stacked bar of weights with AssetIcons,
  holdings with rationale, backtest LineChart vs saved BTC/SP500 with 1M/3M/6M tabs (slice client-side only within
  measured history), actual window/count and return / max DD / nullable vol stats; invested generic benchmark fields retain
  the saved choice through top-ups, missing comparisons show unavailable and legacy rows use BTC. Invest (paper) with amount → api.investPortfolio. List of previous portfolios as cards.

## Admin console (`admin`)
The operator console lives in `admin/` of this monorepo: a second SPA on the same Go API and session cookie, for
admins only. In Docker the Go server serves it on `ADMIN_PORT` (8081, published on 127.0.0.1 only) from `ADMIN_DIR`,
while `PORT` (8080) serves this app and answers 404 for `/api/admin/*` and `/auth/*`. Dev: `http://localhost:5174`
(`vite --port 5174 --strictPort`).
HTTP contract: [API-CONTRACT.md → Admin console](API-CONTRACT.md#admin-console-admin-role-required) plus `POST /api/auth/login`,
`POST /api/auth/logout` and `GET /api/me`.

**Stack** = this app's, minus the chart and markdown libraries: Vite + React 19 + TypeScript strict + Tailwind v4 +
react-router 7; Vitest + Testing Library (+ v8 coverage thresholds as in `vite.config.ts` here); Playwright e2e against a
local mock API (this app uses port 4010; the admin uses 4011). Node 24 (`.node-version`). Charts are plain
HTML/SVG: bar strips whose bars are focusable with an `aria-label` ("Oct 2: 42 credits"), and a tiny SVG sparkline.
Env: `VITE_API_URL` (dev `http://localhost:8080`; the Docker image builds with `/`) and `VITE_APP_URL` (the trade app,
dev `http://localhost:5173`; the Docker image takes it from the `APP_URL` build arg, default `http://localhost:8080`).
The dev server proxies `/auth` to `VITE_API_URL` and redirects every other request on `127.0.0.1` to `localhost`:
ChatGPT sign-in returns to `http://127.0.0.1:5174/auth/callback`, while the session cookie lives on `localhost`.

**Look.** Same tokens, fonts and `.card`/`.label` helpers as this app (copy `src/index.css` tokens and `@theme inline`
block verbatim; light/dark toggle the same way), so it feels like the same product, but it is clearly labelled ADMIN:
an `ADMIN` badge (ink background, mono uppercase, letter-spaced) in the top bar where this app shows `PAPER TRADING`,
the logo lockup reads "Foretrade · Admin", `<title>` "Foretrade Admin" ("<page> · Foretrade Admin" per page). Unlike
the web app, the console names AI providers and models (it is where they are configured).

**Auth gate.** `AuthProvider` calls `GET /api/me` once on load:
- 401 → `/login`.
- `user.role !== "admin"` → `POST /api/auth/logout` `{}`, then a full-screen **Access restricted** wall: "This console
  is for Foretrade administrators. Your session has been signed out." + "Back to sign in". A `403 forbidden`
  from `/api/admin/*` re-checks `/api/me` and shows the same wall only if the role is no longer admin (a demotion
  mid-session); otherwise (an origin missing from `ADMIN_ORIGINS`) the page shows the API's message.
- Network failure → "Can't reach the API" + Retry.
- `/login`: email + password. A successful login whose `user.role` is not admin logs out at once and shows
  "Access restricted — this console is for administrators only." inline; 401 → "Wrong email or password."; 429 → the
  server's message; 403 `forbidden` (this origin is not in `ALLOWED_ORIGINS`) → "Sign-in isn't allowed from this
  address. Add it to ALLOWED_ORIGINS and ADMIN_ORIGINS in .env."
- The session cookie is shared with the trade app (one cookie per host; cookies ignore the port), so signing out here
  signs that browser out of the trade app too. Say so under the Log out item.

**Shell.** The same 76 px left icon rail as this app (bottom tab bar under 768 px): Overview `/`, Users `/users`,
Audit `/audit`, Settings `/settings`. Top bar: page title, `ADMIN` badge, signed-in admin email, "Open Foretrade ↗"
(`VITE_APP_URL`, new tab),
theme toggle, Log out. Toast provider as here. Content max-width ~1200 px.

| route | page | content |
|---|---|---|
| `/login` | `LoginPage` | split layout like this app's login; hero "Operator console." + one line on what it does |
| `/` | `OverviewPage` | `asOf` + Refresh (auto-refresh every 60 s). KPI cards: Users (total · admins · disabled), Active today / 7d / 30d, New users 30d, AI credits today. AI credits 30-day bar strip. Feature usage table: feature · today · 7d · 30d · 30-day sparkline. Top users by credits (7d) → `/users/:id`. Paper totals (accounts, open positions, equity, total P&L, 30d notional). System status card: version, uptime, DB latency, model + knowledge cutoff ("AI is off · choose a provider" → `/settings` when none), news (last ingest, items, brief age; amber when the ingest is > 3 h or the brief > 6 h old, or news is disabled), Brave used/limit meter, crawler dot (reachable / unreachable / not configured), running forecasts and arena runs, and the live paper desk's status and limits. `null` values render "—" |
| `/users` | `UsersPage` | Filters live in the URL query (`q` debounced 300 ms, `status`, `role`, `sort`, `order`, `page`). Table: name + email, role badge, status badge, managed badge, created, last login, last active (time ago), credits today / limit ("12 / 500", limit muted when it is the default), equity, sessions; sortable headers map to `sort`/`order`; pager. Row → `/users/:id`. **New user** modal: email, name, role, credit limit (blank = default), password (blank = generate), "Start with showcase content" (off by default; when on, the "Copy from" email, blank by default, is sent as `seedFrom`) → when the response has `password`, show it once with Copy and "I've saved it" |
| `/users/:id` | `UserDetailPage` | Header: name, email, role / status / managed badges. Profile card: created, last login, last active, sessions, credit limit. Actions: Edit (name, role, credit limit, with "Use default"), Disable / Enable, Set password (type one or generate; disabled with a tooltip on managed accounts), Revoke sessions, Reset today's credits, Reset portfolio (confirm), and a Danger zone **Delete** whose button enables only after typing the user's exact email (on a managed account its copy says the account is recreated with the config password at the next API restart, instead of "can't be undone"). On your own account, Disable, demote and Delete are disabled with "You can't … your own account." Then: 30-day usage bars against the limit, lifetime counts, portfolio summary (equity, P&L, positions table), recent trades, activity lists (chats, forecasts, strategies, AI portfolios, arena runs), and this user's audit entries |
| `/audit` | `AuditPage` | Paged table (50 per page): time, admin email, action as a label ("Disabled user", "Generated password", …), target email (→ `/users/:id`; a 404 there reads "Account deleted"), detail summary (`from → to` for updates) |
| `/settings` | `SettingsPage` | **AI provider** card: status badge (off / ready / error); provider select grouped Cloud APIs / Local / ChatGPT plan / Codex CLI / AWS; per preset an API key (show/hide, saved "…a1b2" hint, Replace / Clear), base URL (preset default as placeholder), model combo box filled by **Load models** that also takes free text, an optional **Model for small jobs**, a reasoning-effort select (each feature decides, always low to extra high, not sent), knowledge cutoff date and, for Bedrock, AWS region; **Test connection** (latency or the provider's error) and **Save**, which tests first and saves nothing on failure. When `AI_PROVIDER` is set in the server's environment the card is read-only ("Set by environment"). **Sign in with ChatGPT** opens OpenAI's sign-in in a new tab; the API's `/auth/callback` returns to `/settings?chatgpt=ok\|error&message=…`, which the page toasts once; signed in, it shows the email and **Sign out**, plus a note that the plan belongs to the signed-in person, so AI runs in owner-only mode (admins only). **Codex CLI** shows whether the program is installed and signed in on the server, what to do if not, and **Check again**, and once signed in how much of the plan is used and when it resets, or "unknown" and why; its model may stay blank. **Search** card: Brave Search API key (link to brave.com/search/api), crawl4ai base URL and token, each with a source badge (saved here or from the environment). A warning explains `SECRET_KEY` when the server has none |

Every mutation shows a toast; the returned `user` replaces local state; `409`/`400` messages are shown verbatim.
Generated passwords live only in component state for the open modal and are cleared on close: never in the URL,
storage, logs or analytics.

```
src/lib/api.ts          ApiError {status, code, message}; login, logout, me, overview, users(params), createUser,
                        user(id), updateUser, setPassword, revokeSessions, resetPortfolio, resetCredits, seedUser,
                        deleteUser, audit, settings, updateSettings, testSettings, models, chatgptStart, chatgptSignOut
src/lib/types.ts        User (with role), Credits, Portfolio, Position, Trade + every type of the contract's Admin console
src/lib/format.ts       copied from this app (fmtUsd, fmtPct, fmtCompact, timeAgo, fmtDate)
src/lib/auth.tsx        AuthProvider/useAuth(): { user, state: "loading"|"ok"|"restricted"|"error", login, logout }
src/lib/theme.tsx       as here
src/components/ui/      Button, Card, Badge, Input/Select, Spinner/Skeleton, EmptyState, Stat, Modal, Bars, Sparkline,
                        Logo, PasswordReveal, icons
src/components/layout/AdminShell.tsx   rail + top bar + <Outlet/>; PageHeader
src/pages/{LoginPage,OverviewPage,UsersPage,UserDetailPage,AuditPage,SettingsPage}.tsx
```
