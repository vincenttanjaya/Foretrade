-- Practice on past charts (contract "Practice"): one round is a stretch of real history played bar by bar. It holds no
-- money of any account: nothing here is read by the paper ledger, the journal or the rules.
create table practice_rounds (
  id uuid primary key default gen_random_uuid(),
  user_id uuid not null references users on delete cascade,
  status text not null default 'open' check (status in ('open', 'finished')),
  version int not null default 1, -- goes up with every step; a step names the one it saw, so none is taken twice
  market text not null check (market in ('us', 'asia', 'coin', 'surprise')), -- as the user asked
  bar_size text not null check (bar_size in ('1h', '4h', '1d')),
  scaled boolean not null, -- prices are shown from 100 at the start, not as they were
  -- What the round is about. Never sent before it is finished.
  symbol text not null,
  name text not null,
  source text not null,
  currency text not null,
  factor double precision not null, -- shown price = real price x factor
  -- The bars as shown, [{"t","o","h","l","c"}]; [] once the round is old and only its score is kept.
  bars jsonb not null check (jsonb_typeof(bars) = 'array'),
  start_bar int not null, -- the last bar the user saw before the first step
  bars_played int not null default 0,
  bars_total int not null,
  actions jsonb not null default '[]', -- everything the user did, in order: the round is these played over the bars
  terms jsonb not null, -- the margin terms it is played under
  risk_rule double precision, -- My rules at the start: the most a trade may risk, percent; null without the rule
  -- The score, from here on null until it is finished.
  result jsonb,
  return_pct double precision,
  hold_pct double precision,
  one_pct double precision,
  worst_pct double precision,
  trades int,
  liquidations int,
  disciplined boolean, -- null without a trade
  created_at timestamptz not null default now(),
  updated_at timestamptz not null default now(),
  finished_at timestamptz,
  check ((status = 'finished') = (result is not null and finished_at is not null)));
create unique index practice_rounds_open on practice_rounds (user_id) where status = 'open';
create index practice_rounds_done on practice_rounds (user_id, finished_at desc, id desc) where status = 'finished';
create index practice_rounds_created on practice_rounds (user_id, created_at);
