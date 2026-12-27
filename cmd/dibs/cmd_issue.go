package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"

	"github.com/abevz/dibs/internal/client"
	"github.com/abevz/dibs/internal/config"
	"github.com/abevz/dibs/internal/core"
	"github.com/abevz/dibs/internal/lifecycle"
	"github.com/abevz/dibs/internal/untrusted"
)

// ─── Issue ───────────────────────────────────────────────────────────────────

const issueUsage = "Usage: dibs issue <create|create-form|import|publish|get|list|ready|waiting|claim|adopt|heartbeat|release|handoff|run|edit|update|close|operator-close|operator-reopen|operator-release|operator-reset-attempts|cancel|link|unlink|dependency|note|tag|events|correct>"

// hasHelpFlag reports whether args requests help before a -- separator.
// Arguments after the separator belong to a child command, not dibs.
func hasHelpFlag(args []string) bool {
	for _, a := range args {
		if a == "--" {
			break
		}
		if a == "--help" || a == "-help" || a == "-h" {
			return true
		}
	}
	return false
}

// lifecycleHint points an agent stuck on a partial or incorrect invocation
// of a claim/close/handoff-family command at the authoritative lifecycle
// contract, instead of leaving it to rediscover required flags one error at
// a time.
const lifecycleHint = "run: dibs protocol   (full issue lifecycle: ready -> claim -> heartbeat -> close/handoff)\nBy default, claim saves the lease in this session. Use dibs issue adopt after a session change. DIBS_LEASE_TOKEN or DIBS_LEASE_TOKEN_FILE overrides the session. DIBS_LEASE_TOKEN requires --lease-generation."

// usageErr builds a validation error that always shows the full usage line,
// not just the one missing or malformed flag, so a caller sees every
// requirement at once. detail is appended as an additional line when
// non-empty; fail() in main.go already prefixes the result with "error: ",
// so detail must not repeat that prefix.
func usageErr(usage, detail string) error {
	if detail == "" {
		return fmt.Errorf("%s", usage)
	}
	return fmt.Errorf("%s\n%s", usage, detail)
}

// resolveExpectedVersion fills version with the issue's current version when
// it is still the unset sentinel -1, which is the case when --expected-version
// is omitted, set to "latest", or --force is given. Resolution is a CLI
// convenience only: the request sent to the API always carries a concrete
// version number, so the server-side optimistic-concurrency check is
// unchanged. Each caller keeps its own post-resolution guard, preserving the
// per-command sentinel semantics (update: < 0, operator-*: <= 0).
func resolveExpectedVersion(ctx context.Context, c *client.Client, usage, issueID string, version *int) error {
	if *version != -1 {
		return nil
	}
	issue, _, err := c.GetIssue(ctx, issueID)
	if err != nil {
		return usageErr(usage, fmt.Sprintf("failed to fetch current issue version: %v", err))
	}
	*version = issue.Version
	return nil
}

func runIssue(ctx context.Context, c *client.Client, args []string) error {
	if len(args) < 1 {
		return usageErr(issueUsage, "")
	}
	if args[0] == "--help" || args[0] == "-h" || args[0] == "help" {
		fmt.Println(issueUsage)
		return nil
	}

	switch args[0] {
	case "create":
		return runIssueCreate(ctx, c, args[1:])
	case "create-form":
		return runIssueCreateForm(ctx, c, args[1:])
	case "import":
		return runIssueImport(ctx, c, args[1:])
	case "publish":
		return runIssuePublish(ctx, c, args[1:])
	case "get":
		return runIssueGet(ctx, c, args[1:])
	case "list":
		return runIssueList(ctx, c, args[1:])
	case "waiting":
		return runIssueWaiting(ctx, c, args[1:])
	case "ready":
		return runIssueReady(ctx, c, args[1:])
	case "adopt":
		return runIssueAdopt(ctx, c, args[1:])
	case "claim":
		return runIssueClaim(ctx, c, args[1:])
	case "heartbeat":
		return runIssueHeartbeat(ctx, c, args[1:])
	case "release":
		return runIssueRelease(ctx, c, args[1:])
	case "handoff":
		return runIssueHandoff(ctx, c, args[1:])
	case "run":
		return runIssueRun(ctx, c, args[1:])
	case "edit":
		return runIssueUpdate(ctx, c, args[1:])
	case "update":
		return runIssueUpdate(ctx, c, args[1:])
	case "close":
		return runIssueClose(ctx, c, args[1:])
	case "operator-close":
		return runIssueOperatorClose(ctx, c, args[1:])
	case "operator-reopen":
		return runIssueOperatorReopen(ctx, c, args[1:])
	case "operator-release":
		return runIssueOperatorRelease(ctx, c, args[1:])
	case "operator-reset-attempts":
		return runIssueOperatorResetAttempts(ctx, c, args[1:])
	case "cancel":
		return runIssueCancel(ctx, c, args[1:])
	case "link":
		return runIssueLink(ctx, c, args[1:])
	case "unlink":
		return runIssueUnlink(ctx, c, args[1:])
	case "dependency":
		return runIssueDependency(ctx, c, args[1:])
	case "correct":
		return runIssueCorrect(ctx, c, args[1:])
	case "note":
		return runIssueNote(ctx, c, args[1:])
	case "tag":
		return runIssueTag(ctx, c, args[1:])
	case "events":
		return runIssueEvents(ctx, c, args[1:])
	default:
		return usageErr(issueUsage, fmt.Sprintf("unknown issue subcommand: %s", args[0]))
	}
}

const issueCreateUsage = "Usage: dibs issue create --project <key> --scope-kind <project|repository|worktree> --title <title> [--type <task|bug|feature|epic|chore>] [--repo <repo>] [--worktree <worktree>] [--external-key <key>] [--description <desc>] [--acceptance <criteria>] [--priority <n>] [--tag <namespace/value>]... [--allow-duplicate] [--operation-id <id> | --retry-last]"

func runIssueCreate(ctx context.Context, c *client.Client, args []string) error {
	if hasHelpFlag(args) {
		fmt.Println(issueCreateUsage)
		return nil
	}
	if len(args) < 4 {
		return usageErr(issueCreateUsage, "")
	}

	var req core.CreateIssueRequest
	allowDuplicate := false
	retryLast := false
	for i := 0; i < len(args); i++ {
		switch args[i] {
		case "--allow-duplicate":
			allowDuplicate = true
		case "--retry-last":
			retryLast = true
		case "--operation-id":
			if i+1 < len(args) {
				req.OperationID = args[i+1]
				i++
			}
		case "--project":
			if i+1 < len(args) {
				req.Project = args[i+1]
				i++
			}
		case "--scope-kind":
			if i+1 < len(args) {
				req.ScopeKind = args[i+1]
				i++
			}
		case "--type":
			if i+1 < len(args) {
				req.IssueType = args[i+1]
				i++
			}
		case "--title":
			if i+1 < len(args) {
				req.Title = args[i+1]
				i++
			}
		case "--external-key":
			if i+1 < len(args) {
				req.ExternalKey = args[i+1]
				i++
			}
		case "--repo":
			if i+1 < len(args) {
				req.Repo = args[i+1]
				i++
			}
		case "--worktree":
			if i+1 < len(args) {
				req.Worktree = args[i+1]
				i++
			}
		case "--description":
			if i+1 < len(args) {
				req.Description = args[i+1]
				i++
			}
		case "--acceptance":
			if i+1 < len(args) {
				req.AcceptanceCriteria = args[i+1]
				i++
			}
		case "--priority":
			if i+1 < len(args) {
				fmt.Sscanf(args[i+1], "%d", &req.Priority)
				i++
			}
		case "--tag":
			if i+1 < len(args) {
				req.Tags = append(req.Tags, args[i+1])
				i++
			}
		}
	}

	actor, err := resolveActor("")
	if err != nil {
		return usageErr(issueCreateUsage, err.Error())
	}
	req.Actor = actor
	if retryLast && req.OperationID != "" {
		return usageErr(issueCreateUsage, "--retry-last and --operation-id are mutually exclusive")
	}
	if err := core.ValidateOperationID(req.OperationID); err != nil {
		return usageErr(issueCreateUsage, err.Error())
	}
	journalTarget := req.Project + "-" + core.OperationFingerprint(core.CreateFingerprintFields(req.Project, req))
	journalPath := ""
	if retryLast {
		journaled, path, err := readJournaledOperationID("create", journalTarget)
		if err != nil {
			return err
		}
		if journaled == "" {
			return fmt.Errorf("no journaled create operation for this request (expected %s)", path)
		}
		req.OperationID, journalPath = journaled, path
	}
	if req.OperationID == "" {
		req.OperationID = newOperationID()
	}
	previousOperationID := ""
	journaled := false
	if journalPath == "" {
		path, previous, err := journalOperationID("create", journalTarget, req.OperationID)
		if err != nil {
			return err
		}
		journalPath, previousOperationID, journaled = path, previous, true
	}

	// Duplicate title warning: flag open/in_progress issues with the same title
	// in the same project, unless --allow-duplicate is explicitly passed.
	if !allowDuplicate && req.Project != "" && req.Title != "" {
		existing, err := c.ListIssuesWithFilters(ctx, core.IssueListParams{
			Projects: []string{req.Project},
			Statuses: []string{"open", "in_progress"},
		})
		if err == nil {
			for _, iss := range existing {
				if iss.Title == req.Title {
					fmt.Fprintf(os.Stderr, "Warning: an %s issue with the same title already exists: %s (%s)\n", iss.Status, iss.ShortID, iss.ID)
					break
				}
			}
		}
	}

	issue, err := c.CreateIssue(ctx, req)
	if err != nil {
		if createFailureDefinitelyRejected(err) {
			if journaled {
				restoreJournaledOperationID(journalPath, previousOperationID)
			}
			fail(err)
		}
		guidance := fmt.Sprintf("create outcome is unconfirmed; journaled at: %s; retry safely: dibs issue create [same arguments] --retry-last", journalPath)
		var clientErr *client.ClientError
		if errors.As(err, &clientErr) {
			fail(&client.ClientError{Code: clientErr.Code, Message: clientErr.Message + "; " + guidance})
		}
		if jsonOutput {
			fail(fmt.Errorf("%s: %w", guidance, err))
		}
		fmt.Fprintln(os.Stderr, guidance)
		fail(err)
	}
	if jsonOutput {
		return json.NewEncoder(os.Stdout).Encode(issue)
	}
	printIssue(issue)
	return nil
}

// Only a documented create rejection proves that the transaction did not
// commit. A server internal_error can follow an uncertain Commit result.
func createFailureDefinitelyRejected(err error) bool {
	var clientErr *client.ClientError
	if !errors.As(err, &clientErr) {
		return false
	}
	switch clientErr.Code {
	case "validation_failed", "not_found", "idempotency_conflict", "short_id_taken":
		return true
	default:
		return false
	}
}

const issueGetUsage = "Usage: dibs issue get <issue-id-or-short-id> [--full]"

