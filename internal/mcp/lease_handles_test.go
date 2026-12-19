package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/abevz/dibs/internal/client"
	"github.com/abevz/dibs/internal/core"
	"github.com/abevz/dibs/internal/ghsync"
	"github.com/abevz/dibs/internal/testsocket"
)

var leaseHandlePattern = regexp.MustCompile(`^lh_[0-9a-f]{32}$`)

func assertClaimChannels(t *testing.T, result map[string]any, secret string) {
	t.Helper()
	payload := githubContent(t, result)
	handle, _ := payload["lease_handle"].(string)
	_, text := checkMCPDataBlock(t, result)
	if !leaseHandlePattern.MatchString(handle) || text["lease_handle"] != handle {
		t.Fatalf("claim lacks matching session handles in both channels: %v", result)
	}
	for _, channel := range []any{payload, text} {
		data, err := json.Marshal(channel)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(data), `"lease_token"`) || (secret != "" && strings.Contains(string(data), secret)) {
			t.Fatal("claim serialized a raw credential")
		}
	}
}

func mcpClaim(t *testing.T, s *Server, id string) claimToolResult {
	t.Helper()
	return claimFromMCPResult(t, mcpWireCall(t, s, "claim_issue", map[string]any{"issue_id": id}))
}

func requireMCPError(t *testing.T, result map[string]any, code string) map[string]any {
	t.Helper()
	payload, ok := result["structuredContent"].(map[string]any)
	if result["isError"] != true || !ok || (code != "" && payload["code"] != code) {
		t.Fatalf("expected MCP error %q, got %v", code, result)
	}
	return payload
}

func TestMCPLeaseHandleSchemaAudit(t *testing.T) {
	s := NewServer(&fakeClient{}, "test", "test")
	s.EnableOperatorControl()
	result := s.handleRequest(t.Context(), rpcRequest{JSONRPC: "2.0", ID: json.RawMessage("1"), Method: "tools/list"})
	tools := result.Result.(map[string]any)["tools"].([]map[string]any)
	want := map[string]bool{
		"heartbeat_issue": true, "release_issue": true, "handoff_issue": true, "close_issue": true, "update_issue": false,
	}
	for _, tool := range tools {
		name := tool["name"].(string)
		schema := tool["inputSchema"].(map[string]any)
		data, err := json.Marshal(schema)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(data), "lease_token") {
			t.Errorf("%s exposes lease_token", name)
		}
		required, ok := want[name]
		if !ok {
			continue
		}
		props := schema["properties"].(map[string]any)
		fields := schema["required"].([]string)
		for field, kind := range map[string]string{"lease_handle": "string", "lease_generation": "integer"} {
			property, ok := props[field].(map[string]any)
			if !ok || property["type"] != kind || slices.Contains(fields, field) != required {
				t.Errorf("%s wrong contract for %s: %v", name, field, schema)
			}
		}
		delete(want, name)
	}
	if len(want) != 0 {
		t.Fatalf("missing lifecycle tools: %v", want)
	}
}

func TestMCPRejectsRawLeaseTokenOnAnyTool(t *testing.T) {
	s := NewServer(&fakeClient{}, "test", "test")
	s.EnableOperatorControl()
	const secret = "raw-token-never-accepted"
	for _, tool := range s.tools() {
		name := tool["name"].(string)
		t.Run(name, func(t *testing.T) {
			result := mcpWireCall(t, s, name, map[string]any{"lease_token": secret})
			payload := requireMCPError(t, result, invalidLeaseHandle)
			text := mcpResultText(t, result)
			if !strings.Contains(payload["message"].(string), "use lease_handle") ||
				!strings.Contains(text, "use lease_handle") || strings.Contains(text, secret) ||
				strings.Contains(payload["message"].(string), secret) {
				t.Fatal("raw credential rejection must identify the replacement and omit the secret")
			}
		})
	}
}

