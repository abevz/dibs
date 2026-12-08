# Review

Ordinary MCP now exposes eight dependency and artifact tools and plural
issue-list filters. The new tools use the existing HTTP client through
`CoordinatorClient`. All operator control and recovery tools are confined
to the separate operator MCP session, with authorization enforced by the
daemon.

The scratch-daemon wire test provisions setup records through the HTTP
client, then uses MCP for the full agent workflow. It verifies readiness
after dependency changes, `dependency_cycle`, `validation_failed`,
`already_linked`, single and all-relation unlinking, plural issue filters,
and release, handoff, and close with session handles. Import and publication
use a local GitHub fixture. Additional tests verify schema strictness, actor
fallback, daemon bearer enforcement, raw lease-field rejection, and
untrusted-data framing for artifact and link results.

| Check | Result |
| --- | --- |
| `gofmt -w .` | Passed |
| `cmp docs/agent-protocol-v1.md cmd/dibs/agent-protocol-v1.md` | Identical |
| `go build ./...` | Passed |
| `TMPDIR=/tmp go test -race ./internal/mcp/...` | Passed |
| `TMPDIR=/tmp go test ./...` | Passed |
| `git diff --check` | Passed |

Verification used a temporary SQLite database and Unix socket. No live
coordinator mutations or external GitHub requests were made.
