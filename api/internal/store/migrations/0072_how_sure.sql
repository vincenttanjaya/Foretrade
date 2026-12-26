-- "How sure are you?" (API contract "How sure you were"): the chance the user gave a trade of closing with a profit after
-- fees and funding.

-- Every answer, never changed: the one in force when the trade closed is the one that counts, so nothing said later can
-- touch a result that is known. trade_id is journal.Trade.ID, so a paper reset keeps them as it keeps the notes.
create table trade_sure (
  id bigint generated always as identity primary key,
  user_id uuid not null references users on delete cascade,
  trade_id text not null,
  pct smallint check (pct in (30, 40, 50, 60, 70, 80, 90)), -- null = taken back
  at timestamptz not null default clock_timestamp());
create index trade_sure_trade on trade_sure (user_id, trade_id, id);

-- An order that waits for its price carries the answer; the fill that opens a position puts it on the trade.
alter table alerts
  add column sure smallint check (sure in (30, 40, 50, 60, 70, 80, 90)),
  add constraint alerts_sure_shape check (sure is null or (trigger = 'price' and action in ('buy', 'sell')));
