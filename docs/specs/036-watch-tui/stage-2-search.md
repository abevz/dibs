# Stage 2 — Issue search (afc-207)

Base: `origin/main` at `7fa1afea2a74fc8642eaccd9ce37c2d10d0e0e35`.
Status: spec approved by the architect. Implementation and pull request are
authorized. Merge requires owner approval.

## Requirements

- **S1. Search.** Interactive `/` searches across projects for a literal,
  Unicode case-insensitive substring. Match the short ID, title, assignee,
  current lease holder, individual tags, description (brief for a discussion),
  acceptance criteria and accessible note bodies, including lifecycle,
  handoff and close notes. Return only issue IDs, distinct match classes in
  the order `id`, `title`, `assignee`, `holder`, `tag`, `desc`, `ac`, `note`,
  and a continuation cursor. Exclude excerpts, authors, note payloads,
  counters and totals.
- **S2. Blindness.** Search only publicly visible issue fields on a blind
  discussion. Discussion note bodies become eligible after durable Round 1
  reveal. Missing reveal metadata fails closed. Generic notes on discussions,
  event payloads, and viewer-owned blind data are excluded. Search output,
  match indicators and hints must be independent of hidden data for every
  caller, including a viewer or operator.
- **S3. Watch.** Search asynchronously with bounded pages and keep the current
  board selection and exact project/slice rules, including authoritative
  Ready. Show allowlisted match labels and distinguish incomplete results
  and errors from a completed zero. Offer one-key widening to All projects
  and All issues while keeping the query. A hint requires a known match outside
  the current scope and a successfully completed search. Preserve NO_COLOR,
  ANSI/bidi sanitation, [Spec 028](../028-untrusted-text-delimiting/design.md)
  and the existing `--once` and `--json` paths.

This PR supplies the reusable read-only search primitive for watch. `afc-124`
remains deferred, including exact-title search, duplicate arbitration,
`afctl`, MCP and its status transition.

## Design

### Request and page

- Use unprivileged `GET /v1/issues/search?q=...&limit=...&after=...`. Require
  valid UTF-8 and trim Unicode whitespace from `q`. The trimmed term must be
  1–256 bytes. Default `limit` to 200 when omitted and accept integer
  limits 1–200. When supplied, `after` must be a canonical lowercase UUID
  in hyphenated form. Invalid values return `validation_failed`. The cursor
  is an exclusive boundary even if its issue is gone. Operator credentials
  or a supplied viewer do not change the projection. Watch sends neither.
- A page examines up to `limit` candidate issues in ascending immutable
  `issues.id` order (ASCII/BINARY), starting strictly after `after`, or at
  the beginning when omitted. Emit `matches` in candidate order with
  `issue_id` and `matched_fields` on each hit. Emit `next_cursor` only if a
  candidate follows the window, using the last **examined** ID. An empty
  `matches` array can still have a continuation. A missing cursor ends a
  successful traversal. A failed or timed-out page returns an error with no
  result page. Continue with the same effective query and limit throughout
  a traversal. The cursor carries no query, count or snapshot state.
- Each page sees data at its own read time. Issue keyset order does not change
  with edits. Content and leases can change between pages, and inserts behind
  the cursor can be missed until the next traversal. An accepted watch
  snapshot that supersedes the current search starts a fresh traversal from
  the beginning for the effective query.

### Store and blindness

- Execute one parameterized SQL query per page under a request-derived
  deadline of about two seconds, covering iteration and cancellation.
  Use the issue ID index and materialize the candidate window or use an
  equivalent query barrier. One ID of lookahead determines whether to emit
  a cursor. Evaluate text predicates only on the examined candidates and
  use issue-scoped indexed `EXISTS` for tags and notes. Confirm the plan on
  real migrations and add a forward index on generic `notes(issue_id)`
  if needed. No FTS or text index. The candidate cap bounds issues and
  response size. Work on one issue's note history remains subject to the
  page deadline.
- Match with literal substring semantics after lowercasing both operands
  with `strings.ToLower` semantics, using an SQLite scalar registered with
  the existing modernc driver. Characters such as `%` and `_` are literal.
  Match the active holder at the page read time using the same lease
  predicate as `ListIssues`. Match one note or tag at a time.
