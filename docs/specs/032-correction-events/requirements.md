# Requirements

- Record a typed correction against an existing note or event on the same
  issue, with an actor, reason, and corrected body.
- Preserve the original entry verbatim. Ordinary notes retain their existing
  meaning. A correction adds one event and leaves the notes table untouched.
- Reject missing targets, targets on another issue, and global events.
- Allow corrections on open, in-progress, blocked, done, and cancelled issues
  through HTTP, CLI, and MCP.
- Mark superseded entries when reading issue history and show their
  corrections in sequence order. A correction event can itself be corrected.
- Support exact operation-ID replay. Reuse of that ID for a different request
  conflicts without writing another event.
