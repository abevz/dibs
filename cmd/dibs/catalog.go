package main

import (
	"context"
	"fmt"
	"strings"

	"github.com/abevz/dibs/internal/client"
)

type daemonPolicy uint8

const (
	noProbe       daemonPolicy = iota + 1 // handler manages any connection itself
	probeRevision                         // best-effort health request, without autostart
	ensureDaemon                          // autostart and check the returned revision
)

type commandSpec struct {
	description string
	alias       string
	group       bool
	usage       string // short usage for direct namespace calls
	policy      daemonPolicy
	run         func(*App, context.Context, *client.Client, []string) error
	withVerb    bool // shared handlers consume the final path component
	argument    flagHelp
	flags       []commandFlag
	synopsis    string
	notes       string
}

type commandFlag struct {
	name     string
	required bool
	flagHelp
}

// The order here is also the display and missing-flag error order.
// A leading ! marks a required flag. Its value label determines arity.
func flags(names string, overrides ...map[string]flagHelp) []commandFlag {
	var result []commandFlag
	for _, word := range strings.Fields(names) {
		name, required := strings.CutPrefix(word, "!")
		info := flagHelpText[name]
		for _, specific := range overrides {
			if override, ok := specific[name]; ok {
				info = override
			}
		}
		result = append(result, commandFlag{name, required, info})
	}
	return result
}

func (spec commandSpec) needsLease() bool {
	for _, f := range spec.flags {
		if f.name == "--lease-token" && f.required {
			return true
		}
	}
	return false
}

const operatorHelp = "\nAuthorization: set DIBS_OPERATOR_TOKEN in the environment.\n"
const dependencyHelp = "\nChoose exactly one of --depends-on, --blocked-by, or --blocks.\n"
const linkHelp = "\nChoose one of --artifact or --path.\n"

var issueArgument = flagHelp{"<issue-id>", "Issue ID or short ID (for example, afc-147)."}

func issueUpdateCommand(description string) commandSpec {
	return commandSpec{
		description: description,
		policy:      ensureDaemon, run: (*App).runIssueUpdate, argument: issueArgument,
		flags: flags("--title --type --external-key --description --acceptance --priority --assignee --status --expected-version --force --lease-token --lease-generation --release --operation-id"),
	}
}

