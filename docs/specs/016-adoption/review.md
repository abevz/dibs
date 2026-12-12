# 016 Adoption Review

## afc-167 — rc.3 publication and demo on released binaries (delivered)

- The owner approved `v0.1.0-rc.3`. The annotated tag on `7fac3a8` ran
  [release run `36252755823`](https://github.com/abevz/dibs/actions/runs/36252755823):
  tests, four native archive verifications (including the new
  `dibs version` = tag check), publication, and public-URL smoke on Linux
  amd64/arm64 and macOS Intel/Apple Silicon all passed.
- A separate public-URL install on Linux amd64 printed
  `dibs v0.1.0-rc.3 (7fac3a8)`. It rejected a 160-byte socket path with the
  108-byte limit and a `DIBS_SOCKET` hint. It reported a claim conflict as
  `smoke-1 is already leased by alice until … (PID …@arch)` with matching
  `error.details` in JSON and no token. `dibs doctor` reported matching CLI
  and daemon versions.
- `go install …@v0.1.0-rc.3` for all three commands succeeded with Go 1.27.1
  on Linux amd64 and reports `dibs dev (unknown)`, as documented.
- The README race demo was re-recorded with `DIBS_BIN_DIR` set to the
  published rc.3 binaries. A process check during recording showed only the
  release `dibsd`. The losing agent prints dibs's own `lease_held` message.
  `record.sh` passes `DIBS_BIN_DIR` through a tape `Env` line, because vhs
  does not forward the caller's environment and ignores `Set` lines after
  other commands. This covers the demo part of `afc-134`; the post remains
  with the owner.
- The Homebrew tap had stayed at `0.1.0-rc.1`, because copying `dibs.rb`
  into `abevz/homebrew-dibs` was a manual step outside the release process
  (`afc-168`). [Tap PR #3](https://github.com/abevz/homebrew-dibs/pull/3)
  installed the rc.3 asset byte-for-byte; its archive hashes match
  `checksums.txt`. The tap CI now also requires the installed `dibs version`
  to match the formula version, and it passed on all four platforms.
  [Tap PR #4](https://github.com/abevz/homebrew-dibs/pull/4) adds a daily and
  manually dispatchable sync workflow: it validates the newest release's
  `dibs.rb`, pushes `formula/<tag>`, dispatches the required tests, and opens
  a pull request. While the tap does not allow Actions to create pull
  requests, it opens an issue with the compare link instead. A manual run
  reported that the formula already matches rc.3.

## Launch without swarm — owner decision (2026-09-26)

- The owner decided that launch (`afc-134`) and the adoption epic
  (`afc-126`) no longer wait for swarm (`afc-133`). This matches the delivery
  plan, which already called swarm an independently releasable extension that
  does not block the first preview.
- The launch demonstration is the README race demo from `afc-158`
  ([PR #103](https://github.com/abevz/dibs/pull/103)): two agents contest one
  claim with exactly one owner, complete distinct issues, and recover a failed
  attempt through `HANDOFF`. Before launch it is re-run against the published
  release binaries.
- R-09, the task table, and the packet README were reconciled. In the
  coordinator, the `afc-134` → `afc-133` block was replaced by `afc-158`, and
  the `afc-126`/`afc-134` acceptance text no longer requires a swarm demo.
  `afc-133` keeps its own `-n 3` demonstration and failure-isolation gates.

## afc-153 — tag publication recovery and public smoke (delivered)

- The owner approved the RC2 tag. Run `36243260831` passed tests, build,
  packaging, and native verification on four platforms, then failed in
  `publish`: `actions/checkout@v4` overwrote the local annotated tag ref with
  its peeled commit. The remote tag remained annotated at `3f09eb4`.
- The verified run bundle's four archive checksums passed. [RC2](https://github.com/abevz/dibs/releases/tag/v0.1.0-rc.2) was published
  manually from those assets using the reviewed release-note file, and the
  Linux amd64 public installer and first-use smoke passed. The release has
  seven assets and is marked prerelease.
- [PR #101](https://github.com/abevz/dibs/pull/101) (`5f38f89`) restores and checks the remote annotated tag after
  checkout. A local Git fixture reproduces the peeled-tag overwrite and
  verifies recovery; `shellcheck`, `go build ./...`, and `git diff --check`
  passed. Independent review found no blocking issues. The PR's ordinary CI
  and release dry-run passed, including native install checks on all four
  platforms.
- A manual dispatch of the repaired workflow, [run `36244101890`](https://github.com/abevz/dibs/actions/runs/36244101890), installed
  RC2 from its published URL and passed first-use smoke on Linux amd64/arm64
  and macOS Intel/Apple Silicon. All four `public-smoke` jobs succeeded;
  `publish` was skipped, so no second release was created. The run used main
  commit `5f38f89`; the public RC2 tag remains at `3f09eb4`. PR #97 merged
  the published-release documentation after the URL became live.

## afc-152 — PID diagnostics for manual claims (delivered)

- The CLI reports a caller ancestor PID and hostname in a typed claim session
  when no explicit `--session-id` was supplied. Watch text and JSON use the
  existing self-reported lease fields; manual claims have no process-liveness
  guarantee. Older and untyped sessions remain unknown.
- Claim operation journals now retain the full request fingerprint (operation
  ID, holder, TTL, invocation mode, and session ID). Bare `--retry-last` and
  reuse of a matching explicit `--operation-id` replay that request across
  processes. The new `.json` journal takes precedence over the old `.op`
  journal; old IDs remain readable even if their text looks like JSON. A
  definite rejection removes the new record or restores its predecessor.
- Focused tests cover automatic and explicit session IDs, the CLI request,
  typed store parsing, full-request replay in separate processes, and legacy
  journal restoration, including a JSON-shaped legacy ID. An installed-binary
  scratch check showed `16215@arch`
  in watch text and matching `lease_pid`/`lease_host` in JSON; evidence:
  `/tmp/dibs-afc152-smoke.uIn5Op/`. After the replay fix, `go test ./...`,
  `go build ./...`, `go vet ./...`, and `git diff --check` passed. The full suite
  passed before the separate-journal fix; evidence:
  `/tmp/dibs-afc152-go-test-final.log`. After that fix, focused replay tests
  and the full `cmd/dibs` package passed; evidence:
  `/tmp/dibs-afc152-cmd-final.log`. Independent final review found no blocking
  issues; PR #99 CI passed and merged at `bd075fa`. The live CLI and daemon
  report that revision. Existing claims, including the current `afc-141`
  lease, retain their old session IDs, so their PID remains unknown until a
  new claim.

## afc-141 — repository relocation (delivered)

- `dibs repo relocate` and `POST /v1/repos/{repo_id}/relocate` verify the old
  and new Git common store and every mapped worktree, then update registered
  paths in one SQLite transaction. The operation ledger replays the original
  result and a single `repo_relocated` global event records a successful move.
  Repository, worktree, and issue IDs remain stable.
- Focused API/store/Git-path tests cover a foreign checkout, stale worktree,
  target-path collision, retained issue reference, replay after a second move,
  and one audit event per move. They also cover `dibs init`'s `.git` canonical
  path, linked-worktree repair after removing the old path, and inherited
  `GIT_DIR` override rejection.
  `go test ./...`, `go build ./...`, and `git diff --check` passed in the task
  worktree. A scratch daemon exercise moved a registration through a temporary
  symlink, removed the symlink, replayed the operation, and reran `dibs init`
  on the new path; the IDs stayed stable. Scratch `dibs doctor` passed with an
  isolated PATH. Evidence: `/tmp/dibs-afc141-go-test-final.log` and
  `/tmp/dibs-afc141-smoke.T71HKf/`.
- PR #98 passed CI, passed final independent review, and merged at `15663ad`.
  The live repository `7ba59ee6-19a5-4ccb-9540-9aed52e56a00` and worktree
  `3bef1ad3-5571-41d1-8d4b-c2830bd77484` now point to
  `/home/abevz/github/dibs/main`. A fresh integrity-checked backup preceded
  the mutation: `/home/abevz/backups/af-coordinator/af-coordinator-20260926-1427.db`.
  With the old-path symlink temporarily absent, `git rev-parse`, `dibs init
  --project afc --repo af-coordinator`, and `dibs doctor` all passed; logs:
  `/tmp/dibs-live-no-symlink-evidence.log` records the absent path and all
  three command results. The symlink was restored afterward
  because saved Herdr, Claude, and Codex sessions still reference that path;
  dibs no longer depends on it. An earlier full race run had an API shutdown
  timeout in `TestDaemonSafetyFieldsAndMutationLogs`; that test passed in a
  focused race rerun. Evidence: `/tmp/dibs-afc141-race.log` and
  `/tmp/dibs-afc141-race-focused.log`.

Status: approved by owner; packet active. Rename `afc-137` was owner-closed on
2026-09-23 after PR #67 (`4dd9983`). Earlier per-PR pending-review notes below
are historical and do not override that coordinator closure.

## Saved delivery plan — afc-149 (2026-09-25)

- Added [implementation-plan.md](implementation-plan.md) and linked it from the
  packet README and roadmap. It records installation-first delivery, the one-line
  Linux/macOS installer, first use, integrations/watch, attachments, GitHub, and
  independently releasable extensions and promotion.
- Recorded the latest owner constraints: standalone positioning without Beads
  comparisons; no fixed tester-count gate; no Jira instance or committed Jira
  target; optional adapters/plugins remain a later design discussion.
- This is a saved plan, not product implementation or a release approval.
  Existing implementation issue states and publication gates are unchanged.
  Its resume checklist calls out the older packet contracts and live
  dependencies that must be reconciled before the affected work starts.
- Documentation validation and independent review evidence belong to the
  `afc-149` closure record; no application build or runtime test is required
  for this documentation-only change.
- Clarified original packet approval and rename closure after review identified
  stale top-level status text. The live ready view includes `afc-128` and
  `afc-129`; their completed rename prerequisite is retained in the task map.

## Packet authoring (`afc-127`)

- Owner approval: approved by Aleksey Bevz on 2026-09-23 (PR #66 @ da3c8b2).
- Scope: README, requirements, design, task map, and this review stub.
- Requirements/design alignment: updated for the owner's decisions; independent
  review evidence belongs on PR #66.
- Owner decisions: the notes dated 2026-09-23, including PR #66 resolutions,
  are recorded in `design.md`; no product decision remains open in this draft.
- Acceptance evidence: packet files and one-to-one child map are reviewable.

## Implementation ledger

### afc-128 — release installer implementation and preview verification

- The release workflow packages four OS/architecture archives, a checksum
  manifest, a tag-pinned `install.sh`, and a checksum-pinned Homebrew formula.
  Pull requests and manual dispatch build and verify without publishing;
  a tag publishes only after native install checks on Linux amd64/arm64 and
  macOS Intel/Apple Silicon runners pass.
- The installer selects the archive and manifest from the tag embedded in the
  downloaded release asset. It verifies the checksum, installs the three
  binaries without sudo under `~/.local/bin`, prints a PATH hint, and stages
  files before replacing existing binaries. The direct source installer still
  supports `VERSION` for a chosen tag.
- The Apache-2.0 `LICENSE` is included in every platform archive. The shell
  installer places it under the installation prefix's `share/licenses/dibs`;
  the generated Homebrew formula declares the license and installs its text
  in the formula's shared files. The fixture checks repeat installation and
  license delivery; native verification compares the installed copy with the
  archive copy on each platform.
- The first preview uses the `v0.1.0-rc.1` prerelease tag. The publish step
  marks hyphenated versions as prereleases and does not designate them as
  GitHub's latest stable release. The versioned installer URL is the entrypoint
  for this preview.
- PR #87 merged at `bf5436c`, then the owner-approved annotated
  `v0.1.0-rc.1` tag published a GitHub prerelease with four archives,
  `checksums.txt`, `install.sh`, and `dibs.rb`. The tag workflow's native
  archive checks and public-URL installation/first-use smoke passed on Linux
  amd64/arm64 and macOS Intel/Apple Silicon. Evidence:
  [release](https://github.com/abevz/dibs/releases/tag/v0.1.0-rc.1),
  [workflow](https://github.com/abevz/dibs/actions/runs/36167175469).
- A separate Linux amd64 smoke used the published URL in a fresh temporary
  home and Git repository. Install, `dibs init`, create, and claim completed
  in 2 seconds; the installed binary reported revision `bf5436c`, and its
  LICENSE matched the official Apache-2.0 text. Evidence is under
  `/tmp/dibs-v0.1.0-rc.1-2peaac6q/public-smoke/evidence/` (the claim output is
  private and contains a lease token).
- The first published release initially inherited its merge commit message as
  notes because the publish checkout fetched no tag objects at depth one.
  The notes were replaced with the reviewed preview instructions. Future tag
  publication fetches tag objects and checks for an annotated tag before
  deriving release notes from it.
- Local evidence: shell syntax and installer fixture checks passed, including
  exact tag selection despite an ambient `VERSION=latest`, repeat install,
  preserved user data, and refusal of a tampered archive. Four real archives
  built; the packaged Linux amd64 archive installed and launched from a
  temporary home, and a second install succeeded. `go build ./...` and the
  complete `go test ./...` passed with the live operator-token environment
  removed from the test process. The initial unfiltered test run failed only
  in an environment-sensitive config test and a previously observed API
  shutdown timeout; both passed in focused reruns. `actionlint` and Ruby
  formula syntax checks passed. Full local logs are under
  `/tmp/dibs-afc-128-q78uxn1y/`.
- Final staged implementation underwent independent read-only review. A finding
  that manual dispatch on a tag could publish was fixed by requiring a tag push;
  the revised workflow was reviewed again and `actionlint` passed.
- The versioned preview installer can now be advertised. A tested Homebrew tap
  was published at [abevz/homebrew-dibs](https://github.com/abevz/homebrew-dibs).
  Its initial formula is byte-for-byte the `dibs.rb` asset from
  `v0.1.0-rc.1` (SHA-256 `2fd8e9da28f6495150a635f7cc46a106da3a513858f3e12e36b0965ab48a940b`).
  [Tap PR #1](https://github.com/abevz/homebrew-dibs/pull/1) fixed a CI-only
  self-copy after Homebrew's setup action mapped the checkout into the tap.
  The corrected PR and [merged-main run](https://github.com/abevz/homebrew-dibs/actions/runs/36230532596)
  installed and tested `abevz/dibs/dibs` on Linux amd64/arm64 and macOS
  Intel/Apple Silicon. Each job checked all three installed binaries and the
  license. The tap formula and workflow underwent independent read-only review;
  `actionlint` and Ruby syntax checks passed.
- A separate Linux amd64 Go 1.27.1 check installed all three commands with
  `go install ...@v0.1.0-rc.1` into a temporary `GOBIN`; `go version -m`
  reported the tagged module. That command prints `revision unknown` because
  it does not supply the release workflow's revision linker flag. The guide
  documents it as a Go-user path with the Linux-only evidence stated, while
  the tested release installer and Homebrew remain the newcomer paths. AUR
  remains unadvertised. The scratch verification did not restart a live service or
  change a live database.

### afc-129 — first use implementation and preview verification

- `dibs init` now discovers the current Git repository and worktree, shows the
  mapping, starts the companion `dibsd` when needed, reconciles project/repo/
  worktree records through the daemon API, and updates the managed AGENTS.md
  block. Ambiguous project and default-branch cases request explicit flags.
  A dry run does not start a daemon or mutate records/files.
- Non-diagnostic CLI commands start the daemon on demand. `dibs daemon
  start/stop` offers explicit control for a dibs-started process; manager-owned
  services must be stopped through their manager. The daemon's existing database lock
  remains the sole-writer arbiter; first-call starters wait for the same
  healthy socket. Startup failures include the original daemon log reason.
- Local scratch evidence: `init` twice, create, claim, stop, restart, and
  retained issue state passed with installed local binaries. Two concurrent
  `daemon start` calls converged on one socket. An unknown migration failed
  without serving the API and surfaced `unknown applied migration`. The
  four-command local sequence took well under two minutes. An existing legacy
  database was selected after restart, retained its issue, and did not create
  a second database at the new default path. The native smoke starts the first
  daemon through `init` and verifies `daemon stop` refuses a foreground-managed
  process. `go test ./...`, `go build ./...`,
  `shellcheck`, and `actionlint` passed with the live operator-token variables
  removed from the test process.
- PR #86 review found that a reachable socket with unverifiable health could
  receive first-use writes, and that `daemon stop` could finish before the
  database lock was released. The follow-up fails closed on unverifiable
  health and waits for both socket removal and lock release. Focused tests,
  the full Go suite, and the built-binary first-use smoke passed after the fix.
  The first CI rerun exposed an older issue-run mock with no health endpoint;
  the fixture now returns the configured database identity as the real daemon
  does. An uncached `go test -count=1 ./...` passed with that fixture.
- PR #86's final revision received independent review and native first-use CI
  on all four platforms. The published release repeated native first-use smoke
  from its public URL; the separate Linux four-command path took 2 seconds.
  No live daemon or database was restarted.

### afc-144 — coordinated repository guidance

- `cmd/dibs/init-snippet.md` now carries the afc-116 rule: use `dibs issue run`
  for the lifecycle; never put lease tokens on an executed command line.
  Manual lifecycle calls use `DIBS_LEASE_TOKEN` or a private
  `DIBS_LEASE_TOKEN_FILE` instead.
- Refreshed managed blocks with `dibs init` in dibs, budget-tracker,
  vault-bridge, vault-bridge-5, job-scout-bot, utils, platform-iac,
  englishdrills, and hybrid-cloud-optimizer. Updated handwritten `afctl`
  workflow text in utils, platform-iac, and englishdrills. The aion-forge
  guidance belongs to aion-924 and was not changed.
- Verified all nine managed blocks exactly match the current snippet and no
  in-scope AGENTS.md contains `afctl`; `go test ./cmd/dibs -run TestInit`
  passed. `make build` and `go test ./...` passed in budget-tracker.
  `GOTOOLCHAIN=go1.26.4 pre-commit run --all-files` passed in platform-iac;
  the system Go 1.27 toolchain is newer than its installed golangci-lint.
- `hybrid-cloud-optimizer/AGENTS.md` is ignored and explicitly local-only;
  the owner chose a local update without a commit. Tracked changes were pushed
  to the respective repository branches for owner review.

### afc-137 — rename with legacy compatibility (owner review pending)

- Scope: `github.com/abevz/dibs` module/imports; `dibs`, `dibsd`, and
  `dibs-mcp` binaries; old command aliases; canonical `DIBS_*` configuration;
  old live DB/socket selection; new service units and explicit switch docs.
  Project key `afc`, issue IDs, external keys, and installed old service unit
  are unchanged. Release publication and tags remain with `afc-128`.
- Focused evidence: `TestCanonicalEnvironmentWinsOverLegacy`,
  `TestLegacyPathsRemainCanonicalUntilMigration`,
  `TestDaemonUsesExistingLegacyDatabaseWithoutCreatingSecondDB`,
  `TestOperatorTokenCanonicalEnvironmentWins`,
  `TestIssueRunExportsLeaseEnvToChild`, and
  `TestBuildInstallLegacyAliasesPreserveStdout` passed. The daemon test uses
  real embedded migrations and verifies that starting against an existing
  legacy DB does not create a second DB.
- Installed-binary proof: `make build-install` under temp HOME
  `/tmp/dibs-install-u_s1kj48` started a scratch `dibsd`; `dibs` created and
  claimed `smoke-1`, then `afctl` created and claimed `smoke-2`. Alias stdout
  matched, deprecation appeared only on stderr, and the scratch new DB was
  used. A local fake-release fixture verified the checksum installer and its
  three old-name symlinks. No live daemon or installed service was restarted.
- Local gates: `gofmt -w cmd internal`, `git diff --check`, shell syntax checks,
  `make build`, `make test`, and `make vet` passed. Lint passed with
  `GOTOOLCHAIN=go1.26.4 make lint` (`0 issues`); the system Go 1.27 toolchain
  cannot be parsed by the locally installed linter built with Go 1.26.3.
- PR #67 CI passed on implementation HEAD `3c03618`; independent read-only
  review found no material issue on that head. Owner review is pending. The
  owner must perform the manual service switch in `docs/operations.md` after
  merge. There is no automatic DB migration or `dibs migrate-paths` in this
  slice; a later explicitly designed migration can move live SQLite/WAL state.
- Owner review follow-up in PR #67: the Linux switch reuses the existing
  `~/.config/af-coordinator/operator.env` through a new `dibsd.service.d`
  drop-in before `dibsd` starts; no token is copied or printed. The health API
  reports only whether the daemon has a token, and `dibs doctor` warns when a
  new daemon has none while legacy token configuration exists. Older daemons
  omit that health field and are not misreported. Launchd has no equivalent
  per-agent `EnvironmentFile`; its manual token handoff is documented.
- The main-only post-merge hook rebuilds and `try-restart`s only an active
  `dibsd`. An active legacy service gets the manual-switch message; inactive
  units are never started. The mock-systemctl shell regression failed against
  the prior hook and passed after the fix, including build/restart failures.
  Focused Go tests, `make build`, `make test`, `make vet`, gofmt, and
  `GOTOOLCHAIN=go1.26.4 make lint` passed. Independent read-only review found
  no material issue, and PR #67 CI passed on follow-up implementation HEAD
  `7584c01`. Owner review remains pending.

### afc-130 — live read-only watch

- Added `dibs watch` with project scope, a one-shot text/JSON snapshot, and an
  interactive board that refreshes every two seconds. It shows ready issues,
  active holders and lease time remaining, active blockers, and recent events.
  A disconnected daemon leaves the last complete snapshot visible as stale;
  terminal resize redraws the board without any claim or mutation.
- The board reads only daemon APIs. `GET /v1/events/recent` seeds the newest
  events and returns a cursor for subsequent `GET /v1/events` updates, so a
  fresh watch does not mislabel old history as recent activity. The CLI does
  not start a stopped daemon when entering watch.
- Focused store, API, client, CLI, and rendering tests passed. An isolated
  daemon/database smoke showed a new issue in `READY` and `RECENT EVENTS` from
  `watch --once`; an interactive terminal opened, refreshed, and quit with `q`.
  `go test ./...` passed with ambient operator-token variables removed;
  `go mod tidy -diff` and `git diff --check` were clean. Independent review
  and CI evidence are recorded on the implementation PR.

### afc-151 — active lease process diagnostics

- `issue run` records its supervisor PID and hostname in the existing lease
  session ID. The daemon derives advisory `lease_pid` and `lease_host` fields
  only for active, typed `dibs-run:v1` sessions. Ordinary manual and old
  claims keep unknown process data. A caller can deliberately send that
  format, so the board labels values self-reported; no migration or ownership
  rule changes.
- In a post-rebase isolated daemon/database smoke, an active `issue run`
  process had PID 105477; `watch --json` reported `lease_pid: 105477` and
  `lease_host: arch`, and the text board showed `105477@arch` with a
  `PID self-reported` footer. Evidence: `/tmp/afc151-smoke.zKJVBV/`.
- Store tests cover two hosts sharing a PID, ordinary and spoofed manual
  session IDs, expired metadata, and malformed typed IDs. Watch tests cover
  JSON fields and known versus unknown text display. Independent review found
  that placing PID before TTL hid TTL at 60 columns. The final compact
  rendering shows ID, TTL, complete PID@host, then holder at 60 columns;
  a regression test asserts both values. Clean `go test ./...`, focused `go vet`,
  gofmt, and diff checks passed. Independent read-only review of the final
  implementation found no remaining defects.

### afc-131 — newcomer README

- Rewrote the opening around duplicate task work, the exact public tagline,
  a real two-frame `dibs watch` GIF, and the four-command preview quickstart.
  The caption states that watch is on development `main` and is not included
  in published `v0.1.0-rc.1`. The inspect-before-run path and installation
  guide remain linked from the first screen.
- The GIF uses `watch --project demo --once` output from an isolated daemon and
  database with three demo issues, one blocker, and an actual claim. Only blank
  terminal rows were removed before rendering the two text frames as an
  animated GIF; issue IDs, lease holder, TTL, and events were not fabricated.
- Reconciled R-06, the task map, and design notes with the owner's later
  no-Beads-comparison decision recorded in `implementation-plan.md`.
  Architecture and SDD explanations now live behind links to existing docs.
- Replayed `init`, create, and claim in a fresh temporary Git repository named
  `myapp` with an isolated daemon: init inferred key `myapp`, create returned
  `myapp-1`, and claim succeeded. The published release installation and native
  Linux/macOS checks remain the `afc-128` evidence above. Documentation/link
  validation and independent review are recorded with the implementation PR.

## Wave B integrations

### afc-132 — one-shot Claude Code/Codex hooks (implementation review pending)

- Owner selected one task per `issue run` for RC2. Current Claude Code 2.1.280
  and Codex CLI 0.157.1 expose turn-scoped `Stop`, so SessionStart is read-only
  and completion is explicit through `issue run --require-complete` plus
  `dibs hooks complete`. A successful agent exit without that marker uses the
  existing atomic `HANDOFF:` path. Auto-selection is deferred.
- `dibs hooks install --agent claude|codex` merges a project SessionStart hook
  without replacing unrelated configuration. It pins the executable path so
  an agent login shell with an older `dibs` on PATH uses the intended version.
  The old hook snippets were removed because their schema and script paths
  were stale.
- Focused CLI tests cover config preservation, idempotence, symlink refusal,
  explicit completion, and unfinished handoff. In an isolated daemon/database,
  simultaneous `issue run` calls for one issue returned a successful first
  claim and `lease_held` for the second; the first completed and closed.
  Evidence: `/tmp/afc132-smoke.noUqg6/`.
- Two separate Codex CLI sessions used project hooks and completed distinct
  isolated issues (`demo-2`, then `demo-1`) through the explicit marker;
  both ended `done`. Initial Claude Code attempts hit intentionally low USD
  budgets and correctly handed off without closing. A final Claude Code
  2.1.280 run read `NOTE.txt`, called the pinned `dibs hooks complete`, and
  closed `demo-3` as `done`. Evidence: `/tmp/afc132-agents.p4U4rT/`.
- Independent review found an installer match that could replace a wrapped
  user command. The match now accepts only a standalone generated Dibs
  command; a regression test preserves `cleanup.sh && ...`. Review also
  questioned daemon startup; an isolated stopped-daemon smoke proved
  `hooks session-start` starts `dibsd` and returns the ready context. Evidence:
  `/tmp/afc132-autostart/`.
- The first broad `go test ./...` run was invalidated by an ambient
  `AF_OPERATOR_TOKEN` in the environment. The clean full suite passed with
  `AF_OPERATOR_TOKEN` and `DIBS_OPERATOR_TOKEN` removed; `go vet ./cmd/dibs
  ./internal/watch` and `git diff --check` passed. Independent review is
  required before merging.

## Discovered bugs

### afc-138 — MCP stdio framing (owner review pending)

- The old server waited for LSP `Content-Length` headers, so Claude Code and
  Codex could not complete MCP initialization. Removed that framing because
  there are no known header-framed clients; MCP stdio now uses one compact
  UTF-8 JSON-RPC message per line, ignores blank lines, and gives no response
  to notifications. Protocol output stays on stdout; alias notices and errors
  stay on stderr.
- Regression evidence: raw newline JSON sent through `Server.Run` against a
  scratch daemon with real migrations covers initialize, notification silence,
  tools/list, and a ready-issues tools/call. A separate request exceeds 64 KB.
  Before the fix the protocol test got `missing Content-Length header` and the
  large-line test could not parse the framed response; after the fix
  `go test ./internal/mcp -count=1` passed. `make build`, `make test`,
  `make vet`, gofmt, and `GOTOOLCHAIN=go1.26.4 make lint` passed.
- Installed-binary check: `make build-install` updated
  `~/.local/bin/dibs-mcp`; `dibsd` stayed running as PID 415831 at revision
  `4dd9983`. No daemon restart was performed.
- Claude Code command: `claude mcp add dibs -s user -- dibs-mcp` returned
  `Added stdio MCP server dibs with command: dibs-mcp to user config`.
  `claude mcp list` returned `dibs: dibs-mcp  - ✔ Connected`.
  A read-only tool call using
  `claude -p --no-session-persistence --mcp-config /tmp/afc-138-claude-mcp-config.json --strict-mcp-config --allowedTools mcp__dibs__list_ready_issues --permission-mode dontAsk --max-budget-usd 0.5 --verbose --output-format stream-json 'Call the dibs MCP list_ready_issues tool for project afc. Use no shell or file tools. Report count and first two short IDs.'`
  returned `dibs_server=[{name:dibs,status:connected,source:dynamic}]`,
  `tool_use=mcp__dibs__list_ready_issues`, and `9 ready issues; afc-121,
  afc-120`. The temporary MCP config contained only
  `{"mcpServers":{"dibs":{"command":"dibs-mcp"}}}`.
- Codex: `[mcp_servers.dibs]` was absent from `~/.codex/config.toml`, so this
  exact block was appended (no other config line changed):

  ```diff
  +
  +[mcp_servers.dibs]
  +command = "dibs-mcp"
  ```

  `codex mcp list` returned `dibs dibs-mcp ... enabled Unsupported` (the last
  column is authentication support); `codex mcp get dibs` reported
  `enabled: true`, `transport: stdio`, `command: dibs-mcp`. A read-only
  `codex exec --ephemeral -s read-only -C /home/abevz/github/af-coordinator/afc-138-mcp-stdio -o /tmp/afc-138-codex-mcp-result.txt 'Use only the dibs MCP tool list_ready_issues with project afc. Do not run shell commands or modify files. Report the number of ready issues and first two short IDs.'`
  exposed `mcp: dibs/list_ready_issues started`, then denied the call with
  `MCP tool call requires approval, but approval policy is never`; it returned
  no issue data. Claude Code's allowed read-only call verified the tool result.
  PR #68 CI `test` passed on implementation HEAD `ca7207a`. Owner review remains pending.

### afc-142 — canonical-only commands and environment

Owner authorization on 2026-10-01 supersedes the original after-v0.1.0 timing.
Installers expose only dibs/dibsd/dibs-mcp and safely retire installer-owned
symlinks, preserving unrelated executables. Removed AF_* env fallbacks, old
lifecycle exports, warning package and daemon unit templates. Backup unit
names and legacy database/socket discovery are intentionally retained.
Doctor's private-token migration hint now requires the canonical key.
CHANGELOG.md and operations/install/MCP/protocol docs explain the break.

The companion branch chore/afc-142-dibs-client in utils switches daily-check's
runner, create-form and actor environment to canonical dibs/DIBS_ACTOR.
Daily-check unit/race/vet/build and installed read-only protocol checks pass;
Aion Forge tasksource and notification adapter tests pass without source
changes. Full DIBS tests/build, release installer and post-merge fixtures pass.
Evidence is in /tmp/afc-142-*.log. Independent final review is recorded in the
handoff. No live daemon restart or database migration was performed. Local
legacy symlink/unit retirement waits for source review and consumer deployment.

## afc-187 and afc-188 — v0.2.0 lease lifecycle and integration guidance

The implementation follows option (a) in [design.md](design.md). Latest close
uses the version read in the lease-fenced write transaction. Handoff and
release already operate on current state under the lease fence. The v:3
block documents manual token-file cleanup and audited owner recovery.
Init upgrades v:2 in place and doctor locates older blocks.

Local verification passed formatting, `git diff --check`, `go build ./...`,
`go test ./...`, `make vet`, `make lint`, and the release publication and
annotated-tag fixtures. Store and HTTP tests cover a metadata revision before
close, numeric version and generation diagnostics, token and generation
rejection, and exact replay. MCP tests exercised latest close and handoff
against a scratch daemon. Scratch-installed binaries verified lifecycle help,
all three latest commands, token-file retention after a conflict, owner
release and close with a reason, and the v:2 doctor warning and init upgrade.

Independent review, GitHub CI, publication, published-binary verification
and Homebrew sync are delivery checks tracked in the pull request and GitHub
Actions. Local verification used Linux amd64 and scratch coordinator state.
The live daemon switch and per-repository block rollouts remain operator work.

Follow-ups through each repository's normal review flow:

- Update v:2 blocks in `grammar-quest` and `devops-quests` (`dq`).
- Migrate legacy v:1 blocks in `aion-forge`, `budget-tracker`,
  `englishdrills`, `hybrid-cloud-optimizer`, `job-scout-bot`, `ops`,
  `platform-iac`, `utils`, and `vault-bridge`.
- Check `platform-iac-gitops` (`piac`), which afc-187 cited. The inspected
  local checkout files did not contain a managed marker.

## afc-133 — external parallel runner and harness guides

The [runner recipe](../../../contrib/examples/parallel-run.sh) uses the
existing supervised claim path and creates its worktree inside the claimed
child. The [guides](../../README.md#start-here) cover Claude Code, Codex, and
plain CLI/tmux. Built-in swarm orchestration is outside the product scope.

Local checks on the worktree:

| Command | Result |
| --- | --- |
| `bash -n contrib/examples/parallel-run.sh contrib/examples/test-parallel-run.sh` | Passed. Each script also passed a separate `bash -n` check. |
| `shellcheck contrib/examples/parallel-run.sh contrib/examples/test-parallel-run.sh` | Passed. |
| `contrib/examples/test-parallel-run.sh` | Passed against a scratch daemon. Three concurrent workers drained five issues, including a dependent that ran after its blocker closed. Four distinct branches held committed work. Each issue had one claim. The child that exited 42 retained its lease and worktree, and both recorded output streams redacted the lease token. |
| `gofmt -l .` | No output. |
| `go build ./...` | Passed. |
| `TMPDIR=/tmp go test ./...` | Passed. |

A separate scratch run used the built `dibs`, `dibsd`, and `dibs-mcp`,
temporary home and database, and a short Unix socket. It verified:

- `dibs init --project demo --repo app --default-branch "$(git branch --show-current)"`,
  then `dibs hooks install --agent claude` and
  `dibs hooks install --agent codex`. Both wrote the project-local files
  and their configured SessionStart commands returned additional context.
- A real tmux server on a test socket ran `dibs watch --project demo`
  and two distinct `dibs issue run <id> --require-complete -- <worker>`
  panes. Both mock children ran `dibs issue get` and `dibs hooks complete`,
  and both issues closed. The fixture also exercised `dibs issue ready`,
  JSON claim, heartbeat and handoff via `DIBS_LEASE_TOKEN_FILE`, enrolled
  `issue run --operator-control`, and `dibs worktree prune --repo app`
  after explicit Git worktree removal.
- A child exit 7 counted as a failure. After explicit handoff, the next
  invocation reused the checkout and closed the issue.
- `dibs issue import`, `issue run --publish --require-complete`,
  `hooks complete --pr-url … --commit-sha … --branch …`, and
  `dibs issue publish` ran against a local `gh` fixture.

Claude Code 2.1.337 and Codex CLI 0.174.0 accepted the documented CLI flag
combinations in help mode. Both registered and listed the stdio MCP server
in isolated configuration, and a direct `dibs-mcp` request reached the
scratch daemon. Claude listed the configuration with its health check
pending checkout trust. Model sessions, host trust prompts, and live
GitHub publication were outside this verification.

## afc-201 — Race demo recovery

Local verification for R-06 and R-09, pending independent review.
Since afc-185, a failed run keeps its lease. The simulated worker checks
the failed attempt, recovery metadata and active lease before calling
`issue handoff`. If the ready queue empties while work remains, the peer
polls for up to 15 seconds. The CLI and daemon are unchanged.

With the Linux amd64 v0.4.1 release, `contrib/demo/test-race.sh` held the
handoff until the peer saw an empty queue. It verified release, peer
retry and completion, plus negative cases including a stale attempt,
a rejected handoff and a stalled queue. `contrib/demo/test-race-git.sh`
checked that inherited Git settings cannot redirect the demo index or
objects. Both regressions failed before the respective fixes.

Two isolated `contrib/demo/race.sh` sessions confirmed one contested
owner, distinct tasks, retained ownership after failure, a ready interval
after explicit release, and four completed issues with zero active leases.
The README GIF renders sanitized terminal text sampled from one of those
sessions with the updated scripts. The rc.3 recording remains under a
historical caption. The alternative VHS recorder was not verified. Launch
approval and publication remain with the owner in `afc-134`.
