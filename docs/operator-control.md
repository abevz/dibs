# Operator control for agent sessions

Dibs can pause covered tool calls or request a stop for an issue, repository,
registered worktree, or a single daemon. This guide covers the reference
Claude Code integration and dispatch suppression. See the [session control design](specs/025-operator-control/design.md)
and [dispatch design](specs/026-control-dispatch-suppression/design.md).

The [untrusted text design](specs/028-untrusted-text-delimiting/design.md)
covers the data boundary used in agent-facing output.

## Operator setup

Configure `DIBS_OPERATOR_TOKEN` for the daemon and for your separate operator
CLI environment. Use the same bearer on both. Existing dibs operator
credentials work with these commands. Keep the bearer and operator MCP
configuration in an operator-owned environment or config that agent
processes never load. Run ordinary `dibs-mcp` for agents. An operator-only
MCP session can run `dibs-mcp --operator` with the bearer in its separate
environment to expose `control_pause`, `control_stop`, `control_resume`, and
`operator_claim_issue`.
The daemon records the actor label for auditing and returns `set_by: operator`.
Credentials and trusted hook files must be outside agent reach on deployments
that allow untrusted shell commands. Same-UID cooperative deployments depend
on the operator keeping that configuration isolated. [Operator token setup](operations.md).

From the operator environment choose one target per command.

```sh
dibs control pause --issue demo-1 --reason operator_review
dibs control stop --worktree /absolute/registered/checkout --reason maintenance
dibs control resume --issue demo-1
```

Other selectors are `--repo` (registered UUID or unambiguous logical name)
and `--global` (this daemon). Resume applies to the selected target. Keep an
`--operation-id` for an exact retry after an ambiguous result. Built-in
reason codes are `operator_requested` (the default), `operator_review`, and
`maintenance`. Put explanations in issue notes. The signal cannot carry
instructions. The `ask_owner` value is reserved for a later release.

## Dispatch suppression

An active pause or stop removes covered issues from `dibs issue ready` and
the ready counts in `dibs stats`. Schedulers using the ready API get the same
filtered work. A new claim checks again in its lease transaction. Control
applies at issue, registered worktree, repository, and daemon scope. A
worktree-scoped issue inherits its repository's restrictions. `dibs issue run`
also checks the registered worktree and repository for its current Git
checkout, including when the issue itself is project-scoped. Resume clears
the selected scope. Other active restrictions continue to apply.

`dibs issue get` shows the effective dispatch block. JSON issue reads and lists
include `dispatch_block` when present. `dibs watch` shows suppressed issues
and refreshes when the daemon emits a `control_changed` event. A claim blocked
by control returns HTTP 409 with `control_restricted`, which the CLI maps to
exit code 7. A refused `issue run` leaves its child unstarted.

From the operator environment, pass a reason to override the dispatch check
for one claim.

```sh
dibs issue claim demo-1 --operator-override --reason "Verify recovery"
dibs issue run demo-1 --operator-override --reason "Verify recovery" -- <command>
```

