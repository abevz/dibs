# Requirements

- R1. Ready lists and new claims respect active issue, worktree, repository,
  and global control. A registered execution checkout adds its worktree and
  repository to claim evaluation. Resume clears only its own target.
- R2. Existing claim eligibility and replay semantics are preserved. An
  authenticated operator can override control for a claim with an audited
  reason. Ordinary claims and the stock MCP expose no operator override.
- R3. Issue reads and watch show the effective dispatch block. Control changes
  publish a durable event so watch refreshes on its event stream.
- R4. HTTP, CLI, and MCP expose the approved dispatch contract. CLI run never
  forwards the operator token to its child process.
