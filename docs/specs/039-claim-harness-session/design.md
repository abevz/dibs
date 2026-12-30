# Design

Only a fresh `dibs issue claim` reads `CLAUDE_CODE_SESSION_ID` or
`CODEX_THREAD_ID`. Require one unambiguous UUID. Ignore malformed values and
omit both fields when both variables are populated. The supervisor claims
before its child exists. Neither it nor a long-lived MCP server or daemon
can identify the caller's transcript from its own environment.

Add the optional pair `harness` (`claude_code` or `codex`) and
`harness_session_id` (hyphenated UUID) to the claim request and event payload.
Validate the pair before mutation. Include it in the operation fingerprint
only when present and reuse the journaled pair on retries. Leave the lease
row, credential lookup, process `session_id` and authorization unchanged.
The existing JSONL event envelope carries the full payload after lease removal.
