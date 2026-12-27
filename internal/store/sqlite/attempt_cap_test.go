package sqlite

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/abevz/dibs/internal/core"
)

func newAttemptCapIssue(t *testing.T, setting string) (*Store, core.Issue) {
	t.Helper()
	t.Setenv("DIBS_MAX_AUTO_ATTEMPTS", setting)
	s := NewStore(newTestDB(t))
	if _, err := s.CreateProject(t.Context(), "demo", "Demo", ""); err != nil {
		t.Fatal(err)
	}
	return s, createDispatchIssue(t, s, "", "")
}

func capClaim(t *testing.T, s *Store, issue core.Issue, holder string) core.ClaimResponse {
	t.Helper()
	claim, err := s.ClaimIssue(t.Context(), issue.ID, holder, 3600)
	if err != nil {
		t.Fatal(err)
	}
	return claim
}

func capFailedHandoff(t *testing.T, s *Store, issue core.Issue, claim core.ClaimResponse) {
	t.Helper()
	capHandoffWithReason(t, s, issue, claim, "failed")
}

func capHandoffWithReason(t *testing.T, s *Store, issue core.Issue, claim core.ClaimResponse, reason string) {
	t.Helper()
	if _, err := s.HandoffLease(t.Context(), issue.ID, core.HandoffRequest{
		LeaseToken: claim.LeaseToken, LeaseGeneration: claim.LeaseGeneration, Note: "HANDOFF: next steps", Reason: reason,
	}); err != nil {
		t.Fatal(err)
	}
}

func capExpire(t *testing.T, s *Store, issue core.Issue) {
	t.Helper()
	if _, err := s.db.ExecContext(t.Context(), `UPDATE leases SET expires_at = ? WHERE issue_id = ?`,
		time.Now().UTC().Add(-time.Second).Format(time.RFC3339), issue.ID); err != nil {
		t.Fatal(err)
	}
}

