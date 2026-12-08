package doctor

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/abevz/dibs/internal/core"
)

func TestDoctorReportsV2InRegisteredBareRepoCheckout(t *testing.T) {
	dir := t.TempDir()
	bare := filepath.Join(dir, "registered.git")
	checkout := filepath.Join(dir, "linked checkout")
	for _, cmd := range [][]string{
		{"init", "--bare", "-q", "-b", "main", bare},
		{"--git-dir", bare, "worktree", "add", "--orphan", "-b", "main", checkout},
	} {
		if out, err := exec.Command("git", cmd...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v: %s", cmd, err, out)
		}
	}
	file := filepath.Join(checkout, "AGENTS.md")
	repos := []core.Repository{{CanonicalGitDir: bare}}
	for _, version := range []string{"v:2", "v:3"} {
		content := "<!-- BEGIN DIBS INTEGRATION " + version + " -->\n<!-- END DIBS INTEGRATION -->\n"
		if err := os.WriteFile(file, []byte(content), 0644); err != nil {
			t.Fatal(err)
		}
		results := evaluateIntegrationBlocks(realExec{}, repos)
		if version == "v:2" {
			found := false
			for _, result := range results {
				if strings.Contains(result.Message, file) && strings.Contains(result.Message, "v:2") &&
					result.Status == "WARN" && strings.Contains(result.Hint, "dibs init") {
					found = true
				}
			}
			if !found {
				t.Fatalf("missing v:2 warning for %s: %+v", file, results)
			}
		} else {
			for _, result := range results {
				if strings.Contains(result.Message, file) {
					t.Fatalf("unexpected warning for v:3: %+v", result)
				}
			}
		}
	}
}

