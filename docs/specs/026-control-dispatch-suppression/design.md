# Design

The afc-189 baseline at `35d4c87` canonicalizes checkout paths and rejects
ambiguous registrations (`internal/store/sqlite/control.go:87`). It composes
target scopes and applies severity and scoped precedence
(`internal/store/sqlite/control.go:133`, `internal/store/sqlite/control.go:165`,
`internal/store/sqlite/control.go:176`, `internal/core/control.go:102`, and
`internal/core/control.go:116`).

Dispatch adds repository inheritance from the issue's registered worktree and
accepts the actual checkout from claim callers. It reads the latest revision
per target before discarding resumes. The ready list and issue reads evaluate
the same batched control state. A new claim checks that state in the lease
transaction before writes. An exact operation replay still returns its
original result. An operator override skips the control block and records its
reason on the claim event.

`internal/store/sqlite/dispatch.go` defines the shared eligibility hook
`evaluateDispatchBlockFromState` for issue projection and ready filtering, with
`checkDispatchEligibility` enforcing it in the claim transaction. afc-191
will reuse this hook to evaluate attempt caps alongside operator control.
Enrolled running-agent control remains governed by packet 025.

Each effective control change and its `control_changed` event commit together.
Non-issue control events have a NULL issue foreign key. Watch captures its
event cursor before reading issue state so a concurrent control change can
wake the next refresh.
