package sqlite

import (
	"strings"
	"testing"
	"time"

	"github.com/abevz/dibs/internal/core"
)

func TestProjectSummaryInventory(t *testing.T) {
	s, waiting := newAttemptCapIssue(t, "3")
	ctx := t.Context()
	empty, err := s.CreateProject(ctx, "empty", "Empty", "")
	if err != nil {
		t.Fatal(err)
	}
	capHandoffWithReason(t, s, waiting, capClaim(t, s, waiting, "worker"), "need_owner")
	if _, err := s.CreateNote(ctx, waiting.ID, core.CreateNoteRequest{Author: "worker", Body: "context"}); err != nil {
		t.Fatal(err)
	}
	create := func() core.Issue { return createDispatchIssue(t, s, "", "") }
	active, expired, dependent, paused, free := create(), create(), create(), create(), create()
	capClaim(t, s, active, "worker")
	capClaim(t, s, expired, "worker")
	capExpire(t, s, expired)
	if err := s.AddDependency(ctx, dependent.ID, core.AddDependencyRequest{DependsOn: free.ID, Kind: "blocks", Actor: "tester"}); err != nil {
		t.Fatal(err)
	}
	applyControl(t, s, "issue", paused.ShortID, core.ControlPause)
	if _, err := s.CreateIssue(ctx, "demo", core.CreateIssueRequest{ScopeKind: "project", Title: "Epic", IssueType: "epic"}); err != nil {
		t.Fatal(err)
	}
	for _, status := range []string{"blocked", "deferred", "done", "cancelled"} {
		i := create()
		if isTerminalStatus(status) {
			_, err = s.OperatorCloseIssue(ctx, i.ID, core.OperatorCloseIssueRequest{Actor: "owner", Reason: "complete", Resolution: status, ExpectedVersion: i.Version})
		} else {
			_, err = s.UpdateIssue(ctx, i.ID, core.UpdateIssueRequest{Actor: "owner", Status: status, ExpectedVersion: i.Version})
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	now := time.Now().UTC()
	latest := now.Add(time.Hour).Format(time.RFC3339)
	if _, err := s.db.ExecContext(ctx, "UPDATE events SET created_at=? WHERE issue_id=? AND event_type='issue_created'", latest, waiting.ID); err != nil {
		t.Fatal(err)
	}
	got, err := s.ListProjectSummaries(ctx, now)
	if err != nil || len(got) != 2 {
		t.Fatalf("summary: %+v %v", got, err)
	}
	want := core.ProjectSummary{ProjectID: waiting.ProjectID, Key: "demo", Name: "Demo", Total: 11, Open: 5, Ready: 2, InProgress: 2, Blocked: 1, WaitingForOwner: 1, Deferred: 1, Done: 1, Cancelled: 1, Created7d: 11, Closed7d: 2, LastEventAt: latest}
	if got[0] != want || got[1] != (core.ProjectSummary{ProjectID: empty.ID, Key: "empty", Name: "Empty"}) {
		t.Fatalf("got %+v, want %+v and empty", got, want)
	}
	ready, err := s.ListReadyIssues(ctx, waiting.ProjectID, "", nil)
	if err != nil || len(ready) != got[0].Ready {
		t.Fatalf("ready: %+v %v", ready, err)
	}
}

func TestProjectSummaryLeaseBoundaryAndAttemptCap(t *testing.T) {
	s, i := newAttemptCapIssue(t, "0")
	claim := capClaim(t, s, i, "worker")
	expiry, err := time.Parse(time.RFC3339, claim.ExpiresAt)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		at    time.Time
		max   string
		ready int
	}{
		{expiry.Add(-time.Second), "0", 0}, {expiry, "0", 1}, {expiry, "1", 0},
	} {
		t.Setenv("DIBS_MAX_AUTO_ATTEMPTS", tc.max)
		got, err := s.ListProjectSummaries(t.Context(), tc.at)
		if err != nil || len(got) != 1 || got[0].InProgress != 1 || got[0].Ready != tc.ready {
			t.Fatalf("%+v: %+v %v", tc, got, err)
		}
	}
}

func TestProjectSummaryEventIndex(t *testing.T) {
	db := newTestDB(t)
	rows, err := db.QueryContext(t.Context(), "EXPLAIN QUERY PLAN "+projectSummarySQL, "2026-07-10T19:35:00Z", "2026-07-03T19:35:00Z")
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var plan []string
	for rows.Next() {
		var id, parent, unused int
		var step string
		if err := rows.Scan(&id, &parent, &unused, &step); err != nil {
			t.Fatal(err)
		}
		plan = append(plan, step)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	detail := strings.Join(plan, "\n")
	if !strings.Contains(detail, "SEARCH e USING INDEX idx_events_issue_sequence (issue_id=?) LEFT-JOIN") || strings.Contains(detail, "SCAN e ") || strings.Contains(detail, "notes") {
		t.Fatalf("expected indexed event lookups without notes:\n%s", detail)
	}
	t.Log(detail)
}
