# Review

afc-194 is implemented on the `35d4c87` baseline. Ready lists and new claims
evaluate the same operator control policy. Issue reads and watch show the
effective restriction. Claims from `issue run` include the execution checkout
when it can be resolved. Authenticated operator claims record the override
reason, and exact replay retains the original claim outcome.

## Verification

- `gofmt -w .` passed.
- `go build ./...` passed.
- `go test ./...` passed. Store and API tests used embedded SQLite migrations.
  The CLI test used an isolated daemon and verified dispatch refusal before
  child launch, operator replay, and token exclusion from the child environment.
- `git diff --cached --check` passed.

## Scope

Packet 025 governs enrolled running-agent control. Packet 026 covers dispatch
through the ready and claim paths and uses the existing control and event
tables. Attempt caps remain in afc-191. Validation used local fixtures and a
scratch socket. The branch is ready for architect review.
