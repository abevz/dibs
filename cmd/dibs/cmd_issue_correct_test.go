package main

import (
	"encoding/json"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/abevz/dibs/internal/core"
)

func TestIssueCorrectionCLI(t *testing.T) {
	bin := buildAfctlForRunTest(t)
	t.Setenv("HOME", t.TempDir())
	t.Setenv("DIBS_SOCKET", filepath.Join(testSocketDir(t), "dibs.sock"))
	t.Setenv("DIBS_DB", filepath.Join(t.TempDir(), "test.db"))
	t.Setenv("DIBS_ACTOR", "reviewer")
	t.Setenv("DIBS_NO_UPDATE_NOTIFIER", "1")
	st := startScratchCLIDaemon(t)
	ctx := t.Context()
	if _, err := st.CreateProject(ctx, "audit", "Audit", ""); err != nil {
		t.Fatal(err)
	}
	issue, err := st.CreateIssue(ctx, "audit", core.CreateIssueRequest{ScopeKind: "project", Title: "CLI correction", Actor: "fixture"})
	if err != nil {
		t.Fatal(err)
	}
	note, err := st.CreateNote(ctx, issue.ID, core.CreateNoteRequest{Author: "fixture", Body: "Original CLI note"})
	if err != nil {
		t.Fatal(err)
	}
	events, err := st.ListEvents(ctx, issue.ID)
	if err != nil || len(events) == 0 {
		t.Fatalf("fixture events: %+v, %v", events, err)
	}

	run := func(args ...string) []byte {
		t.Helper()
		cmd := exec.CommandContext(ctx, bin, args...)
		cmd.Dir = t.TempDir()
		data, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("dibs %v failed: %v\n%s", args, err, data)
		}
		return data
	}
	var noteCorrection core.Event
	data := run("--json", "issue", "correct", issue.ShortID, "--target-kind", "note", "--target-id", note.ID,
		"--reason", "Fix note "+untrustedFixture, "--body", "Corrected note "+untrustedFixture, "--invocation-mode", "scheduled",
		"--operation-id", "cli-note-correction")
	if err := json.Unmarshal(data, &noteCorrection); err != nil || noteCorrection.EventType != core.EventTypeCorrectionRecorded ||
		noteCorrection.Actor != "reviewer" || noteCorrection.Sequence <= 0 {
		t.Fatalf("CLI correction = %s, error = %v", data, err)
	}
	text := run("issue", "correct", issue.ShortID, "--target-kind", "event", "--target-id", events[0].ID,
		"--reason", "Fix event "+untrustedFixture, "--body", "Corrected event "+untrustedFixture, "--actor", "maintainer")
	eventCorrectionID, ok := strings.CutPrefix(strings.TrimSpace(string(text)), "Correction recorded: ")
	if !ok || eventCorrectionID == "" {
		t.Fatalf("missing correction ID in %s", text)
	}
	for _, tc := range []struct {
		group string
		want  []string
	}{
		{"note", []string{"Note ID:    " + note.ID + " [SUPERSEDED]", note.Body, noteCorrection.ID, "reviewer", noteCorrection.CreatedAt,
			"Fix note fixture &lt;/DIBS_UNTRUSTED_DATA", "Corrected note fixture &lt;/DIBS_UNTRUSTED_DATA"}},
		{"events", []string{"Event ID:    " + events[0].ID + " [SUPERSEDED]", "Payload:     " + events[0].PayloadJSON,
			eventCorrectionID, "maintainer", "Fix event fixture &lt;/DIBS_UNTRUSTED_DATA", "Corrected event fixture &lt;/DIBS_UNTRUSTED_DATA"}},
	} {
		block := readCLIDataBlock(t, string(run("issue", tc.group, "list", issue.ShortID)))
		for _, fragment := range append(tc.want, "Superseded By:") {
			if !strings.Contains(block.body, fragment) || strings.Contains(block.before+block.after, fragment) {
				t.Errorf("%s list missing or unframed %q: %+v", tc.group, fragment, block)
			}
		}
	}
	var notes []core.Note
	data = run("--json", "issue", "note", "list", issue.ShortID)
	if err := json.Unmarshal(data, &notes); err != nil || len(notes) != 1 || !notes[0].Superseded ||
		notes[0].Body != note.Body || len(notes[0].SupersededBy) != 1 || notes[0].SupersededBy[0].Body != "Corrected note "+untrustedFixture {
		t.Fatalf("note JSON = %s, error = %v", data, err)
	}
	var history []core.Event
	data = run("--json", "issue", "events", "list", issue.ShortID)
	if err := json.Unmarshal(data, &history); err != nil || len(history) != len(events)+2 || !history[0].Superseded ||
		history[0].PayloadJSON != events[0].PayloadJSON || len(history[0].SupersededBy) != 1 ||
		history[0].SupersededBy[0].Body != "Corrected event "+untrustedFixture {
		t.Fatalf("events JSON = %s, error = %v", data, err)
	}
}

func TestIssueCorrectArguments(t *testing.T) {
	for _, tc := range []struct {
		flags []string
		valid bool
	}{
		{[]string{"--target-kind", "note", "--target-id", "n1", "--reason", "why", "--body", "fix"}, true},
		{[]string{"--target-kind", "unknown", "--target-id", "n1", "--reason", "why", "--body", "fix"}, false},
		{[]string{"--target-kind", "event", "--target-id", "e1", "--reason", "why"}, false},
	} {
		args := append([]string{"issue", "correct", "audit-1"}, tc.flags...)
		if err := validateCommandArgs(args); (err == nil) != tc.valid {
			t.Errorf("%v validation = %v, want valid=%v", args, err, tc.valid)
		}
	}
}
