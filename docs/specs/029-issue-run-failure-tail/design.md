# Design

At baseline `8fa03b5`, issue run claims before starting the subprocess
(`cmd/dibs/cmd_issue_run.go:191`), connects its streams directly
(`cmd/dibs/cmd_issue_run.go:274`), waits for completion
(`cmd/dibs/cmd_issue_run.go:303`), and stops heartbeat before deciding
the outcome (`cmd/dibs/cmd_issue_run.go:329`). Successful runs send the
existing close request (`cmd/dibs/cmd_issue_run.go:384`). Failure writes
a recovery note and retains the lease (`cmd/dibs/cmd_issue_run.go:411`,
`cmd/dibs/cmd_issue_run.go:430`). Ownership loss returns before the
note path (`cmd/dibs/cmd_issue_run.go:342`).

Validate `DIBS_REDACT_REGEX` before claim. Tee the live streams into
independent mutex-protected byte rings. Each ring stores at most 2 KiB
plus 512 bytes of lookbehind, using O(bound) memory regardless of total
output. Separate rings let noisy stdout leave the stderr budget intact.
The tee captures the child streams through pipes. Stdin still comes from
the caller, and JSON mode keeps live child output on stderr.

On the existing recovery-note path, snapshot each ring, mask recognizable
partial token fragments at the retained edge, and replace literal
`DIBS_LEASE_TOKEN` and parent `DIBS_OPERATOR_TOKEN` values before trimming.
An optional Go RE2 pattern replaces additional matches in the retained
window with `[REDACTED]`. Normalize line endings, remove controls, and
repair invalid UTF-8. Cap each nonempty stream to the last 40 lines and
then 2 KiB at a valid rune boundary. This order keeps bytes discarded
during final trimming from concealing a token that was otherwise complete.
Report truncated streams and omit empty ones. The stream header reports
the child exit code, including zero when a clean child lacked its completion
marker. Keep the existing supervisor summary, recovery file, and exit status.

Only the stored failure note gets the extra block. Live output streams as
before, and successful runs attach no output tail. afc-192 delimits the
saved HANDOFF body on model-facing reads
(`cmd/dibs/cmd_evidence.go:61`, `cmd/dibs/cmd_issue_run.go:207`).
The delimiter marks stored bytes as data. Credential and process
boundaries enforce authority.
