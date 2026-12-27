package e2e

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestPauseHoldAndStopRenewal(t *testing.T) {
	t.Parallel()
	h := NewHarness(t)
	operator := []string{"DIBS_OPERATOR_TOKEN=test-operator"}
	h.StartDaemon(operator...)
	h.SeedProject("demo")
	id := h.CreateIssue("demo", "Active issue")
	other := h.CreateIssue("demo", "Future work")
	env := h.claim(id)
	expiry := func() string {
		var state struct {
			Lease struct {
				ExpiresAt string `json:"expires_at"`
			}
		}
		h.RunCLIJSON(&state, "issue", "get", id)
		if state.Lease.ExpiresAt == "" {
			t.Fatal("missing lease")
		}
		return state.Lease.ExpiresAt
	}
	before := expiry()
	h.RunCLIWithEnv(operator, "control", "pause", "--global", "--reason", "maintenance").RequireSuccess(t)
	denied := h.RunCLI("--json", "issue", "claim", other)
	if denied.Code == 0 || !strings.Contains(denied.Stderr, "control_restricted") {
		t.Fatalf("claim during pause: %+v", denied)
	}
	r := h.RunCLIWithEnv(env, "--json", "issue", "heartbeat", id, "--ttl", "7200")
	r.RequireSuccess(t)
	var hb struct {
		Control   string
		ExpiresAt string `json:"expires_at"`
	}
	if err := json.Unmarshal([]byte(r.Stdout), &hb); err != nil || hb.Control != "pause" || hb.ExpiresAt <= before || expiry() != hb.ExpiresAt {
		t.Fatalf("paused heartbeat: %s (%v)", r.Stdout, err)
	}
	h.RunCLIWithEnv(operator, "control", "stop", "--global", "--reason", "maintenance").RequireSuccess(t)
	r = h.RunCLIWithEnv(env, "--json", "issue", "heartbeat", id, "--ttl", "9000")
	if r.Code == 0 || !strings.Contains(r.Stderr, "control_stopped") || expiry() != hb.ExpiresAt {
		t.Fatalf("heartbeat after stop: %+v", r)
	}
}