// catalog is read-only. Namespaces, aliases and executable leaves share
// one tree for lookup, validation, help and dispatch.
var catalog = map[string]commandSpec{
	"artifact": {description: "Manage registered artifacts.", group: true},
	"artifact cleanup": {description: "Preview or remove verified redundant temporary evidence sources.",
		policy: ensureDaemon, run: (*App).runEvidenceMaintenance, withVerb: true,
		flags: flags("--issue --apply"),
	},
	"artifact list": {description: "List registered artifacts.",
		policy: ensureDaemon, run: (*App).runArtifactList,
		flags: flags("--repo --issue"),
	},
	"artifact prune": {description: "Preview or prune terminal issue evidence, retaining metadata.",
		policy: ensureDaemon, run: (*App).runEvidenceMaintenance, withVerb: true,
		flags: flags("--issue --days --apply"),
	},
	"artifact register": {description: "Register an artifact file in a repository.",
		policy: ensureDaemon, run: (*App).runArtifactRegister,
		flags: flags("--repo --relative-path !--kind --worktree --artifact-root --title --external-key --status --issue --file --commit --diff-hash", map[string]flagHelp{
			"--status": {"text", "Free-form document metadata; issue review evidence accepts PASS or FAIL only."},
		}),
		notes: "\nChoose repository mode (--repo and --relative-path), or issue evidence mode (--issue, --file, and --commit or --diff-hash). Review status is PASS or FAIL.\n",
	},
	"artifact-root": {description: "Manage repository artifact roots.", group: true},
	"artifact-root add": {description: "Register a root directory for repository artifacts.",
		policy: ensureDaemon, run: (*App).runArtifactRootAdd,
		flags: flags("!--repo !--root-path --kind --primary", map[string]flagHelp{
			"--kind": {"kind", "Artifact-root kind (default: sdd); for example sdd or doc."},
		}),
	},
	"artifact-root list": {description: "List registered artifact roots.",
		policy: ensureDaemon, run: (*App).runArtifactRootList,
		flags: flags("--repo"),
	},
	"control": {description: "Manage operator restrictions and enrolled tool gates.", group: true},
	"control enroll": {description: "Bind an active lease to the registered current checkout.",
		policy: noProbe, run: (*App).runControlStatus, withVerb: true,
	},
	"control hook": {description: "Run the reference Claude Code PreToolUse gate.",
		policy: noProbe, run: (*App).controlHook,
		flags: flags("--serial"),
	},
	"control pause": {description: "Pause covered tools while retaining the active lease.",
		policy: noProbe, run: (*App).runControlChange, withVerb: true,
		flags: flags("--issue --repo --worktree --global --reason --operation-id", map[string]flagHelp{
			"--reason": {"code", "One of operator_requested, operator_review, maintenance."},
		}),
	},
	"control resume": {description: "Clear the matching operator restriction.",
		policy: noProbe, run: (*App).runControlChange, withVerb: true,
		flags: flags("--issue --repo --worktree --global --operation-id"),
	},
	"control status": {description: "Read control status for the current checkout or active lease.",
		policy: noProbe, run: (*App).runControlStatus, withVerb: true,
	},
	"control stop": {description: "Stop covered tools and hand off at a verified safe point.",
		policy: noProbe, run: (*App).runControlChange, withVerb: true,
		flags: flags("--issue --repo --worktree --global --reason --operation-id", map[string]flagHelp{
			"--reason": {"code", "One of operator_requested, operator_review, maintenance."},
		}),
	},
	"daemon": {description: "Start or stop the local daemon.", group: true},
	"daemon start": {description: "Start dibsd and wait for a healthy socket.",
		policy: probeRevision, run: (*App).runDaemonStart,
	},
	"daemon stop": {description: "Stop the local dibsd process for the configured database.",
		policy: probeRevision, run: (*App).runDaemonStop,
	},
	"dependency": {description: "Alias for issue dependency commands.", alias: "issue dependency"},
	"discussion": {description: "Run a bounded deliberation with a blind first round.", group: true},
	"discussion advance": {description: "Advance a collecting round early as moderator.",
		policy: ensureDaemon, run: (*App).runDiscussion, withVerb: true, argument: issueArgument,
		flags: flags("!--round !--reason --as --operation-id"),
	},
	"discussion close": {description: "Close after synthesis, or cancel with an operator token and reason.",
		policy: ensureDaemon, run: (*App).runDiscussion, withVerb: true, argument: issueArgument,
		flags: flags("!--resolution --reason --as --operation-id"),
	},
	"discussion create": {description: "Create a discussion using exactly one of --brief or --brief-text.",
		policy: ensureDaemon, run: (*App).runDiscussion, withVerb: true,
		flags: flags("!--title --brief --brief-text !--agents --project --moderator --rounds --max-note-bytes --tag --operation-id", map[string]flagHelp{
			"--project": {"key", "Target project; omitted uses the registered current Git repository."},
		}),
	},
	"discussion post": {description: "Submit a round note using exactly one of --body or --body-file.",
		policy: ensureDaemon, run: (*App).runDiscussion, withVerb: true, argument: issueArgument,
		flags: flags("!--round --body --body-file --as --operation-id"),
	},
	"discussion read": {description: "Read notes visible to the viewer and show the budget.",
		policy: ensureDaemon, run: (*App).runDiscussion, withVerb: true, argument: issueArgument,
		flags: flags("--round --as", map[string]flagHelp{
			"--round": {"1..3|all|synthesis", "Select one round or the synthesis; defaults to all."},
		}),
	},
	"discussion status": {description: "Show discussion status and the visibility-filtered budget.",
		policy: ensureDaemon, run: (*App).runDiscussion, withVerb: true, argument: issueArgument,
		flags: flags("--as"),
	},
	"discussion synthesize": {description: "Post synthesis using exactly one of --body or --body-file and close by default.",
		policy: ensureDaemon, run: (*App).runDiscussion, withVerb: true, argument: issueArgument,
		flags: flags("--body --body-file --as --no-close --reason --operation-id"),
	},
	"doctor": {description: "Run environment diagnostics.",
		policy: probeRevision, run: (*App).runDoctor,
	},
	"export": {description: "Export coordinator state.", group: true},
	"export jsonl": {description: "Stream coordinator state as normalized JSONL.",
		policy: ensureDaemon, run: (*App).runExport,
	},
	"health": {description: "Check daemon health.",
		policy: probeRevision, run: (*App).runHealth,
	},
	"hooks":          {description: "Integrate Claude Code or Codex with the issue lifecycle.", group: true},
	"hooks activity": {description: "Report or inspect work for a lease attempt.", group: true},
	"hooks activity clear": {description: "Reconcile activity after all work is verified stopped.",
		policy: noProbe, run: (*App).hookActivity, withVerb: true,
		flags: flags("!--reason --issue --lease-generation", map[string]flagHelp{
			"--reason": {"text", "Why activity records need explicit reconciliation."},
		}),
	},
	"hooks activity start": {description: "Record a running background command or subagent.",
		policy: noProbe, run: (*App).hookActivity, withVerb: true,
		flags: flags("!--kind !--id --detail --issue --lease-generation", map[string]flagHelp{
			"--kind":  {"background_command|subagent", "Kind of running work."},
			"--issue": {"issue-id", "Issue ID or short ID. Defaults to DIBS_ISSUE_ID."},
		}),
	},
	"hooks activity status": {description: "Show quiescence and active work.",
		policy: noProbe, run: (*App).hookActivity, withVerb: true,
		flags: flags("--issue --lease-generation"),
	},
	"hooks activity stop": {description: "Remove an activity after its work stops.",
		policy: noProbe, run: (*App).hookActivity, withVerb: true,
		flags: flags("!--id --issue --lease-generation"),
	},
	"hooks activity-hook": {description: "Read a Claude Code activity hook payload from stdin.",
		policy: noProbe, run: (*App).hookActivityInput,
	},
	"hooks complete": {description: "Mark one issue run as complete, optionally recording PR URL, commit, branch, and note.",
		policy: noProbe, run: (*App).hookComplete,
		flags: flags("--pr-url --commit-sha --branch --note"),
	},
	"hooks handoff": {description: "Request handoff on successful child exit.",
		policy: noProbe, run: (*App).hookHandoff,
		flags: flags("!--note --reason", map[string]flagHelp{
			"--reason": {"progress|review|need_owner|blocked|failed", "Handoff reason (default progress). Only failed consumes the failure budget."},
		}),
	},
	"hooks install": {description: "Install a read-only SessionStart ready view in project hook config.",
		policy: noProbe, run: (*App).installHook,
		flags: flags("!--agent --path"),
	},
	"hooks renew": {description: "Renew due leases in this session on activity.",
		policy: noProbe, run: (*App).hookRenew,
		flags: flags("--issue"),
	},
	"hooks session-start": {description: "Provide ready work as agent context without claiming it.",
		policy: ensureDaemon, run: (*App).hookSessionStart,
		flags: flags("!--agent --project"),
	},
	"init": {description: "Register the current Git repository and worktree, then install agent instructions.",
		policy: noProbe, run: (*App).runInitSetup,
		flags: flags("--path --dry-run --project --repo --default-branch", map[string]flagHelp{
			"--path":           {"path", "AGENTS.md path to create or update (default: ./AGENTS.md)."},
			"--project":        {"key", "Use this project key when Git context is ambiguous."},
			"--repo":           {"name", "Use this repository name when Git context is ambiguous."},
			"--default-branch": {"name", "Confirm the repository default branch when it cannot be inferred."},
		}),
	},
	"issue": {description: "Manage issues.", group: true, usage: issueUsage},
	"issue adopt": {description: "Move a live lease to this session and record an audit note.",
		policy: ensureDaemon, run: (*App).runIssueAdopt, argument: issueArgument,
		flags: flags("--from-session !--reason", map[string]flagHelp{
			"--from-session": {"key", "Source session key. Required if more than one session has the lease."},
			"--reason":       {"text", "Explain the session change in the audit note."},
		}),
	},
	"issue cancel": {description: "Cancel an issue (requires DIBS_OPERATOR_TOKEN).",
		policy: ensureDaemon, run: (*App).runIssueCancel, argument: issueArgument,
		flags: flags("--note"),
		notes: operatorHelp,
	},
	"issue claim": {description: "Acquire a lease to work on an issue. Operators can use --operator-override with --reason. Credentials are saved in this session. Repeat claim after a lost reply.",
		policy: ensureDaemon, run: (*App).runIssueClaim, argument: issueArgument,
		flags: flags("--token-file --holder --actor --ttl --session-id --invocation-mode --operation-id --retry-last --operator-override --reason"),
		notes: "\nActor requirement: provide an actor via --holder, --actor, DIBS_ACTOR, parent agent, or USER.\n",
	},
	"issue close": {description: "Close a leased issue as done or cancelled. With no --expected-version, the current numeric version is fetched before close.",
		policy: ensureDaemon, run: (*App).runIssueClose, argument: issueArgument,
		flags: flags("!--resolution --expected-version !--lease-token !--lease-generation --branch --pr-url --commit-sha --note --invocation-mode --operation-id --publish --require-evidence --diff-hash --public-summary", map[string]flagHelp{
			"--expected-version": {"number|latest", "Require a specific version, or use the current version inside the lease-fenced close."},
			"--note":             {"text", "Internal closing note. Never published to GitHub."},
		}),
	},
	"issue correct": {description: "Record a correction to a note or event.",
		policy: ensureDaemon, run: (*App).runIssueCorrect, argument: issueArgument,
		flags: flags("!--target-kind !--target-id !--reason !--body --actor --invocation-mode --operation-id", map[string]flagHelp{
			"--reason": {"text", "Why the audit entry is being corrected."},
			"--body":   {"text", "Corrected audit text."},
		}),
	},
	"issue create": {description: "Create an issue.",
		policy: ensureDaemon, run: (*App).runIssueCreate,
		flags: flags("!--project !--scope-kind !--title --type --repo --worktree --external-key --description --acceptance --priority --tag --allow-duplicate --operation-id --retry-last"),
	},
	"issue create-form": {description: "Create an issue with an interactive form.",
		policy: ensureDaemon, run: (*App).runIssueCreateForm,
		flags: flags("--allow-duplicate"),
	},
	"issue dependency": {description: "Manage dependencies between issues.", group: true, usage: issueDependencyUsage},
	"issue dependency add": {description: "Add a dependency or relation to another issue.",
		policy: ensureDaemon, run: (*App).runIssueDependencyAdd, argument: issueArgument,
		flags: flags("--depends-on --kind --blocked-by --blocks", map[string]flagHelp{
			"--kind": {"blocks|parent|related|discovered-from", "Relationship used with --depends-on; omission records a generic dependency."},
		}),
		notes: dependencyHelp,
	},
	"issue dependency remove": {description: "Remove a dependency or relation between issues.",
		policy: ensureDaemon, run: (*App).runIssueDependencyRemove, argument: issueArgument,
		flags: flags("--depends-on --kind --blocked-by --blocks", map[string]flagHelp{
			"--kind": {"blocks", "Relationship used with --depends-on."},
		}),
		notes: dependencyHelp,
	},
	"issue edit":   issueUpdateCommand("Edit issue fields (alias of update)."),
	"issue events": {description: "Read the activity timeline for an issue.", group: true, usage: issueEventsUsage},
	"issue events list": {description: "List activity events for an issue.",
		policy: ensureDaemon, run: (*App).runIssueEventsList, argument: issueArgument,
	},
	"issue get": {description: "Show one issue by ID or short ID.",
		policy: ensureDaemon, run: (*App).runIssueGet, argument: issueArgument,
		flags: flags("--full"),
	},
	"issue handoff": {description: "Record a HANDOFF note and release the lease.",
		policy: ensureDaemon, run: (*App).runIssueHandoff, argument: issueArgument,
		flags: flags("!--lease-token !--lease-generation --expected-version !--note --reason --invocation-mode --operation-id", map[string]flagHelp{
			"--expected-version": {"latest", "Use current issue state (the default). Requires the active lease."},
			"--note":             {"text", "Nonempty note for the next worker. The server adds HANDOFF: if absent."},
			"--reason":           {"progress|review|need_owner|blocked|failed", "Handoff reason (default progress). Only failed consumes the failure budget."},
		}),
	},
	"issue heartbeat": {description: "Extend the active issue lease.",
		policy: ensureDaemon, run: (*App).runIssueHeartbeat, argument: issueArgument,
		flags: flags("!--lease-token !--lease-generation --ttl --operation-id"),
	},
	"issue import": {description: "Import one GitHub issue into the current project.",
		policy: ensureDaemon, run: (*App).runIssueImport, argument: flagHelp{"<url|owner/repo#n>", "GitHub issue URL or shorthand."},
		flags: flags("--project --repo --scope-kind --type --priority --acceptance --tag --allow-closed --with-comments", map[string]flagHelp{
			"--project":    {"key", "Target project; omitted uses the registered current Git repository."},
			"--repo":       {"name", "Registered target repository within the project."},
			"--scope-kind": {"project|repository", "Scope of the imported issue."},
		}),
	},
	"issue link": {description: "Link an artifact to an issue.",
		policy: ensureDaemon, run: (*App).runIssueLink, argument: issueArgument,
		flags: flags("--artifact --path --repo --kind --relation", map[string]flagHelp{
			"--path": {"relative-path", "Artifact path relative to the repository; creates it if needed."},
			"--kind": {"kind", "Kind used when --path creates an artifact (default: spec)."},
		}),
		notes: linkHelp,
	},
	"issue list": {description: "List issues with optional filters.",
		policy: ensureDaemon, run: (*App).runIssueList,
		flags: flags("--project --status --type --repo --worktree --assignee --external-key --tag --limit --offset --columns", map[string]flagHelp{
			"--tag": {"namespace/value[,..]", "Return issues carrying every listed tag; repeat for more filters."},
		}),
	},
	"issue note": {description: "Add or read issue notes.", group: true, usage: issueNoteUsage},
	"issue note add": {description: "Add a note to an issue.",
		policy: ensureDaemon, run: (*App).runIssueNoteAdd, argument: issueArgument,
		flags: flags("--author --actor !--body --invocation-mode"),
	},
	"issue note list": {description: "List notes on an issue.",
		policy: ensureDaemon, run: (*App).runIssueNoteList, argument: issueArgument,
	},
	"issue operator-close": {description: "Force-close an issue (requires DIBS_OPERATOR_TOKEN).",
		policy: ensureDaemon, run: (*App).runIssueOperatorClose, argument: issueArgument,
		flags: flags("!--resolution --expected-version --force !--reason --branch --pr-url --commit-sha --note"),
		notes: operatorHelp,
	},
	"issue operator-release": {description: "Clear a stuck lease and return the issue to open (requires DIBS_OPERATOR_TOKEN).",
		policy: ensureDaemon, run: (*App).runIssueOperatorRelease, argument: issueArgument,
		flags: flags("--expected-version --force !--reason"),
		notes: operatorHelp,
	},
	"issue operator-reopen": {description: "Reopen a terminal issue (requires DIBS_OPERATOR_TOKEN).",
		policy: ensureDaemon, run: (*App).runIssueOperatorReopen, argument: issueArgument,
		flags: flags("--expected-version --force !--reason"),
		notes: operatorHelp,
	},
	"issue operator-reset-attempts": {description: "Reset failed and expired dispatch attempts (requires DIBS_OPERATOR_TOKEN).",
		policy: ensureDaemon, run: (*App).runIssueOperatorResetAttempts, argument: issueArgument,
		flags: flags("--expected-version --force !--reason --operation-id"),
		notes: operatorHelp,
	},
	"issue publish": {description: issuePublishDescription,
		policy: ensureDaemon, run: (*App).runIssuePublish, argument: issueArgument,
		flags: flags("--require-evidence --diff-hash --public-summary"),
	},
	"issue ready": {description: "List actionable issues that are not leased.",
		policy: ensureDaemon, run: (*App).runIssueReady,
		flags: flags("--project --repo --tag --columns --full", map[string]flagHelp{
			"--full": {"", "With --json, return complete issues instead of summaries."},
			"--tag":  {"namespace/value[,..]", "Return ready issues carrying every listed tag; repeat for more filters."},
		}),
	},
	"issue release": {description: "Release a lease without closing the issue.",
		policy: ensureDaemon, run: (*App).runIssueRelease, argument: issueArgument,
		flags: flags("!--lease-token !--lease-generation --expected-version --operation-id", map[string]flagHelp{
			"--expected-version": {"latest", "Use current issue state (the default). Requires the active lease."},
		}),
	},
	"issue run": {description: "Claim and run a child; close on success, retain lease on failure. --require-complete needs explicit completion. Operators can use --operator-override with --reason.",
		policy: ensureDaemon, run: (*App).runIssueRun, argument: issueArgument,
		flags:    flags("--actor --ttl --close-resolution --branch --pr-url --commit-sha --note --invocation-mode --require-complete --operator-control --operator-override --reason --publish"),
		synopsis: " -- <command> [args...]",
		notes:    "\nRequired: -- <command>; arguments after -- belong to the child.\n",
	},
	"issue tag": {description: "Add, remove, or list issue tags.", group: true, usage: issueTagUsage},
	"issue tag add": {description: "Add a namespaced tag to an issue.",
		policy: ensureDaemon, run: (*App).runIssueTagAdd, argument: issueArgument,
		flags: flags("!--tag"),
	},
	"issue tag list": {description: "List tags on an issue.",
		policy: ensureDaemon, run: (*App).runIssueTagList, argument: issueArgument,
	},
	"issue tag remove": {description: "Remove a tag from an issue.",
		policy: ensureDaemon, run: (*App).runIssueTagRemove, argument: issueArgument,
		flags: flags("!--tag"),
	},
	"issue unlink": {description: "Remove an issue-to-artifact link.",
		policy: ensureDaemon, run: (*App).runIssueUnlink, argument: issueArgument,
		flags: flags("--path --artifact --relation", map[string]flagHelp{
			"--path": {"relative-path", "Artifact path relative to the repository."},
		}),
		notes: linkHelp,
	},
	"issue update": issueUpdateCommand("Update issue fields such as title, priority, or status."),
	"issue waiting": {description: "List issues waiting for an owner decision.",
		policy: ensureDaemon, run: (*App).runIssueWaiting,
		flags: flags("--project"),
	},
	"ls": {description: "List issues (alias for issue list).", alias: "issue list"},
	"pr": {description: "Read GitHub pull request feedback.", group: true},
	"pr comments": {description: "List inline GitHub review comments and replies (gh >= 2.48.0).",
		policy: noProbe, run: (*App).prComments, argument: flagHelp{"<url|owner/repo#n>", "GitHub pull request URL or shorthand."},
	},
	"project": {description: "Manage projects.", group: true},
	"project add": {description: "Create a project with a key and display name.",
		policy: ensureDaemon, run: (*App).runProjectAdd,
		flags: flags("!--key !--name --description", map[string]flagHelp{
			"--description": {"text", "Optional explanation of what the project tracks."},
		}),
		notes: "\nExample: dibs project add --key myapp --name \"My App\"\nThe key becomes the issue ID prefix, such as myapp-1; the name is for people.\n",
	},
	"project list": {description: "List registered projects.",
		policy: ensureDaemon, run: (*App).runProjectList,
	},
	"protocol": {description: "Print the session quick reference or one offline protocol topic.",
		policy: noProbe, run: (*App).runProtocolCommand,
		flags: flags("--full", map[string]flagHelp{
			"--full": {"", "Print the complete protocol."},
		}),
		notes: "\nChoose one topic instead of --full:\n  recovery  Recover leases and retry ambiguous operations.\n  operator  Inspect owner recovery and controls.\n  github    Import issues, read PR comments and publish results.\n",
	},
	"repo": {description: "Manage repositories.", group: true},
	"repo add": {description: "Register a repository in a project.",
		policy: ensureDaemon, run: (*App).runRepoAdd,
		flags: flags("!--project !--logical-name !--canonical-git-dir --default-branch --remotes"),
	},
	"repo list": {description: "List registered repositories.",
		policy: ensureDaemon, run: (*App).runRepoList,
		flags: flags("--project"),
	},
	"repo relocate": {description: "Move a repository and its registered worktree paths after verifying Git identity.",
		policy: ensureDaemon, run: (*App).runRepoRelocate,
		flags: flags("!--repo !--new-path --operation-id"),
	},
	"show": {description: "Show an issue (alias for issue get).", alias: "issue get"},
	"stats": {description: "Show read-only project execution statistics.",
		policy: ensureDaemon, run: (*App).runStats,
		flags: flags("--project --repo --since --until --by --top"),
	},
	"update": {description: "Check releases, upgrade all binaries with rollback, or restore the previous binaries.",
		policy: noProbe, run: (*App).runUpdate,
		flags: flags("--check --rollback --prerelease --yes --restart"),
	},
	"version": {description: "Print the dibs version and build revision.",
		policy: noProbe, run: (*App).runVersion,
	},
	"watch": {description: "Show ready work, active leases, blockers, and recent events in a read-only live board.",
		policy: noProbe, run: (*App).runWatch,
		flags: flags("--project --interval --as --once"),
	},
	"worktree": {description: "Manage worktrees.", group: true},
	"worktree list": {description: "List registered worktrees.",
		policy: ensureDaemon, run: (*App).runWorktreeList,
		flags: flags("--repo"),
	},
	"worktree prune": {description: "Remove stale records for missing worktree paths.",
		policy: ensureDaemon, run: (*App).runWorktreePrune,
		flags: flags("--repo"),
	},
	"worktree register": {description: "Register or update a worktree.",
		policy: ensureDaemon, run: (*App).runWorktreeRegister,
		flags: flags("!--repo !--absolute-path --branch --head-commit --remote-name --remote-branch --main --ephemeral"),
	},
	"worktree unregister": {description: "Remove one safe-to-delete worktree record.",
		policy: ensureDaemon, run: (*App).runWorktreeUnregister,
		flags: flags("!--worktree"),
	},
}

