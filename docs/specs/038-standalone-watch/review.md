# Review

Implementation and local verification complete for afc-229 (M-007).

- R1. The original issue read sent OSC 11 and DSR 6n and took 5.035 s.
  After the split, 100 successful reads on an unanswered Linux PTY sent
  no escapes. Non-race p50 was 8.786030 ms, p99 was 9.939474 ms and
  maximum was 9.951626 ms. The dependency guard passed for both the
  CLI and the plain watch package.
- R2–R3. Snapshot goldens, the moved board tests, direct help and version,
  interactive delegation and terminal restoration on SIGTERM passed.
  A scratch installation started its own daemon, stayed live with no
  events, exited on q and created a multiline issue with priority 3.
  The first poll omits the cursor when recent history is empty because a
  zero sequence cannot identify a previous event.
- R4. Source installation, native Linux amd64 packaging, installation,
  reinstallation and first use passed. The other three archive targets
  used fixtures for checksum and formula checks. Native runs on those
  platforms remain for release CI. The release workflow adapts the
  generated installer and formula. Existing self-update and rollback
  continue to manage only the three core binaries.
- Formatting, vet, lint, focused and repository-wide race tests and
  the repository build passed. Cross-compilation of the touched packages
  for macOS arm64 passed. No release or service switch was performed.
