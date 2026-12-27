package main

import (
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/abevz/dibs/internal/core"
)

const sampleLease = `{"version":1,"issue_id":"afc-212","lease_token":"fixture-secret","lease_generation":7}`

func TestLeaseFileValidation(t *testing.T) {
	path := filepath.Join(t.TempDir(), "token")
	t.Setenv("DIBS_LEASE_TOKEN", "")
	t.Setenv("DIBS_LEASE_TOKEN_FILE", path)
	for _, tc := range []struct{ name, data, args, want string }{
		{"structured", " \n" + sampleLease, "close afc-212", "issue close requires --resolution"},
		{"plaintext", "fixture-secret\n", "close afc-212", "issue close requires --resolution"},
		{"missing version", strings.Replace(sampleLease, `"version":1,`, "", 1), "release afc-212", "version 1"},
		{"blank token", strings.Replace(sampleLease, "fixture-secret", " ", 1), "release afc-212", "lease_token"},
		{"missing token", strings.Replace(sampleLease, `"lease_token":"fixture-secret",`, "", 1), "release afc-212", "lease_token"},
		{"zero", strings.Replace(sampleLease, "7", "0", 1), "heartbeat afc-212", "positive"},
		{"negative", strings.Replace(sampleLease, "7", "-1", 1), "heartbeat afc-212", "positive"},
		{"missing generation", strings.Replace(sampleLease, `,"lease_generation":7`, "", 1), "release afc-212", "positive"},
		{"trailing", sampleLease + "{}", "handoff afc-212", "invalid JSON"},
		{"unknown field", strings.Replace(sampleLease, "{", `{"extra":0,`, 1), "release afc-212", "invalid JSON"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := os.WriteFile(path, []byte(tc.data), 0600); err != nil {
				t.Fatal(err)
			}
			err := validateCommandArgs(strings.Fields("issue " + tc.args))
			if err == nil || !strings.Contains(err.Error(), tc.want) || strings.Contains(err.Error(), "fixture-secret") || (tc.name == "structured" && strings.Contains(err.Error(), "--lease-generation")) {
				t.Fatalf("validation: %v", err)
			}
		})
	}
}

