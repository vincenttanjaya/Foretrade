-- A loss limit the paper account reached stays reached until the user's day or week ends (API contract "My rules"),
-- even when the account recovers. A reset of the account deletes it.
create table plan_latches (
  user_id uuid not null references users on delete cascade,
  key text not null check (key in ('dayLoss', 'weekLoss')),
  at timestamptz not null,         -- when the day or week began
  until timestamptz not null,      -- and when it ends: it counts until then, also after a change of time zone
  reached_at timestamptz not null, -- first seen past the limit
  loss double precision not null,  -- the largest seen since, in USD
  limit_usd double precision not null,
  primary key (user_id, key, at));
