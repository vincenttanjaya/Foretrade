-- "My reasons" (contract): why a user holds or wants a market, the figures of that moment, and what would prove them
-- wrong. What was written is never changed: a new view is a new reason. Closed ones stay as a record.
create table reasons (
  id uuid primary key default gen_random_uuid(),
  user_id uuid not null references users on delete cascade,
  symbol text not null,
  side text not null check (side in ('long', 'short')),
  origin text not null check (origin in ('idea', 'paper', 'real', 'free')), -- where it was written
  words text not null check (words <> '' and char_length(words) <= 2000),
  kept jsonb not null,             -- value.Basis: the figures at the save
  conditions jsonb not null default '[]', -- the "I'm wrong if …" list, each with the day it broke
  saved_at timestamptz not null default now(),
  review_on date not null,
  reviewed_at timestamptz,         -- when the user last looked again
  review_told date,                -- the review date the bell has told of
  checked_at timestamptz,          -- the last daily check that could read everything
  broken_at timestamptz,           -- when that check last found a condition broken

  closed_at timestamptz,
  outcome text not null default '' check (outcome in ('', 'right', 'partly', 'wrong', 'unclear')),
  happened text not null default '' check (char_length(happened) <= 2000),
  closing jsonb,                   -- how it stood when it was closed
  check ((closed_at is null) = (outcome = '') and (closed_at is null) = (closing is null)),

  -- The AI's words about the change: one at a time, a new one replaces the last. note_at is also what settles one run once.
  note_status text not null default '' check (note_status in ('', 'running', 'done', 'failed')),
  note_text text not null default '',
  note_at timestamptz,
  note_charged_on date);           -- the UTC day a refund goes back to
create index reasons_user on reasons (user_id, saved_at desc);
create index reasons_open on reasons (checked_at) where closed_at is null;
create index reasons_running on reasons (note_at) where note_status = 'running';
