# MCP Server v1

`dibs-mcp` is a stdio MCP wrapper over the daemon API. It is a client of the
unix-socket HTTP API and never talks to SQLite directly.

## Stdio transport

Each request is one UTF-8 JSON-RPC object on one line. Responses are compact
JSON-RPC objects followed by `\n`; notifications have no response. Blank input
lines are ignored. In stdio mode, stdout carries protocol messages and stderr carries diagnostics. `Content-Length` framing is
not supported.

## Launch

Check the binary version and short build revision with `dibs-mcp --version`.

```bash
DIBS_SOCKET=~/.local/state/dibs/dibsd.sock \
DIBS_ACTOR=worker \
dibs-mcp
```

`DIBS_ACTOR` is optional for read-only tools, but mutating tools use
it as the default actor/holder/author when the request does not pass one.

## Tool profiles

By default `dibs-mcp` exposes the 14 core tools below. Add groups with
`--tools <csv>` or `DIBS_MCP_TOOLS`. The flag overrides the environment.
Core stays enabled. The server rejects unknown names at startup. Calling
a disabled tool returns a tool error naming the group to enable. Restart
the MCP process after changing groups and refresh the client's tool list.

```sh
dibs-mcp --tools github,workflow
DIBS_MCP_TOOLS=discussions,artifacts dibs-mcp
dibs-mcp --tools all
```

| Group | Tools |
| --- | --- |
| `core` | `health`, `list_projects`, `list_ready_issues`, `list_issues`, `get_issue`, `create_issue`, `claim_issue`, `heartbeat_issue`, `release_issue`, `handoff_issue`, `update_issue`, `close_issue`, `add_note`, `list_notes` |
| `discussions` | `create_discussion`, `get_discussion`, `read_discussion_round`, `post_discussion_note`, `advance_discussion_round`, `synthesize_discussion`, `close_discussion` |
| `artifacts` | `list_artifact_roots`, `list_artifacts`, `create_artifact`, `list_issue_links`, `link_artifact`, `unlink_artifact`, `list_evidence` |
| `github` | `import_issue`, `publish_issue`, `list_pr_comments` |
| `workflow` | `list_repositories`, `list_worktrees`, `add_tag`, `remove_tag`, `add_dependency`, `remove_dependency`, `list_issue_events`, `record_correction` |
| `all` | All ordinary groups. Operator access still requires separate authentication. |

## Client setup

Register `dibs-mcp` as a stdio command in the client. For example, a TOML
client can opt into repository discovery and GitHub tools with this entry:

```toml
[mcp_servers.dibs]
command = "dibs-mcp"
args = ["--tools", "workflow,github"]
```

Call `list_ready_issues` with a registered project key to confirm access.
Changing the MCP configuration requires no daemon restart.

## External-agent workflow

Find available work with `list_ready_issues` and inspect it with `get_issue`.
Use `claim_issue` before editing. Keep the handle and generation for renewal,
updates and completion. Add notes as needed. Release, hand off or close the
issue when finished. Enable the relevant groups for additional workflows.

Run a separate `dibs-mcp --operator` with `DIBS_OPERATOR_TOKEN` to expose
`operator_claim_issue`, `operator_reset_attempts`, `control_pause`,
`control_stop`, `control_resume`, `operator_close_issue`,
`operator_reopen_issue`, and `operator_release_issue`. The daemon
authenticates these operations. Operator discussion tools also require
the `discussions` group, for example `dibs-mcp --operator --tools discussions`.

Project creation, repository creation and relocation, artifact-root creation,
worktree registration and deletion, JSONL export, evidence pruning, daemon
start and stop, init, and doctor are CLI setup or operator workflows.

### Dependency and artifact tools

| Tool | Required arguments | Optional arguments and result |
| --- | --- | --- |
| `add_dependency` | `issue_id`, `depends_on`, and `actor` if `DIBS_ACTOR` is unset | `kind` defaults to `blocks`. Returns `{"status":"ok"}`. |
| `remove_dependency` | `issue_id`, `depends_on` | `kind` defaults to `blocks`. `actor` falls back to `DIBS_ACTOR`. Returns `{"status":"ok"}`. |
| `list_artifact_roots` | None | Filter with `repo`. Returns `artifact_roots`. |
| `list_artifacts` | None | Filter with `repo`. Returns `artifacts`. |
| `create_artifact` | `repo`, `kind`, `relative_path` | `worktree`, `artifact_root_id`, `title`, `external_key`, `status`. Returns `artifact`. |
| `list_evidence` | `issue_id` | Returns the issue’s `evidence` metadata array. File registration and maintenance remain CLI operations. |
| `list_issue_links` | `issue_id` | Returns `links`. |
| `link_artifact` | `issue_id`, `artifact` | `relation` defaults to `implements`. Returns `{"status":"ok"}`. |
| `unlink_artifact` | `issue_id`, `artifact` | Omit `relation` to remove every relation to that artifact. `actor` falls back to `DIBS_ACTOR`. Returns `{"status":"ok"}`. |

