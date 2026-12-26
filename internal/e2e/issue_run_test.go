package e2e

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/http/httputil"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
)

// Interpose on replies from the real daemon, after it has handled a request
// but before the CLI can act on its result.
func (h *Harness) interceptReplies(modify func(*http.Response) error) []string {
	h.t.Helper()
	path := filepath.Join(h.Dir, "proxy.sock")
	listener, err := net.Listen("unix", path)
	if err != nil {
		h.t.Fatal(err)
	}
	transport := &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return new(net.Dialer).DialContext(ctx, "unix", h.Socket)
	}}
	server := &http.Server{Handler: &httputil.ReverseProxy{
		Rewrite: func(r *httputil.ProxyRequest) {
			r.Out.URL.Scheme, r.Out.URL.Host = "http", "dibsd"
		},
		Transport:      transport,
		ModifyResponse: modify,
		ErrorHandler: func(http.ResponseWriter, *http.Request, error) {
			panic(http.ErrAbortHandler)
		},
	}}
	go server.Serve(listener)
	h.t.Cleanup(func() {
		server.Close()
		transport.CloseIdleConnections()
	})
	return []string{"DIBS_SOCKET=" + path}
}

func TestClaimReplayWriteFailure(t *testing.T) {
	t.Parallel()
	h, id := seeded(t)
	h.claim(id)
	before := h.issue(id)
	path := filepath.Join(h.Dir, "replay.lease")
	env := h.interceptReplies(func(resp *http.Response) error {
		if strings.HasSuffix(resp.Request.URL.Path, "/claim") {
			// Make publication impossible after the CLI's preflight probe.
			return os.Mkdir(path, 0700)
		}
		return nil
	})
	r := h.RunCLIWithEnv(env, "issue", "claim", id, "--retry-last", "--token-file", path)
	after := h.issue(id)
	if before.Lease == nil || after.Lease == nil || *after.Lease != *before.Lease || after.Issue != before.Issue {
		t.Fatal("failed replay publication changed the original lease")
	}
	if r.Code == 0 || !strings.Contains(r.Stderr, "lease remains active") || !strings.Contains(r.Stderr, "--retry-last --token-file") {
		t.Fatalf("missing replay instructions: %s", r.Stderr)
	}
	retry := filepath.Join(h.Dir, "retry.lease")
	h.RunCLI("issue", "claim", id, "--retry-last", "--token-file", retry).RequireSuccess(t)
	checkPrivateFile(t, retry)
	h.closeIssue(id, []string{"DIBS_LEASE_TOKEN_FILE=" + retry}, "Recovered")
}

func TestIssueRunClaimRecovery(t *testing.T) {
	t.Parallel()
	h, id := seeded(t)
	env := h.interceptReplies(func(resp *http.Response) error {
		if strings.HasSuffix(resp.Request.URL.Path, "/claim") && resp.StatusCode == http.StatusOK {
			return errors.New("drop committed claim reply")
		}
		return nil
	})
	r := h.RunCLIWithEnv(env, "issue", "run", id, "--ttl", "120", "--", "true")
	journal := filepath.Join(h.Dir, ".local", "state", "dibs", "operations", "claim-"+id+".json")
	checkPrivateFile(t, journal)
	data, err := os.ReadFile(journal)
	if err != nil {
		t.Fatal(err)
	}
	var record struct {
		ID string `json:"operation_id"`
	}
	if json.Unmarshal(data, &record) != nil || record.ID == "" || r.Code == 0 ||
		!strings.Contains(r.Stderr, "operation_id: "+record.ID) || !strings.Contains(r.Stderr, journal) ||
		!strings.Contains(r.Stderr, "dibs issue claim "+id+" --retry-last") {
		t.Fatal("ambiguous claim did not report its journal, operation ID and retry instructions")
	}
	// A second, rejected run must restore the recoverable claim.
	if rejected := h.RunCLI("issue", "run", id, "--", "true"); rejected.Code != 3 {
		t.Fatalf("expected lease_held, got %d: %s", rejected.Code, rejected.Stderr)
	}
	path := filepath.Join(h.Dir, "recovered.lease")
	h.RunCLI("issue", "claim", id, "--retry-last", "--token-file", path).RequireSuccess(t)
	checkPrivateFile(t, path)
	h.closeIssue(id, []string{"DIBS_LEASE_TOKEN_FILE=" + path}, "Recovered")
}