func runIssueGet(ctx context.Context, c *client.Client, args []string) error {
	if hasHelpFlag(args) {
		fmt.Println(issueGetUsage)
		return nil
	}
	if len(args) < 1 {
		return usageErr(issueGetUsage, "")
	}

	fullView := false
	issueID := ""

	for i := 0; i < len(args); i++ {
		if args[i] == "--full" {
			fullView = true
		} else if issueID == "" {
			issueID = args[i]
		}
	}

	if issueID == "" {
		return usageErr(issueGetUsage, "")
	}

	issue, lease, err := c.GetIssue(ctx, issueID)
	if err != nil {
		fail(err)
	}

	var events []core.Event
	var notes []core.Note
	var links []core.ArtifactRef

	if fullView {
		events, err = c.ListEvents(ctx, issueID)
		if err != nil {
			fail(err)
		}

		notes, err = c.ListNotes(ctx, issueID)
		if err != nil {
			fail(err)
		}

		links, err = c.ListIssueLinks(ctx, issueID)
		if err != nil {
			fail(err)
		}
	}

	if jsonOutput {
		resp := map[string]any{
			"issue": issue,
		}
		if fullView {
			resp["events"] = events
			resp["notes"] = notes
			resp["links"] = links
		}
		if lease != nil {
			resp["lease"] = lease
		}
		json.NewEncoder(os.Stdout).Encode(resp)
		return nil
	}

	if fullView {
		printIssueFull(issue, lease, events, notes, links)
		printRecoveryContext(nil, issue.Evidence)
	} else {
		printIssueDetailed(issue, lease)
		printRecoveryContext(issue.LastHandoff, issue.Evidence)
	}
	return nil
}

const issueListUsage = `Usage: dibs issue list [filters]
       dibs ls [filters]

Filters:
  --project <key[,key...]>       Project key(s); values are ORed
  --type <task|bug|feature|epic|chore[,..]>
                                  Issue type(s); values are ORed
  --status <status[,status...]>  Status value(s); values are ORed
  --repo <repo>                  Repository ID or logical name
  --worktree <worktree>          Worktree ID or path
  --assignee <actor>             Exact assignee
  --external-key <key>           Exact external key
  --tag <namespace/value[,..]>   Tag(s); an issue must carry every listed
                                  tag (AND), repeatable
  --limit <n> --offset <n>       Page size (max 1000) and zero-based offset
  --columns <key[,key...]>       Table columns to display, in order
                                  (default: id,short,status,type,title,
                                  assignee,claimed,blocked_by,deps,tags)
`

func runIssueList(ctx context.Context, c *client.Client, args []string) error {
	params, columns, help, err := parseIssueListArgs(args)
	if err != nil {
		return err
	}
	if help {
		fmt.Fprint(os.Stdout, issueListUsage)
		return nil
	}

	issues, err := c.ListIssuesWithFilters(ctx, params)
	if err != nil {
		fail(err)
	}
	if jsonOutput {
		json.NewEncoder(os.Stdout).Encode(issues)
		return nil
	}
	if len(issues) == 0 {
		fmt.Println("No issues found.")
		return nil
	}
	printIssuesTable(issues, columns)
	return nil
}

func parseIssueListArgs(args []string) (core.IssueListParams, []string, bool, error) {
	var params core.IssueListParams
	var columns []string
	for i := 0; i < len(args); i++ {
		flag := args[i]
		if flag == "--help" || flag == "-h" {
			return core.IssueListParams{}, nil, true, nil
		}
		switch flag {
		case "--project", "--status", "--type", "--repo", "--worktree", "--assignee", "--external-key", "--tag", "--limit", "--offset", "--columns":
		default:
			return core.IssueListParams{}, nil, false, fmt.Errorf("unknown flag: %s", flag)
		}

		value, err := issueListFlagValue(args, i, flag)
		if err != nil {
			return core.IssueListParams{}, nil, false, err
		}

		switch flag {
		case "--project":
			var values []string
			values, err = core.NormalizeIssueListValues([]string{value})
			params.Projects = append(params.Projects, values...)
		case "--status":
			var values []string
			values, err = core.NormalizeIssueListValues([]string{value})
			params.Statuses = append(params.Statuses, values...)
		case "--type":
			var values []string
			values, err = core.NormalizeIssueListValues([]string{value})
			params.IssueTypes = append(params.IssueTypes, values...)
		case "--repo":
			params.Repo = value
		case "--worktree":
			params.Worktree = value
		case "--assignee":
			params.Assignee = value
		case "--external-key":
			params.ExternalKey = value
		case "--tag":
			var values []string
			values, err = core.NormalizeIssueListValues([]string{value})
			params.Tags = append(params.Tags, values...)
		case "--limit", "--offset":
			n, parseErr := strconv.Atoi(value)
			if parseErr != nil || n < 0 || (flag == "--limit" && n > 1000) {
				return core.IssueListParams{}, nil, false, fmt.Errorf("%s requires an integer", flag)
			}
			if flag == "--limit" {
				params.Limit = n
			} else {
				params.Offset = n
			}
		case "--columns":
			columns, err = parseIssueColumns(value)
		}
		if err != nil {
			return core.IssueListParams{}, nil, false, fmt.Errorf("%s %w", flag, err)
		}
		i++
	}
	return params, columns, false, nil
}

func issueListFlagValue(args []string, index int, flag string) (string, error) {
	if index+1 >= len(args) || strings.HasPrefix(args[index+1], "--") {
		return "", fmt.Errorf("%s requires a value", flag)
	}
	return args[index+1], nil
}

type readyIssue struct {
	ID           string   `json:"id"`
	ShortID      string   `json:"short_id"`
	ProjectID    string   `json:"project_id"`
	ProjectKey   string   `json:"project_key"`
	Title        string   `json:"title"`
	Status       string   `json:"status"`
	IssueType    string   `json:"issue_type"`
	Priority     int      `json:"priority"`
	Version      int      `json:"version"`
	Tags         []string `json:"tags,omitempty"`
	ExternalKey  string   `json:"external_key,omitempty"`
	Assignee     string   `json:"assignee,omitempty"`
	RepositoryID string   `json:"repository_id,omitempty"`
	WorktreeID   string   `json:"worktree_id,omitempty"`
	Blocked      bool     `json:"blocked,omitempty"`
}

func compactReady(issues []core.Issue) []readyIssue {
	rows := make([]readyIssue, len(issues))
	for i, issue := range issues {
		// Short IDs are <canonical project key>-<sequence>. Keys may contain hyphens.
		key := ""
		if sep := strings.LastIndexByte(issue.ShortID, '-'); sep > 0 {
			key = issue.ShortID[:sep]
		}
		rows[i] = readyIssue{
			ID: issue.ID, ShortID: issue.ShortID, ProjectID: issue.ProjectID, ProjectKey: key,
			Title: issue.Title, Status: issue.Status, IssueType: issue.IssueType,
			Priority: issue.Priority, Version: issue.Version, Tags: issue.Tags,
			ExternalKey: issue.ExternalKey, Assignee: issue.Assignee, RepositoryID: issue.RepositoryID,
			WorktreeID: issue.WorktreeID, Blocked: issue.Blocked,
		}
	}
	return rows
}

const issueReadyUsage = "Usage: dibs issue ready [--project <key>] [--repo <repo>] [--tag <namespace/value[,..]>]... [--columns <key[,key...]>] [--json [--full]]"

func runIssueReady(ctx context.Context, c *client.Client, args []string) error {
	if hasHelpFlag(args) {
		fmt.Println(issueReadyUsage)
		return nil
	}
	full := false
	project := ""
	repo := ""
	var rawTags []string
	var columns []string
	for i := 0; i < len(args); i++ {
		if args[i] == "--full" {
			full = true
		} else if args[i] == "--project" && i+1 < len(args) {
			project = args[i+1]
			i++
		} else if args[i] == "--repo" && i+1 < len(args) {
			repo = args[i+1]
			i++
		} else if args[i] == "--tag" && i+1 < len(args) {
			rawTags = append(rawTags, args[i+1])
			i++
		} else if args[i] == "--columns" && i+1 < len(args) {
			var err error
			columns, err = parseIssueColumns(args[i+1])
			if err != nil {
				return err
			}
			i++
		}
	}
	tags, err := core.NormalizeIssueListValues(rawTags)
	if err != nil {
		return fmt.Errorf("--tag %w", err)
	}

	issues, err := c.ListReadyIssues(ctx, project, repo, tags)
	if err != nil {
		fail(err)
	}
	if jsonOutput {
		if full {
			return json.NewEncoder(os.Stdout).Encode(issues)
		}
		return json.NewEncoder(os.Stdout).Encode(compactReady(issues))
	}
	if len(issues) == 0 {
		fmt.Println("No ready issues found.")
		return nil
	}
	printIssuesTable(issues, columns)
	return nil
}

const issueClaimUsage = "Usage: dibs issue claim <issue-id> [--token-file <path>] [--holder <name>|--actor <name>] [--ttl <seconds>] [--session-id <id>] [--invocation-mode interactive|scheduled|unknown] [--operation-id <id>] [--retry-last] [--operator-override --reason <text>]\n" +
	"\n" +
	"  --operation-id  reuse an explicit idempotency key; an exact retry returns the\n" +
	"                  original claim outcome instead of claiming again\n" +
	"  --token-file    manual fallback; prefer dibs issue run. Save a new private lease file.\n" +
	"  --retry-last    retry the previous claim for this issue using its journaled\n" +
	"                  operation ID; use this when a claim's response was lost\n" + lifecycleHint

func claimOperatorToken(override bool, reason string) (string, error) {
	if override != (strings.TrimSpace(reason) != "") {
		return "", argumentError("--operator-override and a non-empty --reason are required together")
	}
	if !override {
		return "", nil
	}
	token := config.EnvOrDefault("DIBS_OPERATOR_TOKEN", "")
	if token == "" {
		return "", argumentError("DIBS_OPERATOR_TOKEN is required in the operator environment")
	}
	return token, nil
}

// Save the full manual request so a retry can distinguish interactive claims
// from older journals and issue run, even with identical invocation modes.
func journalManualClaim(target string, req core.ClaimRequest) (string, string, error) {
	dir, err := expandOperationJournalDir()
	if err != nil {
		return "", "", err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", "", err
	}
	path := claimRequestJournalPath(dir, target)
	previous, err := os.ReadFile(path)
	if err != nil && !os.IsNotExist(err) {
		return "", "", err
	}
	data, err := json.Marshal(req)
	if err != nil {
		return "", "", err
	}
	return path, strings.TrimSpace(string(previous)), writeJournalFile(path, string(data))
}

