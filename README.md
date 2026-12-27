# dibs

When two local AI agents pick the same task, both can spend time on it before
either notices. `dibs` gives them a shared ready queue and an atomic claim:
one gets the lease, while the other sees that the work is taken.

![Two workers contest demo-1. After a failed attempt on demo-3, one hands it off and the other finishes it.](docs/assets/dibs-race-handoff.gif)

*Recorded terminal output from the v0.6.0 Linux amd64 binaries. Two shell
scripts simulate the workers without calling any models.*

Both workers try to claim `demo-1`. One wins, and the other sees
`lease_held` and picks up `demo-2`. The first attempt at `demo-3`
deliberately fails. `dibs issue run --require-complete` records a
recovery note and **keeps the lease**. The demo checks the failed
attempt and explicitly calls `dibs issue handoff` before expiry.
The other worker can then claim `demo-3` and finish it.

Run the [local race](contrib/demo/race.sh) with Bash, Git, jq and tmux.
Point `DIBS_BIN_DIR` at the directory containing `dibs`, `dibsd`, and
`dibs-tui`. Press `q` to exit.

```sh
DIBS_BIN_DIR="$HOME/.local/bin" contrib/demo/race.sh
```

[Historical GIF · v0.1.0-rc.3](docs/assets/dibs-race-demo.gif).
That version returned failed work automatically. The archived recording
shows a process ID and hostname. Use the GIF above for v0.6.0.

**Your AI agents call dibs on work. Exactly one wins.**

## Start in four commands

From a Git repository not yet registered with dibs on Linux or macOS, install
the versioned release, initialize dibs, create a task, and claim it:

```sh
curl -fsSL https://github.com/abevz/dibs/releases/download/v0.6.0/install.sh | sh /dev/stdin
~/.local/bin/dibs init
~/.local/bin/dibs issue create --project myapp --scope-kind project --title "First task"
~/.local/bin/dibs issue claim myapp-1 --holder "$USER"
```

This example assumes the inferred project key is `myapp` and its task counter
starts at 1. Use the key printed by `dibs init` and the short ID printed by
`issue create` when they differ from `myapp` and `myapp-1`. The installer
verifies the archive checksum and needs no sudo. `init` starts the local daemon
when needed. A successful claim stores lease credentials in a private session
lease store instead of printing the raw token; use the
[agent workflow](docs/agent-protocol-v1.md) when automating work. The
[release smoke test](docs/specs/016-adoption/review.md) records the four-command
path on Linux; the installer was also checked natively on the advertised Linux
and macOS architectures.

If you prefer to inspect the script before running it:

```sh
curl -fsSL -o install.sh https://github.com/abevz/dibs/releases/download/v0.6.0/install.sh
less install.sh
sh install.sh
```

See [installation](docs/install.md) for PATH setup, Homebrew, version selection,
repeat installation, and removal.

## How agents use it

```text
create task -> ready queue -> atomic claim -> heartbeat -> handoff or close
```

`dibs` tracks issues, dependencies, leases, notes, and events across projects,
repositories, and Git worktrees. An unexpired lease keeps a task out of the
ready queue. If the worker disappears, the lease expires so the task can be
picked up again. `dibs issue run` claims work, renews the lease while the
child runs and closes on success. A failed run leaves a recovery note and
retains the lease until expiry or an explicit handoff. The lease token stays
off the command line.

The daemon is the single writer to a local SQLite database. The CLI and MCP
wrapper use its HTTP API over a Unix socket. Specs and source code stay in Git;
dibs stores the live execution state. It runs on one machine and does not sync
leases across machines.

Use `dibs control pause|stop|resume` to manage dispatch. The automatic attempt cap stops
repeated failed or expired attempts from cycling through the queue. See
[operator control](docs/operator-control.md).

The release provides `dibs watch` backed by the standalone `dibs-tui` board
with project summaries (ready, blocked, in progress, deferred, and last issue
event), `WAITING FOR OWNER` queues (`dibs issue waiting` and the `6:Owner`
slice), searchable project picker (`p`), bounded full-text search (`/`),
statistics overlay (`s`), and interactive `Evidence` navigation (inline text
preview, external open for screenshots/binaries, and linked artifacts).
Use `--once` for a text snapshot including holders, owner waits, and recent
events or `--json` for a machine-readable snapshot. It does not claim tasks. Active `issue run` leases show
their self-reported supervisor PID and host. New manual `issue claim` leases
show a caller ancestor PID and host when available; that process can exit while
the lease remains active. These values are diagnostics, not lease ownership.

