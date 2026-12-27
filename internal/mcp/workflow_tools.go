package mcp

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/abevz/dibs/internal/client"
	"github.com/abevz/dibs/internal/core"
)

var dependencyKinds = []string{"blocks", "parent", "related", "discovered-from"}

type artifactLinkArgs struct {
	IssueID  string `json:"issue_id"`
	Artifact string `json:"artifact"`
	Relation string `json:"relation"`
}

func (a artifactLinkArgs) validate() error {
	if strings.TrimSpace(a.IssueID) == "" || strings.TrimSpace(a.Artifact) == "" {
		return workflowValidationError("issue_id and artifact are required")
	}
	return nil
}

func workflowValidationError(message string) error {
	return &client.ClientError{Code: core.ErrValidationFailed, Message: message}
}

func (s *Server) callWorkflowTool(ctx context.Context, params toolCallParams) (any, error) {
	ok := map[string]string{"status": "ok"}
	switch params.Name {
	case "record_correction":
		var args struct {
			IssueID string `json:"issue_id"`
			core.CreateCorrectionRequest
		}
		if err := unmarshalArgs(params.Arguments, &args); err != nil {
			return nil, err
		}
		if strings.TrimSpace(args.IssueID) == "" {
			return nil, workflowValidationError("issue_id is required")
		}
		req := args.CreateCorrectionRequest
		actor, err := s.resolveActor(req.Actor, "")
		if err != nil {
			return nil, workflowValidationError(err.Error())
		}
		req.Actor = actor
		if err := core.ValidateCreateCorrection(req); err != nil {
			return nil, workflowValidationError(err.Error())
		}
		id, err := toolOperationID(req.OperationID)
		if err != nil {
			return nil, err
		}
		req.OperationID = id
		event, err := s.client.RecordCorrection(ctx, args.IssueID, req)
		return operationOutcome(id, map[string]core.Event{"event": event}, err)
	case "add_dependency", "remove_dependency":
		var args struct {
			IssueID   string `json:"issue_id"`
			DependsOn string `json:"depends_on"`
			Kind      string `json:"kind"`
			Actor     string `json:"actor"`
		}
		if err := unmarshalArgs(params.Arguments, &args); err != nil {
			return nil, err
		}
		if strings.TrimSpace(args.IssueID) == "" || strings.TrimSpace(args.DependsOn) == "" {
			return nil, workflowValidationError("issue_id and depends_on are required")
		}
		if args.Kind == "" {
			args.Kind = "blocks"
		}
		if !slices.Contains(dependencyKinds, args.Kind) {
			return nil, workflowValidationError("kind must be blocks, parent, related, or discovered-from")
		}
		if params.Name == "add_dependency" {
			actor, err := s.resolveActor(args.Actor, "")
			if err != nil {
				return nil, workflowValidationError(err.Error())
			}
			return ok, s.client.AddDependency(ctx, args.IssueID, core.AddDependencyRequest{
				DependsOn: args.DependsOn, Kind: args.Kind, Actor: actor,
			})
		}
		return ok, s.client.RemoveDependency(ctx, args.IssueID, core.RemoveDependencyRequest{
			DependsOn: args.DependsOn, Kind: args.Kind, Actor: cmp.Or(args.Actor, s.actor),
		})
	case "list_artifact_roots", "list_artifacts":
		var args struct {
			Repo string `json:"repo"`
		}
		if err := unmarshalArgs(params.Arguments, &args); err != nil {
			return nil, err
		}
		if params.Name == "list_artifact_roots" {
			roots, err := s.client.ListArtifactRoots(ctx, args.Repo)
			if roots == nil {
				roots = []core.ArtifactRoot{}
			}
			return map[string]any{"artifact_roots": roots}, err
		}
		artifacts, err := s.client.ListArtifacts(ctx, args.Repo)
		if artifacts == nil {
			artifacts = []core.Artifact{}
		}
		return map[string]any{"artifacts": artifacts}, err
	case "create_artifact":
		var req core.CreateArtifactRequest
		if err := unmarshalArgs(params.Arguments, &req); err != nil {
			return nil, err
		}
		if err := core.ValidateCreateArtifact(req); err != nil {
			return nil, workflowValidationError(strings.TrimPrefix(err.Error(), "validation_failed: "))
		}
		if !core.ValidateArtifactKind(req.Kind) {
			return nil, workflowValidationError("invalid artifact kind")
		}
		artifact, err := s.client.CreateArtifact(ctx, req)
		return map[string]any{"artifact": artifact}, err
	case "list_issue_links", "list_evidence":
		var args struct {
			IssueID string `json:"issue_id"`
		}
		if err := unmarshalArgs(params.Arguments, &args); err != nil {
			return nil, err
		}
		if strings.TrimSpace(args.IssueID) == "" {
			return nil, workflowValidationError("issue_id is required")
		}
		if params.Name == "list_evidence" {
			items, err := s.client.ListEvidence(ctx, args.IssueID)
			if items == nil {
				items = []core.Evidence{}
			}
			return map[string]any{"evidence": items}, err
		}
		links, err := s.client.ListIssueLinks(ctx, args.IssueID)
		if links == nil {
			links = []core.ArtifactRef{}
		}
		return map[string]any{"links": links}, err
	case "link_artifact":
		var args artifactLinkArgs
		if err := unmarshalArgs(params.Arguments, &args); err != nil {
			return nil, err
		}
		if err := args.validate(); err != nil {
			return nil, err
		}
		if args.Relation == "" {
			args.Relation = "implements"
		}
		return ok, s.client.LinkArtifact(ctx, args.IssueID, core.LinkArtifactRequest{
			Artifact: args.Artifact, Relation: args.Relation,
		})
	case "unlink_artifact":
		var args struct {
			artifactLinkArgs
			Actor string `json:"actor"`
		}
		if err := unmarshalArgs(params.Arguments, &args); err != nil {
			return nil, err
		}
		if err := args.validate(); err != nil {
			return nil, err
		}
		return ok, s.client.UnlinkArtifact(ctx, args.IssueID, core.UnlinkArtifactRequest{
			Artifact: args.Artifact, Relation: args.Relation, Actor: cmp.Or(args.Actor, s.actor),
		})
	default:
		return nil, fmt.Errorf("unknown tool: %s", params.Name)
	}
}

