# Design

| Authority | Tools and responsibilities |
| --- | --- |
| Ordinary MCP | Discovery, issue creation and import, dependency edges, artifact registration and listing, issue artifact links, session-handle claim/heartbeat/update/release/handoff/close, notes, tags, and publication. |
| Separate `dibs-mcp --operator` session | Authenticated by `DIBS_OPERATOR_TOKEN`. Adds `operator_claim_issue`, `operator_reset_attempts`, `control_pause`, `control_stop`, `control_resume`, `operator_close_issue`, `operator_reopen_issue`, and `operator_release_issue`. The daemon enforces authorization. |
| CLI and operator setup | `create_project`, `create_repo`, `relocate_repo`, `create_artifact_root`, `register_worktree`, `delete_worktree`, `export_jsonl`, `prune_evidence`, `daemon start/stop`, `init`, and `doctor` stay outside MCP. |

Workflow tools validate typed arguments, then call `CoordinatorClient` using
the existing `internal/client` implementation. The daemon owns graph and
link checks, persistence, dispatch eligibility, and lease fencing. MCP has
no direct SQLite access or second coordinator protocol.

Dependency tools use `blocks` by default. Artifact links default to
`implements`, and unlinking without a relation removes every relation to
the selected artifact. The issue-list adapter forwards slices to the
client, whose nonempty plural filters take precedence over singular
values. Artifact and link results use the existing untrusted-data framing
and lease-secret redaction at the output boundary.
