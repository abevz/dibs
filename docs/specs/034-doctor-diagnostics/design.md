# Design

`dibs-mcp --version` and `dibs-mcp version` return the version and short
revision without connecting to the daemon or requiring credentials. Doctor
checks an executable sibling before using PATH and bounds the version
probe. Version and known development revision mismatches are warnings.
Duplicate-binary checks include the MCP executable.

Worktree and lease checks use the coordinator HTTP client's read-only
methods. Worktree diagnostics examine each registered path and suggest scoped
prune commands for missing entries. Lease diagnostics page over in-progress
issues and require both a holder and a future RFC 3339 deadline for an
active lease. An unreachable daemon produces an explicit warning per check.

Integration checks use Git's NUL-delimited worktree listing, including
branch names. The current checkout joins its registered repository group
when possible. The primary stale checkout is selected by default branch,
conventional checkout name, then lexical path. The warning retains the
single-checkout text when there is only one entry.

The CLI reports `[ok]` or `[WARN]` rows and exit status 1 when warnings
exist. JSON keeps `name`, `status`, `message`, and optional `hint`, with
optional `details` for full lists and grouped worktree paths.
