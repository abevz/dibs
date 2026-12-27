package main

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/abevz/dibs/internal/client"
	"github.com/abevz/dibs/internal/core"
)

// ─── Project ────────────────────────────────────────────────────────────────

func (app *App) runProject(ctx context.Context, c *client.Client, args []string) error {
	if len(args) < 1 {
		return fmt.Errorf("%s", "Usage: dibs project <add|list>")
	}

	switch args[0] {
	case "add":
		return app.runProjectAdd(ctx, c, args[1:])
	case "list":
		return app.runProjectList(ctx, c)
	default:
		return fmt.Errorf("unknown project subcommand: %s\n", args[0])
	}
}

func (app *App) runProjectAdd(ctx context.Context, c *client.Client, args []string) error {
	if len(args) < 2 {
		return fmt.Errorf("%s", "Usage: dibs project add --key <key> --name <name> [--description <desc>]")
	}

	var key, name, description string
	for i := 0; i < len(args); i++ {
		switch args[i] {
		case "--key":
			if i+1 < len(args) {
				key = args[i+1]
				i++
			}
		case "--name":
			if i+1 < len(args) {
				name = args[i+1]
				i++
			}
		case "--description":
			if i+1 < len(args) {
				description = args[i+1]
				i++
			}
		}
	}

	project, err := c.CreateProject(ctx, key, name, description)
	if err != nil {
		return err
	}
	if app.jsonOutput {
		json.NewEncoder(app.stdout).Encode(project)
		return nil
	}
	app.printProject(project)
	return nil
}

func (app *App) runProjectList(ctx context.Context, c *client.Client) error {
	projects, err := c.ListProjects(ctx)
	if err != nil {
		return err
	}
	if app.jsonOutput {
		json.NewEncoder(app.stdout).Encode(projects)
		return nil
	}
	if len(projects) == 0 {
		fmt.Fprintln(app.stdout, "No projects found.")
		return nil
	}
	for _, p := range projects {
		app.printProject(p)
	}
	return nil
}

func (app *App) printProject(p core.Project) {
	fmt.Fprintf(app.stdout, "ID:          %s\n", p.ID)
	fmt.Fprintf(app.stdout, "Key:         %s\n", p.Key)
	fmt.Fprintf(app.stdout, "Name:        %s\n", p.Name)
	fmt.Fprintf(app.stdout, "Description: %s\n", p.Description)
	fmt.Fprintf(app.stdout, "Created:     %s\n", p.CreatedAt)
	fmt.Fprintf(app.stdout, "Updated:     %s\n\n", p.UpdatedAt)
}
