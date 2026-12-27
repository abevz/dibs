# Changelog

## Unreleased

## v0.6.0 — 2026-12-27

### Added

- **Standalone `dibs-tui` watch binary (`afc-229`).** Extracted the interactive Bubbletea/Lip Gloss board into a standalone `dibs-tui` executable so `dibs watch` stays responsive even on slow or stalled terminals while keeping `--once` and `--json` inside `dibs`. Release installers and Homebrew package all four binaries (`dibs`, `dibsd`, `dibs-mcp`, `dibs-tui`) in `dibs_full_<os>_<arch>.tar.gz`.
- **Interactive Evidence and Linked Artifacts in `dibs-tui` (`afc-235`).** The `Evidence` tab now lists both attached evidence and linked artifacts with keyboard navigation (`j`/`k`/`g`/`G`/`PgUp`/`PgDn`), bounded 256 KiB sanitized inline text preview (`Enter`), asynchronous external opening for screenshots and binaries (`Enter` / `o`), and OSC 52 path copying (`y`).
- **Private session lease store and audited `adopt` (`afc-228`).** Routine CLI commands (`claim`, `heartbeat`, `handoff`, `release`, `close`) store credentials in a private mode-`0700`/`0600` session store instead of printing raw lease tokens, auto-resolve `expected_version` and `lease_generation`, safely replay pending mutations, and support explicit audited `dibs issue adopt`.
- **Activity-driven lease renewal and conversation-keyed MCP recovery (`afc-226`).** Active issue commands and `dibs hooks renew` refresh leases on activity with rate limiting (`DIBS_RENEW_MIN_INTERVAL`), and `dibs-mcp` persists and recovers session handles only for explicitly keyed conversations.
- **Structured handoffs and `WAITING FOR OWNER` queue (`afc-230`).** Handoffs support structured reasons (`progress`, `review`, `need_owner`, `blocked`, `failed`) with automatic Git checkout context (`branch`, `commit_sha`, `dirty` state). Issues waiting on owner decisions appear in `dibs issue waiting`, `dibs watch --once` / `--json`, dashboard frames, and the `6:Owner` TUI slice.
- **Split attempt budgets and background lease expiry sweep (`afc-224`).** Replaced the single auto-attempt cap with a separate failure budget (default 3 failed or expired attempts) and fast-churn detector (5 consecutive short releases under 60s), materialized expired leases in the background in `dibsd`, and documented manual recovery when an issue is blocked by an attempt cap.
- **Explicit public close summaries (`afc-223`).** Separated internal `--note` from explicit `--public-summary`, bound GitHub publication to exact `close_event_id` and `closing_note_id`, and guarded published fields against secret leaks and concurrent local publishes.
- **Compact agent context surfaces (`afc-231`).** `dibs protocol` now serves a concise quick reference (<4 KiB) with offline subtopics (`recovery`, `operator`, `github`, `--full`); `dibs-mcp` defaults to a 14-tool core profile (<10 KiB wire schemas) with opt-in `--tools` / `DIBS_MCP_TOOLS` groups (`discussions`, `artifacts`, `github`, `workflow`, `all`); and `dibs issue ready --json` returns compact summaries by default (`--full` keeps full payloads).
- **Direct project inventory and batched board reads (`afc-234`).** Added read-only `GET /v1/projects/summary` and `GET /v1/issues/batch` endpoints so `dibs watch` refreshes without full-database `/v1/stats` scans.
- **GitHub issue discussion snapshots and PR review comments (`afc-173`).** `dibs issue import --with-comments` captures a bounded discussion snapshot on first import, and `dibs pr comments` reads inline GitHub review comments and replies (CLI and MCP).
- **Expanded `dibs watch` statistics and project jump (`afc-211`).** Expanded the statistics overlay with full project metrics and direct keyboard navigation to projects.
- **Supervised child atomic handoff (`afc-221`).** Children under `dibs issue run` can request an atomic handoff via `dibs hooks handoff` (carrying `--reason` and Git checkout context) and receive clean EOF on interactive terminals while preserving redirected stdin.
- **Canonical `dibs-backup` unit templates (`afc-233`).** Added `contrib/systemd/dibs-backup.*` and `com.abevz.dibs-backup.plist.in` while continuing to recognize existing legacy backup schedules in `dibs doctor`.

### Changed