func TestMCPLeaseHandleReconnectAndReplay(t *testing.T) {
	t.Setenv("DIBS_MAX_AUTO_ATTEMPTS", "3")
	c := startMCPTestDaemon(t)
	issue := createLeaseTestIssue(t, c)
	first := NewServer(c, "test", "test")
	args := map[string]any{"issue_id": issue.ShortID, "ttl_seconds": 30, "operation_id": "claim-handle-reconnect"}
	firstResult := mcpWireCall(t, first, "claim_issue", args)
	firstClaim := claimFromMCPResult(t, firstResult)
	secret := first.leases.entries[firstClaim.LeaseHandle].leaseToken
	assertClaimChannels(t, firstResult, secret)
	replayed := mcpWireCall(t, first, "claim_issue", args)
	if !equalJSON(firstResult["structuredContent"], replayed["structuredContent"]) {
		t.Fatal("same-session claim replay changed the structured result")
	}

	// Run has already returned on stdin EOF. A new session cannot use the old
	// handle, while exact claim replay confirms that the daemon kept the lease.
	githubContent(t, mcpWireCall(t, first, "heartbeat_issue", map[string]any{
		"issue_id": issue.ID, "lease_handle": firstClaim.LeaseHandle, "lease_generation": firstClaim.LeaseGeneration, "ttl_seconds": 600,
	}))
	second := NewServer(c, "test", "test")
	originalExpiry, err := time.Parse(time.RFC3339, firstClaim.ExpiresAt)
	if err != nil {
		t.Fatal(err)
	}
	second.leases.now = func() time.Time { return originalExpiry.Add(time.Second) }
	hb := map[string]any{"issue_id": issue.ID, "lease_handle": firstClaim.LeaseHandle, "lease_generation": firstClaim.LeaseGeneration}
	requireMCPError(t, mcpWireCall(t, second, "heartbeat_issue", hb), invalidLeaseHandle)
	got, lease, err := c.GetIssue(t.Context(), issue.ID)
	if err != nil || got.Status != "in_progress" || lease == nil || lease.LeaseGeneration != firstClaim.LeaseGeneration {
		t.Fatalf("daemon lost the claim on MCP disconnect: status=%q lease=%v error=%v", got.Status, lease != nil, err)
	}
	secondResult := mcpWireCall(t, second, "claim_issue", args)
	secondClaim := claimFromMCPResult(t, secondResult)
	assertClaimChannels(t, secondResult, secret)
	if secondClaim.LeaseHandle == firstClaim.LeaseHandle || secondClaim.LeaseGeneration != firstClaim.LeaseGeneration ||
		secondClaim.AttemptID != firstClaim.AttemptID {
		t.Fatal("reconnect did not give the existing attempt a fresh handle")
	}
	hb["lease_handle"] = secondClaim.LeaseHandle
	githubContent(t, mcpWireCall(t, second, "heartbeat_issue", hb))
	update := map[string]any{"issue_id": issue.ID, "lease_handle": secondClaim.LeaseHandle, "lease_generation": secondClaim.LeaseGeneration,
		"expected_version": secondClaim.Version, "title": "Updated after reconnect"}
	githubContent(t, mcpWireCall(t, second, "update_issue", update))
	closeArgs := map[string]any{"issue_id": issue.ID, "lease_handle": secondClaim.LeaseHandle, "lease_generation": secondClaim.LeaseGeneration,
		"expected_version": "latest", "resolution": "done"}
	githubContent(t, mcpWireCall(t, second, "close_issue", closeArgs))
	stale := mcpWireCall(t, second, "heartbeat_issue", hb)
	requireMCPError(t, stale, "lease_expired")
	assertMCPSecretAbsent(t, stale, secret)
	closed, _, err := c.GetIssue(t.Context(), issue.ID)
	if err != nil {
		t.Fatal(err)
	}
	update["expected_version"] = closed.Version
	requireMCPError(t, mcpWireCall(t, second, "update_issue", update), "lease_expired")
}

