# Roadmap

Open work, most urgent first. Move an item to Done when it is merged with tests. Items marked *needs you* wait on the
owner.

## In progress

| Area | What | Why |
|---|---|---|
| Calendars | 2027 sessions for SSE, SET and TWSE, and SGX's 2027 half-days | Their verified calendars end on 2026-12-31 (SGX: 2027-02-05); after that the session is "unknown" |
| Accounts | Users change their own password and sign out other sessions | Today only an admin can reset a password |
| Delivery | Self-hosted fonts, compressed responses, a Content-Security-Policy, backup and restore scripts | A self-hosted app should not call Google Fonts; the README documents a backup but no restore |
| History | Page past the newest 200 trades and forecasts, and export trades as CSV | Older rows are stored but unreachable |
| Audit: ledger | paper, strategy, autopilot, aipf, arena | Correctness review with a failing test per fix |
| Audit: jobs | forecast, alerts, notify, signals, screener | Includes the fired-alert-without-trade crash gap and the resolve/stake deadlock |
| Audit: AI | llm, chat, copilot, research, attach, aiconfig | Correctness review with a failing test per fix |
| Audit: web | web and admin in a real browser: phone, dark theme, keyboard, error states | Fix what a user would hit |

## Next

- Encrypted settings: a key version prefix, so `SECRET_KEY` can be rotated without re-entering every key.

## Done

Nothing yet.
