package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/abevz/dibs/internal/core"
)

type fakeClient struct {
	CoordinatorClient // Discussion calls are exercised against the daemon.

	projectsResp           []core.Project
	reposResp              []core.Repository
	worktreesResp          []core.Worktree
	artifactRootsResp      []core.ArtifactRoot
	artifactsResp          []core.Artifact
	issueLinksResp         []core.ArtifactRef
	evidenceResp           []core.Evidence
	lastDependencyReq      core.AddDependencyRequest
	lastDependencyRemoval  core.RemoveDependencyRequest
	lastArtifactReq        core.CreateArtifactRequest
	lastLinkReq            core.LinkArtifactRequest
	lastUnlinkReq          core.UnlinkArtifactRequest
	issuesResp             []core.Issue
	healthResp             core.Health
	getIssueResp           core.Issue
	getLeaseResp           *core.IssueLease
	readyResp              []core.Issue
	createResp             core.Issue
	claimResp              core.ClaimResponse
	heartbeatResp          string
	heartbeatSignal        core.ControlSignal
	lastControlReq         core.ControlChangeRequest
	handoffResp            core.HandoffResponse
	updateResp             core.Issue
	noteResp               core.Note
	notesResp              []core.Note
	eventsResp             []core.Event
	closeResp              core.CloseIssueResult
	operatorCloseResp      core.CloseIssueResult
	operatorReopenResp     core.Issue
	operatorReleaseResp    core.Issue
	lastIssueID            string
	lastHolder             string
	lastTTL                int
	lastSessionID          string
	lastLeaseToken         string
	lastHandoffNote        string
	lastNoteAuthor         string
	lastNoteBody           string
	lastCloseReq           core.CloseIssueRequest
	lastCreateReq          core.CreateIssueRequest
	lastClaimReq           core.ClaimRequest
	lastHeartbeatReq       core.HeartbeatRequest
	lastReleaseReq         core.ReleaseRequest
	lastHandoffReq         core.HandoffRequest
	lastUpdateReq          core.UpdateIssueRequest
	lastOperatorCloseReq   core.OperatorCloseIssueRequest
	lastOperatorReopenReq  core.OperatorReopenIssueRequest
	lastOperatorReleaseReq core.OperatorReleaseIssueRequest
	lastOperatorResetReq   core.OperatorResetAttemptsRequest
	lastAddTagReq          core.AddTagRequest
	lastRemoveTagTag       string
	lastRemoveTagActor     string
	lastReadyTags          []string
}

func (f *fakeClient) Health(context.Context) (core.Health, error) { return f.healthResp, nil }
func (f *fakeClient) ListProjects(context.Context) ([]core.Project, error) {
	return f.projectsResp, nil
}
func (f *fakeClient) ListRepos(context.Context, string) ([]core.Repository, error) {
	return f.reposResp, nil
}
func (f *fakeClient) ListWorktrees(context.Context, string) ([]core.Worktree, error) {
	return f.worktreesResp, nil
}
func (f *fakeClient) ListIssuesWithFilters(context.Context, core.IssueListParams) ([]core.Issue, error) {
	return f.issuesResp, nil
}
func (f *fakeClient) AddDependency(_ context.Context, issueID string, req core.AddDependencyRequest) error {
	f.lastIssueID, f.lastDependencyReq = issueID, req
	return nil
}
func (f *fakeClient) RemoveDependency(_ context.Context, issueID string, req core.RemoveDependencyRequest) error {
	f.lastIssueID, f.lastDependencyRemoval = issueID, req
	return nil
}
func (f *fakeClient) ListArtifactRoots(context.Context, string) ([]core.ArtifactRoot, error) {
	return f.artifactRootsResp, nil
}
func (f *fakeClient) ListArtifacts(context.Context, string) ([]core.Artifact, error) {
	return f.artifactsResp, nil
}
func (f *fakeClient) CreateArtifact(_ context.Context, req core.CreateArtifactRequest) (core.Artifact, error) {
	f.lastArtifactReq = req
	return core.Artifact{Title: req.Title, RelativePath: req.RelativePath}, nil
}
func (f *fakeClient) ListEvidence(_ context.Context, id string) ([]core.Evidence, error) {
	f.lastIssueID = id
	return f.evidenceResp, nil
}
func (f *fakeClient) ListIssueLinks(context.Context, string) ([]core.ArtifactRef, error) {
	return f.issueLinksResp, nil
}
func (f *fakeClient) LinkArtifact(_ context.Context, issueID string, req core.LinkArtifactRequest) error {
	f.lastIssueID, f.lastLinkReq = issueID, req
	return nil
}
func (f *fakeClient) UnlinkArtifact(_ context.Context, issueID string, req core.UnlinkArtifactRequest) error {
	f.lastIssueID, f.lastUnlinkReq = issueID, req
	return nil
}

