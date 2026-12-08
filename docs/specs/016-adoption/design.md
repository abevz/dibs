# 016 Adoption Design

Status: draft pending owner approval. This packet specifies external behavior
and gates; implementation details remain with the corresponding child slice.

## Boundaries and flow

```text
newcomer: release install -> dibs init -> dibs issue create -> dibs issue claim
                                  |                   |                    |
                                  v                   v                    v
                            local dibsd --------> Unix socket API ------> SQLite

agent: ready view -> selected issue -> issue run -> fenced lease lifecycle
recipe: N issue-run supervisors -> successful claim -> worktree and branch
watch: daemon API -> read-only terminal view
```

`dibs` is the public CLI name, `dibsd` the daemon name. Keep the local daemon
as the sole writer; first-use convenience may launch it but must use the same
DB singleton lock and startup checks as explicit start. The CLI waits for a
healthy socket, handles concurrent first calls without two writers, and
reports startup errors. New `DIBS_*` environment variables are introduced;
existing `AF_*` variables and old socket and DB locations are deprecated
aliases. The old live DB remains canonical
until an explicit migration; the rename slice must prove no second DB is
silently created. Its compatibility test covers legacy and new names.

`init` derives identifiers from Git metadata, including the actual worktree,
then shows the detected mapping before creating coordinator records. Ambiguous
Git context must ask the user; missing Git context must produce an actionable
error, never a guessed global project. The clean-machine measurement includes
the tested release install, init, issue creation, and successful claim against
the started daemon.

`watch` uses existing list/ready/event APIs where sufficient; if lease/TTL or
blocked data are unavailable, add a bounded read-only API surface in its own
slice. Existing Charmbracelet dependencies may be reused. Keep display state
out of the authoritative database and never call mutation endpoints while
refreshing. A disconnected view labels its data stale.

The CLI's manual `issue claim` writes a typed `dibs-claim:v1:<host>:<pid>`
session ID when the caller did not supply `--session-id`. The PID names a
caller ancestor at claim time, not a live lease supervisor. `watch` parses
this alongside `dibs-run:v1` and treats both as self-reported. Claim retries
persist the holder, TTL, invocation mode, and session ID with the operation ID
so `--retry-last` and reuse of the same `--operation-id` send the original
fingerprint even from another process. New records use a `.json` claim journal;
old ID-only `.op` journals remain readable without interpreting their contents
as JSON.

Hooks are thin client-side integrations over `issue run`. SessionStart presents
ready items and does not claim. The selected issue enters the normal
claim/heartbeat/cancel/close-or-handoff path. The one-shot agent command uses
`issue run --require-complete`; its completion
marker permits closing only after `dibs hooks complete`. An unfinished command
exits without that marker, so `issue run` writes a recovery `HANDOFF:` note
and retains the lease until TTL. Any hook unable to prove lease ownership must stop work; it must
not assume success from an absent response.

## afc-133 parallel runner boundary (2026-12-08)

A built-in `dibs swarm` command is outside the product scope. The
[parallel recipe](../../../contrib/examples/parallel-run.sh) launches
ordinary `issue run` supervisors with distinct actor labels. A successful
claim starts the child wrapper, which creates or reuses the issue branch
and worktree and runs the supplied command. A refused claim leaves Git state
untouched. The child receives the regular issue-run lease environment.
Attempted IDs and worker counts live in temporary launcher state.

The daemon already owns eligibility, lease fencing, completion and recovery
notes. Failed attempts keep their checkouts and leases under the existing
policy. The runner joins all workers and reports their results. Git cleanup
and PR publication remain explicit operator or harness actions. The
[parallel guide](../../parallel-agents.md) documents controls, recovery,
and the three harness setups.

## Wave B dependency contract

Both `afc-132` and `afc-133` are blocked on all of `afc-102` and
`afc-120`–`afc-122`, not merely on their docs. The concrete packet 015
guarantees they consume are:

