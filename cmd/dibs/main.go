package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/abevz/dibs/internal/build"
	"github.com/abevz/dibs/internal/client"
	"github.com/abevz/dibs/internal/config"
	"github.com/abevz/dibs/internal/core"
	"github.com/abevz/dibs/internal/firstuse"
	"github.com/abevz/dibs/internal/ghsync"
	"github.com/abevz/dibs/internal/github"
)

// App owns a single invocation. Command handlers share its configuration
// and streams, including when a command invokes another handler.
type App struct {
	cfg            config.Config
	args           []string
	stdin          *os.File
	stdout, stderr io.Writer
	jsonOutput     bool
	defaultActor   string
}

func newApp() *App {
	return &App{
		cfg: config.Default(), defaultActor: config.EnvOrDefault("DIBS_ACTOR", ""),
		stdin: os.Stdin, stdout: os.Stdout, stderr: os.Stderr,
	}
}

func main() {
	app := newApp()
	if code := app.run(os.Args[1:]); code != 0 {
		os.Exit(code)
	}
	app.printUpdateNotice()
}

// exitStatus preserves a status already explained to the user.
type exitStatus int

func (code exitStatus) Error() string { return fmt.Sprintf("exit status %d", code) }

func (app *App) run(args []string) int {
	app.args = args
	cfg := app.cfg
	for _, arg := range args {
		if arg == "--" {
			break
		}
		if arg == "--json" {
			app.jsonOutput = true
		}
	}
	var filtered []string
	for i := 0; i < len(args); i++ {
		// Everything after issue run's separator belongs to the child process.
		if args[i] == "--" {
			filtered = append(filtered, args[i:]...)
			break
		}
		switch args[i] {
		case "--json":
			app.jsonOutput = true
		case "--actor":
			if i+1 >= len(args) || strings.TrimSpace(args[i+1]) == "" || strings.HasPrefix(args[i+1], "--") {
				return app.fail(argumentError("--actor requires a value"))
			}
			app.defaultActor = args[i+1]
			i++
		default:
			filtered = append(filtered, args[i])
		}
	}

	if len(filtered) < 1 {
		printUsage(app.stdout)
		return 0
	}
	if isHelpArg(filtered[0]) {
		printUsage(app.stdout)
		return 0
	}
	if filtered[0] == "--version" {
		if len(filtered) != 1 {
			return app.fail(argumentError("--version takes no arguments"))
		}
		app.printVersion()
		return 0
	}
	if app.printGroupHelp(filtered) {
		return 0
	}
	if app.printLocalHelp(filtered) {
		return 0
	}
	var lease leaseFile
	if err := validateCommandInputs(filtered, &lease); err != nil {
		if filtered[0] == "projects" {
			return app.fail(argumentError(err.Error() + "\nDid you mean: " + helpPath(filtered) + "?"))
		}
		if help, ok := leafHelp(filtered); ok {
			return app.fail(argumentError(err.Error() + "\nUse: " + helpPath(filtered) + " for flags.\n" + help))
		}
		return app.fail(argumentError(err.Error() + "\nUse: " + helpPath(filtered) + " for available commands and flags."))
	}

	c := client.New(cfg.SocketPath)
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if lease.Token != "" {
		ctx = context.WithValue(ctx, leaseFileKey{}, lease)
	}
	var err error
	var h core.Health
	checkRevision := shouldCheckDaemonRevision(filtered)
	if commandNeedsDaemon(filtered) {
		h, err = firstuse.EnsureDaemon(ctx, cfg, firstuse.FindDaemon())
		if err != nil {
			return app.fail(err)
		}
	} else if checkRevision {
		// Commands that skip autostart only need a best-effort revision check.
		h, _ = c.Health(ctx)
	}
	if checkRevision && h.Revision != "" && h.Revision != "unknown" && build.Revision != "unknown" && h.Revision != build.Revision {
		fmt.Fprintf(app.stderr, "dibs revision %s != daemon revision %s; restart dibsd\n", shortRev(build.Revision), shortRev(h.Revision))
	}

	var exitCode int
	switch filtered[0] {
	case "update":
		exitCode, err = app.runUpdate(ctx, cfg, filtered[1:])
	case "health":
		err = app.runHealth(ctx, c)
	case "doctor":
		err = app.runDoctor(ctx, c, cfg, filtered[1:])
	case "protocol":
		err = app.runProtocol(filtered[1:])
	case "init":
		err = app.runInitSetup(ctx, c, cfg, filtered[1:])
	case "daemon":
		if filtered[1] == "start" {
			_, err = firstuse.EnsureDaemon(ctx, cfg, firstuse.FindDaemon())
		} else {
			err = firstuse.StopDaemon(ctx, cfg)
		}
	case "project":
		err = app.runProject(ctx, c, filtered[1:])
	case "repo":
		err = app.runRepo(ctx, c, filtered[1:])
	case "worktree":
		err = app.runWorktree(ctx, c, filtered[1:])
	case "artifact-root":
		err = app.runArtifactRoot(ctx, c, filtered[1:])
	case "artifact":
		err = app.runArtifact(ctx, c, filtered[1:])
	case "export":
		err = app.runExport(ctx, c, filtered[1:])
	case "stats":
		err = app.runStats(ctx, c, filtered[1:])
	case "watch":
		err = app.runWatch(ctx, c, filtered[1:])
	case "hooks":
		err = app.runHooks(ctx, c, filtered[1:])
	case "control":
		exitCode, err = app.runControl(ctx, c, filtered[1:])
	case "discussion":
		err = app.runDiscussion(ctx, c, filtered[1:])
	case "pr":
		err = app.runPRComments(ctx, github.CLI{}, filtered[2])
	case "issue":
		err = app.runIssue(ctx, c, filtered[1:])
	case "dependency":
		err = app.runDependency(ctx, c, filtered[1:])
	case "ls":
		err = app.runLs(ctx, c, filtered[1:])
	case "show":
		err = app.runShow(ctx, c, filtered[1:])
	case "version":
		app.printVersion()
	default:
		printUsage(app.stderr)
		return 1
	}
	if err != nil {
		return app.fail(err)
	}
	return exitCode
}

