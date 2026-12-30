package main

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/abevz/dibs/internal/client"
	"github.com/abevz/dibs/internal/core"
)

func TestManualClaimSessionID(t *testing.T) {
	for _, tc := range []struct {
		name, explicit, host string
		pid                  int
		want                 string
	}{
		{"automatic", "", "my-host", 4321, "dibs-claim:v1:my-host:4321"},
		{"explicit", "custom-session", "my-host", 4321, "custom-session"},
		{"no PID", "", "my-host", 0, ""},
		{"invalid host", "", "bad:host", 4321, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := manualClaimSessionID(tc.explicit, tc.host, tc.pid); got != tc.want {
				t.Fatalf("session ID = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestClaimJournalPersistsSessionAndRestoresLegacyRecord(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	const oldID = "op-old-1111-2222-3333-444455556666"
	const newID = "op-new-1111-2222-3333-444455556666"
	const session = "dibs-claim:v1:test-host:4321"
	if _, _, err := journalOperationID("claim", "demo-1", oldID); err != nil {
		t.Fatal(err)
	}
	path, previous, err := journalClaimOperation("demo-1", core.ClaimRequest{
		OperationID: newID, Holder: "test-agent", TTLSeconds: 120,
		SessionID: session, InvocationMode: "scheduled",
	})
	if err != nil {
		t.Fatal(err)
	}
	if previous != "" {
		t.Fatalf("previous new-format journal = %q, want empty", previous)
	}
	if info, err := os.Stat(path); err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("journal permissions: info=%v err=%v", info, err)
	}
	got, _, err := readJournaledClaimOperation("demo-1")
	if err != nil || got.OperationID != newID || got.SessionID != session || got.Holder != "test-agent" || got.TTLSeconds != 120 || got.InvocationMode != "scheduled" {
		t.Fatalf("journal = (%+v), err=%v", got, err)
	}
	restoreJournaledOperationID(path, previous)
	got, _, err = readJournaledClaimOperation("demo-1")
	if err != nil || got.OperationID != oldID || got.SessionID != "" {
		t.Fatalf("restored legacy journal = (%+v), err=%v", got, err)
	}
}

func TestClaimJournalReadsJSONShapedLegacyID(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	const legacyID = `{"operation_id":"12345678","holder":"x","ttl_seconds":1}`
	if _, _, err := journalOperationID("claim", "demo-1", legacyID); err != nil {
		t.Fatal(err)
	}
	got, _, err := readJournaledClaimOperation("demo-1")
	if err != nil || got.OperationID != legacyID {
		t.Fatalf("legacy journal = %+v, err=%v", got, err)
	}
}

func TestManualClaimCLISendsTypedSession(t *testing.T) {
	if os.Getenv("DIBS_TEST_CLAIM_CHILD") == "1" {
		args := []string{"demo-1"}
		if explicit := os.Getenv("DIBS_TEST_CLAIM_EXPLICIT"); explicit != "" {
			args = append(args, "--session-id", explicit)
		}
		if err := testApp().runIssueClaim(context.Background(), client.New(os.Getenv("DIBS_TEST_CLAIM_SOCKET")), args); err != nil {
			t.Fatal(err)
		}
		return
	}
	const id = "550e8400-e29b-41d4-a716-446655440000"
	for _, tc := range []struct {
		name, claude, codex, explicit, wantHarness, wantID string
	}{
		{"Claude Code", id, "", "", "claude_code", id},
		{"Codex with explicit session", "", id, "custom-session", "codex", id},
		{"no harness", "", "", "", "", ""},
		{"ambiguous parent", id, "550e8400-e29b-41d4-a716-446655440001", "", "", ""},
		{"invalid ID", "not-a-session", "", "", "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("CLAUDE_CODE_SESSION_ID", tc.claude)
			t.Setenv("CODEX_THREAD_ID", tc.codex)
			home := t.TempDir()
			socket := filepath.Join(testSocketDir(t), "claim-session.sock")
			listener, err := net.Listen("unix", socket)
			if err != nil {
				t.Fatal(err)
			}
			received := make(chan core.ClaimRequest, 1)
			server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method == "GET" {
					_, _ = w.Write([]byte(`{"issue":{"id":"4cb6c5a1-2db1-4918-9981-f1bfba731049","short_id":"demo-1","version":1}}`))
					return
				}
				var req core.ClaimRequest
				if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
					t.Error(err)
				}
				received <- req
				w.WriteHeader(http.StatusBadRequest)
				_, _ = w.Write([]byte(`{"error":{"code":"validation_failed","message":"test rejection"}}`))
			}))
			server.Listener.Close()
			server.Listener = listener
			server.Start()
			defer server.Close()
			command := exec.Command(os.Args[0], "-test.run=^TestManualClaimCLISendsTypedSession$")
			command.Env = append(os.Environ(), "HOME="+home, "XDG_STATE_HOME="+home, "DIBS_SOCKET="+socket,
				"DIBS_ACTOR=tester", "DIBS_TEST_CLAIM_CHILD=1", "DIBS_TEST_CLAIM_SOCKET="+socket,
				"DIBS_TEST_CLAIM_EXPLICIT="+tc.explicit)
			if output, err := command.CombinedOutput(); err == nil || !strings.Contains(string(output), "test rejection") {
				t.Fatalf("child err=%v output=%q", err, output)
			}
			select {
			case req := <-received:
				if req.Harness != tc.wantHarness || req.HarnessSessionID != tc.wantID {
					t.Errorf("harness session = %q %q, want %q %q", req.Harness, req.HarnessSessionID, tc.wantHarness, tc.wantID)
				}
				if tc.explicit != "" && req.SessionID != tc.explicit {
					t.Fatalf("explicit session = %q", req.SessionID)
				}
				if tc.explicit == "" && !strings.HasPrefix(req.SessionID, "dibs-claim:v1:") {
					t.Fatalf("automatic session = %q", req.SessionID)
				}
			default:
				t.Fatal("claim request not received")
			}
		})
	}
}