func createLeaseTestIssue(t *testing.T, c *client.Client) core.Issue {
	t.Helper()
	if _, err := c.CreateProject(t.Context(), "afc", "Test project", ""); err != nil {
		t.Fatal(err)
	}
	issue, err := c.CreateIssue(t.Context(), core.CreateIssueRequest{
		Project: "afc", ScopeKind: "project", Title: "Lease handle fixture", Actor: "test",
	})
	if err != nil {
		t.Fatal(err)
	}
	return issue
}

type leaseFixtureClient struct {
	*fakeClient
	issueErr error
	calls    int
	hbErr    error
}

func (f *leaseFixtureClient) GetIssue(ctx context.Context, id string) (core.Issue, *core.IssueLease, error) {
	f.calls++
	if f.issueErr != nil {
		return core.Issue{}, nil, f.issueErr
	}
	return f.fakeClient.GetIssue(ctx, id)
}

func (f *leaseFixtureClient) HeartbeatLeaseStatus(ctx context.Context, id string, req core.HeartbeatRequest) (core.HeartbeatResponse, error) {
	if f.hbErr != nil {
		return core.HeartbeatResponse{}, f.hbErr
	}
	return f.fakeClient.HeartbeatLeaseStatus(ctx, id, req)
}

func TestMCPLeaseHandleBindingAndExpiryRefresh(t *testing.T) {
	now := time.Date(2026, 12, 8, 10, 0, 0, 0, time.UTC)
	const uuid = "e16f7ef9-8aa1-49f7-af23-1d755221812d"
	f := &leaseFixtureClient{issueErr: errors.New("temporary read error"), fakeClient: &fakeClient{
		claimResp:     core.ClaimResponse{LeaseToken: "lease-credential-1", LeaseGeneration: 3, ExpiresAt: now.Add(time.Minute).Format(time.RFC3339)},
		getIssueResp:  core.Issue{ID: uuid, ShortID: "afc-1"},
		heartbeatResp: now.Add(5 * time.Minute).Format(time.RFC3339),
	}}
	s := NewServer(f, "test", "test")
	s.leases.now = func() time.Time { return now }
	claim := mcpClaim(t, s, "afc-1")
	f.issueErr = nil
	heartbeat := func(id, handle string, generation int64) map[string]any {
		return mcpWireCall(t, s, "heartbeat_issue", map[string]any{"issue_id": id, "lease_handle": handle, "lease_generation": generation})
	}
	githubContent(t, heartbeat(uuid, claim.LeaseHandle, 3))
	if f.calls != 2 || s.leases.entries[claim.LeaseHandle].issueUUID != uuid {
		t.Fatal("alternate UUID lookup did not verify and backfill the claim binding")
	}
	requireMCPError(t, heartbeat("afc-2", claim.LeaseHandle, 3), invalidLeaseHandle)
	requireMCPError(t, heartbeat("afc-1", claim.LeaseHandle, 4), "lease_generation_mismatch")
	requireMCPError(t, heartbeat("afc-1", "lh_"+strings.Repeat("a", 32), 3), invalidLeaseHandle)
	requireMCPError(t, heartbeat("afc-1", "malformed", 3), invalidLeaseHandle)
	now = now.Add(2 * time.Minute)
	githubContent(t, heartbeat("afc-1", claim.LeaseHandle, 3))
	if f.calls != 2 {
		t.Fatal("known issue binding should need no additional lookup")
	}
	now = now.Add(4 * time.Minute)
	requireMCPError(t, heartbeat("afc-1", claim.LeaseHandle, 3), invalidLeaseHandle)
	if len(s.leases.entries) != 0 {
		t.Fatal("expired handle survived lookup")
	}
}

