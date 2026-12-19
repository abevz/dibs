package main

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/abevz/dibs/internal/core"
)

func TestDiscussionCLIArguments(t *testing.T) {
	for _, tc := range []struct {
		args string
		want string
	}{
		{"create --title question --agents alpha,beta", "exactly one"},
		{"create --title question --agents alpha,beta --brief - --brief-text text", "exactly one"},
		{"create --title question --agents alpha,beta --brief - --rounds 4", "--rounds"},
		{"create --title question --agents alpha,beta --brief - --max-note-bytes 255", "--max-note-bytes"},
		{"create --title question --agents alpha,beta --brief - --max-note-bytes 32769", "--max-note-bytes"},
		{"create --title question --agents alpha,beta --brief - --rounds 3", ""},
		{"post demo-1 --round 1", "exactly one"},
		{"post demo-1 --round 1 --body text --body-file -", "exactly one"},
		{"post demo-1 --round 0 --body text", "--round"},
		{"read demo-1 --round 4", "--round"},
		{"read demo-1 --round all", ""},
		{"read demo-1 --round synthesis", ""},
		{"advance demo-1 --round 1", "--reason"},
		{"synthesize demo-1 --no-close --body-file -", ""},
		{"close demo-1 --resolution cancelled", "--reason"},
	} {
		t.Run(tc.args, func(t *testing.T) {
			err := validateCommandArgs(append([]string{"discussion"}, strings.Fields(tc.args)...))
			if tc.want == "" && err != nil || tc.want != "" && (err == nil || !strings.Contains(err.Error(), tc.want)) {
				t.Fatalf("want %q, got %v", tc.want, err)
			}
		})
	}
	help, ok := groupHelp([]string{"discussion", "--help"})
	if !ok {
		t.Fatal("discussion group help is absent")
	}
	for _, name := range []string{"create", "status", "post", "read", "advance", "synthesize", "close"} {
		if !strings.Contains(help, name) {
			t.Errorf("missing help for %s", name)
		}
	}
}