func TestClaimCLIReplaysJournaledRequestAcrossProcesses(t *testing.T) {
	if os.Getenv("DIBS_TEST_CLAIM_REPLAY_CHILD") == "1" {
		args := []string{"demo-1"}
		switch os.Getenv("DIBS_TEST_CLAIM_REPLAY_MODE") {
		case "first":
			args = append(args, "--holder", "original-holder", "--ttl", "120", "--invocation-mode", "scheduled")
		case "retry":
			args = append(args, "--retry-last")
		case "explicit":
			args = append(args, "--operation-id", os.Getenv("DIBS_TEST_CLAIM_REPLAY_ID"))
		}
		if err := testApp().runIssueClaim(context.Background(), client.New(os.Getenv("DIBS_TEST_CLAIM_REPLAY_SOCKET")), args); err != nil {
			t.Fatal(err)
		}
		return
	}
	home := t.TempDir()
	socket := filepath.Join(testSocketDir(t), "claim-replay.sock")
	listener, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	received := make(chan core.ClaimRequest, 3)
	server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "GET" {
			_, _ = w.Write([]byte(`{"issue":{"id":"4cb6c5a1-2db1-4918-9981-f1bfba731049","short_id":"demo-1","version":1}}`))
			return
		}
		var req core.ClaimRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Error(err)
		}
		received <- req
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"lease_token":"test-only","lease_generation":1,"attempt_id":"attempt","expires_at":"2026-09-26T13:00:00Z","version":2}`))
	}))
	server.Listener.Close()
	server.Listener = listener
	server.Start()
	defer server.Close()
	first := core.ClaimRequest{}
	const originalID = "550e8400-e29b-41d4-a716-446655440000"
	t.Setenv("DIBS_SESSION_KEY", "claim-replay-test")
	t.Setenv("CLAUDE_CODE_SESSION_ID", "")
	t.Setenv("CODEX_THREAD_ID", originalID)
	for _, mode := range []string{"first", "retry", "explicit"} {
		if mode != "first" {
			t.Setenv("CODEX_THREAD_ID", "")
			t.Setenv("CLAUDE_CODE_SESSION_ID", "550e8400-e29b-41d4-a716-446655440001")
		}
		command := exec.Command(os.Args[0], "-test.run=^TestClaimCLIReplaysJournaledRequestAcrossProcesses$")
		command.Env = append(os.Environ(), "HOME="+home, "XDG_STATE_HOME="+home, "DIBS_SOCKET="+socket, "DIBS_ACTOR=changed-default", "DIBS_TEST_CLAIM_REPLAY_CHILD=1", "DIBS_TEST_CLAIM_REPLAY_SOCKET="+socket, "DIBS_TEST_CLAIM_REPLAY_MODE="+mode, "DIBS_TEST_CLAIM_REPLAY_ID="+first.OperationID)
		if output, err := command.CombinedOutput(); err != nil {
			t.Fatalf("%s child error=%v output=%q", mode, err, output)
		}
		select {
		case req := <-received:
			if mode == "first" {
				first = req
				if first.OperationID == "" || first.SessionID == "" || first.Harness != "codex" || first.HarnessSessionID != originalID {
					t.Fatal("first request missing replay fields")
				}
			} else if req != first {
				t.Fatalf("%s request differs from first", mode)
			}
		default:
			t.Fatalf("%s request not received", mode)
		}
	}
}

func TestCreateCLIPreservesJournalAfterServerInternalError(t *testing.T) {
	if os.Getenv("DIBS_TEST_CREATE_CHILD") == "1" {
		os.Exit(newApp().run([]string{"issue", "create",
			"--project", "demo", "--scope-kind", "project", "--title", "uncertain", "--allow-duplicate",
		}))
	}
	home := t.TempDir()
	socket := filepath.Join(testSocketDir(t), "create-error.sock")
	listener, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == "/healthz" {
			_ = json.NewEncoder(w).Encode(core.Health{Status: "ok", DBPath: os.Getenv("DIBS_DB")})
			return
		}
		if r.Method != http.MethodPost || r.URL.Path != "/v1/issues" {
			t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
		}
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = w.Write([]byte(`{"error":{"code":"internal_error","message":"commit outcome unknown"}}`))
	}))
	server.Listener.Close()
	server.Listener = listener
	server.Start()
	defer server.Close()
	t.Setenv("DIBS_DB", filepath.Join(home, "fixture.db"))
	command := exec.Command(os.Args[0], "-test.run=^TestCreateCLIPreservesJournalAfterServerInternalError$")
	command.Env = append(os.Environ(), "HOME="+home, "XDG_STATE_HOME="+home, "DIBS_SOCKET="+socket, "DIBS_ACTOR=tester", "DIBS_TEST_CREATE_CHILD=1")
	output, err := command.CombinedOutput()
	if err == nil || !strings.Contains(string(output), "create outcome is unconfirmed") {
		t.Fatalf("child error = %v, output = %q", err, output)
	}
	req := core.CreateIssueRequest{Project: "demo", ScopeKind: "project", Title: "uncertain", Actor: "tester"}
	target := "demo-" + core.OperationFingerprint(core.CreateFingerprintFields("demo", req))
	t.Setenv("HOME", home)
	id, _, err := readJournaledOperationID("create", target)
	if err != nil || id == "" {
		t.Fatalf("journal after API 500: id=%q err=%v", id, err)
	}
}

func TestCreateJournalSurvivesUncertainServerError(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	const previous = "op-previous-1111-2222-3333-444455556666"
	const current = "op-current-1111-2222-3333-444455556666"
	if _, _, err := journalOperationID("create", "demo-request", previous); err != nil {
		t.Fatal(err)
	}
	path, displaced, err := journalOperationID("create", "demo-request", current)
	if err != nil {
		t.Fatal(err)
	}
	if createFailureDefinitelyRejected(&client.ClientError{Code: "internal_error", Message: "commit outcome unknown"}) {
		t.Fatal("internal_error was treated as a definite rejection")
	}
	got, _, err := readJournaledOperationID("create", "demo-request")
	if err != nil {
		t.Fatal(err)
	}
	if got != current {
		t.Fatalf("journal after uncertain server error = %q, want %q", got, current)
	}
	if !createFailureDefinitelyRejected(&client.ClientError{Code: "validation_failed", Message: "invalid request"}) {
		t.Fatal("validation_failed was not treated as a definite rejection")
	}
	restoreJournaledOperationID(path, displaced)
	got, _, err = readJournaledOperationID("create", "demo-request")
	if err != nil {
		t.Fatal(err)
	}
	if got != previous {
		t.Fatalf("journal after definite rejection = %q, want %q", got, previous)
	}
}

func TestExistingLegacyOperationJournalRemainsInUse(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	legacy := filepath.Join(home, ".local/state/af-coordinator/operations")
	legacyDB := filepath.Join(home, ".local/share/af-coordinator/af-coordinator.db")
	if err := os.MkdirAll(legacy, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(legacyDB), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(legacyDB, []byte("existing"), 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := expandOperationJournalDir()
	if err != nil {
		t.Fatal(err)
	}
	if got != legacy {
		t.Fatalf("operation journal = %q, want %q", got, legacy)
	}
}

// TestJournalOperationIDPersistsBeforeSend covers the property the journal
// exists for: the key is on disk, readable back, and 0600 because it can
// replay an outcome containing a lease token.
func TestJournalOperationIDPersistsBeforeSend(t *testing.T) {
	t.Setenv("HOME", t.TempDir())

	path, previous, err := journalOperationID("claim", "demo-1", "op-first-0000-1111-2222-333344445555")
	if err != nil {
		t.Fatal(err)
	}
	if previous != "" {
		t.Errorf("previous = %q, want empty for a fresh journal", previous)
	}

	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if perm := info.Mode().Perm(); perm != 0o600 {
		t.Errorf("journal mode = %o, want 600", perm)
	}

	got, _, err := readJournaledOperationID("claim", "demo-1")
	if err != nil {
		t.Fatal(err)
	}
	if got != "op-first-0000-1111-2222-333344445555" {
		t.Errorf("journaled id = %q", got)
	}
}

// TestRejectedClaimRestoresPreviousOperationID is a regression test for a
// journal bug found during end-to-end validation: a later claim attempt that
// the daemon definitively rejected overwrote — and so destroyed — the
// operation ID of an earlier claim that had actually committed, leaving the
// committed outcome unrecoverable.
func TestRejectedClaimRestoresPreviousOperationID(t *testing.T) {
	t.Setenv("HOME", t.TempDir())

	const committed = "op-committed-1111-2222-3333-444455556666"
	const rejected = "op-rejected-9999-8888-7777-666655554444"

	if _, _, err := journalOperationID("claim", "demo-1", committed); err != nil {
		t.Fatal(err)
	}

	path, previous, err := journalOperationID("claim", "demo-1", rejected)
	if err != nil {
		t.Fatal(err)
	}
	if previous != committed {
		t.Fatalf("previous = %q, want the committed operation %q", previous, committed)
	}

	// The daemon answers with a typed rejection: the displaced key must return.
	restoreJournaledOperationID(path, previous)

	got, _, err := readJournaledOperationID("claim", "demo-1")
	if err != nil {
		t.Fatal(err)
	}
	if got != committed {
		t.Errorf("journaled id = %q, want the committed operation %q restored", got, committed)
	}
}

// TestRestoreRemovesJournalWhenNothingWasDisplaced keeps a rejected first
// attempt from leaving a useless key behind.
func TestRestoreRemovesJournalWhenNothingWasDisplaced(t *testing.T) {
	t.Setenv("HOME", t.TempDir())

	path, previous, err := journalOperationID("claim", "demo-1", "op-only-0000-1111-2222-333344445555")
	if err != nil {
		t.Fatal(err)
	}
	restoreJournaledOperationID(path, previous)

	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Errorf("journal still present after restoring an empty predecessor: %v", err)
	}
}

// TestSanitizeJournalNameContainsPathTraversal keeps a caller-supplied issue
// reference from steering the journal path.
func TestSanitizeJournalNameContainsPathTraversal(t *testing.T) {
	t.Setenv("HOME", t.TempDir())

	path, _, err := journalOperationID("claim", "../../escape", "op-traversal-1111-2222-3333-444455556666")
	if err != nil {
		t.Fatal(err)
	}
	dir, err := expandOperationJournalDir()
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Dir(path) != dir {
		t.Errorf("journal escaped its directory: %s", path)
	}
}