func TestManualLeaseFileCLI(t *testing.T) {
	bin := buildAfctlForRunTest(t)
	home := t.TempDir()
	db := filepath.Join(home, "test.db")
	dir := t.TempDir()
	path := filepath.Join(dir, "lease")
	socket := filepath.Join(testSocketDir(t), "lease.sock")
	listener, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	var requests, mutations atomic.Int32
	var race, failRelease atomic.Bool
	server := http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/healthz" {
			json.NewEncoder(w).Encode(map[string]string{"status": "ok", "db_path": db})
			return
		}
		if r.Method == "GET" {
			fmt.Fprint(w, `{"issue":{"version":3},"lease":{"lease_generation":7}}`)
			return
		}
		action := filepath.Base(r.URL.Path)
		if action == "claim" {
			if race.Load() {
				if err := os.WriteFile(path, []byte("winner"), 0600); err != nil {
					t.Error(err)
				}
			}
			fmt.Fprint(w, `{"lease_token":"fixture-secret","lease_generation":7,"version":3}`)
			return
		}
		var body core.CloseIssueRequest
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body.LeaseToken != "fixture-secret" || body.LeaseGeneration != 7 {
			t.Error("wrong lease sent to", action)
		}
		if action == "close" && body.ExpectedVersion != 3 && body.ExpectedVersion != core.LatestIssueVersion {
			t.Error("missing close version")
		}
		mutations.Add(1)
		if race.Load() && action != "release" {
			t.Error("expected release")
		}
		if failRelease.Load() {
			http.Error(w, "fixture-secret", 500)
			return
		}
		fmt.Fprint(w, `{"expires_at":"2099-01-01T00:00:00Z"}`)
	})}
	go server.Serve(listener)
	t.Cleanup(func() { server.Close() })
	run := func(wantError bool, args ...string) string {
		t.Helper()
		cmd := exec.Command(bin, append([]string{"issue"}, args...)...)
		cmd.Env = append(os.Environ(), "HOME="+home, "DIBS_DB="+db, "DIBS_SOCKET="+socket, "DIBS_ACTOR=tester", "DIBS_LEASE_TOKEN=", "DIBS_LEASE_TOKEN_FILE="+path, "XDG_STATE_HOME="+home)
		out, err := cmd.CombinedOutput()
		if strings.Contains(string(out), "fixture-secret") {
			t.Fatal("lease token leaked")
		}
		if (err != nil) != wantError {
			t.Fatalf("%v: %v %s", args, err, out)
		}
		return string(out)
	}
	localFailure := func(args ...string) {
		t.Helper()
		before := requests.Load()
		run(true, args...)
		if before != requests.Load() {
			t.Fatal("contacted daemon", args)
		}
	}
	help := run(false, "claim", "--help")
	if !strings.Contains(strings.ToLower(help), "manual fallback") || !strings.Contains(help, "dibs issue run") {
		t.Fatal(help)
	}
	for _, id := range []string{"afc-212", "4cb6c5a1-2db1-4918-9981-f1bfba731049"} {
		args := []string{"claim", id, "--token-file", path}
		if id != "afc-212" {
			args = append(args, "--json")
		}
		out := run(false, args...)
		if strings.Contains(out, "lease_token") || strings.Contains(out, "Lease Token:") {
			t.Fatal("token field in output")
		}
		info, err := os.Stat(path)
		if err != nil || info.Mode().Perm() != 0600 {
			t.Fatal("expected private lease file", err)
		}
		data, err := os.ReadFile(path)
		if err != nil || strings.TrimSpace(string(data)) != strings.Replace(sampleLease, "afc-212", id, 1) {
			t.Fatal("unexpected lease file")
		}
		localFailure("claim", id, "--token-file", path)
		localFailure("close", "afc-999", "--resolution", "done", "--expected-version", "latest")
		localFailure("release", id, "--lease-generation", "8")
		for _, args := range [][]string{
			{"heartbeat", id}, {"update", id, "--title", "New"}, {"close", id, "--resolution", "done"}, {"release", id}, {"handoff", id, "--note", "HANDOFF: next steps"},
			{"close", id, "--resolution", "done", "--expected-version", "3"},
			{"close", id, "--resolution", "done", "--expected-version", "latest"},
			{"heartbeat", id, "--lease-generation", "7"},
		} {
			before := mutations.Load()
			run(false, args...)
			if mutations.Load() != before+1 {
				t.Fatal("missing mutation", args)
			}
		}
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
	}
	for _, bad := range []string{"", filepath.Join(dir, "missing", "token"), dir} {
		localFailure("claim", "afc-212", "--token-file", bad)
	}
	for _, data := range []string{" \n{broken", strings.Replace(sampleLease, `"version":1`, `"version":2`, 1), "fixture-secret\n"} {
		if err := os.WriteFile(path, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
		if data == "fixture-secret\n" {
			run(false, "heartbeat", "afc-212")
			run(false, "release", "afc-212", "--lease-generation", "7")
		} else {
			localFailure("heartbeat", "afc-212")
			localFailure("release", "afc-212", "--lease-generation", "7")
		}
	}
	race.Store(true)
	for _, failed := range []bool{false, true} {
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
		failRelease.Store(failed)
		before := mutations.Load()
		out := run(true, "claim", "afc-212", "--token-file", path, "--json")
		want := "compensating release succeeded"
		if failed {
			want = "compensating release failed"
		}
		if mutations.Load() != before+1 || !strings.Contains(out, want) || strings.Contains(out, "dibs-op issue operator-release") != failed {
			t.Fatal(out)
		}
		data, err := os.ReadFile(path)
		if err != nil || string(data) != "winner" {
			t.Fatal("clobbered concurrent writer")
		}
		entries, err := os.ReadDir(dir)
		if err != nil || len(entries) != 1 {
			t.Fatal("temporary file left behind")
		}
	}
}