func (f *fakeClient) GetIssue(context.Context, string) (core.Issue, *core.IssueLease, error) {
	return f.getIssueResp, f.getLeaseResp, nil
}
func (f *fakeClient) ListReadyIssues(_ context.Context, _, _ string, tags []string) ([]core.Issue, error) {
	f.lastReadyTags = tags
	return f.readyResp, nil
}
func (f *fakeClient) CreateIssue(_ context.Context, req core.CreateIssueRequest) (core.Issue, error) {
	f.lastCreateReq = req
	return f.createResp, nil
}
func (f *fakeClient) ClaimIssue(_ context.Context, issueID, holder string, ttlSeconds int) (core.ClaimResponse, error) {
	f.lastIssueID = issueID
	f.lastHolder = holder
	f.lastTTL = ttlSeconds
	return f.claimResp, nil
}
func (f *fakeClient) ClaimIssueWithSession(_ context.Context, issueID, holder string, ttlSeconds int, sessionID string) (core.ClaimResponse, error) {
	f.lastIssueID = issueID
	f.lastHolder = holder
	f.lastTTL = ttlSeconds
	f.lastSessionID = sessionID
	return f.claimResp, nil
}
func (f *fakeClient) ClaimIssueWithSessionAndMode(ctx context.Context, issueID, holder string, ttlSeconds int, sessionID, _ string) (core.ClaimResponse, error) {
	return f.ClaimIssueWithSession(ctx, issueID, holder, ttlSeconds, sessionID)
}
func (f *fakeClient) ClaimIssueWithRequest(_ context.Context, issueID string, req core.ClaimRequest) (core.ClaimResponse, error) {
	f.lastIssueID, f.lastClaimReq = issueID, req
	f.lastHolder, f.lastTTL, f.lastSessionID = req.Holder, req.TTLSeconds, req.SessionID
	return f.claimResp, nil
}
func (f *fakeClient) HeartbeatLease(_ context.Context, issueID, leaseToken string, leaseGeneration int64, ttlSeconds int) (string, error) {
	f.lastIssueID = issueID
	f.lastLeaseToken = leaseToken
	f.lastTTL = ttlSeconds
	return f.heartbeatResp, nil
}
func (f *fakeClient) HeartbeatLeaseWithOperation(ctx context.Context, issueID string, req core.HeartbeatRequest) (string, error) {
	f.lastHeartbeatReq = req
	return f.HeartbeatLease(ctx, issueID, req.LeaseToken, req.LeaseGeneration, req.TTLSeconds)
}
func (f *fakeClient) HeartbeatLeaseStatus(ctx context.Context, issueID string, req core.HeartbeatRequest) (core.HeartbeatResponse, error) {
	expiry, err := f.HeartbeatLeaseWithOperation(ctx, issueID, req)
	return core.HeartbeatResponse{ExpiresAt: expiry, ControlSignal: f.heartbeatSignal}, err
}
func (f *fakeClient) ChangeControl(_ context.Context, req core.ControlChangeRequest) (core.ControlChange, error) {
	f.lastControlReq = req
	return core.ControlChange{Action: req.Action, SetBy: "operator"}, nil
}