| Guarantee | Hook reliance | Parallel runner reliance |
| --- | --- | --- |
| R-02 single mutation authority and DB singleton | Hooks use daemon API only | Concurrent first use and all workers share one daemon |
| R-03 atomic ready-qualified claim and R-07 computed ready graph | Two sessions cannot both acquire one item | N workers drain distinct eligible issues |
| R-04–R-08 token, generation, expiry, lifecycle and daemon time | Stop/close cannot act after ownership loss | Failed or stale worker cannot close a successor's issue |
| R-09–R-10 idempotent retry and crash recovery | Ambiguous hook outcome can be reconciled | Restart or lost response cannot duplicate a claim/result |
| R-11 `issue run` cancellation and typed errors | Lost lease stops agent work | Lost lease stops child command in its process group |
| R-12–R-13 audit and production-like race proof | Session behavior can be checked | Demo claim uniqueness has evidence beyond UI |

`afc-120` repairs MCP lease-generation schemas and propagation; `afc-121`
propagates invocation mode into MCP audit events; `afc-122` makes CLI parsing
reject malformed machine arguments before mutation. A hook or runner release must
verify these actual surfaces, not infer safety from packet 015 text. Wave A's
first-use daemon also relies on R-02, but it can be built concurrently and
must prove the singleton race before release.

## Dependencies

Reuse Go stdlib, the current SQLite driver, Git CLI, and existing terminal UI
packages. No new dependency is approved by this packet. A child task proposing
one must document the required capability, why stdlib/current packages do not
suffice, version/license, and maintenance cost before adoption. No framework,
DI container, daemon plugin system, or network service is introduced.

## Distribution

The primary quickstart install is
`curl -fsSL <release URL>/install.sh | sh /dev/stdin`. The `install.sh` release
asset embeds the selected tag, not a script fetched from `main`. It reuses the
checksum-verifying `contrib/install/install-release.sh` and selects the archive
and manifest from that same release. It installs to `~/.local/bin` without sudo
and prints a PATH hint. Document download-inspect-run, version selection,
repeat install, and binary removal without deleting runtime data.
Release verification exercises the actual asset and checksum manifest on each
advertised Linux and macOS architecture before publication. The release
package generates a checksum-pinned Homebrew formula; advertise a tap,
`go install`, or AUR only after that channel is verified. The owner pushes the
public tag.

For tag-triggered publication, restore the remote annotated tag ref after
`actions/checkout` and verify that it peels to the event commit before using
its annotation as release notes. Checkout may otherwise replace the local tag
ref with the peeled commit. A manual public-smoke dispatch names an already
published version and runs the same four-platform URL-install job without
invoking the publish job. This is a recovery path, not a second release.

## Owner decisions recorded from `afc-127` notes (2026-09-23)

1. **Launch identity:** product/CLI `dibs`, daemon `dibsd`, intended repo
   `abevz/dibs`. Rename is a distinct wave-A task before the public tag.
   Retain `AF_*` variables and old socket/DB paths as deprecated aliases.
   GitHub topics: `ai-agents`, `claude-code`, `worktree`, `coordination`.
2. **Plugin claim policy:** SessionStart shows ready work for agent/user choice.
   RC2 requires explicit issue selection; auto-selection is deferred.
3. **Swarm command/result:** arbitrary command after `--`, issue-run context in
   environment, built-in Claude Code preset. Branch per issue by default; PR
   creation is later opt-in `--pr`. Document each harness recipe and verify at
   least three end to end.
4. **Daemon start:** `dibs` forks `dibsd` on demand if socket is absent;
   explicit `dibs daemon start/stop` remains. Service-manager units are
   optional. Concurrent first calls must pass a lock-file singleton test.
5. **First claim target:** install, init, create, claim in four user commands
   and at most two minutes; no `make`, service manager, demo issue, or seed
   issue is needed.
6. **One-shot lifecycle:** Claude Code and Codex `Stop` is turn-scoped. The
   explicit one-command `issue run --require-complete` wrapper handles unfinished
   work through atomic `HANDOFF:` after the child exits, with ownership fencing.
7. **Swarm cleanup:** retain failed/incomplete worktrees; remove only
   verified, merged, unreferenced worktrees through explicit cleanup.
