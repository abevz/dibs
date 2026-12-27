package e2e

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestIssueRunPendingStop(t *testing.T) {
	for _, outcome := range []string{"expiry", "resume", "handoff", "failure"} {
		t.Run(outcome, func(t *testing.T) {
			t.Parallel()
			h := NewHarness(t)
			operator := []string{"DIBS_OPERATOR_TOKEN=scratch-operator"}
			h.StartDaemon(operator...)
			h.SeedProject("demo")
			id := h.CreateIssue("demo", "Stop during work")
			control := func(action string) {
				t.Helper()
				h.RunCLIWithEnv(operator, "control", action, "--issue", id).RequireSuccess(t)
			}
			args := []string{"issue", "run", id, "--ttl", "6"}
			if outcome == "resume" {
				dirtyCheckout(t, h)
				var repo struct{ ID string }
				h.RunCLIJSON(&repo, "repo", "add", "--project", "demo", "--logical-name", "demo", "--canonical-git-dir", filepath.Join(h.Dir, ".git"))
				h.RunCLI("worktree", "register", "--repo", repo.ID, "--absolute-path", h.Dir, "--branch", "topic", "--main").RequireSuccess(t)
				args = append(args, "--operator-control")
			}
			// Keep the child alive until the test observes a refused renewal.
			script := `echo pid=$$ >&2; read -r action || exit 12
			case "$action" in
				handoff) dibs hooks handoff --note "winding down";;
				failure) exit 13;;
			esac`
			if outcome == "expiry" {
				script = `trap '' TERM; echo pid=$$ >&2; exec sleep 15`
			}
			ctx, cancel := context.WithTimeout(t.Context(), 12*time.Second)
			defer cancel()
			cmd := h.command(ctx, "dibs", append(args, "--", "sh", "-c", script)...)
			input, err := cmd.StdinPipe()
			if err != nil {
				t.Fatal(err)
			}
			stderr, err := cmd.StderrPipe()
			if err != nil {
				t.Fatal(err)
			}
			if err := cmd.Start(); err != nil {
				t.Fatal(err)
			}
			defer func() {
				if cmd.ProcessState == nil {
					input.Close()
					cancel()
					_ = cmd.Wait()
				}
			}()
			scanner := bufio.NewScanner(stderr)
			var log strings.Builder
			until := func(text string) string {
				t.Helper()
				for scanner.Scan() {
					line := scanner.Text()
					log.WriteString(line + "\n")
					if text != "" && strings.Contains(line, text) {
						return line
					}
				}
				if text != "" || scanner.Err() != nil {
					t.Fatalf("waiting for %q: %v\n%s", text, scanner.Err(), log.String())
				}
				return ""
			}
			pid, err := strconv.Atoi(strings.TrimPrefix(until("pid="), "pid="))
			if err != nil || pid <= 0 {
				t.Fatal("missing child pid")
			}
			control("stop")
			var state struct {
				Lease struct {
					Expiry time.Time `json:"expires_at"`
				}
			}
			h.RunCLIJSON(&state, "issue", "get", id)
			expiry := state.Lease.Expiry
			until("operator stop pending")
			h.RunCLIJSON(&state, "issue", "get", id)
			if state.Lease.Expiry != expiry || !time.Now().Before(expiry) {
				t.Fatal("pending stop changed or lost the lease")
			}
			switch outcome {
			case "resume":
				control("resume")
				time.Sleep(time.Until(expiry) + 100*time.Millisecond)
				h.RunCLIJSON(&state, "issue", "get", id)
				if !state.Lease.Expiry.After(expiry) {
					t.Fatal("no renewal after resume")
				}
			case "expiry":
				time.Sleep(time.Until(expiry))
				if err := syscall.Kill(pid, 0); !errors.Is(err, syscall.ESRCH) {
					t.Errorf("old child still present at lease expiry: %v", err)
				}
				control("resume")
				h.claim(id)
			}
			if outcome != "expiry" {
				if _, err := fmt.Fprintln(input, outcome); err != nil {
					t.Fatal(err)
				}
			}
			input.Close()
			until("")
			err = cmd.Wait()
			want := map[string]int{"expiry": 4, "failure": 13}[outcome]
			if ctx.Err() != nil || cmd.ProcessState.ExitCode() != want || strings.Count(log.String(), "operator stop pending") != 1 {
				t.Fatalf("want exit %d: %v\n%s", want, err, log.String())
			}
			v := h.issue(id)
			switch outcome {
			case "resume":
				h.requireDone(id)
			case "handoff":
				if v.Lease != nil || len(v.Notes) != 1 || v.Notes[0].Body != "HANDOFF: winding down" {
					t.Fatal("missing handoff")
				}
			case "failure":
				if v.Lease == nil || len(v.Notes) != 1 || !strings.Contains(log.String(), "Recovery:") {
					t.Fatal("missing recovery", log.String())
				}
			case "expiry":
				if v.Lease == nil || v.Lease.Generation != 2 || len(v.Notes) != 0 {
					t.Fatal("old run interfered with replacement")
				}
			}
		})
	}
}
