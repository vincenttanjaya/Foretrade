-- Notifications that reach the phone: Web Push and Telegram beside email and Lark, what each channel sends, quiet
-- hours, and items any feature posts to the bell (contract "Notification channels").

-- What a feature posts with bell.Post; the bell's other items are still derived on read.
create table bell_items (
  id uuid primary key default gen_random_uuid(),
  user_id uuid not null references users on delete cascade,
  kind text not null,
  key text not null, -- the poster's own: the same user, kind and key is one item
  title text not null,
  body text not null,
  symbol text,
  link text not null check (link like '/%'),
  urgency text not null check (urgency in ('low', 'normal', 'urgent')),
  topic text not null check (topic in ('', 'positions', 'alerts', 'signals', 'reviews')),
  at timestamptz not null default clock_timestamp(),
  unique (user_id, kind, key));
create index bell_items_user_at on bell_items (user_id, at desc);

-- The server's own VAPID key pairs. The first one SECRET_KEY opens is in use; a changed SECRET_KEY adds another, and
-- browsers subscribed under the old one subscribe again.
create table push_keys (
  id int generated always as identity primary key,
  public_key text not null, -- base64url of the uncompressed P-256 point, as browsers take it
  private_key bytea not null, -- nonce‖AES-256-GCM of the scalar under SECRET_KEY, AAD 'push_keys'
  created_at timestamptz not null default now());

-- One browser on one device. It gets only items from after created_at.
create table push_subscriptions (
  id uuid primary key default gen_random_uuid(),
  user_id uuid not null references users on delete cascade,
  key_id int not null references push_keys on delete cascade,
  endpoint text not null unique, -- a push service's address for this browser (notify.ParsePushSubscription)
  p256dh bytea not null,
  auth bytea not null,
  name text not null, -- "iPhone, Safari"
  created_at timestamptz not null default clock_timestamp(),
  sent_at timestamptz, -- the last message the push service took
  error text); -- the last send's failure, null once one works
create index push_subscriptions_user on push_subscriptions (user_id);

-- The user's own Telegram bot, and the chat it writes to once connected.
create table telegram_links (
  user_id uuid primary key references users on delete cascade,
  token bytea not null, -- nonce‖AES-256-GCM under SECRET_KEY, AAD 'telegram:<user id>'
  token_hint text not null, -- "…wxyz"
  bot text not null, -- its username
  code text not null, -- what "Start" sends the bot, so the server knows the chat is the user's
  chat_id text,
  chat_name text,
  enabled boolean not null default false,
  since timestamptz not null default now(), -- items from before are never sent
  check (not enabled or chat_id is not null));

-- What a channel sends. No row: everything, and one message per item for email and Lark, grouped for push and Telegram.
create table notification_prefs (
  user_id uuid not null references users on delete cascade,
  channel text not null check (channel in ('email', 'lark', 'push', 'telegram')),
  topics text[] not null check (cardinality(topics) > 0 and topics <@ array['everything', 'positions', 'alerts', 'signals', 'reviews']),
  digest boolean not null,
  since timestamptz not null default now(), -- moved when a topic is added, so its past items are not sent
  primary key (user_id, channel));

-- Quiet hours, one setting for every channel.
create table notification_quiet (
  user_id uuid primary key references users on delete cascade,
  enabled boolean not null,
  from_minute int not null check (from_minute between 0 and 1439), -- in time_zone
  to_minute int not null check (to_minute between 0 and 1439),
  time_zone text not null, -- IANA, "Asia/Jakarta"
  urgent_through boolean not null default true,
  check (from_minute <> to_minute));

alter table notification_deliveries drop constraint notification_deliveries_channel_check;
alter table notification_deliveries add constraint notification_deliveries_channel_check
  check (channel in ('email', 'lark', 'push', 'telegram'));
