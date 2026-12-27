package e2e

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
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

func TestStructuredHandoffBudget(t *testing.T) {
	t.Parallel()
	h, id := seeded(t)
	for _, reason := range []string{"progress", "review", "blocked", "progress"} {
		finishCapAttempt(t, h, id, "handoff", "--reason", reason, "--note", "next steps")
	}
	requireCapReady(t, h, id, true)
	for range 3 {
		finishCapAttempt(t, h, id, "handoff", "--reason", "failed", "--note", "failed attempt")
	}
	requireCapEnforced(t, h, id, "failure_budget", 3)
}

func dirtyCheckout(t *testing.T, h *Harness) func(...string) string {
	t.Helper()
	git := func(args ...string) string {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = h.Dir
		cmd.Env = []string{"HOME=" + h.Dir, "PATH=/usr/bin:/bin", "GIT_CONFIG_NOSYSTEM=1"}
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %s %v", args, out, err)
		}
		return strings.TrimSpace(string(out))
	}
	git("init", "-b", "topic")
	if err := os.WriteFile(filepath.Join(h.Dir, "decision"), []byte("pending"), 0600); err != nil {
		t.Fatal(err)
	}
	git("add", "decision")
	git("-c", "user.name=Tester", "-c", "user.email=test@example.com", "commit", "-m", "fixture")
	if err := os.WriteFile(filepath.Join(h.Dir, "decision"), []byte("dirty"), 0600); err != nil {
		t.Fatal(err)
	}
	return git
}

func TestSupervisedOwnerHandoff(t *testing.T) {
	t.Parallel()
	h, id := seeded(t)
	git := dirtyCheckout(t, h)
	h.RunCLI("issue", "run", id, "--", "dibs", "hooks", "handoff", "--reason", "need_owner", "--note", "Check credentials").RequireSuccess(t)
	result := h.RunCLI("issue", "waiting")
	result.RequireSuccess(t)
	if !strings.Contains(result.Stdout, "WAITING FOR OWNER") || !strings.Contains(result.Stdout, id) {
		t.Fatal(result.Stdout)
	}
	var waiting []struct {
		Last struct {
			Reason, Body string
			Git          struct {
				Worktree, Branch, Head string
				Dirty                  bool
			} `json:"git_context"`
		} `json:"last_handoff"`
	}
	h.RunCLIJSON(&waiting, "issue", "waiting")
	if len(waiting) != 1 || waiting[0].Last.Reason != "need_owner" || waiting[0].Last.Body != "HANDOFF: Check credentials" {
		t.Fatalf("waiting: %+v", waiting)
	}
	checkout := waiting[0].Last.Git
	if !checkout.Dirty || checkout.Worktree != git("rev-parse", "--show-toplevel") || checkout.Branch != "topic" || checkout.Head != git("rev-parse", "--short", "HEAD") {
		t.Fatalf("checkout: %+v", checkout)
	}
}

func TestOwnerHandoffCheckout(t *testing.T) {
	t.Parallel()
	h, id := seeded(t)
	git := dirtyCheckout(t, h)
	env := h.claim(id)
	attempt := h.issue(id).Lease
	const message = "Need API key decision"
	h.RunCLIWithEnv(env, "issue", "handoff", id, "--reason", "need_owner", "--note", message).RequireSuccess(t)
	requireCapReady(t, h, id, false)
	type row struct {
		ShortID string `json:"short_id"`
		Title   string
		Last    *struct {
			Body, Reason string
			CreatedAt    string `json:"created_at"`
			Attempt      string `json:"attempt_id"`
			Generation   int    `json:"lease_generation"`
			Git          *struct {
				Worktree, Branch, Head string
				Dirty                  bool
			} `json:"git_context"`
		} `json:"last_handoff"`
	}
	var waiting []row
	h.RunCLIJSON(&waiting, "issue", "waiting", "--project", "demo")
	if len(waiting) != 1 || waiting[0].ShortID != id || waiting[0].Title == "" {
		t.Fatalf("waiting: %+v", waiting)
	}
	note := waiting[0].Last
	if note == nil || note.Body != "HANDOFF: "+message || note.Reason != "need_owner" || note.CreatedAt == "" || note.Attempt != attempt.Attempt || note.Generation != attempt.Generation {
		t.Fatalf("handoff: %+v", note)
	}
	checkout := note.Git
	if checkout == nil || !checkout.Dirty || checkout.Worktree != git("rev-parse", "--show-toplevel") || checkout.Branch != "topic" || checkout.Head != git("rev-parse", "--short", "HEAD") {
		t.Fatalf("checkout: %+v", checkout)
	}
	human := h.RunCLI("issue", "waiting")
	human.RequireSuccess(t)
	for _, field := range []string{"WAITING FOR OWNER", id, message, checkout.Head, attempt.Attempt} {
		if !strings.Contains(human.Stdout, field) {
			t.Fatalf("missing %q: %s", field, human.Stdout)
		}
	}
	var board struct {
		Waiting []row `json:"waiting_for_owner"`
	}
	h.RunCLIJSON(&board, "watch", "--once", "--project", "demo")
	if len(board.Waiting) != 1 || board.Waiting[0].ShortID != id || board.Waiting[0].Last == nil || board.Waiting[0].Last.Attempt != attempt.Attempt {
		t.Fatalf("watch: %+v", board)
	}
	once := h.RunCLI("watch", "--once")
	once.RequireSuccess(t)
	if !strings.Contains(once.Stdout, "WAITING FOR OWNER") {
		t.Errorf("watch --once: %s", once.Stdout)
	}
	if err := os.Remove(strings.TrimPrefix(env[0], "DIBS_LEASE_TOKEN_FILE=")); err != nil {
		t.Fatal(err)
	}
	env = h.claim(id)
	h.RunCLIJSON(&waiting, "issue", "waiting")
	if len(waiting) != 0 {
		t.Fatal("still waiting after claim")
	}
	h.closeIssue(id, env, "decision made")
	h.requireDone(id)
	h.RunCLIJSON(&waiting, "issue", "waiting")
	if len(waiting) != 0 {
		t.Fatal("still waiting after close")
	}
}
