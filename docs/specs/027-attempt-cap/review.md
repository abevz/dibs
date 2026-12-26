# Review

afc-224 implements the split cap in the existing event history and issue
status model. This revision replaces the handoff-counting rule from
afc-191. No migration or change to the required store interface is needed.

## Verification

The original binaries failed all three new lifecycle scenarios. Ordinary
handoffs exhausted the old limit, the fifth fast release left work open,
and an idle expiry remained unrecorded.

Focused tests passed against migrated scratch databases and isolated
daemon processes. Coverage includes distinct generations, mixed failures,
progress, the 60-second cutoff, disabled limits, both close paths,
a reset during ownership, controls, dependencies, and replay with changed
claim permissions. The binary tests verify ready filtering, batch refusal,
scheduled refusal, authenticated override, manual warning and audit.
The expiry scenario leaves the daemon idle between a one-second claim
and the first read after several 200 ms ticks.

## Boundaries

The public handoff endpoint still emits an ordinary handoff. Explicit
failure outcomes are tested at the store transaction boundary. Existing
blocked rows are preserved across configuration changes. Operator reset
can reopen a recorded cap without clearing a manual block.

This is a local revision for architect review. Deployment and live data
changes are outside this packet.
