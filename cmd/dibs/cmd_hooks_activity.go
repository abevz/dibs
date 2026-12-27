package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"

	"github.com/abevz/dibs/internal/client"
	"github.com/abevz/dibs/internal/operatorcontrol"
	"github.com/abevz/dibs/internal/runoutput"
)

// Attempt activity is local. Resolving both names via the daemon is helpful
// but a brief outage must not disable checks for a locally known name.
func (app *App) activityScope(ctx context.Context, c *client.Client, issueID string) (operatorcontrol.Cache, []string, error) {
	cache, err := app.localControlCache()
	if err != nil {
		return cache, nil, fmt.Errorf("open activity cache: %w", err)
	}
	ids := []string{issueID}
	lookup, cancel := context.WithTimeout(ctx, controlLookupTimeout)
	defer cancel()
	if issue, _, err := c.GetIssue(lookup, issueID); err == nil && (issue.ID == issueID || issue.ShortID == issueID) {
		ids = append(ids, issue.ID, issue.ShortID)
	}
	return cache, ids, nil
}

func (app *App) checkCompletionSafePoint(ctx context.Context, c *client.Client, issueID string, generation int64) error {
	cache, ids, err := app.activityScope(ctx, c, issueID)
	if err != nil {
		return err
	}
	bounded, cancel := context.WithTimeout(ctx, controlLookupTimeout)
	defer cancel()
	quiescent, running, err := cache.CheckSafePoint(bounded, ids, generation)
	if err != nil {
		return fmt.Errorf("check completion activity: %w", err)
	}
	if !quiescent {
		return operatorcontrol.FormatNotQuiescentError(running)
	}
	return nil
}

func (app *App) runHooksActivity(ctx context.Context, c *client.Client, args []string) error {
	if len(args) == 0 {
		return usageErr("Usage: dibs hooks activity <start|stop|status|clear>", "")
	}
	issue := os.Getenv("DIBS_ISSUE_ID")
	generationText := os.Getenv("DIBS_LEASE_GENERATION")
	var work operatorcontrol.ActiveWork
	var reason string
	for i := 1; i < len(args); i += 2 {
		flag, value := args[i], args[i+1] // Validated by the command catalog.
		switch flag {
		case "--issue":
			issue = value
		case "--lease-generation":
			generationText = value
		case "--kind":
			work.Kind = value
		case "--id":
			work.ID = value
		case "--detail":
			work.Detail = value
		case "--reason":
			reason = value
		}
	}
	generation, err := strconv.ParseInt(generationText, 10, 64)
	if strings.TrimSpace(issue) == "" || err != nil || generation <= 0 {
		return argumentError("activity requires an issue and positive lease generation from flags or DIBS_ISSUE_ID and DIBS_LEASE_GENERATION")
	}
	if args[0] == "clear" && strings.TrimSpace(reason) == "" {
		return argumentError("a non-empty --reason is required to clear activity")
	}

	secrets := activitySecrets()
	if hasActivitySecret(issue, secrets) || hasActivitySecret(work.ID, secrets) {
		return argumentError("an activity or issue ID contains a credential")
	}
	cache, ids, err := app.activityScope(ctx, c, issue)
	if err != nil {
		return err
	}
	bounded, cancel := context.WithTimeout(ctx, controlLookupTimeout)
	defer cancel()
	switch args[0] {
	case "start":
		work.Detail = runoutput.RedactSecrets(work.Detail, secrets)
		return cache.StartWork(bounded, ids, generation, work)
	case "stop":
		return cache.StopWork(bounded, ids, generation, work.ID)
	case "clear":
		return cache.ClearWork(bounded, ids, generation)
	case "status":
		quiescent, running, err := cache.CheckSafePoint(bounded, ids, generation)
		if err != nil {
			return err
		}
		if app.jsonOutput {
			return json.NewEncoder(app.stdout).Encode(operatorcontrol.SafePointStatus{Quiescent: quiescent, ActiveWork: running})
		}
		if quiescent {
			fmt.Fprintln(app.stdout, "No active work is reported.")
		} else {
			fmt.Fprintln(app.stdout, operatorcontrol.FormatNotQuiescentError(running))
		}
	}
	return nil
}

func activitySecrets() map[string]string {
	token, _ := leaseTokenFromEnvironment()
	return map[string]string{"DIBS_LEASE_TOKEN": token, "DIBS_OPERATOR_TOKEN": os.Getenv("DIBS_OPERATOR_TOKEN")}
}