func runIssueClaim(ctx context.Context, c *client.Client, args []string) error {
	if hasHelpFlag(args) {
		fmt.Println(issueClaimUsage)
		return nil
	}
	if len(args) < 1 {
		return usageErr(issueClaimUsage, "")
	}

	issueID := args[0]
	tokenPath := ""
	holder := ""
	ttl := 3600
	sessionID := ""
	invocationMode := ""
	operationID := ""
	retryLast := false
	operatorOverride := false
	overrideReason := ""
	holderSet, ttlSet, sessionSet, modeSet := false, false, false, false

	for i := 1; i < len(args); i++ {
		switch args[i] {
		case "--token-file":
			if i+1 >= len(args) || strings.TrimSpace(args[i+1]) == "" {
				return usageErr(issueClaimUsage, "--token-file requires a path")
			}
			tokenPath = args[i+1]
			i++
		case "--holder", "--actor":
			if i+1 < len(args) {
				holder = args[i+1]
				holderSet = true
				i++
			}
		case "--ttl":
			if i+1 < len(args) {
				fmt.Sscanf(args[i+1], "%d", &ttl)
				ttlSet = true
				i++
			}
		case "--session-id":
			if i+1 < len(args) {
				sessionID = args[i+1]
				sessionSet = true
				i++
			}
		case "--invocation-mode":
			if i+1 < len(args) {
				invocationMode = args[i+1]
				modeSet = true
				i++
			}
		case "--operation-id":
			if i+1 < len(args) {
				operationID = args[i+1]
				i++
			}
		case "--operator-override":
			operatorOverride = true
		case "--reason":
			if i+1 < len(args) {
				overrideReason = args[i+1]
				i++
			}
		case "--retry-last":
			retryLast = true
		}
	}

	if invocationMode != "" {
		normalized, nerr := core.NormalizeInvocationMode(invocationMode)
		if nerr != nil {
			return usageErr(issueClaimUsage, nerr.Error())
		}
		invocationMode = normalized
	}
	if operatorOverride {
		if _, err := claimOperatorToken(operatorOverride, overrideReason); err != nil {
			return err
		}
	}
	var session *lifecycle.Session
	var original core.ClaimRequest
	if tokenPath == "" {
		var err error
		session, err = beginSession(ctx, c, issueID)
		if err != nil {
			return err
		}
		defer session.End()
		saved, err := session.ClaimRequest(retryLast, operationID)
		if err != nil {
			return err
		}
		if saved != nil {
			original = *saved
		}
	}
	// Explicit token files and supervised claims retain the legacy journal.
	journalPath := ""
	if original.OperationID == "" && (retryLast || operationID != "") {
		saved, path, err := readJournaledClaimOperation(issueID)
		if err != nil {
			return err
		}
		journalPath = path
		if retryLast && saved.OperationID == "" {
			return fmt.Errorf("no journaled claim operation for %s (expected %s)", issueID, path)
		}
		if saved.OperationID != "" && (retryLast || operationID == saved.OperationID) {
			if saved.Holder == "" {
				original.OperationID = saved.OperationID
			} else {
				data, err := os.ReadFile(path)
				if err != nil {
					return err
				}
				if json.Unmarshal(data, &original) != nil || original.OperationID != saved.OperationID {
					return fmt.Errorf("invalid or changed journaled claim for %s", issueID)
				}
			}
		}
	}
	replaySaved := original.OperationID != ""
	if replaySaved {
		operationID = original.OperationID
	}
	interactive := !replaySaved && invocationMode != core.InvocationModeScheduled
	var checkout string
	if replaySaved && original.Holder != "" {
		interactive = original.InteractiveClaim
		checkout = original.WorktreePath
		if holderSet && holder != original.Holder || ttlSet && ttl != original.TTLSeconds || sessionSet && sessionID != original.SessionID {
			return usageErr(issueClaimUsage, "claim flags differ from the journaled operation")
		}
		if modeSet {
			requested, _ := core.NormalizeInvocationMode(invocationMode)
			stored, _ := core.NormalizeInvocationMode(original.InvocationMode)
			if requested != stored {
				return usageErr(issueClaimUsage, "--invocation-mode differs from the journaled claim")
			}
		}
		if operatorOverride && (!original.OperatorOverride || overrideReason != original.OverrideReason) {
			return usageErr(issueClaimUsage, "override flags differ from the journaled claim")
		}
		operatorOverride, overrideReason = original.OperatorOverride, original.OverrideReason
		holder, ttl, sessionID, invocationMode = original.Holder, original.TTLSeconds, original.SessionID, original.InvocationMode
	} else {
		var err error
		holder, err = resolveActor(holder)
		if err != nil {
			return usageErr(issueClaimUsage, err.Error())
		}
		if !replaySaved && sessionID == "" {
			host, _ := os.Hostname()
			sessionID = manualClaimSessionID("", host, claimCallerPID())
		}
	}
	if operationID == "" {
		operationID = newOperationID()
	}
	token, err := claimOperatorToken(operatorOverride, overrideReason)
	if err != nil {
		return err
	}
	if interactive && !replaySaved {
		if cwd, err := os.Getwd(); err == nil {
			checkout, _ = controlCheckoutRoot(ctx, cwd)
		}
	}
	req := core.ClaimRequest{
		InteractiveClaim: interactive, WorktreePath: checkout,
		Holder: holder, TTLSeconds: ttl, SessionID: sessionID,
		InvocationMode: invocationMode, OperationID: operationID,
		OperatorOverride: operatorOverride, OverrideReason: overrideReason,
	}
	previousOperationID := ""
	journaled := false
	if session == nil && !replaySaved {
		path, previous, jerr := journalManualClaim(issueID, req)
		if jerr != nil {
			return fmt.Errorf("%s", jerr)
		}
		journalPath = path
		previousOperationID = previous
		journaled = true
	}

	if operatorOverride {
		c.SetOperatorToken(token)
		defer c.SetOperatorToken("")
	}
	var resp core.ClaimResponse
	if session != nil {
		resp, err = session.Claim(ctx, c, req)
		if err != nil {
			return err
		}
	} else {
		resp, err = c.ClaimIssueWithRequest(ctx, issueID, req)
		if err != nil {
			// A typed error means the daemon answered: the claim definitively did
			// not commit, so this operation ID is worthless and must not keep
			// displacing an earlier key whose outcome is still unknown.
			var clientErr *client.ClientError
			if errors.As(err, &clientErr) {
				if journaled {
					restoreJournaledOperationID(journalPath, previousOperationID)
				}
				fail(err)
			}

			// No answer arrived. This is the ambiguous case the operation ID
			// exists for: the claim may already have committed. Point at the
			// durable copy rather than letting the caller assume nothing happened.
			fmt.Fprintf(os.Stderr, "\nclaim outcome is unconfirmed; it may already have committed.\n")
			fmt.Fprintf(os.Stderr, "journaled at: %s\n", journalPath)
			fmt.Fprintf(os.Stderr, "retry safely: dibs issue claim %s --retry-last\n", issueID)
			fail(err)
		}
	}
	if resp.Warning != "" {
		fmt.Fprintln(os.Stderr, "WARNING:", resp.Warning)
	}
	if tokenPath != "" {
		// The daemon resolves aliases but returns neither ID. Bind to the exact
		// short ID or UUID the caller used so validation needs no lookup.
		file := leaseFile{Version: 1, IssueID: issueID, Token: resp.LeaseToken, Generation: resp.LeaseGeneration}
		if err := publishLeaseFile(tokenPath, file); err != nil {
			if replaySaved {
				return fmt.Errorf("cannot publish --token-file: %w; existing lease remains active; retry with dibs issue claim %s --retry-last --token-file <writable-path>", err, issueID)
			}
			cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
			defer cancel()
			req := core.ReleaseRequest{LeaseToken: resp.LeaseToken, LeaseGeneration: resp.LeaseGeneration}
			if c.ReleaseLeaseWithOperation(cleanup, issueID, req) != nil {
				return fmt.Errorf("cannot publish --token-file: %w; compensating release failed; ask the owner to check the lease and use dibs-op issue operator-release", err)
			}
			return fmt.Errorf("cannot publish --token-file: %w; compensating release succeeded", err)
		}
	}
	if jsonOutput {
		// Shadow the secret so the public response omits it entirely.
		return json.NewEncoder(os.Stdout).Encode(struct {
			core.ClaimResponse
			LeaseToken string `json:"lease_token,omitempty"`
		}{ClaimResponse: resp})
	}
	printRecoveryContext(resp.LastHandoff, resp.Evidence)
	fmt.Printf("Attempt ID:  %s\n", resp.AttemptID)
	fmt.Printf("Generation:  %d\n", resp.LeaseGeneration)
	fmt.Printf("Expires At:  %s\n", resp.ExpiresAt)
	fmt.Printf("Version:     %d\n", resp.Version)
	return nil
}

func runIssueAdopt(ctx context.Context, c *client.Client, args []string) error {
	if hasHelpFlag(args) || len(args) == 0 {
		help, _ := leafHelp([]string{"issue", "adopt"})
		fmt.Print(help)
		return nil
	}
	var from, reason string
	for i := 1; i+1 < len(args); i += 2 {
		switch args[i] {
		case "--from-session":
			from = args[i+1]
		case "--reason":
			reason = args[i+1]
		}
	}
	actor, err := resolveActor("")
	if err != nil {
		return err
	}
	session, err := beginSession(ctx, c, args[0])
	if err != nil {
		return err
	}
	defer session.End()
	from, err = session.Adopt(ctx, c, from, actor, reason)
	if err != nil {
		return err
	}
	if jsonOutput {
		return json.NewEncoder(os.Stdout).Encode(map[string]string{"from_session": from, "to_session": session.Store.SessionKey, "issue_id": session.Issue.ID})
	}
	fmt.Printf("Adopted %s from %s into %s.\n", session.Issue.ShortID, from, session.Store.SessionKey)
	return nil
}

