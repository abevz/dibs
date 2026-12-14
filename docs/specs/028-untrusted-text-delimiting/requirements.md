# Requirements

- R1. Mark model-bound issue text, notes, and imported text as data. Use a
  fresh random delimiter ID and neutralize delimiter prefixes inside the data.
- R2. Keep operational guidance outside the SessionStart ready list.
- R3. Preserve stored bytes and machine-readable HTTP, CLI, and MCP payloads.
- R4. Verify the output boundaries with mismatched and matching delimiter
  lookalikes, including mixed case, and preserve the existing text fields.
- R5 (afc-196). Keep the boundary mandatory on redirected stdout. For
  plain-text CLI issue, note, and event reads on terminal stdout, detect
  automation from environment signals and known ancestor processes. Use
  plain text by default for human terminals and support explicit terminal
  overrides.
- R6 (afc-202). Apply R5 to interactive watch boards, details and text
  snapshots (`--once`). Preserve terminal control filtering and R3.
