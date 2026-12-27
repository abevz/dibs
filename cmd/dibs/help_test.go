package main

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestRootAndGroupHelpWithoutDaemon(t *testing.T) {
	bin := filepath.Join(t.TempDir(), "dibs")
	if output, err := exec.Command("go", "build", "-o", bin, ".").CombinedOutput(); err != nil {
		t.Fatalf("build: %v\n%s", err, output)
	}
	for _, tt := range []struct {
		args []string
		want []string
	}{
		{nil, []string{"Usage: dibs", "project"}},
		{[]string{"--help"}, []string{"Usage: dibs", "Manage issues.", "Add, remove, or list issue tags."}},
		{[]string{"-help"}, []string{"Usage: dibs"}},
		{[]string{"project"}, []string{"Usage: dibs project <subcommand>", "add", "list"}},
		{[]string{"project", "--help"}, []string{"Usage: dibs project <subcommand>", "add", "list"}},
		{[]string{"project", "-help"}, []string{"Usage: dibs project <subcommand>"}},
		{[]string{"project", "add", "-help"}, []string{"Usage: dibs project add", "Create a project with a key and display name."}},
		{[]string{"issue", "--help"}, []string{"Usage: dibs issue <subcommand>", "claim                Acquire a lease", "dependency           Manage dependencies", "operator-release     Clear a stuck lease"}},
		{[]string{"issue", "dependency", "--help"}, []string{"Usage: dibs issue dependency <subcommand>", "Add a dependency or relation", "Remove a dependency or relation"}},
		{[]string{"issue", "correct", "--help"}, []string{"Usage: dibs issue correct", "--target-kind", "--target-id", "Corrected audit text."}},
		{[]string{"hooks", "activity", "--help"}, []string{"Usage: dibs hooks activity <subcommand>", "Show quiescence", "Record a running"}},
		{[]string{"hooks", "activity", "start", "--help"}, []string{"Usage: dibs hooks activity start", "--kind", "background_command|subagent", "--id"}},
		{[]string{"issue", "note", "--help"}, []string{"Usage: dibs issue note <subcommand>", "Add a note", "List notes"}},
		{[]string{"dependency", "--help"}, []string{"Usage: dibs dependency <subcommand>", "Add a dependency or relation"}},
		{[]string{"dependency", "add", "--help"}, []string{"Usage: dibs issue dependency add", "Add a dependency or relation"}},
		{[]string{"ls", "--help"}, []string{"Usage: dibs issue list", "List issues with optional filters."}},
		{[]string{"show", "--help"}, []string{"Usage: dibs issue get", "Show one issue by ID or short ID."}},
	} {
		cmd := exec.Command(bin, tt.args...)
		cmd.Env = append(os.Environ(), "DIBS_SOCKET="+filepath.Join(t.TempDir(), "absent.sock"))
		var stdout, stderr bytes.Buffer
		cmd.Stdout, cmd.Stderr = &stdout, &stderr
		if err := cmd.Run(); err != nil || stderr.Len() != 0 {
			t.Fatalf("dibs %v: err=%v, stderr=%q", tt.args, err, stderr.String())
		}
		for _, want := range tt.want {
			if !strings.Contains(stdout.String(), want) {
				t.Errorf("dibs %v: missing %q in %q", tt.args, want, stdout.String())
			}
		}
	}
	for key, spec := range catalog {
		if spec.run == nil {
			continue
		}
		args := append(strings.Fields(key), "--help")
		cmd := exec.Command(bin, args...)
		cmd.Env = append(os.Environ(), "DIBS_SOCKET="+filepath.Join(t.TempDir(), "absent.sock"))
		output, err := cmd.CombinedOutput()
		if err != nil || !strings.Contains(string(output), catalog[key].description) ||
			!strings.Contains(string(output), "Usage: dibs ") {
			t.Errorf("dibs %v: err=%v, unexpected local help %q", args, err, output)
		}
	}
	cmd := exec.Command(bin, "projects", "-help")
	cmd.Env = append(os.Environ(), "DIBS_SOCKET="+filepath.Join(t.TempDir(), "absent.sock"))
	output, err := cmd.CombinedOutput()
	if err == nil || !strings.Contains(string(output), "Did you mean: dibs project --help?") {
		t.Fatalf("projects typo: err=%v, output=%q", err, output)
	}
	for _, tt := range []struct {
		args []string
		hint string
	}{
		{[]string{"project", "--h"}, "Use: dibs project --help"},
		{[]string{"project", "create"}, "Use: dibs project --help"},
		{[]string{"project", "add", "--h"}, "Use: dibs project add --help"},
		{[]string{"--h"}, "Use: dibs --help"},
	} {
		cmd := exec.Command(bin, tt.args...)
		cmd.Env = append(os.Environ(), "DIBS_SOCKET="+filepath.Join(t.TempDir(), "absent.sock"))
		output, err := cmd.CombinedOutput()
		if err == nil || !strings.Contains(string(output), tt.hint) {
			t.Errorf("dibs %v: err=%v, missing %q in %q", tt.args, err, tt.hint, output)
		}
		if len(tt.args) > 0 && tt.args[len(tt.args)-1] == "--h" &&
			!strings.Contains(string(output), "unknown flag: --h") {
			t.Errorf("dibs %v: expected unknown flag, got %q", tt.args, output)
		}
	}
}

