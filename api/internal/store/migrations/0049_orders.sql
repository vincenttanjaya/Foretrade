-- Position management in the paper account (API contract "Exits and staged entries").
-- What hangs on a position beside its stop and whole-position target: scale-out targets, the break-even move and a
-- trailing stop with the best price it has seen. It lives in the position's own row, so whatever closes the position
-- (a sale, a stop, a liquidation, a reset) takes it along, and it changes in the same statement as the quantity.
alter table positions add column exits jsonb check (jsonb_typeof(exits) = 'object');

-- Limit and stop entries are buy/sell price alerts. They can carry the exits of the position they open, expire, and
-- belong to a group: 'oco' = one cancels the other, 'staged' = the steps of one position, bought at several prices.
alter table alerts
  add column exits jsonb check (jsonb_typeof(exits) = 'object'),
  add column expires_at timestamptz, -- null = good till cancelled
  add column group_id uuid,
  add column group_kind text check (group_kind in ('oco', 'staged')),
  add column group_step smallint check (group_step >= 1),
  add column group_size smallint check (group_size >= group_step),
  drop constraint alerts_status_check,
  add constraint alerts_status_check check (status in ('active', 'fired', 'failed', 'cancelled', 'paused', 'expired')),
  add constraint alerts_group_shape check ((group_id is null) = (group_kind is null) and (group_id is null) = (group_step is null)
    and (group_id is null) = (group_size is null)),
  add constraint alerts_entry_shape check ((exits is null and expires_at is null and group_id is null and status <> 'expired')
    or (trigger = 'price' and action in ('buy', 'sell')));
create index alerts_group on alerts (group_id) where group_id is not null;
create index alerts_expiry on alerts (expires_at) where status = 'active' and expires_at is not null;