func TestLeaseHandleStoreEvictionAndReplay(t *testing.T) {
	now := time.Date(2026, 12, 8, 10, 0, 0, 0, time.UTC)
	store := newLeaseHandles()
	store.now, store.capacity = func() time.Time { return now }, 2
	expiry := now.Add(time.Hour)
	put := func(shortID, uuid, token string, expiresAt time.Time) string {
		t.Helper()
		handle, err := store.put(leaseHandle{shortID: shortID, issueUUID: uuid, leaseToken: token, leaseGeneration: 1, expiresAt: expiresAt})
		if err != nil {
			t.Fatal(err)
		}
		return handle
	}
	first := put("afc-1", "", "secret-one", expiry)
	now = now.Add(time.Second)
	second := put("afc-2", "", "secret-two", expiry)
	if got := put("afc-1", "uuid-1", "secret-one", expiry); got != first || store.entries[first].issueUUID != "uuid-1" {
		t.Fatal("claim replay did not backfill and reuse the handle")
	}
	third := put("afc-3", "", "secret-three", expiry.Add(time.Hour))
	if store.entries[first] != nil || store.entries[second] == nil || store.entries[third] == nil || len(store.entries) != 2 {
		t.Fatal("equal-expiry eviction should choose the earliest creation")
	}
	if store.redactor().Replace("secret-one and secret-three") != "[REDACTED] and [REDACTED]" {
		t.Fatal("evicted and active tokens must both be redacted")
	}
	fourth := put("afc-4", "", "secret-four", expiry.Add(2*time.Hour))
	if store.entries[second] != nil || store.entries[third] == nil || store.entries[fourth] == nil {
		t.Fatal("capacity eviction should choose the earliest expiry")
	}
	now = expiry.Add(3 * time.Hour)
	put("afc-5", "", "secret-five", now.Add(time.Minute))
	if len(store.entries) != 1 {
		t.Fatal("put should first evict expired entries")
	}
	for i := range recentLeaseTokenCapacity + 10 {
		store.remember(fmt.Sprintf("history-secret-%d", i))
	}
	if len(store.recent) != recentLeaseTokenCapacity {
		t.Fatal("the redaction history must stay bounded")
	}
}

func assertMCPSecretAbsent(t *testing.T, result map[string]any, secret string) {
	t.Helper()
	data, err := json.Marshal(result["structuredContent"])
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), secret) || strings.Contains(mcpResultText(t, result), secret) {
		t.Fatal("raw secret appeared in an MCP result")
	}
}

func TestMCPLeaseSecretsRedactedAcrossResponses(t *testing.T) {
	const secret = "a-session-lease-secret"
	f := &leaseFixtureClient{fakeClient: &fakeClient{
		claimResp: core.ClaimResponse{LeaseToken: secret, LeaseGeneration: 1,
			LastHandoff: &core.Note{Body: "prior output " + secret}},
		getIssueResp: core.Issue{ShortID: "afc-1", Title: "title with " + secret},
	}}
	s := NewServer(f, "test", "test")
	claim := mcpWireCall(t, s, "claim_issue", map[string]any{"issue_id": "afc-1"})
	assertClaimChannels(t, claim, secret)
	for _, result := range []map[string]any{claim, mcpWireCall(t, s, "get_issue", map[string]any{"issue_id": "afc-1"})} {
		assertMCPSecretAbsent(t, result, secret)
		if !strings.Contains(mcpResultText(t, result), "[REDACTED]") {
			t.Fatal("expected secret replacement in model output")
		}
	}
	handle := claim["structuredContent"].(map[string]any)["lease_handle"]
	for _, err := range []error{
		&client.ClientError{Code: "lease_invalid", Message: "accompanying data: " + secret},
		fmt.Errorf("transport failed with %s", secret),
	} {
		f.hbErr = err
		result := mcpWireCall(t, s, "heartbeat_issue", map[string]any{"issue_id": "afc-1", "lease_handle": handle,
			"lease_generation": 1, "operation_id": "heartbeat-error-test"})
		payload := requireMCPError(t, result, "")
		assertMCPSecretAbsent(t, result, secret)
		if payload["operation_id"] != "heartbeat-error-test" || !strings.Contains(payload["message"].(string), "[REDACTED]") ||
			!strings.Contains(mcpResultText(t, result), "[REDACTED]") {
			t.Fatal("operation error lost its ID or redaction")
		}
	}
	publication := s.toolErrorResult("", &publishOutcomeError{
		Issue: "afc-1 " + secret, Result: ghsync.Failure(errors.New("failed publication: " + secret)),
	})
	requireMCPError(t, publication, "")
	assertMCPSecretAbsent(t, publication, secret)
	checkMCPDataBlock(t, publication)
}

