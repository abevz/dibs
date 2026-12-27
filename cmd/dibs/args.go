package main

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/abevz/dibs/internal/core"
	"github.com/abevz/dibs/internal/github"
)

// cliArgumentError is returned before any daemon request for malformed CLI input.
type cliArgumentError string

func (e *cliArgumentError) Error() string { return string(*e) }
func argumentError(message string) error {
	e := cliArgumentError(message)
	return &e
}

type argRoute struct {
	flags string // space-separated flags; a trailing ? means a valueless flag
	pos   int    // exact positional count
}

func init() {
	commandDescriptions["issue waiting"] = "List issues waiting for an owner decision."
	commandFlagHelpText["issue handoff"]["--reason"] = flagHelp{"progress|review|need_owner|blocked|failed", "Handoff reason (default progress). Only failed consumes the failure budget."}
	commandDescriptions["issue adopt"] = "Move a live lease to this session and record an audit note."
	commandDescriptions["issue claim"] += " Credentials are saved in this session. Repeat claim after a lost reply."
	commandDescriptions["issue close"] += " With no --expected-version, the current numeric version is fetched before close."
	commandFlagHelpText["issue adopt"] = map[string]flagHelp{
		"--from-session": {"key", "Source session key. Required if more than one session has the lease."},
		"--reason":       {"text", "Explain the session change in the audit note."},
	}
}

var commandRoutes = map[string]argRoute{
	"discussion create":     {"--title --brief --brief-text --agents --project --moderator --rounds --max-note-bytes --tag --operation-id", 0},
	"discussion status":     {"--as", 1},
	"discussion post":       {"--round --body --body-file --as --operation-id", 1},
	"discussion read":       {"--round --as", 1},
	"discussion advance":    {"--round --reason --as --operation-id", 1},
	"discussion synthesize": {"--body --body-file --as --no-close? --reason --operation-id", 1},
	"discussion close":      {"--resolution --reason --as --operation-id", 1},

	"control pause":  {"--issue --repo --worktree --global? --reason --operation-id", 0},
	"control stop":   {"--issue --repo --worktree --global? --reason --operation-id", 0},
	"control resume": {"--issue --repo --worktree --global? --operation-id", 0},
	"control status": {"", 0},
	"control enroll": {"", 0},
	"control hook":   {"--serial?", 0},
	"update":         {"--check? --rollback? --prerelease? --yes? --restart?", 0},
	"health":         {"", 0}, "doctor": {"", 0}, "protocol": {"--full?", 0}, "version": {"", 0},
	"init":                  {"--path --dry-run? --project --repo --default-branch", 0},
	"watch":                 {"--project --interval --as --once?", 0},
	"hooks install":         {"--agent --path", 0},
	"hooks session-start":   {"--agent --project", 0},
	"hooks renew":           {"--issue", 0},
	"hooks activity-hook":   {"", 0},
	"hooks activity start":  {"--kind --id --detail --issue --lease-generation", 0},
	"hooks activity stop":   {"--id --issue --lease-generation", 0},
	"hooks activity status": {"--issue --lease-generation", 0},
	"hooks activity clear":  {"--reason --issue --lease-generation", 0},
	"hooks handoff":         {"--note", 0},
	"hooks complete":        {"--pr-url --commit-sha --branch --note", 0},
	"daemon start":          {"", 0}, "daemon stop": {"", 0},
	"project add": {"--key --name --description", 0}, "project list": {"", 0},
	"repo add": {"--project --logical-name --canonical-git-dir --default-branch --remotes", 0}, "repo list": {"--project", 0}, "repo relocate": {"--repo --new-path --operation-id", 0},
	"worktree register": {"--repo --absolute-path --branch --head-commit --remote-name --remote-branch --main? --ephemeral?", 0},
	"worktree list":     {"--repo", 0}, "worktree prune": {"--repo", 0}, "worktree unregister": {"--worktree", 0},
	"artifact-root add": {"--repo --root-path --kind --primary?", 0}, "artifact-root list": {"--repo", 0},
	"artifact register": {"--repo --relative-path --kind --worktree --artifact-root --title --external-key --status --issue --file --commit --diff-hash", 0},
	"artifact list":     {"--repo --issue", 0}, "artifact prune": {"--issue --days --apply?", 0}, "artifact cleanup": {"--issue --apply?", 0}, "export jsonl": {"", 0},
	"stats":             {"--project --repo --since --until --by --top", 0},
	"issue create":      {"--project --scope-kind --title --type --repo --worktree --external-key --description --acceptance --priority --tag --allow-duplicate? --operation-id --retry-last?", 0},
	"pr comments":       {"", 1},
	"issue import":      {"--project --repo --scope-kind --type --priority --acceptance --tag --allow-closed? --with-comments?", 1},
	"issue publish":     {"--require-evidence --diff-hash", 1},
	"issue create-form": {"--allow-duplicate?", 0},
	"issue get":         {"--full?", 1}, "issue list": {"--project --status --type --repo --worktree --assignee --external-key --tag --limit --offset --columns", 0},
	"issue waiting":   {"--project", 0},
	"issue ready":     {"--project --repo --tag --columns --full?", 0},
	"issue adopt":     {"--from-session --reason", 1},
	"issue claim":     {"--token-file --holder --actor --ttl --session-id --invocation-mode --operation-id --retry-last? --operator-override? --reason", 1},
	"issue heartbeat": {"--lease-token --lease-generation --ttl --operation-id", 1}, "issue release": {"--lease-token --lease-generation --expected-version --operation-id", 1},
	"issue handoff":          {"--lease-token --lease-generation --expected-version --note --reason --invocation-mode --operation-id", 1},
	"issue run":              {"--actor --ttl --close-resolution --branch --pr-url --commit-sha --note --invocation-mode --require-complete? --operator-control? --operator-override? --reason --publish?", 1},
	"issue edit":             {"--title --type --external-key --description --acceptance --priority --assignee --status --expected-version --force? --lease-token --lease-generation --release? --operation-id", 1},
	"issue update":           {"--title --type --external-key --description --acceptance --priority --assignee --status --expected-version --force? --lease-token --lease-generation --release? --operation-id", 1},
	"issue close":            {"--resolution --expected-version --lease-token --lease-generation --branch --pr-url --commit-sha --note --invocation-mode --operation-id --publish? --require-evidence --diff-hash", 1},
	"issue operator-close":   {"--resolution --expected-version --force? --reason --branch --pr-url --commit-sha --note", 1},
	"issue operator-reopen":  {"--expected-version --force? --reason", 1},
	"issue operator-release": {"--expected-version --force? --reason", 1},
	"issue cancel":           {"--note", 1},
	"issue link":             {"--artifact --path --repo --kind --relation", 1}, "issue unlink": {"--path --artifact --relation", 1},
	"issue dependency add":    {"--depends-on --kind --blocked-by --blocks", 1},
	"issue dependency remove": {"--depends-on --kind --blocked-by --blocks", 1},
	"issue correct":           {"--target-kind --target-id --reason --body --actor --invocation-mode --operation-id", 1},
	"issue note add":          {"--author --actor --body --invocation-mode", 1}, "issue note list": {"", 1},
	"issue tag add": {"--tag", 1}, "issue tag remove": {"--tag", 1}, "issue tag list": {"", 1},
	"issue events list": {"", 1},

	"issue operator-reset-attempts": {"--expected-version --force? --reason --operation-id", 1},
}

