-- "Conviction ideas" (contract): companies' reported accounts, point in time, and what was measured from them.

-- One reported figure. A flow covers period_start..period_end; a balance has both on its day. A restated figure from
-- the SEC is a second row with its own filed date, so a past ratio uses what was public then.
create table value_facts (
  symbol text not null,            -- the instrument's symbol
  source text not null check (source in ('yahoo', 'sec')),
  concept text not null,           -- revenue, eps, ... (internal/value/facts.go)
  period_start date not null,
  period_end date not null,
  value double precision not null, -- in the accounts' currency
  filed date not null,
  estimated boolean not null,      -- filed is estimated: the source gives no publication date
  basis date not null,             -- a per-share figure is on this day's share count (splits after it apply)
  form text not null default '',
  accession text not null default '',
  tag text not null default '',    -- the source's own name for the line
  primary key (symbol, source, concept, period_start, period_end, filed));

create table value_companies (
  symbol text primary key,
  status text not null check (status in ('ready', 'unavailable', 'failed')),
  reason text,                     -- why not ready, fixed text
  attempted_at timestamptz not null,
  currency text not null default '', -- the accounts'
  accounts_at timestamptz,         -- when Yahoo's accounts were last read
  accounts_error text,             -- why the last read of them failed; null after a good one
  sec_at timestamptz,              -- the same for the SEC's (SEC_USER_AGENT set)
  cik bigint not null default 0,
  sec_currency text not null default '',
  filings jsonb,                   -- restatement, amendment and late-filing notices, from the SEC
  splits jsonb not null default '[]',
  splits_at timestamptz,
  measured jsonb,                  -- internal/value's record: numbers only, the rules are applied on read
  measured_at timestamptz);

-- The forward record: each stock the first time it fitted, and what it did in the year after.
create table value_picks (
  id bigint generated always as identity primary key,
  symbol text not null,
  fit text not null check (fit in ('fits', 'fits_warnings')),
  picked_on date not null,         -- the close it was judged on
  change_pct double precision not null default 0,
  low_pct double precision not null default 0, -- the deepest fall since, by daily lows
  index_pct double precision,      -- the S&P 500 over the same days
  last_on date not null,
  unique (symbol, picked_on));

create table value_saves (
  user_id uuid not null references users on delete cascade,
  symbol text not null,
  price double precision,          -- at the save, in the listing's currency
  currency text not null default '',
  saved_at timestamptz not null default now(),
  primary key (user_id, symbol));

-- "Why is it down?" notes. credits were charged on charged_on; refunded guards the one refund.
create table value_notes (
  id uuid primary key default gen_random_uuid(),
  user_id uuid not null references users on delete cascade,
  symbol text not null,
  status text not null default 'running' check (status in ('running', 'done', 'failed')),
  credits int not null,
  charged_on date not null,
  refunded boolean not null default false,
  measured jsonb not null,         -- the numbers the note was written against
  note jsonb,
  sources jsonb not null default '[]',
  error text,
  created_at timestamptz not null default now(),
  finished_at timestamptz);
create index value_notes_user on value_notes (user_id, symbol, created_at desc);
create unique index value_notes_one_running on value_notes (user_id, symbol) where status = 'running';
create index value_notes_running on value_notes (created_at) where status = 'running';