- **Permanent expired operation tombstones (`afc-227`).** SQLite migration `0016_operation_tombstones.sql` enables a bounded hourly reaper in `dibsd` that scrubs expired operation payloads while keeping permanent replay-protection tombstones.
- **Operator `pause` vs `stop` semantics (`afc-230`, `afc-236`).** `pause` preserves TTL-bound holds, whereas `stop` refuses further renewals while keeping supervised `dibs issue run` children managed until clean handoff, finalization, or expiry.
- **Daemon, API, and CLI hardening (`afc-225`, `afc-232`, `afc-233`, `afc-234`).** Enforced strict bounded single-object JSON decoding across API handlers, moved close evidence hashing outside the SQLite writer lock, sampled lease mutation timestamps inside SQLite transactions, made background release checks explicit opt-in, split `CoordinatorStore` into narrow consumer interfaces with explicit SQLite contention and uniqueness errors, replaced global CLI options with per-invocation `App` state and a unified command catalog, and updated the Unix socket transport host name to `http://dibs`.

### Fixed

- **Lifecycle, concurrency, and portability fixes (`afc-214`, `afc-218`, `afc-219`, `afc-220`, `afc-221`, `afc-222`, `afc-236`).** Retired expired leases during uncredentialed issue updates; preserved existing leases when claim replay cannot publish token files; normalized handoff notes before replay and storage; kept supervised `dibs issue run` managing pending operator stops through renewal refusal, finalization, or expiry; preserved extended lease TTLs during activity renewal and reconciled stale local deadlines with the daemon; reconciled abandoned finalizations on new work; skipped unreadable individual session records during `dibs-mcp` startup while still rejecting unsafe stores; allowed OS-level ancestor symlinks (such as macOS `/var -> /private/var`) above the private session store root; and improved `dibs doctor` / revision warnings for unhealthy daemon responses.

### Upgrading from v0.5.3

SQLite migration `0016_operation_tombstones.sql` runs automatically when
`dibsd` v0.6.0 starts. Back up the database before upgrading.

`dibs update --restart` updates the three core binaries (`dibs`, `dibsd`,
and `dibs-mcp`). To also install `dibs-tui` for interactive `dibs watch`,
re-run the `v0.6.0` installer (`install.sh`), run `brew upgrade abevz/dibs/dibs`,
or extract `dibs-tui` from `dibs_full_<os>_<arch>.tar.gz` alongside `dibs`.
Existing installations using legacy `af-coordinator` database paths or
backup units continue to work. Verify version parity and daemon health
afterward with `dibs doctor`.

## v0.5.3 — 2026-12-21

### Added

- **Manual lease file ergonomics (`afc-212`).** Added `dibs issue claim --token-file <path>` (manual fallback to `dibs issue run`) writing an atomic mode-`0600` non-overwriting JSON lease file (`version`, `issue_id`, `lease_token`, `lease_generation`) with best-effort compensating `release` on write failure and no token output.
- **Structured `DIBS_LEASE_TOKEN_FILE` parsing (`afc-212`).** `heartbeat`, `release`, `handoff`, and `close` now derive `lease_generation` client-side from structured JSON lease files while rejecting malformed JSON, unknown versions, `issue_id` mismatches, or `--lease-generation` mismatches locally before RPC. Legacy plaintext token files remain supported with explicit `--lease-generation`, and Spec 015 server CAS is unchanged.

### Changed

- **All missing required flags reported at once (`afc-212`).** CLI validation now lists every missing required flag in a single deterministic error before any RPC.
- **Protocol pipeline warning (`afc-212`).** Documented the `cmd | grep && rm` pitfall without `pipefail` in both copies of `agent-protocol-v1.md`.

### Upgrading from v0.5.2

No SQLite schema migration is required. Run `dibs update --restart` to
install matching `dibs`, `dibsd`, and `dibs-mcp` binaries, then verify
version parity with `dibs doctor`.

## v0.5.2 — 2026-12-20

### Added

- **Project statistics overlay (`afc-209`).** Press `s` in `dibs watch`
  to open statistics for the current project or All projects. Switch
  between 7d, 30d, and All using the existing `GetStats` endpoint. Press
  Esc or `s` to close the overlay.

### Upgrading from v0.5.1

No SQLite schema migration is required. Run `dibs update --restart` to
install matching `dibs`, `dibsd`, and `dibs-mcp` binaries, then verify
version parity with `dibs doctor`.

## v0.5.1 — 2026-12-20

### Added

- **Searchable project picker (`afc-206`).** Press `p` in `dibs watch` to
  open the picker, filter projects by key or name, and select with the
  keyboard.
