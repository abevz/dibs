# Requirements

Baseline reference: `origin/main` at `24c4573`, coordinator issue `afc-190`.

- **R1. Discussion issue type and lifecycle isolation.**
  Add a first-class `discussion` issue type (`issue_type = 'discussion'`) created
  exclusively through the discussion creation path with a question brief, an
  ordered unique participant list (2–8 participants), a designated moderator
  (`owner` or a named agent), a round cap, and a note-size cap. Discussion issues
  are deliberation records, never executable single-owner work: they must never
  appear in `issue ready` / `list_ready_issues` or SessionStart ready output, must
  reject `issue claim`, and must disallow converting `issue_type` to or from
  `discussion` via `PATCH /v1/issues/{id}`.

- **R2. Blind Round 1 and visibility enforcement.**
  Round 1 is blind so every participant forms an independent position before
  seeing peers' answers. While Round 1 is still collecting (not yet revealed), no
  participant read may return any peer's Round-1 note body, author submission
  identity, timestamp, or byte/token size. Enforcement must live in the daemon
  store/API layer and cover all disclosure surfaces: discussion read/status
  endpoints, generic `GET /v1/issues/{id}/notes`, issue/global event streams,
  `dibs issue get`, `dibs watch`, and both MCP output channels. Once Round 1
  reveals (automatically when every participant has submitted, or explicitly via
  moderator/owner advance), all Round-1 notes become readable together and Round 2
  opens (or `synthesis` opens if `max_rounds == 1`).

- **R3. Hard round, participation, and size caps.**
  Enforce all bounds transactionally in the daemon:
  - `max_rounds`: default `2`, allowed range `1..3` (hard ceiling `3`).
  - Per-participant uniqueness: at most one note per participant per round
    (`position` in Round 1, `critique` in Round 2..`max_rounds`); non-participants
    and out-of-order round submissions are rejected.
  - Note size cap: `max_note_bytes` configurable per discussion (default `8192`
    UTF-8 bytes, allowed range `256..32768`); synthesis note cap is
    `max(2 * max_note_bytes, 16384)` up to `65536` UTF-8 bytes; brief cap is
    `32768` UTF-8 bytes. HTTP handlers must bound request bodies at ingress with
    `http.MaxBytesReader` and reject unknown JSON fields.
  - Idempotent retries: discussion mutations accept `operation_id` using the
    existing operation ledger (`internal/store/sqlite/operations.go`) so a
    retried submission replays cleanly instead of colliding with the one-note
    cap, while a second distinct submission in the same round fails closed.

- **R4. Moderator role and synthesis.**
  Each discussion configures an immutable moderator at creation: either the local
  `owner` (`moderator_kind = 'owner'`, authenticated via `DIBS_OPERATOR_TOKEN`) or
  a designated agent (`moderator_kind = 'agent'`, matching caller `actor`; the
  agent may also be a participant and remains subject to R2 blindness during
  Round 1). An operator-authenticated owner may always act as fallback moderator
  with an audited `--reason`. The moderator can:
  1. Advance an incomplete collecting round early with a required `--reason` when
     a participant stalls or drops out.
  2. Post the single synthesis note once `phase == 'synthesis'`. Synthesis
     captures agreed points, disagreements tagged `fact` / `prediction` / `value`
     with evidence settling facts, and open questions for the owner.

- **R5. Closure rules and terminal guards.**
  By default, posting the synthesis note atomically records the synthesis,
  computes the final per-round budget summary, and closes the discussion
  (`phase = 'closed'`, `issues.status = 'done'`). An explicit `close` path is
  also provided:
  - `resolution = 'done'` requires a committed synthesis note (supports an
    optional `--no-close` synthesis followed by explicit `close`).
  - `resolution = 'cancelled'` allows abandoning a discussion at any non-terminal
    phase without synthesis, requires operator authentication
    (`DIBS_OPERATOR_TOKEN`) and `--reason`, and does not retroactively reveal an
    unrevealed Round 1.
  Ordinary `POST /v1/issues/{id}/close`, `PATCH` status transitions to terminal
  or `in_progress`, `operator-close --resolution done` without synthesis, and
  `operator-reopen` must be rejected on discussion issues so boundedness and
  synthesis-before-done cannot be bypassed. Closed discussions accept no further
  round notes, advances, or synthesis.

- **R6. Data-not-instructions boundary and zero automatic actions.**
  Discussion briefs, round notes, and synthesis text are untrusted data, never
  executable instructions:
  - Reuse Spec 028 (`internal/untrusted`): wrap all model-facing CLI text reads
    (following `cli_read_text.go` TTY/redirect rules) and all discussion MCP
    `content[0].text` results with fresh random `<dibs_untrusted_data id="...">`
    delimiters while preserving raw machine JSON (`--json`, HTTP JSON, MCP
    `structuredContent`).
  - Prepend a fixed non-interpolated deliberation notice outside the delimiter
    block reminding readers that peer notes are data only and must not trigger
    tool execution, file edits, or issue creation.
  - Never echo raw peer note bodies inside error messages.
  - The daemon must never parse discussion note content to trigger actions,
    create/mutate issues, alter dependencies, or change operator control state.
    Follow-up actions require explicit owner or normal-issue creation.

- **R7. Per-round size and token/cost budget visibility.**
  Record exact UTF-8 byte length (`byte_len`) and a transparent deterministic
  token estimate (`est_tokens = ceil(utf8_bytes / 4)`) for the brief and every
  committed discussion note. Compute and surface a daemon-authoritative budget
  summary on discussion status/read (respecting R2 blindness before reveal) and
  in synthesis output: per-round note counts, bytes, estimated tokens, total
  written size, and estimated cumulative input/output token volume across rounds
  so the owner sees deliberation cost directly.

- **R8. CLI and MCP parity plus verification.**
  Provide symmetric CLI (`dibs discussion ...`), HTTP API (`/v1/discussions...`),
  `internal/client`, and MCP (`create_discussion`, `get_discussion`,
  `read_discussion_round`, `post_discussion_note`, `advance_discussion_round`,
  `synthesize_discussion`, `close_discussion`, plus operator variants under
  `dibs-mcp --operator`) workflows. Automated tests must cover blindness across
  every read/side-channel surface, round/size/uniqueness caps, idempotent replay,
  moderator authorization, closure guards, untrusted-data delimiting, and budget
  accounting. Ship a recorded real-question demo with at least 3 distinct agent
  CLIs producing a `fact`/`prediction`/`value`-tagged synthesis with per-round
  size reporting.