func commandNeedsDaemon(args []string) bool {
	switch args[0] {
	case "pr", "version", "protocol", "health", "doctor", "daemon", "init", "watch", "update", "control":
		return false
	case "hooks":
		return len(args) > 1 && args[1] == "session-start"
	default:
		return true
	}
}

func shouldCheckDaemonRevision(args []string) bool {
	if len(args) > 1 && args[0] == "hooks" && args[1] != "session-start" {
		return false
	}
	if len(args) == 0 || args[0] == "pr" || args[0] == "init" || args[0] == "protocol" || args[0] == "version" || args[0] == "watch" || args[0] == "update" || args[0] == "control" {
		return false
	}
	for _, arg := range args {
		if arg == "--help" || arg == "-h" {
			return false
		}
	}
	return true
}

func shortRev(rev string) string {
	if len(rev) > 12 {
		return rev[:12]
	}
	return rev
}

func printUsage(w io.Writer) {
	fmt.Fprint(w, `Usage: dibs [--json] [--actor <name>] <command>

Global flags:
  --json                Output in JSON format (default: human-readable)
  --actor <name>        Set the acting identity (default: DIBS_ACTOR env)

`)
	fmt.Fprint(w, rootHelp())
}

// ─── Helpers ──────────────────────────────────────────────────────────────────

