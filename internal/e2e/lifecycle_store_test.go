package e2e

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
)

type sessionFile struct {
	State      string
	IssueID    string `json:"issue_id"`
	Token      string `json:"lease_token"`
	Generation int64  `json:"lease_generation"`
	Attempt    string `json:"attempt_id"`
	Version    int    `json:"issue_version"`
	Expires    string `json:"expires_at"`
	TTLSeconds int    `json:"ttl_seconds"`
	Op         string `json:"pending_op_id"`
	LastClaim  struct {
		Op string `json:"operation_id"`
	} `json:"last_claim"`
	Request struct {
		Version int `json:"expected_version"`
	} `json:"pending_request"`
}

func sessionPath(h *Harness, socket, key, id string) string {
	hash := sha256.Sum256([]byte(filepath.Clean(socket)))
	return filepath.Join(h.Dir, "state", "dibs", "sessions", fmt.Sprintf("%x", hash[:8]), key, id+".json")
}

func readSession(t *testing.T, path, state string) sessionFile {
	t.Helper()
	checkPrivateFile(t, path)
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var r sessionFile
	if json.Unmarshal(data, &r) != nil || r.State != state || filepath.Base(path) != r.IssueID+".json" {
		t.Fatalf("expected %s record for resolved ID", state)
	}
	if state == "active" && (r.Token == "" || r.Attempt == "" || r.Generation < 1 || r.Op != "") {
		t.Fatal("incomplete active lease")
	}
	if state != "active" && r.Op == "" {
		t.Fatal("missing pending operation")
	}
	return r
}

func noSession(t *testing.T, path string) {
	t.Helper()
	if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected lease removal: %v", err)
	}
}

func noSecrets(t *testing.T, r CLIResult, record sessionFile) {
	t.Helper()
	text := r.Stdout + r.Stderr
	for _, s := range []string{"lease_token", "operation_id", "Lease Token:", "Operation ID:", record.Token, record.Op, record.LastClaim.Op} {
		if s != "" && strings.Contains(text, s) {
			t.Fatal("private lease data in command output")
		}
	}
}

func TestSessionLifecycle(t *testing.T) {
	t.Parallel()
	h, id := seeded(t)
	uuid := h.issue(id).Issue.ID
	path := sessionPath(h, h.Socket, "default", uuid)
	claim := h.RunCLI("--json", "issue", "claim", id, "--ttl", "120")
	claim.RequireSuccess(t)
	r := readSession(t, path, "active")
	noSecrets(t, claim, r)
	run := func(args ...string) {
		t.Helper()
		out := h.RunCLI(append([]string{"--json", "issue"}, args...)...)
		noSecrets(t, out, r)
		out.RequireSuccess(t)
		if !json.Valid([]byte(out.Stdout)) {
			t.Fatal("invalid public JSON")
		}
	}
	run("update", uuid, "--title", "New metadata")
	updated := readSession(t, path, "active")
	if updated.Version != r.Version+1 || updated.Version != h.issue(id).Issue.Version {
		t.Fatal("missing cached update version")
	}
	run("heartbeat", id, "--ttl", "600")
	if beat := readSession(t, path, "active"); beat.Expires <= r.Expires || beat.Version != updated.Version {
		t.Fatal("heartbeat did not refresh the lease")
	}
	run("handoff", id, "--note", "Review tests")
	noSession(t, path)
	claim = h.RunCLI("issue", "claim", uuid)
	claim.RequireSuccess(t)
	r = readSession(t, path, "active")
	noSecrets(t, claim, r)
	if r.Attempt == updated.Attempt || !strings.Contains(claim.Stderr, "Review tests") {
		t.Fatal("missing handoff context or new attempt")
	}
	run("close", id, "--resolution", "done", "--note", "Checked")
	noSession(t, path)
	h.requireDone(id)
}

