-- dibs:migration:rebuild_with_fk_off
create table issues_v2 (
  id text primary key,
  short_id text not null unique,
  project_id text not null references projects(id) on delete cascade,
  repository_id text references repositories(id) on delete set null,
  worktree_id text references worktrees(id) on delete set null,
  scope_kind text not null
    check (scope_kind in ('project', 'repository', 'worktree')),
  title text not null,
  description text not null default '',
  status text not null
    check (status in ('open', 'in_progress', 'blocked', 'deferred', 'done', 'cancelled')),
  priority integer not null default 3,
  assignee text not null default '',
  version integer not null default 1,
  claimed_at text,
  closed_at text,
  created_at text not null,
  updated_at text not null,
  issue_type text not null default 'task'
    check (issue_type in ('task', 'bug', 'feature', 'epic', 'chore', 'discussion')),
  acceptance_criteria text not null default '',
  external_key text not null default '',
  lease_generation integer not null default 0 check (lease_generation >= 0)
);

insert into issues_v2 (
  id, short_id, project_id, repository_id, worktree_id, scope_kind, title,
  description, status, priority, assignee, version, claimed_at, closed_at,
  created_at, updated_at, issue_type, acceptance_criteria, external_key, lease_generation
)
select id, short_id, project_id, repository_id, worktree_id, scope_kind, title,
  description, status, priority, assignee, version, claimed_at, closed_at,
  created_at, updated_at, issue_type, acceptance_criteria, external_key, lease_generation
from issues;

drop table issues;
alter table issues_v2 rename to issues;

create index idx_issues_project_status_priority
  on issues(project_id, status, priority, updated_at);

create index idx_issues_repo_status
  on issues(repository_id, status, updated_at);

create index idx_issues_worktree_status
  on issues(worktree_id, status, updated_at);

create index idx_issues_project_type_status
  on issues(project_id, issue_type, status);

create index idx_issues_external_key
  on issues(external_key);

CREATE TABLE discussions (
  issue_id           TEXT PRIMARY KEY REFERENCES issues(id) ON DELETE CASCADE,
  max_rounds         INTEGER NOT NULL DEFAULT 2 CHECK (max_rounds >= 1 AND max_rounds <= 3),
  max_note_bytes     INTEGER NOT NULL DEFAULT 8192 CHECK (max_note_bytes >= 256 AND max_note_bytes <= 32768),
  moderator          TEXT NOT NULL,
  moderator_kind     TEXT NOT NULL CHECK (moderator_kind IN ('owner', 'agent')),
  phase              TEXT NOT NULL CHECK (phase IN ('collecting', 'synthesis', 'closed')),
  current_round      INTEGER NOT NULL DEFAULT 1 CHECK (current_round >= 1),
  round1_revealed_at TEXT NOT NULL DEFAULT '',
  synthesis_note_id  TEXT NOT NULL DEFAULT '',
  created_at         TEXT NOT NULL,
  updated_at         TEXT NOT NULL
);

CREATE TABLE discussion_participants (
  issue_id    TEXT NOT NULL REFERENCES discussions(issue_id) ON DELETE CASCADE,
  participant TEXT NOT NULL,
  position    INTEGER NOT NULL,
  PRIMARY KEY (issue_id, participant)
);

CREATE TABLE discussion_notes (
  id         TEXT PRIMARY KEY,
  issue_id   TEXT NOT NULL REFERENCES discussions(issue_id) ON DELETE CASCADE,
  kind       TEXT NOT NULL CHECK (kind IN ('position', 'critique', 'synthesis')),
  round      INTEGER NOT NULL CHECK (round >= 0),
  author     TEXT NOT NULL,
  body       TEXT NOT NULL,
  byte_len   INTEGER NOT NULL CHECK (byte_len > 0),
  est_tokens INTEGER NOT NULL CHECK (est_tokens > 0),
  created_at TEXT NOT NULL,
  UNIQUE (issue_id, kind, round, author)
);

CREATE UNIQUE INDEX idx_discussion_synthesis_unique
  ON discussion_notes(issue_id) WHERE kind = 'synthesis';

CREATE INDEX idx_discussion_notes_issue_round
  ON discussion_notes(issue_id, round, created_at, id);
