# Design

Verified against `origin/main` at `62eea52` (`v0.4.3`).

## 1. Codebase reconciliation & verified API facts

| Fact | Baseline references | Verified behavior and design consequence |
|---|---|---|
| 1. Forward and reverse dependencies | `internal/store/sqlite/issues_deps.go:11,33–65,73–102` (`populateDependencies`), `internal/store/sqlite/issues.go:258,392,494` (`GetIssue`, `ListIssues`, `ListReadyIssues`), `internal/core/issue.go:132–141` (`Issue`), `migrations/0001_schema_v1.sql:106–113` | `Dependencies` contains all forward `issue_id → depends_on_issue_id` edges of kind `blocks`, `parent`, `related` or `discovered-from`, including terminal targets. `BlockedBy` lists non-terminal blockers and `Blocked` also honors explicit blocked status. One batch reverse query fills `Blocks` for `kind = 'blocks'`. The lookup and terminal guard at lines 95–97 omit `Blocks` when the blocker itself is done or cancelled. Build full reverse adjacency from forward edges in O(V+E), over all issues from `ListIssuesWithFilters(ctx, core.IssueListParams{})` indexed by ID and short ID. It covers terminal history and every edge kind with zero extra RPCs. Use lazy `GetIssue` for a dependency reference only when absent from the snapshot. The existing `Snapshot` filtering remains on the one-shot path. |
| 2. Discussion rows and reads | `internal/client/client.go:296–298` (`ListIssuesWithFilters`), `internal/core/issue.go:47–48,104–146` (`IssueTypes`, `Issue`), `internal/core/discussion.go:11,76–102,169–184`, `internal/api/issues.go:151–156`, `internal/store/sqlite/issues.go:338–340` (`ListIssues` type filter), `internal/client/discussions.go:19–30`, `internal/store/sqlite/discussions.go:59–98,136–141,176–204,237–283`, `cmd/dibs/main.go:98,148` and `cmd/dibs/cmd_watch.go` (`runWatch`) | `GET /v1/issues?type=discussion` is supported. Unfiltered issue lists already include discussions as `core.Issue` rows, including ID, short ID, project ID, type, title, description (brief), status (open/done/cancelled), tags, version and created/updated/closed timestamps. They carry no phase, round, max rounds, participants, blindness/reveal or budget fields. Switching to Discussions adds zero list RPCs. Only visited rows can show an optional viewer-scoped cached phase/round badge. Lazily fetch `GetDiscussion(ctx, issueID, viewer)` for the selection, with a 150 ms debounce and generation-checked LRU. Before reveal, an empty viewer without operator authority yields HTTP 400 `validation_failed` (“viewer is required before Round 1 is revealed”). Normal watch uses a plain client without forwarding `DIBS_OPERATOR_TOKEN`. Supply `--as`, then `DIBS_ACTOR`, then `owner`, which is reserved out of participants by `NormalizeCreateDiscussion`. Blind owner reads return `Blind: true`, `Revealed: false`, empty notes and aggregate `SubmittedCount`. `GetDiscussion` and `ReadDiscussionRound` use transactions for read-only work with deferred rollback, opened with default transaction options. Budget derives from persisted brief and committed discussion notes. These reads perform zero writes. |
| 3. Generic History and blindness | `internal/client/client.go:592–612` (`ListNotes`, `ListEvents`), `internal/store/sqlite/issues.go:2557–2565,2597`, `internal/store/sqlite/discussions.go:381–391` (`PostDiscussionNote`) | `ListNotes` returns an empty `[]core.Note` for discussion issues. Round-1 `discussion_note_added` events record actor `blind_participant` and payload `{"kind":"position","round":1}` without author, body, `byte_len` or `est_tokens`. Add a PR 1 History test in `internal/watch` that asserts no peer identity, body or size is rendered and records that History never calls or consumes `GetDiscussion` or `ReadDiscussionRound`. |
| 4. Ready, issue detail, OSC 52 and telemetry | `internal/store/sqlite/issues.go:423–505` (`readyIssueEligibilityPredicate`, `ListReadyIssues`), `internal/core/issue.go:104–146` (`Issue`), `internal/store/sqlite/issues.go:270–281,849–850,991–995,1172–1176,1744–1748`, `internal/store/sqlite/attempt_cap.go:42–67`, `go.mod:12–13` | Ready requires open/in_progress, excludes epic/discussion, unfinished `blocks` blockers, active leases (`expires_at > now`), and dispatch-blocked rows (paused/stopped/attempt-capped). It is ordered by priority ascending and `updated_at` descending. Slice 2 consumes this RPC authoritatively. Issue fields include UTC RFC 3339 update/create/close times, version, assignee, holder, lease expiry, advisory PID/host, tags, dispatch block and dependency fields. `GetIssue` also populates evidence and the last handoff note. Heartbeats update `leases.heartbeat_count` and `last_heartbeat_at` in place, with summaries on release/close. Lifecycle payloads carry explicit `attempt_id` and `lease_generation`. `go-osc52/v2 v2.0.1` is already indirect (line 13). Promote it to direct in PR 1 without adding modules to `go.sum`. Do not import `atotto/clipboard` (line 12), which targets the host clipboard rather than the SSH client's terminal. |