func (f *fakeClient) ReleaseLeaseWithOperation(_ context.Context, issueID string, req core.ReleaseRequest) error {
	f.lastIssueID, f.lastReleaseReq = issueID, req
	return nil
}
func (f *fakeClient) HandoffLease(_ context.Context, issueID, leaseToken string, leaseGeneration int64, note string) (core.HandoffResponse, error) {
	f.lastIssueID = issueID
	f.lastLeaseToken = leaseToken
	f.lastHandoffNote = note
	return f.handoffResp, nil
}
func (f *fakeClient) HandoffLeaseWithMode(ctx context.Context, issueID, leaseToken string, leaseGeneration int64, note, _ string) (core.HandoffResponse, error) {
	return f.HandoffLease(ctx, issueID, leaseToken, leaseGeneration, note)
}
func (f *fakeClient) HandoffLeaseWithOperation(ctx context.Context, issueID string, req core.HandoffRequest) (core.HandoffResponse, error) {
	f.lastHandoffReq = req
	return f.HandoffLease(ctx, issueID, req.LeaseToken, req.LeaseGeneration, req.Note)
}
func (f *fakeClient) UpdateIssue(_ context.Context, issueID string, req core.UpdateIssueRequest) (core.Issue, error) {
	f.lastIssueID, f.lastUpdateReq = issueID, req
	return f.updateResp, nil
}
func (f *fakeClient) CreateNote(_ context.Context, issueID, author, body string) (core.Note, error) {
	f.lastIssueID = issueID
	f.lastNoteAuthor = author
	f.lastNoteBody = body
	return f.noteResp, nil
}
func (f *fakeClient) CreateNoteWithMode(ctx context.Context, issueID, author, body, _ string) (core.Note, error) {
	return f.CreateNote(ctx, issueID, author, body)
}
func (f *fakeClient) RecordCorrection(context.Context, string, core.CreateCorrectionRequest) (core.Event, error) {
	return core.Event{}, nil
}

func (f *fakeClient) ListNotes(context.Context, string) ([]core.Note, error) { return f.notesResp, nil }
func (f *fakeClient) ListEvents(context.Context, string) ([]core.Event, error) {
	return f.eventsResp, nil
}
func (f *fakeClient) CloseIssue(_ context.Context, issueID string, req core.CloseIssueRequest) (core.CloseIssueResult, error) {
	f.lastIssueID = issueID
	f.lastCloseReq = req
	return f.closeResp, nil
}
func (f *fakeClient) OperatorCloseIssue(_ context.Context, issueID string, req core.OperatorCloseIssueRequest) (core.CloseIssueResult, error) {
	f.lastIssueID = issueID
	f.lastOperatorCloseReq = req
	return f.operatorCloseResp, nil
}
func (f *fakeClient) OperatorReopenIssue(_ context.Context, issueID string, req core.OperatorReopenIssueRequest) (core.Issue, error) {
	f.lastIssueID = issueID
	f.lastOperatorReopenReq = req
	return f.operatorReopenResp, nil
}

func (f *fakeClient) OperatorReleaseIssue(_ context.Context, issueID string, req core.OperatorReleaseIssueRequest) (core.Issue, error) {
	f.lastIssueID = issueID
	f.lastOperatorReleaseReq = req
	return f.operatorReleaseResp, nil
}

func (f *fakeClient) OperatorResetAttempts(_ context.Context, issueID string, req core.OperatorResetAttemptsRequest) (core.Issue, error) {
	f.lastIssueID, f.lastOperatorResetReq = issueID, req
	return core.Issue{ID: issueID, Status: "open"}, nil
}

