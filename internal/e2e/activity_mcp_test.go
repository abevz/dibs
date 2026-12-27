package e2e

import (
	"encoding/json"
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
