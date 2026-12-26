-- The trading journal (API contract "Trading journal").

-- The position's stop, target and leverage right after each fill, so a round trip's first risk is known later.
-- levels_recorded = false: booked before this file, so a null stop means "not known", not "none".
alter table trades
  add column stop_loss double precision,
  add column take_profit double precision,
  add column leverage int,
  add column levels_recorded boolean not null default false,
  add column stop_auto boolean not null default false; -- a trailing stop or the break-even rule put stop_loss there

-- Every stop or target set, moved or cleared without a fill: the state after the change.
create table position_levels (
  id bigint generated always as identity primary key,
  user_id uuid not null references users on delete cascade,
  symbol text not null,
  stop_loss double precision,
  take_profit double precision,
  auto boolean not null default false, -- moved by a trailing stop or the break-even rule; a run of these is one row
  at timestamptz not null default clock_timestamp());
create index position_levels_user on position_levels (user_id, at);
insert into position_levels (user_id, symbol, stop_loss, take_profit, at)
  select user_id, symbol, stop_loss, take_profit, updated_at from positions where stop_loss is not null or take_profit is not null;

-- A paper reset deletes trades and perp_cash; what the journal needs of them moves here first, in the reset's own
-- transaction, so the round trips, their ids and the notes on them outlive it. reset_at names the account they were in.
create table journal_fills (
  id uuid primary key, -- the trade's own id
  user_id uuid not null references users on delete cascade,
  reset_at timestamptz not null,
  symbol text not null,
  side text not null,
  qty double precision not null,
  price double precision not null,
  fee double precision not null,
  source text not null,
  note text not null,
  stop_loss double precision,
  take_profit double precision,
  leverage int,
  levels_recorded boolean not null,
  stop_auto boolean not null,
  created_at timestamptz not null,
  seq bigint not null);
create index journal_fills_user on journal_fills (user_id, created_at, seq);
create table journal_funding (
  user_id uuid not null references users on delete cascade,
  reset_at timestamptz not null,
  symbol text not null,
  at timestamptz not null,
  amount double precision not null,
  primary key (user_id, reset_at, at, symbol));

-- What the user wrote about a round trip. trade_id is journal.Trade.ID: "p_<fill id>" (paper) or "r_<fill id>" (real).
create table journal_notes (
  user_id uuid not null references users on delete cascade,
  trade_id text not null,
  setup text not null default '',
  plan_stop double precision,
  plan_target double precision,
  plan_stop_at timestamptz, -- when plan_stop was last changed: one written after the close is hindsight, so it sets no R
  invalidation text not null default '',
  feeling text not null default '',
  mistakes text[] not null default '{}',
  rating text not null default '' check (rating in ('', 'good', 'ok', 'poor')), -- of the decision, not the result
  text text not null default '',
  skipped boolean not null default false, -- "Not now" on the prompt after a close
  created_at timestamptz not null default now(),
  updated_at timestamptz not null default now(),
  primary key (user_id, trade_id));

-- The user's own setup tags, and whether the app asks for a note after a close. No row = the defaults.
create table journal_settings (
  user_id uuid primary key references users on delete cascade,
  setups text[] not null,
  prompt boolean not null default true);

-- The best and worst price while a round trip was open, read once from candles. reason <> '' = could not be told.
create table journal_excursions (
  user_id uuid not null references users on delete cascade,
  trade_id text not null,
  closed_at timestamptz not null, -- the close it was read for: a later one is read again
  bar text not null default '',
  best double precision,
  worst double precision,
  reason text not null default '',
  measured_at timestamptz not null default now(),
  primary key (user_id, trade_id));

-- Weekly reviews written by the AI from the measured numbers. At most one runs per user.
create table journal_reviews (
  id uuid primary key default gen_random_uuid(),
  user_id uuid not null references users on delete cascade,
  account text not null check (account in ('paper', 'real')),
  week_start date not null, -- a Monday in zone
  zone text not null,
  status text not null default 'running' check (status in ('running', 'completed', 'failed')),
  error text not null default '',
  trades int not null default 0,
  pnl double precision not null default 0,
  review jsonb, -- the AI's text with the trades it cites
  charged_on date not null, -- the UTC day a refund goes back to
  created_at timestamptz not null default now(),
  completed_at timestamptz);
create unique index journal_reviews_running on journal_reviews (user_id) where status = 'running';
create index journal_reviews_user on journal_reviews (user_id, created_at desc, id desc);
