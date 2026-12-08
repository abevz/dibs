# Claude Code integration

See [one-shot agent integration](../README.md). Run `dibs hooks install --agent claude` in the repository. The installed project hook is `.claude/settings.json` → `hooks.SessionStart`; it displays ready work without claiming it.

## Activity reporting before completion

Merge [quiescence-hooks.json](quiescence-hooks.json) into a trusted Claude Code
settings layer. Replace the example absolute path with the installed dibs
binary. If an event already has handlers, keep them and add the activity
handler to that event's list. The snippet is separate from the SessionStart
installer and the [operator admission gate](../../../docs/operator-control.md#claude-code-setup).
Use synchronous activity hooks so reports arrive at the tool boundary.
Use Claude Code 2.1.295 or later for
[blocking on hook failure](https://code.claude.com/docs/en/hooks#block-the-action-when-a-hook-fails).
The reference blocks tool admission if its PreToolUse activity handler
cannot run or fails before recording a background launch.

Within a claimed session, the handler records subagent starts and tracks
tool calls explicitly marked to run in the background. A structured async
tool response can replace a tool invocation ID with a task or agent ID.
Task completion and subagent stop remove their matching IDs. Ordinary
synchronous Bash calls can still invoke `dibs hooks complete`.

The handler ignores unclaimed sessions. It stores tool and agent labels
without collecting commands or full tool responses. Inspect the active
IDs with `dibs --json hooks activity status`. A tool denial or missed hook
can leave a record. After verifying the work has stopped, report it with
`dibs hooks activity stop --id <id>` or reconcile all records with
`dibs hooks activity clear --reason "<why>"`. Claude Code's
[TaskCompleted](https://code.claude.com/docs/en/hooks#taskcompleted) describes
task-list events. A detached shell job may never emit a matching task event,
so explicitly report its stop after checking that it has exited.
