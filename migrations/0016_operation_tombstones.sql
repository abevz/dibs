-- 0009 constrained status to 'completed'. Rebuild without changing any
-- committed outcomes. The create target is a project, so retain its result's
-- short ID separately when the payload is scrubbed.
create table operations_new (
  operation_id     text primary key,
  operation_kind   text not null,
  target_id        text not null,
  actor            text not null default '',
  fingerprint      text not null,
  status           text not null check (status in ('completed', 'expired')),
  outcome_json     text not null default '{}' check (status != 'expired' or outcome_json = ''),
  created_at       text not null,
  retain_until     text not null,
  created_short_id text not null default ''
);

insert into operations_new
  (operation_id, operation_kind, target_id, actor, fingerprint, status, outcome_json, created_at, retain_until)
select operation_id, operation_kind, target_id, actor, fingerprint, status, outcome_json, created_at, retain_until
from operations;

drop table operations;
alter table operations_new rename to operations;

-- Never walk the accumulating tombstones to find the next batch.
create index idx_operations_retain_until
  on operations(retain_until) where status = 'completed';