func (f *fakeClient) AddTag(_ context.Context, issueID string, req core.AddTagRequest) error {
	f.lastIssueID = issueID
	f.lastAddTagReq = req
	return nil
}

func (f *fakeClient) RemoveTag(_ context.Context, issueID, tag, actor string) error {
	f.lastIssueID = issueID
	f.lastRemoveTagTag = tag
	f.lastRemoveTagActor = actor
	return nil
}

func TestHandleInitialize(t *testing.T) {
	s := NewServer(&fakeClient{}, "tester", "0055")
	resp := s.handleRequest(context.Background(), rpcRequest{
		JSONRPC: "2.0",
		ID:      json.RawMessage("1"),
		Method:  "initialize",
		Params:  json.RawMessage(`{"protocolVersion":"2025-03-26"}`),
	})

	if resp == nil || resp.Error != nil {
		t.Fatalf("expected initialize result, got %+v", resp)
	}
	result := resp.Result.(map[string]any)
	if result["protocolVersion"] != "2025-03-26" {
		t.Fatalf("protocolVersion = %v", result["protocolVersion"])
	}
}

func TestToolsListIncludesCoordinatorTools(t *testing.T) {
	s := NewServer(&fakeClient{}, "tester", "0055")
	resp := s.handleRequest(context.Background(), rpcRequest{
		JSONRPC: "2.0",
		ID:      json.RawMessage("2"),
		Method:  "tools/list",
	})

	if resp == nil || resp.Error != nil {
		t.Fatalf("expected tools/list result, got %+v", resp)
	}
	result := resp.Result.(map[string]any)
	tools := result["tools"].([]map[string]any)
	if len(tools) < 8 {
		t.Fatalf("expected several tools, got %d", len(tools))
	}
}

func TestToolCallClaimIssueUsesDefaultActor(t *testing.T) {
	fake := &fakeClient{claimResp: core.ClaimResponse{LeaseToken: "tok"}}
	s := NewServer(fake, "codex-actor", "0055")
	resp := s.handleRequest(context.Background(), rpcRequest{
		JSONRPC: "2.0",
		ID:      json.RawMessage("3"),
		Method:  "tools/call",
		Params:  json.RawMessage(`{"name":"claim_issue","arguments":{"issue_id":"afc-28","ttl_seconds":900,"session_id":"session-28"}}`),
	})

	if resp == nil || resp.Error != nil {
		t.Fatalf("expected tool result, got %+v", resp)
	}
	if fake.lastHolder != "codex-actor" {
		t.Fatalf("holder = %q, want %q", fake.lastHolder, "codex-actor")
	}
	if fake.lastSessionID != "session-28" {
		t.Fatalf("session_id = %q, want %q", fake.lastSessionID, "session-28")
	}
	callResult := resp.Result.(map[string]any)
	assertClaimChannels(t, callResult, "tok")
}

