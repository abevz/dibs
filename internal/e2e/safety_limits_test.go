package e2e

import (
	"bytes"
	"context"
	"encoding/json"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestSafetyLimitsOverUnixSocket(t *testing.T) {
	t.Parallel()
	h := NewHarness(t)
	h.StartDaemon()
	transport := &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return new(net.Dialer).DialContext(ctx, "unix", h.Socket)
	}}
	defer transport.CloseIdleConnections()
	client := &http.Client{Transport: transport, Timeout: timeout}
	for _, tc := range []struct {
		name, body string
		status     int
	}{
		{"unknown field", `{"key":"demo","name":"Demo","extra":true}`, 400},
		{"oversized", `{"key":"demo","name":"Demo","description":"` + strings.Repeat("x", 1<<20) + `"}`, 413},
	} {
		t.Run(tc.name, func(t *testing.T) {
			resp, err := client.Post("http://dibsd/v1/projects", "application/json", strings.NewReader(tc.body))
			if err != nil {
				t.Fatal(err)
			}
			defer resp.Body.Close()
			var envelope struct{ Error struct{ Code string } }
			if err := json.NewDecoder(resp.Body).Decode(&envelope); err != nil || resp.StatusCode != tc.status || envelope.Error.Code != "validation_failed" {
				t.Fatalf("status=%d error=%q decode=%v", resp.StatusCode, envelope.Error.Code, err)
			}
		})
	}
	start := time.Now()
	resp, err := client.Get("http://dibsd/v1/events?wait_ms=200")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var page struct{ Events []json.RawMessage }
	if err := json.NewDecoder(resp.Body).Decode(&page); err != nil || resp.StatusCode != http.StatusOK || len(page.Events) != 0 || time.Since(start) < 200*time.Millisecond {
		t.Fatalf("poll returned %d after %v, events=%d, decode=%v", resp.StatusCode, time.Since(start), len(page.Events), err)
	}
	h.SeedProject("demo")
}

func TestLargeEvidenceCloseConcurrentHeartbeat(t *testing.T) {
	t.Parallel()
	h, id := seeded(t)
	other := h.CreateIssue("demo", "Independent lease")
	closeEnv, heartbeatEnv := h.claim(id), h.claim(other)
	path := filepath.Join(h.Dir, "large.log")
	if err := os.WriteFile(path, nil, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Truncate(path, 32<<20); err != nil {
		t.Fatal(err)
	}
	diff := strings.Repeat("a", 64)
	h.RunCLI("artifact", "register", "--issue", id, "--kind", "log", "--file", path, "--diff-hash", diff).RequireSuccess(t)

	ctx, cancel := context.WithTimeout(t.Context(), timeout)
	defer cancel()
	closeCmd := h.command(ctx, "dibs", "issue", "close", id, "--resolution", "done", "--expected-version", "latest",
		"--require-evidence", "log", "--diff-hash", diff, "--note", "Verified log")
	closeCmd.Env = append(closeCmd.Env, closeEnv...)
	var stderr bytes.Buffer
	closeCmd.Stderr = &stderr
	if err := closeCmd.Start(); err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	heartbeat := h.RunCLIWithEnv(heartbeatEnv, "issue", "heartbeat", other)
	elapsed := time.Since(start)
	if err := closeCmd.Wait(); err != nil {
		t.Fatalf("close: %v: %s", err, stderr.String())
	}
	heartbeat.RequireSuccess(t)
	if elapsed > 2*time.Second {
		t.Fatalf("heartbeat delayed by %v during evidence close", elapsed)
	}
	h.requireDone(id)
}