func TestCommandCatalogCoversRootGroupAndLeafHelp(t *testing.T) {
	root := rootHelp()
	for key, spec := range catalog {
		if spec.run == nil {
			continue
		}
		description := catalog[key].description
		if description == "" || !strings.Contains(root, description) {
			t.Errorf("root help lacks description for %q: %q", key, description)
		}
		leaf, ok := leafHelp(strings.Fields(key))
		if !ok || !strings.Contains(leaf, description) {
			t.Errorf("leaf help lacks description for %q: %q", key, leaf)
		}
		parts := strings.Fields(key)
		for end := 1; end < len(parts); end++ {
			groupPath := strings.Join(parts[:end], " ")
			childPath := strings.Join(parts[:end+1], " ")
			childDescription := catalog[childPath].description
			group, ok := groupHelp(parts[:end])
			if !ok || childDescription == "" || !strings.Contains(group, childDescription) {
				t.Errorf("group %q lacks description for %q: %q", groupPath, childPath, group)
			}
		}
	}
	for _, alias := range []string{"dependency", "ls", "show"} {
		if catalog[alias].description == "" || !strings.Contains(root, catalog[alias].description) {
			t.Errorf("root help lacks alias %q", alias)
		}
	}
	alias, ok := groupHelp([]string{"dependency"})
	if !ok || !strings.Contains(alias, catalog["issue dependency add"].description) ||
		!strings.Contains(alias, catalog["issue dependency remove"].description) {
		t.Errorf("dependency alias help is incomplete: %q", alias)
	}
}

func TestOperatorHelpNamesTokenSource(t *testing.T) {
	root := rootHelp()
	for _, command := range []string{"cancel", "operator-close", "operator-reopen", "operator-release", "operator-reset-attempts"} {
		key := "issue " + command
		help, ok := leafHelp([]string{"issue", command})
		if !ok || !strings.Contains(help, "Authorization: set DIBS_OPERATOR_TOKEN in the environment.") {
			t.Errorf("%s leaf help omits operator token source: %q", key, help)
		}
		if !strings.Contains(root, catalog[key].description) || !strings.Contains(catalog[key].description, "DIBS_OPERATOR_TOKEN") {
			t.Errorf("%s root help omits operator token source", key)
		}
	}
	release, _ := leafHelp([]string{"issue", "operator-release"})
	if !strings.Contains(release, "return the issue to open") {
		t.Errorf("operator-release help omits its status transition: %q", release)
	}
}

func TestEveryCLILeafHasLocalHelp(t *testing.T) {
	for key, route := range catalog {
		if route.group || route.alias != "" {
			continue
		}
		args := strings.Fields(key)
		help, ok := leafHelp(args)
		if !ok || !strings.HasPrefix(help, "Usage: dibs "+key) || !strings.Contains(help, "\n\n"+route.description+"\n") {
			t.Errorf("%s has no leaf help: %q", key, help)
		}
		seen := make(map[string]bool)
		for _, flag := range route.flags {
			if seen[flag.name] || !strings.HasPrefix(flag.name, "--") || flag.description == "" {
				t.Errorf("%s has invalid flag metadata: %+v", key, flag)
			}
			seen[flag.name] = true
			if flag.name == "--lease-token" {
				if strings.Contains(help, "--lease-token") {
					t.Errorf("%s suggests a token in argv", key)
				}
				continue
			}
			label := flag.name
			if flag.value != "" {
				label += " <" + flag.value + ">"
			}
			if !strings.Contains(help, label) {
				t.Errorf("%s help omits %s", key, label)
			}
			if flag.required && flag.name != "--lease-generation" && !strings.Contains(help, "Required. "+flag.description) {
				t.Errorf("%s does not mark %s required", key, flag.name)
			}
		}
		if strings.Contains(help, "<value>") || strings.Contains(help, "Required: none") {
			t.Errorf("%s has generic help: %q", key, help)
		}
	}
}