Stage 1 needs zero new daemon APIs or SQLite changes.

## 2. Package and module decomposition

- `cmd/dibs/cmd_watch.go` keeps flag parsing, terminal detection, existing
  one-shot dispatch, Spec 028 policy selection at startup and Bubble Tea
  startup. Retain the existing `--interval` validation and explicit
  interactive override, with a 60 s interactive default. PR 3 adds
  interactive `--as <viewer>`.
- `internal/watch/watch.go` and `render.go` keep the existing `Service`,
  `Snapshot` and `RenderOnce` one-shot path. Interactive code uses a separate
  model and cache without projecting terminal issues into the old snapshot.
- PR 1 adds `model.go` (state and deterministic `Update`), `live.go`
  (read commands and timing), `view.go` (layout and display), `sanitize.go`
  (ingress), and `timeline.go` (pure History). Reuse rendering and lease-time
  logic where the existing contract applies. PR 2 adds `deps.go` and
  `evidence.go`. PR 3 adds `discussion.go`. Tests exercise the corresponding
  package boundaries.
- Extend the existing read-side `Source` contract for interactive use with
  `ListEvents` in PR 1, `ListEvidence` in PR 2, and `GetDiscussion` and
  `ReadDiscussionRound` in PR 3. Preserve the one-shot caller's existing
  method set. Fake sources implement and record the same calls. Overview can
  use `GetIssue` for its richer payload, independently of the dependency
  fallback rule. Evidence reads use `ListEvidence` lazily even though
  `GetIssue` also includes evidence.
- Reuse Bubble Tea and x/ansi. Promote the existing Lip Gloss v1.1.0 and
  go-osc52 pins to direct dependencies. Lip Gloss provides one built-in
  interactive style with adaptive colors. Zero new external modules.

## 3. Data flow, concurrency and state separation

1. **Start.** Capture `RecentEvents` and its cursor before reading
   `ListProjects`, unfiltered `ListIssuesWithFilters` and `ListReadyIssues`
   for all projects. This avoids missing events that arrive during list reads.
   Publish the initial snapshot once all reads succeed. `byID` is canonical,
   `byShortID` resolves display IDs, and Ready keeps its daemon order. Apply
   project and search filters to projections without shrinking the cache.
2. **Follow.** Run at most one `WatchEvents` long poll at a time with
   `wait_ms <= 4000` under the client's 5 s HTTP timeout
   (`internal/client/client.go:51,614–658`). Advance the cursor as event
   pages are accepted and retain dirty IDs until a covering refresh succeeds.
   Coalesce incoming changes for 300 ms into one bulk list refresh and
   selective detail invalidation. An event received during a refresh remains
   pending for the next refresh. Avoid fan-out by issue ID. Use a full resync
   every 60 s by default, on manual refresh and after reconnect. Schedule the
   earliest active lease expiry separately, refreshing Ready and lease data
   even when expiry emits no event. Local clock ticks can update displayed
   TTL without RPCs.
3. **Recover.** On disconnect, keep the last good snapshot and show
   `STALE`. Pace retries at 2 s, 4 s, 8 s and then exponentially up to 30 s
   under one retry schedule. Resume from the last accepted cursor. If the
   daemon rejects it, anchor a new snapshot at `RecentEvents`. Clear
   `STALE` and reset backoff after successful resync. Cancel outstanding
   reads and timers on exit.