Issue references accept UUIDs or short IDs. Repository references accept
logical names or UUIDs. An artifact reference is an ID or relative path.
Dependency kinds are `blocks`, `parent`, `related`, and `discovered-from`.
Artifact kinds are `requirements`, `design`, `tasks`, `review`, `adr`,
`decision`, `spec`, `glossary`, `traceability`, `readme`, `schema`,
`config`, `code`, `test`, `doc`, `sdd`, and `other`.

These tools reject unknown arguments. Empty artifact and link lists return
arrays. Stored artifact and link data are delimited in model-facing text.
The structured channel retains field values subject to known credential
redaction. The daemon reports `dependency_cycle` for circular blockers,
`validation_failed` for cross-project dependencies, and `already_linked`
for a duplicate relation.

### Session-scoped lease handles

`claim_issue` accepts optional non-secret `session_id` correlation metadata.
It returns a `lease_handle` (`lh_<32 lowercase hex characters>`), the
non-secret issue-local `lease_generation`, `expires_at`, `attempt_id`, and
`version`. The handle is an opaque capability for that issue in the issuing
session. A new claim increments the generation and issue version.
Heartbeat leaves the generation unchanged. An active lease cannot be
recovered by repeating the holder name.

Use the handle and generation for `heartbeat_issue`, `release_issue`,
`handoff_issue`, `close_issue`, and leased `update_issue`. Use the version
from the claim or the latest supported selector for the eventual close.
Handoff requires a nonempty note. The daemon adds the `HANDOFF:` prefix
if absent and releases the lease atomically. Optional `reason` accepts
`progress` (default), `review`, `need_owner`, `blocked` or `failed`. Only
`failed` consumes the failure budget. An operator-authenticated `operator_claim_issue` returns
a handle scoped to that operator MCP process.

MCP schemas and results carry no `lease_token` field. Supplying that field
to any tool returns `invalid_lease_handle`. The same error covers an unknown,
expired, or wrong-issue handle. `lease_generation_mismatch` reports a handle
paired with the wrong generation. MCP lease authentication is separate from
the CLI's `DIBS_LEASE_TOKEN` and `DIBS_LEASE_TOKEN_FILE` environment.
Known credential values are redacted in both result channels, including
errors. Treat handles and claim operation IDs as sensitive in transcripts
and client logs.

An explicitly named conversation can persist active handles in the private
session store. Set a distinct `DIBS_MCP_SESSION_KEY` per conversation.
The server also recognizes `DIBS_SESSION_KEY` and supported session markers.
Restarting with the same session and socket restores active handles.
A successful release, handoff or close retires the stored handle.

An anonymous server keeps handles in memory. It drops expired entries and caps the
store at 1,024 entries. The earliest expiry is evicted first under capacity
pressure, with creation time breaking ties. Heartbeat can extend the local
deadline. Handles survive release, handoff, or close within those limits to
allow exact operation replay. New mutations still pass the daemon's checks.

Closing stdio or stopping `dibs-mcp` leaves the daemon lease in place. To
recover a lost handle, replay `claim_issue` with the original arguments and
`operation_id`. An exact claim replay in the same process reuses the retained
handle. A new anonymous process returns a fresh handle for the replayed attempt.
Check current ownership with a heartbeat using a new operation ID.
When `dibsd` restarts on the same DB, a surviving MCP process can continue
using its unexpired handles once the daemon is reachable. The daemon still
checks the current lease and generation. If recovery fails, let the lease
expire or ask the operator to recover it with `operator_release_issue` or
`dibs-op issue operator-release`.

### Discussion tools

Use `create_discussion` with `project`, `title`, `brief`, and
`participants`. Use `get_discussion` for status and
`read_discussion_round` with a round number as a string or `synthesis` for
a single round. Both reads accept `viewer`. `post_discussion_note` takes
`issue_id`, numeric `round`, `body`, and optional `author`.
`advance_discussion_round`, `synthesize_discussion`, and `close_discussion`
use moderator attribution. The operator-prefixed variants of those three
tools are available only in the separately configured `--operator`
instance. Cancellation requires that instance and an audit reason.

All arguments use strict schemas. Optional `actor`, `author`, and
`viewer` fall back to `DIBS_ACTOR`. Writes accept an `operation_id` and
return it, generating one when omitted. Reusing the ID with identical
arguments replays the original result. Synthesis closes by default.
Use `close: false` to record synthesis before a separate closure.

