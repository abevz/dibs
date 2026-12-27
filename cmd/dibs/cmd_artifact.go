package main

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/abevz/dibs/internal/client"
	"github.com/abevz/dibs/internal/core"
)

// ─── Artifact Root ──────────────────────────────────────────────────────────

func (app *App) runArtifactRoot(ctx context.Context, c *client.Client, args []string) error {
	if len(args) < 1 {
		return fmt.Errorf("%s", "Usage: dibs artifact-root <add|list>")
	}

	switch args[0] {
	case "add":
		return app.runArtifactRootAdd(ctx, c, args[1:])
	case "list":
		return app.runArtifactRootList(ctx, c, args[1:])
	default:
		return fmt.Errorf("unknown artifact-root subcommand: %s\n", args[0])
	}
}

func (app *App) runArtifactRootAdd(ctx context.Context, c *client.Client, args []string) error {
	if len(args) < 4 {
		return fmt.Errorf("%s", "Usage: dibs artifact-root add --repo <repo-id> --root-path <path> [--kind <kind>] [--primary]")
	}

	var req core.CreateArtifactRootRequest
	req.Kind = "sdd"

	for i := 0; i < len(args); i++ {
		switch args[i] {
		case "--repo":
			if i+1 < len(args) {
				req.Repo = args[i+1]
				i++
			}
		case "--root-path":
			if i+1 < len(args) {
				req.RootPath = args[i+1]
				i++
			}
		case "--kind":
			if i+1 < len(args) {
				req.Kind = args[i+1]
				i++
			}
		case "--primary":
			req.Primary = true
		}
	}

	root, err := c.CreateArtifactRoot(ctx, req)
	if err != nil {
		return err
	}
	if app.jsonOutput {
		json.NewEncoder(app.stdout).Encode(root)
		return nil
	}
	app.printArtifactRoot(root)
	return nil
}

func (app *App) runArtifactRootList(ctx context.Context, c *client.Client, args []string) error {
	repo := ""
	for i := 0; i < len(args); i++ {
		if args[i] == "--repo" && i+1 < len(args) {
			repo = args[i+1]
		}
	}

	roots, err := c.ListArtifactRoots(ctx, repo)
	if err != nil {
		return err
	}
	if app.jsonOutput {
		json.NewEncoder(app.stdout).Encode(roots)
		return nil
	}
	if len(roots) == 0 {
		fmt.Fprintln(app.stdout, "No artifact roots found.")
		return nil
	}
	for _, r := range roots {
		app.printArtifactRoot(r)
	}
	return nil
}

func (app *App) printArtifactRoot(r core.ArtifactRoot) {
	primary := ""
	if r.IsPrimary {
		primary = " (primary)"
	}
	fmt.Fprintf(app.stdout, "ID:           %s%s\n", r.ID, primary)
	fmt.Fprintf(app.stdout, "Repository ID:%s\n", r.RepositoryID)
	fmt.Fprintf(app.stdout, "Root Path:    %s\n", r.RootPath)
	fmt.Fprintf(app.stdout, "Kind:         %s\n", r.Kind)
	fmt.Fprintf(app.stdout, "Created:      %s\n", r.CreatedAt)
	fmt.Fprintf(app.stdout, "Updated:      %s\n\n", r.UpdatedAt)
}

// ─── Artifact ───────────────────────────────────────────────────────────────

func (app *App) runArtifact(ctx context.Context, c *client.Client, args []string) error {
	if len(args) < 1 {
		return fmt.Errorf("%s", "Usage: dibs artifact <register|list>")
	}

	switch args[0] {
	case "prune", "cleanup":
		return app.runEvidenceMaintenance(ctx, c, args[0], args[1:])
	case "register":
		return app.runArtifactRegister(ctx, c, args[1:])
	case "list":
		return app.runArtifactList(ctx, c, args[1:])
	default:
		return fmt.Errorf("unknown artifact subcommand: %s\n", args[0])
	}
}

func (app *App) runArtifactRegister(ctx context.Context, c *client.Client, args []string) error {
	if evidenceFlags(args)["--issue"] != "" {
		return app.registerIssueEvidence(ctx, c, args)
	}
	if len(args) < 6 {
		return fmt.Errorf("%s", "Usage: dibs artifact register --repo <repo-id> --relative-path <path> --kind <kind> [--worktree <worktree-id>] [--artifact-root <root-id>] [--title <title>] [--external-key <key>] [--status <status>]")
	}

	var req core.CreateArtifactRequest
	for i := 0; i < len(args); i++ {
		switch args[i] {
		case "--repo":
			if i+1 < len(args) {
				req.Repo = args[i+1]
				i++
			}
		case "--relative-path":
			if i+1 < len(args) {
				req.RelativePath = args[i+1]
				i++
			}
		case "--kind":
			if i+1 < len(args) {
				req.Kind = args[i+1]
				i++
			}
		case "--worktree":
			if i+1 < len(args) {
				req.Worktree = args[i+1]
				i++
			}
		case "--artifact-root":
			if i+1 < len(args) {
				req.ArtifactRootID = args[i+1]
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
		case "--status":
			if i+1 < len(args) {
				req.Status = args[i+1]
				i++
			}
		}
	}

	artifact, err := c.CreateArtifact(ctx, req)
	if err != nil {
		return err
	}
	if app.jsonOutput {
		json.NewEncoder(app.stdout).Encode(artifact)
		return nil
	}
	app.printArtifact(artifact)
	return nil
}

func (app *App) runArtifactList(ctx context.Context, c *client.Client, args []string) error {
	if id := evidenceFlags(args)["--issue"]; id != "" {
		items, err := c.ListEvidence(ctx, id)
		if err != nil {
			return err
		}
		return app.outputEvidence(items)
	}
	repo := ""
	for i := 0; i < len(args); i++ {
		if args[i] == "--repo" && i+1 < len(args) {
			repo = args[i+1]
		}
	}

	artifacts, err := c.ListArtifacts(ctx, repo)
	if err != nil {
		return err
	}
	if app.jsonOutput {
		json.NewEncoder(app.stdout).Encode(artifacts)
		return nil
	}
	if len(artifacts) == 0 {
		fmt.Fprintln(app.stdout, "No artifacts found.")
		return nil
	}
	for _, a := range artifacts {
		app.printArtifact(a)
	}
	return nil
}

func (app *App) printArtifact(a core.Artifact) {
	fmt.Fprintf(app.stdout, "ID:             %s\n", a.ID)
	fmt.Fprintf(app.stdout, "Repository ID:  %s\n", a.RepositoryID)
	if a.WorktreeID != "" {
		fmt.Fprintf(app.stdout, "Worktree ID:    %s\n", a.WorktreeID)
	}
	if a.ArtifactRootID != "" {
		fmt.Fprintf(app.stdout, "Artifact Root:  %s\n", a.ArtifactRootID)
	}
	fmt.Fprintf(app.stdout, "Kind:           %s\n", a.Kind)
	fmt.Fprintf(app.stdout, "Relative Path:  %s\n", a.RelativePath)
	if a.Title != "" {
		fmt.Fprintf(app.stdout, "Title:          %s\n", a.Title)
	}
	if a.ExternalKey != "" {
		fmt.Fprintf(app.stdout, "External Key:   %s\n", a.ExternalKey)
	}
	if a.Status != "" {
		fmt.Fprintf(app.stdout, "Status:         %s\n", a.Status)
	}
	fmt.Fprintf(app.stdout, "Created:        %s\n", a.CreatedAt)
	fmt.Fprintf(app.stdout, "Updated:        %s\n\n", a.UpdatedAt)
}