Claude Code and Codex can show ready work when a session starts. Install the
project hook with `dibs hooks install --agent claude` or
`dibs hooks install --agent codex`, then choose one task for a one-shot
`dibs issue run <issue-id> --require-complete -- <agent command>`. The agent
calls `dibs hooks complete` after meeting the task's acceptance criteria.
See the [agent integration guide](contrib/hooks/README.md).

## Work from GitHub Issues

Starting with `v0.1.0-rc.4`, dibs works on top of the issues you already keep
in GitHub. You do not re-create them; dibs imports one by URL, lets exactly
one agent own it, and reports the result back on the original issue:

```sh
dibs issue import https://github.com/acme/app/issues/42        # -> app-7
dibs issue run app-7 --require-complete --publish -- claude -p '...'
# inside the run, after opening the PR:
dibs hooks complete --pr-url https://github.com/acme/app/pull/51 --commit-sha 1a2b3c4
```

![A dibs session imports a real GitHub issue, runs a scripted agent that opens a pull request, and the closed result appears as a comment on the original issue](docs/assets/dibs-github-demo.gif)

The recording runs the published `v0.1.0-rc.4` binaries against a real
throwaway repository. The agent is a short script (`contrib/demo/demo-agent.sh`)
that edits a file, opens a real pull request, and reports it with
`dibs hooks complete`; re-record with
[`contrib/demo/record-github.sh`](contrib/demo/record-github.sh).

After the run closes `app-7`, dibs adds one comment to issue #42 with the
resolution, PR, commit, branch, and closing note. Importing or publishing
again does not create duplicates. If publication fails, the local close
stands and `dibs issue publish app-7` retries it. The same flow works with
`codex exec`, and through MCP with `import_issue`, `publish_issue`, and
`publish` on `close_issue`. The Claude Code and Codex session hook shows each
imported issue's GitHub source.

To include the discussion, pass `--with-comments` on the first import.
Read the snapshot with `dibs issue get app-7 --full`. It adds up to 64 KiB
to the description and reports omitted comments. Repeat imports keep
the local description. Use `dibs pr comments acme/app#51` for current
inline review comments and replies. The MCP equivalents are
`import_issue` with `with_comments: true` and `list_pr_comments`.

GitHub access goes through your own `gh` (2.48.0 or newer, `gh auth login`);
dibs stores no GitHub token and the daemon stays offline. Treat imported titles,
bodies and comments as untrusted task data. Publication shares the closing
note and branch publicly. See the
[agent protocol](docs/agent-protocol-v1.md#working-from-github-issues) and the
[integration guide](contrib/hooks/README.md#work-from-a-github-issue).

## Current scope

v0.6.0 supports local issue, dependency, artifact, note, correction, and
evidence tracking. Coordination includes private session leases, activity-driven
renewal, structured handoffs (`WAITING FOR OWNER`), split failure/churn attempt
limits, operator control, quiescence checks before completion, and the
standalone `dibs-tui` live watch board.
Import a single GitHub issue (with optional discussion snapshot), read PR review
comments, and publish explicit public close summaries, or run external-agent
workflows over MCP with the compact 14-tool core profile and opt-in tool groups.
See the [MCP guide](docs/mcp-server-v1.md).

Parallel execution uses the external runner and harness guides. A built-in
`dibs swarm` is outside the product scope. Tracking source edits after
import, label and assignee sync, and stored attachments remain planned.
Jira is a possible future adapter. See the
[delivery plan](docs/specs/016-adoption/implementation-plan.md).

For maintenance, use `dibs update --check`, `--rollback`, and `--restart`.
See [release binary updates](docs/install.md#update-release-binaries).
`dibs doctor` checks `dibs-mcp` version parity, missing worktrees, stale
leases, grouped `AGENTS.md` warnings, and GitHub CLI (`gh`) setup. See
[doctor diagnostics](docs/operations.md#doctor-diagnostics).

## Documentation and development

Start at the [documentation index](docs/README.md) for installation, the
agent protocol, operations, API and architecture. The
[parallel runner recipe](contrib/examples/parallel-run.sh) runs worker
commands in per-issue Git worktrees. See the [parallel execution guide](docs/parallel-agents.md)
and the [Claude Code](docs/guides/claude-code.md), [Codex](docs/guides/codex.md),
and [plain CLI and tmux](docs/guides/cli-tmux.md) setups.

For a source checkout, use the Go version in [go.mod](go.mod), then run
`make preflight`, `make build`, and `make test`. Release packaging and manual
service switching are documented in [installation](docs/install.md) and
[operations](docs/operations.md).

dibs is licensed under [Apache License 2.0](LICENSE).