func TestToolCallHandoffIssueUsesAtomicClientPath(t *testing.T) {
	fake := &fakeClient{handoffResp: core.HandoffResponse{Note: core.Note{ID: "n1"}},
		claimResp: core.ClaimResponse{LeaseToken: "lease-fixture", LeaseGeneration: 1}}
	s := NewServer(fake, "codex-actor", "0055")
	handle := mcpClaim(t, s, "afc-52").LeaseHandle
	invalidReason := mcpWireCall(t, s, "handoff_issue", map[string]any{
		"issue_id": "afc-52", "lease_handle": handle, "lease_generation": 1, "note": "continue", "reason": "unknown",
	})
	if invalidReason["isError"] != true || fake.lastHandoffNote != "" {
		t.Fatalf("invalid reason reached handoff: %v", invalidReason)
	}
	resp := s.handleRequest(context.Background(), rpcRequest{
		JSONRPC: "2.0",
		ID:      json.RawMessage("4"),
		Method:  "tools/call",
		Params:  json.RawMessage(`{"name":"handoff_issue","arguments":{"issue_id":"afc-52","lease_handle":"` + handle + `","lease_generation":1,"note":"continue after review","reason":"review"}}`),
	})

	if resp == nil || resp.Error != nil {
		t.Fatalf("expected handoff tool result, got %+v", resp)
	}
	if fake.lastIssueID != "afc-52" || fake.lastLeaseToken != "lease-fixture" || fake.lastHandoffNote != "continue after review" || fake.lastHandoffReq.Reason != core.HandoffReview {
		t.Fatalf("unexpected handoff call: issue=%q token=%q note=%q", fake.lastIssueID, fake.lastLeaseToken, fake.lastHandoffNote)
	}

	invalid := s.handleRequest(context.Background(), rpcRequest{
		JSONRPC: "2.0",
		ID:      json.RawMessage("5"),
		Method:  "tools/call",
		Params:  json.RawMessage(`{"name":"handoff_issue","arguments":{"issue_id":"afc-52","lease_handle":"` + handle + `","lease_generation":1,"note":"  \t\n"}}`),
	})
	result := invalid.Result.(map[string]any)
	if result["isError"] != true {
		t.Fatalf("blank handoff unexpectedly succeeded: %+v", result)
	}
}

func TestToolCallAddTagUsesDefaultActor(t *testing.T) {
	fake := &fakeClient{}
	s := NewServer(fake, "codex-actor", "0055")
	enableTools(t, s, "workflow")
	resp := s.handleRequest(context.Background(), rpcRequest{
		JSONRPC: "2.0",
		ID:      json.RawMessage("6"),
		Method:  "tools/call",
		Params:  json.RawMessage(`{"name":"add_tag","arguments":{"issue_id":"afc-28","tag":"area/frontend"}}`),
	})

	if resp == nil || resp.Error != nil {
		t.Fatalf("expected tool result, got %+v", resp)
	}
	if fake.lastIssueID != "afc-28" || fake.lastAddTagReq.Tag != "area/frontend" || fake.lastAddTagReq.Actor != "codex-actor" {
		t.Fatalf("unexpected add_tag call: issue=%q req=%+v", fake.lastIssueID, fake.lastAddTagReq)
	}
	callResult := resp.Result.(map[string]any)
	if callResult["isError"] != nil {
		t.Fatalf("unexpected tool error result: %+v", callResult)
	}

	invalid := s.handleRequest(context.Background(), rpcRequest{
		JSONRPC: "2.0",
		ID:      json.RawMessage("7"),
		Method:  "tools/call",
		Params:  json.RawMessage(`{"name":"add_tag","arguments":{"issue_id":"afc-28"}}`),
	})
	result := invalid.Result.(map[string]any)
	if result["isError"] != true {
		t.Fatalf("add_tag without tag unexpectedly succeeded: %+v", result)
	}
}

func TestToolCallRemoveTagUsesDefaultActor(t *testing.T) {
	fake := &fakeClient{}
	s := NewServer(fake, "codex-actor", "0055")
	enableTools(t, s, "workflow")
	resp := s.handleRequest(context.Background(), rpcRequest{
		JSONRPC: "2.0",
		ID:      json.RawMessage("8"),
		Method:  "tools/call",
		Params:  json.RawMessage(`{"name":"remove_tag","arguments":{"issue_id":"afc-28","tag":"area/frontend"}}`),
	})

	if resp == nil || resp.Error != nil {
		t.Fatalf("expected tool result, got %+v", resp)
	}
	if fake.lastIssueID != "afc-28" || fake.lastRemoveTagTag != "area/frontend" || fake.lastRemoveTagActor != "codex-actor" {
		t.Fatalf("unexpected remove_tag call: issue=%q tag=%q actor=%q", fake.lastIssueID, fake.lastRemoveTagTag, fake.lastRemoveTagActor)
	}
	callResult := resp.Result.(map[string]any)
	if callResult["isError"] != nil {
		t.Fatalf("unexpected tool error result: %+v", callResult)
	}
}

