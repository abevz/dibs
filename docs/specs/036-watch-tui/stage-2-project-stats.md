# Stage 2 — Project statistics (afc-209)

Base: `origin/main` at `7998c55d5acc4228db721abf0e8ef68560b9e577`.

## Requirements

Open scoped statistics with `s` from the interactive list or detail. The
modal starts at 7d. Left and Right cycle 7d, 30d and All. Escape or `s`
closes it, Ctrl+C quits, and `r` retries a failed request. The modal
isolates dashboard keys and preserves dashboard state while live updates
continue. Search editing and the project picker retain their own input.
Keep one-shot text/JSON, NO_COLOR and Spec 028 framing intact.

## Design

Use the existing unprivileged `GetStats` read through the interactive
source. Resolve the current key or ID against accepted projects and
send the exact project key. Send an empty project only for All projects.
If the initial project snapshot is pending, wait for it. If the project
cannot be resolved after that, show an error. Send `since` as `168h`,
`720h`, or empty. Open, a cycle step, and an explicit retry each schedule
one async read when scope resolves. There is no stats polling. Period
changes and closing cancel the old context. A separate monotonic generation
rejects late replies without touching search or detail generations.

Render the aggregate response directly. Inventory is current and uses a
fixed status list with Ready separate. Flow is period-based and shows
created, closed (including cancellations), cancelled, and reopened.
Show attempt claims and completions, plus handoffs over releases from
the handoff numerator and denominator. Do not use ByProject or Outcomes
as substitutes. Clip the panel to the terminal and sanitize project and
error strings with the existing display boundary.

## Tasks

- [x] Implement modal, scope/period resolution and request fencing.
- [x] Verify keyboard isolation, dashboard preservation, stale replies,
  period and scope requests, error and terminal safety, and one-shot goldens.
- [x] Record focused and full checks before independent review.

## Verification

Focused model tests passed for lazy reads, scope and period queries,
snapshot resolution, cancellation, stale replies and keyboard isolation.
Render checks passed at 80×24 and wide widths with NO_COLOR, ANSI/bidi
sanitization and Spec 028 framing. One-shot text and JSON goldens passed.
A real watch PTY at 80×24 against a scratch daemon confirmed scoped
inventory, period cycling, Escape, picker-selected project scope and
closing with `s`. Formatting, diff check, build, vet and the full race
suite passed. Independent review remains with the architect.
