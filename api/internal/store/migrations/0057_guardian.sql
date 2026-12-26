-- The watch on open positions (API contract "Position watch").

-- What the user changed. No row: every check is on, with the server's thresholds.
create table guardian_settings (
  user_id uuid primary key references users on delete cascade,
  settings jsonb not null,
  updated_at timestamptz not null default now());

-- One row per open position while it is open, real and paper alike. state remembers what was already said, so a restart
-- or a second server repeats nothing; seen is what the last check saw, for the page and for when prices can't be read.
create table guardian_positions (
  id uuid primary key default gen_random_uuid(),
  user_id uuid not null references users on delete cascade,
  key text not null, -- account, contract and side: a flipped position is another one
  account text not null check (account in ('real', 'paper')),
  seen jsonb not null,
  state jsonb not null default '{}',
  snoozed_until timestamptz,
  checked_at timestamptz not null,
  unique (user_id, key));
