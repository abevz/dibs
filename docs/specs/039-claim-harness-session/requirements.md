# Requirements

- R1. A manual CLI claim records the Claude Code session or Codex thread
  alongside its attempt in `issue_claimed` and the JSONL export. Check the
  transcript filename convention and verify Codex against a live rollout.
- R2. Omit unknown attribution. A supervised claim must never identify the
  parent session as the child. Keep process metadata for watch and honor
  explicit `--session-id`.
- R3. Attribution grants no lease authority. Preserve exact claim replay,
  including old requests. Keep transcripts, traces, costs and usage outside dibs.
