package main

import (
	"context"

	"github.com/abevz/dibs/internal/client"
)

func (app *App) runExport(ctx context.Context, c *client.Client, _ []string) error {
	return c.ExportJSONL(ctx, app.stdout)
}