func commandPath(group, child string) string {
	if group == "" {
		return child
	}
	if alias := catalog[group].alias; alias != "" && catalog[alias].group {
		group = alias
	}
	return group + " " + child
}

type commandMatch struct {
	key string
	commandSpec
	rest []string
}

// Match only path components. Everything following a leaf (including a
// child's argv after --) belongs to its handler.
func matchCommand(args []string) commandMatch {
	var m commandMatch
	for i, word := range args {
		key := commandPath(m.key, word)
		spec, ok := catalog[key]
		// A single quoted argument cannot stand in for multiple path
		// components and skip the namespace dispatcher.
		if strings.Contains(word, " ") {
			spec, ok = commandSpec{}, false
		}
		if !ok && i > 0 {
			break
		}
		if spec.alias != "" {
			key = spec.alias
			spec = catalog[key]
		}
		m = commandMatch{key: key, commandSpec: spec, rest: args[i+1:]}
		if !spec.group {
			break
		}
	}
	return m
}

func (m commandMatch) checkRevision(args []string) bool {
	if m.policy != probeRevision && m.policy != ensureDaemon {
		return false
	}
	for _, arg := range args {
		if arg == "--help" || arg == "-h" {
			return false
		}
	}
	return true
}

func (app *App) dispatch(ctx context.Context, c *client.Client, m commandMatch) error {
	args := m.rest
	if m.group {
		if len(args) == 0 {
			return usageErr(m.usage, "")
		}
		if isHelpArg(args[0]) {
			fmt.Fprintln(app.stdout, m.usage)
			return nil
		}
		name := m.key[strings.LastIndexByte(m.key, ' ')+1:]
		return usageErr(m.usage, fmt.Sprintf("unknown %s subcommand: %s", name, args[0]))
	}
	if m.withVerb {
		verb := m.key[strings.LastIndexByte(m.key, ' ')+1:]
		args = append([]string{verb}, args...)
	}
	return m.run(app, ctx, c, args)
}
