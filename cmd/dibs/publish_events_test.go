package main

import (
	"strings"
	"testing"

	"github.com/abevz/dibs/internal/core"
	"github.com/abevz/dibs/internal/ghsync"
)

func TestLatestCloseNeverSelectsInternalNotes(t *testing.T) {
	const when = "2026-09-26T16:45:00Z"
	oldClose := core.Event{Sequence: 4, EventType: "issue_closed", Actor: "agent", CreatedAt: "2026-09-25T16:45:00Z", PayloadJSON: `{"resolution":"done"}`}
	closeEvent := core.Event{Sequence: 12, EventType: "issue_closed", Actor: "agent", CreatedAt: when, PayloadJSON: `{"resolution":"cancelled","branch":"fix/one","pr_url":"https://github.com/o/r/pull/2","commit_sha":"abc123"}`}
	precedingNote := core.Event{Sequence: 11, EventType: "note_added", Actor: "agent", CreatedAt: when}
	events := []core.Event{oldClose, precedingNote, closeEvent}
	record, err := latestClose(events)
	if err != nil || record.Event.Sequence != 12 || record.Resolution != "cancelled" || record.Branch != "fix/one" || record.PRURL == "" || record.CommitSHA != "abc123" {
		t.Fatalf("latestClose = %+v, %v", record, err)
	}
	notes := []core.Note{
		{Author: "agent", CreatedAt: when, Body: "earlier same-second note"},
		{Author: "other", CreatedAt: when, Body: "another author"},
		{Author: "agent", CreatedAt: when, Body: "closing note"},
	}
	if got := closingNote(events, notes, closeEvent); got != "" {
		t.Fatalf("closingNote = %q", got)
	}
	withOperatorClose := append(append([]core.Event(nil), events...), core.Event{ID: "operator-close", Sequence: 14, EventType: "issue_operator_closed", CreatedAt: when})
	if _, err := latestClose(withOperatorClose); err == nil || !strings.Contains(err.Error(), "operator-close") {
		t.Fatalf("latestClose accepted older ordinary close after operator-close: %v", err)
	}
}

func TestRenderPublishComment(t *testing.T) {
	record := closeRecord{Resolution: "done", Branch: "fix/login", PRURL: "https://github.com/o/r/pull/3", CommitSHA: "abc123"}
	marker := "<!-- dibs:publish issue=uuid close_event=event-one -->"
	record.PublicSummary = "fixed bug\nverified"
	got := ghsync.RenderPublishComment(record, marker)
	for _, part := range []string{"**dibs:** closed as **done**.", "- PR: https://github.com/o/r/pull/3", "- Commit: `abc123` on `fix/login`", "> fixed bug\n> verified", marker} {
		if !strings.Contains(got, part) {
			t.Fatalf("comment lacks %q: %s", part, got)
		}
	}
	if strings.Contains(got, "lease_host") || strings.Contains(got, "attempt_id") || strings.Contains(got, "session_id") {
		t.Fatalf("internal metadata leaked: %s", got)
	}
	record.PublicSummary = strings.Repeat("é", 2001)
	long := ghsync.RenderPublishComment(record, marker)
	if strings.Count(long, "é") != 1999 {
		t.Fatal("summary was not limited to 2000 runes")
	}
	if !strings.Contains(long, strings.Repeat("é", 1999)+"…") {
		t.Fatal("long summary lacks rune-safe ellipsis")
	}
}
