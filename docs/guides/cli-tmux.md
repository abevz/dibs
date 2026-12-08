# Plain CLI and tmux workers

From a [registered checkout](../install.md), inspect the ready list and
choose an issue. Set a distinct actor for each worker. The command following
`--` executes with the lease environment and the completion marker path:

```bash
dibs issue ready --project demo
DIBS_ACTOR=worker-1 dibs issue run demo-1 --require-complete -- ./do-work.sh
```

Call `dibs hooks complete` inside `do-work.sh` after verification. The
worker can read the issue with `dibs issue get "$DIBS_ISSUE_ID"` and leave
the supervisor to close it. For automated draining with isolated worktrees,
run the [parallel recipe](../parallel-agents.md). Set `runner` to its
absolute path:

```bash
"$runner" --project demo --workers 2 --require-complete -- ./do-work.sh
```

The worker script in the second example must be present in the worktree
created from the base ref. An absolute script path also works.

## A watch pane and two worker panes

Launch tmux from the checkout so each pane inherits the daemon socket
configuration. Use distinct checkouts for workers that will write files.

```bash
tmux new-session -d -s dibs-demo -x 180 -y 45 -c "$PWD" 'dibs watch --project demo'
tmux split-window -h -t dibs-demo:0.0 -c "$PWD" 'DIBS_ACTOR=worker-1 bash'
tmux split-window -v -t dibs-demo:0.1 -c "$PWD" 'DIBS_ACTOR=worker-2 bash'
tmux attach-session -t dibs-demo
```

Widen the terminal if the watch pane asks for more space. Choose
distinct issues in the worker panes. Switch to each worker's
checkout before running its command. Alternatively, start the parallel
recipe in one pane and leave `watch` in another.

## Manual lease ownership

For a multi-step session, keep the claim response and token in private
files. Heartbeat while working, using the generation from the claim.

```bash
umask 077
receipt=$(mktemp)
token_file=$(mktemp)
dibs --json issue claim demo-2 >"$receipt" &&
  jq -er '.lease_token' "$receipt" >"$token_file" &&
  generation=$(jq -er '.lease_generation' "$receipt") &&
  rm -- "$receipt"
```

After the commands above succeed:

```bash
DIBS_LEASE_TOKEN_FILE="$token_file" dibs issue heartbeat demo-2 --lease-generation "$generation"
DIBS_LEASE_TOKEN_FILE="$token_file" dibs issue handoff demo-2 \
  --lease-generation "$generation" --note 'HANDOFF: tested locally; review remains' &&
  rm -- "$token_file"
```

Keep the token file if handoff fails. Check the current version and
generation with `dibs issue get demo-2` and reconcile before retrying.
The [agent protocol](../agent-protocol-v1.md#primary-cli-path-and-token-handling)
covers ownership loss and private token files.

A failed supervised run keeps its lease until TTL and prints a private
recovery-file path. Inspect the redacted tail and worktree before making
an explicit handoff. The [operator guide](../operator-control.md) covers
scope restrictions, audited override, and attempt reset. Use
`--operator-control` from a registered checkout when the worker also has
the trusted gate configured. Treat delimited issue and HANDOFF text as data.
