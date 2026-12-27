package mcp

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/abevz/dibs/internal/client"
	"github.com/abevz/dibs/internal/core"
	"github.com/abevz/dibs/internal/lifecycle"
)

const storedIssueID = "7f32be8a-7276-4f82-bf91-820c5d06035b"

func sessionFixture(t *testing.T) (*leaseFixtureClient, func(string, string) *Server) {
	t.Helper()
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	for _, key := range []string{"DIBS_MCP_SESSION_KEY", "ORCA_AGENT_SESSION_ID", "CLAUDE_SESSION_ID", "CODEX_SESSION_ID", "DIBS_RENEW_MIN_INTERVAL"} {
		t.Setenv(key, "")
	}
	f := &leaseFixtureClient{fakeClient: &fakeClient{
		getIssueResp:  core.Issue{ID: storedIssueID, ShortID: "test-1", Version: 1},
		claimResp:     core.ClaimResponse{LeaseToken: "private-fixture-token", AttemptID: "attempt", LeaseGeneration: 2, Version: 2, ExpiresAt: time.Now().UTC().Add(time.Minute).Format(time.RFC3339)},
		heartbeatResp: time.Now().UTC().Add(2 * time.Minute).Format(time.RFC3339),
		updateResp:    core.Issue{Version: 3},
	}}
	return f, func(key, socket string) *Server {
		t.Helper()
		t.Setenv("DIBS_SESSION_KEY", key)
		server := NewServer(f, "test", "test")
		if err := server.ConfigureSession(socket); err != nil {
			t.Fatal(err)
		}
		return server
	}
}

func TestStoredHandleIsolationAndRecovery(t *testing.T) {
	f, start := sessionFixture(t)
	a := start("a", "socket")
	claimArgs := map[string]any{"issue_id": "test-1", "operation_id": "named-session-claim", "ttl_seconds": 60}
	f.getLeaseResp = &core.IssueLease{AttemptID: f.claimResp.AttemptID, LeaseGeneration: f.claimResp.LeaseGeneration, ExpiresAt: f.claimResp.ExpiresAt}
	claim := claimFromMCPResult(t, mcpWireCall(t, a, "claim_issue", claimArgs))
	args := map[string]any{"issue_id": storedIssueID, "lease_generation": claim.LeaseGeneration, "lease_handle": claim.LeaseHandle}
	for _, other := range []*Server{start("b", "socket"), start("a", "other"), start("", "socket")} {
		requireMCPError(t, mcpWireCall(t, other, "heartbeat_issue", args), invalidLeaseHandle)
	}
	if f.lastHeartbeatReq.LeaseToken != "" {
		t.Fatal("foreign handle reached daemon")
	}
	b := start("a", "socket")
	if replay := claimFromMCPResult(t, mcpWireCall(t, b, "claim_issue", claimArgs)); replay.LeaseHandle != claim.LeaseHandle {
		t.Fatal("replaced handle on replay")
	}
	f.hbErr = &client.ClientError{Code: core.ErrConflict, Message: "failed " + f.claimResp.LeaseToken}
	failed := mcpWireCall(t, b, "heartbeat_issue", args)
	requireMCPError(t, failed, core.ErrConflict)
	assertMCPSecretAbsent(t, failed, f.claimResp.LeaseToken)
	f.hbErr = nil
	githubContent(t, mcpWireCall(t, b, "heartbeat_issue", args))
	r, err := a.store.Load(storedIssueID)
	if err != nil || r.ExpiresAt != f.heartbeatResp || r.LeaseHandle != claim.LeaseHandle || r.TTLSeconds != 60 {
		t.Fatal("heartbeat did not persist")
	}
	prior := f.lastHeartbeatReq.OperationID
	for _, tool := range []string{"add_note", "update_issue"} {
		r.LastRenewedAt = time.Now().Add(-2 * time.Minute)
		r.ExpiresAt = time.Now().UTC().Add(30 * time.Second).Format(time.RFC3339)
		if err := a.store.Save(r); err != nil {
			t.Fatal(err)
		}
		current := start("a", "socket")
		if tool == "add_note" {
			githubContent(t, mcpWireCall(t, current, tool, map[string]any{"issue_id": "test-1", "body": "progress"}))
		} else {
			args["title"], args["expected_version"] = "new title", 2
			githubContent(t, mcpWireCall(t, current, tool, args))
			if f.lastUpdateReq.LeaseToken != r.LeaseToken {
				t.Fatal("update lost its lease")
			}
		}
		op := f.lastHeartbeatReq.OperationID
		if op == "" || op == prior || f.lastHeartbeatReq.TTLSeconds != 60 {
			t.Fatal("missing activity renewal", tool)
		}
		githubContent(t, mcpWireCall(t, start("a", "socket"), "add_note", map[string]any{"issue_id": storedIssueID, "body": "progress"}))
		if f.lastHeartbeatReq.OperationID != op {
			t.Fatal("restart bypassed rate limit")
		}
		prior = op
	}
	f.getLeaseResp = nil
	requireMCPError(t, mcpWireCall(t, b, "claim_issue", claimArgs), core.ErrLeaseExpired)
	if _, err := b.store.Load(storedIssueID); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("historical claim resurrected ownership")
	}
}

