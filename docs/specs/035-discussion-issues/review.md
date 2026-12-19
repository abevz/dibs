# Review

Status: **Implemented and verified (T1–T6 complete); ready for owner PR merge.**

## Pre-approval and delivery checklist

- [x] Reconciled against baseline (`24c4573`, rebased on `origin/main` `745fa57`):
      `issues`, `notes`, `migrations/`, `internal/store/sqlite/`,
      `internal/api/`, `cmd/dibs/`, `internal/mcp/`, `internal/untrusted/`.
- [x] Covers blind Round 1 visibility & side-channel closure, round/size caps,
      moderator role, closure rules, data-not-instructions boundary, and
      per-round size/token cost reporting.
- [x] Owner approval of `requirements.md`, `design.md`, and `tasks.md`.
- [x] Implementation and tests (`T1`–`T5`).
- [x] Real 3-CLI demo and final verification (`T6`).

## What shipped

- **T1 (Schema, core, store):**
  - `internal/store/sqlite/sqlite.go`: `-- dibs:migration:rebuild_with_fk_off`
    pre-transaction FK-off rebuild path with mandatory `PRAGMA foreign_key_check`
    before commit and post-migration `PRAGMA foreign_keys = 1` check.
  - `migrations/0014_discussion_issues.sql`: rebuilds `issues` to allow
    `issue_type = 'discussion'` while preserving all columns and 5 indexes, and
    creates `discussions`, `discussion_participants`, and `discussion_notes`.
  - `internal/core/discussion.go`: domain DTOs, validation (2–8 unique slugs,
    disallowing `owner` as participant, `max_rounds` 1..3, `max_note_bytes`
    256..32768, synthesis cap up to 65536, brief cap 32768, non-whitespace UTF-8
    validation), and deterministic token estimation (`ceil(utf8_bytes / 4)`).
  - `internal/store/sqlite/discussions.go` & `issues.go`: transactional
    lifecycle, global reveal barrier, side-channel closure (`ready`, `claim`,
    `CreateNote`, `ListNotes`, blind Round-1 event redaction, `PATCH` type/status
    guards, `CloseIssue` / `OperatorCloseIssue` / `OperatorReopenIssue` guards),
    `operation_id` replay, and authoritative budget accounting.
- **T2 (HTTP API and Go client):**
  - `internal/api/discussions.go` & `daemon.go`: 7 `/v1/discussions*` routes with
    128 KiB `http.MaxBytesReader`, `DisallowUnknownFields`, EOF check, operator
    bearer validation, and non-echoing errors.
  - `internal/client/discussions.go`: symmetric client methods with optional
    operator bearer forwarding.
- **T3 (CLI `dibs discussion`):**
  - `cmd/dibs/cmd_discussion.go`, `main.go`, `args.go`, `help_commands.go`,
    `help_metadata.go`: `create`, `status`, `post`, `read`, `advance`,
    `synthesize`, `close`, per-round budget table, Spec 028 untrusted-data
    delimiting, fixed peer-data notice outside the delimiter, and raw `--json`.
- **T4 (MCP parity):**
  - `internal/mcp/discussion_tools.go`, `server.go`, `control.go`: 7 ordinary
    tools (`create_discussion`, `get_discussion`, `read_discussion_round`,
    `post_discussion_note`, `advance_discussion_round`, `synthesize_discussion`,
    `close_discussion`) + 3 `--operator`-only tools
    (`operator_advance_discussion_round`, `operator_synthesize_discussion`,
    `operator_close_discussion`), strict schemas, auto-generated `operation_id`,
    `toolReturnsUntrustedText` allowlist, and peer-data notice outside the
    delimiter.
- **T5 (Docs and protocol sync):**
  - Synchronized `docs/agent-protocol-v1.md` and `cmd/dibs/agent-protocol-v1.md`
    (verified byte-identical), plus `docs/mcp-server-v1.md`, `docs/api-v1.md`,
    and `docs/schema-v1.md`.

## T6: Real 3-CLI deliberation demo (sanitized evidence)

Executed on an isolated scratch daemon (`DIBS_DB`, `DIBS_SOCKET`, scratch `HOME`,
and scratch `DIBS_OPERATOR_TOKEN`; live daemon untouched; scratch directory
deleted after verification).

- **Participating CLIs (3 distinct agent CLIs):**
  - `claude` — Claude Code `2.1.352` (`claude -p --tools "" --no-session-persistence`)
  - `codex` — OpenAI Codex CLI `codex-cli 0.178.0` (`codex exec --sandbox read-only --ephemeral`)
  - `agy` — Antigravity CLI `1.6.1` (`agy --disable-slash-commands --output-format text -p`)