- **Bounded full-text issue search (`afc-207`).** Press `/` in `dibs watch`
  to search descriptions, acceptance criteria, tags, and visible notes
  through the daemon. Match indicators show which fields matched. Press
  `Ctrl+g` to widen to All projects / All. Unrevealed Round 1 positions
  never match.

### Upgrading from v0.5.0

SQLite migration `0015_issue_search_notes.sql` adds an index for generic
issue notes. Back up the database before running `dibs update --restart`
to install matching `dibs`, `dibsd`, and `dibs-mcp` binaries. Verify
version parity with `dibs doctor`.

## v0.5.0 — 2026-12-20

### Added

- **Rich read-only `dibs watch` TUI (`afc-204`, Spec 036).** The live Lip
  Gloss board uses a 40/60 master–detail split at widths of at least 110
  columns and stacked cards at 80×24, with `AdaptiveColor` and `NO_COLOR`
  support. Switch between `1:Active` (active leases and stale issues),
  `2:Ready` (from `ListReadyIssues`), `3:Done`, `4:Disc` (from the existing
  snapshot without per-row requests), and `5:All`. Use `p` to switch projects
  and `/` to search locally.

  Overview shows the full scrollable description, acceptance criteria, and
  last handoff. History shows all notes, groups attempts by explicit IDs or
  lease generations, collapses heartbeats, and preserves corrections and
  unknown events. Deps indexes forward and reverse edges in O(V+E), including
  terminal history. Use Space to expand Unicode branches to depth 3 with a
  64-node cap. Ancestor cycles use `↻`, shared paths use `↑`, and
  Enter/Backspace navigate the dependency stack. Evidence loads on demand
  through `ListEvidence`.

  Discussions have Brief, R1, R2, optional R3, Synthesis, and History tabs,
  with a daemon-authoritative Token Budget table, strict Round 1 blindness,
  and cache isolation by `(issueID, tab, viewer)`. The viewer comes from
  `--as <viewer>`, then `DIBS_ACTOR`, then `owner`.

  Switch tabs with `[`/`]` or, with Detail focused, `←`/`→` and `h`/`l`.
  Press `y` to copy the short ID via OSC 52 (`go-osc52/v2`). One fuzz-tested
  sanitizer at the client-to-model boundary strips ANSI/OSC/DCS/ESC
  sequences, C0/C1 controls, and Unicode bidi controls. The `--once` and
  `--json` output contracts and Spec 028 framing are preserved.

### Upgrading from v0.4.3

No SQLite schema migration is required. Back up the database before
upgrading, run `dibs update --restart` to install matching `dibs`,
`dibsd`, and `dibs-mcp` binaries, and verify version parity with
`dibs doctor`.

## v0.4.3 — 2026-12-20

### Added

- **Discussion issues (afc-190).** Bounded multi-agent deliberation via
  `issue_type=discussion` with an independent blind Round 1, a Round 2
  critique phase after automatic reveal, and an operator-gated moderator
  synthesis (`DIBS_OPERATOR_TOKEN`) that closes the discussion. Enforces
  round and note-size caps, peer-data untrusted framing outside
  `<dibs_untrusted_data>`, and per-round token budget reporting. Adds the
  `dibs discussion` CLI subcommands (`create`, `list`, `get`, `round`,
  `post`, `synthesize`, `cancel`), HTTP API routes, Go client methods,
  7 standard MCP tools, and 3 `dibs-mcp --operator` tools.

### Upgrading from v0.4.2

This release includes SQLite migration `0014_discussion_issues.sql`,
which rebuilds the `issues` table with foreign-key preservation to allow
`issue_type='discussion'`. Back up the database before upgrading, run
`dibs update --restart` to install matching `dibs`, `dibsd`, and
`dibs-mcp` binaries, and verify version parity with `dibs doctor`.

## v0.4.2 — 2026-12-14

### Fixed

- **Watch on human terminals (afc-202).** The live board, issue details
  and `dibs watch --once` follow the CLI terminal policy. Human terminals
  omit the agent notice and tags by default. Automated terminals retain
  them by default, and redirected text always includes them.

## v0.4.1 — 2026-12-09

### Fixed

- **CLI output on human terminals (afc-196).** Plain-text issue, note, and
  event reads omit the `<dibs_untrusted_data>` tags and notice on human
  terminals by default. Redirected stdout always retains the boundary,
  and automated or agent pseudo-terminals retain it in automatic mode.
  On a terminal, `DIBS_UNTRUSTED_DELIMITERS=always` forces the boundary,
  `auto` uses detection (the default), and `never` selects plain text.
  MCP text, SessionStart hooks, and recovery context retain their boundaries.

