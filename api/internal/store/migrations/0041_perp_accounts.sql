-- Perp exchange rules as an opt-in paper account mode (API contract "Perp accounts"), chosen when the account is reset.
alter table accounts add column mode text not null default 'standard' check (mode in ('standard', 'perp'));
alter table accounts add column funding double precision not null default 0;  -- perp: net funding booked since the reset, < 0 = paid
alter table accounts add column funding_missed int not null default 0;       -- perp: position-hours no rate could be had for; nothing was charged
alter table accounts add column funded_to timestamptz;                       -- perp: the last hour whose funding is settled
alter table positions add column leverage int;                               -- perp: initial margin = notional / leverage
alter table positions add column funding double precision not null default 0; -- perp: net funding of this position since it opened
-- A buy/sell alert's leverage in a perp account; null = the position's, else the symbol's maximum.
alter table alerts add column leverage int;
-- Cash a perp account moved without a trade: hourly funding per position, and what the simulated insurance fund
-- covered when a liquidation ended below zero (symbol ''). amount is the change in cash.
create table perp_cash (
  user_id uuid not null references users on delete cascade,
  kind text not null check (kind in ('funding', 'insurance')),
  symbol text not null default '',
  at timestamptz not null,
  qty double precision not null default 0,
  price double precision not null default 0,
  rate double precision not null default 0, -- hourly, as a fraction
  amount double precision not null,
  primary key (user_id, at, kind, symbol));
