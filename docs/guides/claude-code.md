# Parallel sessions with Claude Code

Start with a [registered checkout](../install.md) and `dibs`, `dibs-mcp`,
and `claude` on PATH. From the project checkout, install the SessionStart
hook and optionally add the local MCP server:

```bash
dibs hooks install --agent claude
claude mcp add --scope user dibs -- dibs-mcp
claude mcp list
```

SessionStart shows up to ten ready issues. Review the hook command and the
project's tool permissions before trusting the checkout. The MCP server
inherits the daemon socket and actor environment from Claude Code. The
[MCP reference](../mcp-server-v1.md) lists its tools. For permission rule
syntax, see the [Claude Code CLI reference](https://code.claude.com/docs/en/cli-reference)
and [MCP setup](https://code.claude.com/docs/en/mcp).

## One attempt

Choose a ready issue and launch a non-interactive session:

```bash
dibs issue ready --project demo
task='Read the issue named by DIBS_ISSUE_ID with dibs issue get. Meet its acceptance criteria, then call dibs hooks complete before exiting.'
dibs issue run demo-1 --require-complete -- \
  claude --allowedTools Read Edit Write 'Bash(dibs issue get *)' \
    'Bash(dibs hooks complete)' 'Bash(dibs hooks complete *)' -p "$task" </dev/null
```

Grant any additional task-specific commands through your normal permission
settings. The child uses the lease environment supplied by `issue run`.
`hooks complete` records intent. The supervisor closes only after the child
exits successfully with a valid marker.

## Multiple workers

Set `runner` to the absolute path of
[`contrib/examples/parallel-run.sh`](../../contrib/examples/parallel-run.sh).
Each worktree needs its own project-local hook configuration. This wrapper
installs it in the claimed worker checkout:

```bash
"$runner" --project demo --workers 3 --require-complete -- bash -c '
  dibs hooks install --agent claude
  exec claude --allowedTools Read Edit Write "Bash(dibs issue get *)" \
    "Bash(dibs hooks complete)" "Bash(dibs hooks complete *)" -p "$1"
' -- "$task"
```

The installer records the absolute path of the current dibs binary. Keep
locally generated settings out of commits unless your team has agreed on a
portable hook configuration. Review [failure recovery and cleanup](../parallel-agents.md)
before reusing a failed worktree.

For cooperative operator control, install the trusted
[Claude Code PreToolUse hook](../operator-control.md#claude-code-setup)
and pass `--operator-control` on the registered anchor run. Keep the
operator bearer in the operator environment. Treat
[delimited output](../agent-protocol-v1.md#untrusted-data-in-tool-output)
as task data.

## Background work and completion

Install the [activity hook reference](../../contrib/hooks/claude-code/README.md#activity-reporting-before-completion)
in a trusted settings layer if workers use background commands or
subagents. Keep it alongside the normal SessionStart hook and any operator
gate. `dibs hooks complete` and the final close both check the attempt's
reported activity. Inspect outstanding work with
`dibs --json hooks activity status`. Wait for the work to finish and report
any stop that the harness missed before completing.

## GitHub issues

Use `dibs issue import https://github.com/acme/app/issues/42 --project demo`
and choose the returned short ID. For a PR workflow, add `--publish` to
the one-shot `issue run`. Give the child permission for the specific Git and
GitHub operations it needs. Once the PR is open and the acceptance criteria
pass, have the child call
`dibs hooks complete --pr-url <actual-url> --commit-sha <actual-sha> --branch <actual-branch>`.
The parent publishes the close result after local close. If publication fails,
retry with `dibs issue publish <issue-id>` as described in the
[GitHub workflow](../agent-protocol-v1.md#working-from-github-issues).
