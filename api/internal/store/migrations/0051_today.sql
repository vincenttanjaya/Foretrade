-- Watchlists (API contract "Watchlists"): the markets a user follows, in lists they name and order by hand.
create table watchlists (
  id uuid primary key default gen_random_uuid(),
  user_id uuid not null references users on delete cascade,
  name text not null check (name <> '' and char_length(name) <= 40),
  place int not null,
  created_at timestamptz not null default now());
create unique index watchlists_name on watchlists (user_id, lower(name));

create table watchlist_items (
  list_id uuid not null references watchlists on delete cascade,
  symbol text not null,
  place int not null,
  note text not null default '' check (char_length(note) <= 200),
  target double precision check (target > 0), -- in the currency its price is shown in: a quote-feed stock's own, else USD
  added_at timestamptz not null default now(),
  primary key (list_id, symbol));