func TestSessionLostReplies(t *testing.T) {
	t.Parallel()
	h, id := seeded(t)
	var claim, closeOp atomic.Bool
	env := h.interceptReplies(func(resp *http.Response) error {
		path := resp.Request.URL.Path
		if resp.StatusCode == http.StatusOK && ((strings.HasSuffix(path, "/claim") && !claim.Swap(true)) || (strings.HasSuffix(path, "/close") && !closeOp.Swap(true))) {
			return errors.New("lost response")
		}
		return nil
	})
	uuid := h.issue(id).Issue.ID
	path := sessionPath(h, filepath.Join(h.Dir, "proxy.sock"), "default", uuid)
	failed := h.RunCLIWithEnv(env, "--json", "issue", "claim", id, "--ttl", "120", "--holder", "first")
	if failed.Code == 0 || !claim.Load() {
		t.Fatal("claim response was not dropped")
	}
	pending := readSession(t, path, "claim_pending")
	noSecrets(t, failed, pending)
	before := h.issue(id)
	if before.Lease == nil {
		t.Fatal("claim did not commit")
	}
	retry := h.RunCLIWithEnv(env, "--json", "issue", "claim", uuid)
	retry.RequireSuccess(t)
	active := readSession(t, path, "active")
	noSecrets(t, retry, active)
	noSecrets(t, retry, pending)
	if active.Attempt != before.Lease.Attempt || active.LastClaim.Op != pending.Op {
		t.Fatal("claim did not replay the committed attempt")
	}
	args := []string{"--json", "issue", "close", id, "--resolution", "done", "--note", "Complete"}
	failed = h.RunCLIWithEnv(env, args...)
	if failed.Code == 0 || !closeOp.Load() {
		t.Fatal("close response was not dropped")
	}
	pending = readSession(t, path, "finalization_pending")
	noSecrets(t, failed, pending)
	done := h.requireDone(id)
	if pending.Request.Version != before.Issue.Version || pending.Request.Version <= 0 {
		t.Fatal("close did not persist numeric CAS")
	}
	retry = h.RunCLIWithEnv(append(env, "DIBS_ACTOR=changed"), args...)
	noSecrets(t, retry, pending)
	retry.RequireSuccess(t)
	noSession(t, path)
	if after := h.requireDone(id); after.Issue.Version != done.Issue.Version || len(after.Events) != len(done.Events) {
		t.Fatal("duplicate close")
	}
}

func TestSessionAdoption(t *testing.T) {
	t.Parallel()
	h, id := seeded(t)
	uuid := h.issue(id).Issue.ID
	first, second := []string{"DIBS_SESSION_KEY=first"}, []string{"DIBS_SESSION_KEY=second"}
	src, dst := sessionPath(h, h.Socket, "first", uuid), sessionPath(h, h.Socket, "second", uuid)
	h.RunCLIWithEnv(first, "issue", "claim", id).RequireSuccess(t)
	r := readSession(t, src, "active")
	for _, action := range []string{"heartbeat", "update"} {
		missing := h.RunCLIWithEnv(second, "issue", action, id)
		noSecrets(t, missing, r)
		if missing.Code == 0 || !strings.Contains(missing.Stderr, "dibs issue adopt "+id+" --reason") {
			t.Fatal("missing adoption hint")
		}
	}
	adopt := h.RunCLIWithEnv(second, "--json", "issue", "adopt", uuid, "--reason", "compaction recovery")
	noSecrets(t, adopt, r)
	adopt.RequireSuccess(t)
	noSession(t, src)
	if readSession(t, dst, "active").Token != r.Token {
		t.Fatal("transferred the wrong lease")
	}
	denied := h.RunCLIWithEnv(first, "issue", "release", id)
	if denied.Code == 0 {
		t.Fatal("old session retained ownership")
	}
	notes := h.issue(id).Notes
	if len(notes) != 1 {
		t.Fatal("missing audit note")
	}
	noSecrets(t, CLIResult{Stdout: notes[0].Body}, r)
	for _, want := range []string{"tester", "from_session=first -> to_session=second", "lease_generation=" + strconv.FormatInt(r.Generation, 10), "compaction recovery"} {
		if !strings.Contains(notes[0].Body, want) {
			t.Fatalf("audit missing %q", want)
		}
	}
	h.RunCLIWithEnv(second, "issue", "close", id, "--resolution", "done", "--note", "Verified").RequireSuccess(t)
	noSession(t, dst)
	h.requireDone(id)
}

