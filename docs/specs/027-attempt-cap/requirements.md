# Requirements

- R1. Default the failure budget to three. A positive
  `DIBS_MAX_AUTO_ATTEMPTS` changes the budget. Zero disables both limits.
- R2. Count each generation once after the most recent `issue_closed`,
  `issue_operator_closed` or `attempt_cap_reset`. Only `lease_expired` and
  `issue_released` with `end_reason=failed` spend the budget. Handoff,
  progress, review, blocked and need_owner outcomes preserve the count.
- R3. Stop automatic dispatch after five consecutive `released` outcomes
  each held for less than 60 seconds. Any other completed attempt ends
  the streak. A window boundary clears both counters.
- R4. Exclude capped issues from ready. Show the triggering reason and
  count on issue reads and in the cap audit. Refuse batch runs, scheduled
  claims and unflagged API or MCP claims with `attempt_cap_reached`.
- R5. Permit an explicit manual claim through the cap with a warning on
  stderr and an audited claim. Keep operator controls, dependencies,
  manual blocks, issue type, terminal status and lease ownership checks.
  Both interactive claims and authenticated operator overrides preserve
  the attempt window. Operator reset reopens a cap-blocked issue without
  an active lease. Preserve replay protection.
- R6. Materialize idle lease expiries in the daemon within a sweep interval
  of at most 60 seconds. Return expired in-progress work to open, clear
  claim time and apply any resulting cap atomically.