- Compute `note` within a lazy SQLite `CASE`. For regular issues test
  generic note bodies as exposed by `ListNotes`. For discussion issues,
  reference `discussion_notes.body` only in the arm gated by matching
  discussion metadata whose `round1_revealed_at` is nonempty. Otherwise
  yield no note match. Derive no counts, sizes or search signals from
  hidden notes. Keep the blindness gate in the store and independent of
  all request identity and privileges.

### Interactive state

- Use a separate monotonic search request generation. Debounce edits for
  150 ms. Cancel the previous debounce and page request on edit, clear,
  application exit or a superseding accepted snapshot. Stamp timers and page results
  with the generation, including when a term recurs after another edit.
  Only advance the current traversal and continue through empty pages.
  Enter and the first Esc leave the query editor with the filter and current
  search intact. A subsequent Esc clears the applied query under the
  existing board rules. Reject an effective query over 256 bytes locally
  and show an explicit error without truncating the term or making an RPC.
- Drop prior-query labels and hints immediately on edit or clear. Display
  confirmed hits from the current traversal as partial while more pages
  remain. On failure expose an explicit search error, including for an
  unavailable endpoint or page timeout. Bound the rendered progress and
  error text to the viewport. Treat any received hits as incomplete, and issue
  no exact-zero claim or widening hint. Never fall back to per-issue note
  calls or a local note scan.
- Join hits by issue ID to the accepted board snapshot and filter the
  existing ordered slice projection without reordering it. Keep Ready in
  daemon order and maintain off-filter selection and existing focus/tab
  rules. Do not treat absence from an incomplete search as proof that an
  open issue fails the query. After complete success, show a widening hint
  when the current projection is empty and a matched issue would become
  visible in All projects / All. An issue present only in the Ready snapshot
  cannot trigger this hint. `Ctrl+g` has no binding in the base
  watch model. Use it in the board and query editor to widen both filters,
  keeping the query and reusing its current search generation.
- Confirming a different project in the picker revalidates the applied
  query once through the existing debounce and generation. Canceling the
  picker, selecting the same effective scope by key or ID, and selecting a
  project with an empty query leave search generation unchanged. Search
  remains global and the board preserves the slice and focused detail.
- Render match labels from the fixed enum allowlist. Sanitize all display
  strings and errors before styling, apply the existing Spec 028 escaping
  and framing, and keep machine IDs and cursors separate from display
  values. Fit badges and search status in the existing terminal bounds.

## Tasks

- [x] Implement and verify the store query and GET contract. Cover literal
  and Unicode matching, every match class, fixed order, active lease expiry,
  validation, cancellation, bounded query plans and keyset traversal with
  empty pages, lookahead and no duplicates on stable data.
- [x] Verify blindness through store and daemon tests. Compare identical
  complete projections before and after adding hidden matching content,
  including a public title match that remains `title`-only. Exercise regular,
  operator and viewer requests, missing metadata, excluded generic discussion
  notes and event payloads, and a positive `note` result after live reveal.
- [x] Integrate the typed client with interactive watch only. Test edit,
  clear, exit, debounce and snapshot races, including ABA and stale pages.
  Cover partial/error states, known outside-scope hints, widening in edit
  mode, authoritative Ready/order and off-filter behavior. Assert no
  per-issue note reads or fallback and unchanged one-shot goldens.
- [x] Verify terminal bounds, ANSI/bidi and Spec 028 escaping for query,
  labels and errors, and NO_COLOR. Record focused and full checks.
- [ ] Record the independent implementation verdict as a separate DIBS artifact.

## Verification

- The one-shot text and JSON goldens and the Spec 028 frame tests passed
  before and after the implementation.
- Store tests on real migrations checked all match classes, literal wildcard
  characters, Unicode matching, cancellation and paging across 601 issues.
  The query plan used the issue ID index and issue-scoped note indexes.
  Tests against the daemon's Unix socket compared complete responses before
  and after a hidden submission, confirmed a note-only match after the
  normal reveal route and verified the explicit page timeout.
- Watch tests covered stale timers and pages, cancellation on a new snapshot,
  partial results, terminal bounds and scope changes. A real watch PTY at
  80×24 on a scratch daemon verified note-only search, Ready, the scope hint,
  Ctrl+g, clearing and overlength validation.
- Formatting, `git diff --check`, `go build ./...`, `go vet ./...` and
  `go test -race ./...` passed. Implementation is ready for independent review.
- The Ready-only regression reproduced the false hint before the fix and
  passed afterward alongside the ordinary widening test. The focused race
  tests, build, full race suite and vet passed on the fix.