func TestDiscussionCLIWithScratchDaemon(t *testing.T) {
	bin := buildAfctlForRunTest(t)
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, "config"))
	t.Setenv("XDG_STATE_HOME", filepath.Join(home, "state"))
	t.Setenv("DIBS_DB", filepath.Join(home, "scratch.db"))
	t.Setenv("DIBS_SOCKET", filepath.Join(testSocketDir(t), "discussion.sock"))
	t.Setenv("DIBS_ACTOR", "alpha")
	t.Setenv("DIBS_OPERATOR_TOKEN", "test-discussion-operator")
	t.Setenv("DIBS_NO_UPDATE_NOTIFIER", "1")
	t.Setenv("DIBS_INTERNAL_AUTOSTART", "")
	t.Setenv("DIBS_UNTRUSTED_DELIMITERS", "never")
	st := startScratchCLIDaemon(t)
	ctx := t.Context()
	if _, err := st.CreateProject(ctx, "demo", "Demo", ""); err != nil {
		t.Fatal(err)
	}
	checkout := t.TempDir()
	for _, name := range []string{"GIT_DIR", "GIT_WORK_TREE", "GIT_COMMON_DIR"} {
		t.Setenv(name, "")
		if err := os.Unsetenv(name); err != nil {
			t.Fatal(err)
		}
	}
	if out, err := exec.CommandContext(ctx, "git", "init", "-q", checkout).CombinedOutput(); err != nil {
		t.Fatalf("git init: %v: %s", err, out)
	}
	if _, _, err := st.CreateRepo(ctx, "demo", core.CreateRepoRequest{
		Project: "demo", LogicalName: "discussion-repo", CanonicalGitDir: filepath.Join(checkout, ".git"),
	}); err != nil {
		t.Fatal(err)
	}

	run := func(operator bool, stdin string, wantError string, args ...string) string {
		t.Helper()
		commandCtx, done := context.WithTimeout(ctx, 10*time.Second)
		defer done()
		cmd := exec.CommandContext(commandCtx, bin, args...)
		cmd.Dir = checkout
		cmd.Stdin = strings.NewReader(stdin)
		if !operator {
			cmd.Env = append(os.Environ(), "DIBS_OPERATOR_TOKEN=")
		}
		out, err := cmd.CombinedOutput()
		if wantError == "" && err != nil || wantError != "" && (err == nil || !strings.Contains(string(out), wantError)) {
			t.Fatalf("dibs %v returned %v: %s", args[:2], err, out)
		}
		return string(out)
	}
	require := func(out string, parts ...string) {
		t.Helper()
		for _, part := range parts {
			if !strings.Contains(out, part) {
				t.Fatalf("missing %q in %s", part, out)
			}
		}
	}
	const brief = "Brief " + untrustedFixture
	const peer = "blind-position-secret " + untrustedFixture
	const synthesis = "Synthesis " + untrustedFixture
	create := func(moderator, rounds string) string {
		t.Helper()
		raw := run(false, brief, "", "--json", "discussion", "create", "--title", untrustedFixture,
			"--brief", "-", "--agents", "alpha,beta", "--moderator", moderator, "--rounds", rounds,
			"--max-note-bytes", "256", "--tag", "test/discussion")
		var d core.Discussion
		if err := json.Unmarshal([]byte(raw), &d); err != nil || d.Issue.Description != brief ||
			d.Issue.IssueType != "discussion" || d.Issue.ShortID == "" || d.Issue.Title != untrustedFixture {
			t.Fatalf("create result: %+v, %v", d, err)
		}
		return d.Issue.ShortID
	}

	id := create("alpha", "2")
	first := []string{"--json", "discussion", "post", id, "--round", "1", "--body-file", "-", "--operation-id", "discussion-post-replay"}
	raw := run(false, peer, "", first...)
	if replay := run(false, peer, "", first...); raw != replay {
		t.Fatal("post replay changed output")
	}
	blind := run(false, "", "", "--json", "discussion", "read", id, "--round", "1", "--as", "beta")
	require(blind, `"blind":true`, `"notes":[]`, `"your_submitted":false`)
	for _, field := range []string{"alpha", "beta", "byte_len", "by_participant"} {
		if strings.Contains(blind, field) {
			t.Fatalf("blind read disclosed %q: %s", field, blind)
		}
	}
	blindStatus := run(false, "", "", "discussion", "status", id)
	require(readCLIDataBlock(t, blindStatus).body, "Round 1 is blind", "Budget")
	operatorStatus := run(true, "", "", "--json", "discussion", "status", id)
	require(operatorStatus, `"submitted_participants":["alpha"]`)
	operatorRound := run(true, "", "", "--json", "discussion", "read", id, "--round", "1")
	require(operatorRound, `"notes":[]`)
	for _, args := range [][]string{
		{"--json", "issue", "get", id, "--full"},
		{"--json", "issue", "list", "--project", "demo", "--type", "discussion"},
		{"--json", "stats", "--project", "demo"},
		{"--json", "watch", "--project", "demo", "--once"},
		{"issue", "get", id, "--full"},
		{"watch", "--project", "demo", "--once"},
	} {
		out := run(false, "", "", args...)
		if strings.Contains(out, "blind-position-secret") || strings.Contains(out, `"byte_len":`) {
			t.Fatalf("%v disclosed blind note metadata: %s", args, out)
		}
		if args[1] == "watch" || args[0] == "watch" {
			require(out, "blind_participant")
		}
	}
	tooLong := run(false, strings.Repeat("secret-oversize-", 20), "limit is 256", "discussion", "post", id,
		"--round", "1", "--as", "beta", "--body-file", "-")
	if strings.Contains(tooLong, "secret-oversize") {
		t.Fatal("size error echoed the note")
	}
	reveal := run(false, "", "", "--json", "discussion", "post", id, "--round", "1", "--as", "beta", "--body", "second position")
	require(reveal, `"revealed":true`, `"current_round":2`)
	text := run(false, "", "", "discussion", "read", id)
	block := readCLIDataBlock(t, text)
	require(block.before, discussionPeerNotice)
	if strings.Contains(block.body, discussionPeerNotice) {
		t.Fatal("peer notice was placed inside the data block")
	}
	require(block.body, "Brief fixture &lt;", "blind-position-secret fixture &lt;", "second position",
		"Cumulative input", "Cumulative output", "Est. tokens")
	raw = run(false, "", "", "--json", "discussion", "read", id, "--round", "1")
	var round core.DiscussionRound
	if err := json.Unmarshal([]byte(raw), &round); err != nil || len(round.Notes) != 2 {
		t.Fatalf("invalid round JSON: %s (%v)", raw, err)
	}
	positions := make(map[string]string)
	for _, note := range round.Notes {
		positions[note.Author] = note.Body
	}
	if positions["alpha"] != peer || positions["beta"] != "second position" {
		t.Fatalf("raw JSON did not preserve the position: %s", raw)
	}
	// The production formatter keeps human terminal output readable even
	// when redirected output from the same render path must be delimited.
	if got := formatCLIRead(renderDiscussion(core.Discussion{Issue: core.Issue{Title: untrustedFixture}}), true, func() bool { return false }); !strings.Contains(got, untrustedFixture) || strings.Contains(got, "&lt;") {
		t.Fatalf("TTY transformed the title: %s", got)
	}
	for _, author := range []string{"alpha", "beta"} {
		run(false, "", "", "discussion", "post", id, "--round", "2", "--as", author, "--body", author+" critique")
	}
	text = run(false, synthesis, "", "discussion", "synthesize", id, "--body-file", "-")
	require(readCLIDataBlock(t, text).body, "done", "closed", "Synthesis fixture &lt;", "Total written")
	require(run(false, "", "", "--json", "discussion", "read", id, "--round", "synthesis"), "<Dibs_Untrusted_Data>")

	id = create("owner", "1")
	run(false, "", "moderator or operator", "discussion", "advance", id, "--round", "1", "--as", "owner", "--reason", "deadline")
	run(true, "", "", "discussion", "advance", id, "--round", "1", "--reason", "deadline")
	path := filepath.Join(home, "synthesis.md")
	if err := os.WriteFile(path, []byte("owner synthesis"), 0o600); err != nil {
		t.Fatal(err)
	}
	require(run(true, "", "", "--json", "discussion", "synthesize", id, "--body-file", path, "--no-close"), `"phase":"synthesis"`)
	require(run(true, "", "", "--json", "discussion", "close", id, "--resolution", "done"), `"status":"done"`)

	id = create("owner", "1")
	run(false, "", "operator authentication", "discussion", "close", id, "--resolution", "cancelled", "--reason", "abandon")
	require(run(true, "", "", "--json", "discussion", "close", id, "--resolution", "cancelled", "--reason", "abandon"),
		`"status":"cancelled"`, `"revealed":false`)
}
