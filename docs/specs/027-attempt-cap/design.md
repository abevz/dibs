# Design

## Attempt history

The SQLite store reads events in sequence after the latest window boundary.
An unswept expired lease contributes immediately, after persisted outcomes.
Deduplication by generation (legacy fallback to attempt ID) prevents double
counting. No schema change is needed.

| Outcome | Failure count | Fast-release streak |
| --- | --- | --- |
| Expiry or explicit failed handoff | Add one | Clear |
| Release held for less than 60 seconds | Preserve | Add one |
| Other release, handoff, progress, review, blocked, need_owner or operator stop | Preserve | Clear |
| Close, operator close or operator reset | Clear | Clear |

For `issue_released` with `end_reason=released`, find the preceding
`issue_claimed` by issue, attempt ID and lease generation. Use the event
timestamps even when a reset occurred during the lease. A missing match,
negative duration or duration of 60 seconds or more breaks the streak.
The public handoff endpoint emits `handoff`. Only an explicitly recorded
`failed` outcome counts, regardless of note text.

## Routing and audit

The dispatch evaluator gives operator controls priority. The failure budget
takes priority if both limits apply. The `attempt_cap` block reports
`reason` (`failure_budget` or `fast_churn`), `attempts` and `max_attempts`
for the triggering limit. Materialization writes a system note and
`attempt_cap_reached` with the contributing generations and both counters.
Repeated refusals do not duplicate the audit. A new streak can trigger
again after an intervening non-fast outcome.

A claim checks ownership, status, dependencies and applicable controls.
Only an explicit `interactive_claim=true` on a non-scheduled request allows
a manual bypass. The CLI sets it for `issue claim`. Even an interactive
invocation mode on `issue run` leaves it unset. An accepted bypass returns
`warning` and records `attempt_cap_bypassed`, `attempt_cap_reason` and the
limit counts on `issue_claimed`. The operation fingerprint includes the
flag when true. Manual request journals preserve the flag and checkout
path across retries. Old and batch records default to false.

An authenticated override with a reason retains its existing authorization
rules. Reset retires expired ownership before recording the boundary,
preserves active leases and respects manual blocks. Previously materialized
blocks remain stored if enforcement is later disabled. Use
`operator-reset-attempts` to clear a recorded cap.

## Expiry

The daemon starts a cancellable ticker for stores supporting
`RetireExpiredLeases`. The default interval is 15 seconds.
`DIBS_EXPIRY_SWEEP_INTERVAL` accepts positive durations up to one minute.
Each sweep selects leases expiring at or before one UTC timestamp, records
expiry, removes the lease and clears claim time in one transaction. It
reopens in-progress issues and evaluates the resulting history before
commit. The sweep increments each affected issue version once. Claims and
updates can still retire an expired lease between ticks. Shutdown waits
for the sweep loop to exit.
