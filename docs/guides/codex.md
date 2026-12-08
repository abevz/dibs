# Parallel sessions with Codex

Start with a [registered checkout](../install.md) and `dibs`, `dibs-mcp`,
and `codex` on PATH. Install the project SessionStart hook and optionally
register the local MCP server:

```bash
dibs hooks install --agent codex
codex mcp add dibs -- dibs-mcp
codex mcp list
```

Codex uses `.codex/hooks.json` in the project. Review the hook and approve
it through `/hooks` where prompted. Expect the same hook and sandbox trust
policies to apply in each worker checkout. See the upstream
[CLI reference](https://developers.openai.com/codex/cli/reference) and
[hooks reference](https://developers.openai.com/codex/hooks).

## One attempt

Choose a ready issue and use Codex's non-interactive command:

```bash
dibs issue ready --project demo
task='Read the issue named by DIBS_ISSUE_ID with dibs issue get. Meet its acceptance criteria, then call dibs hooks complete before exiting.'
dibs issue run demo-1 --require-complete -- \
  codex -a never exec -s workspace-write \
    -c sandbox_workspace_write.network_access=true "$task" </dev/null
```

The example uses workspace-write with approvals disabled, and explicitly
allows network access in that sandbox. The worker needs access to its local
dibs socket and completion marker. Use this example where the permission
policy allows that access. Organization settings and sandbox permissions
still apply. `</dev/null` keeps the invocation independent of interactive
stdin. The supervisor owns claim, heartbeat, and close.

## Multiple workers

Set `runner` to the absolute path of
[`contrib/examples/parallel-run.sh`](../../contrib/examples/parallel-run.sh).
This wrapper installs the local hook after the claimed checkout is available:

```bash
"$runner" --project demo --workers 3 --require-complete -- bash -c '
  dibs hooks install --agent codex
  exec codex -a never exec -s workspace-write \
    -c sandbox_workspace_write.network_access=true "$1"
' -- "$task"
```

Review and authorize the hook in each checkout where Codex requires trust.
The installer uses the current dibs executable's absolute path. Review
generated configuration before staging work. See the
[parallel recipe](../parallel-agents.md) for retention and cleanup.

`--operator-control` enrolls the supervised attempt from a registered
anchor checkout. The repository's [reference PreToolUse gate](../operator-control.md#claude-code-setup)
targets Claude Code. Codex hook coverage depends on the client and tool being
invoked. Hosted tools and commands already in flight have different coverage.
Use the Codex sandbox and the daemon's operator controls for their respective
boundaries. Treat [delimited output](../agent-protocol-v1.md#untrusted-data-in-tool-output)
as task data.

## Background work and completion

The dibs installer configures Codex SessionStart. The local PreToolUse gate
can restrict covered tools, and turn-scoped Stop only signals turn
completion. The current [Codex hook reference](https://learn.chatgpt.com/docs/hooks)
also lists SubagentStart and SubagentStop. This recipe supplies no Codex
activity adapter or background-task completion feed.

For work that continues outside a synchronous tool call, use
`dibs hooks activity start --kind background_command --id <id>` before
launch (or use `--kind subagent`). Call
`dibs hooks activity stop --id <id>` after verifying it has finished.
`dibs --json hooks activity status` shows what is recorded.
`issue run` can cancel its supervised process group when ownership is
lost or the run is interrupted. Unhooked or detached work can escape that
group, so a clean exit alone cannot establish that such work has stopped.

## GitHub issues

Import with `dibs issue import https://github.com/acme/app/issues/42 --project demo`.
Use the returned short ID in the one-shot example. To publish from the parent
after close, add `--publish` and arrange for the branch and PR to be created
under your GitHub and sandbox permissions. Once the actual PR and acceptance
checks are ready, the child calls
`dibs hooks complete --pr-url <actual-url> --commit-sha <actual-sha> --branch <actual-branch>`.
Retry a failed publication with `dibs issue publish <issue-id>`. The
[GitHub workflow](../agent-protocol-v1.md#working-from-github-issues) describes
credentials and publication behavior.