4. **Read details.** Debounce selection/tab changes by 150 ms. Cache
   completed detail views in an LRU capped at 64 entries keyed by
   `(issueID, tab, viewer)`. Stamp async detail requests with that key and a
   monotonically increasing `requestGen`. A changed selection, tab, viewer
   or invalidation supersedes an in-flight reply. Check both key and
   generation before rendering or caching. Refreshes also carry generation or
   equivalent ordering so relayed messages cannot roll the snapshot back.
   Dirty IDs invalidate their relevant entries. Resync reconciles cached
   details and reloads the selection, including after missed changes.
5. **Keep UI state.** `AppState` owns `selectedIssueID`, focus/card, active tab,
   per-`(issueID, tab)` scroll offsets, dependency navigation stack, slice,
   project filter and search. `DataCache` owns snapshot maps/adjacency, Ready,
   cursor, dirty IDs, refresh status and detail LRU. `Update` transitions state
   from key, resize, time and result messages and returns commands. All I/O
   runs in commands. Width changes select a layout without resetting UI state.
   If a refreshed or filtered list excludes the open issue, keep its detail
   and show `off-filter`. Clear the badge when it re-enters the slice or the
   user selects another issue. From an off-filter selection, move to the
   nearest available list position in the requested direction, using the
   closest list edge if no anchor remains. An empty list keeps the detail.

## 4. Security and Spec 028 boundary

- Normalize server-supplied display strings once at client-to-model ingress,
  including errors, event/notes text, dependency labels, evidence paths and
  discussion data. Keep machine identifiers and structured control fields
  separate from display values so sanitizing presentation cannot join two
  records. Strip entire CSI, OSC, DCS and other ESC sequences, including
  their payloads. Handle C0/C1 and truncated sequences without exposing
  residual control bytes. Strip bidi controls U+061C, U+200E, U+200F,
  U+202A–U+202E and U+2066–U+2069. Field policy preserves only LF in multiline
  data and maps standalone controls/newlines to spaces in single-line
  fields. Use x/ansi for all display width, clipping and truncation before
  Lip Gloss layout. Fuzz malformed escapes, mixed encodings, controls,
  bidi, Unicode widths and field rules in `FuzzSanitizeDisplayText`.
- Honor [Spec 028](../028-untrusted-text-delimiting/design.md) with
  `internal/untrusted` as the outer wrapper when
  `shouldWrapCLIRead(...)` is true. Preserve complete opening and closing
  markers, accounting for their lines before fitting the viewport. Use the
  existing resize message if they cannot fit. Golden-test one-shot text and
  raw JSON separately. Discussion content uses the same ingress and
  interactive frame boundaries.
- OSC 52 comes only from the user's `y` action. Encode the selected
  issue's validated short ID through go-osc52 and emit the clipboard
  command separately from the rendered frame. Never pass stored free text
  into the command. `Copied afc-204` confirms emission. No host clipboard API.
- Use only existing read methods with an unprivileged client. No mutation
  bindings or operator-token forwarding.

## 5. Pure domain transformations

### 5.1 Overview and History

Overview combines issue details with lane and TTL from the current snapshot.
Expired leases lose their live TTL. PID@host is advisory metadata. Show the
dispatch suppression explanation independently from issue status and summarize
the last handoff in its own field.

`BuildTimeline(events []core.Event, notes []core.Note, issue core.Issue) []TimelineItem`
merges issue-scoped `ListEvents` and generic `ListNotes` into chronological
items with deterministic ties (event sequence/ID and note ID). Group
claim/release/expiry/close by explicit `attempt_id`, or by an explicit
`lease_generation` when attempt ID is absent. Link generation-only events to
an identified attempt only when events explicitly establish an unambiguous
mapping for that issue. Missing or conflicting identifiers leave an event
standalone. Show one collapsed heartbeat summary per attempt, using lifecycle
counters when present and explicit heartbeat rows when counters are absent.
Never sum duplicate cumulative counts. Surface `Superseded`/`SupersededBy`
and keep unknown event names intact after sanitization. For discussions show
only generic timeline data. Discussion note-added activity uses an anonymous
status summary without raw payload display. History never borrows notes from
discussion detail caches.

### 5.2 Dependency adjacency and traversal

Build outbound lists and reverse adjacency per kind from canonical
`Dependencies`. For `blocks`, an outbound dependency is a blocker and a
reverse edge is a dependent that this issue blocks. Show terminal relations
as history using issue status alongside edge direction. For `parent`, show
the outbound parent and inbound children. Retain edge direction for Related
and Discovered from.

