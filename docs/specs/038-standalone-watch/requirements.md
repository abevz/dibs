# Requirements

- R1. Core commands must start without loading the interactive UI stack.
  A warm issue read on an unanswered Linux PTY must exit successfully in
  under 50 ms without sending terminal queries.
- R2. Keep the text and JSON snapshot contracts and interactive issue creation.
  Preserve the watch board, viewer precedence, refresh settings and framing.
- R3. Support direct invocation, daemon startup, help, version and graceful
  shutdown in dibs-tui. Interactive watch should find a sibling or PATH
  executable and explain snapshot alternatives when missing.
- R4. Install the companion in source and release installations without
  breaking the existing three-binary update archive contract.
