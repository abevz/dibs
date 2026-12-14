# Design

The following inventory uses file and line numbers from `origin/main` at
`e0a45be`. The GitHub MCP handlers are in `github_tools.go` at that revision.

| Path | Baseline reference | Boundary |
|---|---|---|
| MCP issue reads, writes, claim and history | `internal/mcp/server.go:220`, `internal/mcp/server.go:237`, `internal/mcp/server.go:252`, `internal/mcp/server.go:318`, `internal/mcp/server.go:346`, `internal/mcp/server.go:370`, `internal/mcp/server.go:435`, `internal/mcp/server.go:473`, `internal/mcp/server.go:536`, `internal/mcp/server.go:551`, `internal/mcp/server.go:566`, `internal/mcp/server.go:589` | Wrap the JSON rendered into `content[0].text` for issue, attempt, note, and event results. |
| MCP operator results | `internal/mcp/control.go:50`, `internal/mcp/control.go:102`, `internal/mcp/server.go:663`, `internal/mcp/server.go:693`, `internal/mcp/server.go:715` | Wrap operator claim, reset, close, reopen, and release results that carry issue data or closure metadata. Control revisions and ordinary lease status replies stay plain. |
| MCP project, repository, worktree inventory | `internal/mcp/server.go:297`, `internal/mcp/server.go:300`, `internal/mcp/server.go:309` | Wrap stored names, descriptions, and checkout metadata in text results. |
| MCP GitHub import and publication | `internal/mcp/github_tools.go:44`, `internal/mcp/github_tools.go:114`, `internal/mcp/github_tools.go:127`, `internal/mcp/github_tools.go:134`, `internal/mcp/server.go:998` | Wrap import and publication results, including the publication error containing issue context. |
| MCP machine result | `internal/mcp/server.go:945`, `internal/mcp/server.go:998` | Keep `structuredContent` as ordinary JSON with original values. |
| HTTP machine reads | `internal/api/issues.go:106`, `internal/api/issues.go:176`, `internal/api/issues.go:482`, `internal/api/issues.go:1083` | Preserve issue, ready-list, and note data at the JSON transport. |
| SessionStart ready list | `cmd/dibs/cmd_hooks.go:110`, `cmd/dibs/cmd_hooks.go:114` | Wrap the ready list within `hookSpecificOutput.additionalContext`. Keep the header, command guidance, and empty-list message outside. |
| Run and recovery handoff | `cmd/dibs/cmd_issue_run.go:207`, `cmd/dibs/cmd_issue_run.go:274`, `cmd/dibs/cmd_evidence.go:60`, `cmd/dibs/cmd_issue.go:395`, `cmd/dibs/cmd_issue.go:764` | Wrap the prior handoff body on stderr. The full issue view includes the handoff in its notes block. `issue run` executes the caller-supplied command and creates no separate LLM prompt string. |
| CLI issue details and lists | `cmd/dibs/main.go:477`, `cmd/dibs/main.go:515`, `cmd/dibs/main.go:709`, `cmd/dibs/cmd_issue.go:386`, `cmd/dibs/cmd_issue.go:419`, `cmd/dibs/cmd_issue.go:519` | Wrap title, description, acceptance criteria, note bodies, and event payloads in text views. Wrap table rows under the column headings. Keep metadata summaries and JSON output in their existing formats. |
| CLI note and event reads | `cmd/dibs/cmd_issue.go:2120`, `cmd/dibs/cmd_issue.go:2189`, `cmd/dibs/cmd_issue.go:2375` | Wrap note text and event payloads in plain-text command results. Keep their JSON output raw. |
| CLI watch | `cmd/dibs/cmd_watch.go:53`, `cmd/dibs/cmd_watch.go:56`, `cmd/dibs/cmd_watch.go:77`, `cmd/dibs/cmd_watch.go:350`, `internal/watch/navigation.go:145`, `internal/watch/navigation.go:182`, `internal/watch/render.go:15` | Apply the CLI terminal policy to one-shot text and interactive frames. When delimiting, reserve space so the terminal can display both tags, and show a resize message when they cannot fit. Keep the JSON snapshot raw. |
| GitHub import storage | `internal/ghsync/import.go:93`, `internal/ghsync/import.go:101`, `internal/ghsync/import.go:111` | Store the source title and body without delimiter transformations. The description retains its existing source URL prefix. Apply delimiters at read boundaries. |

Each rendered data block uses a fresh 128-bit random ID. The wrapper also
neutralizes the leading angle bracket of every opening or closing tag prefix,
regardless of ASCII case or trailing attributes. The standing instruction
uses the tag name as plain text. The block contains a single matching opening
and closing tag.

HTTP responses, CLI `--json`, and MCP `structuredContent` are data interfaces
for machine consumers. Preserving their values keeps replay, storage, and
downstream parsing lossless. An integration that feeds those values to a
model must delimit the text at its own prompt boundary.

Delimiting is defense in depth against prompt injection. Operator
credentials, tool gates, and OS isolation enforce authority and access.

For afc-196, the CLI issue detail, issue table, note list, and event list
renderers always delimit redirected stdout. On terminal stdout,
`DIBS_UNTRUSTED_DELIMITERS` defaults to `auto`, which retains the boundary
when a nonempty agent or CI environment marker or a known agent ancestor is
present. `always` retains the boundary, `never` selects plain terminal text,
and an invalid value retains the boundary. Recovery output, hook context,
and MCP text keep their unconditional boundaries.

For afc-202, decide once at watch startup using the same stdout and
automation checks. Plain frames use the rows otherwise reserved for the
notice and tags. Both modes strip terminal controls from interactive data.