Render direct sections immediately and expand upstream/downstream lazily.
Depth counts edges from the displayed root (0), with maximum depth 3 and
a shared 64-row node cap counting rendered reference rows. Show a truncation
notice when the cap is reached. Traverse one direction at a time across
expanded branches and count each logical relation once per hop. Test
membership in the current root-to-node `ancestors` path first. A match is
`↻ cycle`. Only then check whether the node was rendered in a prior sibling
branch (`seenOutsideAncestors`) and render `↑ see above` when shared. Both
markers end that branch. Retain deterministic sibling order. An absent
reference stays visible and resolves by a coalesced lazy `GetIssue` only
when expanded or opened.

`Enter` on a dependency row pushes `(issueID, tab, scrollOffset)` and
opens the target issue. `Backspace` restores the exact entry, retaining
`off-filter` when the restored issue is outside the current slice.

### 5.3 Discussion viewer, tab routing and budget

- Resolve a normalized viewer with `core.NormalizeDiscussionName` in
  precedence order `--as`, `DIBS_ACTOR`, `owner`. Reject an explicitly
  empty `--as`; a blank environment value falls back to `owner`. Partition
  all details and optional list badges by viewer. Viewer changes invalidate
  pending generations. Do not select or reuse another viewer's cached data.
- Read `GetDiscussion` lazily for selected discussion detail, never at
  list-render time or as a dependency of History. Use its authorized
  `Revealed` state before scheduling any R1 round read. The response already
  supplies visible notes, so reuse them when available. Any round-specific
  read still carries the same viewer and must pass generation/key checks.
- With `Revealed == false`, drop any round note content before caching and
  make no `ReadDiscussionRound(..., "1", ...)` call. Show aggregate counts
  and the viewer's own submitted/pending status. Render Brief metrics and
  R1 note count only. Suppress sizes, per-participant breakdown and aggregate
  totals while blind, including any synthetic blind estimates returned by the
  daemon. A failed or pending metadata read gives no permission to fetch R1.
- Once revealed, display the authorized R1/R2/R3 positions or critiques,
  and synthesis when present. Take UTF-8 bytes and token estimates from
  `DiscussionBudget` (`ceil(B/4)` per entry, summed for grouped values).
  Show `Total written` as the daemon's round notes plus synthesis total.
  Display cumulative input/output separately. Never recompute metrics from
  sanitized or truncated display text.
- Through PR 2 use the generic tab set for all issue types. In PR 3 regular
  issues keep Overview, History, Deps and Evidence. Discussions use
  Brief, R1, configured R2 and R3, Synthesis and History in that order.
  Keep R1–R3 labels as consistent tab stops when configured, even if a
  round has no data. Tab stepping always follows the visible order.

## 6. UX specification and mockups

At 110 columns and above, give the list 40% and detail the remaining 60% of
the pane content width, with split focus via `Tab`. Below 110 columns,
show one card at a time. Enter opens detail from the list and Esc goes back
from detail. In search mode Esc exits editing first and then clears the
applied query. `p` selects scope and `?` opens help. The footer follows the
current focus and fits the available width. `1:Active` shows issues with an
active lease (`[ACTIVE ...]`) and stale non-terminal issues (`in_progress`
without an active lease, or an issue with an expired lease). On silent lease
expiry, the issue stays visible and its badge changes to `[STALE ...]`.
Done includes done/cancelled. `5:All` retains every issue in scope in the
`updated_at DESC` order from `ListIssues`.
The Disc position stays reserved through PR 2 so All keeps key 5.
The detail tab order is Overview, History, Deps and Evidence. `[` and `]`
cycle from either pane. With detail focused, `←`/`→` and `h`/`l` also cycle.
In Deps, Space expands or collapses the selected branch. Enter jumps and
stays on Deps. Backspace restores the previous issue, tab, cursor and scroll
offset from any detail tab after a jump.

The interactive board uses rounded Unicode pane borders, with an accent for
the focused pane and a muted border for the other. The selected row has a
`▸` marker, and the header highlights the active slice, the detail tab and
`● LIVE` or `▲ STALE`. Issue lanes, types and priorities use compact badges.
The footer highlights keys. Overview and History wrap their full content
under section dividers, with a line-range indicator when scrolling is
available. Formatting happens after sanitization. `NO_COLOR` and Spec 028
delimited frames keep the Unicode structure with plain text styling. The
mockups below show the content layout. PR 2 Deps uses `├─`, `└─` and `│` for
its rendered tree branches.

### 6.1 Wide split (118 columns, 46/69 content split)

