# Requirements

- R1. A new GitHub issue import can include discussion in the local
  description with `--with-comments` or MCP `with_comments: true`. Keep the
  source line and body intact. Each comment adds author, creation time,
  link and text in GitHub order. Empty discussion and ordinary imports
  keep the existing description.
- R2. Keep the external key and operation ID from 018. A repeat import
  returns the existing issue without refreshing it or fetching comments.
  A failed discussion read must leave no partial issue. Comments cannot
  set acceptance criteria, tags, task state or local notes.
- R3. Read inline review comments on demand with `dibs pr comments` and
  MCP `list_pr_comments`. Accept a github.com pull request URL or
  `owner/repo#N`. Return all pages with review location, reply context,
  author, timestamp, link and body. Preserve outdated and file-level
  comments with missing line numbers. No issue import or lease is required.
- R4. Only the CLI and MCP process contact GitHub. Preserve typed gh
  failures, structured JSON and packet 028 boundaries on model-facing
  text. Never interpret a comment as an instruction.

This slice excludes PR conversation posts, review submissions, automatic
HANDOFF publication, background synchronization and durable writeback.
