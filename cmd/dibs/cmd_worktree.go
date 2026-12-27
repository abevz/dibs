package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"

	"github.com/abevz/dibs/internal/client"
	"github.com/abevz/dibs/internal/core"
)

// ─── Worktree ───────────────────────────────────────────────────────────────

func (app *App) runWorktree(ctx context.Context, c *client.Client, args []string) error {
	if len(args) < 1 {
		return fmt.Errorf("%s", "Usage: dibs worktree <register|list|unregister|prune>")
	}

	switch args[0] {
	case "register":
		return app.runWorktreeRegister(ctx, c, args[1:])
	case "list":
		return app.runWorktreeList(ctx, c, args[1:])
	case "unregister":
		return app.runWorktreeUnregister(ctx, c, args[1:])
	case "prune":
		return app.runWorktreePrune(ctx, c, args[1:])
	default:
		return fmt.Errorf("unknown worktree subcommand: %s\n", args[0])
	}
}

func (app *App) runWorktreeRegister(ctx context.Context, c *client.Client, args []string) error {
	if len(args) < 4 {
		return fmt.Errorf("%s", "Usage: dibs worktree register --repo <repo-id> --absolute-path <path> [--branch <branch>] [--head-commit <sha>] [--remote-name <name>] [--remote-branch <branch>] [--main] [--ephemeral]")
	}

	var req core.CreateWorktreeRequest
	for i := 0; i < len(args); i++ {
		switch args[i] {
		case "--repo":
			if i+1 < len(args) {
				req.Repo = args[i+1]
				i++
			}
		case "--absolute-path":
			if i+1 < len(args) {
				req.AbsolutePath = args[i+1]
				i++
			}
		case "--branch":
			if i+1 < len(args) {
				req.Branch = args[i+1]
				i++
			}
		case "--head-commit":
			if i+1 < len(args) {
				req.HeadCommit = args[i+1]
				i++
			}
		case "--remote-name":
			if i+1 < len(args) {
				req.RemoteName = args[i+1]
				i++
			}
		case "--remote-branch":
			if i+1 < len(args) {
				req.RemoteBranch = args[i+1]
				i++
			}
		case "--main":
			req.IsMain = true
		case "--ephemeral":
			req.IsEphemeral = true
		}
	}

	wt, err := c.RegisterWorktree(ctx, req)
	if err != nil {
		return err
	}
	if app.jsonOutput {
		json.NewEncoder(app.stdout).Encode(wt)
		return nil
	}
	app.printWorktree(wt)
	return nil
}

func (app *App) runWorktreeList(ctx context.Context, c *client.Client, args []string) error {
	repo := ""
	for i := 0; i < len(args); i++ {
		if args[i] == "--repo" && i+1 < len(args) {
			repo = args[i+1]
		}
	}

	worktrees, err := c.ListWorktrees(ctx, repo)
	if err != nil {
		return err
	}
	if app.jsonOutput {
		json.NewEncoder(app.stdout).Encode(worktrees)
		return nil
	}
	if len(worktrees) == 0 {
		fmt.Fprintln(app.stdout, "No worktrees found.")
		return nil
	}
	for _, wt := range worktrees {
		app.printWorktree(wt)
	}
	return nil
}

func (app *App) runWorktreeUnregister(ctx context.Context, c *client.Client, args []string) error {
	if len(args) < 2 {
		return fmt.Errorf("%s", "Usage: dibs worktree unregister --worktree <worktree-id>")
	}

	worktreeID := ""
	for i := 0; i < len(args); i++ {
		if args[i] == "--worktree" && i+1 < len(args) {
			worktreeID = args[i+1]
			i++
		}
	}
	if worktreeID == "" {
		return fmt.Errorf("%s", "Usage: dibs worktree unregister --worktree <worktree-id>")
	}

	wt, err := c.DeleteWorktree(ctx, worktreeID)
	if err != nil {
		return err
	}
	if app.jsonOutput {
		json.NewEncoder(app.stdout).Encode(wt)
		return nil
	}

	fmt.Fprintln(app.stdout, "Unregistered worktree:")
	app.printWorktree(wt)
	return nil
}

func (app *App) runWorktreePrune(ctx context.Context, c *client.Client, args []string) error {
	repo := ""
	for i := 0; i < len(args); i++ {
		if args[i] == "--repo" && i+1 < len(args) {
			repo = args[i+1]
			i++
		}
	}

	worktrees, err := c.ListWorktrees(ctx, repo)
	if err != nil {
		return err
	}

	pruned := make([]core.Worktree, 0)
	for _, wt := range worktrees {
		if wt.IsMain {
			continue
		}
		if _, err := os.Stat(wt.AbsolutePath); err == nil {
			continue
		} else if !os.IsNotExist(err) {
			return fmt.Errorf("stat worktree %s: %w", wt.AbsolutePath, err)
		}

		deleted, err := c.DeleteWorktree(ctx, wt.ID)
		if err != nil {
			return err
		}
		pruned = append(pruned, deleted)
	}

	if app.jsonOutput {
		json.NewEncoder(app.stdout).Encode(pruned)
		return nil
	}

	if len(pruned) == 0 {
		fmt.Fprintln(app.stdout, "No stale worktrees found.")
		return nil
	}

	fmt.Fprintf(app.stdout, "Pruned %d stale worktree(s):\n\n", len(pruned))
	for _, wt := range pruned {
		app.printWorktree(wt)
	}
	return nil
}
