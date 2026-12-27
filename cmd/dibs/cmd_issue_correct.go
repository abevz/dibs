package main

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/abevz/dibs/internal/client"
	"github.com/abevz/dibs/internal/core"
)

const issueCorrectUsage = "Usage: dibs issue correct <issue-id> --target-kind note|event --target-id <id> --reason <text> --body <text> [--actor <name>] [--invocation-mode interactive|scheduled|unknown] [--operation-id <id>]"

func (app *App) runIssueCorrect(ctx context.Context, c *client.Client, args []string) error {
	if hasHelpFlag(args) {
		fmt.Fprintln(app.stdout, issueCorrectUsage)
		return nil
	}
	if len(args) == 0 {
		return usageErr(issueCorrectUsage, "")
	}

	var req core.CreateCorrectionRequest
	fields := map[string]*string{
		"--target-kind": &req.TargetKind, "--target-id": &req.TargetID,
		"--reason": &req.Reason, "--body": &req.Body, "--actor": &req.Actor,
		"--invocation-mode": &req.InvocationMode, "--operation-id": &req.OperationID,
	}
	for i := 1; i < len(args); i += 2 {
		field := fields[args[i]]
		if field == nil || i+1 == len(args) {
			return usageErr(issueCorrectUsage, "invalid argument: "+args[i])
		}
		*field = args[i+1]
	}
	actor, err := app.resolveActor(req.Actor)
	if err != nil {
		return usageErr(issueCorrectUsage, err.Error())
	}
	req.Actor = actor
	if err := core.ValidateCreateCorrection(req); err != nil {
		return usageErr(issueCorrectUsage, err.Error())
	}
	event, err := c.RecordCorrection(ctx, args[0], req)
	if err != nil {
		return err
	}
	if app.jsonOutput {
		return json.NewEncoder(app.stdout).Encode(event)
	}
	fmt.Fprintf(app.stdout, "Correction recorded: %s\n", event.ID)
	return nil
}

func supersededMarker(superseded bool) string {
	if superseded {
		return " [SUPERSEDED]"
	}
	return ""
}

func writeSupersedingCorrections(out *strings.Builder, corrections []core.Correction) {
	if len(corrections) == 0 {
		return
	}
	out.WriteString("Superseded By:\n")
	for _, c := range corrections {
		fmt.Fprintf(out, "  Event ID:   %s\n  Actor:      %s\n  Created At: %s\n  Reason:     %s\n  Body:       %s\n",
			c.EventID, c.Actor, c.CreatedAt, c.Reason, c.Body)
	}
}
