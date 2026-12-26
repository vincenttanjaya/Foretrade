-- A paper account on perp exchange rules isn't liquidated while one of its positions has no live price: what the account
-- is worth is unknown then. Since when that is so, for the user to see. null = it is checked as usual.
alter table accounts add column liquidation_paused_at timestamptz;
