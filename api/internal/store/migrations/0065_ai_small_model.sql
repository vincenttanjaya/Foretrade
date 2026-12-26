-- AI settings: a second model for short routine jobs ('' = the main one), and
-- one fixed reasoning effort for every call beside on and off.
alter table ai_settings add column small_model text not null default '';
alter table ai_settings drop constraint ai_settings_effort_check;
alter table ai_settings add constraint ai_settings_effort_check
  check (effort in ('', 'on', 'off', 'low', 'medium', 'high', 'xhigh'));
