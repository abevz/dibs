# Review

afc-136 is implemented on `8fa03b5`. The recovery note records bounded
stdout and stderr independently, with the child exit code when output
is available. Literal token redaction and optional regex redaction run
before the final trim. The private recovery file, lease retention, and
normal successful close behavior remain in the existing paths.

## Verification

- `gofmt -w .` passed.
- `go build ./...` passed.
- `TMPDIR=/tmp go test ./...` passed. Tests covered multi-megabyte capture,
  UTF-8 boundaries, literal and optional redaction, truncated token
  fragments, independent streams, success, failure, cancellation, missing
  completion and recovery read-back through the untrusted-data delimiter.
- `TMPDIR=/tmp go test -race ./internal/runoutput` passed.
- `git diff --cached --check` passed. The canonical and embedded protocol
  copies match.

The command tests used a scratch socket backed by migrated in-memory SQLite.
The live stream is still emitted as the child writes. The subprocess sees
pipes for stdout and stderr. The retained tail is redacted for storage and
the existing read-side delimiter marks it as data.