8. **Distribution:** the release-pinned `install.sh` asset is the primary
   one-line install; also provide the inspect-before-run alternative, Homebrew
   tap, `go install`, and AUR package. Defer other channels.
9. **Public tagline:** "Your AI agents call dibs on work. Exactly one wins."
10. **Legacy paths and Git context:** the old live DB remains canonical until
    explicit migration. Ask on ambiguous Git context; never guess.

The public repository rename and topics are owner-side publication actions,
not actions in `afc-127`.

## Later owner direction for newcomer wording

The saved [delivery plan](implementation-plan.md) records the owner's later
decision to explain dibs through its own use cases without a Beads comparison.
This supersedes the comparison clause in the original packet approval for the
README and launch copy. The development `watch` demo must also identify its
build until a published release includes it.

## Repository relocation (afc-141)

`POST /v1/repos/{repo_id}/relocate` accepts `new_canonical_git_dir`, `operation_id`, and `actor`. `dibs repo relocate --repo <id> --new-path <path> [--operation-id <uuid>]` calls it. The CLI supplies a fresh UUID when omitted and prints it for retry. The daemon reads the current repository and registered worktrees, resolves each old/new Git common dir and per-worktree git dir with `git rev-parse`, and compares their real filesystem paths. For an init-created `.git` canonical path it maps from the main worktree's parent; for a legacy checkout canonical path it maps from that path's parent. All registered worktrees must fit and exist at the mapped path. A legacy canonical path that names a checkout still matches `dibs init` discovery through its Git common dir.

The SQLite transaction rechecks the original repository/worktree paths, updates every path and timestamp, writes one `repo_relocated` global event containing old/new paths and IDs, and records the complete result in the operation ledger. The API checks the committed operation ledger before filesystem validation, so a retry still replays after a later move removes the first destination. A path already owned by another worktree fails before any update. Existing issue foreign keys and artifact references retain their IDs. Git probes discard inherited `GIT_*` overrides so a foreign path cannot borrow the daemon's Git context.

The old path must still resolve during verification. If the original checkout has moved, a temporary symlink to the new parent is an explicit prerequisite. This gives an exact common-store/worktree identity check rather than trusting a matching remote URL or commit alone. After the database update, `git worktree repair` must update absolute linked-worktree pointers before the temporary symlink is removed. Post-removal Git commands verify those pointers.

## afc-142 — compatibility removal

Canonical-only config.Env and EnvOrDefault remove legacy variable fallback;
lease-token helpers read only DIBS_LEASE_TOKEN(_FILE). issue run exports only
DIBS_* lifecycle metadata. Remove the legacy binary warning package, installer
alias creation, and the legacy daemon unit template. Both source and release
installers remove only old symlinks whose targets equal the canonical binary.
Keep old data path detection to avoid creating a second database. Backup
scripts use canonical variables but retain the existing backup unit names.
Known consumer source changes land in isolated sibling worktrees and receive
independent review and focused validation. Existing owner-only symlink/unit
cleanup follows identity and inactive-state checks; no service switch.

## Lease lifecycle and integration guidance for v0.2.0

**Option (a) for afc-188.** Close reads current status, external key and
version inside its SQLite write transaction, then applies the transition to
that version. The token, generation and expiry predicate fences the terminal
write. A prior metadata update can coexist with a close because close updates
only terminal fields. The immediate transaction serializes the read and
write with other mutations, so there is no client-side fetch-to-close race.
Numeric close retains compare-and-set behavior. A conflict reports the current
version and active lease generation from the transaction snapshot.

The CLI and MCP map close's literal `latest` to a reserved expected-version
value in the daemon request. Idempotency fingerprints retain that selector,
so replay can resolve the original outcome after release. Handoff and release
already transition current state in a single lease-fenced transaction. Their
optional selector accepts `latest` and uses the existing request and replay
semantics. MCP handoff accepts that same optional selector.

The v:3 snippet is still embedded from one source. Init recognizes v:2 and
legacy v:1, rejects mixed or malformed markers before writing, and replaces
only the managed block. Doctor reads local registered checkout paths and
reports stale markers with the init command to update them. Repository owners
apply changes through their own review flow.
