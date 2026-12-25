-- The user's own trades on an exchange, followed read-only (API contract "My trades"). No row here holds anything that
-- could trade or withdraw. Deleting an account deletes everything read or imported for it.
create table live_accounts (
  id uuid primary key default gen_random_uuid(),
  user_id uuid not null references users on delete cascade,
  venue text not null, -- 'popdex' is read from the exchange; 'manual' and 'import' hold what the user enters
  label text not null,
  address text not null default '', -- an on-chain venue: the public wallet address, lower case
  balance double precision, -- manual, import: the account's balance without open profit, as the user stated it at balance_at
  balance_at timestamptz,
  created_at timestamptz not null default now(),
  next_sync_at timestamptz,  -- when to read it again; null = there is nothing to read
  claimed_until timestamptz, -- one server reads an account at a time; a claim nobody returned runs out
  seen_at timestamptz,       -- when the user last looked: it is read more often then
  synced_at timestamptz,     -- when state was read
  failures int not null default 0, -- reads failed in a row since
  problem text not null default '', -- why: 'unreachable', 'no_account'
  state jsonb,               -- the last whole read: margin, positions, stops
  history jsonb not null default '{}', -- how far fills and funding have been read
  unique (id, user_id));
create unique index live_accounts_address on live_accounts (user_id, venue, address) where address <> '';
create index live_accounts_user on live_accounts (user_id, created_at);
create index live_accounts_due on live_accounts (next_sync_at) where next_sync_at is not null;

-- Every execution read, imported, or entered by hand. The composite key ties each row to its account's owner.
create table live_fills (
  account_id uuid not null,
  user_id uuid not null,
  ext_id text not null, -- the venue's id, or one derived from an imported row: the same fill never counts twice
  symbol text not null, -- Foretrade's, else the venue's
  venue_symbol text not null,
  side text not null check (side in ('buy', 'sell')),
  position_side text not null default '' check (position_side in ('', 'long', 'short')), -- '' = the source does not say
  qty double precision not null check (qty > 0),
  price double precision not null check (price > 0),
  fee double precision not null default 0, -- in fee_asset, < 0 = a rebate
  fee_asset text not null default '',
  realized_pnl double precision, -- before fees; null = the source does not say
  order_id text not null default '',
  maker boolean, -- null = the source does not say
  cause text not null default '', -- 'liquidation', 'adl', 'stop' (a triggered stop or target), 'delisting'; '' = an ordinary order
  at timestamptz not null,
  primary key (account_id, ext_id),
  foreign key (account_id, user_id) references live_accounts (id, user_id) on delete cascade);
create index live_fills_user on live_fills (user_id, at desc);

create table live_funding (
  account_id uuid not null,
  user_id uuid not null,
  ext_id text not null,
  symbol text not null,
  venue_symbol text not null,
  position_side text not null default '' check (position_side in ('', 'long', 'short')),
  qty double precision not null default 0,
  rate double precision not null default 0, -- of that settlement, as a fraction; longs pay when positive
  amount double precision not null, -- < 0 = paid
  at timestamptz not null,
  primary key (account_id, ext_id),
  foreign key (account_id, user_id) references live_accounts (id, user_id) on delete cascade);
create index live_funding_user on live_funding (user_id, at desc);

-- Positions entered by hand. Their fills are in live_fills as '<id>:open' and '<id>:close:<n>'.
create table live_manual (
  id uuid primary key default gen_random_uuid(),
  account_id uuid not null,
  user_id uuid not null,
  symbol text not null,
  venue_symbol text not null,
  side text not null check (side in ('long', 'short')),
  qty double precision not null check (qty >= 0), -- still open
  closed_qty double precision not null default 0 check (closed_qty >= 0),
  closes int not null default 0,
  entry double precision not null check (entry > 0),
  leverage double precision not null check (leverage >= 1),
  stop double precision check (stop > 0),
  target double precision check (target > 0),
  fees double precision not null default 0, -- paid to open it
  opened_at timestamptz not null,
  closed_at timestamptz,
  created_at timestamptz not null default now(),
  check ((qty = 0) = (closed_at is not null)),
  foreign key (account_id, user_id) references live_accounts (id, user_id) on delete cascade);
create index live_manual_open on live_manual (user_id) where closed_at is null;