func (app *App) fail(err error) int {
	var code exitStatus
	if errors.As(err, &code) {
		return int(code)
	}
	var reported *reportedError
	if errors.As(err, &reported) {
		return 1
	}
	var argErr *cliArgumentError
	if errors.As(err, &argErr) {
		if app.jsonOutput {
			json.NewEncoder(app.stderr).Encode(core.APIErrorResponse{Error: core.NewAPIError(core.ErrValidationFailed, argErr.Error())})
		} else {
			fmt.Fprintf(app.stderr, "error: %v\n", argErr)
		}
		return 1
	}
	var keyErr *ghsync.ExternalKeyError
	if errors.As(err, &keyErr) {
		if app.jsonOutput {
			json.NewEncoder(app.stderr).Encode(core.APIErrorResponse{Error: core.NewAPIError(core.ErrValidationFailed, keyErr.Message)})
		} else {
			fmt.Fprintf(app.stderr, "error: %s\n", keyErr.Message)
		}
		return 1
	}
	var clientErr *client.ClientError
	if errors.As(err, &clientErr) {
		if app.jsonOutput {
			resp := core.APIErrorResponse{Error: core.APIError{Code: clientErr.Code, Message: clientErr.Message, Details: clientErr.Details}}
			json.NewEncoder(app.stderr).Encode(resp)
		} else {
			fmt.Fprintf(app.stderr, "error: %v\n", clientErr)
		}
		return mapExitCode(clientErr.Code)
	}
	var githubErr *github.Error
	if errors.As(err, &githubErr) {
		if app.jsonOutput {
			json.NewEncoder(app.stderr).Encode(core.APIErrorResponse{Error: core.NewAPIError(githubErr.Code, githubErr.Message())})
		} else {
			fmt.Fprintf(app.stderr, "error: %v\n", githubErr)
		}
		return 1
	}
	// Транспортная/не-API ошибка
	if app.jsonOutput {
		json.NewEncoder(app.stderr).Encode(core.APIErrorResponse{
			Error: core.NewAPIError("internal_error", err.Error()),
		})
	} else {
		fmt.Fprintf(app.stderr, "error: %v\n", err)
	}
	return 1
}

func mapExitCode(code string) int {
	switch code {
	case core.ErrNotFound:
		return 5
	case core.ErrLeaseHeld:
		return 3
	case core.ErrLeaseExpired, core.ErrControlStopped:
		return 4
	case core.ErrConflict:
		return 2
	case core.ErrIssueNotReady, core.ErrControlRestricted, core.ErrAttemptCapReached:
		return 7
	case core.ErrDependencyCycle:
		return 6
	default:
		return 1
	}
}

func mapExitCodeErr(err error) int {
	if err == nil {
		return 0
	}
	var clientErr *client.ClientError
	if errors.As(err, &clientErr) {
		return mapExitCode(clientErr.Code)
	}
	return 1
}

func (app *App) resolveActor(flagVal string) (string, error) {
	if flagVal != "" {
		return flagVal, nil
	}
	if app.defaultActor != "" {
		return app.defaultActor, nil
	}
	if agent := getParentAgent(); agent != "" {
		return agent, nil
	}
	if sysUser := os.Getenv("USER"); sysUser != "" {
		return sysUser, nil
	}
	return "", fmt.Errorf("actor is required: set --actor flag or DIBS_ACTOR environment variable")
}

func getParentAgent() string {
	return findParentProcess(func(name string) bool {
		switch name {
		case "bash", "sh", "zsh", "tmux", "tmux: server", "su", "sudo", "sshd", "systemd", "init":
			return false
		default:
			return true
		}
	})
}

func findParentProcess(matches func(string) bool) string {
	pid := os.Getppid()
	for pid > 1 {
		statPath := fmt.Sprintf("/proc/%d/stat", pid)
		data, err := os.ReadFile(statPath)
		if err != nil {
			break
		}
		s := string(data)
		idx1 := strings.IndexByte(s, '(')
		idx2 := strings.LastIndexByte(s, ')')
		if idx1 != -1 && idx2 != -1 && idx2 > idx1 {
			comm := s[idx1+1 : idx2]
			if matches(comm) {
				return fmt.Sprintf("%s-%d", comm, pid)
			}
			parts := strings.Split(s[idx2+2:], " ")
			if len(parts) >= 2 {
				ppid, _ := strconv.Atoi(parts[1])
				if ppid == 0 || ppid == pid {
					break
				}
				pid = ppid
				continue
			}
		}
		break
	}
	return ""
}

// ─── Health ──────────────────────────────────────────────────────────────────