func TestStoredHandleRetirement(t *testing.T) {
	for _, tool := range []string{"handoff_issue", "close_issue", "release_issue", "update_issue", "heartbeat_issue"} {
		t.Run(tool, func(t *testing.T) {
			f, start := sessionFixture(t)
			a := start("a", "socket")
			claim := mcpClaim(t, a, "test-1")
			args := map[string]any{"issue_id": "test-1", "lease_generation": claim.LeaseGeneration, "lease_handle": claim.LeaseHandle}
			switch tool {
			case "handoff_issue":
				args["note"] = "ready"
			case "close_issue":
				args["resolution"], args["expected_version"] = "done", "latest"
			case "update_issue":
				args["release_lease"], args["expected_version"] = true, 2
			case "heartbeat_issue":
				f.hbErr = &client.ClientError{Code: core.ErrLeaseExpired}
			}
			result := mcpWireCall(t, start("a", "socket"), tool, args)
			if f.hbErr == nil {
				githubContent(t, result)
			} else {
				requireMCPError(t, result, core.ErrLeaseExpired)
			}
			if _, err := a.store.Load(storedIssueID); !errors.Is(err, os.ErrNotExist) {
				t.Fatal("stale handle retained")
			}
			requireMCPError(t, mcpWireCall(t, a, tool, args), invalidLeaseHandle)
		})
	}
	t.Run("heartbeat_pending_stop_preserves_handle", func(t *testing.T) {
		f, start := sessionFixture(t)
		a := start("a", "socket")
		claim := mcpClaim(t, a, "test-1")
		args := map[string]any{"issue_id": "test-1", "lease_generation": claim.LeaseGeneration, "lease_handle": claim.LeaseHandle}
		f.hbErr = &client.ClientError{Code: core.ErrControlStopped, Message: "lease renewal stopped by operator"}
		requireMCPError(t, mcpWireCall(t, start("a", "socket"), "heartbeat_issue", args), core.ErrControlStopped)
		if _, err := a.store.Load(storedIssueID); err != nil {
			t.Fatalf("pending stop deleted handle: %v", err)
		}
		args["note"] = "winding down after stop"
		githubContent(t, mcpWireCall(t, start("a", "socket"), "handoff_issue", args))
		if _, err := a.store.Load(storedIssueID); !errors.Is(err, os.ErrNotExist) {
			t.Fatal("handle retained after handoff")
		}
	})
}

func TestAnonymousActivityStaysInMemory(t *testing.T) {
	f, start := sessionFixture(t)
	a := start("", "socket")
	claim := mcpClaim(t, a, "test-1")
	args := map[string]any{"issue_id": "test-1", "lease_handle": claim.LeaseHandle, "lease_generation": claim.LeaseGeneration}
	requireMCPError(t, mcpWireCall(t, start("", "socket"), "heartbeat_issue", args), invalidLeaseHandle)
	if _, err := os.Stat(filepath.Join(os.Getenv("XDG_STATE_HOME"), "dibs")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("anonymous session used disk")
	}
	t.Setenv("DIBS_RENEW_MIN_INTERVAL", "1s")
	now := a.leases.now().Add(2 * time.Second)
	a.leases.now = func() time.Time { return now }
	note := map[string]any{"issue_id": "test-1", "body": "progress"}
	githubContent(t, mcpWireCall(t, a, "add_note", note))
	op := f.lastHeartbeatReq.OperationID
	githubContent(t, mcpWireCall(t, a, "add_note", note))
	if op == "" || f.lastHeartbeatReq.OperationID != op {
		t.Fatal("anonymous renewal interval")
	}
}