func TestToolCallCloseIssuePassesStructuredMetadata(t *testing.T) {
	fake := &fakeClient{closeResp: core.CloseIssueResult{Status: "closed", Branch: "codex/afc-28"},
		claimResp: core.ClaimResponse{LeaseToken: "close-fixture", LeaseGeneration: 3}}
	s := NewServer(fake, "codex-actor", "0055")
	handle := mcpClaim(t, s, "afc-28").LeaseHandle
	resp := s.handleRequest(context.Background(), rpcRequest{
		JSONRPC: "2.0",
		ID:      json.RawMessage("4"),
		Method:  "tools/call",
		Params: json.RawMessage(`{
			"name":"close_issue",
			"arguments":{
				"issue_id":"afc-28",
				"resolution":"done",
				"expected_version":2,
				"lease_handle":"` + handle + `",
				"lease_generation":3,
				"branch":"codex/afc-28",
				"pr_url":"https://example/pr/28",
				"commit_sha":"ddb6d05"
			}
		}`),
	})

	if resp == nil || resp.Error != nil {
		t.Fatalf("expected close tool result, got %+v", resp)
	}
	if fake.lastCloseReq.Branch != "codex/afc-28" || fake.lastCloseReq.PRURL != "https://example/pr/28" || fake.lastCloseReq.CommitSHA != "ddb6d05" || fake.lastCloseReq.LeaseGeneration != 3 {
		t.Fatalf("unexpected close request: %+v", fake.lastCloseReq)
	}
}

func TestOperatorToolsUseExplicitTokenlessRequests(t *testing.T) {
	fake := &fakeClient{
		operatorCloseResp:   core.CloseIssueResult{Status: "closed", Resolution: "done"},
		operatorReopenResp:  core.Issue{Status: "open"},
		operatorReleaseResp: core.Issue{Status: "open"},
	}
	s := NewServer(fake, "operator", "0055")
	s.EnableOperatorControl()

	for _, test := range []struct {
		name string
		args string
	}{
		{
			name: "operator close",
			args: `{"name":"operator_close_issue","arguments":{"issue_id":"afc-50","resolution":"done","expected_version":1,"reason":"parent complete"}}`,
		},
		{
			name: "operator reopen",
			args: `{"name":"operator_reopen_issue","arguments":{"issue_id":"afc-50","expected_version":2,"reason":"needs follow-up"}}`,
		},
		{
			name: "operator release",
			args: `{"name":"operator_release_issue","arguments":{"issue_id":"afc-50","expected_version":3,"reason":"agent crashed, lease token lost"}}`,
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			resp := s.handleRequest(context.Background(), rpcRequest{
				JSONRPC: "2.0", ID: json.RawMessage("5"), Method: "tools/call", Params: json.RawMessage(test.args),
			})
			if resp == nil || resp.Error != nil {
				t.Fatalf("expected operator tool result, got %+v", resp)
			}
		})
	}
	if fake.lastOperatorCloseReq.Reason != "parent complete" || fake.lastOperatorCloseReq.Actor != "operator" {
		t.Fatalf("unexpected operator close request: %+v", fake.lastOperatorCloseReq)
	}
	if fake.lastOperatorReopenReq.Reason != "needs follow-up" || fake.lastOperatorReopenReq.Actor != "operator" {
		t.Fatalf("unexpected operator reopen request: %+v", fake.lastOperatorReopenReq)
	}
	if fake.lastOperatorReleaseReq.Reason != "agent crashed, lease token lost" || fake.lastOperatorReleaseReq.Actor != "operator" {
		t.Fatalf("unexpected operator release request: %+v", fake.lastOperatorReleaseReq)
	}

	resp := s.handleRequest(context.Background(), rpcRequest{
		JSONRPC: "2.0", ID: json.RawMessage("6"), Method: "tools/call",
		Params: json.RawMessage(`{"name":"operator_close_issue","arguments":{"issue_id":"afc-50","resolution":"done","expected_version":1,"reason":"parent complete","lease_token":"fake"}}`),
	})
	result := resp.Result.(map[string]any)
	if result["isError"] != true {
		t.Fatalf("operator tool accepted a lease token: %+v", result)
	}
}