func (app *App) runHealth(ctx context.Context, c *client.Client) error {
	health, err := c.Health(ctx)
	if err != nil {
		return err
	}
	if app.jsonOutput {
		json.NewEncoder(app.stdout).Encode(health)
		return nil
	}
	fmt.Fprintf(app.stdout, "Name:       %s\n", health.Name)
	fmt.Fprintf(app.stdout, "Status:     %s\n", health.Status)
	fmt.Fprintf(app.stdout, "Version:    %s\n", health.Version)
	fmt.Fprintf(app.stdout, "Revision:   %s\n", health.Revision)
	fmt.Fprintf(app.stdout, "DBPath:     %s\n", health.DBPath)
	fmt.Fprintf(app.stdout, "SocketPath: %s\n", health.SocketPath)
	fmt.Fprintf(app.stdout, "Time:       %s\n", health.Time.UTC().Format(time.RFC3339))
	return nil
}

// runLs is a top-level shortcut for `dibs issue list`.
func (app *App) runLs(ctx context.Context, c *client.Client, args []string) error {
	return app.runIssueList(ctx, c, args)
}

// runShow is a top-level shortcut for `dibs issue get`.
func (app *App) runShow(ctx context.Context, c *client.Client, args []string) error {
	if len(args) < 1 {
		return fmt.Errorf("Usage: dibs show <issue-id-or-short-id> [--full]")
	}
	return app.runIssueGet(ctx, c, args)
}

// runDependency is a top-level shortcut for `dibs issue dependency`. It keeps
// a misplaced `dibs dependency ...` invocation inside the issue dependency
// namespace, so usage errors name the canonical `dibs issue dependency` path
// instead of falling through to the generic global usage block.
func (app *App) runDependency(ctx context.Context, c *client.Client, args []string) error {
	return app.runIssueDependency(ctx, c, args)
}

// printVersion works without a daemon so bug reports can identify the binary.
func (app *App) printVersion() {
	if app.jsonOutput {
		_ = json.NewEncoder(app.stdout).Encode(struct {
			Version  string `json:"version"`
			Revision string `json:"revision"`
		}{Version: build.Version, Revision: build.Revision})
		return
	}
	fmt.Fprintf(app.stdout, "dibs %s (%s)\n", build.Version, build.ShortRevision())
}

func (app *App) printIssue(i core.Issue) {
	fmt.Fprintf(app.stdout, "ID:           %s\n", i.ID)
	fmt.Fprintf(app.stdout, "Short ID:     %s\n", i.ShortID)
	fmt.Fprintf(app.stdout, "Project ID:   %s\n", i.ProjectID)
	if i.RepositoryID != "" {
		fmt.Fprintf(app.stdout, "Repository ID:%s\n", i.RepositoryID)
	}
	if i.WorktreeID != "" {
		fmt.Fprintf(app.stdout, "Worktree ID:  %s\n", i.WorktreeID)
	}
	fmt.Fprintf(app.stdout, "Scope:        %s\n", i.ScopeKind)
	fmt.Fprintf(app.stdout, "Type:         %s\n", i.IssueType)
	fmt.Fprintf(app.stdout, "Title:        %s\n", i.Title)
	if i.ExternalKey != "" {
		fmt.Fprintf(app.stdout, "External Key: %s\n", i.ExternalKey)
	}
	if i.Description != "" {
		fmt.Fprintf(app.stdout, "Description:  %s\n", i.Description)
	}
	if i.AcceptanceCriteria != "" {
		fmt.Fprintf(app.stdout, "Acceptance:   %s\n", i.AcceptanceCriteria)
	}
	fmt.Fprintf(app.stdout, "Status:       %s\n", i.Status)
	fmt.Fprintf(app.stdout, "Priority:     %d\n", i.Priority)
	if i.Assignee != "" {
		fmt.Fprintf(app.stdout, "Assignee:     %s\n", i.Assignee)
	}
	if i.Holder != "" {
		fmt.Fprintf(app.stdout, "Holder:       %s\n", i.Holder)
	}
	fmt.Fprintf(app.stdout, "Version:      %d\n", i.Version)
	if i.ClaimedAt != "" {
		fmt.Fprintf(app.stdout, "Claimed At:   %s\n", i.ClaimedAt)
	}
	if i.ClosedAt != "" {
		fmt.Fprintf(app.stdout, "Closed At:    %s\n", i.ClosedAt)
	}
	fmt.Fprintf(app.stdout, "Created:      %s\n", i.CreatedAt)
	fmt.Fprintf(app.stdout, "Updated:      %s\n\n", i.UpdatedAt)
}