var requiredCommandFlags = map[string]string{
	"discussion create":      "--title --agents",
	"discussion post":        "--round",
	"discussion advance":     "--round --reason",
	"discussion close":       "--resolution",
	"hooks activity start":   "--kind --id",
	"hooks activity stop":    "--id",
	"hooks activity clear":   "--reason",
	"hooks handoff":          "--note",
	"hooks install":          "--agent",
	"hooks session-start":    "--agent",
	"project add":            "--key --name",
	"repo add":               "--project --logical-name --canonical-git-dir",
	"repo relocate":          "--repo --new-path",
	"worktree register":      "--repo --absolute-path",
	"worktree unregister":    "--worktree",
	"artifact-root add":      "--repo --root-path",
	"artifact register":      "--kind",
	"issue create":           "--project --scope-kind --title",
	"issue adopt":            "--reason",
	"issue heartbeat":        "--lease-token --lease-generation",
	"issue release":          "--lease-token --lease-generation",
	"issue handoff":          "--lease-token --lease-generation --note",
	"issue close":            "--resolution --lease-token --lease-generation",
	"issue operator-close":   "--resolution --reason",
	"issue operator-reopen":  "--reason",
	"issue operator-release": "--reason",
	"issue correct":          "--target-kind --target-id --reason --body",
	"issue note add":         "--body",
	"issue tag add":          "--tag",
	"issue tag remove":       "--tag",

	"issue operator-reset-attempts": "--reason",
}

