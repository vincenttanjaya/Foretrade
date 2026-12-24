-- Strategies whose signal a user wants to hear about (contract "Signal notifications"), with the rules as they were
-- when the watch began and the signal last read. strategy_id has no foreign key: a built-in is not in strategies.
create table strategy_watches (
  user_id uuid not null references users on delete cascade,
  strategy_id uuid not null,
  name text not null,
  spec jsonb not null,
  side text not null check (side in ('long', 'short', 'flat')),
  as_of timestamptz not null,   -- the close of the bar it was read on
  check_at timestamptz not null, -- when to look for the next one
  created_at timestamptz not null default now(),
  primary key (user_id, strategy_id));
create index strategy_watches_due on strategy_watches (check_at);

-- Each change of side, read by the notifications bell.
create table strategy_flips (
  id uuid primary key default gen_random_uuid(),
  user_id uuid not null references users on delete cascade,
  strategy_id uuid not null,
  name text not null,
  symbol text not null,
  bar text not null,
  was text not null,
  side text not null,
  price double precision not null, -- the close it was read on
  at timestamptz not null default now());
create index strategy_flips_user on strategy_flips (user_id, at desc);
