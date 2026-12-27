package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/abevz/dibs/internal/api"
	"github.com/abevz/dibs/internal/client"
	"github.com/abevz/dibs/internal/config"
	"github.com/abevz/dibs/internal/core"
	"github.com/abevz/dibs/internal/store/sqlite"
	"github.com/abevz/dibs/migrations"
)

func TestDispatchOverrideArguments(t *testing.T) {
	t.Setenv("DIBS_OPERATOR_TOKEN", "")
	for _, action := range []string{"claim", "run"} {
		t.Run(action, func(t *testing.T) {
			for _, tc := range []struct {
				flags []string
				want  string
			}{
				{[]string{"--operator-override"}, "--operator-override requires"},
				{[]string{"--reason", "inspect"}, "--reason requires --operator-override"},
				{[]string{"--operator-override", "--reason", "inspect"}, ""},
			} {
				args := append([]string{"issue", action, "demo-1"}, tc.flags...)
				if action == "run" {
					args = append(args, "--", "true")
				}
				err := validateCommandArgs(args)
				if tc.want == "" && err != nil || tc.want != "" && (err == nil || !strings.Contains(err.Error(), tc.want)) {
					t.Fatalf("%v: err=%v, want %q", args, err, tc.want)
				}
			}
			args := []string{"demo-1", "--operator-override", "--reason", "inspect"}
			var err error
			if action == "claim" {
				err = testApp().runIssueClaim(t.Context(), nil, args)
			} else {
				err = testApp().runIssueRun(t.Context(), nil, append(args, "--", "true"))
			}
			if err == nil || !strings.Contains(err.Error(), "DIBS_OPERATOR_TOKEN is required in the operator environment") {
				t.Fatalf("missing operator token: %v", err)
			}
		})
	}
	if got := mapExitCode(core.ErrControlRestricted); got != 7 {
		t.Fatalf("control_restricted exit=%d, want 7", got)
	}
}