- **Real engineering question:** *"Per-participant write capability tokens for `dibs` discussions in v2?"* (`demo-2`, `--rounds 2`, `--max-note-bytes 4096`, `--moderator owner`).
- **Verified protocol checkpoints (all PASS):**
  1. **Startup & migration:** `dibs health --json` reported
     `latest_migration: "0014_discussion_issues.sql"`, `integrity_verified_at_startup: true`.
  2. **Pre-reveal operator cancellation (`demo-1`):** `dibs discussion close demo-1 --resolution cancelled --as owner --reason "..."` closed `demo-1` with `phase: "closed"`, `revealed: false`, `status: "cancelled"`.
  3. **Blind Round 1 & side-channel checks (`demo-2`):**
     - After `claude` posted Round 1 (`1369 B`, `343 est_tokens`):
       - `dibs discussion read demo-2 --round 1 --as codex --json` returned
         `blind: true, revealed: false, your_submitted: false, submitted_count: 1, notes: []` with Round-1 bytes/tokens omitted from `budget`.
       - `dibs discussion read demo-2 --round 1 --as claude --json` returned
         `blind: true, revealed: false, your_submitted: true, submitted_count: 1, notes: []`.
       - `dibs issue ready --project demo --json` returned `[]`.
       - `dibs issue note list demo-2 --json` returned `[]`.
       - `dibs issue claim demo-2 --actor claude --json` failed with `validation_failed`.
       - `dibs issue events list demo-2 --json` logged `actor: "blind_participant"`,
         `event_type: "discussion_note_added"`, `payload_json: "{\"kind\":\"position\",\"round\":1}"` (zero author, body, or size leakage).
       - Duplicate Round-1 submission by `claude` failed with `version_conflict`.
  4. **Automatic reveal & delimited Round 2:**
     - After `codex` (`1177 B`) and `agy` (`1036 B`) submitted Round 1, the 3rd
       post atomically returned `revealed: true, phase: "collecting", current_round: 2`.
     - Redirected `dibs discussion read demo-2 --round 1 --as claude` emitted the
       fixed standing peer-data notice outside `<dibs_untrusted_data id="...">`.
     - All 3 CLIs independently critiqued the revealed Round-1 notes and posted
       Round 2 (`claude`: `1103 B`, `codex`: `850 B`, `agy`: `827 B`); the 3rd
       post atomically transitioned to `phase: "synthesis"`. Extra Round-2 posts
       were rejected with `version_conflict`.
  5. **Moderator authorization, synthesis, budget reporting & auto-close:**
     - Unauthenticated `dibs discussion synthesize demo-2 --as owner` returned
       `403 forbidden`.
     - Operator-authenticated synthesis tagged disagreements explicitly with
       `[fact]` (settled against `migrations/0014_discussion_issues.sql` and
       same-UID file semantics), `[prediction]`, and `[value]`, plus agreed
       points and open questions for the owner, and atomically closed `demo-2`
       (`status: "done"`, `phase: "closed"`).
     - `operator-reopen` returned `validation_failed`; second synthesis returned
       `version_conflict`.
     - `dibs watch --once --project demo` showed `READY (0)`, `ACTIVE LEASES (0)`,
       wrapped in `<dibs_untrusted_data>`.
     - MCP binary smoke verified 7 ordinary discussion tools under `dibs-mcp`
       and 10 tools (including 3 `operator_*` tools) under `dibs-mcp --operator`.
     - **Zero automatic actions triggered:** scratch DB contained only `demo-1`
       (`cancelled`) and `demo-2` (`done`), generic `issue note list demo-2`
       remained `[]`, and the repository worktree had zero unexpected edits.

### Recorded per-round budget from `demo-2`

| Item | Notes | UTF-8 Bytes | Est. tokens (`ceil(bytes/4)`) |
|---|---:|---:|---:|
| Brief | — | 1229 | 308 |
| Round 1 (`position`) | 3 (`agy` 1036 / `claude` 1369 / `codex` 1177) | 3582 | 897 |
| Round 2 (`critique`) | 3 (`agy` 827 / `claude` 1103 / `codex` 850) | 2780 | 696 |
| Synthesis (`owner`) | 1 | 3200 | 800 |
| **Total written** | **7** | **9562** | **2393** |
| **Cumulative input (est.)** | — | — | **6440** |
| **Cumulative output (est.)** | — | — | **2393** |

## Verification commands

- `gofmt -w .`
- `go build ./...`
- `go test ./...`
- `cmp docs/agent-protocol-v1.md cmd/dibs/agent-protocol-v1.md`
- `git diff --check origin/main`

## Scope and alignment

Implementation matches `requirements.md` (`R1`–`R8`) and `design.md` with no
ungrounded behavior. Follow-up considerations (such as optional per-participant
capability tokens in v2) remain intentionally deferred to owner judgment.
