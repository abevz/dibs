package mcp

import (
	"context"
	"fmt"
	"strings"

	"github.com/abevz/dibs/internal/core"
)

func (s *Server) changeControl(ctx context.Context, params toolCallParams) (any, error) {
	var args struct {
		core.ControlTarget
		Reason      string `json:"reason"`
		Actor       string `json:"actor"`
		OperationID string `json:"operation_id"`
	}
	if err := unmarshalArgs(params.Arguments, &args); err != nil {
		return nil, err
	}
	actor, err := s.resolveActor(args.Actor, "")
	if err != nil {
		return nil, err
	}
	id, err := toolOperationID(args.OperationID)
	if err != nil {
		return nil, err
	}
	req := core.ControlChangeRequest{
		ControlTarget: args.ControlTarget, Action: strings.TrimPrefix(params.Name, "control_"),
		Reason: args.Reason, Actor: actor, OperationID: id,
	}
	if err := req.Normalize(); err != nil {
		return nil, err
	}
	result, err := s.client.ChangeControl(ctx, req)
	return operationOutcome(id, result, err)
}

type claimToolArgs struct {
	IssueID        string `json:"issue_id"`
	Holder         string `json:"holder"`
	Actor          string `json:"actor"`
	TTLSeconds     int    `json:"ttl_seconds"`
	SessionID      string `json:"session_id"`
	InvocationMode string `json:"invocation_mode"`
	OperationID    string `json:"operation_id"`
}

func (s *Server) claimIssue(ctx context.Context, params toolCallParams, override bool) (any, error) {
	var args claimToolArgs
	var reason string
	if override {
		var operatorArgs struct {
			claimToolArgs
			Reason string `json:"reason"`
		}
		if err := unmarshalArgs(params.Arguments, &operatorArgs); err != nil {
			return nil, err
		}
		args, reason = operatorArgs.claimToolArgs, operatorArgs.Reason
		if strings.TrimSpace(reason) == "" {
			return nil, fmt.Errorf("reason is required")
		}
	} else if err := unmarshalArgs(params.Arguments, &args); err != nil {
		return nil, err
	}
	if args.IssueID == "" {
		return nil, fmt.Errorf("issue_id is required")
	}
	holder, err := s.resolveActor(args.Holder, args.Actor)
	if err != nil {
		return nil, err
	}
	mode, err := core.NormalizeInvocationMode(args.InvocationMode)
	if err != nil {
		return nil, err
	}
	id, err := toolOperationID(args.OperationID)
	if err != nil {
		return nil, err
	}
	req := core.ClaimRequest{
		Holder: holder, TTLSeconds: args.TTLSeconds, SessionID: args.SessionID,
		InvocationMode: mode, OperationID: id, OperatorOverride: override, OverrideReason: reason,
	}
	if s.store != nil {
		result, err := s.claimStored(ctx, args.IssueID, &req, args.OperationID != "")
		return operationOutcome(req.OperationID, result, err)
	}
	claim, err := s.client.ClaimIssueWithRequest(ctx, args.IssueID, req)
	if err != nil {
		return operationOutcome(id, nil, err)
	}
	result, err := s.claimHandle(ctx, args.IssueID, claim, req.TTLSeconds)
	return operationOutcome(id, result, err)
}

func claimToolFields() []schemaField {
	return []schemaField{
		{name: "issue_id", fieldType: "string", description: "Issue UUID or short id.", required: true},
		{name: "holder", fieldType: "string", description: "Optional holder name; falls back to actor or DIBS_ACTOR."},
		{name: "actor", fieldType: "string", description: "Optional actor fallback for the holder field."},
		{name: "ttl_seconds", fieldType: "integer", description: "Optional lease TTL in seconds; daemon default applies when omitted."},
		{name: "session_id", fieldType: "string", description: "Optional non-secret caller session correlation ID."},
		invocationModeField(),
		operationIDField(),
	}
}

func (s *Server) operatorResetAttempts(ctx context.Context, params toolCallParams) (any, error) {
	var args struct {
		IssueID         string `json:"issue_id"`
		Reason          string `json:"reason"`
		ExpectedVersion *int   `json:"expected_version"`
		Actor           string `json:"actor"`
		OperationID     string `json:"operation_id"`
	}
	if err := unmarshalArgs(params.Arguments, &args); err != nil {
		return nil, err
	}
	if args.IssueID == "" || strings.TrimSpace(args.Reason) == "" {
		return nil, fmt.Errorf("issue_id and reason are required")
	}
	version := core.LatestIssueVersion
	if args.ExpectedVersion != nil {
		version = *args.ExpectedVersion
		if version != core.LatestIssueVersion && version <= 0 {
			return nil, fmt.Errorf("expected_version must be positive or -1 for latest")
		}
	}
	actor, err := s.resolveActor(args.Actor, "")
	if err != nil {
		return nil, err
	}
	id, err := toolOperationID(args.OperationID)
	if err != nil {
		return nil, err
	}
	out, err := s.client.OperatorResetAttempts(ctx, args.IssueID, core.OperatorResetAttemptsRequest{
		Actor: actor, Reason: args.Reason, ExpectedVersion: version, OperationID: id,
	})
	return operationOutcome(id, out, err)
}