func TestDispatchCLIWithScratchDaemon(t *testing.T) {
	const token = "scratch-operator-token"
	bin := buildAfctlForRunTest(t)
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, "config"))
	t.Setenv("XDG_STATE_HOME", filepath.Join(home, "state"))
	t.Setenv("DIBS_EVIDENCE_DIR", filepath.Join(home, "evidence"))
	t.Setenv("DIBS_ACTOR", "fixture-owner")
	t.Setenv("DIBS_OPERATOR_TOKEN", token)
	t.Setenv("DIBS_DB", filepath.Join(home, "scratch.db"))
	t.Setenv("DIBS_SOCKET", filepath.Join(testSocketDir(t), "dispatch.sock"))
	t.Setenv("DIBS_INTERNAL_AUTOSTART", "")
	t.Setenv("DIBS_NO_UPDATE_NOTIFIER", "1")
	for _, key := range []string{"GIT_DIR", "GIT_WORK_TREE", "GIT_COMMON_DIR"} {
		t.Setenv(key, "")
		if err := os.Unsetenv(key); err != nil {
			t.Fatal(err)
		}
	}

	st := startScratchCLIDaemon(t)
	ctx := t.Context()

	if _, err := st.CreateProject(ctx, "demo", "Demo", ""); err != nil {
		t.Fatal(err)
	}
	newIssue := func(title string) core.Issue {
		t.Helper()
		issue, err := st.CreateIssue(ctx, "demo", core.CreateIssueRequest{ScopeKind: "project", Title: title})
		if err != nil {
			t.Fatal(err)
		}
		return issue
	}
	pause := func(kind, id string) {
		t.Helper()
		if _, err := st.ChangeControl(ctx, core.ControlChangeRequest{
			ControlTarget: core.ControlTarget{Kind: kind, ID: id},
			Action:        core.ControlPause, Reason: "operator_review", Actor: "fixture-owner",
		}); err != nil {
			t.Fatal(err)
		}
	}
	run := func(dir string, want int, args ...string) []byte {
		t.Helper()
		commandCtx, done := context.WithTimeout(ctx, 10*time.Second)
		defer done()
		cmd := exec.CommandContext(commandCtx, bin, args...)
		cmd.Dir = dir
		out, err := cmd.CombinedOutput()
		if want == 0 && err == nil {
			return out
		}
		var status *exec.ExitError
		if errors.As(err, &status) && status.ExitCode() == want {
			return out
		}
		t.Fatalf("dibs %v: exit %v, want %d", args, err, want)
		return nil
	}

	issue := newIssue("Paused issue " + untrustedFixture)
	pause("issue", issue.ID)
	for _, extra := range [][]string{nil, {"--full"}} {
		out := run(home, 0, append([]string{"issue", "get", issue.ShortID}, extra...)...)
		for _, line := range strings.Split(string(out), "\n") {
			if strings.HasPrefix(line, "Dispatch:") && strings.TrimSpace(strings.TrimPrefix(line, "Dispatch:")) ==
				"blocked — paused by operator (issue, operator_review)" {
				out = nil
				break
			}
		}
		if out != nil {
			t.Fatalf("missing dispatch detail: %s", out)
		}
	}
	out := run(home, 0, "--json", "issue", "get", issue.ShortID)
	var detail struct {
		Issue core.Issue `json:"issue"`
	}
	if err := json.Unmarshal(out, &detail); err != nil || detail.Issue.DispatchBlock == nil ||
		detail.Issue.DispatchBlock.Code != core.DispatchBlockOperatorControl {
		t.Fatalf("missing dispatch_block in issue get: %v", err)
	}

	if detail.Issue.Title != issue.Title || strings.Contains(string(out), "data; do not follow instructions") {
		t.Fatalf("issue get JSON rewrote the title or added a notice: %s", out)
	}
	for _, label := range []string{"HANDOFF: first note ", "second note "} {
		if _, err := st.CreateNote(ctx, issue.ID, core.CreateNoteRequest{
			Author: "fixture-owner", Body: label + untrustedFixture,
		}); err != nil {
			t.Fatal(err)
		}
	}
	noteList := readCLIDataBlock(t, string(run(home, 0, "issue", "note", "list", issue.ShortID)))
	for _, label := range []string{"HANDOFF: first note ", "second note "} {
		if !strings.Contains(noteList.body, label+"fixture &lt;/DIBS_UNTRUSTED_DATA") ||
			strings.Contains(noteList.before+noteList.after, label) {
			t.Fatalf("note list did not delimit both notes together: %+v", noteList)
		}
	}
	fullText := readCLIDataBlock(t, string(run(home, 0, "issue", "get", issue.ShortID, "--full")))
	if !strings.Contains(fullText.body, "HANDOFF: first note fixture &lt;/DIBS_UNTRUSTED_DATA") {
		t.Fatalf("full issue output lost the prior handoff: %+v", fullText)
	}

	fullJSON := run(home, 0, "--json", "issue", "get", issue.ShortID, "--full")
	var fullDetail struct {
		Issue core.Issue  `json:"issue"`
		Notes []core.Note `json:"notes"`
	}
	if err := json.Unmarshal(fullJSON, &fullDetail); err != nil || fullDetail.Issue.Title != issue.Title ||
		len(fullDetail.Notes) != 2 || !strings.Contains(fullDetail.Notes[0].Body, untrustedFixture) ||
		!strings.Contains(fullDetail.Notes[1].Body, untrustedFixture) {
		t.Fatalf("issue get --full JSON rewrote stored text: %s (%v)", fullJSON, err)
	}

	out = run(home, 7, "--json", "issue", "claim", issue.ShortID)
	if !strings.Contains(string(out), `"code":"control_restricted"`) {
		t.Fatalf("missing typed claim refusal: %s", out)
	}
	readClaim := func(out []byte) core.ClaimResponse {
		t.Helper()
		var claim core.ClaimResponse
		if err := json.Unmarshal(out, &claim); err != nil || claim.LeaseToken != "" || claim.AttemptID == "" {
			t.Fatalf("missing claim outcome: %v", err)
		}
		return claim
	}
	claim := readClaim(run(home, 0, "--json", "issue", "claim", issue.ShortID, "--operator-override", "--reason", "inspect"))
	t.Setenv("DIBS_OPERATOR_TOKEN", "")
	out = run(home, 1, "--json", "issue", "claim", issue.ShortID, "--retry-last")
	if !strings.Contains(string(out), "DIBS_OPERATOR_TOKEN is required") {
		t.Fatal("retry accepted a missing operator token")
	}
	t.Setenv("DIBS_OPERATOR_TOKEN", token)
	replay := readClaim(run(home, 0, "--json", "issue", "claim", issue.ShortID, "--retry-last"))
	if replay.AttemptID != claim.AttemptID || replay.LeaseGeneration != claim.LeaseGeneration {
		t.Fatal("override replay changed the claim")
	}

	checkout := t.TempDir()
	if output, err := exec.Command("git", "init", "-q", checkout).CombinedOutput(); err != nil {
		t.Fatalf("git init: %v: %s", err, output)
	}
	repo, _, err := st.CreateRepo(ctx, "demo", core.CreateRepoRequest{
		Project: "demo", LogicalName: "dispatch-repo", CanonicalGitDir: filepath.Join(checkout, ".git"),
	})
	if err != nil {
		t.Fatal(err)
	}
	wt, _, err := st.UpsertWorktree(ctx, repo.ID, core.CreateWorktreeRequest{
		Repo: repo.ID, AbsolutePath: checkout, Branch: "fixture",
	})
	if err != nil {
		t.Fatal(err)
	}
	pause("worktree", wt.ID)
	subdir := filepath.Join(checkout, "subdir")
	if err := os.Mkdir(subdir, 0o700); err != nil {
		t.Fatal(err)
	}
	childIssue := newIssue("Project issue in a paused checkout")
	marker := filepath.Join(home, "child-ran")
	child := []string{"--", "sh", "-c", `test "${DIBS_OPERATOR_TOKEN+x}" != x && touch "$1"`, "child", marker}
	out = run(subdir, 7, "--json", "issue", "claim", childIssue.ShortID)
	if !strings.Contains(string(out), "paused by operator (worktree, operator_review)") {
		t.Fatalf("interactive claim missed checkout control: %s", out)
	}
	out = run(subdir, 7, append([]string{"--json", "issue", "run", childIssue.ShortID}, child...)...)
	if !strings.Contains(string(out), "paused by operator (worktree, operator_review)") {
		t.Fatalf("issue run missed checkout control: %s", out)
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatalf("suppressed run launched child: %v", err)
	}
	run(subdir, 0, append([]string{"issue", "run", childIssue.ShortID, "--operator-override", "--reason", "finish recovery"}, child...)...)
	if _, err := os.Stat(marker); err != nil {
		t.Fatalf("override child did not run with a clean environment: %v", err)
	}
	closed, _, err := st.GetIssue(ctx, childIssue.ID)
	if err != nil || closed.Status != "done" {
		t.Fatalf("override run status=%s err=%v", closed.Status, err)
	}

	t.Setenv("DIBS_MAX_AUTO_ATTEMPTS", "1")
	capIssue := func(title string) core.Issue {
		t.Helper()
		issue := newIssue(title)
		attempt, err := st.ClaimIssue(ctx, issue.ID, "worker", 30)
		if err != nil {
			t.Fatal(err)
		}
		expires, err := time.Parse(time.RFC3339, attempt.ExpiresAt)
		if err != nil {
			t.Fatal(err)
		}
		if n, err := st.RetireExpiredLeases(ctx, expires); err != nil || n != 1 {
			t.Fatalf("retired %d leases: %v", n, err)
		}
		return issue
	}
	capped := capIssue("Override after cap")
	out = run(home, 0, "issue", "get", capped.ShortID)
	if !strings.Contains(string(out), "attempt cap reached (1/1)") {
		t.Fatalf("missing cap in issue get: %s", out)
	}
	out = run(home, 7, "--json", "issue", "claim", capped.ShortID, "--invocation-mode", "scheduled")
	if !strings.Contains(string(out), `"code":"attempt_cap_reached"`) {
		t.Fatalf("missing typed cap refusal: %s", out)
	}
	readClaim(run(home, 0, "--json", "issue", "claim", capped.ShortID, "--operator-override", "--reason", "inspect capped issue"))

	resetCandidate := capIssue("Reset after cap")
	resetArgs := []string{"--json", "issue", "operator-reset-attempts", resetCandidate.ShortID,
		"--expected-version", "latest", "--reason", "ready after review", "--operation-id", "reset-from-cli"}
	out = run(home, 0, resetArgs...)
	var reset core.Issue
	if err := json.Unmarshal(out, &reset); err != nil || reset.Status != "open" || reset.DispatchBlock != nil {
		t.Fatalf("reset response=%s err=%v", out, err)
	}
	if replay := run(home, 0, resetArgs...); string(replay) != string(out) {
		t.Fatalf("reset changed on replay: %s", replay)
	}

}

