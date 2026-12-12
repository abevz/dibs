# 016 Adoption Tasks

The live coordinator issues determine claim and execution status. This file is
the canonical packet slice map. `afc-128`–`afc-134` and `afc-137` already exist; do not
recreate them. Every child gets one worktree and one PR. None is implemented by
this packet-authoring task. Completion requires its acceptance evidence in
`review.md`, not merely a file or a passing unrelated suite.

| Slice | Issue | Wave | Depends on | Acceptance evidence |
| --- | --- | --- | --- | --- |
| Rename product, CLI, daemon, and compatibility aliases | `afc-137` | A, before public tag | Packet approval | `dibs`/`dibsd` names and intended repo path in release assets/docs; new `DIBS_*` variables plus old `AF_*` and socket/DB paths work against the old live canonical DB until explicit migration; no second DB silently created; migration test and installed-binary check; topics supplied to owner. |
| Propagate coordinator guidance to coordinated repos | `afc-144` | A, follow-up | `afc-137`, `afc-116` | `dibs init` refreshes every in-scope managed block with the no-token-on-argv rule; handwritten workflow text uses `dibs`; per-repo changes are ready for owner push, with the local-only `hybrid-cloud-optimizer/AGENTS.md` exception. |
| Release path | `afc-128` | A | `afc-137` (done) | Build four Linux/macOS release archives; package a tag-pinned `install.sh` that supports `curl -fsSL <release URL>/install.sh \| sh /dev/stdin` and verifies the archive checksum; install under `~/.local/bin` without sudo and print a PATH hint. Verify each advertised archive on its native OS/architecture using the actual packaged installer, including a repeat install; record evidence. Document inspection, version selection, and removal. Generate a checksum-pinned Homebrew formula; advertise a tap, `go install`, and AUR only after each is tested. The owner alone pushes the public v0.1.0 tag. |
| Recover tag publication and public smoke | `afc-153` | A, release follow-up | `afc-128` | Restore and verify the remote annotated tag ref after checkout; a regression fixture reproduces checkout's peeled-tag overwrite. Dispatch public-URL installation and first-use smoke on all four advertised runners for an already published version without republishing it. Record RC2 failure/recovery and successful public-smoke evidence. |
| Init and first-use daemon | `afc-129` | A | `afc-137` | Fresh Git repo infers project/repo/worktree; ambiguous Git context asks; install, init, create, claim works in four commands and at most two minutes on a clean supported machine without `make`/service manager; concurrent first-call singleton lock test and failure-path tests. |
| Live watch | `afc-130` | A | Packet approval | Ready, active lease/TTL, blocked, and recent events refresh from daemon API only; disconnection clear; GIF-ready view. |
| Active lease process diagnostics | `afc-151` | A, watch follow-up | `afc-130` | `issue run` reports its supervisor PID and host in session metadata; watch text and JSON label these as self-reported and show unknown for ordinary manual, legacy, or expired leases; ownership stays token/generation based. |
| Manual claim process diagnostics | `afc-152` | A, watch follow-up | `afc-151` | New CLI manual claims report an available caller ancestor PID and host in watch text/JSON; explicit session IDs, old/MCP claims, and retry replay behave as documented; diagnostics never imply liveness or ownership. |
| Newcomer README | `afc-131` | A | `afc-128`, `afc-129`; GIF from `afc-130` when available | First screen: pain, truthful GIF, tagline, four verified commands with release-pinned install plus download-inspect-run alternative; describe dibs on its own terms without a Beads comparison; architecture/SDD history in `docs/`; release and timing claims match evidence. |
| Claude Code/Codex hooks | `afc-132` | B | `afc-102`, `afc-120`–`afc-122`, packet approval | Ready list shown without claim; explicitly selected work uses one-shot `issue run --require-complete`; two parallel sessions cannot own the same issue; lost session is reclaimable; unfinished command writes atomic `HANDOFF:` after ownership check; install documented. Auto-selection deferred beyond RC2. |
| Parallel runner recipe | `afc-133` | B | `afc-102`, `afc-120`–`afc-122`, packet approval | Supersedes the original built-in swarm slice. The Bash recipe creates matching worktrees and branches after the atomic claim, isolates failures, and retains checkouts for explicit cleanup. Includes scratch-daemon smoke and verified Claude Code, Codex, and CLI/tmux guides. Built-in `dibs swarm` is a non-goal. Independent of `afc-134`. |
| README race demo | `afc-158` | C | `afc-130`, `afc-132` | Delivered in PR #103: `contrib/demo/record.sh` records two agents contesting one claim with exactly one owner, distinct completed issues, and `HANDOFF` recovery, using isolated temporary state. |
| Race demo recovery | `afc-201` | C | `afc-158`, `afc-185` | R-09 follow-up for `afc-134`. Verify the retained lease, explicit handoff and peer retry on release binaries. Reject unrelated failures and stale recovery attempts. See [review](review.md#afc-201--race-demo-recovery). |
| Launch | `afc-134` | C | `afc-130`, `afc-132`, `afc-158`; public release and owner sign-off | The `afc-158` demo, re-run against the published release binaries, shows distinct issues with no double claim; owner writes/publishes final post with accurate single-writer and shared-state claims, without a Beads comparison. The parallel runner (`afc-133`) is independently verified. |

## Order and handoffs

1. Owner reviews the updated packet and records approval in `review.md` and
   on `afc-127` before closing it. This PR does not claim that approval.
2. `afc-137` owns the distinct rename and blocks `afc-128` and `afc-129`.
3. Wave A may progress alongside packet 015, but public claims and the tag
   wait for tested install and first-use evidence.
4. Wave B starts only after all named safety blockers are closed with reviewed
   evidence. Wave C follows its verified demo and owner publication approval.

The epic's end-to-end measure is install, init, create, claim in four commands
and at most two minutes on a clean supported machine without `make` or a
service manager. Record the exact command transcript and elapsed time in the
implementation review.

## afc-141 repository relocation

- [x] Add the daemon/API/CLI relocation operation, atomic path update, operation replay, and audit event.
- [x] Verify same Git store, all worktree mappings, collision rejection, idempotency, retained IDs, and lookup after move in tests and a scratch daemon.
- [ ] Relocate the live af-coordinator registration from the compatibility symlink to `~/github/dibs/main`; verify doctor and path lookups, then remove the compatibility symlink.

- [x] afc-142 Remove legacy binaries/env/deprecation paths and installer aliases.
- [x] afc-142 Migrate known consumers; preserve existing DB identity; test clean
  install, lifecycle variables, canonical-only config and consumer checks.
- [x] afc-142 Record breaking change and retire the disabled legacy unit/path.

## v0.2.0 lease lifecycle and integration guidance

- [x] `afc-188` Implement and verify transaction-scoped latest close, the
  lease-fenced handoff and release syntax, CLI help, MCP, and retry diagnostics.
- [x] `afc-187` Implement and verify token-file handling guidance, v:3 init
  and doctor, owner recovery commands, and the release upgrade notice.
