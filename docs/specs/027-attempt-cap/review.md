# Review

afc-191 is implemented on `dd168c6`. The shared dispatch evaluator projects
attempt caps in ready, issue reads and watch. Holder handoff and a claim
refused after expiry materialize the cap and its audit records. Operator
override and reset use the existing authentication and operation ledger.

## Verification

- `gofmt -w .` passed.
- `go build ./...` passed.
- `TMPDIR=/tmp go test ./...` passed with a default cap of three. Existing
  test invariants required no change. New tests cover handoff, expiry, mixed
  outcomes, generation deduplication, release exclusions, reset boundaries,
  ownership and dependency checks, and operator interfaces.
- The CLI tests exercised a migrated in-memory database behind a scratch
  socket. Startup validation was checked against a scratch database path.
- `git diff --cached --check` passed.

## Scope

This packet uses the existing SQLite schema. A materialized blocked issue
requires operator recovery if the configured cap is later disabled. Override
permits one claim and keeps the existing attempt window. Architect review
is the next gate for the local branch.