func manualClaimSessionID(explicit, host string, pid int) string {
	if explicit != "" {
		return explicit
	}
	if len(host) == 0 || len(host) > 253 || pid <= 1 {
		return ""
	}
	for _, c := range host {
		if !((c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '.' || c == '-' || c == '_') {
			return ""
		}
	}
	return fmt.Sprintf("dibs-claim:v1:%s:%d", host, pid)
}

func claimCallerPID() int {
	if agent := getParentAgent(); agent != "" {
		if split := strings.LastIndexByte(agent, '-'); split >= 0 {
			if pid, err := strconv.Atoi(agent[split+1:]); err == nil && pid > 1 {
				return pid
			}
		}
	}
	// /proc is unavailable on macOS. The immediate parent is still a useful
	// diagnostic, though it may exit while the manual lease remains active.
	return os.Getppid()
}

const issueHeartbeatUsage = "Usage: dibs issue heartbeat <issue-id> [--lease-generation <generation>] [--ttl <seconds>] [--operation-id <id>] [--lease-token <token>]\n" + lifecycleHint

func runIssueHeartbeat(ctx context.Context, c *client.Client, args []string) error {
	if hasHelpFlag(args) {
		fmt.Println(issueHeartbeatUsage)
		return nil
	}
	if len(args) < 1 {
		return usageErr(issueHeartbeatUsage, "")
	}

	issueID := args[0]
	leaseToken := ""
	var leaseGeneration int64
	ttl := 3600
	operationID := ""

	for i := 1; i < len(args); i++ {
		switch args[i] {
		case "--lease-token":
			if i+1 < len(args) {
				leaseToken = args[i+1]
				i++
			}
		case "--lease-generation":
			if i+1 < len(args) {
				fmt.Sscanf(args[i+1], "%d", &leaseGeneration)
				i++
			}
		case "--ttl":
			if i+1 < len(args) {
				fmt.Sscanf(args[i+1], "%d", &ttl)
				i++
			}
		case "--operation-id":
			if i+1 < len(args) {
				operationID = args[i+1]
				i++
			}
		}
	}

	session, err := issueCredentials(ctx, c, issueID, "heartbeat", &leaseToken, &leaseGeneration)
	if err != nil {
		return fmt.Errorf("%s\n%w", issueHeartbeatUsage, err)
	}
	defer session.End()
	if leaseGeneration <= 0 {
		return usageErr(issueHeartbeatUsage, "--lease-generation is required")
	}

	result, err := c.HeartbeatLeaseStatus(ctx, issueID, core.HeartbeatRequest{LeaseToken: leaseToken, LeaseGeneration: leaseGeneration, TTLSeconds: ttl, OperationID: operationID})
	if err != nil {
		return err
	}
	if session != nil {
		expiry := result.ExpiresAt
		if operationID != "" {
			// A replay can return a historical deadline.
			_, live, err := c.GetIssue(ctx, session.Issue.ID)
			if err != nil {
				return err
			}
			if live == nil || live.AttemptID != session.Record.AttemptID {
				return errors.New("heartbeat replay no longer matches an active lease")
			}
			expiry = live.ExpiresAt
		}
		if err = session.Refresh(session.Issue.Version, expiry); err != nil {
			return err
		}
	}
	// An enrolled, ID-less manual heartbeat is necessarily fresh. An explicit
	// operation ID may be a historical replay, so leave the live cache alone.
	if operationID == "" && result.HeartbeatCount != nil {
		gate, err := localControlGate(c)
		if err != nil {
			return err
		}
		expiry, err := time.Parse(time.RFC3339, result.ExpiresAt)
		if err != nil {
			return fmt.Errorf("heartbeat returned an invalid lease deadline")
		}
		scope := core.ControlStatusRequest{IssueID: issueID, LeaseToken: leaseToken, LeaseGeneration: leaseGeneration}
		if err := gate.Heartbeat(ctx, scope, result, expiry); err != nil {
			return fmt.Errorf("heartbeat committed but could not persist control state: %w", err)
		}
	}
	if jsonOutput {
		json.NewEncoder(os.Stdout).Encode(result)
		return nil
	}
	fmt.Printf("Expires At: %s\n", result.ExpiresAt)
	if reason := core.ControlReason(result.Reason); result.Ref != nil && reason != "" && core.ControlSeverity(result.Control) > 0 {
		fmt.Printf("Control: %s (%s)\n", result.Control, reason)
	}
	return nil
}

const issueReleaseUsage = "Usage: dibs issue release <issue-id> [--lease-generation <generation>] [--expected-version latest] [--operation-id <id>] [--lease-token <token>]\n" + lifecycleHint

func runIssueRelease(ctx context.Context, c *client.Client, args []string) error {
	if hasHelpFlag(args) {
		fmt.Println(issueReleaseUsage)
		return nil
	}
	if len(args) < 1 {
		return usageErr(issueReleaseUsage, "")
	}

	issueID := args[0]
	leaseToken := ""
	var leaseGeneration int64
	operationID := ""

	for i := 1; i < len(args); i++ {
		switch args[i] {
		case "--lease-token":
			if i+1 < len(args) {
				leaseToken = args[i+1]
				i++
			}
		case "--lease-generation":
			if i+1 < len(args) {
				fmt.Sscanf(args[i+1], "%d", &leaseGeneration)
				i++
			}
		case "--expected-version":
			if i+1 >= len(args) || args[i+1] != "latest" {
				return usageErr(issueReleaseUsage, "--expected-version only accepts latest")
			}
			i++
		case "--operation-id":
			if i+1 < len(args) {
				operationID = args[i+1]
				i++
			}
		}
	}

	session, err := issueCredentials(ctx, c, issueID, "release", &leaseToken, &leaseGeneration)
	if err != nil {
		return fmt.Errorf("%s\n%w", issueReleaseUsage, err)
	}
	defer session.End()
	if leaseGeneration <= 0 {
		return usageErr(issueReleaseUsage, "--lease-generation is required")
	}

	req := core.ReleaseRequest{LeaseToken: leaseToken, LeaseGeneration: leaseGeneration, OperationID: operationID}
	if err = session.PrepareFinal(&req); err != nil {
		return err
	}
	if err = session.Finish(c.ReleaseLeaseWithOperation(ctx, issueID, req)); err != nil {
		return err
	}
	if jsonOutput {
		fmt.Println(`{"status":"ok"}`)
		return nil
	}
	fmt.Println("Lease released.")
	return nil
}

func runIssueWaiting(ctx context.Context, c *client.Client, args []string) error {
	const usage = "Usage: dibs issue waiting [--project <key>] [--json]"
	if hasHelpFlag(args) {
		fmt.Println(usage)
		return nil
	}
	project := ""
	if len(args) == 2 && args[0] == "--project" {
		project = args[1]
	} else if len(args) != 0 {
		return argumentError(usage)
	}
	issues, err := c.ListWaitingIssues(ctx, project)
	if err != nil {
		return err
	}
	if jsonOutput {
		return json.NewEncoder(os.Stdout).Encode(issues)
	}
	var out strings.Builder
	fmt.Fprintf(&out, "WAITING FOR OWNER (%d)", len(issues))
	for _, issue := range issues {
		fmt.Fprintf(&out, "\n%s  %q", issue.ShortID, issue.Title)
		if note := issue.LastHandoff; note != nil {
			fmt.Fprintf(&out, "\n  %s  %s  attempt %s (generation %d)\n  %q", note.CreatedAt, note.Reason, note.AttemptID, note.LeaseGeneration, note.Body)
			if git := note.GitContext; git != nil {
				fmt.Fprintf(&out, "\n  %q  %q  %q  dirty=%t", git.Worktree, git.Branch, git.Head, git.Dirty)
			}
		}
	}
	printCLIRead(out.String())
	return nil
}

// Capture is best effort. A slow or unavailable checkout must not prevent release.
func handoffGitContext(ctx context.Context) *core.HandoffGitContext {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	git := func(args ...string) (string, error) {
		cmd := exec.CommandContext(ctx, "git", args...)
		cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + os.Getenv("HOME"), "GIT_OPTIONAL_LOCKS=0"}
		out, err := cmd.Output()
		return strings.TrimSuffix(string(out), "\n"), err
	}
	root, err := git("rev-parse", "--show-toplevel")
	if err != nil || root == "" {
		return nil
	}
	branch, err := git("symbolic-ref", "--short", "-q", "HEAD")
	if err != nil {
		branch = "detached"
	}
	head, _ := git("rev-parse", "--short", "HEAD")
	status, err := git("-c", "core.fsmonitor=false", "status", "--porcelain")
	if err != nil {
		return nil
	}
	return &core.HandoffGitContext{Worktree: root, Branch: branch, Head: head, Dirty: status != ""}
}

const issueHandoffUsage = "Usage: dibs issue handoff <issue-id> [--lease-generation <generation>] --note \"HANDOFF: next steps\" [--reason progress|review|need_owner|blocked|failed] [--invocation-mode interactive|scheduled|unknown] [--expected-version latest] [--operation-id <id>] [--lease-token <token>]\n" + lifecycleHint

func runIssueHandoff(ctx context.Context, c *client.Client, args []string) error {
	if hasHelpFlag(args) {
		fmt.Println(issueHandoffUsage)
		return nil
	}
	if len(args) < 1 {
		return usageErr(issueHandoffUsage, "")
	}

	issueID := args[0]
	leaseToken := ""
	var leaseGeneration int64
	note := ""
	reason := core.HandoffProgress
	invocationMode := ""
	operationID := ""
	for i := 1; i < len(args); i++ {
		switch args[i] {
		case "--lease-generation":
			if i+1 < len(args) {
				fmt.Sscanf(args[i+1], "%d", &leaseGeneration)
				i++
			}
		case "--lease-token":
			if i+1 < len(args) {
				leaseToken = args[i+1]
				i++
			}
		case "--reason":
			if i+1 >= len(args) {
				return usageErr(issueHandoffUsage, "--reason requires a value")
			}
			i++
			reason = args[i]
		case "--note":
			if i+1 < len(args) {
				note = args[i+1]
				i++
			}
		case "--invocation-mode":
			if i+1 < len(args) {
				invocationMode = args[i+1]
				i++
			}
		case "--expected-version":
			if i+1 >= len(args) || args[i+1] != "latest" {
				return usageErr(issueHandoffUsage, "--expected-version only accepts latest")
			}
			i++
		case "--operation-id":
			if i+1 < len(args) {
				operationID = args[i+1]
				i++
			}
		default:
			return usageErr(issueHandoffUsage, fmt.Sprintf("unknown flag: %s", args[i]))
		}
	}
	session, err := issueCredentials(ctx, c, issueID, "handoff", &leaseToken, &leaseGeneration)
	if err != nil {
		return fmt.Errorf("%s\n%w", issueHandoffUsage, err)
	}
	defer session.End()
	if leaseGeneration <= 0 {
		return usageErr(issueHandoffUsage, "--lease-generation is required")
	}
	if err := core.ValidateHandoffRequest(core.HandoffRequest{Note: note, Reason: reason}); err != nil {
		return usageErr(issueHandoffUsage, err.Error())
	}

	if invocationMode != "" {
		normalized, nerr := core.NormalizeInvocationMode(invocationMode)
		if nerr != nil {
			return usageErr(issueHandoffUsage, nerr.Error())
		}
		invocationMode = normalized
	}

	req := core.HandoffRequest{Reason: reason, LeaseToken: leaseToken, LeaseGeneration: leaseGeneration, Note: note, InvocationMode: invocationMode, OperationID: operationID}
	if session != nil && session.Record.State == lifecycle.FinalizationPending {
		// A retry must match the saved request even if the checkout changed.
		var saved core.HandoffRequest
		if err := json.Unmarshal(session.Record.PendingRequest, &saved); err != nil {
			return errors.New("invalid pending handoff")
		}
		req.GitContext = saved.GitContext
		if saved.Reason == "" && reason == core.HandoffProgress {
			req.Reason = ""
		}
	} else {
		req.GitContext = handoffGitContext(ctx)
	}
	if err = session.PrepareFinal(&req); err != nil {
		return err
	}
	resp, err := c.HandoffLeaseWithOperation(ctx, issueID, req)
	if err = session.Finish(err); err != nil {
		return err
	}
	if jsonOutput {
		json.NewEncoder(os.Stdout).Encode(resp)
		return nil
	}
	printRecoveryContext(nil, resp.Evidence)
	fmt.Printf("Handoff note recorded: %s\nLease released.\n", resp.Note.ID)
	return nil
}