## v0.4.0 — 2026-12-08

### Breaking changes

- **MCP lease credentials (afc-125).** Claim tools return an in-memory,
  session-scoped capability handle (`lease_handle`, format `lh_<32hex>`).
  Pass it with `lease_generation` to lease-fenced MCP tools. MCP tool
  schemas and results have removed the raw `lease_token` field. Supplying
  that field fails closed with `invalid_lease_handle`. The server redacts
  known lease secrets from errors and both response channels, and
  `dibs-mcp` never reads `DIBS_LEASE_TOKEN`. After reconnecting, replay
  `claim_issue` with the original arguments and `operation_id` to obtain
  a fresh handle. A surviving MCP session can continue using an unexpired
  handle after `dibsd` restarts on the same database. See the
  [MCP handle contract](docs/mcp-server-v1.md#session-scoped-lease-handles).
- **Operator MCP tools (afc-123).** `operator_close_issue`,
  `operator_reopen_issue`, and `operator_release_issue` now require a
  separate `dibs-mcp --operator` session alongside the other operator
  tools. Configure `DIBS_OPERATOR_TOKEN` in the operator environment.

### Upgrading from v0.3.1

This upgrade requires no SQLite migration. Back up the database before
upgrading, then install matching `dibs`, `dibsd`, and
`dibs-mcp` binaries. Update MCP callers for the handle contract, restart
`dibsd` and your MCP clients, and run `dibs doctor` to verify version parity.
See [backups](docs/operations.md#backup) and
[release binary updates](docs/install.md#update-release-binaries).

### Added

- **Operator dispatch restrictions (afc-194).** Active pause and stop
  suppress dispatch through `ready`, `claim`, and `issue run`. Operators
  can use `--operator-override --reason` or MCP `operator_claim_issue`.
  `issue get` and `watch` show dispatch restrictions, and
  `control_changed` events refresh watch immediately.
- **Automatic attempt cap (afc-191).** `DIBS_MAX_AUTO_ATTEMPTS` defaults to
  `3` and accepts `0` to disable the cap. A capped issue moves to
  `blocked` with an `ATTEMPT CAP REACHED:` note and an
  `attempt_cap_reached` event. Watch shows `CAPPED`. Operators can reset
  attempts through HTTP or the CLI's `operator-reset-attempts` command,
  or call `operator_reset_attempts` from an operator MCP session.
- **Parallel agent recipe (afc-133).** Added the
  [external runner](contrib/examples/parallel-run.sh) and its
  [smoke test](contrib/examples/test-parallel-run.sh), a
  [documentation index](docs/README.md), and a
  [parallel execution guide](docs/parallel-agents.md) linking verified
  Claude Code, Codex, and plain CLI/tmux setups. A built-in `dibs swarm`
  is outside the product scope.
- **External-agent MCP workflows (afc-123).** Added `add_dependency`,
  `remove_dependency`, `list_artifact_roots`, `list_artifacts`,
  `create_artifact`, `list_issue_links`, `link_artifact`, and
  `unlink_artifact`. `list_issues` accepts multi-value project, status,
  and issue-type filters. Artifact-list repository filters escape query
  values.
- **Audit corrections (afc-97).** Append a typed `correction_recorded`
  event to supersede a note or event on the same issue without changing
  the original entry. Use `POST /v1/issues/{id}/corrections`,
  `dibs issue correct`, or MCP `record_correction`. History shows
  `[SUPERSEDED]` and the corrections, and watch labels correction events.
- **Doctor diagnostics (afc-195).** `dibs doctor` checks
  `dibs-mcp --version` parity and duplicate binaries, missing registered
  worktrees with scoped `dibs worktree prune` hints, and stale unleased
  `in_progress` issues. It groups stale `AGENTS.md` integration blocks by
  repository in text and `--json`.

### Changed

- **Untrusted text boundaries (afc-192).** MCP model-facing text, `hooks
  session-start`, recovery context, CLI text reads, and PTY-safe watch
  frames use per-response random-ID `<dibs_untrusted_data>` tags. The
  notice directs agents to treat the content as data. MCP
  `structuredContent` stays unwrapped.
- **Quiescence before completion (afc-193).** `dibs hooks complete`,
  `dibs issue close`, and the final close in `dibs issue run` reuse the
  afc-189 verified safe point also used for stop acknowledgement. Report
  activity through `dibs hooks activity` or `dibs hooks activity-hook`.
  See the [Claude Code hook configuration](contrib/hooks/claude-code/quiescence-hooks.json)
  and the [Codex coverage limits](docs/guides/codex.md#background-work-and-completion).

### Fixed

- **Failure handoff output (afc-136).** `dibs issue run` records the child
  exit code and up to 2 KiB and 40 lines per stream from stdout and stderr
  in failure `HANDOFF:` notes. It redacts `DIBS_LEASE_TOKEN` and
  `DIBS_OPERATOR_TOKEN` and accepts an optional `DIBS_REDACT_REGEX`.
  Successful runs attach no output tail.

## v0.3.1 — 2026-11-27

### Fixed

- `dibs update` from v0.2.0 failed with "CHANGELOG has no section between
  v0.2.0 and v0.3.0", because the v0.3.0 tag was cut without a CHANGELOG
  section. This release adds the missing v0.3.0 notes. The release workflow
  now fails when CHANGELOG.md at the tagged commit has no section for the tag.

## v0.3.0 — 2026-11-27

### Upgrading from v0.2.0

Back up the database before upgrading (`VACUUM INTO`, see
[operations](docs/operations.md#backup)) and install matching `dibs`,
`dibsd` and `dibs-mcp` binaries. Migration 0013 adds operator-control state.
Rolling back to v0.2.0 after the migration requires restoring the
pre-upgrade database backup together with the older binaries.

### Added

- Operators can pause, stop and resume enrolled agents by issue, repository,
  worktree or daemon-wide, through the CLI or a dedicated operator MCP
  instance (afc-189, [operator guide](docs/operator-control.md)).
- The Claude Code PreToolUse hook blocks new tool calls after pause or stop.
  Pause keeps the lease renewing. Stop records a handoff and releases the
  lease once the runtime confirms its work has stopped.
- Fresh heartbeats carry optional control metadata. During a daemon outage,
  a pause or stop that was already observed stays in effect until an
  explicit resume is confirmed. With no known restriction, the hook warns and
  leaves normal tool permissions in effect.

## v0.2.0 — 2026-11-26

### Upgrading from v0.1.0-rc.x

Run `dibs doctor` to locate older managed blocks, then re-run `dibs init` in
each registered checkout that needs it to update DIBS INTEGRATION v:2 to v:3.
For existing databases, follow the [upgrade runbook](docs/specs/024-handoff-evidence/upgrade-runbook.md)
when switching the live service to the new binaries.

### Added

- Lease holders can close, hand off, and release with `--expected-version
  latest`. Close uses the current version inside the write transaction.
  Numeric close conflicts report the current issue version and active lease
  generation. MCP close and handoff also accept `"expected_version": "latest"`
  (afc-188).
- Register and verify durable issue evidence with SHA-256 and revision
  binding. Issue reads, claims, and handoffs expose registered evidence. Close
  and publish can require verified evidence, and cleanup prunes redundant
  temporary sources under the documented retention rules (afc-186).

### Fixed

- The v:3 managed integration block and agent protocol explain when to delete
  a manual lease token file, how to retry after a failed lifecycle command, and
  how the owner can recover a lost token with audited operator commands
  (afc-187).
- Failed, cancelled, and incomplete `dibs issue run` calls retain the lease
  until expiry and record private recovery context for an explicit handoff
  (afc-185).
- The upgrade and rollback runbook validates lease inventory, takes a
  consistent SQLite backup, and holds database ownership during maintenance
  (afc-185, afc-186).

## v0.1.0-rc.6 — 2026-10-29

### Added

- `dibs stats --by actor` and `--top N`: normalized claim-owner outcomes, costly
  issues and a documented claim-without-progress indicator (afc-175).
- `dibs watch --interval <duration>` (default `5m`, minimum `2s`): the longest
  wait between full board refreshes when no coordinator event arrives
  (afc-182).

### Fixed

- `dibs watch` no longer makes the daemon re-read the whole database every
  ~2 s. The board long-polls the event cursor and reloads only on an event, at
  the earliest active lease expiry, on `r`, or after `--interval`. On a 15 MB
  database an open all-projects board dropped from ~8 MB/s reads and ~25%
  daemon CPU to ~100 B/s and under 1%. Board output is unchanged; the fix is in
  the CLI, so it works against an older running daemon (afc-182).
- Auto-started daemon logs are bounded in the state directory instead of growing
  beside the socket; verified stop cleans owned pid/legacy startup-log artifacts
  (afc-160).
- `dibs repo relocate` explains how to recover when the old path is already
  gone: temporarily link it back, with the exact `ln -s` command (afc-155).
- `dibs watch --once` output is locked down by a golden test: unpadded rows and
  one final newline (afc-157).

## v0.1.0-rc.5 — 2026-10-02

### Breaking changes — afc-142

**Migrate consumers before upgrading.**

- Installs expose only `dibs`, `dibsd`, and `dibs-mcp`. The `afctl`,
  `af-coordinatord`, and `afc-mcp` aliases and their deprecation warnings are
  removed. Upgrade installers remove only their own compatibility symlinks;
  independent executables or symlinks to other targets remain untouched.
- Legacy environment fallback is removed. `issue run` exports only canonical
  lifecycle metadata; update child scripts and private EnvironmentFile keys
  before upgrading, keeping token values private.

| Legacy name | Canonical replacement |
| --- | --- |
| `AF_COORDINATOR_DB` | `DIBS_DB` |
| `AF_COORDINATOR_SOCKET` | `DIBS_SOCKET` |
| `AF_COORDINATOR_LOG_LEVEL` | `DIBS_LOG_LEVEL` |
| `AF_COORDINATOR_ACTOR` | `DIBS_ACTOR` |
| `AF_OPERATOR_TOKEN` | `DIBS_OPERATOR_TOKEN` |
| `AF_LEASE_TOKEN` | `DIBS_LEASE_TOKEN` (prefer private `DIBS_LEASE_TOKEN_FILE`) |
| `AF_LEASE_GENERATION` | `DIBS_LEASE_GENERATION` |
| `AF_ATTEMPT_ID` | `DIBS_ATTEMPT_ID` |
| `AF_ISSUE_ID` | `DIBS_ISSUE_ID` |
| `AF_EXPECTED_VERSION` | `DIBS_EXPECTED_VERSION` |
| Installer `AF_COORDINATOR_REPO` | `DIBS_REPO` |

Consumer-context exports formerly named `AF_COORDINATOR_PROJECT` and
`AF_COORDINATOR_REPOSITORY` must also use `DIBS_PROJECT` and `DIBS_REPOSITORY`.

- The old daemon systemd unit template is retired. Existing legacy data and
  socket paths remain supported to preserve database identity. Backup unit
  names remain unchanged. No installer switches or restarts the live service.

The owner approved removal before v0.1.0 final on 2026-10-01, superseding the
original plan to remove aliases after v0.1.0. Known Aion Forge source already
uses canonical DIBS interfaces; the companion daily-check change migrates its
runner and create-form command to `dibs` and its actor to `DIBS_ACTOR`.

### Changed — afc-176

- `dibs init` migrates legacy integration blocks to canonical DIBS markers,
  removes stale generated blocks, preserves surrounding repository guidance,
  and remains idempotent. Dry-run migration is isolated from checkout state.

### Added — afc-177

- `dibs watch` shows a cross-project summary and a STALE lane for issues without
  a current lease. Keyboard navigation opens project boards and issue details
  read-only; `--once` keeps a scriptable snapshot.

### Added — afc-178

- `dibs update --check` compares installed/latest release versions, shows the
  intervening CHANGELOG with breaking changes first, and returns exit 0
  (current), 10 (update available), or 1 (failed). Prerelease installations
  follow prereleases; stable builds can opt in with `--prerelease`.
- `dibs update` verifies existing release checksums and atomically publishes
  all three canonical binaries in their existing installation directory,
  retaining previous binaries for offline `--rollback`. Breaking releases
  require confirmation or `--yes`; restarting dibsd separately requires
  confirmation or `--restart`. Neither operation touches coordinator storage.
- The daemon refreshes a local release cache at most daily; ordinary terminal
  commands show a cached notice after output, or in the watch footer, at most
  once daily per version. JSON, hooks, MCP and issue-run children suppress it;
  `DIBS_NO_UPDATE_NOTIFIER=1` opts out. Doctor reports cached updates alongside
  its existing CLI/daemon version mismatch check. No background auto-upgrade.

### Added and documented since rc.4

- `dibs stats` includes per-project status breakdowns (afc-174).
- README links a recorded GitHub issue import/publish demo using the published
  rc.4 binaries; current install commands now point to rc.5.
- Agent/operations guidance records the rc.4 round trips and MCP validation,
  reconciles completed packet status, and removes stale repository paths.