```text
+--------------------------------------------------------------------------------------------------------------------+
| dibs watch | Project: afc | 1:Active [2:Ready] 3:Done 4:Disc 5:All | Search: watch | STALE (retry in 4s)           |
+--------------------------------------------------------------------------------------------------------------------+
| Ready                                        | afc-204  Watch TUI  [off-filter]                                    |
| > afc-198  [READY]   Watch event cleanup     | [ Overview | History ]                                              |
|   afc-207  [READY]   Watch docs refresh      | Status: in_progress [ACTIVE]     Priority: P2     Project: afc      |
|                                              | Type: feature                    Version: 6                         |
|                                              | Assignee: codex  Holder: codex    Lease: 04m 12s                    |
|                                              | Process: 27340@lab (advisory)     Tags: area/cli                    |
|                                              | Updated: 2026-12-20 14:26 UTC                                       |
|                                              |                                                                     |
|                                              | Description: Add a read-only watch board.                           |
|                                              | Acceptance: Keep one-shot output stable.                            |
|                                              | Last handoff: Draft saved for review.                               |
+--------------------------------------------------------------------------------------------------------------------+
| Tab focus | j/k move/scroll | [/] tabs | y copy ID | r refresh | ? help | q quit                                   |
+--------------------------------------------------------------------------------------------------------------------+
```

### 6.2 Compact cards (80×24)

List card

```text
+------------------------------------------------------------------------------+
| dibs watch | afc | [1:Active] 2:Ready 3:Done 4:Disc 5:All | LIVE             |
+------------------------------------------------------------------------------+
| Search: (none)                                                               |
|                                                                              |
| List / Active                                                                |
| > afc-204   [ACTIVE 04m12s]   Watch TUI                                      |
|   afc-198   [ACTIVE 12m32s]   Watch event cleanup                            |
|                                                                              |
|                                                                              |
|                                                                              |
|                                                                              |
|                                                                              |
|                                                                              |
|                                                                              |
|                                                                              |
|                                                                              |
|                                                                              |
|                                                                              |
|                                                                              |
|                                                                              |
+------------------------------------------------------------------------------+
| Enter open detail | j/k move | / search | p project | ? help | q quit        |
+------------------------------------------------------------------------------+
```

Detail card

```text
+------------------------------------------------------------------------------+
| dibs watch | afc | [1:Active] 2:Ready 3:Done 4:Disc 5:All | LIVE             |
+------------------------------------------------------------------------------+
| afc-204 / Watch TUI                                                          |
| [ Overview | History ]                                                       |
|                                                                              |
| Status: in_progress [ACTIVE]      Priority: P2      Type: feature            |
| Project: afc   Assignee: codex     Holder: codex     Version: 6              |
| Lease: 04m 12s                     Process: 27340@lab (advisory)             |
| Created: 2026-12-20 13:20 UTC       Updated: 2026-12-20 14:26 UTC            |
| Tags: area/cli                                                               |
|                                                                              |
| Description                                                                  |
| Add a read-only watch board.                                                 |
|                                                                              |
| Acceptance criteria                                                          |
| Keep one-shot output stable.                                                 |
|                                                                              |
| Last handoff: Draft saved for review.                                        |
|                                                                              |
|                                                                              |
+------------------------------------------------------------------------------+
| Esc back to list | [/] tabs | j/k scroll | y copy ID | q quit                |
+------------------------------------------------------------------------------+
```

### 6.3 History (PR 1)

```text
afc-204  Watch TUI                 [ Overview | History ]
2026-12-20 14:25 UTC
  Attempt #2 · gen=2 · codex · handoff
    14:18  claimed
           3 heartbeats collapsed
    14:25  handed off
    14:25  HANDOFF: Draft saved for review.  [corrected]
           Superseded by note n-08
    14:27  Note n-08: Scope clarified in requirements.
    14:28  custom_future_event
[ / ] tabs     j/k scroll     Esc back
```

### 6.4 Deps (PR 2)

```text
afc-198                            [ Overview | History | Deps | Evidence ]
Blocked by
> afc-190  open
    +-- afc-175  done
        +-- afc-198  ↻ cycle
  afc-186  open
    +-- afc-175  ↑ see above
Blocks
  afc-204  open
Stack: afc-204 > afc-198  [Enter: jump · Backspace: back]
```

### 6.5 Discussion (PR 3)

Blind Round 1 (`revealed=false`)

