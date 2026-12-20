# Review

Status: **SDD review PASS — awaiting owner approval before implementation**.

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
- [ ] Owner approval to implement, including approval of the mockups.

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
- [ ] Owner visual approval of both layouts and all tab examples.

## Implementation and delivery

- [ ] PR 1 implementation and verification complete.
- [ ] PR 2 implementation and verification complete.
- [ ] PR 3 implementation and verification complete.
- [ ] Final independent review and delivery evidence recorded.
