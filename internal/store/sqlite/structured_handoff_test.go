package sqlite

import (
	"reflect"
	"testing"
	"time"

	"github.com/abevz/dibs/internal/core"
)

func TestStructuredHandoffEventAndRecovery(t *testing.T) {
	for _, reason := range []string{"", "progress", "review", "need_owner", "blocked", "failed"} {
		t.Run(reason, func(t *testing.T) {
			s, issue := newAttemptCapIssue(t, "3")
			ctx := t.Context()
			claim := capClaim(t, s, issue, "worker")
			git := &core.HandoffGitContext{Worktree: "/checkout", Branch: "work", Head: "a123456", Dirty: true}
			req := core.HandoffRequest{LeaseToken: claim.LeaseToken, LeaseGeneration: claim.LeaseGeneration, Note: "next", Reason: reason, GitContext: git, OperationID: "handoff-operation-1"}
			result, err := s.HandoffLease(ctx, issue.ID, req)
			if err != nil {
				t.Fatal(err)
			}
			want := reason
			if want == "" {
				want = "progress"
			}
			end := "handoff"
			if reason == "failed" {
				end = "failed"
			}
			payload := invocationEventPayload(t, s.db, issue.ID, "issue_released")
			if payload["handoff_reason"] != want || payload["end_reason"] != end || payload["attempt_id"] != claim.AttemptID || payload["lease_generation"] != float64(claim.LeaseGeneration) || payload["note_id"] != result.Note.ID {
				t.Fatalf("release: %+v", payload)
			}
			got := getCapIssue(t, s, issue.ID)
			note := got.LastHandoff
			if note == nil || !reflect.DeepEqual(*note, result.Note) || note.Body != "HANDOFF: next" || note.Reason != want || !reflect.DeepEqual(note.GitContext, git) || note.AttemptID != claim.AttemptID || note.LeaseGeneration != claim.LeaseGeneration {
				t.Fatalf("note: %+v", note)
			}
			req.Reason = want
			if replay, err := s.HandoffLease(ctx, issue.ID, req); err != nil || !reflect.DeepEqual(replay, result) {
				t.Fatalf("replay: %+v %v", replay, err)
			}
			req.Reason = "review"
			if want == "review" {
				req.Reason = "progress"
			}
			_, err = s.HandoffLease(ctx, issue.ID, req)
			requireCoordinationErrorCode(t, err, core.ErrIdempotencyConflict)
		})
	}
}

func TestOwnerWaitBoundaries(t *testing.T) {
	s, issue := newAttemptCapIssue(t, "0")
	ctx := t.Context()
	check := func(want bool) core.Issue {
		t.Helper()
		got := getCapIssue(t, s, issue.ID)
		waiting, err := s.ListIssues(ctx, core.IssueListParams{WaitingForOwner: true, Project: "demo"})
		if err != nil || got.WaitingForOwner != want || want && (len(waiting) != 1 || !reflect.DeepEqual(waiting[0].LastHandoff, got.LastHandoff)) || !want && len(waiting) != 0 {
			t.Fatalf("waiting=%v rows=%+v err=%v", got.WaitingForOwner, waiting, err)
		}
		return got
	}
	handoff := func() core.Issue {
		t.Helper()
		capHandoffWithReason(t, s, issue, capClaim(t, s, issue, "worker"), "need_owner")
		if _, err := s.CreateNote(ctx, issue.ID, core.CreateNoteRequest{Author: "worker", Body: "more context"}); err != nil {
			t.Fatal(err)
		}
		assertCapReady(t, s, issue, false)
		return check(true)
	}
	current := handoff()
	if _, err := s.UpdateIssue(ctx, issue.ID, core.UpdateIssueRequest{Actor: "owner", Title: "decided", ExpectedVersion: current.Version}); err != nil {
		t.Fatal(err)
	}
	check(false)
	assertCapReady(t, s, issue, true)
	handoff()
	claim := capClaim(t, s, issue, "owner")
	if got := check(false); got.LastHandoff == nil || got.LastHandoff.Reason != "need_owner" {
		t.Fatal("lost recovery history")
	}
	if err := s.ReleaseLease(ctx, issue.ID, claim.LeaseToken, claim.LeaseGeneration, time.Now()); err != nil {
		t.Fatal(err)
	}
	check(false)
	assertCapReady(t, s, issue, true)
	current = handoff()
	if _, err := s.OperatorCloseIssue(ctx, issue.ID, core.OperatorCloseIssueRequest{Actor: "owner", Reason: "resolved", Resolution: "done", ExpectedVersion: current.Version}); err != nil {
		t.Fatal(err)
	}
	closed := check(false)
	if _, err := s.OperatorReopenIssue(ctx, issue.ID, core.OperatorReopenIssueRequest{Actor: "owner", Reason: "follow-up", ExpectedVersion: closed.Version}); err != nil {
		t.Fatal(err)
	}
	check(false)
	assertCapReady(t, s, issue, true)
}

func TestHandoffsBreakFastChurn(t *testing.T) {
	s, issue := newAttemptCapIssue(t, "3")
	for _, reason := range []string{"progress", "review", "need_owner", "blocked", "failed"} {
		claim := capClaim(t, s, issue, "worker")
		if err := s.ReleaseLease(t.Context(), issue.ID, claim.LeaseToken, claim.LeaseGeneration, time.Now()); err != nil {
			t.Fatal(err)
		}
		capHandoffWithReason(t, s, issue, capClaim(t, s, issue, "worker"), reason)
		state, err := issueAttemptCapState(t.Context(), s.db, issue.ID, time.Now().UTC().Format(time.RFC3339))
		if err != nil || len(state.fastReleases) != 0 {
			t.Fatalf("%s: %+v %v", reason, state, err)
		}
	}
}
