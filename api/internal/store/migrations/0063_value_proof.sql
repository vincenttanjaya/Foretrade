-- "Has this worked?" (contract, "Conviction ideas"): every pick and every "Why is it down?" verdict kept as it was made,
-- what happened afterwards, and the same rules run on past dates.

-- What was said and what came of it is never edited: a correction would be a different record.
create function value_frozen() returns trigger language plpgsql as $$
begin
  raise exception '% is a record: rows are added, never changed or removed', tg_table_name;
end $$;

-- A pick is now what the page showed that day and nothing else. How it did moves to value_pick_outcomes. Picks made
-- before this keep their day; their price was not stored, so it stays unknown.
alter table value_picks
  drop column change_pct,
  drop column low_pct,
  drop column index_pct,
  drop column last_on,
  add column price double precision,           -- the close the page showed, in currency
  add column price_on date,                    -- that close's day; picked_on is the day the page first showed the pick
  add column currency text not null default '',
  add column region text not null default '',
  add column benchmark text not null default '', -- the Yahoo ticker of its home index; '' when we have none for its market
  add column rules text not null default '',   -- the version of the rules that picked it
  add column scores jsonb not null default '{}', -- the three verdicts, their tallies, the warnings and the P/E
  add column summary text not null default '',
  add column recorded_at timestamptz not null default now();
create trigger value_picks_frozen before update or delete on value_picks for each row execute function value_frozen();

-- Every company the rules could judge on a day something was picked: who the picks are compared with. Fixed then, so a
-- company that is delisted later still counts.
create table value_cohorts (
  picked_on date not null,
  region text not null,
  symbols text[] not null,
  recorded_at timestamptz not null default now(),
  primary key (picked_on, region));
create trigger value_cohorts_frozen before update or delete on value_cohorts for each row execute function value_frozen();

-- What a pick did over days calendar days, from the first close after the page showed it.
create table value_pick_outcomes (
  pick_id bigint not null references value_picks,
  days int not null,
  from_on date not null,
  to_on date not null,
  price_pct double precision not null,
  total_pct double precision,                  -- with dividends; null when the source has none to work with
  index_pct double precision,                  -- its benchmark's price over the same time, without dividends
  list_avg_pct double precision,               -- the cohort's average, with dividends
  list_mid_pct double precision,               -- its middle company
  list_n int not null default 0,               -- companies in those two
  list_gone int not null default 0,            -- of them, how many stopped trading and count at their last price
  gone boolean not null,                       -- the pick itself did
  settled_at timestamptz not null default now(),
  primary key (pick_id, days));
create trigger value_pick_outcomes_frozen before update or delete on value_pick_outcomes for each row execute function value_frozen();

-- The app's own verdicts: a copy without the user, so that a deleted account takes no result with it.
create table value_verdicts (
  id bigint generated always as identity primary key,
  symbol text not null,
  verdict text not null check (verdict in ('temporary', 'structural', 'mixed', 'unclear')),
  judged_on date not null,                     -- the day of the close it was written against
  fall_pct double precision,                   -- how far that close was below the 52-week high, negative
  recorded_at timestamptz not null default now(),
  unique (symbol, judged_on));
insert into value_verdicts (symbol, verdict, judged_on, fall_pct, recorded_at)
  select distinct on (symbol) symbol, note->>'verdict', (measured->>'priceDate')::date,
    (select (m->>'value')::float8 from jsonb_array_elements(measured->'measures') m where m->>'key' = 'from52w' limit 1), created_at
  from value_notes where status = 'done' and note->>'verdict' in ('temporary', 'structural', 'mixed', 'unclear') and measured->>'priceDate' <> ''
  order by symbol, created_at;
create trigger value_verdicts_frozen before update or delete on value_verdicts for each row execute function value_frozen();

create table value_verdict_outcomes (
  verdict_id bigint not null references value_verdicts,
  days int not null,
  to_on date not null,
  price_pct double precision not null,
  recovered boolean not null,                  -- it won back half its fall or more
  gone boolean not null,
  settled_at timestamptz not null default now(),
  primary key (verdict_id, days));
create trigger value_verdict_outcomes_frozen before update or delete on value_verdict_outcomes for each row execute function value_frozen();

-- Each listing's last year and a half of daily closes as last read, so that one that disappears keeps its last price.
-- A working copy, replaced at each read: splits and dividends change past prices.
create table value_closes (
  symbol text primary key,                     -- ours, or an index's Yahoo ticker
  days date[] not null,
  closes double precision[] not null,
  adjusted double precision[] not null,        -- with dividends worked in; 0 where the source sent none
  read_at timestamptz not null);

-- The rules on past dates. One run at a time; its rows are dropped once result is written.
create table value_replays (
  id bigint generated always as identity primary key,
  rules text not null,
  dates date[] not null,
  started_at timestamptz not null,
  finished_at timestamptz,
  done text[] not null default '{}',           -- companies read so far, so that a restart carries on
  result jsonb);
create table value_replay_rows (
  replay_id bigint not null references value_replays on delete cascade,
  on_date date not null,
  symbol text not null,
  measured jsonb not null,                     -- what the rules saw of it that day
  moves jsonb not null,                        -- what it did next
  primary key (replay_id, on_date, symbol));
