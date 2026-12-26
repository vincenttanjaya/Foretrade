-- The margin terms PopDEX publishes, as last seen (API contract "What changed on the exchanges"), one row per contract.
-- They are put in force at boot, so a server that cannot reach PopDEX computes with the last good ones.
create table venue_terms (
  venue text not null,             -- 'PopDEX'
  contract text not null,          -- 'NVDAUSDT'
  status text not null default '' check (status in ('', 'trading', 'halted', 'delisted')), -- '' = never read
  terms jsonb,                     -- paper.ContractTerms; null = none that could be read
  since timestamptz not null,      -- when these terms were first seen
  seen_at timestamptz not null,    -- when they were last seen
  primary key (venue, contract));

-- Every change seen, with the terms before and after in full: what held at any past moment can be told from it.
create table venue_changes (
  id uuid primary key default gen_random_uuid(),
  venue text not null,             -- 'PopDEX' or 'Binance'
  contract text not null,
  symbol text not null default '', -- Foretrade's, '' when it has none
  kind text not null check (kind in ('terms', 'listed', 'delisted', 'halted', 'resumed')),
  before jsonb,                    -- paper.ContractTerms; null for what had none, or is not about terms
  after jsonb,
  before_at timestamptz not null,  -- when the old state was last seen: it changed between then and at
  at timestamptz not null default now(),
  told_at timestamptz);            -- when the users it concerns had been told; null = not yet
create index venue_changes_at on venue_changes (at desc);
create index venue_changes_untold on venue_changes (at) where told_at is null;
