# Tasks

Status: **Approved by owner; T1–T6 complete and verified (awaiting owner PR merge).**

All implementation work runs on a separate branch/worktree, uses scratch daemons
and databases (`DIBS_DB`/`DIBS_SOCKET`) for verification, and ships with tests
against real embedded migrations.

- [x] **T1. Schema migration, core domain types, and store invariants (R1–R5, R7).**
  - Add `-- dibs:migration:rebuild_with_fk_off` handling to `Migrate()` in
    `internal/store/sqlite/sqlite.go` with mandatory `PRAGMA foreign_key_check`
    and post-migration `PRAGMA foreign_keys = 1` verification; add upgrade test
    on a populated pre-0014 database (with existing issues, notes, tags, leases,
    evidence, and control rows).
  - Add `migrations/0014_discussion_issues.sql` rebuilding `issues` to allow
    `issue_type = 'discussion'` and creating `discussions`,
    `discussion_participants`, and `discussion_notes`.
  - Add domain types, validation, caps, token estimation (`ceil(utf8_bytes/4)`),
    and operation kinds in `internal/core/discussion.go` and update
    `core.IssueTypes`.
  - Implement transactional store methods in `internal/store/sqlite/discussions.go`
    (create, get, read round, post note with auto-reveal/auto-advance, advance,
    synthesize with atomic close, explicit close, budget calculation, and
    `operation_id` replay).
  - Guard `readyIssueEligibilityPredicate`, `claimIssueAttempt`,
    `createIssueAttempt`, `updateIssueAttempt`, `CreateNote`, `ListNotes`,
    `closeIssueAttempt`, `OperatorCloseIssue`, and `OperatorReopenIssue` against
    discussion bypasses.
  - Unit & integration tests in `internal/store/sqlite/discussions_test.go`:
    blind Round 1 (before/after own post, spoofed viewer, auto-reveal on final
    post, early advance reveal), side-channel checks (`notes`, `events`,
    `ListReadyIssues`, `ClaimIssue`), round/size/uniqueness/participant caps,
    `operation_id` replay & conflict, moderator vs operator authorization,
    closure & no-reopen guards, and deterministic budget calculation.

- [x] **T2. HTTP API and Go client (R1–R7).**
  - Implement `/v1/discussions*` routes and handlers in
    `internal/api/discussions.go` with `http.MaxBytesReader` (128 KiB),
    `DisallowUnknownFields`, EOF check, operator bearer auth, and non-echoing
    error responses; wire in `internal/api/daemon.go`.
  - Add client methods in `internal/client/discussions.go` (including operator
    auth forwarding).
  - API & client tests covering status codes (`201`, `200`, `400`, `403`, `404`,
    `409`), ingress byte limits, blind reads, operator-only cancel/owner
    moderator paths, and idempotent replay.

- [x] **T3. CLI `dibs discussion` command group and help catalog (R1–R8).**
  - Implement `cmd/dibs/cmd_discussion.go` (`create`, `status`, `post`, `read`,
    `advance`, `synthesize`, `close`) with `--brief` file / `--brief-text`,
    `--body` / `--body-file` (including `-` stdin), `--as`, `--json`, and
    per-round budget table rendering.
  - Wire top-level dispatch in `cmd/dibs/main.go`, help metadata in
    `help_commands.go` / `help_metadata.go`, and Spec 028 untrusted-text
    wrapping (`cli_read_text.go` + fixed peer-data notice).
  - Verify `dibs issue get`, `dibs issue list`, `dibs stats`, and `dibs watch`
    render `discussion` issues safely without leaking blind Round 1.
  - CLI tests covering flags, help output, TTY vs redirected untrusted-data
    delimiting (including delimiter lookalikes), raw `--json`, blind reads,
    caps, and closure.

- [x] **T4. MCP server parity and untrusted-data framing (R2, R4–R8).**
  - Implement `internal/mcp/discussion_tools.go` and wire into
    `internal/mcp/server.go`: ordinary tools (`create_discussion`,
    `get_discussion`, `read_discussion_round`, `post_discussion_note`,
    `advance_discussion_round`, `synthesize_discussion`, `close_discussion`)
    and `--operator`-only tools (`operator_advance_discussion_round`,
    `operator_synthesize_discussion`, `operator_close_discussion`).
  - Register all discussion tools in `toolReturnsUntrustedText`, enforce strict
    schemas (`additionalProperties: false`), auto-generate `operation_id`, and
    verify credential redaction and non-echoing errors.
  - MCP tests verifying ordinary vs `--operator` isolation, blind Round 1 across
    both `content[0].text` and `structuredContent`, delimiter wrapping, and
    caps/closure.

- [x] **T5. Protocol, API, MCP, and schema documentation sync (R8).**
  - Update `docs/agent-protocol-v1.md` and `cmd/dibs/agent-protocol-v1.md`
    (keeping both copies identical for `protocol_test.go`), `docs/mcp-server-v1.md`,
    `docs/api-v1.md`, and `docs/schema-v1.md`.
  - Run `gofmt -w .`, `go build ./...`, and `go test ./...`.

- [x] **T6. Real 3-CLI deliberation demo and review artifact (R6, R7, R8).**
  - On a scratch daemon (`DIBS_DB` / `DIBS_SOCKET`), run one real architecture
    or engineering question through at least 3 distinct agent CLIs (e.g.,
    `claude`, `codex`, `agy` or `dsh`):
    1. Create a `discussion` issue with `--rounds 2` and a real brief.
    2. Run blind Round 1 independently across all 3 CLIs; verify pre-reveal
       `read --round 1` returns zero peer notes.
    3. Verify automatic reveal after the 3rd submission; run Round 2 critiques.
    4. Post moderator synthesis tagging disagreements `fact` / `prediction` /
       `value` with evidence for facts, agreed points, and open questions for
       the owner; confirm automatic close (`status = done`) and reported
       per-round byte/token sizes.
    5. Confirm zero automatic actions were triggered (no unintended issues,
       claims, or file edits).
  - Record sanitized verification evidence in `docs/specs/035-discussion-issues/review.md`.
