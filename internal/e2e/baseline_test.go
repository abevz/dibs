package e2e

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
)

func seeded(t *testing.T, extra ...string) (*Harness, string) {
	t.Helper()
	h := NewHarness(t)
	h.StartDaemon()
	h.SeedProject("demo")
	return h, h.CreateIssue("demo", "Verify lifecycle", extra...)
}

type issueView struct {
	Issue struct {
		ID, Status, Title string
		Version           int
	}
	Lease *struct {
		Generation int    `json:"lease_generation"`
		Attempt    string `json:"attempt_id"`
		Holder     string
	}
	Notes  []struct{ Body string }
	Events []struct {
		Type    string `json:"event_type"`
		Payload string `json:"payload_json"`
	}
}

func (h *Harness) issue(id string) issueView {
	h.t.Helper()
	var v issueView
	h.RunCLIJSON(&v, "issue", "get", id, "--full")
	return v
}

func (h *Harness) claim(id string) []string {
	h.t.Helper()
	path := filepath.Join(h.Dir, id+".lease")
	h.RunCLI("issue", "claim", id, "--token-file", path).RequireSuccess(h.t)
	checkPrivateFile(h.t, path)
	return []string{"DIBS_LEASE_TOKEN_FILE=" + path}
}

func checkPrivateFile(t *testing.T, path string) {
	t.Helper()
	info, err := os.Lstat(path)
	if err != nil {
		t.Fatal(err)
	}
	if !info.Mode().IsRegular() || info.Mode().Perm() != 0600 || info.Size() == 0 {
		t.Fatalf("expected nonempty private file at %s, got %v (%d bytes)", path, info.Mode(), info.Size())
	}
}

func (h *Harness) closeIssue(id string, env []string, note string) {
	h.t.Helper()
	h.RunCLIWithEnv(env, "issue", "close", id, "--resolution", "done", "--expected-version", "latest", "--note", note).RequireSuccess(h.t)
}

func (h *Harness) requireDone(id string) issueView {
	h.t.Helper()
	v := h.issue(id)
	if v.Issue.Status != "done" || v.Lease != nil {
		h.t.Fatalf("%s: status=%q leased=%t", id, v.Issue.Status, v.Lease != nil)
	}
	return v
}

func TestLifecycle(t *testing.T) {
	t.Parallel()
	h, id := seeded(t)
	var ready []struct {
		ShortID string `json:"short_id"`
	}
	h.RunCLIJSON(&ready, "issue", "ready", "--project", "demo")
	if len(ready) != 1 || ready[0].ShortID != id {
		t.Fatalf("ready: %v", ready)
	}
	env := h.claim(id)
	h.RunCLIWithEnv(env, "issue", "heartbeat", id).RequireSuccess(t)
	h.RunCLI("issue", "note", "add", id, "--body", "Checked input").RequireSuccess(t)
	h.closeIssue(id, env, "Verified output")
	v := h.requireDone(id)
	var bodies []string
	for _, note := range v.Notes {
		bodies = append(bodies, note.Body)
	}
	slices.Sort(bodies)
	if !slices.Equal(bodies, []string{"Checked input", "Verified output"}) {
		t.Fatal("missing progress or close note")
	}
	var types []string
	for _, e := range v.Events {
		types = append(types, e.Type)
	}
	if !slices.Equal(types, []string{"issue_created", "issue_claimed", "note_added", "note_added", "issue_closed"}) {
		t.Fatalf("unexpected events: %v", types)
	}
	var closeEvent struct {
		Count int `json:"heartbeat_count"`
	}
	if err := json.Unmarshal([]byte(v.Events[len(v.Events)-1].Payload), &closeEvent); err != nil || closeEvent.Count != 1 {
		t.Fatalf("close event heartbeat count=%d, error=%v", closeEvent.Count, err)
	}
}

func TestLeasePersistence(t *testing.T) {
	t.Parallel()
	h, id := seeded(t)
	env := h.claim(id)
	before := h.issue(id)
	if before.Issue.Status != "in_progress" || before.Lease == nil || before.Lease.Generation <= 0 || before.Lease.Attempt == "" {
		t.Fatal("missing active attempt before restart")
	}
	for _, mode := range []string{"restart", "crash"} {
		if mode == "crash" {
			h.KillDaemon()
		}
		h.RestartDaemon()
		after := h.issue(id)
		if after.Issue != before.Issue || after.Lease == nil || *after.Lease != *before.Lease {
			t.Fatalf("issue or lease changed after %s", mode)
		}
		h.RunCLIWithEnv(env, "issue", "heartbeat", id).RequireSuccess(t)
	}
	h.closeIssue(id, env, "Recovered")
}

