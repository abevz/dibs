# Review

afc-192 is implemented on `e0a45be`. The output boundaries in the design
inventory delimit text with fresh IDs and neutralize embedded tag prefixes.
Binary invocation, GitHub import storage, HTTP JSON, CLI JSON, and MCP
structured values retain their established contracts.

## Verification

- `gofmt -w .` passed.
- `go build ./...` passed.
- `TMPDIR=/tmp go test ./...` passed. Tests cover matching and mixed-case
  tag lookalikes, fresh IDs, trusted hook guidance, publication errors, CLI
  issue and note text, the watch snapshot layout, bounded interactive frames,
  and lossless JSON results.
- The CLI and MCP wire tests used scratch sockets and databases. The
  protocol's canonical and embedded copies match.
- `git diff --cached --check` passed.

## Scope

Delimiter handling is an output transformation. The full issue view groups
notes and event payloads in one block, including prior handoffs. Structured
metadata and ordinary status tool responses retain their existing formats.
Interactive watch removes terminal controls from data and preserves complete
marker lines within the available frame. Operator and isolation gates enforce
permissions.

## afc-196 follow-up

A scratch daemon and locally installed CLI verified `ls`, `issue list`,
`issue ready`, `issue get` (brief and full), `issue note list`, and
`issue events list` using terminal and redirected stdout. Human terminal
output is plain by default. Each supported environment marker and a known
agent ancestor behind an intermediate process retain the boundary on a
pseudo-terminal. Tests cover `always`, `auto`, `never`, and an invalid mode,
including the mandatory boundary with `never` on redirected stdout. JSON
output retains its format under `always`.

## afc-202 follow-up

Interactive watch and text snapshots now use the same terminal policy as
issue reads. The human board regression failed on the unconditional notice
before the fix. Focused tests cover the plain board, narrow issue details,
control filtering, bounded wrapped frames, redirected text and JSON.
A scratch install with an isolated daemon verified live and one-shot output
on a human PTY, a CI-marked PTY and a terminal with `always`. A pipe retained
the boundary with `never`. The JSON snapshot parsed without text tags.
