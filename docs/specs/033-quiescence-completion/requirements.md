# Requirements

- Reuse the [operator control safe point](../025-operator-control/design.md).
  The current lease attempt must have no running background commands or
  subagents.
- Refuse completion markers, holder close, supervised auto-close, and
  quiescent stop acknowledgement while activity is reported. Identify the
  active items and allow completion after they stop.
- Preserve the supervised recovery path and lease when auto-close is
  refused. Operator close and release retain their existing authority.
- Track reported work by issue and lease generation in private local state.
  Support issue aliases, explicit reconciliation, and the Claude Code hooks.
