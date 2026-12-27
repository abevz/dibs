package main

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"strconv"
	"strings"

	"github.com/abevz/dibs/internal/client"
	"github.com/abevz/dibs/internal/core"
)

func (app *App) runIssueCreateForm(ctx context.Context, c *client.Client, args []string) error {
	if hasHelpFlag(args) {
		fmt.Fprintln(app.stdout, "Usage: dibs issue create-form — interactive issue creation wizard (no flags)")
		return nil
	}

	// --allow-duplicate may be passed before entering the interactive form.
	allowDuplicate := false
	for _, a := range args {
		if a == "--allow-duplicate" {
			allowDuplicate = true
			break
		}
	}

	actor, _ := app.resolveActor("")

	projects, err := c.ListProjects(ctx)
	if err != nil {
		return fmt.Errorf("fetch projects: %w", err)
	}
	if len(projects) == 0 {
		return fmt.Errorf("no projects found, please create a project first")
	}

	repos, err := c.ListRepos(ctx, "")
	if err != nil {
		return fmt.Errorf("fetch all repos: %w", err)
	}
	wts, err := c.ListWorktrees(ctx, "")
	if err != nil {
		return fmt.Errorf("fetch all worktrees: %w", err)
	}

	// A terminal read may still be waiting for a newline when interrupted.
	done := make(chan issueForm, 1)
	go func() {
		done <- readIssueForm(app.stdin, app.stdout, actor, projects, repos, wts)
	}()
	var form issueForm
	select {
	case <-ctx.Done():
		return ctx.Err()
	case form = <-done:
	}
	if form.err != nil {
		return form.err
	}
	if !form.confirm {
		fmt.Fprintln(app.stdout, "Cancelled.")
		return nil
	}
	req := form.req
	req.OperationID = newOperationID()
	journalTarget := req.Project + "-" + core.OperationFingerprint(core.CreateFingerprintFields(req.Project, req))
	journalPath, previousOperationID, err := journalOperationID("create", journalTarget, req.OperationID)
	if err != nil {
		return err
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
					fmt.Fprintf(app.stdout, "Warning: an %s issue with the same title already exists: %s (%s)\n", iss.Status, iss.ShortID, iss.ID)
					break
				}
			}
		}
	}

	issue, err := c.CreateIssue(ctx, req)
	if err != nil {
		if createFailureDefinitelyRejected(err) {
			restoreJournaledOperationID(journalPath, previousOperationID)
		} else {
			fmt.Fprintf(app.stderr, "create outcome is unconfirmed; operation_id: %s; journaled at: %s; retry with the same create arguments and --operation-id %s\n", req.OperationID, journalPath, req.OperationID)
		}
		return fmt.Errorf("failed to create issue: %w", err)
	}

	fmt.Fprintf(app.stdout, "Created issue: %s (%s)\n", issue.ShortID, issue.ID)
	fmt.Fprintf(app.stdout, "Operation ID: %s\n", req.OperationID)

	// Post-create steps
	if form.assignee != "" {
		_, err := c.UpdateIssue(ctx, issue.ID, core.UpdateIssueRequest{
			Assignee:        form.assignee,
			ExpectedVersion: issue.Version,
			Actor:           req.Actor,
		})
		if err != nil {
			fmt.Fprintf(app.stdout, "Warning: failed to set assignee: %v\n", err)
		} else {
			fmt.Fprintf(app.stdout, "Set assignee to: %s\n", form.assignee)
		}
	}

	if form.blockedBy != "" {
		deps := strings.Split(form.blockedBy, ",")
		for _, dep := range deps {
			dep = strings.TrimSpace(dep)
			if dep == "" {
				continue
			}
			err := c.AddDependency(ctx, issue.ID, core.AddDependencyRequest{
				DependsOn: dep,
				Kind:      "blocks",
				Actor:     req.Actor,
			})
			if err != nil {
				fmt.Fprintf(app.stdout, "Warning: failed to add blocker %s: %v\n", dep, err)
			} else {
				fmt.Fprintf(app.stdout, "Added blocker: %s\n", dep)
			}
		}
	}

	if form.parent != "" {
		form.parent = strings.TrimSpace(form.parent)
		err := c.AddDependency(ctx, issue.ID, core.AddDependencyRequest{
			DependsOn: form.parent,
			Kind:      "parent",
			Actor:     req.Actor,
		})
		if err != nil {
			fmt.Fprintf(app.stdout, "Warning: failed to set parent %s: %v\n", form.parent, err)
		} else {
			fmt.Fprintf(app.stdout, "Set parent: %s\n", form.parent)
		}
	}

	if form.artifact != "" {
		err := c.LinkArtifact(ctx, issue.ID, core.LinkArtifactRequest{
			Artifact: form.artifact,
			Relation: "implements",
		})
		if err != nil {
			fmt.Fprintf(app.stdout, "Warning: failed to link artifact %s: %v\n", form.artifact, err)
		} else {
			fmt.Fprintf(app.stdout, "Linked artifact: %s\n", form.artifact)
		}
	}

	return nil
}

