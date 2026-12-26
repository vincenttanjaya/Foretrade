-- Notifications that arrive, or say they did not: a queue with retries, each channel's health, the daily "still
-- watching" message, the server's own pulse, and what is known of its backups (contract "Notification channels").

-- One message to one channel, or for push to one device. Queued in the transaction that claims its items in
-- notification_deliveries, so a crash at any point leaves it here.
create table notification_outbox (
  id uuid primary key default gen_random_uuid(),
  user_id uuid not null references users on delete cascade,
  channel text not null check (channel in ('email', 'lark', 'push', 'telegram')),
  device_id uuid references push_subscriptions on delete cascade, -- push: which one; what waits for a removed device goes with it
  title text not null,
  body text not null,
  path text not null check (path like '/%'),
  tag text not null, -- the item's id, "<kind>:<row id>", or "digest:<first item's id>"
  urgency text not null check (urgency in ('low', 'normal', 'urgent')),
  happened_at timestamptz not null, -- its newest item
  due_at timestamptz not null, -- when it should have gone out: from here it is late, then too old
  state text not null default 'queued' check (state in ('queued', 'sending', 'sent', 'failed', 'expired')),
  attempts int not null default 0,
  maybe int not null default 0, -- tries that may have arrived: a crash or a lost connection before the answer
  next_at timestamptz not null,
  lease_until timestamptz, -- sending: after this the process that had it is dead
  error text, -- the last failure, as the service put it
  finished_at timestamptz,
  check ((channel = 'push') = (device_id is not null)),
  check ((state = 'sending') = (lease_until is not null)));
create index notification_outbox_open on notification_outbox (next_at) where state in ('queued', 'sending');
create index notification_outbox_user on notification_outbox (user_id, channel, due_at);
create index notification_outbox_device on notification_outbox (device_id) where device_id is not null;

-- How each channel is doing. For push the devices have their own (push_subscriptions); this row is all of them.
create table notification_health (
  user_id uuid not null references users on delete cascade,
  channel text not null check (channel in ('email', 'lark', 'push', 'telegram')),
  sent_at timestamptz, -- the last message the service took
  failed_at timestamptz,
  error text, -- the last failure, in words the user can act on
  fails int not null default 0, -- in a row
  paused_until timestamptz, -- the service asked to wait (Retry-After)
  primary key (user_id, channel));
alter table push_subscriptions add column failed_at timestamptz, add column paused_until timestamptz;

-- Which items went where is all it says from now on; how each went is in the queue.
alter table notification_deliveries drop column error;

-- Who gets the daily "still watching" message. No row: off.
create table notification_alive (
  user_id uuid primary key references users on delete cascade,
  since timestamptz not null default now());

-- When the alert and stop checks last all worked. A gap is time in which nothing was watched.
create table server_pulse (
  id int primary key default 1 check (id = 1),
  at timestamptz not null);

-- What scripts/backup.sh reports, so the app can say when the last one is old. The files are not in the app's reach.
create table backup_runs (
  id bigint generated always as identity primary key,
  at timestamptz not null default now(),
  ok boolean not null,
  nightly boolean not null default false, -- by compose's backup service, which is then expected every day
  bytes bigint);
create index backup_runs_at on backup_runs (at desc);
