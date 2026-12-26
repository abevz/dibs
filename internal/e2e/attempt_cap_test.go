package e2e

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"
)

func finishCapAttempt(t *testing.T, h *Harness, id, action string, flags ...string) {
	t.Helper()
	env := h.claim(id)
	h.RunCLIWithEnv(env, append([]string{"issue", action, id}, flags...)...).RequireSuccess(t)
	if err := os.Remove(strings.TrimPrefix(env[0], "DIBS_LEASE_TOKEN_FILE=")); err != nil {
		t.Fatal(err)
	}
}

func requireCapReady(t *testing.T, h *Harness, id string, want bool) {
	t.Helper()
	var ready []struct {
		ShortID string `json:"short_id"`
	}
	h.RunCLIJSON(&ready, "issue", "ready", "--project", "demo")
	if want && (len(ready) != 1 || ready[0].ShortID != id) || !want && len(ready) != 0 {
		t.Fatalf("ready = %v, want %s present = %t", ready, id, want)
	}
}

func requireCapEnforced(t *testing.T, h *Harness, id, reason string, limit int) {
	t.Helper()
	// Inspect durable state before any rejected claim could materialize the cap.
	v := h.issue(id)
	if v.Issue.Status != "blocked" || v.Lease != nil {
		t.Fatalf("expected a materialized block, got %+v", v.Issue)
	}
	var caps int
	for _, event := range v.Events {
		if event.Type == "attempt_cap_reached" {
			caps++
			var payload struct {
				Reason      string
				Attempts    int
				MaxAttempts int `json:"max_attempts"`
			}
			if err := json.Unmarshal([]byte(event.Payload), &payload); err != nil || payload.Reason != reason || payload.Attempts != limit || payload.MaxAttempts != limit {
				t.Fatalf("cap event = %s", event.Payload)
			}
		}
	}
	if caps != 1 {
		t.Fatalf("got %d cap events", caps)
	}
	requireCapReady(t, h, id, false)
	for _, args := range [][]string{
		{"--json", "issue", "run", id, "--", "true"},
		{"--json", "issue", "run", id, "--invocation-mode", "interactive", "--", "true"},
		{"--json", "issue", "claim", id, "--invocation-mode", "scheduled"},
	} {
		r := h.RunCLI(args...)
		if r.Code == 0 || !strings.Contains(r.Stderr, `"code":"attempt_cap_reached"`) {
			t.Fatalf("%v: exit %d: %s", args, r.Code, r.Stderr)
		}
	}
	r := h.RunCLI("--json", "issue", "claim", id)
	r.RequireSuccess(t)
	var claim struct {
		Warning   string
		AttemptID string `json:"attempt_id"`
	}
	if err := json.Unmarshal([]byte(r.Stdout), &claim); err != nil || !strings.Contains(claim.Warning, reason) ||
		!strings.Contains(r.Stderr, "WARNING") || !strings.Contains(r.Stderr, claim.Warning) {
		t.Fatalf("missing interactive warning: %s", r.Stderr)
	}
	replay := h.RunCLI("--json", "issue", "claim", id, "--retry-last")
	replay.RequireSuccess(t)
	if replay.Stdout != r.Stdout || !strings.Contains(replay.Stderr, claim.Warning) {
		t.Fatal("interactive claim replay changed")
	}
	v = h.issue(id)
	if v.Issue.Status != "in_progress" || v.Lease == nil || v.Lease.Attempt != claim.AttemptID {
		t.Fatal("interactive claim did not acquire the lease")
	}
	var bypasses int
	for _, event := range v.Events {
		if event.Type == "issue_claimed" && strings.Contains(event.Payload, claim.AttemptID) {
			var audit struct {
				Bypassed bool   `json:"attempt_cap_bypassed"`
				Reason   string `json:"attempt_cap_reason"`
			}
			if err := json.Unmarshal([]byte(event.Payload), &audit); err != nil || !audit.Bypassed || audit.Reason != reason {
				t.Fatalf("missing bypass audit: %s", event.Payload)
			}
			bypasses++
		}
	}
	if bypasses != 1 {
		t.Fatalf("got %d bypasses", bypasses)
	}
}

func TestAttemptCapOrdinaryHandoffs(t *testing.T) {
	t.Parallel()
	h, id := seeded(t)
	for range 4 {
		finishCapAttempt(t, h, id, "handoff", "--note", "Review next change")
	}
	requireCapReady(t, h, id, true)
	h.RunCLI("issue", "run", id, "--", "true").RequireSuccess(t)
	h.requireDone(id)
}

func TestAttemptCapBackgroundExpiry(t *testing.T) {
	t.Parallel()
	h := NewHarness(t)
	h.StartDaemon("DIBS_EXPIRY_SWEEP_INTERVAL=200ms")
	h.SeedProject("demo")
	id := h.CreateIssue("demo", "Background expiry")
	for i := 1; i <= 3; i++ {
		var claim struct {
			ExpiresAt time.Time `json:"expires_at"`
		}
		h.RunCLIJSON(&claim, "issue", "claim", id, "--ttl", "1")
		// Leave the daemon idle across several ticks. The first read must
		// already see the expiry, without a replacement claim or polling.
		time.Sleep(time.Until(claim.ExpiresAt) + time.Second)
		v := h.issue(id)
		expired := 0
		for _, event := range v.Events {
			if event.Type == "lease_expired" {
				expired++
			}
		}
		if expired != i || v.Lease != nil || (i < 3 && v.Issue.Status != "open") {
			t.Fatalf("after %d expiries: events=%d issue=%+v", i, expired, v.Issue)
		}
	}
	requireCapEnforced(t, h, id, "failure_budget", 3)
}

func TestAttemptCapFastChurn(t *testing.T) {
	t.Parallel()
	h, id := seeded(t)
	release := func() {
		finishCapAttempt(t, h, id, "release")
	}
	for range 4 {
		release()
	}
	finishCapAttempt(t, h, id, "handoff", "--note", "Progress made")
	for range 4 {
		release()
		requireCapReady(t, h, id, true)
	}
	release()
	requireCapEnforced(t, h, id, "fast_churn", 5)
}

func TestAttemptCapBatchOverride(t *testing.T) {
	t.Parallel()
	h := NewHarness(t)
	const token = "DIBS_OPERATOR_TOKEN=scratch-operator"
	h.StartDaemon(token)
	h.SeedProject("demo")
	id := h.CreateIssue("demo", "Review churn")
	for range 5 {
		finishCapAttempt(t, h, id, "release")
	}
	requireCapReady(t, h, id, false)
	h.RunCLIWithEnv([]string{token}, "issue", "run", id, "--operator-override", "--reason", "reviewed churn", "--", "true").RequireSuccess(t)
	h.requireDone(id)
	// Recover the batch claim from its journal without changing its fingerprint.
	replay := h.RunCLIWithEnv([]string{token}, "--json", "issue", "claim", id, "--retry-last")
	replay.RequireSuccess(t)
	if strings.Contains(replay.Stdout, `"warning"`) {
		t.Fatal("batch replay unexpectedly used interactive bypass")
	}
}
