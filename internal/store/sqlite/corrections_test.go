package sqlite

import (
	"database/sql"
	"encoding/json"
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/abevz/dibs/internal/core"
	"github.com/abevz/dibs/migrations"
)

func newCorrectionStore(t *testing.T) (*Store, *sql.DB) {
	t.Helper()
	db, err := sql.Open("sqlite", "file::memory:?_pragma=foreign_keys(ON)")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	db.SetMaxOpenConns(1)
	if err := Migrate(t.Context(), db, migrations.FS); err != nil {
		t.Fatal(err)
	}
	st := NewStore(db)
	if _, err := st.CreateProject(t.Context(), "test", "Corrections", ""); err != nil {
		t.Fatal(err)
	}
	return st, db
}

func newCorrectionIssue(t *testing.T, st *Store) core.Issue {
	t.Helper()
	issue, err := st.CreateIssue(t.Context(), "test", core.CreateIssueRequest{
		ScopeKind: "project", Title: "Correction fixture", Actor: "fixture",
	})
	if err != nil {
		t.Fatal(err)
	}
	return issue
}

func TestRecordNoteCorrectionAcrossIssueStatuses(t *testing.T) {
	t.Setenv("DIBS_MAX_AUTO_ATTEMPTS", "3")
	for _, status := range []string{"open", "in_progress", "blocked", "done", "cancelled"} {
		t.Run(status, func(t *testing.T) {
			ctx := t.Context()
			st, db := newCorrectionStore(t)
			issue := newCorrectionIssue(t, st)
			note, err := st.CreateNote(ctx, issue.ID, core.CreateNoteRequest{Author: "original", Body: "Original note.\nKeep this."})
			if err != nil {
				t.Fatal(err)
			}
			switch status {
			case "in_progress":
				if _, err := st.ClaimIssue(ctx, issue.ID, "fixture", 600); err != nil {
					t.Fatal(err)
				}
			case "blocked":
				if _, err := st.UpdateIssue(ctx, issue.ID, core.UpdateIssueRequest{Status: status, ExpectedVersion: issue.Version, Actor: "fixture"}); err != nil {
					t.Fatal(err)
				}
			case "done", "cancelled":
				if _, err := st.OperatorCloseIssue(ctx, issue.ID, core.OperatorCloseIssueRequest{
					ExpectedVersion: issue.Version, Resolution: status, Actor: "fixture", Reason: "fixture closure",
				}); err != nil {
					t.Fatal(err)
				}
			}
			before, _, err := st.GetIssue(ctx, issue.ID)
			if err != nil || before.Status != status {
				t.Fatalf("fixture status = %s, error = %v", before.Status, err)
			}

			req := core.CreateCorrectionRequest{
				TargetKind: core.CorrectionTargetNote, TargetID: note.ID, Reason: "Correct a factual error", Body: "  Fixed assertion.\n",
				Actor: "reviewer", InvocationMode: "scheduled", OperationID: "correct-status-0001",
			}
			first, err := st.RecordCorrection(ctx, issue.ID, req)
			if err != nil {
				t.Fatal(err)
			}
			replay, err := st.RecordCorrection(ctx, issue.ID, req)
			if err != nil || !reflect.DeepEqual(replay, first) {
				t.Fatalf("replay changed event: %+v, %v", replay, err)
			}
			wantPayload := core.CorrectionPayload{TargetKind: req.TargetKind, TargetID: req.TargetID, Reason: req.Reason, Body: req.Body, InvocationMode: req.InvocationMode}
			var payload core.CorrectionPayload
			if err := json.Unmarshal([]byte(first.PayloadJSON), &payload); err != nil || payload != wantPayload ||
				first.EventType != core.EventTypeCorrectionRecorded || first.Sequence <= 0 {
				t.Fatalf("correction = %+v, payload = %+v, error = %v", first, payload, err)
			}
			when, err := time.Parse(time.RFC3339, first.CreatedAt)
			if err != nil || when.Location() != time.UTC {
				t.Fatalf("correction timestamp %q must be RFC 3339 UTC", first.CreatedAt)
			}
			req.Body = "Changed replay"
			_, err = st.RecordCorrection(ctx, issue.ID, req)
			requireCorrectionError(t, err, core.ErrIdempotencyConflict)
			req.OperationID = ""
			second, err := st.RecordCorrection(ctx, issue.ID, req)
			if err != nil {
				t.Fatal(err)
			}

			notes, err := st.ListNotes(ctx, issue.ID)
			if err != nil || len(notes) != 1 || !notes[0].Superseded || len(notes[0].SupersededBy) != 2 {
				t.Fatalf("enriched history = %+v, %v", notes, err)
			}
			wantFirst := core.Correction{EventID: first.ID, Sequence: first.Sequence, TargetKind: req.TargetKind, TargetID: note.ID,
				Actor: req.Actor, Reason: req.Reason, Body: wantPayload.Body, CreatedAt: first.CreatedAt}
			if first.Sequence >= second.Sequence || notes[0].SupersededBy[0] != wantFirst || notes[0].SupersededBy[1].EventID != second.ID {
				t.Fatalf("correction order or data lost: %+v", notes[0].SupersededBy)
			}
			original := notes[0]
			original.Superseded, original.SupersededBy = false, nil
			if !reflect.DeepEqual(original, note) {
				t.Fatalf("original note changed: %+v", original)
			}
			var count int
			if err := db.QueryRowContext(ctx, `SELECT count(*) FROM notes WHERE issue_id = ?`, issue.ID).Scan(&count); err != nil || count != 1 {
				t.Fatalf("notes rows = %d, error = %v", count, err)
			}
			after, _, err := st.GetIssue(ctx, issue.ID)
			if err != nil || after.Status != before.Status || after.Version != before.Version || after.UpdatedAt != before.UpdatedAt {
				t.Fatalf("correction changed issue state or revision: %+v, %v", after, err)
			}
		})
	}
}