// validateCommandArgs checks the whole route before main's revision probe or
// any command-specific parsing. No handler may silently ignore malformed input.
func validateCommandArgs(args []string) error {
	return validateCommandInputs(args, new(leaseFile))
}

func validateCommandInputs(args []string, lease *leaseFile) error {
	if len(args) == 0 {
		return argumentError("command is required")
	}
	path := []string{args[0]}
	switch args[0] {
	case "pr", "project", "repo", "worktree", "artifact-root", "artifact", "export", "daemon", "hooks", "control", "discussion":
		if len(args) < 2 {
			return argumentError(args[0] + " subcommand is required")
		}
		path = append(path, args[1])
		if args[0] == "hooks" && args[1] == "activity" {
			if len(args) < 3 {
				return argumentError("hooks activity subcommand is required")
			}
			if isHelpArg(args[2]) {
				return nil
			}
			path = append(path, args[2])
		}
	case "issue":
		if len(args) < 2 {
			return argumentError("issue subcommand is required")
		}
		if args[1] == "--help" || args[1] == "-h" || args[1] == "help" {
			return nil
		}
		path = append(path, args[1])
		if args[1] == "dependency" || args[1] == "note" || args[1] == "tag" || args[1] == "events" {
			if len(args) < 3 {
				return argumentError(strings.Join(path, " ") + " subcommand is required")
			}
			if args[2] == "--help" || args[2] == "-h" || args[2] == "help" {
				return nil
			}
			path = append(path, args[2])
		}
	case "dependency":
		if len(args) < 2 {
			return argumentError("dependency subcommand is required")
		}
		path = []string{"issue", "dependency", args[1]}
	case "ls":
		path = []string{"issue", "list"}
	case "show":
		path = []string{"issue", "get"}
	}
	key := strings.Join(path, " ")
	route, ok := commandRoutes[key]
	if !ok {
		if strings.HasPrefix(path[len(path)-1], "-") {
			return argumentError("unknown flag: " + path[len(path)-1])
		}
		return argumentError("unknown command: " + key)
	}
	start := len(path)
	if args[0] == "dependency" {
		start = 2
	}
	if args[0] == "ls" || args[0] == "show" {
		start = 1
	}
	rest := args[start:]
	if key == "protocol" && len(rest) > 0 {
		if len(rest) > 1 {
			return argumentError("choose a single protocol topic or --full")
		}
		if !strings.HasPrefix(rest[0], "-") {
			if _, ok := protocolTopics[rest[0]]; !ok {
				return argumentError("unknown protocol topic: " + rest[0])
			}
			return nil
		}
	}
	if (strings.HasPrefix(key, "issue ") || strings.HasPrefix(key, "discussion ") || key == "stats") && hasHelpFlag(rest) {
		return nil
	}
	if key == "issue run" {
		separator := -1
		for i, a := range rest {
			if a == "--" {
				separator = i
				break
			}
		}
		if separator < 0 || separator == len(rest)-1 {
			return argumentError("issue run requires -- <command>")
		}
		rest = rest[:separator]
	}
	if route.pos == 1 && key != "issue get" && (len(rest) == 0 || strings.HasPrefix(rest[0], "-")) {
		if key == "pr comments" {
			return argumentError("pr comments requires a GitHub pull request URL or owner/repo#n")
		}
		if key == "issue import" {
			return argumentError("issue import requires a GitHub issue URL or owner/repo#n before flags")
		}
		return argumentError(key + " requires an issue ID before flags")
	}
	allowed := make(map[string]bool)
	seen := make(map[string]bool)
	values := make(map[string]string)
	for _, flag := range strings.Fields(route.flags) {
		bare := strings.TrimSuffix(flag, "?")
		allowed[bare] = !strings.HasSuffix(flag, "?")
	}
	positionals := 0
	for i := 0; i < len(rest); i++ {
		a := rest[i]
		if !strings.HasPrefix(a, "-") {
			if strings.TrimSpace(a) == "" {
				return argumentError(key + " requires a nonempty positional argument")
			}
			positionals++
			continue
		}
		needsValue, ok := allowed[a]
		if !ok {
			return argumentError("unknown flag: " + a)
		}
		seen[a] = true
		if !needsValue {
			continue
		}
		if i+1 == len(rest) || strings.HasPrefix(rest[i+1], "--") || rest[i+1] == "-h" ||
			strings.TrimSpace(rest[i+1]) == "" {
			if key == "watch" && a == "--as" {
				return argumentError("--as requires a viewer name")
			}
			return argumentError(a + " requires a value")
		}
		v := rest[i+1]
		if err := validateFlagValue(key, a, v); err != nil {
			return err
		}
		values[a] = v
		i++
	}
	if route.pos >= 0 && positionals != route.pos {
		return argumentError(fmt.Sprintf("%s requires %d positional argument(s), got %d", key, route.pos, positionals))
	}
	if key == "artifact register" {
		if seen["--issue"] {
			if !core.ValidEvidenceKind(values["--kind"]) {
				return argumentError("invalid issue evidence --kind: " + values["--kind"])
			}
			if !seen["--file"] {
				return argumentError("artifact register --issue requires --file")
			}
			if seen["--repo"] || seen["--relative-path"] || seen["--worktree"] || seen["--artifact-root"] || seen["--title"] || seen["--external-key"] {
				return argumentError("issue evidence cannot mix repository artifact flags")
			}
		} else {
			if !core.ValidateArtifactKind(values["--kind"]) {
				return argumentError("invalid repository artifact --kind: " + values["--kind"])
			}
			for _, f := range []string{"--repo", "--relative-path"} {
				if !seen[f] {
					return argumentError("artifact register requires " + f)
				}
			}
			if seen["--file"] || seen["--commit"] || seen["--diff-hash"] {
				return argumentError("evidence flags require --issue")
			}
		}
	}
	if key == "artifact list" && seen["--repo"] && seen["--issue"] {
		return argumentError("choose --repo or --issue")
	}
	if key == "pr comments" {
		if _, err := github.ParsePullRef(rest[0]); err != nil {
			return argumentError(err.Error())
		}
	}
	if key == "issue import" {
		if _, err := github.ParseIssueRef(rest[0]); err != nil {
			return argumentError(err.Error())
		}
	}
	if key == "issue claim" && seen["--token-file"] {
		if err := checkTokenPath(values["--token-file"]); err != nil {
			return argumentError(err.Error())
		}
	}
	needsLease := strings.Contains(requiredCommandFlags[key], "--lease-token")
	update := key == "issue edit" || key == "issue update"
	if (needsLease || update) && !seen["--lease-token"] && usesLeaseFile() {
		generation, _ := strconv.ParseInt(values["--lease-generation"], 10, 64)
		file, err := readLeaseFile(rest[0], generation)
		if err != nil {
			return argumentError(err.Error())
		}
		*lease = file
		// Plaintext files use the live generation after lookup.
		seen["--lease-generation"] = true
	}
	if needsLease && !seen["--lease-token"] && !leaseTokenSourceAvailable() {
		// Resolve both credentials from the session after canonical issue lookup.
		seen["--lease-generation"] = true
	}
	var missing []string
	for _, flag := range strings.Fields(requiredCommandFlags[key]) {
		if seen[flag] || flag == "--lease-token" {
			continue
		}
		missing = append(missing, flag)
	}
	if len(missing) > 0 {
		return argumentError(key + " requires " + strings.Join(missing, ", "))
	}
	switch key {
	case "discussion create":
		if seen["--brief"] == seen["--brief-text"] {
			return argumentError(key + " requires exactly one of --brief or --brief-text")
		}
	case "discussion post", "discussion synthesize":
		if seen["--body"] == seen["--body-file"] {
			return argumentError(key + " requires exactly one of --body or --body-file")
		}
	case "discussion close":
		if values["--resolution"] == "cancelled" && !seen["--reason"] {
			return argumentError(key + " requires --reason for cancellation")
		}
	}
	if key == "issue link" || key == "issue unlink" {
		if !seen["--artifact"] && !seen["--path"] {
			return argumentError(key + " requires --artifact or --path")
		}
		if seen["--artifact"] && seen["--path"] {
			return argumentError(key + " accepts only one of --artifact or --path")
		}
	}
	if key == "issue dependency add" || key == "issue dependency remove" {
		forms := 0
		for _, flag := range []string{"--depends-on", "--blocked-by", "--blocks"} {
			if seen[flag] {
				forms++
			}
		}
		if forms != 1 {
			return argumentError(key + " requires exactly one dependency target")
		}
		if seen["--kind"] && (seen["--blocked-by"] || seen["--blocks"]) {
			return argumentError("--kind cannot be combined with --blocked-by or --blocks")
		}
	}
	if key == "issue claim" || key == "issue run" {
		if seen["--operator-override"] && strings.TrimSpace(values["--reason"]) == "" {
			return argumentError("--operator-override requires a non-empty --reason")
		}
		if seen["--reason"] && !seen["--operator-override"] {
			return argumentError("--reason requires --operator-override")
		}
	}
	if key == "issue claim" && seen["--retry-last"] && seen["--operation-id"] {
		return argumentError("--retry-last and --operation-id are mutually exclusive")
	}
	if key == "issue create" && seen["--retry-last"] && seen["--operation-id"] {
		return argumentError("--retry-last and --operation-id are mutually exclusive")
	}
	if (key == "issue edit" || key == "issue update") && seen["--lease-token"] && !seen["--lease-generation"] {
		return argumentError("--lease-generation is required with --lease-token")
	}
	if (key == "issue edit" || key == "issue update") && seen["--operation-id"] &&
		(!seen["--expected-version"] || values["--expected-version"] == "latest" || seen["--force"]) {
		return argumentError("--operation-id requires an explicit numeric --expected-version; latest/force cannot replay the original request")
	}
	return nil
}

