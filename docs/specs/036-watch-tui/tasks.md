# Tasks

Canonical delivery order for `afc-204` against `origin/main` `62eea52`.
Start implementation after architect review and owner approval of this packet.
Land each PR before proceeding to the next. Requirements refer to
[requirements.md](requirements.md); package boundaries and UX refer to
[design.md](design.md).

## PR 1 — Core shell, safety, live updates, Overview and History

- [x] **T1.1 (R1)** Establish golden coverage first for `runWatch` in
  `cmd/dibs/cmd_watch.go`, `internal/watch/RenderOnce` and the existing
  snapshot path. Capture text, raw JSON, project filtering and Spec 028
  framed/unframed text with fixed time. Confirm the baseline before
  refactoring the interactive path.
- [x] **T1.2 (R1–R3, R5)** Move interactive Bubble Tea behavior into
  `internal/watch/model.go` and `view.go`. Keep the CLI entrypoint thin
  and preserve one-shot paths. Implement the ≥110-column 40/60 split and
  80×24 stacked cards with stable selection, tab, scroll and filters.
  Implement slices and all documented bindings. Reserve slice 4, keep
  All at 5, and promote the pinned go-osc52 module to direct in `go.mod`.
- [x] **T1.3 (R2, R5)** Add `internal/watch/sanitize.go` and
  `sanitize_test.go`. Apply ingress sanitizer to text exactly once,
  use x/ansi for layout widths/truncation, preserve Spec 028 frame
  boundaries, and verify OSC 52 contains only the validated selected ID.
  Add `FuzzSanitizeDisplayText`.
- [x] **T1.4 (R4, R5)** Implement `internal/watch/live.go` with a
  fakeable read-only Source. Capture recent-event cursor, load projects/
  all issues/authoritative Ready, use one ≤4000 ms long poll, 300 ms
  dirty debounce, 60 s default full resync, lease-expiry wakeup and
  capped exponential reconnect with STALE. Add 150 ms detail debounce,
  bounded viewer-keyed LRU, `requestGen` checks and off-filter behavior.
- [x] **T1.5 (R6, R7)** Add Overview and pure `BuildTimeline` in
  `internal/watch/timeline.go`. Use generic `ListEvents` and
  `ListNotes`, explicitly key attempt groups, collapse heartbeat counts,
  display corrections and retain unknown event type names. Prove History
  renders no Round-1 peer identity, body, bytes or estimated tokens and
  never reads discussion notes through either discussion endpoint.
- [x] **T1.6 Verification (R1–R7)** Check unchanged goldens, fuzz ingress,
  test pure `Update` with fake client/time for resize and refresh state,
  Ready order, filters, stale responses, disconnect/recovery and silent
  expiry. Verify Overview and timeline cases including blindness. Check
  80×24, wide split and OSC 52 over SSH; format touched Go files, build,
  run the full suite and record the results before delivery.

## PR 2 — Deps and Evidence

- [x] **T2.1 (R8)** Add `internal/watch/deps.go`. Index full issue snapshot
  forward/reverse adjacency in O(V+E), including terminal blocking
  history, parent/children, related and discovered-from. Implement lazy
  expansion and missing-ID fallback, max depth 3, 64-node cap with notice,
  ancestor-path cycles versus shared nodes, and exact
  `(issueID, tab, scrollOffset)` stack restoration.
- [x] **T2.2 (R2, R4, R9)** Add `internal/watch/evidence.go` and Source
  `ListEvidence` reads for the selected tab. Show kind, review status,
  both paths, SHA-256/commit/diff hashes, human-readable size and timestamps
  through sanitized, generation-checked LRU detail rendering.
- [x] **T2.3 Verification (R2, R4, R8–R9)** Test terminal edges,
  complete-snapshot zero-call expansion, one coalesced missing-ID lookup,
  cycles versus diamonds, both limits, off-filter stack restoration,
  evidence errors, sanitized metadata and invalidated requests. Format
  touched Go files, build, run the full suite and record delivery evidence.

## PR 3 — Discussions and blindness

- [x] **T3.1 (R5, R10)** Activate slice 4 in `internal/watch/model.go`
  and `view.go` from existing discussion rows. Show basic issue fields
  and optional cached viewer-specific phase/round badge without row
  fetches or another list read.
- [x] **T3.2 (R2, R4, R7, R10)** Add `--as` parsing in
  `cmd/dibs/cmd_watch.go` and `internal/watch/discussion.go` for
  viewer resolution, debounced `GetDiscussion`, viewer-scoped
  `(issueID, tab, viewer)` cache and guarded lazy round reads. Implement
  Brief, R1, configured R2/R3, Synthesis and History with the daemon
  budget table. While blind, never request R1 round notes or cache peer
  positions, and suppress peer sizes and aggregate cost. Keep History
  independent of discussion notes and maintain read-only access.
- [x] **T3.3 Verification (R1–R2, R4–R5, R7, R10)** Test viewer precedence,
  zero extra row/list calls, blind counts and viewer status, absence of peer
  author/body/bytes/tokens, zero blind R1 round calls, revealed rounds and
  synthesis, budget fidelity, viewer/tab cache isolation, stale responses,
  and zero writes or forwarded operator token. Recheck History isolation and
  text framing/sanitizer on discussion views. Format touched Go files,
  build, run the full suite and record delivery evidence.

## Stage 2 — Project picker (afc-206)

- [x] **T4.1 (R11–R12)** Add the local project picker and preserve the board
  and one-shot contracts. Verify picker input, scope and focus, snapshot
  updates, scrolling and resizing, terminal safety and zero picker RPCs.
- [x] **T4.2 (R11–R12)** Record the architect's independent implementation
  review and the formatting, diff check, build, race suite and vet evidence
  in `review.md`.

## Stage 2 — Full statistics overlay (afc-211)

- [x] **T5.1 (R13)** Render all default statistics sections, including the
  responsive, ordered All projects table and empty data.
- [x] **T5.2 (R14)** Add scrolling and project selection, preserve the
  keyboard and request boundaries, and document the controls.
- [x] **T5.3 (R1–R2, R13–R14)** Verify metric fidelity, navigation, compact
  and wide layouts, safety and snapshot compatibility. Record the checks
  and scratch terminal results in `review.md`.
