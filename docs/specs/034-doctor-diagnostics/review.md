# Review

Doctor resolves an executable MCP sibling before PATH, compares binary
versions and known dev revisions, and reports differing PATH copies.
It checks registered paths and paginates stale in-progress issues
through the read-only coordinator API. Prune hints use stable repository
IDs when names are ambiguous or can change in the shell or CLI. Integration
warnings group stale checkouts by repository and identify the preferred
checkout.

Focused tests cover missing and older MCP binaries, version and revision
mismatches, sibling precedence, missing and invalid worktree paths, an
unreachable daemon, and stale lease boundaries over multiple pages.
Real Git fixtures cover grouping, primary selection, and current checkout
association through either its listed path or Git common directory. A
scratch Unix-socket daemon verifies the built CLI's text and JSON output
and both version flags without an active socket for the MCP binary.
GitHub and service-manager probes were stubbed in that CLI fixture.

| Check | Result |
| --- | --- |
| `gofmt -w .` | Passed |
| `go build ./...` | Passed |
| `TMPDIR=/tmp go test -race ./internal/doctor/... ./cmd/dibs/...` | Passed |
| `TMPDIR=/tmp go test ./...` | Passed |
| `TMPDIR=/tmp go test -race -count=1 ./cmd/dibs -run '^TestDoctorDiagnosticsCLI$'` | Passed |
| `git diff --check` | Passed |

All coordinator fixtures used isolated state.
