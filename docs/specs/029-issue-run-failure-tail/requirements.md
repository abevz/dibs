# Requirements

- R1. Stream stdout and stderr live while keeping separate bounded tails.
- R2. Record the child exit code with up to 2 KiB and 40 lines per stream
  in the existing failure HANDOFF note. Omit empty streams.
- R3. Redact lease and operator tokens before line and byte trimming.
  Support an optional Go regular expression and reject invalid patterns
  before claiming. Normalize control characters and invalid UTF-8.
- R4. Preserve successful close metadata, exit behavior, lease retention,
  and the read-side boundary for untrusted recovery text.