func TestIssueRunSuccess(t *testing.T) {
	t.Parallel()
	h, id := seeded(t)
	r := h.RunCLIWithInput("ready\n", "issue", "run", id, "--note", "Verified input", "--", "sh", "-c", `read -r line && test "$line" = ready && test -n "$DIBS_LEASE_TOKEN"`)
	r.RequireSuccess(t)
	h.requireDone(id)
}

func TestIssueRunFailure(t *testing.T) {
	t.Parallel()
	h, id := seeded(t)
	r := h.RunCLI("issue", "run", id, "--", "sh", "-c", "exit 17")
	if r.Code != 17 {
		t.Fatalf("exit %d, want 17: %s", r.Code, r.Stderr)
	}
	v := h.issue(id)
	if v.Issue.Status != "in_progress" || v.Lease == nil || len(v.Notes) != 1 ||
		!strings.Contains(v.Notes[0].Body, "Recovery pending") || !strings.Contains(v.Notes[0].Body, "exit 17") {
		t.Fatal("failed run did not retain the lease and record a recovery note")
	}
	_, path, ok := strings.Cut(r.Stderr, "Metadata: ")
	if !ok {
		t.Fatal("missing recovery metadata path")
	}
	path = strings.TrimSpace(path)
	if !strings.HasPrefix(path, filepath.Join(h.Dir, "state", "dibs", "evidence", "recovery")+"/") {
		t.Fatal("unexpected recovery directory")
	}
	checkPrivateFile(t, path)
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var meta struct {
		ID         string `json:"issue_id"`
		TokenFile  string `json:"token_file"`
		Generation int    `json:"lease_generation"`
		Version    int
	}
	if err := json.Unmarshal(data, &meta); err != nil {
		t.Fatal(err)
	}
	if meta.ID != id || meta.Generation != v.Lease.Generation || meta.Version != v.Issue.Version ||
		meta.TokenFile != filepath.Join(filepath.Dir(path), "lease-token") {
		t.Fatal("recovery metadata does not match the retained lease")
	}
	checkPrivateFile(t, meta.TokenFile)
	env := []string{"DIBS_LEASE_TOKEN_FILE=" + meta.TokenFile}
	h.RunCLIWithEnv(env, "issue", "heartbeat", id, "--lease-generation", strconv.Itoa(meta.Generation)).RequireSuccess(t)
}

func TestOfflinePublish(t *testing.T) {
	t.Parallel()
	h, id := seeded(t, "--external-key", "github:demo/example#42")
	h.closeIssue(id, h.claim(id), "Verified offline")
	var result struct {
		OK, Already bool
		URL         string `json:"comment_url"`
	}
	h.RunCLIJSON(&result, "issue", "publish", id)
	comments := h.GitHubComments("demo/example", 42)
	if !result.OK || result.Already || len(comments) != 1 || result.URL == "" || result.URL != comments[0].URL ||
		!strings.Contains(comments[0].Body, "> Verified offline") || !strings.Contains(comments[0].Body, "<!-- dibs:publish issue=") {
		t.Fatalf("publish=%+v comments=%+v", result, comments)
	}
	result.OK, result.URL = false, ""
	h.RunCLIJSON(&result, "issue", "publish", id)
	if !result.OK || !result.Already || result.URL != comments[0].URL || len(h.GitHubComments("demo/example", 42)) != 1 {
		t.Fatal("retry did not reuse published comment")
	}
}

func TestMCPLease(t *testing.T) {
	t.Parallel()
	h, id := seeded(t)
	c := h.StartMCP()
	names := c.ListTools()
	if !slices.Contains(names, "claim_issue") || !slices.Contains(names, "close_issue") {
		t.Fatalf("missing lifecycle tools: %v", names)
	}
	result := c.CallTool("claim_issue", map[string]any{"issue_id": id})
	if result.IsError || strings.Contains(string(result.StructuredContent), "lease_token") || len(result.Content) == 0 {
		t.Fatal("invalid claim response or exposed lease token")
	}
	for _, item := range result.Content {
		if strings.Contains(item.Text, "lease_token") {
			t.Fatal("lease token field in text response")
		}
	}
	var claim struct {
		Handle     string `json:"lease_handle"`
		Generation int    `json:"lease_generation"`
		Version    int
	}
	if err := json.Unmarshal(result.StructuredContent, &claim); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(claim.Handle, "lh_") || claim.Generation < 1 || claim.Version < 1 {
		t.Fatal("missing handle, generation or version")
	}
	if !strings.Contains(result.Content[0].Text, claim.Handle) {
		t.Fatal("text and structured handles differ")
	}
	closed := c.CallTool("close_issue", map[string]any{
		"issue_id": id, "resolution": "done", "note": "Verified session",
		"lease_handle": claim.Handle, "lease_generation": claim.Generation, "expected_version": claim.Version,
	})
	if closed.IsError {
		t.Fatal("close_issue failed")
	}
	h.requireDone(id)
}