const issueUpdateUsage = "Usage: dibs issue update <issue-id> [--title ...] [--type <task|bug|feature|epic|chore>] [--external-key ...] [--description ...] [--acceptance ...] [--priority N] [--assignee ...] [--status ...] [--expected-version N|latest] [--force] [--lease-generation <generation>] [--release] [--operation-id <id>] [--lease-token <token>]\n  --operation-id requires a numeric --expected-version for exact replay\n  Agents never pass a lease token in argv; use issue run or DIBS_LEASE_TOKEN_FILE."

func runIssueUpdate(ctx context.Context, c *client.Client, args []string) error {
	if hasHelpFlag(args) {
		fmt.Println(issueUpdateUsage)
		return nil
	}
	if len(args) < 1 {
		return usageErr(issueUpdateUsage, "")
	}

	issueID := args[0]
	var req core.UpdateIssueRequest
	req.ExpectedVersion = -1

	for i := 1; i < len(args); i++ {
		switch args[i] {
		case "--title":
			if i+1 < len(args) {
				req.Title = args[i+1]
				i++
			}
		case "--type":
			if i+1 < len(args) {
				req.IssueType = args[i+1]
				i++
			}
		case "--external-key":
			if i+1 < len(args) {
				req.ExternalKey = args[i+1]
				i++
			}
		case "--description":
			if i+1 < len(args) {
				req.Description = args[i+1]
				i++
			}
		case "--acceptance":
			if i+1 < len(args) {
				req.AcceptanceCriteria = args[i+1]
				i++
			}
		case "--priority":
			if i+1 < len(args) {
				fmt.Sscanf(args[i+1], "%d", &req.Priority)
				i++
			}
		case "--assignee":
			if i+1 < len(args) {
				req.Assignee = args[i+1]
				i++
			}
		case "--status":
			if i+1 < len(args) {
				req.Status = args[i+1]
				i++
			}
		case "--expected-version":
			if i+1 < len(args) {
				if args[i+1] == "latest" {
					req.ExpectedVersion = -1
				} else {
					fmt.Sscanf(args[i+1], "%d", &req.ExpectedVersion)
				}
				i++
			}
		case "--lease-token":
			if i+1 < len(args) {
				req.LeaseToken = args[i+1]
				i++
			}
		// Paired with --lease-token: the daemon fences a leased issue on both
		// (afc-105). An unleased issue needs neither, so this stays optional
		// and is only required alongside a token.
		case "--lease-generation":
			if i+1 < len(args) {
				fmt.Sscanf(args[i+1], "%d", &req.LeaseGeneration)
				i++
			}
		case "--release":
			req.ReleaseLease = true
		case "--operation-id":
			if i+1 < len(args) {
				req.OperationID = args[i+1]
				i++
			}
		case "--force":
			req.ExpectedVersion = -1
		}
	}

	// An operation retry must send the original expected version, not resolve
	// the issue's later version after the first response was lost.
	if req.OperationID != "" && req.ExpectedVersion < 0 {
		return usageErr(issueUpdateUsage, "--operation-id requires an explicit numeric --expected-version")
	}
	actor, err := resolveActor("")
	if err != nil {
		return usageErr(issueUpdateUsage, err.Error())
	}
	req.Actor = actor
	session, err := issueCredentials(ctx, c, issueID, "update", &req.LeaseToken, &req.LeaseGeneration)
	if err != nil {
		return err
	}
	defer session.End()
	if session != nil && req.ExpectedVersion < 0 {
		req.ExpectedVersion, err = session.Version(0)
		if err != nil {
			return err
		}
	} else if err := resolveExpectedVersion(ctx, c, issueUpdateUsage, issueID, &req.ExpectedVersion); err != nil {
		return err
	}
	if req.LeaseToken != "" && req.LeaseGeneration <= 0 {
		return usageErr(issueUpdateUsage, "--lease-generation is required with --lease-token (from `issue claim`)")
	}
	issue, err := c.UpdateIssue(ctx, issueID, req)
	if err != nil {
		return err
	}
	if session != nil && (req.ReleaseLease || (req.LeaseToken == "" && session.Record.State == lifecycle.Active)) {
		err = session.Finish(nil)
	} else {
		err = session.Refresh(issue.Version, "")
		if err == nil && session != nil && req.LeaseToken != "" {
			renewUpdate(ctx, c, session, &issue)
		}
	}
	if err != nil {
		return err
	}
	if jsonOutput {
		json.NewEncoder(os.Stdout).Encode(issue)
		return nil
	}
	printIssue(issue)
	return nil
}

const issueCloseUsage = "Usage: dibs issue close <issue-id> --resolution done|cancelled [--expected-version N|latest] [--lease-generation <generation>] [--branch <name>] [--pr-url <url>] [--commit-sha <sha>] [--note \"what was done\"] [--invocation-mode interactive|scheduled|unknown] [--operation-id <id>] [--publish] [--lease-token <token>]\n" + lifecycleHint

func runIssueClose(ctx context.Context, c *client.Client, args []string) error {
	if hasHelpFlag(args) {
		fmt.Println(issueCloseUsage)
		return nil
	}
	if len(args) < 1 {
		return usageErr(issueCloseUsage, "")
	}

	issueID := args[0]
	var req core.CloseIssueRequest
	publish := false

	for i := 1; i < len(args); i++ {
		switch args[i] {
		case "--publish":
			publish = true
		case "--resolution":
			if i+1 < len(args) {
				req.Resolution = args[i+1]
				i++
			}
		case "--branch":
			if i+1 < len(args) {
				req.Branch = args[i+1]
				i++
			}
		case "--pr-url":
			if i+1 < len(args) {
				req.PRURL = args[i+1]
				i++
			}
		case "--require-evidence":
			if i+1 < len(args) {
				req.RequireEvidence = strings.Split(args[i+1], ",")
				i++
			}
		case "--diff-hash":
			if i+1 < len(args) {
				req.DiffHash = args[i+1]
				i++
			}
		case "--commit-sha":
			if i+1 < len(args) {
				req.CommitSHA = args[i+1]
				i++
			}
		case "--expected-version":
			if i+1 < len(args) {
				if args[i+1] == "latest" {
					req.ExpectedVersion = core.LatestIssueVersion
				} else if version, err := strconv.Atoi(args[i+1]); err == nil && version > 0 {
					req.ExpectedVersion = version
				}
				i++
			}
		case "--lease-token":
			if i+1 < len(args) {
				req.LeaseToken = args[i+1]
				i++
			}
		case "--lease-generation":
			if i+1 < len(args) {
				fmt.Sscanf(args[i+1], "%d", &req.LeaseGeneration)
				i++
			}
		case "--invocation-mode":
			if i+1 < len(args) {
				req.InvocationMode = args[i+1]
				i++
			}
		case "--public-summary":
			if i+1 < len(args) {
				req.PublicSummary = args[i+1]
				i++
			}
		case "--note":
			if i+1 < len(args) {
				req.Note = args[i+1]
				i++
			}
		case "--operation-id":
			if i+1 < len(args) {
				req.OperationID = args[i+1]
				i++
			}
		}
	}

	if req.Resolution == "" {
		return usageErr(issueCloseUsage, "--resolution is required (done or cancelled)")
	}
	session, err := issueCredentials(ctx, c, issueID, "close", &req.LeaseToken, &req.LeaseGeneration)
	if err != nil {
		return fmt.Errorf("%s\n%w", issueCloseUsage, err)
	}
	defer session.End()
	if req.LeaseGeneration <= 0 {
		return usageErr(issueCloseUsage, "--lease-generation is required (from `issue claim`)")
	}

	actor, err := resolveActor("")
	if err != nil {
		return usageErr(issueCloseUsage, err.Error())
	}
	req.Actor = actor
	if req.InvocationMode != "" {
		normalized, nerr := core.NormalizeInvocationMode(req.InvocationMode)
		if nerr != nil {
			return usageErr(issueCloseUsage, nerr.Error())
		}
		req.InvocationMode = normalized
	}

	if publish {
		if err := requireGitHubExternalKey(ctx, c, issueID); err != nil {
			return err
		}
	}
	if err := checkCompletionSafePoint(ctx, c, issueID, req.LeaseGeneration); err != nil {
		return err
	}
	if req.ExpectedVersion == 0 {
		if session != nil {
			req.ExpectedVersion, err = session.Version(0)
		} else {
			req.ExpectedVersion = -1
			err = resolveExpectedVersion(ctx, c, issueCloseUsage, issueID, &req.ExpectedVersion)
		}
		if err != nil {
			return err
		}
	}
	if err = session.PrepareFinal(&req); err != nil {
		return err
	}
	result, err := c.CloseIssue(ctx, issueID, req)
	if err = session.Finish(err); err != nil {
		return err
	}
	var publication *publishResult
	if publish {
		outcome := publishAfterCloseResult(ctx, c, issueID, req, result)
		publication = &outcome
	}
	if jsonOutput {
		var encodeErr error
		if publication != nil {
			encodeErr = json.NewEncoder(os.Stdout).Encode(struct {
				core.CloseIssueResult
				Publish *publishResult `json:"publish"`
			}{result, publication})
		} else {
			encodeErr = json.NewEncoder(os.Stdout).Encode(result)
		}
		if encodeErr != nil {
			return encodeErr
		}
		if publication != nil && !publication.OK {
			printPublishResult(*publication, issueID)
		}
		return nil
	}
	fmt.Println("Issue closed.")
	if result.Branch != "" {
		fmt.Printf("Branch:      %s\n", result.Branch)
	}
	if result.PRURL != "" {
		fmt.Printf("PR URL:      %s\n", result.PRURL)
	}
	if result.CommitSHA != "" {
		fmt.Printf("Commit SHA:  %s\n", result.CommitSHA)
	}
	if result.ExternalKey != "" {
		fmt.Printf("External:    %s\n", result.ExternalKey)
	}
	if publication != nil {
		printPublishResult(*publication, issueID)
	}
	return nil
}

const issueOperatorCloseUsage = "Usage: dibs issue operator-close <issue-id> --resolution done|cancelled [--expected-version N|latest] [--force] --reason \"why operator closure is needed\" [--branch \u003cname\u003e] [--pr-url \u003curl\u003e] [--commit-sha \u003csha\u003e] [--note \"what was done\"]\n" + lifecycleHint

