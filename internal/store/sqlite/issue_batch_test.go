package sqlite

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/abevz/dibs/internal/core"
)

func TestGetIssuesBatch(t *testing.T) {
	s, first := newAttemptCapIssue(t, "3")
	ctx := t.Context()
	second, other := createDispatchIssue(t, s, "", ""), createDispatchIssue(t, s, "", "")
	capHandoffWithReason(t, s, first, capClaim(t, s, first, "worker"), "progress")
	active := capClaim(t, s, first, "worker")
	capClaim(t, s, second, "worker")
	capExpire(t, s, second)
	add := func(i core.Issue, body string) core.Note {
		t.Helper()
		n, err := s.CreateNote(ctx, i.ID, core.CreateNoteRequest{Author: "writer", Body: body})
		if err != nil {
			t.Fatal(err)
		}
		return n
	}
	add(first, "old")
	add(second, "old")
	add(first, "middle")
	add(second, "middle")
	latest := add(first, "latest")
	add(second, "second latest")
	add(other, "unrelated")
	if _, err := s.RecordCorrection(ctx, first.ID, core.CreateCorrectionRequest{Actor: "writer", TargetKind: core.CorrectionTargetNote, TargetID: latest.ID, Reason: "typo", Body: "updated"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.ExecContext(ctx, "UPDATE notes SET created_at=?", "2026-07-03T19:35:00Z"); err != nil {
		t.Fatal(err)
	}
	ids := []string{second.ShortID, "demo-999", first.ID, first.ShortID, second.ShortID}
	b, err := s.GetIssuesBatch(ctx, ids, true, 2)
	if err != nil {
		t.Fatal(err)
	}
	if len(b.Issues) != 2 || b.Issues[0].ID != second.ID || b.Issues[1].ID != first.ID || !slices.Equal(b.Missing, []string{"demo-999"}) {
		t.Fatalf("resolution: %+v", b)
	}
	if len(b.Leases) != 1 || b.Leases[first.ID].AttemptID != active.AttemptID || b.Leases[first.ID].LeaseToken != "" || b.Issues[0].Holder != "" || b.Issues[1].Holder != "worker" {
		t.Fatalf("lease metadata: %+v", b)
	}
	if n := b.Issues[1].LastHandoff; n == nil || n.Reason != "progress" {
		t.Fatalf("recovery: %+v", n)
	}
	a, z := b.Notes[first.ID], b.Notes[second.ID]
	if len(b.Notes) != 2 || len(a) != 2 || len(z) != 2 || a[0].ID != latest.ID || !a[0].Superseded || len(a[0].SupersededBy) != 1 || a[1].Body != "middle" || z[0].Body != "second latest" || z[1].IssueID != second.ID {
		t.Fatalf("notes: %+v", b.Notes)
	}
	data, err := json.Marshal(b)
	if err != nil || strings.Contains(string(data), active.LeaseToken) || strings.Contains(string(data), "unrelated") {
		t.Fatal("batch exposed unrelated or private data")
	}
	plain, err := s.GetIssuesBatch(ctx, ids, false, 0)
	if err != nil || plain.Notes != nil || len(plain.Issues) != 2 {
		t.Fatalf("plain batch: %+v %v", plain, err)
	}
	missing, err := s.GetIssuesBatch(ctx, []string{"demo-999"}, true, 0)
	if err != nil || missing.Issues == nil || len(missing.Issues) != 0 || !slices.Equal(missing.Missing, []string{"demo-999"}) {
		t.Fatalf("all missing: %+v %v", missing, err)
	}
}

func TestGetIssuesBatchDiscussionPrivacy(t *testing.T) {
	t.Setenv("DIBS_MAX_AUTO_ATTEMPTS", "3")
	s, d := discussionFixture(t, 2, "alpha")
	if _, err := s.PostDiscussionNote(t.Context(), d.Issue.ID, core.PostDiscussionNoteRequest{Round: 1, Author: "alpha", Body: "private draft"}); err != nil {
		t.Fatal(err)
	}
	got, err := s.GetIssuesBatch(t.Context(), []string{d.Issue.ShortID}, true, 50)
	if err != nil || len(got.Issues) != 1 || got.Notes[d.Issue.ID] == nil || len(got.Notes[d.Issue.ID]) != 0 {
		t.Fatalf("discussion: %+v %v", got, err)
	}
}

func TestGetIssuesBatchLimits(t *testing.T) {
	s, i := newAttemptCapIssue(t, "0")
	ids := slices.Repeat([]string{i.ID}, 100)
	for _, tc := range []struct {
		ids   []string
		limit int
	}{{nil, 0}, {[]string{""}, 1}, {[]string{"bad"}, 0}, {append(ids, i.ID), 1}, {ids, -1}, {ids, 51}} {
		_, err := s.GetIssuesBatch(t.Context(), tc.ids, false, tc.limit)
		requireCoordinationErrorCode(t, err, core.ErrValidationFailed)
	}
	for range 6 {
		if _, err := s.CreateNote(t.Context(), i.ID, core.CreateNoteRequest{Author: "writer", Body: "progress"}); err != nil {
			t.Fatal(err)
		}
	}
	got, err := s.GetIssuesBatch(t.Context(), ids, true, 0)
	if err != nil || len(got.Issues) != 1 || len(got.Notes[i.ID]) != 5 {
		t.Fatalf("default: %+v %v", got, err)
	}
}
