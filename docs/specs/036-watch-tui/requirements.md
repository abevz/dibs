# Requirements

Baseline: `origin/main` at `62eea52` (`v0.4.3`). Coordinator issue: `afc-204`.

## Stage 1

Delivery is strictly sequential within this packet: PR 1 ships the core shell,
safety, live updates, Overview and History. PR 2 adds Deps and Evidence. PR 3
activates Discussions and adds its detail views, budget and blindness checks.

- **R1. Snapshot compatibility (PR 1).** Lock the existing `dibs watch --once`
  and `dibs watch --json` output and Spec 028 framing with golden tests before
  refactoring the interactive path. Keep the existing snapshot path, filtering
  and raw JSON contract isolated. Preserve the Spec 028 outer text delimiter
  when `shouldWrapCLIRead(...)` is true.
- **R2. Terminal text boundary (PR 1).** Sanitize display data once on ingress
  from client to interactive model, before Lip Gloss styling. Strip ANSI
  CSI/OSC/DCS/ESC sequences and C0/C1 controls. Preserve LF only in multiline
  fields and replace standalone controls and line breaks with spaces in
  single-line fields. Strip Unicode bidi controls U+061C, U+200E, U+200F,
  U+202A–U+202E and U+2066–U+2069. Use `github.com/charmbracelet/x/ansi`
  for terminal display width and truncation. Exercise the boundary with a
  Go fuzz test. Keep Stage 1 reads unprivileged and free of daemon writes.
- **R3. Adaptive master–detail (PR 1).** At widths of at least 110 columns,
  split the available content width 40/60 between list and detail. Below 110,
  show stacked List and Detail cards with Enter/Esc navigation, including at
  80×24. A resize preserves selected issue ID, active tab, per-issue/tab
  scroll offsets, slice, project scope and search.
- **R4. Live reads and stable selection (PR 1).** Load projects, all issues,
  authoritative Ready and recent events. Maintain one `WatchEvents` long
  poll with `wait_ms <= 4000`, coalesce event dirty IDs for 300 ms, and do
  a 60 s default full resync plus an independent next-lease-expiry wakeup.
  Preserve the last good data and show `STALE` during disconnects, with
  exponential retry capped at 30 s. Debounce lazy details by 150 ms, bound the
  LRU and discard superseded asynchronous replies using monotonic
  `requestGen`. A selected issue that leaves the active filter remains open
  with `off-filter` until cursor movement or another explicit selection.
- **R5. Slices and keyboard navigation (PR 1, slot 4 activated in PR 3).**
  Use `1` Active, `2` Ready in daemon order from `ListReadyIssues`, `3` Done
  (`done`/`cancelled`, newest `updated_at` first), `4` Discussions (reserved
  through PR 2), and `5` All in `updated_at DESC` order from `ListIssues`.
  Active includes issues with active leases (`[ACTIVE ...]`) and stale
  non-terminal issues (`in_progress` without an active lease, or an issue
  with an expired lease). Silent expiry keeps the issue visible in Active
  and changes its badge to `[STALE ...]`.
  `p` selects all projects or a project key and
  respects the startup `--project` scope. `/` searches local `short_id`,
  title, assignee, holder and tags with responsive filtering at 300–500 issues.
  `Esc` exits search cleanly and clears it when requested. Support `[`/`]`
  for detail tabs, `Tab` for split focus, `j`/`k` or arrows to move or scroll,
  `g`/`G` for top/bottom, `PgUp`/`PgDn` or `Ctrl+u`/`Ctrl+d` for pages,
  `Enter`/`Esc` for open/back, `r` for refresh, `?` for help and
  `q`/`Ctrl+c` to quit. `y` copies the selected `short_id` using
  `go-osc52/v2` and shows transient feedback such as `Copied afc-204`.
  Do not import or use `atotto/clipboard`.
- **R6. Overview (PR 1).** Show status/lane, priority, project, issue type,
  assignee/holder, active lease TTL, advisory PID@host, dispatch
  block/suppression, version, created/updated/closed timestamps, tags,
  description, acceptance criteria and last handoff summary.
- **R7. History (PR 1).** Build a stable timeline with pure
  `BuildTimeline(events []core.Event, notes []core.Note, issue core.Issue) []TimelineItem`.
  Collapse heartbeat noise by default, with a count summary. Group lifecycle
  events only by explicit `attempt_id` or `lease_generation`. Mark corrections
  from `Superseded`/`SupersededBy`, and retain unknown event type names
  verbatim subject to display sanitization. An unrevealed Round 1 must expose
  no peer submission identities, bodies, byte sizes or token sizes in
  History. History never consumes discussion round notes.
