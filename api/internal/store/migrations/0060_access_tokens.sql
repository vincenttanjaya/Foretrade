-- Foretrade from a terminal (contract "Access tokens" and "POST /mcp"): the tokens a user makes for a program such as
-- the Codex CLI, and the paper orders such a program drafted, each placed at most once.

create table access_tokens (
  id uuid primary key default gen_random_uuid(),
  user_id uuid not null references users on delete cascade,
  name text not null,
  token_hash bytea not null unique check (length(token_hash) = 32), -- SHA-256; the token itself is shown once and never stored
  hint text not null, -- its last four characters, to tell two apart
  scope text not null check (scope in ('read', 'paper')), -- paper: reads, and changes to the paper account
  created_at timestamptz not null default now(),
  expires_at timestamptz not null,
  last_used_at timestamptz); -- to the minute
create index access_tokens_user on access_tokens (user_id, created_at);

-- A token ends with what it stood for: a changed password (by the user, an admin or the environment) and a disabled
-- account delete it, whoever makes the change and in the same transaction. Enabling the account does not bring it back.
create function drop_access_tokens() returns trigger language plpgsql as $$
begin
  delete from access_tokens where user_id = new.id;
  return null;
end $$;
create trigger users_drop_access_tokens after update of password_hash, disabled_at on users for each row
  when (old.password_hash is distinct from new.password_hash or new.disabled_at is not null)
  execute function drop_access_tokens();

-- A paper order a program previewed. Only the token that drafted it can place it, before expires_at and once.
create table paper_drafts (
  id uuid primary key default gen_random_uuid(),
  token_id uuid not null references access_tokens on delete cascade,
  user_id uuid not null references users on delete cascade,
  input jsonb not null,           -- paper.OrderRequest: the size in units, so what was shown is what fills
  price double precision not null, -- the fill shown
  created_at timestamptz not null default now(),
  expires_at timestamptz not null,
  trade jsonb);                   -- the fill, once placed
create index paper_drafts_token on paper_drafts (token_id, created_at);
create index paper_drafts_user on paper_drafts (user_id);