// ─── Issue Display Helpers ───────────────────────────────────────────────────

// statusSymbol returns a Unicode symbol representing the issue status.
func statusSymbol(status string) string {
	switch status {
	case "open":
		return "○"
	case "in_progress":
		return "●"
	case "done":
		return "✓"
	case "cancelled":
		return "✗"
	case "blocked":
		return "⊘"
	case "deferred":
		return "◌"
	default:
		return "?"
	}
}

// truncate shortens a string to n characters, adding "..." if truncated.
func truncate(s string, n int) string {
	runes := []rune(s)
	if len(runes) <= n {
		return s
	}
	return string(runes[:n-3]) + "..."
}

// printIssueDetailed displays a single issue with basic details.
func (app *App) printIssueDetailed(i core.Issue, l *core.IssueLease) {
	fmt.Fprintf(app.stdout, "ID:         %s\n", i.ID)
	fmt.Fprintf(app.stdout, "Short ID:   %s\n", i.ShortID)
	fmt.Fprintf(app.stdout, "Status:     %s %s\n", statusSymbol(i.Status), i.Status)
	if i.DispatchBlock != nil {
		fmt.Fprintf(app.stdout, "Dispatch:    blocked — %s\n", i.DispatchBlock.Summary)
	}
	fmt.Fprintf(app.stdout, "Type:       %s\n", i.IssueType)
	app.printCLIRead(fmt.Sprintf("Title:      %s", i.Title))
	if i.ExternalKey != "" {
		fmt.Fprintf(app.stdout, "External:   %s\n", i.ExternalKey)
	}
	fmt.Fprintf(app.stdout, "Priority:   %d\n", i.Priority)
	if i.Assignee != "" {
		fmt.Fprintf(app.stdout, "Assignee:   %s\n", i.Assignee)
	} else {
		fmt.Fprintf(app.stdout, "Assignee:   (unassigned)\n")
	}
	fmt.Fprintf(app.stdout, "Scope:      %s\n", i.ScopeKind)
	if len(i.Tags) > 0 {
		fmt.Fprintf(app.stdout, "Tags:       %s\n", strings.Join(i.Tags, ", "))
	}
	fmt.Fprintf(app.stdout, "Version:    %d\n", i.Version)
	if l != nil {
		fmt.Fprintf(app.stdout, "Claimed:    %s (expires %s)\n", l.Holder, l.ExpiresAt)
		fmt.Fprintf(app.stdout, "Attempt ID: %s\n", l.AttemptID)
		fmt.Fprintf(app.stdout, "Generation: %d\n", l.LeaseGeneration)
		if l.SessionID != "" {
			fmt.Fprintf(app.stdout, "Session ID: %s\n", l.SessionID)
		}
	} else {
		fmt.Fprintf(app.stdout, "Claimed:    (not claimed)\n")
	}
	fmt.Fprintf(app.stdout, "Created:    %s\n", i.CreatedAt)
	fmt.Fprintf(app.stdout, "Updated:    %s\n", i.UpdatedAt)
}

