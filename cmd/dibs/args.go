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

// validateCommandArgs checks the whole route before main's revision probe or
// any command-specific parsing. No handler may silently ignore malformed input.
func validateCommandArgs(args []string) error {
	return validateCommandInputs(matchCommand(args), new(leaseFile))
}

func validateCommandInputs(route commandMatch, lease *leaseFile) error {
	key, rest := route.key, route.rest
	if route.group {
		if len(rest) == 0 {
			return argumentError(key + " subcommand is required")
		}
		if route.usage != "" && (rest[0] == "--help" || rest[0] == "-h" || rest[0] == "help") {
			return nil
		}
		if strings.HasPrefix(rest[0], "-") {
			return argumentError("unknown flag: " + rest[0])
		}
		return argumentError("unknown command: " + key + " " + rest[0])
	}
	if route.run == nil {
		if key == "" {
			return argumentError("command is required")
		}
		if strings.HasPrefix(key, "-") {
			return argumentError("unknown flag: " + key)
		}
		return argumentError("unknown command: " + key)
	}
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
	expected := 0
	if route.argument.value != "" {
		expected = 1
	}
	if expected == 1 && key != "issue get" && (len(rest) == 0 || strings.HasPrefix(rest[0], "-")) {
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
	for _, flag := range route.flags {
		allowed[flag.name] = flag.value != ""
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
	if positionals != expected {
		return argumentError(fmt.Sprintf("%s requires %d positional argument(s), got %d", key, expected, positionals))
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
	needsLease := route.needsLease()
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
	for _, flag := range route.flags {
		if !flag.required || seen[flag.name] || flag.name == "--lease-token" {
			continue
		}
		missing = append(missing, flag.name)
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