func TestMCPLeaseEnvironmentCannotAuthenticate(t *testing.T) {
	const secret = "a-cli-environment-lease"
	t.Setenv("DIBS_LEASE_TOKEN", secret)
	tokenFile := filepath.Join(t.TempDir(), "lease-token")
	if err := os.WriteFile(tokenFile, []byte(secret), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("DIBS_LEASE_TOKEN_FILE", tokenFile)
	f := &fakeClient{}
	s := NewServer(f, "test", "test")
	for _, handle := range []string{"", secret} {
		result := mcpWireCall(t, s, "heartbeat_issue", map[string]any{"issue_id": "afc-1", "lease_handle": handle, "lease_generation": 1})
		requireMCPError(t, result, "")
		assertMCPSecretAbsent(t, result, secret)
	}
	if f.lastHeartbeatReq != (core.HeartbeatRequest{}) || len(s.leases.entries) != 0 {
		t.Fatal("MCP accepted or imported a CLI lease credential")
	}
}

func TestMCPLeaseHandleSurvivesDaemonCrash(t *testing.T) {
	dir := testsocket.Dir(t)
	socket := filepath.Join(dir, "dibs.sock")
	executable := filepath.Join(dir, "dibsd")
	build := exec.CommandContext(t.Context(), "go", "build", "-o", executable, "../../cmd/dibsd")
	if output, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build scratch daemon: %v\n%s", err, output)
	}
	t.Setenv("HOME", dir)
	t.Setenv("DIBS_DB", filepath.Join(dir, "lease.db"))
	t.Setenv("DIBS_SOCKET", socket)
	t.Setenv("DIBS_INTERNAL_AUTOSTART", "")
	t.Setenv("DIBS_MAX_AUTO_ATTEMPTS", "3")
	t.Setenv("DIBS_NO_UPDATE_NOTIFIER", "1")
	c := client.New(socket)
	start := func() func() {
		t.Helper()
		cmd := exec.Command(executable)
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		stop := func() {
			if cmd.ProcessState == nil {
				_ = cmd.Process.Kill()
				_ = cmd.Wait()
			}
		}
		t.Cleanup(stop)
		deadline := time.Now().Add(5 * time.Second)
		for {
			ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
			health, err := c.Health(ctx)
			cancel()
			if err == nil && health.DBPath == filepath.Join(dir, "lease.db") {
				return stop
			}
			if time.Now().After(deadline) {
				t.Fatalf("scratch daemon not ready: %v", err)
			}
			time.Sleep(10 * time.Millisecond)
		}
	}

	killDaemon := start()
	issue := createLeaseTestIssue(t, c)
	s := NewServer(c, "test", "test")
	claim := mcpClaim(t, s, issue.ShortID)
	secret := s.leases.entries[claim.LeaseHandle].leaseToken
	hb := map[string]any{"issue_id": issue.ShortID, "lease_handle": claim.LeaseHandle, "lease_generation": claim.LeaseGeneration}
	killDaemon()
	result := mcpWireCall(t, s, "heartbeat_issue", hb)
	requireMCPError(t, result, "")
	assertMCPSecretAbsent(t, result, secret)
	if s.leases.entries[claim.LeaseHandle] == nil {
		t.Fatal("transport failure removed the handle")
	}
	start()
	githubContent(t, mcpWireCall(t, s, "heartbeat_issue", hb))
	hb["expected_version"], hb["resolution"] = "latest", "done"
	githubContent(t, mcpWireCall(t, s, "close_issue", hb))
}