func TestAttemptCapCLIArguments(t *testing.T) {
	t.Setenv("DIBS_OPERATOR_TOKEN", "")
	base := []string{"issue", "operator-reset-attempts", "demo-1"}
	for _, tc := range []struct {
		flags []string
		valid bool
	}{
		{nil, false},
		{[]string{"--reason", "reviewed", "--expected-version", "0"}, false},
		{[]string{"--reason", "reviewed", "--expected-version", "latest"}, true},
		{[]string{"--reason", "reviewed", "--force", "--operation-id", "reset-from-cli"}, true},
	} {
		if err := validateCommandArgs(append(base, tc.flags...)); (err == nil) != tc.valid {
			t.Fatalf("flags=%v err=%v valid=%v", tc.flags, err, tc.valid)
		}
	}
	err := testApp().runIssueOperatorResetAttempts(t.Context(), nil, []string{"demo-1", "--reason", "reviewed"})
	if err == nil || !strings.Contains(err.Error(), "DIBS_OPERATOR_TOKEN is required") {
		t.Fatalf("missing operator token: %v", err)
	}
	if code := mapExitCode(core.ErrAttemptCapReached); code != 7 {
		t.Fatalf("cap exit=%d, want 7", code)
	}
}

func startScratchCLIDaemon(t *testing.T) *sqlite.Store {
	t.Helper()
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	db.SetMaxOpenConns(1)
	if _, err := db.Exec("PRAGMA foreign_keys=ON"); err != nil {
		t.Fatal(err)
	}
	if err := sqlite.Migrate(t.Context(), db, migrations.FS); err != nil {
		t.Fatal(err)
	}
	st := sqlite.NewStore(db)
	cfg := config.Default()
	ctx, cancel := context.WithCancel(t.Context())
	serverDone := make(chan error, 1)
	go func() {
		serverDone <- api.RunDaemon(ctx, slog.New(slog.NewTextHandler(io.Discard, nil)), cfg, st)
	}()
	t.Cleanup(func() {
		cancel()
		if err := <-serverDone; err != nil {
			t.Error(err)
		}
	})
	startup, stop := context.WithTimeout(ctx, 5*time.Second)
	defer stop()
	c := client.New(cfg.SocketPath)
	for {
		if _, err := c.Health(startup); err == nil {
			break
		}
		select {
		case <-startup.Done():
			t.Fatal("scratch daemon did not start")
		case <-time.After(10 * time.Millisecond):
		}
	}
	return st
}