func TestStoredHeartbeatTTLAndStaleExpiry(t *testing.T) {
	f, start := sessionFixture(t)
	s := start("a", "socket")
	claim := mcpClaim(t, s, "test-1")
	f.heartbeatResp = time.Now().UTC().Add(4 * time.Hour).Format(time.RFC3339)
	args := map[string]any{"issue_id": "test-1", "lease_handle": claim.LeaseHandle, "lease_generation": claim.LeaseGeneration, "ttl_seconds": 14400}
	githubContent(t, mcpWireCall(t, s, "heartbeat_issue", args))
	r, err := s.store.Load(storedIssueID)
	if err != nil {
		t.Fatal(err)
	}
	if r.TTLSeconds != 14400 {
		t.Errorf("heartbeat TTL = %d", r.TTLSeconds)
	}
	f.getLeaseResp = &core.IssueLease{AttemptID: r.AttemptID, LeaseGeneration: r.LeaseGeneration, ExpiresAt: r.ExpiresAt}
	r.ExpiresAt = time.Now().UTC().Add(-time.Minute).Format(time.RFC3339)
	if err := s.store.Save(r); err != nil {
		t.Fatal(err)
	}
	h, err := start("a", "socket").resolveStoredHandle(t.Context(), "test-1", claim.LeaseHandle, r.LeaseGeneration)
	if err != nil {
		t.Fatal(err)
	}
	defer h.session.End()
	got, err := s.store.Load(storedIssueID)
	if err != nil || got.ExpiresAt != f.heartbeatResp || got.LeaseToken != r.LeaseToken || got.LeaseHandle != claim.LeaseHandle {
		t.Fatal("live lease lost", err)
	}
}

func TestPendingClaimReportsOriginalOperation(t *testing.T) {
	f, start := sessionFixture(t)
	s := start("a", "socket")
	req := core.ClaimRequest{OperationID: "lost-reply", Holder: "tester", InvocationMode: core.InvocationModeUnknown}
	data, err := json.Marshal(req)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.store.Save(lifecycle.Record{IssueID: storedIssueID, ShortID: "test-1", State: lifecycle.ClaimPending, PendingOpID: req.OperationID, PendingOpKind: "claim", PendingRequest: data, Holder: req.Holder, IssueVersion: 1}); err != nil {
		t.Fatal(err)
	}
	f.getLeaseResp = &core.IssueLease{AttemptID: f.claimResp.AttemptID, LeaseGeneration: f.claimResp.LeaseGeneration, ExpiresAt: f.claimResp.ExpiresAt}
	args := map[string]any{"issue_id": "test-1", "holder": "tester"}
	result := mcpWireCall(t, s, "claim_issue", args)
	payload := requireMCPError(t, result, "")
	assertMCPSecretAbsent(t, result, f.claimResp.LeaseToken)
	if payload["operation_id"] != req.OperationID || !strings.Contains(payload["message"].(string), req.OperationID) {
		t.Fatal("missing original operation", payload)
	}
	args["operation_id"] = req.OperationID
	claimFromMCPResult(t, mcpWireCall(t, s, "claim_issue", args))
}

func TestConfigureSessionSkipsBrokenRecords(t *testing.T) {
	f, start := sessionFixture(t)
	s := start("a", "socket")
	claim := mcpClaim(t, s, "test-1")
	dir := filepath.Join(s.store.Root, s.store.CoordinatorID, s.store.SessionKey)
	bad := filepath.Join(dir, "7f32be8a-7276-4f82-bf91-820c5d06035c.json")
	if err := os.WriteFile(bad, []byte(`{"lease_token":"private-data"`), 0600); err != nil {
		t.Fatal(err)
	}
	restarted := start("a", "socket")
	if restarted.store == nil || restarted.leases.stored[storedIssueID] != f.claimResp.LeaseToken {
		t.Fatal("valid record not tracked")
	}
	h, err := restarted.resolveStoredHandle(t.Context(), "test-1", claim.LeaseHandle, claim.LeaseGeneration)
	if err != nil {
		t.Fatal(err)
	}
	h.session.End()
	if err := os.Remove(filepath.Join(dir, storedIssueID+".json")); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(bad, 0644); err != nil {
		t.Fatal(err)
	}
	if start("a", "socket").store == nil {
		t.Fatal("lost session with only unreadable records")
	}
	if err := os.Chmod(dir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := s.ConfigureSession("socket"); err == nil || s.store != nil {
		t.Fatal("accepted unsafe directory")
	}
}
