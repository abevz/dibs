# Review

Status: **Implemented and verified (PR 1–3 complete; final independent review PASS)**.

Baseline: `origin/main` at `62eea52` (`v0.4.3`). Coordinator issue: `afc-204`.

## Pre-approval reconciliation

- [x] Fact 1. Verified batched dependency population for issue, list and
  Ready reads, including omission of server reverse edges for terminal
  blockers. The design derives complete history from forward edges.
- [x] Fact 2. Verified discussion list/type filtering, issue-only list
  fields, viewer validation and fallback, and read-only discussion
  transactions with computed budget.
- [x] Fact 3. Verified generic notes exclusion for discussion issues and
  anonymous Round-1 event shape. PR 1 includes History non-leakage coverage.
- [x] Fact 4. Verified authoritative Ready eligibility/order, richer issue
  detail fields, in-place heartbeat telemetry, explicit attempt IDs/generations
  and existing OSC 52 dependency.
- [x] Recorded owner-approved PR sequence, one-shot compatibility, terminal
  safety, layout, live refresh, selection and keyboard UX.
- [x] Recorded dependency bounds and cycle/diamond invariant, evidence
  fields, viewer-scoped discussion reads and strict blindness.
- [x] Recorded Stage 1 exclusions and zero new server APIs.
- [x] Architect review of requirements, design, tasks and baseline references.
- [x] Owner approval to implement, including approval of the mockups.

## Architect review verdict

**PASS** against `origin/main` at `62eea52`. The architect verified all four
API facts and their line citations. The three-PR split and Stage 1 boundaries
align with owner decisions. All five mockup groups were verified, including
the 118-column split, both exact 80×24 compact cards and the corrected Deps
diamond indentation. The packet contains zero Go code changes.

## Mockups to review

- [x] Wide split (118 columns, 40/60 content panes), slice keys, search,
  disconnect status, off-filter selection and footer.
- [x] Two 80×24 stacked cards, including Enter and Esc navigation.
- [x] History attempt grouping, heartbeat summary, corrected handoff and
  unknown event.
- [x] Deps tree, cycle versus shared node, and navigation breadcrumb.
- [x] Discussion view in blind and revealed states, including budget tables.
- [x] Owner visual approval of both layouts and all tab examples.

## Implementation and delivery

- [x] PR 1 implementation and verification complete.
- [x] PR 2 implementation and verification complete.
- [x] PR 3 implementation and verification complete.
- [x] Final independent review and delivery evidence recorded.

## PR 1 verification evidence

- `gofmt -w .`, `go build ./...` and `go vet ./...` completed successfully.
- `go test -race ./...` passed, including one-shot text/JSON goldens, Spec 028
  terminal bounds, viewer-safe History, explicit attempt grouping, full-text
  scroll, stale detail replies and live refresh/recovery.
- `go test -fuzz=FuzzSanitizeDisplayText -fuzztime=5s ./internal/watch/...`
  passed.
- PTY smoke with a scratch daemon verified compact/wide resize, scrolling to
  the end of Description and STALE-to-LIVE reconnect. A loopback SSH PTY
  received the exact OSC 52 sequence for the selected short ID.
- `git diff --check` passed. `go mod tidy -diff` reported only existing
  indirect annotations for other direct imports. `go.sum` is unchanged and
  PR 1 does not import `atotto/clipboard`. Smoke checks used a private
  temporary database and Unix socket.

## PR 2 verification evidence

- `gofmt -w .`, `go build ./...`, `go vet ./...`, and
  `TMPDIR=/tmp go test -race ./...` passed.
- Deps tests cover all edge directions, terminal links, bounded expansion,
  cycle versus shared-node markers, coalesced missing-node reads, and exact
  navigation restoration. Evidence tests cover lazy reads, cache invalidation,
  stale replies, sanitized metadata and scrollable paths.
