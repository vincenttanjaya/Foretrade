-- The user's own trading rules (API contract "My rules").

-- The time zone the rules' day starts in. A change waits for next_at while a daily limit or a "stop me" rule is on.
create table plan_settings (
  user_id uuid primary key references users on delete cascade,
  time_zone text not null, -- IANA name
  next_time_zone text,
  next_at timestamptz,
  check ((next_time_zone is null) = (next_at is null)));

-- Every version of every rule. The one in force is a key's latest with effective_at in the past; a later one is a
-- loosening that waits for the user's next day. mode 'off' is a rule taken off.
create table plan_rules (
  id bigint generated always as identity primary key,
  user_id uuid not null references users on delete cascade,
  key text not null check (key in ('riskPerTrade', 'dayLoss', 'weekLoss', 'openRisk', 'totalLeverage', 'positionLeverage',
    'positions', 'correlated', 'stopRequired', 'earnings', 'coolDown', 'rewardRisk')),
  mode text not null check (mode in ('off', 'remind', 'stop')),
  value double precision not null default 0,
  unit text not null default 'pct' check (unit in ('pct', 'usd')), -- the loss limits only
  losses int not null default 0,                                    -- coolDown only
  effective_at timestamptz not null,
  created_at timestamptz not null default now());
create index plan_rules_user on plan_rules (user_id, key, effective_at desc, id desc);

-- The rules a paper trade went past, stored with the trade; a reset deletes both.
create table plan_overrides (
  id uuid primary key default gen_random_uuid(),
  user_id uuid not null references users on delete cascade,
  trade_id uuid not null references trades on delete cascade,
  key text not null,
  message text not null,          -- what the user was told
  ticked boolean not null,        -- false: an alert or schedule filled it with nobody there to ask
  created_at timestamptz not null default clock_timestamp());
create index plan_overrides_user on plan_overrides (user_id, created_at desc);
create index plan_overrides_trade on plan_overrides (trade_id);

-- What the paper account was worth when a day or a week began, worked out once from its history. first_id is the
-- account's oldest trade or stake then: a reset deletes it, so a value from before the reset is never used after it.
create table plan_baselines (
  user_id uuid not null references users on delete cascade,
  at timestamptz not null,
  first_id uuid not null,
  equity double precision not null,
  primary key (user_id, at));