- **R8. Dependencies (PR 2).** Show Blocked by, Blocks and any Parent/Children,
  Related or Discovered from edges with terminal history. Build reverse
  adjacency in O(V+E) over the complete snapshot without per-row RPCs. Fetch a
  referenced node lazily through `GetIssue` only if absent. Expand upstream
  and downstream trees to depth at most 3 and cap at 64 rendered nodes.
  Report truncation explicitly. Use the current `ancestors` path to detect
  cycles (`↻ cycle`) and earlier sibling-branch visibility to detect shared
  nodes (`↑ see above`). Enter pushes issue ID, tab and scroll offset onto
  `navStack`. Backspace restores that tuple even when off-filter.
- **R9. Evidence (PR 2).** Load the selected Evidence tab lazily with
  `ListEvidence`. Show kind (screenshot, log, review or integration), review
  status (PASS or FAIL), path and source path, short SHA-256, commit SHA, diff
  hash, human-readable size, created timestamp and pruned timestamp. Apply the
  ingress boundary and the same generation and cache rules as other details.
- **R10. Discussions (PR 3).** Activate slice `4` from existing discussion
  rows in the full issue list, with no extra list or per-row discussion reads.
  Show short ID, status, title and updated timestamp, with a phase/round badge
  only if already cached for the viewer. Provide Brief, R1, configured R2/R3
  (hard cap 3), Synthesis and History tabs. Resolve a non-empty viewer from
  `--as`, then `DIBS_ACTOR`, then `owner`. Load discussion detail lazily for
  the selected issue. Every detail cache key includes `(issueID, tab, viewer)`.
  In blind Round 1, do not call `ReadDiscussionRound(..., "1", ...)` or cache
  peer positions. Show counts and the viewer's own submission status. Show only
  Brief metrics and the blind R1 note count in the budget. After reveal, show
  the daemon's Brief, per-round counts, UTF-8 bytes and token estimates
  (`ceil(B/4)` per entry), per-participant breakdown, Synthesis, Total written
  and Cumulative input/output. Reads leave discussion state and budget intact.

## Stage 2 — Project picker (afc-206)

- **R11. Interactive project scope.** Open a compact picker with `p`.
  Offer All projects first and list projects by key with a deterministic
  tie-breaker. Start on the current scope, including a startup key or ID.
  Match case-insensitive substrings of sanitized keys, names and the
  All projects label.
- **R12. Modal input and layout.** Accept text and Unicode Backspace,
  Up/Down or Ctrl+p/n, Enter to apply and Esc to cancel. Enter with no
  match does nothing. Keep dashboard selection, scope, search and slice
  on cancel, and use the existing off-filter behavior on apply. Keep the
  cursor visible with 40+ projects, preserve its identity across snapshot
  changes when possible, and fit 80×24 and smaller terminals.
- Preserve the ingress sanitizer, NO_COLOR, read-only snapshot-driven
  operation, one-shot contracts and Spec 028 framing.

## Stage 2 — Full statistics overlay (afc-211)

- **R13. Report parity.** Extend the [project statistics modal](stage-2-project-stats.md)
  with the default `dibs stats` metrics. Keep current inventory and show all
  project columns in All projects, including fixed seven-day throughput and
  share. Show flow and lead time, attempts and duration, multi-attempt rate,
  outcomes, handoffs, notes, spec links, SCM coverage and legacy ordering.
  Keep the existing periods, request lifecycle and read-only API.
- **R14. Navigation.** Support j/k, PgUp/PgDn and g/G with a visible scroll
  indicator. Enter on a project row applies that scope and closes the modal.
  Esc or s preserves board selection, scroll, tab and search. Keep R1–R2,
  NO_COLOR and 80×24 support, allowing compact or truncated table columns.

## Out of scope

- Mutations of any kind, including claim, release, handoff, close, create,
  update, discussion post/advance/synthesize and operator controls.
- Full-text search across notes (`afc-124`).
- Project-wide dependency graph canvas.
- Markdown rendering (`glamour`).
- Mouse input.
- User config files and custom color themes.
- New daemon HTTP or SQLite APIs. Existing read-only APIs cover Stage 1.
