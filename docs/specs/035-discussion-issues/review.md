# Review

Status: **In progress — SDD packet approved by owner.**

## Pre-approval checklist

- [x] Reconciled against current codebase (`24c4573`): `issues`, `notes`,
      `migrations/`, `internal/store/sqlite/`, `internal/api/`, `cmd/dibs/`,
      `internal/mcp/`, `internal/untrusted/`.
- [x] Covers blind Round 1 visibility & side-channel closure, round/size caps,
      moderator role, closure rules, data-not-instructions boundary, and
      per-round size/token cost reporting.
- [x] Owner approval of `requirements.md`, `design.md`, and `tasks.md`.
- [ ] Implementation and tests (`T1`–`T5`).
- [ ] Real 3-CLI demo and final verification (`T6`).


## Phase A (T1–T2)

Migration 0014 rebuilds the issues table and checks foreign keys before
commit. The discussion store isolates round notes and enforces the reveal
barrier, lifecycle, authorization, and replay rules. The seven HTTP routes
and their Go client methods use the same store boundary.

Verification covers populated upgrades, rollback on foreign-key violations,
blind reads and event redaction, round and byte caps, moderator and operator
paths, replay, and budget accounting. The CLI, MCP discussion tools, protocol
documentation, and real-agent demo remain separate tasks.