func TestDoctorGroupsStaleWorktreesByRepository(t *testing.T) {
	dir := t.TempDir()
	runGit := func(args ...string) {
		t.Helper()
		if out, err := exec.Command("git", args...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
	}
	writeBlock := func(checkout, marker string) string {
		t.Helper()
		file := filepath.Join(checkout, "AGENTS.md")
		if err := os.WriteFile(file, []byte(marker+"\n"), 0600); err != nil {
			t.Fatal(err)
		}
		return file
	}
	createBare := func(name string) (string, string) {
		t.Helper()
		root := filepath.Join(dir, name)
		bare, checkout := filepath.Join(root, "registered.git"), filepath.Join(root, "main")
		if err := os.Mkdir(root, 0700); err != nil {
			t.Fatal(err)
		}
		runGit("init", "--bare", "-q", "-b", "trunk", bare)
		runGit("--git-dir", bare, "worktree", "add", "--orphan", "-b", "trunk", checkout)
		runGit("-C", checkout, "-c", "user.name=Fixture", "-c", "user.email=fixture@example.invalid",
			"commit", "-q", "--allow-empty", "-m", "fixture")
		return bare, checkout
	}

	bare, main := createBare("first")
	primary := writeBlock(main, "<!-- BEGIN DIBS INTEGRATION v:2 -->")
	var others []string
	var cwd string
	for i, branch := range []string{"temp-a", "temp-b", "temp-c"} {
		checkout := filepath.Join(dir, "first", branch)
		runGit("--git-dir", bare, "worktree", "add", "-q", "-b", branch, checkout, "trunk")
		others = append(others, writeBlock(checkout, "<!-- BEGIN DIBS INTEGRATION v:2 -->"))
		if i == 1 {
			cwd = checkout
		}
	}
	otherBare, otherMain := createBare("second")
	second := writeBlock(otherMain, "<!-- BEGIN AF-COORDINATOR INTEGRATION v:1 -->")
	t.Chdir(cwd)

	repos := []core.Repository{
		{CanonicalGitDir: otherBare, LogicalName: "second", DefaultBranch: "trunk"},
		{CanonicalGitDir: bare, LogicalName: "app", DefaultBranch: "trunk"},
	}
	results := evaluateIntegrationBlocks(realExec{}, repos)
	if len(results) != 2 {
		t.Fatalf("wanted one warning per repo, got %+v", results)
	}
	first, secondWarning := results[0], results[1]
	if first.Name != integrationCheck || first.Status != "WARN" ||
		first.Message != primary+" has an older integration block (v:2; current v:3; +3 other stale worktree(s) in app)" ||
		first.Details["repository"] != "app" || first.Details["primary_path"] != primary ||
		first.Details["version"] != "v:2" || first.Details["other_count"] != 3 ||
		!reflect.DeepEqual(first.Details["other_paths"], others) {
		t.Fatalf("first group = %+v", first)
	}
	if secondWarning.Status != "WARN" || secondWarning.Message != second+" has an older integration block (v:1; current v:3)" ||
		secondWarning.Details["repository"] != "second" || secondWarning.Details["other_count"] != 0 {
		t.Fatalf("second group = %+v", secondWarning)
	}

	// If the current path is absent from the returned worktree list, its
	// Git common directory still joins it to the registered repo.
	fallback := evaluateIntegrationBlocks(omittedCheckoutExec{OSExec: realExec{}, path: cwd}, repos)
	if !reflect.DeepEqual(fallback, results) {
		t.Fatalf("current checkout was not recovered via its common directory: %+v", fallback)
	}

	encoded, err := json.Marshal(results)
	if err != nil {
		t.Fatal(err)
	}
	var decoded []struct {
		Name, Status, Message, Hint string
		Details                     struct {
			PrimaryPath string   `json:"primary_path"`
			OtherCount  int      `json:"other_count"`
			OtherPaths  []string `json:"other_paths"`
		}
	}
	if err := json.Unmarshal(encoded, &decoded); err != nil || len(decoded) != 2 || decoded[0].Name != integrationCheck ||
		decoded[0].Status != "WARN" || decoded[0].Message != first.Message || !strings.Contains(decoded[0].Hint, "dibs init") ||
		decoded[0].Details.PrimaryPath != primary || decoded[0].Details.OtherCount != 3 ||
		!reflect.DeepEqual(decoded[0].Details.OtherPaths, others) {
		t.Fatalf("group JSON = %s, error = %v", encoded, err)
	}
}

type omittedCheckoutExec struct {
	OSExec
	path string
}

func (e omittedCheckoutExec) Command(binary string, args ...string) ([]byte, error) {
	out, err := e.OSExec.Command(binary, args...)
	if err != nil || len(args) < 4 || args[2] != "worktree" || args[3] != "list" {
		return out, err
	}
	var records []string
	for record := range strings.SplitSeq(string(out), "\x00\x00") {
		if !strings.HasPrefix(record, "worktree "+e.path+"\x00") {
			records = append(records, record)
		}
	}
	return []byte(strings.Join(records, "\x00\x00")), nil
}

func TestIntegrationPrimaryPrefersDefaultBranchAndThenCheckoutName(t *testing.T) {
	root := t.TempDir()
	group := integrationRepo{repo: core.Repository{LogicalName: "project", DefaultBranch: "trunk"}}
	for _, checkout := range []integrationCheckout{
		{path: filepath.Join(root, "a-task"), branch: "task"},
		{path: filepath.Join(root, "main"), branch: "elsewhere"},
		{path: filepath.Join(root, "z-trunk"), branch: "trunk"},
	} {
		if err := os.Mkdir(checkout.path, 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(checkout.path, "AGENTS.md"), []byte("<!-- BEGIN DIBS INTEGRATION v:2 -->"), 0600); err != nil {
			t.Fatal(err)
		}
		group.checkouts = append(group.checkouts, checkout)
	}
	for i, dir := range []string{"z-trunk", "main", "a-task"} {
		got, ok := staleIntegrationResult(group)
		if !ok || got.Details["primary_path"] != filepath.Join(root, dir, "AGENTS.md") {
			t.Fatalf("primary checkout %d = %+v, want %s", i, got, dir)
		}
		group.checkouts = group.checkouts[:len(group.checkouts)-1]
	}
}
