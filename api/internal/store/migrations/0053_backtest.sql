-- "Scan a strategy" (contract): one strategy's rules read over a group of markets. rows and failed fill up while it
-- runs. strategy_id has no foreign key: a built-in is not in strategies.
create table strategy_scans (
  id uuid primary key default gen_random_uuid(),
  user_id uuid not null references users on delete cascade,
  strategy_id uuid not null,
  name text not null,
  spec jsonb not null,             -- the rules as they were when it began
  market_group text not null check (market_group in ('us', 'asia', 'crypto', 'mine')),
  status text not null default 'running' check (status in ('running', 'done', 'stopped')),
  total int not null,              -- markets to read
  rows jsonb not null default '[]',
  failed jsonb not null default '[]',
  created_at timestamptz not null default now(),
  beat_at timestamptz not null default now(), -- a running scan that stops beating was interrupted
  finished_at timestamptz);
create unique index strategy_scans_running on strategy_scans (user_id) where status = 'running';
create index strategy_scans_user on strategy_scans (user_id, strategy_id, created_at desc);

-- A strategy can be followed on a market it was not written for; '' is its own.
alter table strategy_watches add column symbol text not null default '';
alter table strategy_watches drop constraint strategy_watches_pkey, add primary key (user_id, strategy_id, symbol);