type issueForm struct {
	req                                   core.CreateIssueRequest
	assignee, blockedBy, parent, artifact string
	confirm                               bool
	err                                   error
}

func readIssueForm(in io.Reader, out io.Writer, actor string, projects []core.Project, repos []core.Repository, wts []core.Worktree) issueForm {
	var form issueForm
	reader := bufio.NewReader(in)
	line := func(label string) string {
		if form.err != nil {
			return ""
		}
		fmt.Fprint(out, label)
		var value string
		value, form.err = reader.ReadString('\n')
		return strings.TrimSuffix(strings.TrimSuffix(value, "\n"), "\r")
	}
	required := func(label string) string {
		for form.err == nil {
			if value := strings.TrimSpace(line(label + ": ")); value != "" {
				return value
			}
		}
		return ""
	}
	choose := func(label string, options []string, def int) int {
		if form.err != nil {
			return 0
		}
		if len(options) == 0 {
			form.err = fmt.Errorf("no choices available for %s", label)
			return 0
		}
		for i, name := range options {
			fmt.Fprintf(out, "  %d) %q\n", i+1, name)
		}
		for form.err == nil {
			value := strings.TrimSpace(line(fmt.Sprintf("%s [%d]: ", label, def)))
			if value == "" {
				return def - 1
			}
			index, err := strconv.Atoi(value)
			if err == nil && index >= 1 && index <= len(options) {
				return index - 1
			}
			fmt.Fprintf(out, "Enter a number from 1 to %d.\n", len(options))
		}
		return 0
	}
	text := func(label string) string {
		var lines []string
		for prompt := label + " (finish with a single . on a line):\n"; form.err == nil; prompt = "" {
			value := line(prompt)
			if value == "." {
				break
			}
			lines = append(lines, value)
		}
		return strings.Join(lines, "\n")
	}

	req := &form.req
	req.Title = required("Title")
	var keys []string
	for _, project := range projects {
		keys = append(keys, project.Key)
	}
	index := choose("Project", keys, 1)
	if form.err != nil {
		return form
	}
	project := projects[index]
	req.Project = project.Key
	scopes := []string{"project", "repository", "worktree"}
	req.ScopeKind = scopes[choose("Scope", scopes, 1)]
	types := []string{"task", "bug", "feature", "epic", "chore"}
	req.IssueType = types[choose("Type", types, 1)]
	req.Priority = 1 + choose("Priority", []string{"Urgent", "High", "Normal", "Low"}, 3)
	if actor == "" {
		actor = required("Actor")
	}
	req.Actor = actor

	if req.ScopeKind != "project" {
		var names []string
		var ids []string
		for _, repo := range repos {
			if repo.ProjectID == project.ID {
				names = append(names, repo.LogicalName)
				ids = append(ids, repo.ID)
			}
		}
		repo := choose("Repository", names, 1)
		if form.err != nil {
			return form
		}
		req.Repo = names[repo]
		if req.ScopeKind == "worktree" {
			var labels, worktreeIDs []string
			for _, wt := range wts {
				if wt.RepositoryID == ids[repo] {
					labels = append(labels, fmt.Sprintf("%s (%s)", wt.Branch, wt.ID))
					worktreeIDs = append(worktreeIDs, wt.ID)
				}
			}
			index := choose("Worktree", labels, 1)
			if form.err != nil {
				return form
			}
			req.Worktree = worktreeIDs[index]
		}
	}
	req.Description = text("Description")
	req.AcceptanceCriteria = text("Acceptance criteria (optional)")
	req.ExternalKey = line("External key (optional): ")
	form.assignee = line("Assignee (optional): ")
	form.blockedBy = line("Blocked by (comma-separated short IDs): ")
	form.parent = line("Parent issue (short ID): ")
	form.artifact = line("Artifact link (relative path or UUID): ")
	answer := strings.TrimSpace(line("Create issue? [y/N]: "))
	form.confirm = form.err == nil && (strings.EqualFold(answer, "y") || strings.EqualFold(answer, "yes"))
	return form
}