func TestSessionFinalizationRecovery(t *testing.T) {
	t.Parallel()
	for _, action := range []string{"release", "handoff"} {
		t.Run(action, func(t *testing.T) {
			h, id := seeded(t)
			var dropped atomic.Bool
			env := h.interceptReplies(func(resp *http.Response) error {
				if strings.HasSuffix(resp.Request.URL.Path, "/"+action) && resp.StatusCode < 300 && !dropped.Swap(true) {
					return errors.New("lost response")
				}
				return nil
			})
			path := sessionPath(h, filepath.Join(h.Dir, "proxy.sock"), "default", h.issue(id).Issue.ID)
			h.RunCLIWithEnv(env, "issue", "claim", id).RequireSuccess(t)
			args := []string{"issue", action, id}
			if action == "handoff" {
				args = append(args, "--note", "Next steps")
			}
			failed := h.RunCLIWithEnv(env, args...)
			if failed.Code == 0 || !dropped.Load() {
				t.Fatal("expected lost reply")
			}
			pending := readSession(t, path, "finalization_pending")
			noSecrets(t, failed, pending)
			before := h.issue(id)
			if before.Lease != nil {
				t.Fatal("server did not commit")
			}
			retry := h.RunCLIWithEnv(env, args...)
			noSecrets(t, retry, pending)
			retry.RequireSuccess(t)
			noSession(t, path)
			if after := h.issue(id); after.Issue.Version != before.Issue.Version || len(after.Notes) != len(before.Notes) {
				t.Fatal("duplicate finalization")
			}
		})
	}
}

func TestSessionExplicitCAS(t *testing.T) {
	t.Parallel()
	h, id := seeded(t)
	h.RunCLI("issue", "claim", id).RequireSuccess(t)
	before := h.issue(id)
	path := sessionPath(h, h.Socket, "default", before.Issue.ID)
	for _, args := range [][]string{{"update", id, "--title", "Stale"}, {"close", id, "--resolution", "done", "--note", "Stale"}} {
		cmd := append([]string{"issue"}, args...)
		failed := h.RunCLI(append(cmd, "--expected-version", strconv.Itoa(before.Issue.Version-1))...)
		if failed.Code != 2 {
			t.Fatalf("expected version conflict, got %d", failed.Code)
		}
		noSecrets(t, failed, readSession(t, path, "active"))
	}
	h.RunCLI("issue", "close", id, "--resolution", "done", "--expected-version", "latest", "--note", "Current").RequireSuccess(t)
	noSession(t, path)
	h.requireDone(id)
}

func TestSessionLostAdoptionAuditReply(t *testing.T) {
	t.Parallel()
	h, id := seeded(t)
	var dropped atomic.Bool
	env := h.interceptReplies(func(resp *http.Response) error {
		if resp.Request.Method == http.MethodPost && strings.HasSuffix(resp.Request.URL.Path, "/notes") && resp.StatusCode < 300 && !dropped.Swap(true) {
			return errors.New("lost note reply")
		}
		return nil
	})
	h.RunCLIWithEnv(env, "issue", "claim", id).RequireSuccess(t)
	next := append(env, "DIBS_SESSION_KEY=next")
	args := []string{"issue", "adopt", id, "--from-session", "default", "--reason", "compaction recovery"}
	if r := h.RunCLIWithEnv(next, args...); r.Code == 0 || !dropped.Load() {
		t.Fatal("expected lost audit reply")
	}
	before := h.issue(id)
	if len(before.Notes) != 1 {
		t.Fatal("audit note did not commit")
	}
	sock := filepath.Join(h.Dir, "proxy.sock")
	src := sessionPath(h, sock, "default", before.Issue.ID)
	readSession(t, src, "active")
	noSession(t, sessionPath(h, sock, "next", before.Issue.ID))
	if r := h.RunCLIWithEnv(append(next, "DIBS_ACTOR=changed"), args...); r.Code == 0 {
		t.Fatal("adopted under a different actor")
	}
	if r := h.RunCLIWithEnv(next, "issue", "adopt", id, "--reason", "changed"); r.Code == 0 {
		t.Fatal("adopted with a different reason")
	}
	readSession(t, src, "active")
	noSession(t, sessionPath(h, sock, "next", before.Issue.ID))
	h.RunCLIWithEnv(next, args...).RequireSuccess(t)
	noSession(t, src)
	if after := h.issue(id); len(after.Notes) != 1 {
		t.Fatal("duplicated adoption audit")
	}
	h.RunCLIWithEnv(next, "issue", "release", id).RequireSuccess(t)
}
