package main

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/abevz/dibs/internal/client"
	"github.com/abevz/dibs/internal/config"
	"github.com/abevz/dibs/internal/doctor"
)

func (app *App) runDoctor(ctx context.Context, c *client.Client, cfg config.Config, args []string) error {
	results := doctor.RunAll(ctx, c, cfg)

	if app.jsonOutput {
		enc := json.NewEncoder(app.stdout)
		enc.SetIndent("", "  ")
		_ = enc.Encode(results)
	} else {
		for _, r := range results {
			if r.Status == "ok" {
				fmt.Fprintf(app.stdout, "[ok]   %-22s: %s\n", r.Name, r.Message)
			} else {
				fmt.Fprintf(app.stdout, "[WARN] %-22s: %s\n", r.Name, r.Message)
				if r.Hint != "" {
					fmt.Fprintf(app.stdout, "       Hint: %s\n", r.Hint)
				}
			}
		}
	}

	for _, r := range results {
		if r.Status != "ok" {
			app.printUpdateNotice()
			return exitStatus(1)
		}
	}
	return nil
}