The daemon authenticates `DIBS_OPERATOR_TOKEN` and records the reason on
`issue_claimed`. The override applies only to dispatch control. Lease,
dependency, and status checks still apply. The flag leaves active controls in
place, including tool and finalization restrictions for enrolled sessions.
`issue run` omits the operator token from the child environment. An exact
`issue claim --retry-last` reuses the saved override and still requires the
operator token. In the operator MCP session, `operator_claim_issue` takes
`issue_id` and `reason` and returns a [session-scoped lease handle](mcp-server-v1.md#session-scoped-lease-handles).

## Automatic attempt cap

Set `DIBS_MAX_AUTO_ATTEMPTS` in the daemon environment. The default is three.
A positive integer sets the cap, and zero disables enforcement. Each holder
handoff or lease expiry counts once per lease generation. Voluntary and
operator releases and operator stops leave the count unchanged. A close
starts a fresh window if the issue is reopened later.

Capped issues leave `issue ready`. `issue get` and `watch` show the attempt
count. The cap sets the issue to `blocked` and writes an audit note and
event on the final handoff or the first eligible claim after the final
expiry. Claim returns `attempt_cap_reached` with CLI exit code 7. A
materialized block needs operator recovery even if the configured cap is
later disabled.

After reviewing the attempts, start a fresh window with the operator CLI
or use `operator_reset_attempts` in the operator MCP session.

```sh
dibs issue operator-reset-attempts demo-1 --expected-version latest --reason "Recovery reviewed"
```

Reset records a reason, preserves an active lease, and reopens a capped
`blocked` issue without an active lease. Pass the same `--operation-id` and
arguments to replay a reset after a lost response. An authenticated
`issue claim --operator-override --reason <text>` can dispatch a single
attempt without resetting the count. Active leases and unfinished blocking
dependencies still prevent a new claim.

## Claude Code setup

Install matching dibs CLI and daemon versions, register the checkout, and use
Claude Code 2.1.295 or later. In trusted settings outside the checkout, add
this command hook. Set `command` to the installed absolute binary path.
Use this settings layer only in sessions intended to be enrolled.

```json
{
  "hooks": {
    "PreToolUse": [
      {
        "matcher": "",
        "hooks": [
          {
            "type": "command",
            "command": "/absolute/bin/dibs control hook",
            "onFailure": "block",
            "timeout": 5
          }
        ]
      }
    ]
  }
}
```

The hook uses the Claude Code session cwd and the trusted launch binding. Keep
the hook installed for subagents, and register or configure their checkouts.
The hook evaluates each covered tool call. Already admitted calls and
detached work can finish. [Claude Code hook coverage and setup](https://code.claude.com/docs/en/hooks#pretooluse).

A supervisor can start its client with
`dibs issue run <issue> --operator-control --require-complete -- <command>`.
Run it in the registered checkout. It binds the claim to the checkout and
refreshes the lease and control observations in the background. Its child
gets lease context. Give the child the trusted hook settings before it can
use tools.

An already claimed interactive session can use `dibs control enroll` from
the registered checkout before starting Claude Code. Supply
`DIBS_ISSUE_ID`, `DIBS_LEASE_GENERATION`, and
`DIBS_LEASE_TOKEN_FILE` pointing to the private lease token file, or supply the
lease token in the trusted environment. Maintain regular heartbeats outside
the model. For an unclaimed session, run from a registered checkout without
lease variables. Issue acknowledgements require a claim.

With the default hook, stop blocks new covered tools and suspends lease
renewal. The existing lease remains valid for safe handoff or completion.
While stop is pending, `issue run` keeps checking. If the operator resumes
in time for a successful heartbeat, renewal continues. Otherwise the
supervisor starts terminating the child process group shortly before the
last confirmed expiry. A child that exits earlier follows the normal
completion, handoff, or failure recovery path.
A trusted lifecycle driver that knows every in-flight tool and subagent has
quiesced can send the stop acknowledgement. The reference helper's
`--serial` option makes that assertion at its next top-level hook boundary.
Use it only in an operator-controlled serial session whose tool policy
precludes background commands, parallel tool execution, and subagents.
The demo uses that limited setup. In other sessions, let the operator verify
quiescence and use explicit recovery if needed. Automatic drain is tracked in
afc-193.

## Verified safe point before completion

Normal `dibs hooks complete`, holder `dibs issue close`, and the supervisor's
final close reuse the [afc-189 safe point](specs/025-operator-control/design.md).
The current lease generation must have no reported background commands or
subagents. An operator stop acknowledgement still requires a trusted
quiescence assertion. The shared cache keeps a stop pending when recorded work
remains, even if the driver supplied `--serial`.

Wait for listed work to stop and inspect the cache with
`dibs --json hooks activity status`. If a reporter missed a stop, verify
that the work is finished and use `dibs hooks activity stop --id <id>` or
`dibs hooks activity clear --reason "<why>"`. These commands reconcile
records. They do not terminate jobs. The supervisor retains the lease
until TTL and records a recovery note when it refuses auto-close.
`operator-close` and `operator-release` remain available for owner recovery.

## Outages and recovery

A cached restriction keeps blocking during a daemon outage until an explicit
matching resume is confirmed. With no known restriction the hook warns and
leaves normal tool permissions in effect. Known lease loss or passing the last
proven expiry blocks a claimed session. A stopped attempt stays retired after
resume and requires a new launch. The cache is private under
`$XDG_STATE_HOME/dibs/control` or `~/.local/state/dibs/control`. Keep it outside
checkout and agent-controlled paths. A successful status read can confirm a
lease deadline and never extends it.

Codex has a `PreToolUse` hook for covered local tools. Hosted tools and
transport for an already running command are outside that hook. Codex may
continue on hook errors. The supplied hook integration is for Claude Code.
Other runtimes may consume heartbeat, status, and acknowledgement APIs with
their own trusted gate. [Codex tool coverage](https://learn.chatgpt.com/docs/hooks#tool-coverage).