func TestIssueRunChildUpdate(t *testing.T) {
	t.Parallel()
	h, id := seeded(t)
	h.RunCLI("issue", "run", id, "--note", "Verified changes", "--", "sh", "-c",
		`dibs issue update "$DIBS_ISSUE_ID" --title revised --lease-generation "$DIBS_LEASE_GENERATION" --expected-version "$DIBS_EXPECTED_VERSION"`).RequireSuccess(t)
	if v := h.requireDone(id); v.Issue.Title != "revised" {
		t.Fatalf("title after close = %q", v.Issue.Title)
	}
}

// Stop after a real commit, with its response still in flight. Losing the
// reply across a restart forces an exact replay to avoid a second mutation.
func (h *Harness) runWithOutage(endpoint string, restart bool, args ...string) CLIResult {
	h.t.Helper()
	ctx, cancel := context.WithTimeout(h.t.Context(), timeout)
	defer cancel()
	committed, resume := make(chan struct{}), make(chan struct{})
	var seen atomic.Bool
	env := h.interceptReplies(func(resp *http.Response) error {
		if strings.HasSuffix(resp.Request.URL.Path, endpoint) && resp.StatusCode < 300 && !seen.Swap(true) {
			close(committed)
			select {
			case <-resume:
			case <-ctx.Done():
				return ctx.Err()
			}
			if restart {
				return errors.New("drop committed reply")
			}
		}
		return nil
	})
	cmd := h.command(ctx, "dibs", args...)
	cmd.Env = append(cmd.Env, env...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Start(); err != nil {
		h.t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	select {
	case <-committed:
	case err := <-done:
		h.t.Fatalf("exited before %s: %v: %s", endpoint, err, stderr.String())
	}
	h.StopDaemon()
	if restart {
		h.StartDaemon()
	}
	close(resume)
	<-done
	if ctx.Err() != nil {
		h.t.Fatal(ctx.Err())
	}
	return CLIResult{stdout.String(), stderr.String(), cmd.ProcessState.ExitCode()}
}

func TestIssueRunCloseRestart(t *testing.T) {
	t.Parallel()
	h, id := seeded(t)
	r := h.runWithOutage("/close", true, "issue", "run", id, "--note", "Verified", "--", "true")
	r.RequireSuccess(t)
	v := h.requireDone(id)
	if len(v.Notes) != 1 || v.Notes[0].Body != "Verified" {
		t.Fatal("expected exactly one close note")
	}
}

func TestIssueRunCloseOffline(t *testing.T) {
	t.Parallel()
	h, id := seeded(t)
	// Deliver the successful claim, then keep the daemon down through close.
	r := h.runWithOutage("/claim", false, "issue", "run", id, "--ttl", "60", "--", "true")
	if r.Code == 0 || !strings.Contains(r.Stderr, "DIBS_LEASE_TOKEN_FILE=") || !strings.Contains(r.Stderr, "close") {
		t.Fatalf("missing close recovery instructions: %s", r.Stderr)
	}
	files, err := filepath.Glob(filepath.Join(h.Dir, "state", "dibs", "evidence", "recovery", "*", "lease-token"))
	if err != nil || len(files) != 1 || !strings.Contains(r.Stderr, files[0]) {
		t.Fatalf("missing recovery file: %v", err)
	}
	checkPrivateFile(t, files[0])
	h.StartDaemon()
	v := h.issue(id)
	if v.Issue.Status != "in_progress" || v.Lease == nil {
		t.Fatal("offline close lost its lease")
	}
	h.RunCLIWithEnv([]string{"DIBS_LEASE_TOKEN_FILE=" + files[0]}, "issue", "handoff", id,
		"--lease-generation", strconv.Itoa(v.Lease.Generation), "--note", "HANDOFF: recovered").RequireSuccess(t)
}
