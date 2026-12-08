# Design and threat model

| Surface | Boundary |
| --- | --- |
| Model context, transcripts, MCP client logs | Both result channels contain a session capability. The raw daemon token stays in the server process. Redact known secret values before rendering either channel, including errors and publication outcomes. Existing untrusted delimiters still frame stored text. The handle can authorize actions in its live session, so treat transcripts and claim replay IDs as sensitive. |
| Stdio lifetime and reconnect | Handles exist only in the server's memory. EOF, disconnect, or shutdown performs no lease release. Exact claim replay with the same arguments and operation ID returns the same retained handle on that process. A new process exchanges the replayed daemon result for a fresh handle. |
| Expiry and memory | Use 128 random bits encoded as lowercase hex. Evict past-expiry entries on insert and lookup. At 1,024 entries evict the earliest expiry, then oldest creation time. A successful heartbeat may extend the recorded deadline. A small bounded history also covers redaction after eviction. |
| Operator recovery | Use operator-authenticated `operator_release_issue` or `dibs-op issue operator-release` when replay cannot restore usable ownership and recovery must happen before expiry. Model-facing operator claims use their operator session's own handles. |
| Daemon authority and restart | SQLite WAL remains the sole authority for leases, fencing, and operation replay. A transport outage leaves the live handle alone. After the daemon restarts on the same DB, the surviving MCP process can use an unexpired handle subject to daemon checks. |
| CLI and HTTP | HTTP lease credentials and shell token environment remain channel-specific. MCP derives lease authority from a handle lookup and never reads `DIBS_LEASE_TOKEN` or `DIBS_LEASE_TOKEN_FILE`. |

Claim binds the handle to both issue identifiers when available. On replay,
matching current lease metadata can extend the handle beyond the historical
claim receipt's deadline without changing the receipt. Lookup may
resolve a missing alias before checking the binding. Replay after
release, handoff, or close still goes to the daemon, which checks the
operation ID before rejecting a fresh stale-lease mutation. A metadata update
that explicitly supplies lease credentials must still own the lease after
the replay check, even when the daemon has already removed the lease row.
