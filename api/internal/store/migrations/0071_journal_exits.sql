-- "Was it the stock or the leverage?" (API contract "Trading journal"): what the price did after each closed round trip,
-- read from candles once its 20 days are over, and again now and then until they are. Everything in it can be read again.
create table journal_exits (
  user_id uuid not null references users on delete cascade,
  trade_id text not null,
  print text not null,             -- of the trade it was read for: another fill, fee or leverage makes it stale
  verdict jsonb not null,          -- journal.Verdict, for the summary
  review jsonb not null,           -- journal.ExitReview
  next_at timestamptz,             -- when to read it again; null: nothing more to come
  measured_at timestamptz not null default now(),
  primary key (user_id, trade_id));
