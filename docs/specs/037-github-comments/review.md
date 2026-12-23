# Review

The owner request for afc-173 names issue discussion and PR comments.
This packet covers those reads. No additional public posting behavior
was requested. Opt-in import and a separate read command preserve
existing command behavior.

Checked against baseline `2d897a2` before implementation. CLI and MCP
share `ghsync.Import`. The current paginated reader returns bodies and
permalinks for marker detection. It needs more fields for review context.
`issue get --full` already displays the stored description.

## Implementation and verification

- R1–R2. The CLI and MCP share one opt-in snapshot before issue creation.
  Focused tests cover defaults, repeat imports, source rejection, canonical
  URLs, empty and oversized discussions, control characters, unchanged
  acceptance criteria and API errors without partial creation.
- R3–R4. Both clients read inline PR feedback through the existing
  paginated GitHub client. Tests cover invalid references, multiple pages,
  replies, current and original lines, file comments, missing users,
  malformed JSON, API failures, text delimiters and structured output.
- Focused coverage reached every statement in the new shared comment
  functions, PR reference parser and both PR handlers. The 64 KiB limit
  applies to stored discussion text. The GitHub client still buffers all
  fetched pages before rendering.
- Scratch installations of all three binaries passed read-only GitHub
  checks using an isolated HOME, database and socket. Verified CLI and
  MCP imports, repeat import, full details and empty PR results against
  the sandbox. On a PR with two inline comments both clients returned
  identical arrays without a running scratch daemon.
- Formatting, build, vet and repository lint passed. The PR records the
  full-suite results and independent review for the delivery revision.
  No schema change, service switch or new GitHub write is part of 037.

## Review correction

The first review found that display filtering changed stored comment
bodies. Tests reproduced the difference with CRLF, escape and bidi
characters. Storage now preserves the original body. Only CLI text
views filter terminal controls. The MCP test checks the original bytes
in structured output for both import and review reads.

## Full suites

`go test ./...` passed. In both `go test -race ./...` runs every
changed package passed, but the full command exited 1. The unchanged
`internal/store/sqlite` package exceeded Go's ten-minute deadline.
The first run timed out during the coordination matrix, the second
during parallel tests including `TestGetRepo` and `TestReleaseLease`.
Neither run reported a data race. The SQLite test dependency list
excludes the changed packages. Follow-up afc-214 tracks the timeout
under the repository verification budget.