func TestRunProcessesNewlineMessages(t *testing.T) {
	fake := &fakeClient{healthResp: core.Health{Name: "af-coordinator", Status: "ok"}}
	s := NewServer(fake, "tester", "0055")

	request := `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"health","arguments":{}}}`
	input := request + "\n"
	var out bytes.Buffer
	if err := s.Run(context.Background(), strings.NewReader(input), &out); err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	if strings.Contains(out.String(), "Content-Length:") || !strings.HasSuffix(out.String(), "\n") {
		t.Fatalf("expected newline JSON response, got %q", out.String())
	}
	if !strings.Contains(out.String(), `"status":"ok"`) {
		t.Fatalf("expected health payload in response, got %q", out.String())
	}
}

func TestMCPControlToolsNeedOperatorMode(t *testing.T) {
	fake := &fakeClient{}
	s := NewServer(fake, "owner-label", "fixture")
	params := toolCallParams{Name: "control_pause", Arguments: json.RawMessage(
		`{"target_kind":"global","reason":"maintenance","operation_id":"mcp-control-pause"}`)}
	if _, err := s.callTool(t.Context(), params); err == nil || fake.lastControlReq.Action != "" {
		t.Fatalf("ordinary MCP used operator control: %v", err)
	}
	for _, tool := range s.tools() {
		if strings.HasPrefix(tool["name"].(string), "control_") {
			t.Fatalf("ordinary MCP advertised %v", tool["name"])
		}
	}
	s.EnableOperatorControl()
	got, err := s.callTool(t.Context(), params)
	if err != nil || fake.lastControlReq.Action != core.ControlPause || fake.lastControlReq.Actor != "owner-label" {
		t.Fatalf("operator tool = %v, request = %+v, err = %v", got, fake.lastControlReq, err)
	}
}

func TestMCPHeartbeatKeepsControlReference(t *testing.T) {
	fake := &fakeClient{
		claimResp:     core.ClaimResponse{LeaseToken: "fixture-token", LeaseGeneration: 1},
		heartbeatResp: "2026-11-27T20:00:00Z",
		heartbeatSignal: core.ControlSignal{Control: core.ControlPause, Reason: "maintenance",
			Ref: &core.ControlRef{ControlTarget: core.ControlTarget{Kind: "global"}, Revision: 42}},
	}
	s := NewServer(fake, "worker", "fixture")
	handle := mcpClaim(t, s, "demo-1").LeaseHandle
	result, err := s.callTool(t.Context(), toolCallParams{Name: "heartbeat_issue", Arguments: json.RawMessage(
		`{"issue_id":"demo-1","lease_handle":"` + handle + `","lease_generation":1,"ttl_seconds":600}`)})
	if err != nil {
		t.Fatal(err)
	}
	typed := result.(map[string]any)
	ref, ok := typed["control_ref"].(map[string]any)
	if !ok || ref["revision"] != float64(42) || typed["expires_at"] != fake.heartbeatResp {
		t.Fatalf("heartbeat result = %v", result)
	}
}