func getCapIssue(t *testing.T, s *Store, id string) core.Issue {
	t.Helper()
	got, _, err := s.GetIssue(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func assertCapReady(t *testing.T, s *Store, issue core.Issue, want bool) {
	t.Helper()
	ready, err := s.ListReadyIssues(t.Context(), issue.ProjectID, "", nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, row := range ready {
		if row.ID == issue.ID {
			if !want {
				t.Fatalf("issue %s is unexpectedly ready", issue.ShortID)
			}
			return
		}
	}
	if want {
		t.Fatalf("issue %s missing from ready", issue.ShortID)
	}
}

func assertCapBlock(t *testing.T, issue core.Issue, count, max int) {
	t.Helper()
	block := issue.DispatchBlock
	if block == nil || block.Code != core.DispatchBlockAttemptCap || block.Attempts != count ||
		block.MaxAttempts != max || block.Reason != "failure_budget" || block.Summary != fmt.Sprintf("attempt cap reached (%d/%d) [failure_budget]", count, max) {
		t.Fatalf("dispatch block %+v, want %d/%d", block, count, max)
	}
}

func assertCapAudit(t *testing.T, s *Store, issue core.Issue, wantOutcomes []string, claims []core.ClaimResponse) {
	t.Helper()
	notes, err := s.ListNotes(t.Context(), issue.ID)
	if err != nil {
		t.Fatal(err)
	}
	var capNotes []core.Note
	for _, note := range notes {
		if strings.HasPrefix(note.Body, "ATTEMPT CAP REACHED:") {
			capNotes = append(capNotes, note)
		}
	}
	count := len(wantOutcomes)
	if len(capNotes) != 1 || capNotes[0].Author != "system" ||
		!strings.Contains(capNotes[0].Body, fmt.Sprintf("%d/%d automatic attempts failed or expired", count, count)) {
		t.Fatalf("cap notes = %+v", capNotes)
	}
	for i, claim := range claims {
		line := fmt.Sprintf("- gen %d (attempt %s, holder worker-%d): %s at ",
			claim.LeaseGeneration, claim.AttemptID, i+1, wantOutcomes[i])
		if !strings.Contains(capNotes[0].Body, line) {
			t.Fatalf("missing attempt %q in %s", line, capNotes[0].Body)
		}
	}
	events, err := s.ListEvents(t.Context(), issue.ID)
	if err != nil {
		t.Fatal(err)
	}
	audits := 0
	for _, event := range events {
		if event.EventType != "attempt_cap_reached" {
			continue
		}
		audits++
		var data struct {
			Attempts    int     `json:"attempts"`
			MaxAttempts int     `json:"max_attempts"`
			Reason      string  `json:"reason"`
			Generations []int64 `json:"generations"`
		}
		err := json.Unmarshal([]byte(event.PayloadJSON), &data)
		if err != nil || event.Actor != "system" || data.Attempts != count || data.MaxAttempts != count ||
			data.Reason != "failure_budget" || len(data.Generations) != count {
			t.Fatalf("cap event=%+v payload=%+v err=%v", event, data, err)
		}
		for i, claim := range claims {
			if data.Generations[i] != claim.LeaseGeneration {
				t.Fatalf("cap generations=%v", data.Generations)
			}
		}
	}
	if audits != 1 {
		t.Fatalf("cap events=%d, want 1", audits)
	}
}

func TestAttemptCapFailedHandoffsAndExpiries(t *testing.T) {
	for _, tc := range []struct {
		name     string
		outcomes []string
	}{
		{"failures", []string{"failed", "failed", "failed"}},
		{"expiries", []string{"expired", "expired", "expired"}},
		{"mixed", []string{"expired", "failed", "expired"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, issue := newAttemptCapIssue(t, "")
			ctx := t.Context()
			var claims []core.ClaimResponse
			for i, outcome := range tc.outcomes {
				assertCapReady(t, s, issue, true)
				claim := capClaim(t, s, issue, fmt.Sprintf("worker-%d", i+1))
				claims = append(claims, claim)
				if outcome == "failed" {
					capFailedHandoff(t, s, issue, claim)
				} else {
					capExpire(t, s, issue)
				}
			}
			if tc.name == "expiries" {
				// Pre-cap expiry events omit holder, but keep the matching attempt ID.
				if _, err := s.db.ExecContext(ctx, `UPDATE events SET payload_json = json_remove(payload_json, '$.holder')
					WHERE issue_id = ? AND event_type = 'lease_expired'`, issue.ID); err != nil {
					t.Fatal(err)
				}
			}
			assertCapReady(t, s, issue, false)
			before := getCapIssue(t, s, issue.ID)
			assertCapBlock(t, before, 3, 3)
			wantStatus := "in_progress"
			if tc.name == "failures" {
				wantStatus = "blocked"
			}
			if before.Status != wantStatus {
				t.Fatalf("before claim status=%s, want %s", before.Status, wantStatus)
			}
			list, err := s.ListIssues(ctx, core.IssueListParams{Project: "demo"})
			if err != nil || len(list) != 1 {
				t.Fatalf("listed=%+v err=%v", list, err)
			}
			assertCapBlock(t, list[0], 3, 3)
			for range 2 {
				_, err := s.ClaimIssue(ctx, issue.ID, "worker", 30)
				requireCoordinationErrorCode(t, err, core.ErrAttemptCapReached)
				if !strings.Contains(err.Error(), "attempt cap reached (3/3)") {
					t.Fatal(err)
				}
			}
			after := getCapIssue(t, s, issue.ID)
			if after.Status != "blocked" || after.ClaimedAt != "" || after.Version != claims[2].Version+1 {
				t.Fatalf("materialized issue=%+v after final claim version %d", after, claims[2].Version)
			}
			assertCapAudit(t, s, issue, tc.outcomes, claims)
		})
	}
}

func TestAttemptCapDeduplicatesPersistedAndCurrentExpiry(t *testing.T) {
	s, issue := newAttemptCapIssue(t, "2")
	claim := capClaim(t, s, issue, "worker")
	capExpire(t, s, issue)
	// Model an expiry already in the event stream while its lease still exists.
	if _, err := s.db.ExecContext(t.Context(), `INSERT INTO events(id, issue_id, actor, event_type, payload_json, created_at)
		SELECT 'recorded-expiry', issue_id, 'system', 'lease_expired',
			json_object('attempt_id', attempt_id, 'lease_generation', lease_generation), expires_at
		FROM leases WHERE issue_id = ?`, issue.ID); err != nil {
		t.Fatal(err)
	}
	state, err := issueAttemptCapState(t.Context(), s.db, issue.ID, time.Now().UTC().Format(time.RFC3339))
	if err != nil || len(state.failures) != 1 || state.failures[0].generation != claim.LeaseGeneration {
		t.Fatalf("state=%+v err=%v", state, err)
	}
	assertCapReady(t, s, issue, true)
	capClaim(t, s, issue, "replacement")
}

func TestAttemptCapIgnoresVoluntaryAndOperatorRelease(t *testing.T) {
	t.Setenv("DIBS_MAX_AUTO_ATTEMPTS", "1")
	s, issue, first, _, wt, _ := controlFixture(t)
	ctx := t.Context()
	if err := s.ReleaseLease(ctx, issue.ID, first.LeaseToken, first.LeaseGeneration, time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	second := capClaim(t, s, issue, "worker")
	if _, err := s.OperatorReleaseIssue(ctx, issue.ID, core.OperatorReleaseIssueRequest{
		Actor: "owner", Reason: "recovery", ExpectedVersion: second.Version,
	}); err != nil {
		t.Fatal(err)
	}
	third := capClaim(t, s, issue, "worker")
	stop := applyControl(t, s, "issue", issue.ID, core.ControlStop)
	status := core.ControlStatusRequest{IssueID: issue.ID, LeaseToken: third.LeaseToken,
		LeaseGeneration: third.LeaseGeneration, WorktreePath: wt.AbsolutePath}
	if out, err := s.AcknowledgeControl(ctx, core.ControlAckRequest{
		ControlStatusRequest: status, Revision: stop.Revision, Quiescent: true,
	}); err != nil || out.State != "stopped" {
		t.Fatalf("stop=%+v err=%v", out, err)
	}
	applyControl(t, s, "issue", issue.ID, core.ControlResume)
	assertCapReady(t, s, issue, true)
	next := capClaim(t, s, issue, "worker-1")
	capFailedHandoff(t, s, issue, next)
	assertCapAudit(t, s, issue, []string{"failed"}, []core.ClaimResponse{next})
}

func TestAttemptCapResetsOnCloseAndReopen(t *testing.T) {
	for _, operatorClose := range []bool{false, true} {
		t.Run(fmt.Sprintf("operator_close=%v", operatorClose), func(t *testing.T) {
			s, issue := newAttemptCapIssue(t, "2")
			ctx := t.Context()
			capFailedHandoff(t, s, issue, capClaim(t, s, issue, "failed"))
			success := capClaim(t, s, issue, "success")
			var err error
			if operatorClose {
				_, err = s.OperatorCloseIssue(ctx, issue.ID, core.OperatorCloseIssueRequest{
					Actor: "owner", Reason: "verified", Resolution: "done", ExpectedVersion: success.Version,
				})
			} else {
				_, err = s.CloseIssue(ctx, issue.ID, core.CloseIssueRequest{
					Actor: "success", LeaseToken: success.LeaseToken, LeaseGeneration: success.LeaseGeneration,
					Resolution: "done", ExpectedVersion: success.Version,
				})
			}
			if err != nil {
				t.Fatal(err)
			}
			closed := getCapIssue(t, s, issue.ID)
			_, err = s.OperatorResetAttempts(ctx, issue.ID, core.OperatorResetAttemptsRequest{
				Actor: "owner", Reason: "fixture", ExpectedVersion: closed.Version,
			})
			requireCoordinationErrorCode(t, err, core.ErrConflict)
			if _, err := s.OperatorReopenIssue(ctx, issue.ID, core.OperatorReopenIssueRequest{
				Actor: "owner", Reason: "more work", ExpectedVersion: closed.Version,
			}); err != nil {
				t.Fatal(err)
			}
			capFailedHandoff(t, s, issue, capClaim(t, s, issue, "first after close"))
			assertCapReady(t, s, issue, true)
			capFailedHandoff(t, s, issue, capClaim(t, s, issue, "second after close"))
			assertCapBlock(t, getCapIssue(t, s, issue.ID), 2, 2)
		})
	}
}

func TestAttemptCapOverridePreservesDependenciesAndOwnership(t *testing.T) {
	s, issue := newAttemptCapIssue(t, "1")
	ctx := t.Context()
	first := capClaim(t, s, issue, "worker")
	capFailedHandoff(t, s, issue, first)
	blocker := createDispatchIssue(t, s, "", "")
	if err := s.AddDependency(ctx, issue.ID, core.AddDependencyRequest{
		DependsOn: blocker.ID, Kind: "blocks", Actor: "fixture",
	}); err != nil {
		t.Fatal(err)
	}
	req := core.ClaimRequest{Holder: "owner", TTLSeconds: 30, OperatorOverride: true, OverrideReason: "investigate"}
	_, err := s.ClaimIssueWithOperation(ctx, issue.ID, req)
	requireCoordinationErrorCode(t, err, core.ErrIssueNotReady)
	if err := s.RemoveDependency(ctx, issue.ID, blocker.ID, "blocks", "fixture"); err != nil {
		t.Fatal(err)
	}
	claim, err := s.ClaimIssueWithOperation(ctx, issue.ID, req)
	if err != nil || claim.LeaseGeneration <= first.LeaseGeneration {
		t.Fatalf("override generation=%d err=%v", claim.LeaseGeneration, err)
	}
	_, err = s.ClaimIssueWithOperation(ctx, issue.ID, req)
	requireCoordinationErrorCode(t, err, core.ErrLeaseHeld)
}

func TestOperatorResetAttemptsReopensAndReplays(t *testing.T) {
	s, issue := newAttemptCapIssue(t, "1")
	ctx := t.Context()
	capFailedHandoff(t, s, issue, capClaim(t, s, issue, "worker"))
	capped := getCapIssue(t, s, issue.ID)
	req := core.OperatorResetAttemptsRequest{Actor: "owner", Reason: "review complete",
		ExpectedVersion: capped.Version - 1, OperationID: "reset-tested-attempts"}
	_, err := s.OperatorResetAttempts(ctx, issue.ID, req)
	requireCoordinationErrorCode(t, err, core.ErrConflict)
	req.ExpectedVersion = capped.Version
	reset, err := s.OperatorResetAttempts(ctx, issue.ShortID, req)
	if err != nil || reset.Status != "open" || reset.DispatchBlock != nil || reset.Version != capped.Version+1 {
		t.Fatalf("reset issue=%+v err=%v", reset, err)
	}
	assertCapReady(t, s, issue, true)
	active := capClaim(t, s, issue, "after reset")
	replay, err := s.OperatorResetAttempts(ctx, issue.ID, req)
	if err != nil || replay.Status != reset.Status || replay.Version != reset.Version {
		t.Fatalf("reset replay=%+v err=%v", replay, err)
	}
	different := req
	different.Reason = "changed"
	_, err = s.OperatorResetAttempts(ctx, issue.ID, different)
	requireCoordinationErrorCode(t, err, core.ErrIdempotencyConflict)
	capFailedHandoff(t, s, issue, active)
	assertCapBlock(t, getCapIssue(t, s, issue.ID), 1, 1)
	events, err := s.ListEvents(ctx, issue.ID)
	if err != nil {
		t.Fatal(err)
	}
	var resets int
	for _, event := range events {
		if event.EventType == "attempt_cap_reset" {
			resets++
			var payload map[string]any
			if err := json.Unmarshal([]byte(event.PayloadJSON), &payload); err != nil || event.Actor != req.Actor ||
				payload["previous_attempts"] != float64(1) || payload["max_attempts"] != float64(1) ||
				payload["reason"] != req.Reason || payload["reopened"] != true {
				t.Fatalf("reset event=%+v payload=%v err=%v", event, payload, err)
			}
		}
	}
	if resets != 1 {
		t.Fatalf("reset events=%d, want 1", resets)
	}
}

func TestOperatorResetAttemptsRetiresOnlyExpiredLease(t *testing.T) {
	for _, expired := range []bool{false, true} {
		t.Run(fmt.Sprintf("expired=%v", expired), func(t *testing.T) {
			s, issue := newAttemptCapIssue(t, "1")
			ctx := t.Context()
			claim := capClaim(t, s, issue, "worker")
			if expired {
				capExpire(t, s, issue)
				assertCapBlock(t, getCapIssue(t, s, issue.ID), 1, 1)
			}
			req := core.OperatorResetAttemptsRequest{Actor: "owner", Reason: "start fresh", ExpectedVersion: core.LatestIssueVersion}
			reset, err := s.OperatorResetAttempts(ctx, issue.ID, req)
			if err != nil || reset.DispatchBlock != nil || reset.Version != claim.Version+1 {
				t.Fatalf("reset=%+v err=%v", reset, err)
			}
			if !expired {
				_, err := s.ClaimIssue(ctx, issue.ID, "another", 30)
				requireCoordinationErrorCode(t, err, core.ErrLeaseHeld)
				capFailedHandoff(t, s, issue, claim)
				assertCapBlock(t, getCapIssue(t, s, issue.ID), 1, 1)
				return
			}
			if reset.Status != "open" || reset.ClaimedAt != "" {
				t.Fatalf("reset kept expired ownership: %+v", reset)
			}
			events, err := s.ListEvents(ctx, issue.ID)
			if err != nil || len(events) < 2 || events[len(events)-2].EventType != "lease_expired" ||
				events[len(events)-1].EventType != "attempt_cap_reset" {
				t.Fatalf("reset ordering=%+v err=%v", events, err)
			}
			assertCapReady(t, s, issue, true)
			next := capClaim(t, s, issue, "worker")
			if next.LeaseGeneration != claim.LeaseGeneration+1 {
				t.Fatalf("lease generation after reset=%d", next.LeaseGeneration)
			}
		})
	}
}

func TestAttemptCapDisabledAndControlPrecedence(t *testing.T) {
	s, issue := newAttemptCapIssue(t, "0")
	for range 4 {
		capFailedHandoff(t, s, issue, capClaim(t, s, issue, "worker"))
	}
	assertCapReady(t, s, issue, true)
	if got := getCapIssue(t, s, issue.ID); got.Status != "open" || got.DispatchBlock != nil {
		t.Fatalf("disabled cap blocked issue %+v", got)
	}
	t.Setenv("DIBS_MAX_AUTO_ATTEMPTS", "3")
	applyControl(t, s, "issue", issue.ID, core.ControlPause)
	if got := getCapIssue(t, s, issue.ID); got.DispatchBlock == nil || got.DispatchBlock.Code != core.DispatchBlockOperatorControl {
		t.Fatalf("operator control must take precedence, got %+v", got.DispatchBlock)
	}
	_, err := s.ClaimIssue(t.Context(), issue.ID, "worker", 30)
	requireCoordinationErrorCode(t, err, core.ErrControlRestricted)
	applyControl(t, s, "issue", issue.ID, core.ControlResume)
	assertCapBlock(t, getCapIssue(t, s, issue.ID), 4, 3)
}

func TestAttemptCapProgressPreservesFailures(t *testing.T) {
	s, issue := newAttemptCapIssue(t, "2")
	capFailedHandoff(t, s, issue, capClaim(t, s, issue, "first"))
	for _, reason := range []string{"", "progress", "review", "blocked", "need_owner"} {
		capHandoffWithReason(t, s, issue, capClaim(t, s, issue, "worker"), reason)
		assertCapReady(t, s, issue, reason != core.HandoffNeedOwner)
	}
	capFailedHandoff(t, s, issue, capClaim(t, s, issue, "second"))
	assertCapBlock(t, getCapIssue(t, s, issue.ID), 2, 2)
}

func TestInteractiveClaimOnlyBypassesAttemptCap(t *testing.T) {
	s, issue := newAttemptCapIssue(t, "1")
	ctx := t.Context()
	req := core.ClaimRequest{Holder: "worker", TTLSeconds: 30, InteractiveClaim: true, OperationID: "interactive-cap-replay"}
	first := capClaim(t, s, issue, "worker-1")
	capExpire(t, s, issue)
	for _, other := range []core.ClaimRequest{
		{Holder: "worker", TTLSeconds: 30, InvocationMode: "interactive"},
		{Holder: "worker", TTLSeconds: 30, InteractiveClaim: true, InvocationMode: "scheduled"},
	} {
		_, err := s.ClaimIssueWithOperation(ctx, issue.ID, other)
		requireCoordinationErrorCode(t, err, core.ErrAttemptCapReached)
	}
	applyControl(t, s, "issue", issue.ID, core.ControlPause)
	_, err := s.ClaimIssueWithOperation(ctx, issue.ID, req)
	requireCoordinationErrorCode(t, err, core.ErrControlRestricted)
	applyControl(t, s, "issue", issue.ID, core.ControlResume)
	blocker := createDispatchIssue(t, s, "", "")
	if err := s.AddDependency(ctx, issue.ID, core.AddDependencyRequest{
		DependsOn: blocker.ID, Kind: "blocks", Actor: "fixture",
	}); err != nil {
		t.Fatal(err)
	}
	_, err = s.ClaimIssueWithOperation(ctx, issue.ID, req)
	requireCoordinationErrorCode(t, err, core.ErrIssueNotReady)
	if err := s.RemoveDependency(ctx, issue.ID, blocker.ID, "blocks", "fixture"); err != nil {
		t.Fatal(err)
	}
	claim, err := s.ClaimIssueWithOperation(ctx, issue.ID, req)
	if err != nil || !strings.Contains(claim.Warning, "failure_budget") {
		t.Fatalf("warning=%q err=%v", claim.Warning, err)
	}
	req.InteractiveClaim = false
	_, err = s.ClaimIssueWithOperation(ctx, issue.ID, req)
	requireCoordinationErrorCode(t, err, core.ErrIdempotencyConflict)
	req.InteractiveClaim = true
	req.OperationID = ""
	_, err = s.ClaimIssueWithOperation(ctx, issue.ID, req)
	requireCoordinationErrorCode(t, err, core.ErrLeaseHeld)
	capHandoffWithReason(t, s, issue, claim, "progress")
	assertCapReady(t, s, issue, false)
	assertCapBlock(t, getCapIssue(t, s, issue.ID), 1, 1)
	assertCapAudit(t, s, issue, []string{"expired"}, []core.ClaimResponse{first})

	manual, err := s.UpdateIssue(ctx, blocker.ID, core.UpdateIssueRequest{
		Status: "blocked", Actor: "fixture", ExpectedVersion: blocker.Version,
	})
	if err != nil {
		t.Fatal(err)
	}
	_, err = s.ClaimIssueWithOperation(ctx, manual.ID, req)
	requireCoordinationErrorCode(t, err, core.ErrConflict)
}

func releaseAfter(t *testing.T, s *Store, issue core.Issue, duration time.Duration) {
	t.Helper()
	claim := capClaim(t, s, issue, "worker")
	start, err := time.Parse(time.RFC3339, getCapIssue(t, s, issue.ID).ClaimedAt)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.ReleaseLease(t.Context(), issue.ID, claim.LeaseToken, claim.LeaseGeneration, start.Add(duration)); err != nil {
		t.Fatal(err)
	}
}

func TestFastChurnDurationAndReset(t *testing.T) {
	s, issue := newAttemptCapIssue(t, "3")
	ctx := t.Context()
	capFailedHandoff(t, s, issue, capClaim(t, s, issue, "worker"))
	for range 4 {
		releaseAfter(t, s, issue, time.Second)
	}
	releaseAfter(t, s, issue, time.Minute)
	for range 4 {
		releaseAfter(t, s, issue, 59*time.Second)
		assertCapReady(t, s, issue, true)
	}
	claim := capClaim(t, s, issue, "worker")
	got, err := s.UpdateIssue(ctx, issue.ID, core.UpdateIssueRequest{
		Actor: "worker", ExpectedVersion: claim.Version, Title: "Released", ReleaseLease: true,
		LeaseToken: claim.LeaseToken, LeaseGeneration: claim.LeaseGeneration,
	})
	if err != nil || got.Status != "blocked" || got.Version != claim.Version+1 {
		t.Fatalf("update and release = %+v err=%v", got, err)
	}
	block := getCapIssue(t, s, issue.ID).DispatchBlock
	if block == nil || block.Reason != "fast_churn" || block.Attempts != 5 || block.MaxAttempts != 5 {
		t.Fatalf("fast churn block = %+v", block)
	}
	reset, err := s.OperatorResetAttempts(ctx, issue.ID, core.OperatorResetAttemptsRequest{
		Actor: "owner", Reason: "reviewed", ExpectedVersion: got.Version,
	})
	if err != nil || reset.Status != "open" || reset.DispatchBlock != nil {
		t.Fatalf("reset = %+v err=%v", reset, err)
	}
	state, err := issueAttemptCapState(ctx, s.db, issue.ID, time.Now().UTC().Format(time.RFC3339))
	if err != nil || len(state.failures) != 0 || len(state.fastReleases) != 0 {
		t.Fatalf("state after reset: %+v err=%v", state, err)
	}
	releaseAfter(t, s, issue, 0)
	assertCapReady(t, s, issue, true)
}

func TestFastChurnDisabled(t *testing.T) {
	s, issue := newAttemptCapIssue(t, "0")
	for range 6 {
		releaseAfter(t, s, issue, 0)
	}
	assertCapReady(t, s, issue, true)
}

func TestRetireExpiredLeasesBoundary(t *testing.T) {
	s, issue := newAttemptCapIssue(t, "1")
	ctx := t.Context()
	other := createDispatchIssue(t, s, "", "")
	active := capClaim(t, s, other, "active")
	claim, err := s.ClaimIssue(ctx, issue.ID, "worker-1", 30)
	if err != nil {
		t.Fatal(err)
	}
	expires, err := time.Parse(time.RFC3339, claim.ExpiresAt)
	if err != nil {
		t.Fatal(err)
	}
	for i, want := range []int{0, 1, 0} {
		when := expires
		if i == 0 {
			when = when.Add(-time.Second)
		}
		if n, err := s.RetireExpiredLeases(ctx, when); err != nil || n != want {
			t.Fatalf("sweep %d: retired=%d err=%v", i, n, err)
		}
	}
	got := getCapIssue(t, s, issue.ID)
	if got.Status != "blocked" || got.Version != claim.Version+1 || got.ClaimedAt != "" {
		t.Fatalf("retired issue = %+v", got)
	}
	assertCapAudit(t, s, issue, []string{"expired"}, []core.ClaimResponse{claim})
	if got := getCapIssue(t, s, other.ID); got.Status != "in_progress" || got.Version != active.Version {
		t.Fatalf("active issue changed: %+v", got)
	}
}

func TestLegacyHandoffCapRecoveryHint(t *testing.T) {
	s, issue := newAttemptCapIssue(t, "1")
	ctx := t.Context()
	capHandoffWithReason(t, s, issue, capClaim(t, s, issue, "worker"), "progress")
	// Reproduce a previous release's cap decision after a voluntary handoff.
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	block := &core.DispatchBlock{Reason: "attempt cap reached", Attempts: 1, MaxAttempts: 1}
	if err := applyAttemptCapInTx(ctx, tx, issue.ID, attemptCapState{}, block, time.Now().UTC().Format(time.RFC3339), 1); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	for _, limit := range []string{"1", "0"} {
		t.Setenv("DIBS_MAX_AUTO_ATTEMPTS", limit)
		capped := getCapIssue(t, s, issue.ID)
		if capped.Status != "blocked" || capped.DispatchBlock != nil {
			t.Fatal("expected historical cap only")
		}
		_, err := s.ClaimIssue(ctx, issue.ID, "worker", 3600)
		requireCoordinationErrorCode(t, err, core.ErrConflict)
		if !strings.Contains(err.Error(), "operator-reset-attempts") {
			t.Errorf("missing recovery hint: %v", err)
		}
	}
	reset, err := s.OperatorResetAttempts(ctx, issue.ID, core.OperatorResetAttemptsRequest{Actor: "owner", Reason: "reviewed legacy handoff", ExpectedVersion: core.LatestIssueVersion})
	if err != nil || reset.Status != "open" {
		t.Fatal("reset did not reopen", err)
	}
	capClaim(t, s, issue, "worker")
}