func runIssueOperatorClose(ctx context.Context, c *client.Client, args []string) error {
	if hasHelpFlag(args) {
		fmt.Println(issueOperatorCloseUsage)
		return nil
	}
	if len(args) < 1 {
		return usageErr(issueOperatorCloseUsage, "")
	}

	issueID := args[0]
	req := core.OperatorCloseIssueRequest{ExpectedVersion: -1}
	for i := 1; i < len(args); i++ {
		switch args[i] {
		case "--resolution":
			if i+1 < len(args) {
				req.Resolution = args[i+1]
				i++
			}
		case "--branch":
			if i+1 < len(args) {
				req.Branch = args[i+1]
				i++
			}
		case "--pr-url":
			if i+1 < len(args) {
				req.PRURL = args[i+1]
				i++
			}
		case "--commit-sha":
			if i+1 < len(args) {
				req.CommitSHA = args[i+1]
				i++
			}
		case "--expected-version":
			if i+1 < len(args) {
				if args[i+1] == "latest" {
					req.ExpectedVersion = -1
				} else {
					fmt.Sscanf(args[i+1], "%d", &req.ExpectedVersion)
				}
				i++
			}
		case "--reason":
			if i+1 < len(args) {
				req.Reason = args[i+1]
				i++
			}
		case "--note":
			if i+1 < len(args) {
				req.Note = args[i+1]
				i++
			}
		case "--force":
			req.ExpectedVersion = -1
		default:
			return usageErr(issueOperatorCloseUsage, fmt.Sprintf("unknown flag: %s", args[i]))
		}
	}
	if req.Resolution == "" {
		return usageErr(issueOperatorCloseUsage, "--resolution is required (done or cancelled)")
	}
	// Auto-resolve the version when omitted, --expected-version latest, or --force.
	if err := resolveExpectedVersion(ctx, c, issueOperatorCloseUsage, issueID, &req.ExpectedVersion); err != nil {
		return err
	}
	if req.ExpectedVersion <= 0 {
		return usageErr(issueOperatorCloseUsage, "--expected-version is required")
	}
	if strings.TrimSpace(req.Reason) == "" {
		return usageErr(issueOperatorCloseUsage, "--reason is required")
	}
	actor, err := resolveActor("")
	if err != nil {
		return usageErr(issueOperatorCloseUsage, err.Error())
	}
	req.Actor = actor

	token := config.EnvOrDefault("DIBS_OPERATOR_TOKEN", "")
	if token == "" {
		return usageErr(issueOperatorCloseUsage, "DIBS_OPERATOR_TOKEN environment variable is required")
	}
	c.SetOperatorToken(token)

	result, err := c.OperatorCloseIssue(ctx, issueID, req)
	if err != nil {
		fail(err)
	}
	if jsonOutput {
		json.NewEncoder(os.Stdout).Encode(result)
		return nil
	}
	fmt.Println("Issue closed by operator.")
	if result.Branch != "" {
		fmt.Printf("Branch:      %s\n", result.Branch)
	}
	if result.PRURL != "" {
		fmt.Printf("PR URL:      %s\n", result.PRURL)
	}
	if result.CommitSHA != "" {
		fmt.Printf("Commit SHA:  %s\n", result.CommitSHA)
	}
	if result.ExternalKey != "" {
		fmt.Printf("External:    %s\n", result.ExternalKey)
	}
	return nil
}

const issueOperatorReopenUsage = "Usage: dibs issue operator-reopen <issue-id> [--expected-version N|latest] [--force] --reason \"why work is reopening\"\n" + lifecycleHint

func runIssueOperatorReopen(ctx context.Context, c *client.Client, args []string) error {
	if hasHelpFlag(args) {
		fmt.Println(issueOperatorReopenUsage)
		return nil
	}
	if len(args) < 1 {
		return usageErr(issueOperatorReopenUsage, "")
	}

	issueID := args[0]
	req := core.OperatorReopenIssueRequest{ExpectedVersion: -1}
	for i := 1; i < len(args); i++ {
		switch args[i] {
		case "--expected-version":
			if i+1 < len(args) {
				if args[i+1] == "latest" {
					req.ExpectedVersion = -1
				} else {
					fmt.Sscanf(args[i+1], "%d", &req.ExpectedVersion)
				}
				i++
			}
		case "--reason":
			if i+1 < len(args) {
				req.Reason = args[i+1]
				i++
			}
		case "--force":
			req.ExpectedVersion = -1
		default:
			return usageErr(issueOperatorReopenUsage, fmt.Sprintf("unknown flag: %s", args[i]))
		}
	}
	if strings.TrimSpace(req.Reason) == "" {
		return usageErr(issueOperatorReopenUsage, "--reason is required")
	}
	// Auto-resolve the version when omitted, --expected-version latest, or --force.
	if err := resolveExpectedVersion(ctx, c, issueOperatorReopenUsage, issueID, &req.ExpectedVersion); err != nil {
		return err
	}
	if req.ExpectedVersion <= 0 {
		return usageErr(issueOperatorReopenUsage, "--expected-version is required")
	}
	actor, err := resolveActor("")
	if err != nil {
		return usageErr(issueOperatorReopenUsage, err.Error())
	}
	req.Actor = actor

	token := config.EnvOrDefault("DIBS_OPERATOR_TOKEN", "")
	if token == "" {
		return usageErr(issueOperatorReopenUsage, "DIBS_OPERATOR_TOKEN environment variable is required")
	}
	c.SetOperatorToken(token)

	issue, err := c.OperatorReopenIssue(ctx, issueID, req)
	if err != nil {
		fail(err)
	}
	if jsonOutput {
		json.NewEncoder(os.Stdout).Encode(issue)
		return nil
	}
	fmt.Println("Issue reopened by operator.")
	return nil
}

const issueOperatorReleaseUsage = "Usage: dibs issue operator-release <issue-id> [--expected-version N|latest] [--force] --reason \"why the lease is being force-cleared\"\n" +
	"Recovers a stuck in_progress claim whose lease token was lost before its TTL expired: clears the lease and returns the issue to open, without closing it.\n" + lifecycleHint

func runIssueOperatorRelease(ctx context.Context, c *client.Client, args []string) error {
	if hasHelpFlag(args) {
		fmt.Println(issueOperatorReleaseUsage)
		return nil
	}
	if len(args) < 1 {
		return usageErr(issueOperatorReleaseUsage, "")
	}

	issueID := args[0]
	req := core.OperatorReleaseIssueRequest{ExpectedVersion: -1}
	for i := 1; i < len(args); i++ {
		switch args[i] {
		case "--expected-version":
			if i+1 < len(args) {
				if args[i+1] == "latest" {
					req.ExpectedVersion = -1
				} else {
					fmt.Sscanf(args[i+1], "%d", &req.ExpectedVersion)
				}
				i++
			}
		case "--reason":
			if i+1 < len(args) {
				req.Reason = args[i+1]
				i++
			}
		case "--force":
			req.ExpectedVersion = -1
		default:
			return usageErr(issueOperatorReleaseUsage, fmt.Sprintf("unknown flag: %s", args[i]))
		}
	}
	if strings.TrimSpace(req.Reason) == "" {
		return usageErr(issueOperatorReleaseUsage, "--reason is required")
	}
	// Auto-resolve the version when omitted, --expected-version latest, or --force.
	if err := resolveExpectedVersion(ctx, c, issueOperatorReleaseUsage, issueID, &req.ExpectedVersion); err != nil {
		return err
	}
	if req.ExpectedVersion <= 0 {
		return usageErr(issueOperatorReleaseUsage, "--expected-version is required")
	}
	actor, err := resolveActor("")
	if err != nil {
		return usageErr(issueOperatorReleaseUsage, err.Error())
	}
	req.Actor = actor

	token := config.EnvOrDefault("DIBS_OPERATOR_TOKEN", "")
	if token == "" {
		return usageErr(issueOperatorReleaseUsage, "DIBS_OPERATOR_TOKEN environment variable is required")
	}
	c.SetOperatorToken(token)

	issue, err := c.OperatorReleaseIssue(ctx, issueID, req)
	if err != nil {
		fail(err)
	}
	if jsonOutput {
		json.NewEncoder(os.Stdout).Encode(issue)
		return nil
	}
	fmt.Println("Issue lease force-released by operator; issue is open again.")
	return nil
}

const issueOperatorResetAttemptsUsage = "Usage: dibs issue operator-reset-attempts <issue-id> [--expected-version N|latest] [--force] --reason <text> [--operation-id <id>]"

func runIssueOperatorResetAttempts(ctx context.Context, c *client.Client, args []string) error {
	if hasHelpFlag(args) {
		fmt.Println(issueOperatorResetAttemptsUsage)
		return nil
	}
	if len(args) == 0 {
		return usageErr(issueOperatorResetAttemptsUsage, "")
	}

	issueID := args[0]
	req := core.OperatorResetAttemptsRequest{ExpectedVersion: core.LatestIssueVersion}
	for i := 1; i < len(args); i++ {
		flag := args[i]
		switch flag {
		case "--force":
			req.ExpectedVersion = core.LatestIssueVersion
		case "--expected-version", "--reason", "--operation-id":
			if i+1 == len(args) {
				return usageErr(issueOperatorResetAttemptsUsage, flag+" requires a value")
			}
			i++
			value := args[i]
			switch flag {
			case "--expected-version":
				if value == "latest" {
					req.ExpectedVersion = core.LatestIssueVersion
				} else {
					version, err := strconv.Atoi(value)
					if err != nil || version <= 0 {
						return usageErr(issueOperatorResetAttemptsUsage, "--expected-version must be a positive integer or latest")
					}
					req.ExpectedVersion = version
				}
			case "--reason":
				req.Reason = value
			case "--operation-id":
				req.OperationID = value
			}
		default:
			return usageErr(issueOperatorResetAttemptsUsage, "unknown flag: "+flag)
		}
	}
	if strings.TrimSpace(req.Reason) == "" {
		return usageErr(issueOperatorResetAttemptsUsage, "--reason is required")
	}
	if err := core.ValidateOperationID(req.OperationID); err != nil {
		return usageErr(issueOperatorResetAttemptsUsage, err.Error())
	}
	token := config.EnvOrDefault("DIBS_OPERATOR_TOKEN", "")
	if token == "" {
		return argumentError("DIBS_OPERATOR_TOKEN is required in the operator environment")
	}
	actor, err := resolveActor("")
	if err != nil {
		return usageErr(issueOperatorResetAttemptsUsage, err.Error())
	}
	req.Actor = actor

	c.SetOperatorToken(token)
	issue, err := c.OperatorResetAttempts(ctx, issueID, req)
	c.SetOperatorToken("")
	if err != nil {
		return err
	}
	if jsonOutput {
		return json.NewEncoder(os.Stdout).Encode(issue)
	}
	fmt.Printf("Reset automatic dispatch attempts for %s (status %s).\n", issue.ShortID, issue.Status)
	return nil
}

const issueCancelUsage = "Usage: dibs issue cancel <issue-id> [--note \"why cancelled\"]\n" + lifecycleHint