func isOperatorTool(name string) bool {
	switch name {
	case "operator_claim_issue", "operator_reset_attempts", "control_pause", "control_stop", "control_resume",
		"operator_close_issue", "operator_reopen_issue", "operator_release_issue",
		"operator_advance_discussion_round", "operator_synthesize_discussion", "operator_close_discussion":
		return true
	default:
		return false
	}
}

func operatorControlTools() []map[string]any {
	common := []schemaField{
		{name: "target_kind", fieldType: "string", description: "issue, repo, worktree, or global.", required: true},
		{name: "target_id", fieldType: "string", description: "Stable ID, issue short ID, repo name or absolute worktree path. Omit for global."},
		{name: "actor", fieldType: "string", description: "Audit label. Defaults to DIBS_ACTOR."},
		operationIDField(),
	}
	restrict := append(append([]schemaField(nil), common...),
		schemaField{name: "reason", fieldType: "string", description: "Fixed code: operator_requested, operator_review, or maintenance."})
	claim := append(claimToolFields(), schemaField{name: "reason", fieldType: "string", description: "Audit reason for overriding the dispatch restriction.", required: true})
	return []map[string]any{
		toolDefinition("operator_reset_attempts", "Reset an issue's automatic dispatch attempt window. Operator only.", objectSchema([]schemaField{
			{name: "issue_id", fieldType: "string", description: "Issue UUID or short ID.", required: true},
			{name: "reason", fieldType: "string", description: "Audit reason for starting a new attempt window.", required: true},
			{name: "expected_version", fieldType: "integer", description: "Issue version. Omit or pass -1 to use the current version."},
			{name: "actor", fieldType: "string", description: "Audit label. Defaults to DIBS_ACTOR."},
			operationIDField(),
		})),
		toolDefinition("operator_claim_issue", "Claim an issue despite operator control. Operator only.", objectSchema(claim)),
		toolDefinition("control_pause", "Pause covered tool calls while the lease renews. Operator only.", objectSchema(restrict)),
		toolDefinition("control_stop", "Block new tool calls and request a safe handoff. Operator only.", objectSchema(restrict)),
		toolDefinition("control_resume", "Clear the restriction at this target. Operator only.", objectSchema(common)),
		toolDefinition("operator_close_issue", "Explicit local operator closure for unclaimable or administratively managed work; it never accepts a lease token.", objectSchema([]schemaField{
			{name: "issue_id", fieldType: "string", description: "Issue UUID or short id.", required: true},
			{name: "resolution", fieldType: "string", description: "Resolution: done or cancelled.", required: true},
			{name: "expected_version", fieldType: "integer", description: "Current issue version.", required: true},
			{name: "reason", fieldType: "string", description: "Why an operator is closing the work.", required: true},
			{name: "actor", fieldType: "string", description: "Optional operator identity; falls back to DIBS_ACTOR."},
			invocationModeField(),
		})),
		toolDefinition("operator_reopen_issue", "Explicit local operator reopen for terminal work; it never accepts a lease token.", objectSchema([]schemaField{
			{name: "issue_id", fieldType: "string", description: "Issue UUID or short id.", required: true},
			{name: "expected_version", fieldType: "integer", description: "Current issue version.", required: true},
			{name: "reason", fieldType: "string", description: "Why the terminal work is reopening.", required: true},
			{name: "actor", fieldType: "string", description: "Optional operator identity; falls back to DIBS_ACTOR."},
		})),
		toolDefinition("operator_release_issue", "Explicit local operator recovery for a stuck in_progress issue whose lease token was lost before its TTL expired; force-clears the lease and returns the issue to open without closing it. Never accepts a lease token.", objectSchema([]schemaField{
			{name: "issue_id", fieldType: "string", description: "Issue UUID or short id.", required: true},
			{name: "expected_version", fieldType: "integer", description: "Current issue version.", required: true},
			{name: "reason", fieldType: "string", description: "Why the lease is being force-cleared.", required: true},
			{name: "actor", fieldType: "string", description: "Optional operator identity; falls back to DIBS_ACTOR."},
		})),
	}
}
