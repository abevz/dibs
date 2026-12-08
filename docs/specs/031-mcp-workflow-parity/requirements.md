# Requirements

- Discover projects, repositories, worktrees, issues, and artifact roots.
  Create or import issues, register and link specs or artifacts, and add or
  remove dependency edges.
- Claim with a session lease handle. Use it with the generation to heartbeat,
  update, release, hand off, or close. Use ordinary note, tag, and publication
  tools during the workflow.
- Support single and multi-value issue filters using the HTTP API contract.
  Preserve daemon error codes for graph and link operations.
- Keep ordinary agents and operator recovery in separate MCP sessions.
  Keep project and repository setup, artifact root setup, worktree setup and
  deletion, export, evidence pruning, daemon management, init, and doctor in CLI.
- Use strict tool schemas and delimit stored artifact and link text in the
  model-facing channel. Preserve the structured values subject to known
  lease-secret redaction.