func runIssueCancel(ctx context.Context, c *client.Client, args []string) error {
	if hasHelpFlag(args) {
		fmt.Println(issueCancelUsage)
		return nil
	}
	if len(args) < 1 {
		return usageErr(issueCancelUsage, "")
	}

	issueID := args[0]
	req := core.OperatorCloseIssueRequest{
		Resolution:      "cancelled",
		ExpectedVersion: -1,
		Reason:          "operator cancellation",
	}
	for i := 1; i < len(args); i++ {
		switch args[i] {
		case "--note":
			if i+1 < len(args) {
				req.Note = args[i+1]
				i++
			}
		default:
			return usageErr(issueCancelUsage, fmt.Sprintf("unknown flag: %s", args[i]))
		}
	}

	// Auto-resolve version (always; cancel has no --expected-version flag).
	issue, _, err := c.GetIssue(ctx, issueID)
	if err != nil {
		return usageErr(issueCancelUsage, fmt.Sprintf("failed to fetch current issue version: %v", err))
	}
	req.ExpectedVersion = issue.Version
	if req.ExpectedVersion <= 0 {
		return usageErr(issueCancelUsage, "failed to resolve issue version")
	}

	act, err := resolveActor("")
	if err != nil {
		return usageErr(issueCancelUsage, err.Error())
	}
	req.Actor = act

	token := config.EnvOrDefault("DIBS_OPERATOR_TOKEN", "")
	if token == "" {
		return usageErr(issueCancelUsage, "DIBS_OPERATOR_TOKEN environment variable is required")
	}
	c.SetOperatorToken(token)

	result, err := c.OperatorCloseIssue(ctx, issueID, req)
	if err != nil {
		fail(err)
	}
	if jsonOutput {
		json.NewEncoder(os.Stdout).Encode(result)
		return nil
	}
	fmt.Println("Issue cancelled by operator.")
	if result.ExternalKey != "" {
		fmt.Printf("External:    %s\n", result.ExternalKey)
	}
	return nil
}

const issueLinkUsage = "Usage: dibs issue link <issue-id> [--artifact <id-or-path> | --path <relative-path>] [--repo <name>] [--kind spec] [--relation implements]"

func runIssueLink(ctx context.Context, c *client.Client, args []string) error {
	if hasHelpFlag(args) {
		fmt.Println(issueLinkUsage)
		return nil
	}
	if len(args) < 1 {
		return usageErr(issueLinkUsage, "")
	}

	issueID := args[0]
	var req core.LinkArtifactRequest
	var path, repo, kind string

	for i := 1; i < len(args); i++ {
		switch args[i] {
		case "--artifact":
			if i+1 < len(args) {
				req.Artifact = args[i+1]
				i++
			}
		case "--path":
			if i+1 < len(args) {
				path = args[i+1]
				i++
			}
		case "--repo":
			if i+1 < len(args) {
				repo = args[i+1]
				i++
			}
		case "--kind":
			if i+1 < len(args) {
				kind = args[i+1]
				i++
			}
		case "--relation":
			if i+1 < len(args) {
				req.Relation = args[i+1]
				i++
			}
		}
	}

	if req.Artifact == "" && path == "" {
		return usageErr(issueLinkUsage, "--artifact or --path is required")
	}
	if req.Artifact != "" && path != "" {
		return usageErr(issueLinkUsage, "cannot specify both --artifact and --path")
	}

	if path != "" {
		if repo == "" {
			issue, _, err := c.GetIssue(ctx, issueID)
			if err != nil {
				return fmt.Errorf("failed to get issue: %w", err)
			}
			if issue.RepositoryID == "" {
				return usageErr(issueLinkUsage, "issue is not repository-scoped, --repo is required with --path")
			}
			repo = issue.RepositoryID
		}
		if kind == "" {
			kind = "spec"
		}

		art, err := c.CreateArtifact(ctx, core.CreateArtifactRequest{
			Repo:         repo,
			RelativePath: path,
			Kind:         kind,
		})
		if err != nil {
			return fmt.Errorf("failed to upsert artifact: %w", err)
		}
		req.Artifact = art.ID
	}

	if err := c.LinkArtifact(ctx, issueID, req); err != nil {
		fail(err)
	}
	if jsonOutput {
		fmt.Println(`{"status":"ok"}`)
		return nil
	}
	fmt.Println("Artifact linked.")
	return nil
}

const issueUnlinkUsage = "Usage: dibs issue unlink <issue-id> (--path <relative-path> | --artifact <id-or-path>) [--relation implements]"

func runIssueUnlink(ctx context.Context, c *client.Client, args []string) error {
	if hasHelpFlag(args) {
		fmt.Println(issueUnlinkUsage)
		return nil
	}
	if len(args) < 1 {
		return usageErr(issueUnlinkUsage, "")
	}

	issueID := args[0]
	var req core.UnlinkArtifactRequest

	flagValue := func(i int) (string, error) {
		if i+1 >= len(args) || strings.HasPrefix(args[i+1], "--") {
			return "", usageErr(issueUnlinkUsage, fmt.Sprintf("%s requires a value", args[i]))
		}
		return args[i+1], nil
	}

	for i := 1; i < len(args); i++ {
		switch args[i] {
		case "--path", "--artifact":
			value, err := flagValue(i)
			if err != nil {
				return err
			}
			req.Artifact = value
			i++
		case "--relation":
			value, err := flagValue(i)
			if err != nil {
				return err
			}
			req.Relation = value
			i++
		}
	}

	if req.Artifact == "" {
		return usageErr(issueUnlinkUsage, "--path or --artifact is required")
	}

	act, err := resolveActor("")
	if err != nil {
		return err
	}
	req.Actor = act

	if err := c.UnlinkArtifact(ctx, issueID, req); err != nil {
		fail(err)
	}
	if jsonOutput {
		fmt.Println(`{"status":"ok"}`)
		return nil
	}
	fmt.Println("Artifact unlinked.")
	return nil
}

const issueDependencyUsage = "Usage: dibs issue dependency <add|remove> <issue-id> --depends-on <other-issue> [--kind blocks|parent|related|discovered-from]"

func runIssueDependency(ctx context.Context, c *client.Client, args []string) error {
	if len(args) < 1 {
		return usageErr(issueDependencyUsage, "")
	}
	if args[0] == "--help" || args[0] == "-h" || args[0] == "help" {
		fmt.Println(issueDependencyUsage)
		return nil
	}

	switch args[0] {
	case "add":
		return runIssueDependencyAdd(ctx, c, args[1:])
	case "remove":
		return runIssueDependencyRemove(ctx, c, args[1:])
	default:
		return usageErr(issueDependencyUsage, fmt.Sprintf("unknown dependency subcommand: %s", args[0]))
	}
}

const dependencyAddUsage = "Usage: dibs issue dependency add <issue-id> (--blocked-by <id> | --blocks <id> | --depends-on <id> [--kind blocks|parent|related|discovered-from])"

// dependencyEdge is the resolved, direction-unambiguous form of a dependency
// command: the issue that owns the stored edge, the issue it depends on, the
// kind, and a human-readable confirmation.
type dependencyEdge struct {
	target    string
	dependsOn string
	kind      string
	message   string
}

// resolveDependencyEdge maps the directional flags of `dependency add` onto the
// single stored edge shape (owner depends_on target, kind). Exactly one of
// --blocked-by, --blocks, or --depends-on must be given, so an author never has
// to reason about which side the word "blocks" refers to.
func resolveDependencyEdge(issueID string, args []string) (dependencyEdge, error) {
	var dependsOn, kind, blockedBy, blocks string
	for i := 0; i < len(args); i++ {
		switch args[i] {
		case "--depends-on":
			if i+1 < len(args) {
				dependsOn = args[i+1]
				i++
			}
		case "--kind":
			if i+1 < len(args) {
				kind = args[i+1]
				i++
			}
		case "--blocked-by":
			if i+1 < len(args) {
				blockedBy = args[i+1]
				i++
			}
		case "--blocks":
			if i+1 < len(args) {
				blocks = args[i+1]
				i++
			}
		}
	}

	forms := 0
	for _, v := range []string{dependsOn, blockedBy, blocks} {
		if v != "" {
			forms++
		}
	}
	if forms == 0 {
		return dependencyEdge{}, fmt.Errorf("one of --blocked-by, --blocks, or --depends-on is required")
	}
	if forms > 1 {
		return dependencyEdge{}, fmt.Errorf("--blocked-by, --blocks, and --depends-on are mutually exclusive")
	}
	if (blockedBy != "" || blocks != "") && kind != "" {
		return dependencyEdge{}, fmt.Errorf("--kind cannot be combined with --blocked-by or --blocks (both mean kind=blocks)")
	}

	edge := dependencyEdge{target: issueID}
	switch {
	case blockedBy != "":
		edge.dependsOn, edge.kind = blockedBy, "blocks"
		edge.message = fmt.Sprintf("%s is now blocked by %s", issueID, blockedBy)
	case blocks != "":
		edge.target, edge.dependsOn, edge.kind = blocks, issueID, "blocks"
		edge.message = fmt.Sprintf("%s is now blocked by %s", blocks, issueID)
	default: // --depends-on
		edge.dependsOn, edge.kind = dependsOn, kind
		switch kind {
		case "blocks":
			edge.message = fmt.Sprintf("%s is now blocked by %s", issueID, dependsOn)
		case "":
			edge.message = fmt.Sprintf("%s now depends on %s", issueID, dependsOn)
		default:
			edge.message = fmt.Sprintf("%s now has a %s dependency on %s", issueID, kind, dependsOn)
		}
	}
	return edge, nil
}

func runIssueDependencyAdd(ctx context.Context, c *client.Client, args []string) error {
	if hasHelpFlag(args) {
		fmt.Println(dependencyAddUsage)
		return nil
	}
	if len(args) < 1 {
		return usageErr(dependencyAddUsage, "")
	}

	edge, err := resolveDependencyEdge(args[0], args[1:])
	if err != nil {
		return usageErr(dependencyAddUsage, err.Error())
	}
	act, err := resolveActor("")
	if err != nil {
		return usageErr(dependencyAddUsage, err.Error())
	}
	if err := c.AddDependency(ctx, edge.target, core.AddDependencyRequest{
		DependsOn: edge.dependsOn,
		Kind:      edge.kind,
		Actor:     act,
	}); err != nil {
		fail(err)
	}
	if jsonOutput {
		fmt.Println(`{"status":"ok"}`)
		return nil
	}
	fmt.Println("Dependency added.")
	fmt.Println(edge.message)
	return nil
}

const dependencyRemoveUsage = "Usage: dibs issue dependency remove <issue-id> (--blocked-by <id> | --blocks <id> | --depends-on <id> [--kind blocks])"

