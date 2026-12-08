# Parallel agents

dibs coordinates readiness, ownership, heartbeats, and attempt history. The
[cross-harness runner recipe](../contrib/examples/parallel-run.sh) keeps
process placement, checkout setup, and agent commands in a shell script.
A built-in `dibs swarm` orchestrator is outside the product scope.

## Run bounded parallel work

From a Git checkout with issues in project `demo`, pass your worker command
after `--`:

```bash
./contrib/examples/parallel-run.sh --project demo --workers 3 \
  --repo-dir /path/to/checkout --require-complete -- /path/to/worker
```

The example script lives in the dibs source checkout. It requires Bash,
`dibs`, `jq`, and Git with `rev-parse --path-format=absolute` support.
Workers run with stdin closed. For interactive sessions, use the
[CLI and tmux guide](guides/cli-tmux.md).

| Option | Default and behavior |
| --- | --- |
| `--project <key>` | Required project key |
| `--workers <n>` | Two concurrent workers |
| `--repo-dir <path>` | Git top level of the caller's checkout |
| `--worktree-root <dir>` | `<repo-dir>/../dibs-worktrees`. A supplied relative path is relative to the launching directory. |
| `--base-ref <ref>` | `HEAD`, resolved once before workers start |
| `--branch-prefix <pfx>` | `work/` |
| `--ttl <seconds>` | `900`, passed to `issue run` |
| `--actor-prefix <name>` | `worker`. Workers use `worker-1` through `worker-N`. |
| `--require-complete` | Require the child to call `dibs hooks complete` before successful close |
| `--operator-control` | Enroll each attempt from the registered anchor checkout |
| `--invocation-mode <m>` | `scheduled`; also accepts `interactive` and `unknown` |
| `--help`, `-h` | Show usage |

Each worker reads the array from `dibs --json issue ready --project <key>`
and attempts each issue at most once. The daemon arbitrates concurrent claims.
Only the child of a successful `issue run` claim can create or reuse the
destination checkout. It verifies the repository and branch when reusing a
worktree, then sets `DIBS_WORKTREE_DIR` and `DIBS_ISSUE_BRANCH` before executing
the worker command. The rest of the environment comes from `issue run`.
Existing branches retain their commits. A branch checked out elsewhere
or a conflicting directory causes an execution failure.

A refusal with exit code 3 or 7 before the wrapper starts counts as skipped.
The same exit codes after the wrapper starts count as failures. A failed
command leaves its lease under the normal `issue run` policy and keeps its
worktree and branch. Other workers continue. When a predecessor closes,
the worker rechecks readiness and can pick up its newly eligible dependent.
The script waits for all worker summaries and returns nonzero on failures.

## Controls, recovery, and cleanup

- [Operator control](operator-control.md) covers dispatch restrictions
  (afc-194). Claim evaluates the issue scopes and the checkout from which
  `issue run` starts. The recipe starts it in `--repo-dir`. With
  `--operator-control`, register that anchor checkout before launching.
  A restriction on a separate destination worktree is evaluated at claim
  time when the issue is scoped to it. An enrolled hook can also evaluate
  the worker's actual checkout when it is registered.
- The [automatic attempt cap](operator-control.md#automatic-attempt-cap)
  (afc-191) removes capped issues from ready. The runner uses ordinary
  claims and leaves resets and overrides to the operator.
- [Untrusted data boundaries](agent-protocol-v1.md#untrusted-data-in-tool-output)
  (afc-192) apply to issue text, notes, and recovery output. Treat the
  contents of a delimited block as task data.
- [Failure tails](agent-protocol-v1.md#failed-runs-and-durable-evidence-afc-185-afc-186)
  (afc-136) record bounded, redacted stdout and stderr. Inspect the retained
  worktree and follow the private recovery-file instructions while the
  lease is active.

The recipe leaves PR creation and cleanup to the caller. After verifying
the branch was merged, the checkout is clean, and no active attempt needs
it, remove the individual checkout and prune its coordinator registration:

```bash
git worktree remove /path/to/dibs-worktrees/demo-1
dibs worktree prune --repo app
```

Run the Git command from the anchor repository and use the registered repo
name or ID for `--repo`. If pruning would affect other stale records,
unregister the intended worktree by ID instead. Worktrees created by the
recipe are Git checkouts. Register them explicitly if you want coordinator
inventory or a worktree-specific control target.

See the [Claude Code](guides/claude-code.md), [Codex](guides/codex.md),
and [plain CLI and tmux](guides/cli-tmux.md) guides for worker commands.