func validateFlagValue(command, flag, value string) error {
	switch flag {
	case "--reason":
		if command == "issue handoff" {
			if _, err := core.NormalizeHandoffReason(value); err != nil {
				return argumentError(err.Error())
			}
		}
	case "--round", "--rounds":
		if flag == "--round" && command == "discussion read" && (value == "all" || value == "synthesis") {
			return nil
		}
		n, err := strconv.Atoi(value)
		if err != nil || n < 1 || n > 3 {
			return argumentError(flag + " requires a round from 1 to 3")
		}
	case "--max-note-bytes":
		n, err := strconv.Atoi(value)
		if err != nil || n < 256 || n > 32768 {
			return argumentError(flag + " requires a byte limit from 256 to 32768")
		}
	case "--target-kind":
		if value != core.CorrectionTargetNote && value != core.CorrectionTargetEvent {
			return argumentError("--target-kind must be note or event")
		}
	case "--operation-id":
		if err := core.ValidateOperationID(value); err != nil {
			return argumentError(err.Error())
		}
	case "--priority", "--ttl", "--lease-generation", "--limit", "--offset", "--expected-version":
		if flag == "--expected-version" {
			if value == "latest" {
				return nil
			}
			if command == "issue release" || command == "issue handoff" {
				return argumentError("--expected-version only accepts latest for " + command)
			}
		}
		n, err := strconv.Atoi(value)
		if err != nil || (flag != "--priority" && flag != "--offset" && flag != "--limit" && n <= 0) ||
			((flag == "--offset" || flag == "--limit") && n < 0) ||
			(flag == "--limit" && n > 1000) || (flag == "--offset" && n > 1000000) {
			return argumentError(flag + " requires a valid integer")
		}
	case "--invocation-mode":
		if !core.ValidInvocationMode(value) {
			return argumentError("invalid --invocation-mode: " + value)
		}
	case "--type":
		if command != "issue list" && strings.Contains(value, ",") {
			return argumentError("invalid --type: " + value)
		}
		for _, part := range strings.Split(value, ",") {
			if !core.ValidIssueType(strings.TrimSpace(part)) {
				return argumentError("invalid --type: " + value)
			}
		}
	case "--scope-kind":
		if value != "project" && value != "repository" && value != "worktree" {
			return argumentError("invalid --scope-kind: " + value)
		}
	case "--resolution", "--close-resolution":
		if value != "done" && value != "cancelled" {
			return argumentError("invalid " + flag + ": " + value)
		}
	case "--status":
		if command == "artifact register" {
			return nil
		} // free-form artifact metadata
		if command != "issue list" && strings.Contains(value, ",") {
			return argumentError("invalid --status: " + value)
		}
		for _, part := range strings.Split(value, ",") {
			part = strings.TrimSpace(part)
			if part != "open" && part != "in_progress" && part != "blocked" && part != "deferred" && part != "done" && part != "cancelled" {
				return argumentError("invalid --status: " + value)
			}
		}
	case "--kind":
		if strings.HasPrefix(command, "issue dependency ") {
			if command == "issue dependency remove" && value != "blocks" {
				return argumentError("invalid --kind: " + value)
			}
			if value != "blocks" && value != "parent" && value != "related" && value != "discovered-from" {
				return argumentError("invalid --kind: " + value)
			}
		} else if (command == "artifact register" || command == "artifact-root add" || command == "issue link") && !core.ValidateArtifactKind(value) && !(command == "artifact register" && core.ValidEvidenceKind(value)) {
			return argumentError("invalid --kind: " + value)
		}
	case "--columns":
		if _, err := parseIssueColumns(value); err != nil {
			return argumentError(err.Error())
		}
	}
	return nil
}