func (s *Server) workflowTools() []map[string]any {
	issue := schemaField{name: "issue_id", fieldType: "string", description: "Issue UUID or short ID.", required: true}
	target := schemaField{name: "depends_on", fieldType: "string", description: "Blocker or target issue UUID or short ID.", required: true}
	kind := schemaField{name: "kind", fieldType: "string", description: "Dependency kind.", enum: dependencyKinds, defaultValue: "blocks"}
	actor := schemaField{name: "actor", fieldType: "string", description: "Audit actor. Falls back to DIBS_ACTOR."}
	addActor := actor
	addActor.required = s.actor == ""
	repo := schemaField{name: "repo", fieldType: "string", description: "Repository logical name or UUID."}
	artifactRepo := repo
	artifactRepo.required = true
	artifact := schemaField{name: "artifact", fieldType: "string", description: "Artifact ID or relative path.", required: true}
	return []map[string]any{
		toolDefinition("record_correction", "Append a correction to a note or event on the same issue.", objectSchema([]schemaField{
			issue,
			{name: "target_kind", fieldType: "string", description: "Kind of audit entry being corrected.", required: true,
				enum: []string{core.CorrectionTargetNote, core.CorrectionTargetEvent}},
			{name: "target_id", fieldType: "string", description: "Note or event ID.", required: true},
			{name: "reason", fieldType: "string", description: "Why the entry is being corrected.", required: true},
			{name: "body", fieldType: "string", description: "Corrected audit text.", required: true},
			addActor, invocationModeField(), operationIDField(),
		})),
		toolDefinition("add_dependency", "Add a dependency from an issue to a blocker or target.", objectSchema([]schemaField{issue, target, kind, addActor})),
		toolDefinition("remove_dependency", "Remove a typed dependency edge.", objectSchema([]schemaField{issue, target, kind, actor})),
		toolDefinition("list_artifact_roots", "List registered artifact roots, optionally by repository.", objectSchema([]schemaField{repo})),
		toolDefinition("list_artifacts", "List registered artifacts, optionally by repository.", objectSchema([]schemaField{repo})),
		toolDefinition("create_artifact", "Register a repository artifact.", objectSchema([]schemaField{
			artifactRepo,
			{name: "kind", fieldType: "string", description: "Artifact kind.", required: true,
				enum: []string{"requirements", "design", "tasks", "review", "adr", "decision", "spec", "glossary", "traceability", "readme", "schema", "config", "code", "test", "doc", "sdd", "other"}},
			{name: "relative_path", fieldType: "string", description: "Repository-relative path.", required: true},
			{name: "worktree", fieldType: "string", description: "Worktree reference."},
			{name: "artifact_root_id", fieldType: "string", description: "Registered artifact root ID."},
			{name: "title", fieldType: "string", description: "Artifact title."},
			{name: "external_key", fieldType: "string", description: "External identifier."},
			{name: "status", fieldType: "string", description: "Artifact status."},
		})),
		toolDefinition("list_evidence", "List evidence metadata for one issue.", objectSchema([]schemaField{issue})),
		toolDefinition("list_issue_links", "List an issue's artifact links.", objectSchema([]schemaField{issue})),
		toolDefinition("link_artifact", "Link a registered artifact to an issue.", objectSchema([]schemaField{
			issue, artifact, {name: "relation", fieldType: "string", description: "Link relation.", defaultValue: "implements"},
		})),
		toolDefinition("unlink_artifact", "Remove one or all relations between an issue and an artifact.", objectSchema([]schemaField{
			issue, artifact, {name: "relation", fieldType: "string", description: "Omit to remove all relations to this artifact."}, actor,
		})),
	}
}
