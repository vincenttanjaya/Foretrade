-- Alerts a chart script sends to a user's private address (contract "Script alerts"). The address holds a random
-- token; only its SHA-256 is stored, so the address can be shown once and never read back.
create table script_webhooks (
  user_id uuid primary key references users on delete cascade, -- one address per user
  token_hash bytea not null unique check (octet_length(token_hash) = 32),
  notify boolean not null default true, -- put received signals in the bell, and so in the user's channels
  created_at timestamptz not null default now());

-- What arrived: the newest 500 per user, pruned on insert. raw, note and ticker are text somebody else wrote.
create table script_signals (
  id uuid primary key default gen_random_uuid(),
  user_id uuid not null references users on delete cascade,
  status text not null check (status in ('ok', 'unknown_symbol', 'not_understood')),
  symbol text, -- Foretrade's symbol, only when status is 'ok'
  ticker text not null default '', -- the symbol as the sender names it: "BINANCE:BTCUSDT", "xyz:NVDA"
  action text check (action in ('buy', 'sell', 'close')),
  price double precision, -- in the chart's own currency
  bar text not null default '', -- the chart's interval: "60", "1D"
  note text not null default '',
  sent_at timestamptz, -- the time the message states
  reason text not null default '', -- why it is not 'ok', for the user
  raw text not null,
  test boolean not null default false, -- the user's own "Send a test"
  key bytea not null, -- what makes two messages the same signal (SHA-256)
  count int not null default 1, -- how often it came within the repeat window
  bell text not null check (bell in ('off', 'item', 'held')), -- held: past the hourly cap, one summary item stands for all
  received_at timestamptz not null default now(),
  last_at timestamptz not null default now(),
  check ((status = 'ok') = (symbol is not null)),
  check (status = 'not_understood' or action is not null));
create index script_signals_user on script_signals (user_id, received_at desc, id desc);
