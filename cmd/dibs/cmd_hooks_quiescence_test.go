package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/abevz/dibs/internal/core"
	"github.com/abevz/dibs/internal/operatorcontrol"
)

func TestHooksQuiescenceAndHolderClose(t *testing.T) {
	bin := buildAfctlForRunTest(t)
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_STATE_HOME", filepath.Join(home, "state"))
	t.Setenv("DIBS_SOCKET", filepath.Join(testSocketDir(t), "dibs.sock"))
	t.Setenv("DIBS_DB", filepath.Join(home, "test.db"))
	t.Setenv("DIBS_NO_UPDATE_NOTIFIER", "1")
	t.Setenv("DIBS_ACTOR", "fixture")
	t.Setenv("DIBS_OPERATOR_TOKEN", "")
	t.Setenv("DIBS_LEASE_TOKEN", "")
	t.Setenv("DIBS_LEASE_TOKEN_FILE", "")
	t.Setenv("DIBS_ISSUE_ID", "")
	t.Setenv("DIBS_LEASE_GENERATION", "")
	t.Setenv("DIBS_COMPLETION_FILE", "")
	t.Setenv("DIBS_MAX_AUTO_ATTEMPTS", "3")
	st := startScratchCLIDaemon(t)

	run := func(exit int, stdin string, args ...string) string {
		t.Helper()
		cmd := exec.CommandContext(t.Context(), bin, args...)
		cmd.Dir = home
		cmd.Stdin = strings.NewReader(stdin)
		out, err := cmd.CombinedOutput()
		if err == nil && exit == 0 {
			return string(out)
		}
		var status *exec.ExitError
		if errors.As(err, &status) && status.ExitCode() == exit {
			return string(out)
		}
		t.Fatalf("dibs %v returned %v, want exit %d: %s", args, err, exit, out)
		return ""
	}
	ctx := t.Context()
	if _, err := st.CreateProject(ctx, "audit", "Audit", ""); err != nil {
		t.Fatal(err)
	}
	create := func(title string) core.Issue {
		t.Helper()
		issue, err := st.CreateIssue(ctx, "audit", core.CreateIssueRequest{ScopeKind: "project", Title: title, Actor: "fixture"})
		if err != nil {
			t.Fatal(err)
		}
		return issue
	}
	issue := create("Manual holder completion")
	claim, err := st.ClaimIssue(ctx, issue.ID, "fixture", 600)
	if err != nil {
		t.Fatal(err)
	}
	generation := strconv.FormatInt(claim.LeaseGeneration, 10)
	tokenFile := filepath.Join(t.TempDir(), "token")
	if err := os.WriteFile(tokenFile, []byte(claim.LeaseToken), 0600); err != nil {
		t.Fatal(err)
	}
	marker := filepath.Join(home, "complete")
	hook := []string{"hooks", "activity-hook"}
	run(0, "not even JSON", hook...) // Unclaimed sessions do not read payloads.
	t.Setenv("DIBS_ISSUE_ID", issue.ShortID)
	t.Setenv("DIBS_LEASE_GENERATION", generation)
	t.Setenv("DIBS_LEASE_TOKEN", claim.LeaseToken)
	t.Setenv("DIBS_COMPLETION_FILE", marker)

	refuseMarker := func(kind, id string) {
		t.Helper()
		out := run(1, "", "hooks", "complete")
		if !strings.Contains(out, kind) || !strings.Contains(out, id) || !strings.Contains(out, "active work") {
			t.Fatalf("refusal did not report active item: %q", out)
		}
		if _, err := os.Stat(marker); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("marker was written despite activity: %v", err)
		}
	}
	allowMarker := func() {
		t.Helper()
		run(0, "", "hooks", "complete")
		if data, err := os.ReadFile(marker); err != nil || string(data) != "done\n" {
			t.Fatalf("completion marker = %q, %v", data, err)
		}
		if err := os.Remove(marker); err != nil {
			t.Fatal(err)
		}
	}
	status := func(wantID string, scope ...string) {
		t.Helper()
		out := run(0, "", append([]string{"--json", "hooks", "activity", "status"}, scope...)...)
		var got operatorcontrol.SafePointStatus
		if err := json.Unmarshal([]byte(out), &got); err != nil || got.Quiescent != (wantID == "") || got.ActiveWork == nil {
			t.Fatalf("activity status = %s, error = %v", out, err)
		}
		if (wantID == "" && len(got.ActiveWork) != 0) || (wantID != "" && (len(got.ActiveWork) != 1 || got.ActiveWork[0].ID != wantID)) {
			t.Fatalf("activity status = %s, want ID %q", out, wantID)
		}
	}

	run(0, `{"hook_event_name":"SubagentStart","session_id":"abc","agent_id":"agent-1","agent_type":"Explore"}`, hook...)
	refuseMarker(operatorcontrol.Subagent, "agent-1")
	status("agent-1", "--issue", issue.ID, "--lease-generation", generation)
	run(0, `{"hook_event_name":"SubagentStop","agent_id":"agent-1","agent_type":"Explore"}`, hook...)
	allowMarker()

	run(0, `{"hook_event_name":"PreToolUse","tool_name":"Bash","tool_use_id":"tool-1","tool_input":{"command":"fixture","run_in_background":true}}`, hook...)
	refuseMarker(operatorcontrol.BackgroundCommand, "tool-1")
	run(0, `{"hook_event_name":"PostToolUse","tool_name":"Bash","tool_use_id":"tool-1","tool_response":{"backgroundTaskId":"job-1"}}`, hook...)
	refuseMarker(operatorcontrol.BackgroundCommand, "job-1")
	status("job-1")
	run(0, `{"hook_event_name":"TaskCompleted","task_id":"job-1","task_subject":"Fixture"}`, hook...)
	allowMarker()
	run(0, `{"hook_event_name":"PreToolUse","tool_name":"Bash","tool_use_id":"synchronous","tool_input":{"command":"dibs hooks complete"}}`, hook...)
	allowMarker()
	run(0, `{"hook_event_name":"PreToolUse","tool_name":"Bash","tool_use_id":"failed","tool_input":{"run_in_background":true}}`, hook...)
	run(0, `{"hook_event_name":"PostToolUseFailure","tool_name":"Bash","tool_use_id":"failed","error":"fixture failure"}`, hook...)
	status("")

	run(0, `{"hook_event_name":"PreToolUse","tool_name":"Agent","tool_use_id":"delegated","tool_input":{"run_in_background":true}}`, hook...)
	run(0, `{"hook_event_name":"PostToolUse","tool_name":"Agent","tool_use_id":"delegated","tool_response":{"status":"async_launched","agentId":"worker"}}`, hook...)
	refuseMarker(operatorcontrol.Subagent, "worker")
	run(0, `{"hook_event_name":"SubagentStop","agent_id":"worker"}`, hook...)
	status("")

	run(0, "", "hooks", "activity", "start", "--kind", "subagent", "--id", "lost-stop")
	status("lost-stop")
	run(1, "", "hooks", "activity", "clear", "--reason", " ")
	run(0, "", "hooks", "activity", "clear", "--reason", "Verified the fixture worker stopped")
	status("")

	run(0, "", "hooks", "activity", "start", "--kind", "background_command", "--id", "manual-job")
	t.Setenv("DIBS_LEASE_TOKEN", "")
	t.Setenv("DIBS_LEASE_TOKEN_FILE", tokenFile)
	closeArgs := []string{"issue", "close", issue.ID, "--resolution", "done", "--expected-version", "latest", "--lease-generation", generation}
	if out := run(1, "", closeArgs...); !strings.Contains(out, "manual-job") {
		t.Fatalf("UUID close did not see activity from short ID: %s", out)
	}
	if got, lease, err := st.GetIssue(ctx, issue.ID); err != nil || got.Status != "in_progress" || lease == nil {
		t.Fatalf("blocked close changed issue or lease: %q, %v", got.Status, err)
	}
	if data, err := os.ReadFile(tokenFile); err != nil || string(data) != claim.LeaseToken {
		t.Fatal("blocked close did not preserve the lease token file")
	}
	run(0, "", "hooks", "activity", "stop", "--id", "manual-job", "--issue", issue.ID, "--lease-generation", generation)
	run(0, "", closeArgs...)
	if got, lease, err := st.GetIssue(ctx, issue.ID); err != nil || got.Status != "done" || lease != nil {
		t.Fatalf("quiescent close did not complete: %q, %v", got.Status, err)
	}

	t.Setenv("DIBS_ISSUE_ID", "")
	t.Setenv("DIBS_LEASE_GENERATION", "")
	t.Setenv("DIBS_LEASE_TOKEN_FILE", "")
	t.Setenv("DIBS_COMPLETION_FILE", "")
	for _, tc := range []struct {
		name, script string
		marker       bool
		wantExit     int
		wantStatus   string
	}{
		{"reported work remains", `"$1" hooks activity start --kind background_command --id remaining-job`, false, 1, "in_progress"},
		{"work starts after marker", `"$1" hooks complete && "$1" hooks activity start --kind subagent --id remaining-job`, true, 1, "in_progress"},
		{"reported work stopped", `"$1" hooks activity start --kind subagent --id stopped-job && "$1" hooks activity stop --id stopped-job && "$1" hooks complete`, true, 0, "done"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			testIssue := create(tc.name)
			args := []string{"issue", "run", testIssue.ShortID, "--ttl", "120"}
			if tc.marker {
				args = append(args, "--require-complete")
			}
			out := run(tc.wantExit, "", append(args, "--", "sh", "-c", tc.script, "fixture", bin)...)
			got, lease, err := st.GetIssue(ctx, testIssue.ID)
			if err != nil || got.Status != tc.wantStatus || (lease != nil) != (tc.wantExit != 0) {
				t.Fatalf("post-run status = %s error = %v; output: %s", got.Status, err, out)
			}
			if tc.wantExit != 0 {
				notes, err := st.ListNotes(ctx, testIssue.ID)
				if err != nil || len(notes) != 1 || !strings.HasPrefix(notes[0].Body, "HANDOFF: completion refused") ||
					!strings.Contains(notes[0].Body, "remaining-job") || !strings.Contains(notes[0].Body, "lease retained until TTL") {
					t.Fatalf("missing quiescence recovery note: %v, %v", notes, err)
				}
			}
		})
	}
}

func TestActivityResponseLifecycleFields(t *testing.T) {
	for _, tc := range []struct {
		input, id string
		active    bool
	}{
		{`{"backgroundTaskId":"task1"}`, "task1", true},
		{`{"task_id":"task2"}`, "task2", true},
		{`{"status":"running"}`, "", true},
		{`{"isAsync":true}`, "", true},
		{`{"status":"async_launched","agentId":"agent-1"}`, "agent-1", true},
		{`{"isAsync":false,"status":"completed"}`, "", false},
		{`"tool failed"`, "", false},
	} {
		t.Run(fmt.Sprint(tc.input), func(t *testing.T) {
			if id, active := activityToolResponse(json.RawMessage(tc.input)); id != tc.id || active != tc.active {
				t.Fatalf("response produced %q/%v, want %q/%v", id, active, tc.id, tc.active)
			}
		})
	}
}
