package e2e

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/http/httputil"
	"os"
	"path/filepath"
	"strings"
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