func TestMCPOperatorClaimIsSeparateFromStockClaim(t *testing.T) {
	fake := &fakeClient{claimResp: core.ClaimResponse{LeaseToken: "fixture-lease"}}
	s := NewServer(fake, "owner-label", "fixture")
	exposed := func(name string) bool {
		for _, tool := range s.tools() {
			if tool["name"] == name {
				return true
			}
		}
		return false
	}
	operator := toolCallParams{Name: "operator_claim_issue", Arguments: json.RawMessage(
		`{"issue_id":"demo-1","reason":"inspect","ttl_seconds":73,"session_id":"fixture","invocation_mode":"scheduled","operation_id":"operator-claim-test"}`)}
	if exposed(operator.Name) {
		t.Fatal("stock MCP advertised operator claim")
	}
	if _, err := s.callTool(t.Context(), operator); err == nil {
		t.Fatal("stock MCP routed operator claim")
	}
	s.EnableOperatorControl()
	if !exposed(operator.Name) {
		t.Fatal("operator MCP omitted operator claim")
	}
	for _, params := range []toolCallParams{
		{Name: "claim_issue", Arguments: json.RawMessage(`{"issue_id":"demo-1","operator_override":true}`)},
		{Name: "operator_claim_issue", Arguments: json.RawMessage(`{"issue_id":"demo-1","reason":"  "}`)},
	} {
		if _, err := s.callTool(t.Context(), params); err == nil || fake.lastClaimReq != (core.ClaimRequest{}) {
			t.Fatalf("invalid tool request reached coordinator: %+v, %v", fake.lastClaimReq, err)
		}
	}
	result := s.handleToolCall(t.Context(), rpcRequest{Params: json.RawMessage(`{"name":"operator_claim_issue","arguments":` + string(operator.Arguments) + `}`)})
	got := result.Result.(map[string]any)
	assertClaimChannels(t, got, "fixture-lease")
	want := core.ClaimRequest{Holder: "owner-label", TTLSeconds: 73, SessionID: "fixture",
		InvocationMode: "scheduled", OperationID: "operator-claim-test",
		OperatorOverride: true, OverrideReason: "inspect"}
	if fake.lastIssueID != "demo-1" || fake.lastClaimReq != want {
		t.Fatalf("operator claim result=%v req=%+v", got, fake.lastClaimReq)
	}
}

func TestMCPOperatorAttemptReset(t *testing.T) {
	fake := &fakeClient{}
	s := NewServer(fake, "operator-label", "fixture")
	const tool = "operator_reset_attempts"
	exposed := func() bool {
		for _, definition := range s.tools() {
			if definition["name"] == tool {
				return true
			}
		}
		return false
	}
	params := toolCallParams{Name: tool, Arguments: json.RawMessage(
		`{"issue_id":"demo-1","reason":"reviewed","operation_id":"reset-attempt-tool"}`)}
	if exposed() {
		t.Fatal("stock MCP advertised reset attempts")
	}
	if _, err := s.callTool(t.Context(), params); err == nil || fake.lastIssueID != "" {
		t.Fatalf("stock MCP routed reset attempts: %v", err)
	}
	s.EnableOperatorControl()
	if !exposed() {
		t.Fatal("operator MCP omitted reset attempts")
	}
	for _, invalid := range []string{
		`{"issue_id":"demo-1"}`, `{"reason":"reviewed"}`, `{"issue_id":"demo-1","reason":"reviewed","expected_version":0}`,
	} {
		if _, err := s.callTool(t.Context(), toolCallParams{Name: tool, Arguments: json.RawMessage(invalid)}); err == nil || fake.lastIssueID != "" {
			t.Fatalf("invalid reset reached coordinator: %v", err)
		}
	}
	out, err := s.callTool(t.Context(), params)
	want := core.OperatorResetAttemptsRequest{Actor: "operator-label", Reason: "reviewed",
		ExpectedVersion: core.LatestIssueVersion, OperationID: "reset-attempt-tool"}
	if err != nil || fake.lastIssueID != "demo-1" || fake.lastOperatorResetReq != want {
		t.Fatalf("reset outcome=%v req=%+v err=%v", out, fake.lastOperatorResetReq, err)
	}
}

func (f *fakeClient) ControlStatus(context.Context, core.ControlStatusRequest) (core.ControlStatus, error) {
	return core.ControlStatus{}, nil
}
