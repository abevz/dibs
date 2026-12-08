package main

import (
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/abevz/dibs/internal/core"
	"github.com/abevz/dibs/internal/doctor"
)

func TestDoctorDiagnosticsCLI(t *testing.T) {
	bin := t.TempDir()
	if out, err := exec.Command("go", "build", "-buildvcs=false", "-o", bin+string(os.PathSeparator), ".", "../dibs-mcp").CombinedOutput(); err != nil {
		t.Fatalf("build scratch binaries: %v\n%s", err, out)
	}
	home := t.TempDir()
	tools := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_STATE_HOME", filepath.Join(home, "state"))
	t.Setenv("XDG_CACHE_HOME", filepath.Join(home, "cache"))
	t.Setenv("DIBS_SOCKET", filepath.Join(testSocketDir(t), "dibs.sock"))
	t.Setenv("DIBS_DB", filepath.Join(home, "fixture.db"))
	t.Setenv("DIBS_NO_UPDATE_NOTIFIER", "1")
	t.Setenv("DIBS_OPERATOR_TOKEN", "")
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	for name, script := range map[string]string{
		"gh":        "#!/bin/sh\nexit 1\n",
		"systemctl": "#!/bin/sh\nexit 1\n",
		"launchctl": "#!/bin/sh\nexit 1\n",
		"dibs-mcp":  "#!/bin/sh\nprintf 'dibs-mcp v9.9.9 (unknown)\\n'\n",
	} {
		if err := os.WriteFile(filepath.Join(tools, name), []byte(script), 0755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", tools+string(os.PathListSeparator)+os.Getenv("PATH"))

	mcp := filepath.Join(bin, "dibs-mcp")
	for _, flag := range []string{"--version", "version"} {
		cmd := exec.Command(mcp, flag)
		cmd.Env = append(os.Environ(), "DIBS_SOCKET="+filepath.Join(home, "absent.sock"))
		out, err := cmd.CombinedOutput()
		if err != nil || string(out) != "dibs-mcp dev (unknown)\n" {
			t.Fatalf("dibs-mcp %s = %q, %v", flag, out, err)
		}
	}
	st := startScratchCLIDaemon(t)
	ctx := t.Context()
	if _, err := st.CreateProject(ctx, "audit", "Doctor fixture", ""); err != nil {
		t.Fatal(err)
	}

	root := t.TempDir()
	main, detached := filepath.Join(root, "main"), filepath.Join(root, "linked")
	git := func(args ...string) {
		t.Helper()
		if out, err := exec.Command("git", args...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	git("init", "-q", "-b", "main", main)
	git("-C", main, "-c", "user.name=Fixture", "-c", "user.email=fixture@example.invalid",
		"commit", "-q", "--allow-empty", "-m", "fixture")
	git("-C", main, "worktree", "add", "--detach", "-q", detached)
	for _, checkout := range []string{main, detached} {
		if err := os.WriteFile(filepath.Join(checkout, "AGENTS.md"), []byte("<!-- BEGIN DIBS INTEGRATION v:2 -->\n"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	repo, _, err := st.CreateRepo(ctx, "audit", core.CreateRepoRequest{
		Project: "audit", LogicalName: "app", CanonicalGitDir: filepath.Join(main, ".git"), DefaultBranch: "main",
	})
	if err != nil {
		t.Fatal(err)
	}
	missing := filepath.Join(root, "missing")
	for _, req := range []core.CreateWorktreeRequest{
		{Repo: repo.ID, AbsolutePath: main, Branch: "main", IsMain: true},
		{Repo: repo.ID, AbsolutePath: missing, Branch: "missing"},
	} {
		if _, _, err := st.UpsertWorktree(ctx, repo.ID, req); err != nil {
			t.Fatal(err)
		}
	}
	issue, err := st.CreateIssue(ctx, "audit", core.CreateIssueRequest{ScopeKind: "project", Title: "Stranded", Actor: "fixture"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.UpdateIssue(ctx, issue.ID, core.UpdateIssueRequest{ExpectedVersion: issue.Version, Status: "in_progress", Actor: "fixture"}); err != nil {
		t.Fatal(err)
	}

	run := func(args ...string) []byte {
		t.Helper()
		cmd := exec.CommandContext(ctx, filepath.Join(bin, "dibs"), args...)
		cmd.Dir = detached
		out, err := cmd.CombinedOutput()
		var status *exec.ExitError
		if !errors.As(err, &status) || status.ExitCode() != 1 {
			t.Fatalf("doctor with fixture warnings returned %v: %s", err, out)
		}
		return out
	}
	txt := string(run("doctor"))
	for _, want := range []string{"MCP binary", "dibs-mcp dev (unknown) at " + mcp,
		"Registered worktrees", missing, "dibs worktree prune --repo app",
		"Stale leases", "1 stale in_progress issue(s) with no active lease: " + issue.ShortID,
		"Integration block", filepath.Join(main, "AGENTS.md"), "+1 other stale worktree(s) in app"} {
		if !strings.Contains(txt, want) {
			t.Fatalf("doctor text missing %q:\n%s", want, txt)
		}
	}
	if strings.Count(txt, "Integration block") != 1 {
		t.Fatalf("doctor text duplicated repo warning:\n%s", txt)
	}

	raw := run("doctor", "--json")
	var results []doctor.Result
	if err := json.Unmarshal(raw, &results); err != nil {
		t.Fatalf("doctor JSON = %s, %v", raw, err)
	}
	checks := map[string]doctor.Result{}
	for _, result := range results {
		if result.Name == "Integration block" && checks[result.Name].Name != "" {
			t.Fatalf("duplicate integration warning: %s", raw)
		}
		checks[result.Name] = result
	}
	blocks := checks["Integration block"]
	if blocks.Status != "WARN" || blocks.Details["primary_path"] != filepath.Join(main, "AGENTS.md") ||
		blocks.Details["other_count"] != float64(1) ||
		checks["MCP binary"].Status != "ok" || checks["Registered worktrees"].Status != "WARN" ||
		checks["Stale leases"].Status != "WARN" {
		t.Fatalf("unexpected JSON results: %s", raw)
	}
}