```text
afc-211  Compare rollout options                           LIVE
[ Brief | R1* | R2 | Synthesis | History ]
Round 1 blind · Submitted 2/3 · Viewer: owner
Collecting Round 1 · Your status: pending · Blind until reveal

Token Budget                    Notes     UTF-8 bytes   Est. tokens
Brief                               —              80            20
R1: 2 notes (blind)                 2               —             —
```

Revealed and synthesized (`revealed=true`)

```text
afc-211  Compare rollout options                           LIVE
[ Brief | R1 | R2 | Synthesis* | History ]
R1 positions: ada — Stage by region.  ben — Stage by cohort.
Synthesis: Stage by region after the metrics review.

Token Budget                    Notes     UTF-8 bytes   Est. tokens
Brief                               —              80            20
R1                                  3              96            24
  ada                               1              32             8
  ben                               1              32             8
  cam                               1              32             8
R2                                  3              60            15
  ada                               1              20             5
  ben                               1              20             5
  cam                               1              20             5
Synthesis                           1              48            12
Total written                       7             204            51
Cumulative in/out                   —               —        251/51
```

## 7. Testing and verification strategy

| PR | Required checks |
|---|---|
| 1 | Establish the one-shot golden baseline before editing the interactive path. Cover fixed-time text and raw JSON, project filtering and Spec 028 framed/unframed output. Fuzz ingress sanitization and test wide characters, OSC 52 ID-only output, and complete wrappers at tight heights. Drive pure `Update` with fake time and a recording Source through Ready order, filters, selection across refresh/resize, empty slice, off-filter, stale async reply, long-poll/cursor handling, dirty debounce, reconnect backoff and silent lease expiry. Verify Overview fields and History ordering, attempts, heartbeat counts, corrections, unknown events and blind R1 isolation. |
| 2 | Test both dependency directions, other edge types, terminal edges, in-cache expansion without extra reads, missing-ID lazy fallback, cycle vs diamond, depth/node limits and exact stack restoration. Check Evidence loading only on demand, generation isolation and malicious path sanitization. |
| 3 | Assert zero per-row or extra list RPCs. Cover viewer precedence, zero writes/operator credentials, blind R1 counts and hidden notes/metrics, no pre-reveal round read, revealed R1/R2/R3 and synthesis, daemon budget fields, cache isolation by `(issueID, tab, viewer)`, and History isolation after switching tabs/viewers. Verify Spec 028 and sanitizer framing on discussion content in both terminal layouts. |

Focused tests run during iteration. Before each PR, format touched Go files,
run `go build ./...` and `go test ./...` and record results. Use an isolated
daemon/socket for any end-to-end check. Manually check split/stacked behavior,
disconnect recovery, and `y` from an OSC 52-capable terminal over SSH for PR 1.

## Stage 2 — Project picker (afc-206)

Keep the picker query and cursor in the existing Bubble Tea model. Route
modal keys before dashboard bindings, with Ctrl+c still available to quit.
Filter the live snapshot locally. Sanitize project names alongside keys on
ingress and sort by sanitized key, then by ID. Store the chosen project ID
as the scope and apply it through `afterFilter`. The modal itself issues no
RPCs.

Render the picker with the existing Lipgloss styles and outer text framing.
Reconcile the cursor by project ID on accepted snapshots, falling back to
the nearest remaining row when a project disappears. Compute the viewport
from the cursor and terminal size on render.

## Stage 2 — Full statistics overlay (afc-211)

Use the existing generation-checked statistics response. Reuse the CLI's
project ordering (open descending, ready descending, then key), inventory
share calculation and percentile formatting. Use aggregate fields directly
for totals. Show sample sizes or an explicit empty sample, sorted
outcomes, and each rate with its numerator and denominator. Sanitize
project and outcome labels before measuring, wrapping or styling.

Use a modal row cursor and a viewport sized after Spec 028 framing, title,
border and key hints. Shorten column headings at compact widths and clip by
terminal cells. Keep the project key separate from the displayed row.
On Enter resolve it against the current snapshot and reuse the picker’s
scope change and search revalidation. Ignore missing rows and stale replies.
Reset navigation on a new report. Scrolling and resizing reuse that report.

## Out of scope

Stage 1 excludes all mutations (claim, release, handoff, close, create, update,
discussion post/advance/synthesize and operator controls), full-text search of
notes (`afc-124`), a project-wide dependency graph canvas, Markdown rendering
(`glamour`), mouse input, user config files, custom themes, and new daemon
HTTP or SQLite APIs.
