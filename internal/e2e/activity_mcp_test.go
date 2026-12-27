package e2e

import (
	"context"
	"encoding/json"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestActivityRenewsUntilIdle(t *testing.T) {
	t.Parallel()
	h, id := seeded(t)
	uuid := h.issue(id).Issue.ID
	env := []string{"DIBS_RENEW_MIN_INTERVAL=1s", "DIBS_SESSION_KEY=activity"}
	path := sessionPath(h, h.Socket, "activity", uuid)
	run := func(args ...string) {
		t.Helper()
		h.RunCLIWithEnv(env, args...).RequireSuccess(t)
	}
	expiry := func() time.Time {
		t.Helper()
		var v struct {
			Lease *struct {
				Expires time.Time `json:"expires_at"`
			}
		}
		h.RunCLIJSON(&v, "issue", "get", id)
		if v.Lease == nil || v.Lease.Expires.IsZero() || readSession(t, path, "active").Expires != v.Lease.Expires.Format(time.RFC3339) {
			t.Fatal("missing or inconsistent lease expiry")
		}
		return v.Lease.Expires
	}
	run("issue", "claim", id, "--ttl", "5")
	r := readSession(t, path, "active")
	count := func(want int) { t.Helper(); checkActivityCount(t, h, id, r, want) }
	initial := expiry()
	run("hooks", "renew", "--issue", id)
	count(0)
	if expiry() != initial {
		t.Fatal("renewed immediately after claim")
	}
	time.Sleep(1100 * time.Millisecond)
	run("issue", "note", "add", id, "--body", "progress")
	renewed := expiry()
	if !renewed.After(initial) {
		t.Fatal("note did not extend the lease")
	}
	run("hooks", "renew")
	run("issue", "note", "add", uuid, "--body", "more progress")
	count(1)
	if expiry() != renewed {
		t.Fatal("renewed twice within one interval")
	}
	time.Sleep(1100 * time.Millisecond)
	run("hooks", "renew", "--issue", uuid)
	count(2)
	final := expiry()
	if !final.After(renewed) || time.Until(final) > 5*time.Second {
		t.Fatal("hook failed to extend with the original TTL")
	}
	time.Sleep(time.Until(final) + 100*time.Millisecond)
	if h.issue(id).Lease != nil {
		t.Fatal("idle lease did not expire")
	}
	run("hooks", "renew")
	noSession(t, path)
}

func checkActivityCount(t *testing.T, h *Harness, id string, r sessionFile, want int) {
	t.Helper()
	res := h.RunCLIWithEnv([]string{
		"DIBS_ISSUE_ID=" + id, "DIBS_LEASE_GENERATION=" + strconv.FormatInt(r.Generation, 10), "DIBS_LEASE_TOKEN=" + r.Token,
	}, "control", "status")
	res.RequireSuccess(t)
	var v struct {
		Count int `json:"heartbeat_count"`
	}
	if json.Unmarshal([]byte(res.Stdout), &v) != nil || v.Count != want {
		t.Fatalf("got %d heartbeats, want %d", v.Count, want)
	}
}

func TestActivityEntryPoints(t *testing.T) {
	t.Parallel()
	h, id := seeded(t)
	other := h.CreateIssue("demo", "Independent work")
	claim := func(id string) sessionFile {
		t.Helper()
		h.RunCLI("issue", "claim", id).RequireSuccess(t)
		return readSession(t, sessionPath(h, h.Socket, "default", h.issue(id).Issue.ID), "active")
	}
	r, second := claim(id), claim(other)
	env := []string{"DIBS_RENEW_MIN_INTERVAL=1ms", "DIBS_ISSUE_ID=" + id, "DIBS_LEASE_GENERATION=" + strconv.FormatInt(r.Generation, 10)}
	for i, args := range [][]string{
		{"issue", "update", id, "--title", "progress"},
		{"hooks", "activity", "start", "--kind", "background_command", "--id", "job"},
		{"hooks", "activity", "status"},
		{"hooks", "activity", "stop", "--id", "job"},
		{"hooks", "activity-hook"},
	} {
		h.run(env, strings.NewReader(`{"hook_event_name":"PostToolUse","tool_use_id":"job"}`), args).RequireSuccess(t)
		checkActivityCount(t, h, id, r, i+1)
	}
	checkActivityCount(t, h, other, second, 0)
	h.RunCLIWithEnv(env, "hooks", "renew").RequireSuccess(t)
	checkActivityCount(t, h, other, second, 1)
	checkActivityCount(t, h, id, r, 6)
}

// The shared harness deliberately strips all session variables. Keep that
// allowlist and supply only the key for this process on each restart.
type keyedMCP struct {
	*MCPClient
	key string
}

func startKeyedMCP(h *Harness, key string) *keyedMCP {
	c := &keyedMCP{&MCPClient{h: h}, key}
	h.t.Cleanup(c.Close)
	c.Restart()
	return c
}

func (c *keyedMCP) Restart() {
	t := c.h.t
	t.Helper()
	c.Close()
	c.stderr.Reset()
	cmd := c.h.command(context.Background(), "dibs-mcp")
	cmd.Env = append(cmd.Env, "DIBS_SESSION_KEY="+c.key)
	cmd.Stderr = &c.stderr
	in, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err = cmd.Start(); err != nil {
		t.Fatal(err)
	}
	c.cmd, c.stdin, c.out, c.id = cmd, in, json.NewDecoder(out), 0
	c.request("initialize", map[string]any{"protocolVersion": "2025-03-26"}, new(json.RawMessage))
	c.request("notifications/initialized", map[string]any{}, nil)
}

func TestMCPConversationRestart(t *testing.T) {
	t.Parallel()
	h, id := seeded(t)
	uuid := h.issue(id).Issue.ID
	a := startKeyedMCP(h, "conv-a")
	result := a.CallTool("claim_issue", map[string]any{"issue_id": id})
	var claim struct {
		Handle     string `json:"lease_handle"`
		Generation int64  `json:"lease_generation"`
	}
	if result.IsError || json.Unmarshal(result.StructuredContent, &claim) != nil || !regexp.MustCompile("^lh_[0-9a-f]{32}$").MatchString(claim.Handle) || claim.Generation < 1 {
		t.Fatal("missing claim handle")
	}
	path := sessionPath(h, h.Socket, "conv-a", uuid)
	secret := readSession(t, path, "active").Token
	check := func(r ToolResult) {
		t.Helper()
		data, err := json.Marshal(r)
		if err != nil || strings.Contains(string(data), secret) || strings.Contains(string(data), "lease_token") {
			t.Fatal("credential in response")
		}
	}
	check(result)
	a.Restart()
	args := map[string]any{"issue_id": uuid, "lease_handle": claim.Handle, "lease_generation": claim.Generation}
	for _, other := range []*MCPClient{startKeyedMCP(h, "conv-b").MCPClient, h.StartMCP()} {
		denied := other.CallTool("heartbeat_issue", args)
		check(denied)
		if !denied.IsError || !strings.Contains(string(denied.StructuredContent), "invalid_lease_handle") {
			t.Fatal("foreign handle was not rejected")
		}
	}
	hb := a.CallTool("heartbeat_issue", args)
	check(hb)
	if hb.IsError {
		t.Fatal("heartbeat after restart failed")
	}
	args["expected_version"] = "latest"
	args["resolution"] = "done"
	closed := a.CallTool("close_issue", args)
	check(closed)
	if closed.IsError {
		t.Fatal("close after restart failed")
	}
	h.requireDone(id)
	noSession(t, path)
}

func TestManualHeartbeatTTL(t *testing.T) {
	t.Parallel()
	h, id := seeded(t)
	h.RunCLI("issue", "claim", id, "--ttl", "3600").RequireSuccess(t)
	h.RunCLI("issue", "heartbeat", id, "--ttl", "14400").RequireSuccess(t)
	path := sessionPath(h, h.Socket, "default", h.issue(id).Issue.ID)
	before := readSession(t, path, "active")
	h.RunCLIWithEnv([]string{"DIBS_RENEW_MIN_INTERVAL=1ms"}, "hooks", "renew").RequireSuccess(t)
	after := readSession(t, path, "active")
	if after.TTLSeconds != 14400 || after.Expires < before.Expires {
		t.Errorf("activity TTL=%d, expiry %s -> %s", after.TTLSeconds, before.Expires, after.Expires)
	}
}