func TestCatalogDispatch(t *testing.T) {
	for key, spec := range catalog {
		args := strings.Fields(key)
		m := matchCommand(args)
		target := key
		if spec.alias != "" {
			target = spec.alias
		}
		if spec.description == "" || m.key != target || len(m.rest) != 0 {
			t.Errorf("%q resolved to %q with remaining args %v", key, m.key, m.rest)
		}
		if spec.alias != "" && (spec.run != nil || spec.group) {
			t.Errorf("alias %q shadows its target", key)
		}
		if m.group {
			if m.run != nil || len(immediateSubcommands(key)) == 0 {
				t.Errorf("invalid group %q", key)
			}
			continue
		}
		if m.run == nil || m.policy < noProbe || m.policy > ensureDaemon {
			t.Errorf("missing dispatch or daemon policy for %q", key)
		}
		for _, h := range []string{"-help", "--help", "-h"} {
			var out, stderr strings.Builder
			app := testApp()
			app.stdout, app.stderr = &out, &stderr
			if code := app.run(append(args, h)); code != 0 || stderr.Len() != 0 || !strings.Contains(out.String(), m.description) {
				t.Errorf("%s %s: exit=%d, stdout=%q stderr=%q", key, h, code, out.String(), stderr.String())
			}
		}
	}
}

func TestProjectAddHelpExplainsFields(t *testing.T) {
	help, ok := leafHelp([]string{"project", "add"})
	if !ok {
		t.Fatal("project add help missing")
	}
	for _, want := range []string{
		"--key <project-key>", "lowercase project slug", "prefixes issue IDs",
		"--name <display-name>", "Human-readable project name",
		`dibs project add --key myapp --name "My App"`,
	} {
		if !strings.Contains(help, want) {
			t.Errorf("project add help missing %q: %s", want, help)
		}
	}
}

func TestLifecycleHelpUsesTokenEnvironment(t *testing.T) {
	for _, command := range []string{"heartbeat", "release", "handoff", "close"} {
		help, ok := leafHelp([]string{"issue", command})
		if !ok || !strings.Contains(help, "DIBS_LEASE_TOKEN_FILE") || !strings.Contains(help, "never put a token in argv") {
			t.Errorf("%s help omits safe token source: %q", command, help)
		}
		if strings.Contains(help, "--lease-token <value>") {
			t.Errorf("%s help suggests token argv", command)
		}
	}
	help, _ := leafHelp([]string{"issue", "claim"})
	if !strings.Contains(help, "actor via --holder") {
		t.Errorf("claim help omits conditional actor requirement: %q", help)
	}
}

func TestIssueRunChildHelpIsNotCLIHelp(t *testing.T) {
	if testApp().printLocalHelp([]string{"issue", "run", "afc-145", "--", "go", "test", "--help"}) {
		t.Fatal("child --help belongs to the child process")
	}
	if testApp().printLocalHelp([]string{"issue", "run", "afc-145", "--", "go", "test", "-help"}) {
		t.Fatal("child -help belongs to the child process")
	}
	if testApp().printLocalHelp([]string{"issue", "run", "afc-145", "--", "go", "test", "--h"}) {
		t.Fatal("child --h belongs to the child process")
	}
}

func TestIssueRunChildHelpReachesHandlerValidation(t *testing.T) {
	for _, childFlag := range []string{"--help", "-help"} {
		err := testApp().runIssueRun(context.Background(), nil, []string{
			"afc-1", "--close-resolution", "invalid", "--", "child", childFlag,
		})
		if err == nil || !strings.Contains(err.Error(), "--close-resolution must be done or cancelled") {
			t.Errorf("child %s: expected handler validation, got %v", childFlag, err)
		}
	}
}

func TestLeafHelpShowsAlternativeRequiredTargets(t *testing.T) {
	for _, args := range [][]string{
		{"issue", "link"}, {"issue", "unlink"},
		{"issue", "dependency", "add"}, {"issue", "dependency", "remove"},
	} {
		help, ok := leafHelp(args)
		if !ok || !strings.Contains(help, "one of") {
			t.Errorf("%q misses required target alternative: %q", args, help)
		}
	}
}

func TestPaginationBoundsFailBeforeDaemon(t *testing.T) {
	for _, args := range [][]string{
		{"issue", "list", "--limit", "1001"},
		{"issue", "list", "--offset", "1000001"},
	} {
		if err := validateCommandArgs(args); err == nil {
			t.Errorf("accepted out-of-range page: %q", args)
		}
	}
}

func TestCatalogRequiresSeparatePathComponents(t *testing.T) {
	for _, args := range [][]string{{"daemon stop"}, {"issue", "tag add", "demo-1", "--tag", "test/tag"}} {
		if err := validateCommandArgs(args); err == nil {
			t.Errorf("unexpected dispatch for %q", args)
		}
	}
}
