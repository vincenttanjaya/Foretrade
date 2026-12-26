-- The event calendar (API contract "Event calendar").

-- The days a company reported results, or will by a source that lists it: the exchange's own date. Written by the
-- earnings job, which replaces a source's rows when it answers.
create table earnings_dates (
  symbol text not null,
  source text not null check (source in ('sec', 'yahoo')),
  day date not null,
  session text not null default '' check (session in ('', 'before', 'after')), -- of the exchange's trading day; '' = not known
  primary key (symbol, source, day));

-- When the job last read a company, and whether any source had dates for it.
create table earnings_reads (
  symbol text primary key,
  tried_at timestamptz not null,
  read_at timestamptz,                -- the last time a source answered
  problem text not null default '');  -- why the last try failed

-- How prices moved on past days of a kind: key is a company's symbol, or 'macro:cpi' for the S&P 500 on a release.
create table calendar_moves (
  key text primary key,
  moves jsonb not null,
  computed_at timestamptz not null default now());

-- A report date the user looked up; only they see it.
create table earnings_own (
  user_id uuid not null references users on delete cascade,
  symbol text not null,
  day date not null,
  session text not null default '' check (session in ('', 'before', 'after')),
  updated_at timestamptz not null default now(),
  primary key (user_id, symbol));

-- Users who asked to be reminded before the events of what they hold.
create table calendar_reminders (
  user_id uuid primary key references users on delete cascade,
  since timestamptz not null default now());