// printIssueFull displays a single issue with all fields and full history.
func (app *App) printIssueFull(i core.Issue, l *core.IssueLease, events []core.Event, notes []core.Note, links []core.ArtifactRef) {
	fmt.Fprintf(app.stdout, "ID:            %s\n", i.ID)
	fmt.Fprintf(app.stdout, "Short ID:      %s\n", i.ShortID)
	fmt.Fprintf(app.stdout, "Status:        %s %s\n", statusSymbol(i.Status), i.Status)
	if i.DispatchBlock != nil {
		fmt.Fprintf(app.stdout, "Dispatch:       blocked — %s\n", i.DispatchBlock.Summary)
	}
	fmt.Fprintf(app.stdout, "Type:          %s\n", i.IssueType)
	var body strings.Builder
	fmt.Fprintf(&body, "Title:         %s\n", i.Title)
	if i.ExternalKey != "" {
		fmt.Fprintf(app.stdout, "External Key:  %s\n", i.ExternalKey)
	}
	if i.Description != "" {
		description := i.Description
		if strings.HasPrefix(i.ExternalKey, "github:") {
			description = githubDisplayText(description)
		}
		fmt.Fprintf(&body, "Description:   %s\n", description)
	}
	if i.AcceptanceCriteria != "" {
		fmt.Fprintf(&body, "Acceptance:    %s\n", i.AcceptanceCriteria)
	}
	fmt.Fprintf(app.stdout, "Priority:      %d\n", i.Priority)
	if i.Assignee != "" {
		fmt.Fprintf(app.stdout, "Assignee:      %s\n", i.Assignee)
	} else {
		fmt.Fprintf(app.stdout, "Assignee:      (unassigned)\n")
	}
	if len(i.Tags) > 0 {
		fmt.Fprintf(app.stdout, "Tags:          %s\n", strings.Join(i.Tags, ", "))
	}
	fmt.Fprintf(app.stdout, "Project ID:    %s\n", i.ProjectID)
	if i.RepositoryID != "" {
		fmt.Fprintf(app.stdout, "Repository ID: %s\n", i.RepositoryID)
	}
	if i.WorktreeID != "" {
		fmt.Fprintf(app.stdout, "Worktree ID:   %s\n", i.WorktreeID)
	}
	fmt.Fprintf(app.stdout, "Scope:         %s\n", i.ScopeKind)
	fmt.Fprintf(app.stdout, "Version:       %d\n", i.Version)
	if l != nil {
		fmt.Fprintf(app.stdout, "Claimed:       %s (expires %s)\n", l.Holder, l.ExpiresAt)
		fmt.Fprintf(app.stdout, "Attempt ID:    %s\n", l.AttemptID)
		fmt.Fprintf(app.stdout, "Generation:    %d\n", l.LeaseGeneration)
		if l.SessionID != "" {
			fmt.Fprintf(app.stdout, "Session ID:    %s\n", l.SessionID)
		}
	} else {
		fmt.Fprintf(app.stdout, "Claimed:       (not claimed)\n")
	}
	if i.ClaimedAt != "" {
		fmt.Fprintf(app.stdout, "Claimed At:    %s\n", i.ClaimedAt)
	}
	if i.ClosedAt != "" {
		fmt.Fprintf(app.stdout, "Closed At:     %s\n", i.ClosedAt)
	}
	fmt.Fprintf(app.stdout, "Created:       %s\n", i.CreatedAt)
	fmt.Fprintf(app.stdout, "Updated:       %s\n", i.UpdatedAt)

	// A "blocks" edge is rendered from the blocked side as "Blocked By" and from
	// the blocking side as "Blocks"; it is intentionally omitted from this raw
	// list so the direction is never shown ambiguously (e.g. "blocks aion-190"
	// for an edge that actually means "blocked by aion-190").
	nonBlockDeps := make([]core.Dependency, 0, len(i.Dependencies))
	for _, dep := range i.Dependencies {
		if dep.Kind == "blocks" {
			continue
		}
		nonBlockDeps = append(nonBlockDeps, dep)
	}
	if len(nonBlockDeps) > 0 {
		fmt.Fprintf(app.stdout, "\nDependencies:\n")
		for _, dep := range nonBlockDeps {
			label := dep.DependsOnShortID
			if label == "" {
				label = dep.DependsOnID
			}
			fmt.Fprintf(app.stdout, "  - %s %s [%s]\n", dep.Kind, label, dep.DependsOnID)
		}
	}
	if i.Blocked || len(i.BlockedBy) > 0 {
		if len(i.BlockedBy) > 0 {
			fmt.Fprintf(app.stdout, "Blocked:       yes\n")
			fmt.Fprintf(app.stdout, "Blocked By:    %s\n", strings.Join(i.BlockedBy, ", "))
		} else {
			// Blocked with no dependency edge: the issue's own status is "blocked".
			fmt.Fprintf(app.stdout, "Blocked:       yes (status)\n")
		}
	}
	if len(i.Blocks) > 0 {
		fmt.Fprintf(app.stdout, "Blocks:        %s\n", strings.Join(i.Blocks, ", "))
	}

	if len(links) > 0 {
		fmt.Fprintf(app.stdout, "\nLinks:\n")
		for _, link := range links {
			fmt.Fprintf(app.stdout, "  - %s (%s, %s)\n", link.RelativePath, link.Kind, link.Relation)
		}
	}

	if len(notes) > 0 {
		body.WriteString("\nNotes:\n")
		writeIssueNotes(&body, notes)
	}

	if len(events) > 0 {
		fmt.Fprintln(app.stdout, "\nHistory:")
		hasPayloads := false
		for _, e := range events {
			fmt.Fprintf(app.stdout, "  [%s] %s by %s%s\n", e.CreatedAt, e.EventType, e.Actor, supersededMarker(e.Superseded))
			if e.Superseded || (e.EventType != "note_added" && e.PayloadJSON != "" && e.PayloadJSON != "{}") {
				if !hasPayloads {
					body.WriteString("\nEvent payloads:\n")
					hasPayloads = true
				}
				fmt.Fprintf(&body, "  [%s] %s: %s\n", e.CreatedAt, e.EventType, e.PayloadJSON)
				if e.Superseded {
					fmt.Fprintf(&body, "Event ID:    %s [SUPERSEDED]\n", e.ID)
					writeSupersedingCorrections(&body, e.SupersededBy)
				}
			}
		}
	}
	fmt.Fprintln(app.stdout)
	app.printCLIRead(body.String())
}

