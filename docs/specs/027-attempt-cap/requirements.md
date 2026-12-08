# Requirements

- R1. Default to three failed or expired attempts per issue. An integer
  setting can change the cap, and zero disables enforcement.
- R2. Count holder handoffs and lease expiries once per generation since
  the last close or operator reset. Exclude voluntary releases and stops.
- R3. Suppress ready and new claims, show the dispatch block, and write one
  audit note and event per reset window when the cap is materialized.
- R4. Authenticate and audit operator overrides and resets. Override still
  enforces active ownership, terminal states, issue type, and dependencies.
- R5. Expose the result through issue reads, CLI, watch, and operator MCP.