func runIssueDependencyRemove(ctx context.Context, c *client.Client, args []string) error {
	if hasHelpFlag(args) {
		fmt.Println(dependencyRemoveUsage)
		return nil
	}
	if len(args) < 1 {
		return usageErr(dependencyRemoveUsage, "")
	}

	issueID := args[0]
	var dependsOn, blockedBy, blocks string
	kind := "blocks"
	kindSet := false

	for i := 1; i < len(args); i++ {
		switch args[i] {
		case "--depends-on":
			if i+1 < len(args) {
				dependsOn = args[i+1]
				i++
			}
		case "--kind":
			if i+1 < len(args) {
				kind = args[i+1]
				kindSet = true
				i++
			}
		case "--blocked-by":
			if i+1 < len(args) {
				blockedBy = args[i+1]
				i++
			}
		case "--blocks":
			if i+1 < len(args) {
				blocks = args[i+1]
				i++
			}
		}
	}

	forms := 0
	for _, v := range []string{dependsOn, blockedBy, blocks} {
		if v != "" {
			forms++
		}
	}
	if forms == 0 {
		return usageErr(dependencyRemoveUsage, "one of --blocked-by, --blocks, or --depends-on is required")
	}
	if forms > 1 {
		return usageErr(dependencyRemoveUsage, "--blocked-by, --blocks, and --depends-on are mutually exclusive")
	}
	if (blockedBy != "" || blocks != "") && kindSet {
		return usageErr(dependencyRemoveUsage, "--kind cannot be combined with --blocked-by or --blocks (both mean kind=blocks)")
	}

	// Mirror the add direction so removal targets the same stored edge.
	target := issueID
	switch {
	case blockedBy != "":
		dependsOn, kind = blockedBy, "blocks"
	case blocks != "":
		target, dependsOn, kind = blocks, issueID, "blocks"
	}

	act, err := resolveActor("")
	if err != nil {
		return usageErr(dependencyRemoveUsage, err.Error())
	}

	if err := c.RemoveDependency(ctx, target, core.RemoveDependencyRequest{
		DependsOn: dependsOn,
		Kind:      kind,
		Actor:     act,
	}); err != nil {
		fail(err)
	}
	if jsonOutput {
		fmt.Println(`{"status":"ok"}`)
		return nil
	}
	fmt.Println("Dependency removed.")
	return nil
}

// ─── Issue Note ─────────────────────────────────────────────────────────────

const issueNoteUsage = "Usage: dibs issue note <add|list> <issue-id> [--author <name> --body <text>]"

func runIssueNote(ctx context.Context, c *client.Client, args []string) error {
	if len(args) < 1 {
		return usageErr(issueNoteUsage, "")
	}
	if args[0] == "--help" || args[0] == "-h" || args[0] == "help" {
		fmt.Println(issueNoteUsage)
		return nil
	}

	switch args[0] {
	case "add":
		return runIssueNoteAdd(ctx, c, args[1:])
	case "list":
		return runIssueNoteList(ctx, c, args[1:])
	default:
		return usageErr(issueNoteUsage, fmt.Sprintf("unknown note subcommand: %s", args[0]))
	}
}

const issueNoteAddUsage = "Usage: dibs issue note add <issue-id> [--author <name>|--actor <name>] --body <text> [--invocation-mode interactive|scheduled|unknown]"

func runIssueNoteAdd(ctx context.Context, c *client.Client, args []string) error {
	if hasHelpFlag(args) {
		fmt.Println(issueNoteAddUsage)
		return nil
	}
	if len(args) < 1 {
		return usageErr(issueNoteAddUsage, "")
	}

	issueID := args[0]
	author := ""
	body := ""
	invocationMode := ""

	for i := 1; i < len(args); i++ {
		switch args[i] {
		case "--author", "--actor":
			if i+1 < len(args) {
				author = args[i+1]
				i++
			}
		case "--body":
			if i+1 < len(args) {
				body = args[i+1]
				i++
			}
		case "--invocation-mode":
			if i+1 < len(args) {
				invocationMode = args[i+1]
				i++
			}
		}
	}

	var err error
	author, err = resolveActor(author)
	if err != nil {
		return usageErr(issueNoteAddUsage, err.Error())
	}
	if body == "" {
		return usageErr(issueNoteAddUsage, "--body is required")
	}

	if invocationMode != "" {
		normalized, nerr := core.NormalizeInvocationMode(invocationMode)
		if nerr != nil {
			return usageErr(issueNoteAddUsage, nerr.Error())
		}
		invocationMode = normalized
	}

	note, err := c.CreateNoteWithMode(ctx, issueID, author, body, invocationMode)
	if err != nil {
		fail(err)
	}
	renewActivity(ctx, c, note.IssueID, 0)
	if jsonOutput {
		json.NewEncoder(os.Stdout).Encode(note)
		return nil
	}
	var text strings.Builder
	fmt.Fprintf(&text, "Issue ID:   %s\n", note.IssueID)
	writeIssueNotes(&text, []core.Note{note})
	fmt.Println(untrusted.Wrap(text.String()))
	return nil
}

const issueNoteListUsage = "Usage: dibs issue note list <issue-id>"

func runIssueNoteList(ctx context.Context, c *client.Client, args []string) error {
	if hasHelpFlag(args) {
		fmt.Println(issueNoteListUsage)
		return nil
	}
	if len(args) < 1 {
		return usageErr(issueNoteListUsage, "")
	}

	issueID := args[0]

	notes, err := c.ListNotes(ctx, issueID)
	if err != nil {
		fail(err)
	}
	if jsonOutput {
		json.NewEncoder(os.Stdout).Encode(notes)
		return nil
	}
	if len(notes) == 0 {
		fmt.Println("No notes found.")
		return nil
	}
	var text strings.Builder
	writeIssueNotes(&text, notes)
	printCLIRead(text.String())
	return nil
}

func writeIssueNotes(out *strings.Builder, notes []core.Note) {
	for i, n := range notes {
		if i > 0 {
			out.WriteByte('\n')
		}
		fmt.Fprintf(out, "Note ID:    %s%s\nAuthor:     %s\nBody:       %s\nCreated At: %s\n", n.ID, supersededMarker(n.Superseded), n.Author, n.Body, n.CreatedAt)
		writeSupersedingCorrections(out, n.SupersededBy)
	}
}

// ─── Issue Tags ────────────────────────────────────────────────────────────

const issueTagUsage = "Usage: dibs issue tag <add|remove|list>"

func runIssueTag(ctx context.Context, c *client.Client, args []string) error {
	if len(args) < 1 {
		return usageErr(issueTagUsage, "")
	}
	if args[0] == "--help" || args[0] == "-h" || args[0] == "help" {
		fmt.Println(issueTagUsage)
		return nil
	}

	switch args[0] {
	case "add":
		return runIssueTagAdd(ctx, c, args[1:])
	case "remove":
		return runIssueTagRemove(ctx, c, args[1:])
	case "list":
		return runIssueTagList(ctx, c, args[1:])
	default:
		return usageErr(issueTagUsage, fmt.Sprintf("unknown tag subcommand: %s", args[0]))
	}
}

const issueTagAddUsage = "Usage: dibs issue tag add <issue-id> --tag <namespace/value>"

func runIssueTagAdd(ctx context.Context, c *client.Client, args []string) error {
	if hasHelpFlag(args) {
		fmt.Println(issueTagAddUsage)
		return nil
	}
	if len(args) < 1 {
		return usageErr(issueTagAddUsage, "")
	}

	issueID := args[0]
	tag := ""
	for i := 1; i < len(args); i++ {
		if args[i] == "--tag" && i+1 < len(args) {
			tag = args[i+1]
			i++
		}
	}
	if tag == "" {
		return usageErr(issueTagAddUsage, "--tag is required")
	}

	actor, err := resolveActor("")
	if err != nil {
		return usageErr(issueTagAddUsage, err.Error())
	}

	if err := c.AddTag(ctx, issueID, core.AddTagRequest{Tag: tag, Actor: actor}); err != nil {
		fail(err)
	}
	if jsonOutput {
		fmt.Println(`{"status":"ok"}`)
		return nil
	}
	fmt.Printf("Tag added: %s\n", tag)
	return nil
}

const issueTagRemoveUsage = "Usage: dibs issue tag remove <issue-id> --tag <namespace/value>"

func runIssueTagRemove(ctx context.Context, c *client.Client, args []string) error {
	if hasHelpFlag(args) {
		fmt.Println(issueTagRemoveUsage)
		return nil
	}
	if len(args) < 1 {
		return usageErr(issueTagRemoveUsage, "")
	}

	issueID := args[0]
	tag := ""
	for i := 1; i < len(args); i++ {
		if args[i] == "--tag" && i+1 < len(args) {
			tag = args[i+1]
			i++
		}
	}
	if tag == "" {
		return usageErr(issueTagRemoveUsage, "--tag is required")
	}

	actor, err := resolveActor("")
	if err != nil {
		return usageErr(issueTagRemoveUsage, err.Error())
	}

	if err := c.RemoveTag(ctx, issueID, tag, actor); err != nil {
		fail(err)
	}
	if jsonOutput {
		fmt.Println(`{"status":"ok"}`)
		return nil
	}
	fmt.Printf("Tag removed: %s\n", tag)
	return nil
}

const issueTagListUsage = "Usage: dibs issue tag list <issue-id>"

func runIssueTagList(ctx context.Context, c *client.Client, args []string) error {
	if hasHelpFlag(args) {
		fmt.Println(issueTagListUsage)
		return nil
	}
	if len(args) < 1 {
		return usageErr(issueTagListUsage, "")
	}

	issueID := args[0]
	issue, _, err := c.GetIssue(ctx, issueID)
	if err != nil {
		fail(err)
	}
	if jsonOutput {
		json.NewEncoder(os.Stdout).Encode(issue.Tags)
		return nil
	}
	if len(issue.Tags) == 0 {
		fmt.Println("No tags.")
		return nil
	}
	for _, tag := range issue.Tags {
		fmt.Println(tag)
	}
	return nil
}

// ─── Issue Events ──────────────────────────────────────────────────────────

const issueEventsUsage = "Usage: dibs issue events list <issue-id>"

func runIssueEvents(ctx context.Context, c *client.Client, args []string) error {
	if len(args) < 1 {
		return usageErr(issueEventsUsage, "")
	}
	if args[0] == "--help" || args[0] == "-h" || args[0] == "help" {
		fmt.Println(issueEventsUsage)
		return nil
	}

	switch args[0] {
	case "list":
		return runIssueEventsList(ctx, c, args[1:])
	default:
		return usageErr(issueEventsUsage, fmt.Sprintf("unknown events subcommand: %s", args[0]))
	}
}

func runIssueEventsList(ctx context.Context, c *client.Client, args []string) error {
	if hasHelpFlag(args) {
		fmt.Println(issueEventsUsage)
		return nil
	}
	if len(args) < 1 {
		return usageErr(issueEventsUsage, "")
	}

	issueID := args[0]

	events, err := c.ListEvents(ctx, issueID)
	if err != nil {
		fail(err)
	}
	if jsonOutput {
		json.NewEncoder(os.Stdout).Encode(events)
		return nil
	}
	if len(events) == 0 {
		fmt.Println("No events found.")
		return nil
	}
	var text strings.Builder
	for _, e := range events {
		fmt.Fprintf(&text, "Event ID:    %s%s\nActor:       %s\nType:        %s\nPayload:     %s\nCreated At:  %s\n",
			e.ID, supersededMarker(e.Superseded), e.Actor, e.EventType, e.PayloadJSON, e.CreatedAt)
		writeSupersedingCorrections(&text, e.SupersededBy)
		text.WriteByte('\n')
	}
	printCLIRead(text.String())
	return nil
}