// issueColumn is one selectable column of the issue table: its --columns key,
// header text, fixed print width, and how to render it for a given issue.
type issueColumn struct {
	key    string
	header string
	width  int
	value  func(core.Issue) string
}

// issueColumnDefs is the full set of columns available to --columns, in the
// default display order.
func issueColumnDefs() []issueColumn {
	return []issueColumn{
		{"id", "ID", 10, func(i core.Issue) string { return truncate(i.ID, 10) }},
		{"short", "SHORT", 10, func(i core.Issue) string { return truncate(i.ShortID, 10) }},
		{"status", "STATUS", 13, func(i core.Issue) string {
			status := statusSymbol(i.Status) + " " + i.Status
			if i.Blocked && i.Status != "blocked" {
				status += " [B]"
			}
			return truncate(status, 13)
		}},
		{"type", "TYPE", 8, func(i core.Issue) string { return truncate(i.IssueType, 8) }},
		{"title", "TITLE", 42, func(i core.Issue) string { return truncate(i.Title, 42) }},
		{"assignee", "ASSIGNEE", 10, func(i core.Issue) string { return truncate(i.Assignee, 10) }},
		{"claimed", "CLAIMED", 10, func(i core.Issue) string { return truncate(i.Holder, 10) }},
		{"blocked_by", "BLOCKED BY", 18, func(i core.Issue) string { return truncate(strings.Join(i.BlockedBy, ","), 18) }},
		{"deps", "DEPS", 34, func(i core.Issue) string { return truncate(formatIssueDependencies(i.Dependencies), 34) }},
		{"tags", "TAGS", 24, func(i core.Issue) string { return truncate(strings.Join(i.Tags, ","), 24) }},
	}
}

// defaultIssueColumns is the column key order used when --columns is not given.
func defaultIssueColumns() []string {
	defs := issueColumnDefs()
	keys := make([]string, len(defs))
	for i, d := range defs {
		keys[i] = d.key
	}
	return keys
}

