-- A paper account on perp exchange rules isn't liquidated while one of its positions has no live price: what the account
-- is worth is unknown then. Since when that is so, for the user to see. null = it is checked as usual.
alter table accounts add column liquidation_paused_at timestamptz;

-- A loss limit a followed real account reached stays reached until the user's day or week ends (API contract "My rules"),
-- as plan_latches has it for the paper account. It stops nothing: it is what the account is told. A reset of the paper
-- account leaves it alone.
create table live_latches (
  account_id uuid not null,
  user_id uuid not null,
  key text not null check (key in ('dayLoss', 'weekLoss')),
  at timestamptz not null,         -- when the day or week began
  until timestamptz not null,      -- and when it ends
  reached_at timestamptz not null, -- first seen past the limit
  loss double precision not null,  -- the largest seen since, in USD
  limit_usd double precision not null,
  estimated boolean not null,      -- the largest loss was worked out from a candle's price, or without a cost
  primary key (account_id, key, at),
  foreign key (account_id, user_id) references live_accounts (id, user_id) on delete cascade);
