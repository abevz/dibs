package main

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"

	"github.com/abevz/dibs/internal/client"
	"github.com/abevz/dibs/internal/core"
	"github.com/google/uuid"
)

// ─── Repo ───────────────────────────────────────────────────────────────────

func (app *App) runRepo(ctx context.Context, c *client.Client, args []string) error {
	if len(args) < 1 {
		return fmt.Errorf("%s", "Usage: dibs repo <add|list|relocate>")
	}

	switch args[0] {
	case "add":
		return app.runRepoAdd(ctx, c, args[1:])
	case "list":
		return app.runRepoList(ctx, c, args[1:])
	case "relocate":
		return app.runRepoRelocate(ctx, c, args[1:])
	default:
		return fmt.Errorf("unknown repo subcommand: %s\n", args[0])
	}
}

func (app *App) runRepoRelocate(ctx context.Context, c *client.Client, args []string) error {
	var repoID, newPath, operationID string
	for i := 0; i < len(args); i += 2 {
		if i+1 >= len(args) {
			return argumentError("repo relocate flags require values")
		}
		switch args[i] {
		case "--repo":
			repoID = args[i+1]
		case "--new-path":
			newPath = args[i+1]
		case "--operation-id":
			operationID = args[i+1]
		default:
			return argumentError("unknown repo relocate flag: " + args[i])
		}
	}
	if repoID == "" || newPath == "" {
		return argumentError("Usage: dibs repo relocate --repo <id> --new-path <absolute-canonical-git-path> [--operation-id <id>]")
	}
	absPath, err := filepath.Abs(newPath)
	if err != nil {
		return fmt.Errorf("resolve new path: %w", err)
	}
	if operationID == "" {
		operationID = uuid.NewString()
	}
	actor, err := app.resolveActor("")
	if err != nil {
		return err
	}
	result, err := c.RelocateRepo(ctx, repoID, core.RelocateRepoRequest{
		NewCanonicalGitDir: absPath, OperationID: operationID, Actor: actor,
	})
	if err != nil {
		return fmt.Errorf("repo relocate (operation_id %s): %w", operationID, err)
	}
	if app.jsonOutput {
		return json.NewEncoder(app.stdout).Encode(result)
	}
	fmt.Fprintf(app.stdout, "Operation ID: %s\nRepository:   %s\nGit path:     %s\n", result.OperationID, result.Repository.ID, result.Repository.CanonicalGitDir)
	for _, wt := range result.Worktrees {
		fmt.Fprintf(app.stdout, "Worktree:     %s %s\n", wt.ID, wt.AbsolutePath)
	}
	return nil
}

func (app *App) runRepoAdd(ctx context.Context, c *client.Client, args []string) error {
	if len(args) < 4 {
		return fmt.Errorf("%s", "Usage: dibs repo add --project <key> --logical-name <name> --canonical-git-dir <path> [--default-branch <branch>] [--remotes '<json>']")
	}

	var req core.CreateRepoRequest
	req.DefaultBranch = "main"

	for i := 0; i < len(args); i++ {
		switch args[i] {
		case "--project":
			if i+1 < len(args) {
				req.Project = args[i+1]
				i++
			}
		case "--logical-name":
			if i+1 < len(args) {
				req.LogicalName = args[i+1]
				i++
			}
		case "--canonical-git-dir":
			if i+1 < len(args) {
				req.CanonicalGitDir = args[i+1]
				i++
			}
		case "--default-branch":
			if i+1 < len(args) {
				req.DefaultBranch = args[i+1]
				i++
			}
		case "--remotes":
			if i+1 < len(args) {
				if err := json.Unmarshal([]byte(args[i+1]), &req.Remotes); err != nil {
					return fmt.Errorf("invalid --remotes JSON: %v", err)
				}
				i++
			}
		}
	}

	repo, remotes, err := c.CreateRepo(ctx, req)
	if err != nil {
		return err
	}
	if app.jsonOutput {
		json.NewEncoder(app.stdout).Encode(map[string]any{
			"id":         repo.ID,
			"repository": repo,
			"remotes":    remotes,
		})
		return nil
	}
	fmt.Fprintf(app.stdout, "Repository ID: %s\n", repo.ID)
	fmt.Fprintf(app.stdout, "Project ID:    %s\n", repo.ProjectID)
	fmt.Fprintf(app.stdout, "Logical Name:  %s\n", repo.LogicalName)
	fmt.Fprintf(app.stdout, "Git Dir:       %s\n", repo.CanonicalGitDir)
	fmt.Fprintf(app.stdout, "Default Branch:%s\n", repo.DefaultBranch)
	if len(remotes) > 0 {
		fmt.Fprintln(app.stdout, "Remotes:")
		for _, r := range remotes {
			primary := ""
			if r.IsPrimary {
				primary = " (primary)"
			}
			fmt.Fprintf(app.stdout, "  - %s -> %s%s\n", r.RemoteName, r.FetchURL, primary)
		}
	}
	fmt.Fprintln(app.stdout)
	return nil
}

func (app *App) runRepoList(ctx context.Context, c *client.Client, args []string) error {
	project := ""
	for i := 0; i < len(args); i++ {
		if args[i] == "--project" && i+1 < len(args) {
			project = args[i+1]
		}
	}

	repos, err := c.ListRepos(ctx, project)
	if err != nil {
		return err
	}
	if app.jsonOutput {
		json.NewEncoder(app.stdout).Encode(repos)
		return nil
	}
	if len(repos) == 0 {
		fmt.Fprintln(app.stdout, "No repositories found.")
		return nil
	}
	for _, r := range repos {
		fmt.Fprintf(app.stdout, "ID:           %s\n", r.ID)
		fmt.Fprintf(app.stdout, "Project ID:   %s\n", r.ProjectID)
		fmt.Fprintf(app.stdout, "Logical Name: %s\n", r.LogicalName)
		fmt.Fprintf(app.stdout, "Git Dir:      %s\n", r.CanonicalGitDir)
		fmt.Fprintf(app.stdout, "Branch:       %s\n", r.DefaultBranch)
		fmt.Fprintf(app.stdout, "Created:      %s\n\n", r.CreatedAt)
	}
	return nil
}
