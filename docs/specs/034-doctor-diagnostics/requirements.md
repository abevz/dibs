# Requirements

- Report the installed MCP version. Compare the selected MCP binary to the
  CLI and reachable daemon, including known revisions for development builds.
- Report registered worktrees missing from disk and provide scoped prune
  commands. Report in-progress issues without an active lease across all pages.
- Group outdated integration block warnings by repository. Display one
  deterministic primary checkout and the number of other stale worktrees.
- Retain the existing text format and JSON result keys. Add structured
  details for complete grouped results. All checks are diagnostic reads.