func hasActivitySecret(value string, secrets map[string]string) bool {
	for _, secret := range secrets {
		if secret != "" && strings.Contains(value, secret) {
			return true
		}
	}
	return false
}

func (app *App) runActivityHook(ctx context.Context, c *client.Client, in io.Reader) error {
	issue, generationText := os.Getenv("DIBS_ISSUE_ID"), os.Getenv("DIBS_LEASE_GENERATION")
	if issue == "" || generationText == "" {
		return nil
	}

	var input struct {
		Event    string `json:"hook_event_name"`
		AgentID  string `json:"agent_id"`
		Agent    string `json:"agent_type"`
		TaskID   string `json:"task_id"`
		ToolID   string `json:"tool_use_id"`
		ToolName string `json:"tool_name"`
		ToolIn   struct {
			Background bool `json:"run_in_background"`
		} `json:"tool_input"`
		ToolOut json.RawMessage `json:"tool_response"`
	}
	if err := json.NewDecoder(io.LimitReader(in, 4<<20)).Decode(&input); err != nil {
		return fmt.Errorf("invalid activity hook input")
	}

	work := operatorcontrol.ActiveWork{ID: input.ToolID, Kind: operatorcontrol.BackgroundCommand, Detail: input.ToolName}
	var start bool
	var nextID string
	switch input.Event {
	case "SubagentStart", "SubagentStop":
		work = operatorcontrol.ActiveWork{ID: input.AgentID, Kind: operatorcontrol.Subagent, Detail: input.Agent}
		start = input.Event == "SubagentStart"
	case "PreToolUse":
		if !input.ToolIn.Background {
			return nil
		}
		if input.ToolName == "Agent" || input.ToolName == "Task" {
			work.Kind = operatorcontrol.Subagent
		}
		start = true
	case "PostToolUse", "PostToolUseFailure":
		taskID, running := activityToolResponse(input.ToolOut)
		if running {
			if taskID == "" {
				return nil
			}
			nextID = taskID
		}
	case "TaskCompleted":
		work.ID = input.TaskID
	default:
		return nil
	}

	err := app.applyActivityHook(ctx, c, issue, generationText, work, start, nextID)
	if err != nil && input.Event == "PreToolUse" {
		// A failing observation hook must not allow an unrecorded launch.
		return json.NewEncoder(app.stdout).Encode(map[string]any{
			"hookSpecificOutput": map[string]string{
				"hookEventName": "PreToolUse", "permissionDecision": "deny",
				"permissionDecisionReason": "Dibs could not record background activity: " + err.Error(),
			},
		})
	}
	return err
}

func (app *App) applyActivityHook(ctx context.Context, c *client.Client, issue, generationText string, work operatorcontrol.ActiveWork, start bool, nextID string) error {
	generation, err := strconv.ParseInt(generationText, 10, 64)
	if err != nil || generation <= 0 {
		return fmt.Errorf("activity hook requires a positive DIBS_LEASE_GENERATION")
	}
	if work.ID == "" {
		return fmt.Errorf("activity hook event requires a work ID")
	}
	secrets := activitySecrets()
	if hasActivitySecret(issue, secrets) || hasActivitySecret(work.ID, secrets) || hasActivitySecret(nextID, secrets) {
		return fmt.Errorf("an activity or issue ID contains a credential")
	}
	cache, ids, err := app.activityScope(ctx, c, issue)
	if err != nil {
		return err
	}
	bounded, cancel := context.WithTimeout(ctx, controlLookupTimeout)
	defer cancel()
	if start {
		work.Detail = runoutput.RedactSecrets(work.Detail, secrets)
		return cache.StartWork(bounded, ids, generation, work)
	}
	if nextID != "" {
		return cache.ReplaceWorkID(bounded, ids, generation, work.ID, nextID)
	}
	return cache.StopWork(bounded, ids, generation, work.ID)
}

func activityToolResponse(raw json.RawMessage) (id string, running bool) {
	var fields map[string]json.RawMessage
	if json.Unmarshal(raw, &fields) != nil {
		return "", false
	}
	getString := func(key string) string {
		var value string
		_ = json.Unmarshal(fields[key], &value)
		return value
	}
	id = getString("backgroundTaskId")
	if id == "" {
		id = getString("task_id")
	}
	status := getString("status")
	if id == "" && status == "async_launched" {
		id = getString("agentId")
	}
	var async bool
	_ = json.Unmarshal(fields["isAsync"], &async)
	return id, id != "" || async || status == "running" || status == "async_launched"
}
