# Design

The [afc-189 stop design](../025-operator-control/design.md) requires a verified
safe point before release. Ordinary completion applies the same no-active-work
predicate to the current lease generation. The stop gate still requires the
trusted driver's quiescence assertion in addition to the shared cache check.

The per-socket operator-control cache keeps bounded work IDs, kinds, short
labels, and start timestamps, using its existing private directory and
file lock. Issue IDs and short IDs can identify the same generation.
Activity hooks record starts and stops and re-key a tool invocation when
the harness supplies a background task ID. A lost stop event is reconciled
explicitly after confirming the work has stopped.

The marker and the supervisor each check the safe point. A child can start
more work after writing the marker, so the final check stays adjacent to
holder close. Refusing finalization uses the existing recovery handoff and
retains the lease until TTL. Operator recovery stays available.

The Claude Code configuration is the reference reporting adapter. Codex
SessionStart, PreToolUse, and turn-scoped Stop do not establish this workflow's
safe point. Current Codex releases also document subagent lifecycle hooks,
but dibs supplies no Codex activity adapter or detached-job completion feed.
Use explicit activity reporting. The supervised process group supports
cancellation of attached processes. Detached, unreported work remains
outside this verification.
