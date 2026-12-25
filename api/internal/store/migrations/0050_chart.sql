-- What a user draws on a symbol's chart (contract "Chart drawings"): lines, zones, Fibonacci levels and notes, anchored to
-- times and prices so they show on every interval. The id is the browser's own, so an undo puts the same drawing back.
create table chart_drawings (
  user_id uuid not null references users on delete cascade,
  id uuid not null,
  symbol text not null,
  kind text not null check (kind in ('hline', 'trend', 'zone', 'fib', 'text')),
  points jsonb not null check (jsonb_typeof(points) = 'array' and jsonb_array_length(points) between 1 and 2), -- [{"t": unix s, "price": n}]
  currency text not null, -- the prices' currency: a listed stock's chart shows its own or USD
  color text not null check (color in ('gold', 'blue', 'green', 'red', 'gray')),
  body text not null default '' check (char_length(body) <= 200), -- a note's text
  created_at timestamptz not null default now(),
  updated_at timestamptz not null default now(),
  primary key (user_id, id));
create index chart_drawings_symbol on chart_drawings (user_id, symbol, created_at);
