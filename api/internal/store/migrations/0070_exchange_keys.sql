-- The user's API key at Binance or Bitget, for an account of theirs that is read with it (API contract "My trades"). Only a
-- key that can read and do nothing else is ever stored. Removing the account removes it.
create table live_keys (
  account_id uuid primary key,
  user_id uuid not null,
  venue text not null check (venue in ('binance', 'bitget')),
  sealed bytea, -- key, secret and passphrase under SECRET_KEY, bound to account_id; null = thrown away because the key gained rights
  hint text not null check (length(hint) <= 4), -- the key's last characters, to tell it from others
  ref text not null, -- which account it opens: Bitget's user id, or a hash of a Binance key, which tells no id
  unified boolean not null default false, -- Bitget: a unified trading account, read on other paths
  ip_bound boolean, -- the key works from chosen addresses only; null = the exchange did not say
  checked_at timestamptz not null, -- when the exchange last said that the key can only read
  unique (user_id, venue, ref),
  foreign key (account_id, user_id) references live_accounts (id, user_id) on delete cascade);
