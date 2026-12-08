# Design

At baseline `dd168c6`, holder handoff writes `issue_released` with its end
reason and generation after clearing the lease
(`internal/store/sqlite/issues.go:1089`, `internal/store/sqlite/issues.go:1153`).
Operator stop uses the same path with `operator_stop`
(`internal/store/sqlite/control.go:381`). Voluntary and operator release
emit their separate outcomes (`internal/store/sqlite/issues.go:972`,
`internal/store/sqlite/issues.go:1875`). Claim replacement already records
`lease_expired` before deleting the row (`internal/store/sqlite/issues.go:681`).
Claim replay runs before reading issue state (`internal/store/sqlite/issues.go:607`).

An attempt counts on holder handoff or expiry. Voluntary release, operator
release, and operator stop leave the count unchanged. Count distinct lease
generations after the newest `issue_closed`, `issue_operator_closed`, or
`attempt_cap_reset` by event sequence. The two close paths write their
boundary and clear leases (`internal/store/sqlite/issues.go:1702`,
`internal/store/sqlite/issues.go:1801`), so reopening starts a fresh count
while lease generations remain monotonic. An expired lease still in the lease
table contributes immediately. Reset records and deletes an expired lease
before writing its boundary. An active lease survives reset and its eventual
failure is counted in the new window.

The existing event payloads, sequence, leases and notes supply the count and
audit data. The issue status records the materialized block. No migration or
background expiry worker is needed. The batch loader supplies the shared
dispatch evaluator (`internal/store/sqlite/dispatch.go:91`,
`internal/store/sqlite/dispatch.go:104`). Operator control takes precedence
in the projected block. A holder handoff materializes the cap in its own
transaction. Claim materializes an expiry-driven cap after checking active
ownership, dependencies and applicable controls. A materialized capped
`blocked` issue reports the cap directly.

A token-authenticated override with a reason can claim through the cap,
including from capped `blocked`, subject to ordinary ownership and dependency
checks. Operator reset writes an audited boundary, reopens a capped
`blocked` issue without an active lease, and uses the existing operation
ledger for exact replay. The `latest` version selector resolves inside the
transaction.
