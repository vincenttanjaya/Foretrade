-- The stock perps Binance lists that are offered here (API contract "Binance stock perps"), as last read.
-- They are put in force at boot, so a position in one keeps its name and terms while Binance can't be read.
create table futures_contracts (
  contract text primary key, -- Binance's name, "NVDAUSDT"
  data jsonb not null,       -- market.FuturesContract
  seen_at timestamptz not null default now());
