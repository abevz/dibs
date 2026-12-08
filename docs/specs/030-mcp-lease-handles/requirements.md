# Requirements

- Return an opaque `lh_<32 lowercase hex>` capability from MCP claim tools.
  Require it and the claim's positive generation for fenced mutations.
- Bind handles to one MCP process and one issue. Reuse an existing handle
  for same-session claim replay. Recover across sessions by repeating the
  original claim arguments and `operation_id`.
- Evict expired and excess entries in memory. Keep entries available for
  terminal-operation replay within those limits. EOF and termination leave
  daemon leases alone.
- Reject any top-level `lease_token` argument with `invalid_lease_handle`.
  Use the same code for unknown, expired and wrong-issue handles. Reject a
  mismatched generation with `lease_generation_mismatch`.
- Keep known raw lease secrets out of both MCP result channels and out of
  MCP schemas. MCP lease authentication reads neither CLI token environment
  variable. Preserve existing HTTP and shell contracts.
- Verify replay, fencing, redaction, and daemon restart using isolated tests.