- Tests exercised arrow, Vim and bracket tab shortcuts in both layouts and
  preserved the one-shot/JSON goldens and the Spec 028 frame bounds. A PTY
  smoke check with an isolated daemon confirmed tab switching, dependency
  expansion and jump, off-filter Evidence rendering and Backspace.
- `git diff --check origin/main..HEAD` passed. `go.mod` and `go.sum` match
  the base. No Go source imports `atotto/clipboard`.

## Final independent review

**PASS** across PR 1 (#160), PR 2 (#161), and PR 3 (`ec0167a`). All tasks
`T1.1`–`T3.3` are complete and requirements `R1`–`R10` are satisfied.
The packet adds zero daemon APIs, external Go modules, or
`atotto/clipboard` imports. The full `TMPDIR=/tmp go test -race ./...`
suite and documented PTY smoke checks passed.

## PR 3 verification evidence

- `gofmt -w .`, `go build ./...`, `go vet ./...`, and
  `TMPDIR=/tmp go test -race ./...` passed.
- Tests cover viewer precedence, list projection without extra RPCs, dynamic
  tab routing, viewer-scoped cache and stale replies, blind-response
  sanitization, History isolation, daemon budget fidelity, and Spec 028
  framing at 80×24 and 118×24. The one-shot text and JSON goldens still pass.
- A PTY smoke check with an isolated daemon exercised blind R1, reveal, R2,
  synthesis, budget and History. The proxy recorded 18 watch requests, all
  GET without operator authorization. Discussion requests used the explicit
  viewer and never called a round endpoint.
- `git diff --check origin/main..HEAD` passed. `go.mod` and `go.sum` match
  the base. No Go source imports `atotto/clipboard`.

## Stage 2 — Project picker (afc-206)

- Review author: `dibs-architect`. **PASS** for implementation commit
  `eddbfb4e921e3e92963f73b45c3ee07fa446e315`. The architect reported no
  code findings and passed the targeted uncached race run
  (`go test -race -count=1 ./internal/watch -run 'Test.*(Picker|Selection|DelimitsFrames|AppearanceAndNoColor)'`).
- Formatting, `git diff --check`, `go build ./...`, `go vet ./...`, and
  the full `go test -race ./...` passed. The full race retry used the
  normal `umask 022` after the initial run inherited `077` and failed a
  runtime directory mode assertion. The final result is in `afc-206.race.log`
  and `afc-206.race.exit`.
- An isolated PTY at 80×24 verified startup project scope, search, Esc,
  Enter and quit. The invalid event cursor on a database without issue
  events also reproduced on the base commit. The picker smoke used a
  scratch database seeded with one issue event.
- Publication is via a pull request. Merge requires owner approval.

## Stage 2 — Full statistics overlay (afc-211)

- R13–R14 use the existing read-only report. CLI and watch share project
  ordering, inventory share and percentile formatting. The table keeps its
  seven-day counts when the flow period changes. The modal owns its cursor
  and Enter applies the selected project through the picker’s scope logic.
- New tests initially failed against the summary view. They now pass for
  report values, empty samples, compact and wide columns, scrolling across
  45 projects, resize, jump with search, stale rows and pending reads.
  Tests cover colored output, NO_COLOR, ANSI and bidi controls, Spec 028
  framing, dashboard state and the existing one-shot text and JSON contracts.
- A terminal smoke test with scratch-installed binaries and an isolated
  HOME, database and socket passed at 80×24 and 120×24. It exercised the
  report against the same data as `dibs stats`, all three periods, Esc,
  Enter with a search active, scoped statistics, `s`, `--once` and `--json`.
- `gofmt -l cmd internal` was clean. `git diff --check`, `go build ./...`,
  `make vet`, `make lint`, `go test ./...` and `go test -race ./...` passed.
  Lint reported zero issues using a private temporary directory after the
  first invocation encountered a busy runner lock.
- Independent review is tracked on the delivery revision. Merge requires
  owner approval.