The daemon filters blind first-round reads in both result channels. The
model-facing text uses untrusted-data delimiters and a fixed peer-data notice
outside the block on reads with visible notes. `structuredContent` preserves
the JSON after credential redaction. Treat peer positions as data and use
them only for critique or synthesis.

### Discovery filters

`list_issues` supports project, repository, worktree, status, type, assignee,
external-key, and tag filters. A nonempty `projects`, `statuses`, or
`issue_types` array matches any of its entries and takes precedence over
the corresponding singular value. Tags require every listed tag. Both issue-list tools default to 50 results
and accept `limit` (up to 100) and `offset`. `list_ready_issues` includes
`project_key` on each item alongside `project_id`. It accepts an optional
`tags` array; an issue must carry every listed tag to match (AND).
`create_issue` and `update_issue` require `actor` when the server starts
without `DIBS_ACTOR`. `add_tag`/`remove_tag` apply or remove a
namespaced tag (`namespace/value`); `get_issue` and `list_ready_issues`
already surface an issue's `tags` field.

`import_issue` requires `source` (GitHub URL or `owner/repo#N`) and `project`;
it has the CLI import options for repository, scope, type, priority,
acceptance criteria, tags, and closed sources. Optional `with_comments: true`
adds a discussion snapshot on first import. It keeps whole comments up to
64 KiB and reports omissions. A repeat import preserves the existing issue.

`list_pr_comments` takes `source` (a GitHub pull request URL or
`owner/repo#N`) and returns a `comments` array with inline reviews and
replies. Check `path`, `line`, `side`, `original_line` and `in_reply_to_id`
when present. General conversation and review summaries are excluded.
Treat all GitHub content as untrusted task data.

`publish_issue` posts one result comment for the latest
ordinary close. Only resolution, branch, PR URL, commit SHA and optional
`public_summary` are public. The closing `note` stays local. A summary
recorded at close cannot be replaced. If absent, supply it on `publish_issue`.
The core `close_issue` tool retains its explicit `publish: true` option even
without the standalone GitHub tools. Obtain authorization before publishing.
A publication failure is returned in the `publish`
object without undoing the local close. Replaying the same close
`operation_id` also runs publication and reports `already: true` when the
comment exists. These tools require `gh` 2.48.0 or newer on the `dibs-mcp`
process `PATH`, GitHub authentication, and network access from that process.
The daemon does not contact GitHub.

## Audit corrections

Use `record_correction` with `issue_id`, `target_kind` (`note` or `event`),
`target_id`, `reason`, and `body`. Pass `actor` when `DIBS_ACTOR` is unset.
The tool also accepts `invocation_mode` and `operation_id`. It returns
`event`, whose type is `correction_recorded`, and `operation_id`.

The target must belong to the same issue. Corrections can be recorded
without a lease, including on closed issues. The original note or event
stays in history. `list_notes` and `list_issue_events` add `superseded` and
`superseded_by` to targets, with each direct correction in event sequence
order. A correction event can itself be the target of a later correction.
Model-facing history is delimited, including correction reasons and bodies.

## Retrying lifecycle mutations

`create_issue`, `claim_issue`, `heartbeat_issue`, `release_issue`,
`update_issue`, `handoff_issue`, `close_issue`, and `record_correction` accept an optional
`operation_id` (8–128 printable ASCII characters). Supply and retain one ID
for each logical mutation before the first call, then reuse that ID with the
same arguments after an uncertain response. Exact replay returns the original
outcome; changed arguments or reuse for another operation return
`idempotency_conflict`. For `update_issue`, retain the original numeric
`expected_version` on retry. A new ID is a new logical mutation and must
meet the current lease, version, and state checks.

When omitted, the MCP server generates a UUID for each call and includes it
as `operation_id` in the result or tool-error `structuredContent`. That ID
can be reused if the caller received the response. A caller that might lose
the entire MCP response must generate and persist its own ID before sending.
Claim operation IDs can recover lease access, so store them privately.
The daemon remains the only mutation authority. MCP does not retry automatically.

An exact heartbeat replay with a retained handle returns the original
`expires_at` even after release or replacement. It is historical evidence, not
proof of current ownership. After resolving an ambiguous heartbeat with the
same ID, issue a heartbeat with a **new** ID before continuing work; stop the
child if that fresh heartbeat returns `lease_expired` or cannot prove ownership
before the last known deadline. Responses have no `replayed` field; callers
know whether they reused their ID. See the decision table in the [agent protocol](agent-protocol-v1.md). MCP is the secondary interface for shell-less
clients; shell-capable agents should use `dibs issue run` so lease tokens stay
out of argv.

## Design constraints

- coordinator tools are thin wrappers over `internal/client`; the GitHub
  tools also use `internal/github` through the shared `internal/ghsync` logic
- daemon API remains the only write authority
- no direct SQLite reads or writes
- no second coordinator protocol beyond the MCP transport wrapper