// parseIssueColumns validates a comma-separated --columns value against the
// known column keys and returns them in the order given (repeats allowed).
func parseIssueColumns(value string) ([]string, error) {
	defs := issueColumnDefs()
	valid := make(map[string]bool, len(defs))
	names := make([]string, len(defs))
	for i, d := range defs {
		valid[d.key] = true
		names[i] = d.key
	}

	var columns []string
	for _, part := range strings.Split(value, ",") {
		key := strings.TrimSpace(part)
		if key == "" {
			continue
		}
		if !valid[key] {
			return nil, fmt.Errorf("unknown column %q (valid: %s)", key, strings.Join(names, ", "))
		}
		columns = append(columns, key)
	}
	if len(columns) == 0 {
		return nil, fmt.Errorf("--columns requires at least one column")
	}
	return columns, nil
}

// printIssuesTable displays a list of issues in a fixed-width table format,
// showing only the given columns (in the given order). A nil or empty
// columns list falls back to defaultIssueColumns.
func (app *App) printIssuesTable(issues []core.Issue, columns []string) {
	if len(columns) == 0 {
		columns = defaultIssueColumns()
	}
	byKey := make(map[string]issueColumn, len(columns))
	for _, d := range issueColumnDefs() {
		byKey[d.key] = d
	}
	selected := make([]issueColumn, 0, len(columns))
	for _, key := range columns {
		if d, ok := byKey[key]; ok {
			selected = append(selected, d)
		}
	}
	if len(selected) == 0 {
		selected = issueColumnDefs()
	}

	var format strings.Builder
	for i := range selected {
		if i > 0 {
			format.WriteByte(' ')
		}
		format.WriteString("%-*s")
	}
	format.WriteByte('\n')
	rowFormat := format.String()

	headerArgs := make([]interface{}, 0, len(selected)*2)
	dashArgs := make([]interface{}, 0, len(selected)*2)
	for _, col := range selected {
		headerArgs = append(headerArgs, col.width, col.header)
		dashArgs = append(dashArgs, col.width, strings.Repeat("-", len(col.header)))
	}
	fmt.Fprintf(app.stdout, rowFormat, headerArgs...)
	fmt.Fprintf(app.stdout, rowFormat, dashArgs...)

	var rows strings.Builder
	for _, i := range issues {
		rowArgs := make([]interface{}, 0, len(selected)*2)
		for _, col := range selected {
			rowArgs = append(rowArgs, col.width, col.value(i))
		}
		fmt.Fprintf(&rows, rowFormat, rowArgs...)
	}
	if rows.Len() > 0 {
		app.printCLIRead(rows.String())
	}
}

func formatIssueDependencies(dependencies []core.Dependency) string {
	labels := make([]string, 0, len(dependencies))
	for _, dep := range dependencies {
		if dep.Kind == "blocks" {
			continue
		}
		label := dep.DependsOnShortID
		if label == "" {
			label = dep.DependsOnID
		}
		if dep.Kind != "" {
			label = dep.Kind + ":" + label
		}
		labels = append(labels, label)
	}
	return strings.Join(labels, ",")
}

func (app *App) printWorktree(wt core.Worktree) {
	mainStr := ""
	if wt.IsMain {
		mainStr = " (main)"
	}
	ephemeralStr := ""
	if wt.IsEphemeral {
		ephemeralStr = " [ephemeral]"
	}
	fmt.Fprintf(app.stdout, "ID:           %s%s%s\n", wt.ID, mainStr, ephemeralStr)
	fmt.Fprintf(app.stdout, "Repository ID:%s\n", wt.RepositoryID)
	fmt.Fprintf(app.stdout, "Path:         %s\n", wt.AbsolutePath)
	fmt.Fprintf(app.stdout, "Branch:       %s\n", wt.Branch)
	if wt.HeadCommit != "" {
		fmt.Fprintf(app.stdout, "Head:         %s\n", wt.HeadCommit)
	}
	if wt.RemoteName != "" {
		fmt.Fprintf(app.stdout, "Remote:       %s/%s\n", wt.RemoteName, wt.RemoteBranch)
	}
	fmt.Fprintf(app.stdout, "Last Seen:    %s\n", wt.LastSeenAt)
	fmt.Fprintf(app.stdout, "Created:      %s\n", wt.CreatedAt)
	fmt.Fprintf(app.stdout, "Updated:      %s\n\n", wt.UpdatedAt)
}