func TestRecordEventCorrectionChainAndTargetValidation(t *testing.T) {
	ctx := t.Context()
	st, db := newCorrectionStore(t)
	issue := newCorrectionIssue(t, st)
	other := newCorrectionIssue(t, st)
	note, err := st.CreateNote(ctx, other.ID, core.CreateNoteRequest{Author: "other", Body: "Foreign note"})
	if err != nil {
		t.Fatal(err)
	}
	originalEvents, err := st.ListEvents(ctx, issue.ID)
	if err != nil || len(originalEvents) != 1 {
		t.Fatalf("original events = %+v, %v", originalEvents, err)
	}
	otherEvents, err := st.ListEvents(ctx, other.ID)
	if err != nil || len(otherEvents) == 0 {
		t.Fatalf("foreign events = %+v, %v", otherEvents, err)
	}
	if _, err := st.ChangeControl(ctx, core.ControlChangeRequest{
		ControlTarget: core.ControlTarget{Kind: "global"}, Action: core.ControlPause, Reason: "maintenance", Actor: "fixture",
	}); err != nil {
		t.Fatal(err)
	}
	recent, err := ListRecentEvents(ctx, db, 1)
	if err != nil || len(recent.Events) != 1 || recent.Events[0].IssueID != "" {
		t.Fatalf("global event = %+v, %v", recent.Events, err)
	}
	for _, tc := range []struct{ name, kind, id, code string }{
		{"missing note", core.CorrectionTargetNote, "missing", core.ErrNotFound},
		{"missing event", core.CorrectionTargetEvent, "missing", core.ErrNotFound},
		{"foreign note", core.CorrectionTargetNote, note.ID, core.ErrValidationFailed},
		{"foreign event", core.CorrectionTargetEvent, otherEvents[0].ID, core.ErrValidationFailed},
		{"global event", core.CorrectionTargetEvent, recent.Events[0].ID, core.ErrValidationFailed},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := st.RecordCorrection(ctx, issue.ID, core.CreateCorrectionRequest{
				TargetKind: tc.kind, TargetID: tc.id, Actor: "reviewer", Reason: "why", Body: "fix",
			})
			requireCorrectionError(t, err, tc.code)
		})
	}
	req := core.CreateCorrectionRequest{TargetKind: core.CorrectionTargetEvent, TargetID: originalEvents[0].ID,
		Reason: "Correct initial event", Body: "First correction", Actor: "reviewer"}
	_, err = st.RecordCorrection(ctx, "missing-issue", req)
	requireCorrectionError(t, err, core.ErrNotFound)
	first, err := st.RecordCorrection(ctx, issue.ID, req)
	if err != nil {
		t.Fatal(err)
	}
	req.TargetID, req.Body = first.ID, "Correction of the correction"
	second, err := st.RecordCorrection(ctx, issue.ID, req)
	if err != nil {
		t.Fatal(err)
	}
	events, err := st.ListEvents(ctx, issue.ID)
	if err != nil || len(events) != 3 || !events[0].Superseded || !events[1].Superseded || events[2].Superseded ||
		len(events[0].SupersededBy) != 1 || events[0].SupersededBy[0].EventID != first.ID ||
		len(events[1].SupersededBy) != 1 || events[1].SupersededBy[0].EventID != second.ID {
		t.Fatalf("correction chain = %+v, %v", events, err)
	}
	for i, original := range []core.Event{originalEvents[0], first} {
		got := events[i]
		got.Superseded, got.SupersededBy = false, nil
		if !reflect.DeepEqual(got, original) {
			t.Fatalf("event %d changed: %+v", i, got)
		}
	}
	page, err := ListGlobalEvents(ctx, db, recent.NextSince, 10)
	if err != nil || len(page.Events) != 2 || !reflect.DeepEqual(page.Events[0], first) || !reflect.DeepEqual(page.Events[1], second) {
		t.Fatalf("global event stream should contain both immutable correction events: %+v, %v", page, err)
	}
	// Export uses raw event rows, leaving the correction and its original
	// target available to consumers without a materialized history projection.
	all, err := st.ListAllEvents(ctx)
	if err != nil || len(all) < 2 || !reflect.DeepEqual(all[len(all)-2:], []core.Event{first, second}) {
		t.Fatalf("export events lost raw correction rows: %v", err)
	}
}

func requireCorrectionError(t *testing.T, err error, code string) {
	t.Helper()
	var apiErr core.APIError
	if !errors.As(err, &apiErr) || apiErr.Code != code {
		t.Fatalf("error = %v, want %s", err, code)
	}
}
