# Review

The HTTP endpoint, CLI command, and MCP tool write a typed correction
event without modifying the original entry or inserting a note. Issue
history annotates the target and lists direct corrections by event sequence.
The global event stream and export retain separate raw correction events.
Watch shows the target kind. Text views keep correction details inside the
existing untrusted-data framing.

Scratch tests exercise corrections on open, in-progress, blocked, done,
and cancelled issues, event chains, missing or foreign targets, and global
event rejection. They check the original rows, note count, issue revision,
ordered history, exact operation replay, and conflict responses. HTTP, CLI,
and MCP tests verify the response and history on their normal entry points.
The embedded protocol matches the canonical file byte for byte.

| Check | Result |
| --- | --- |
| `gofmt -w .` | Passed |
| `cmp docs/agent-protocol-v1.md cmd/dibs/agent-protocol-v1.md` | Identical |
| `go build ./...` | Passed |
| `TMPDIR=/tmp go test -race ./internal/store/sqlite/... ./internal/api/... ./internal/mcp/...` | Passed |
| `TMPDIR=/tmp go test ./...` | Passed |
| `git diff --check` | Passed |

All mutation checks used in-memory or scratch coordinator state. No live
coordinator mutations were performed.
