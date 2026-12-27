package main

import (
	"os"
	"os/exec"
	"strings"
	"testing"
)

func TestHandoffGitContext(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	t.Setenv("HOME", dir)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	t.Setenv("GIT_DIR", "")
	git := func(args ...string) string {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + dir, "GIT_CONFIG_NOSYSTEM=1"}
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("%v: %s %v", args, out, err)
		}
		return strings.TrimSpace(string(out))
	}
	if got := handoffGitContext(t.Context()); got != nil {
		t.Fatalf("outside checkout: %+v", got)
	}
	git("init", "-b", "work")
	git("-c", "user.name=Tester", "-c", "user.email=test@example.com", "commit", "--allow-empty", "-m", "fixture")
	head := git("rev-parse", "--short", "HEAD")
	got := handoffGitContext(t.Context())
	if got == nil || got.Worktree != git("rev-parse", "--show-toplevel") || got.Branch != "work" || got.Head != head || got.Dirty {
		t.Fatalf("clean checkout: %+v", got)
	}
	git("checkout", "--detach")
	if err := os.WriteFile("dirty", []byte("change"), 0600); err != nil {
		t.Fatal(err)
	}
	got = handoffGitContext(t.Context())
	if got == nil || got.Branch != "detached" || got.Head != head || !got.Dirty {
		t.Fatalf("dirty checkout: %+v", got)
	}
}

func TestHandoffAndWaitingArguments(t *testing.T) {
	for _, reason := range []string{"progress", "review", "need_owner", "blocked", "failed", "typo"} {
		err := validateFlagValue("issue handoff", "--reason", reason)
		if (err == nil) == (reason == "typo") {
			t.Errorf("reason %s: %v", reason, err)
		}
	}
	if err := validateCommandArgs([]string{"issue", "waiting", "--project", "demo"}); err != nil {
		t.Fatal(err)
	}
	if err := validateCommandArgs([]string{"issue", "waiting", "--repo", "demo"}); err == nil {
		t.Fatal("unexpected flag accepted")
	}
}
