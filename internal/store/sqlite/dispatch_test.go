package sqlite

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/abevz/dibs/internal/core"
)

func createDispatchIssue(t *testing.T, s *Store, repo, worktree string) core.Issue {
	t.Helper()
	scope := "project"
	if worktree != "" {
		scope = "worktree"
	} else if repo != "" {
		scope = "repository"
	}
	issue, err := s.CreateIssue(t.Context(), "demo", core.CreateIssueRequest{
		ScopeKind: scope, Repo: repo, Worktree: worktree, Title: "Dispatch candidate",
	})
	if err != nil {
		t.Fatal(err)
	}
	return issue
}

func assertDispatchState(t *testing.T, s *Store, issue core.Issue, control *core.ControlChange) {
	t.Helper()
	ctx := t.Context()
	wantSummary := ""
	if control != nil {
		wantSummary = core.FormatControlDispatchSummary(core.ControlSignal{
			Control: control.Action, Reason: control.Reason, Ref: &control.ControlRef,
		})
	}
	check := func(got core.Issue) {
		t.Helper()
		block := got.DispatchBlock
		if control == nil {
			if block != nil {
				t.Fatalf("unexpected block %+v", block)
			}
			return
		}
		if block == nil || block.Code != core.DispatchBlockOperatorControl || block.Summary != wantSummary ||
			block.Control == nil || block.Control.Ref == nil || *block.Control.Ref != control.ControlRef {
			t.Fatalf("dispatch block %+v, want %s at revision %d", block, wantSummary, control.Revision)
		}
	}
	got, lease, err := s.GetIssue(ctx, issue.ID)
	if err != nil || lease != nil || got.Version != issue.Version {
		t.Fatalf("suppressed claim changed issue: issue=%+v lease=%+v err=%v", got, lease, err)
	}
	check(got)
	list, err := s.ListIssues(ctx, core.IssueListParams{Status: "open"})
	if err != nil || len(list) != 1 || list[0].ID != issue.ID {
		t.Fatalf("open=%+v err=%v", list, err)
	}
	check(list[0])
	ready, err := s.ListReadyIssues(ctx, issue.ProjectID, "", nil)
	wantReady := 0
	if control == nil {
		wantReady = 1
	}
	if err != nil || len(ready) != wantReady || (wantReady == 1 && ready[0].ID != issue.ID) {
		t.Fatalf("ready=%+v err=%v, want %d", ready, err, wantReady)
	}
	if control != nil {
		_, err = s.ClaimIssueWithOperation(ctx, issue.ID, core.ClaimRequest{Holder: "worker", TTLSeconds: 30})
		requireCoordinationErrorCode(t, err, core.ErrControlRestricted)
		if !strings.Contains(err.Error(), wantSummary) {
			t.Fatalf("claim error %v omits %q", err, wantSummary)
		}
	}
}

func TestDispatchSuppressionByScopeAndAction(t *testing.T) {
	for _, kind := range []string{"issue", "worktree", "repo", "global"} {
		for _, action := range []string{core.ControlPause, core.ControlStop} {
			t.Run(kind+"/"+action, func(t *testing.T) {
				s, _, _, repo, wt, _ := controlFixture(t)
				issue := createDispatchIssue(t, s, repo, wt.ID)
				target := map[string]string{"issue": issue.ShortID, "worktree": wt.ID, "repo": repo}[kind]
				control := applyControl(t, s, kind, target, action)
				assertDispatchState(t, s, issue, &control)
				applyControl(t, s, kind, target, core.ControlResume)
				assertDispatchState(t, s, issue, nil)
				if _, err := s.ClaimIssue(t.Context(), issue.ID, "worker", 30); err != nil {
					t.Fatal(err)
				}
			})
		}
	}
}

func TestDispatchPrecedenceAndRepositoryInheritance(t *testing.T) {
	s, _, _, repo, wt, _ := controlFixture(t)
	issue := createDispatchIssue(t, s, "", wt.ID)
	if issue.RepositoryID != "" || issue.WorktreeID != wt.ID {
		t.Fatalf("expected worktree without explicit repo, got %+v", issue)
	}
	applyControl(t, s, "global", "", core.ControlPause)
	repoPause := applyControl(t, s, "repo", repo, core.ControlPause)
	assertDispatchState(t, s, issue, &repoPause)
	worktree := applyControl(t, s, "worktree", wt.ID, core.ControlPause)
	assertDispatchState(t, s, issue, &worktree)
	issuePause := applyControl(t, s, "issue", issue.ID, core.ControlPause)
	assertDispatchState(t, s, issue, &issuePause)
	stop := applyControl(t, s, "global", "", core.ControlStop)
	assertDispatchState(t, s, issue, &stop)
	global := applyControl(t, s, "global", "", core.ControlPause)
	assertDispatchState(t, s, issue, &issuePause)
	applyControl(t, s, "issue", issue.ID, core.ControlResume)
	assertDispatchState(t, s, issue, &worktree)
	applyControl(t, s, "worktree", wt.ID, core.ControlResume)
	assertDispatchState(t, s, issue, &repoPause)
	applyControl(t, s, "repo", repo, core.ControlResume)
	assertDispatchState(t, s, issue, &global)
}

func TestDispatchChecksActualCheckout(t *testing.T) {
	for _, kind := range []string{"worktree", "repo"} {
		for _, action := range []string{core.ControlPause, core.ControlStop} {
			t.Run(kind+"/"+action, func(t *testing.T) {
				s, _, _, repo, wt, _ := controlFixture(t)
				issue := createDispatchIssue(t, s, "", "")
				target := map[string]string{"worktree": wt.ID, "repo": repo}[kind]
				applyControl(t, s, kind, target, action)
				req := core.ClaimRequest{Holder: "worker", TTLSeconds: 30, WorktreePath: wt.AbsolutePath}
				_, err := s.ClaimIssueWithOperation(t.Context(), issue.ID, req)
				requireCoordinationErrorCode(t, err, core.ErrControlRestricted)
				req.WorktreePath = "relative"
				_, err = s.ClaimIssueWithOperation(t.Context(), issue.ID, req)
				requireCoordinationErrorCode(t, err, core.ErrValidationFailed)
				req.WorktreePath = t.TempDir()
				if _, err := s.ClaimIssueWithOperation(t.Context(), issue.ID, req); err != nil {
					t.Fatal(err)
				}
			})
		}
	}
}

func TestDispatchRejectsAmbiguousCheckout(t *testing.T) {
	s, _, _, _, wt, _ := controlFixture(t)
	ctx := t.Context()
	repo, _, err := s.CreateRepo(ctx, "demo", core.CreateRepoRequest{
		Project: "demo", LogicalName: "second-repo", CanonicalGitDir: filepath.Join(t.TempDir(), ".git"),
	})
	if err != nil {
		t.Fatal(err)
	}
	alias := filepath.Join(t.TempDir(), "alias")
	if err := os.Symlink(wt.AbsolutePath, alias); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.UpsertWorktree(ctx, repo.ID, core.CreateWorktreeRequest{
		Repo: repo.ID, AbsolutePath: alias, Branch: "duplicate",
	}); err != nil {
		t.Fatal(err)
	}
	issue := createDispatchIssue(t, s, "", "")
	_, err = s.ClaimIssueWithOperation(ctx, issue.ID, core.ClaimRequest{
		Holder: "worker", TTLSeconds: 30, WorktreePath: wt.AbsolutePath,
	})
	requireCoordinationErrorCode(t, err, core.ErrValidationFailed)
	if !strings.Contains(err.Error(), "ambiguous worktree path") {
		t.Fatal(err)
	}
}

func TestDispatchOverrideIsAuditedAndBoundToReplay(t *testing.T) {
	s, _, _, _, wt, _ := controlFixture(t)
	ctx := t.Context()
	issue := createDispatchIssue(t, s, "", "")
	applyControl(t, s, "issue", issue.ID, core.ControlStop)
	for _, req := range []core.ClaimRequest{
		{Holder: "owner", TTLSeconds: 30, OperatorOverride: true},
		{Holder: "owner", TTLSeconds: 30, OperatorOverride: true, OverrideReason: "  "},
		{Holder: "owner", TTLSeconds: 30, OverrideReason: "inspect"},
	} {
		_, err := s.ClaimIssueWithOperation(ctx, issue.ID, req)
		requireCoordinationErrorCode(t, err, core.ErrValidationFailed)
	}
	req := core.ClaimRequest{Holder: "owner", TTLSeconds: 30, OperationID: "override-claim-operation",
		OperatorOverride: true, OverrideReason: "inspect", WorktreePath: wt.AbsolutePath}
	claim, err := s.ClaimIssueWithOperation(ctx, issue.ID, req)
	if err != nil {
		t.Fatal(err)
	}
	replay, err := s.ClaimIssueWithOperation(ctx, issue.ID, req)
	if err != nil || replay.LeaseToken != claim.LeaseToken {
		t.Fatalf("claim replay=%+v err=%v", replay, err)
	}
	different := req
	different.OverrideReason = "different reason"
	_, err = s.ClaimIssueWithOperation(ctx, issue.ID, different)
	requireCoordinationErrorCode(t, err, core.ErrIdempotencyConflict)
	different = req
	different.WorktreePath = ""
	_, err = s.ClaimIssueWithOperation(ctx, issue.ID, different)
	requireCoordinationErrorCode(t, err, core.ErrIdempotencyConflict)

	events, err := s.ListEvents(ctx, issue.ID)
	if err != nil {
		t.Fatal(err)
	}
	var claims int
	for _, event := range events {
		if event.EventType == "issue_claimed" {
			claims++
			var payload map[string]any
			if err := json.Unmarshal([]byte(event.PayloadJSON), &payload); err != nil ||
				payload["operator_override"] != true || payload["override_reason"] != req.OverrideReason {
				t.Fatalf("claim payload=%v err=%v", payload, err)
			}
		}
	}
	if claims != 1 {
		t.Fatalf("claim events=%d, want 1", claims)
	}
}

func TestDispatchControlEventsAreDurableAndReplaySafe(t *testing.T) {
	s, issue, _, repo, wt, _ := controlFixture(t)
	ctx := t.Context()
	for _, target := range []core.ControlTarget{
		{Kind: "issue", ID: issue.ID}, {Kind: "global"}, {Kind: "repo", ID: repo}, {Kind: "worktree", ID: wt.ID},
	} {
		t.Run(target.Kind, func(t *testing.T) {
			before, err := s.ListRecentEvents(ctx, 1)
			if err != nil {
				t.Fatal(err)
			}
			req := core.ControlChangeRequest{ControlTarget: target, Action: core.ControlPause, Actor: "audit-owner",
				Reason: "operator_review", OperationID: "control-event-" + target.Kind}
			changed, err := s.ChangeControl(ctx, req)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := s.ChangeControl(ctx, req); err != nil {
				t.Fatal(err)
			}
			page, err := s.ListGlobalEvents(ctx, before.NextSince, 10)
			if err != nil || len(page.Events) != 1 {
				t.Fatalf("page=%+v err=%v", page, err)
			}
			recent, err := s.ListRecentEvents(ctx, 1)
			if err != nil || len(recent.Events) != 1 || recent.Events[0].ID != page.Events[0].ID {
				t.Fatalf("recent=%+v err=%v", recent, err)
			}
			event := page.Events[0]
			wantIssueID := ""
			if target.Kind == "issue" {
				wantIssueID = issue.ID
			}
			var payload map[string]any
			err = json.Unmarshal([]byte(event.PayloadJSON), &payload)
			if err != nil || event.EventType != "control_changed" || event.IssueID != wantIssueID || event.Actor != req.Actor ||
				payload["target_kind"] != target.Kind || payload["target_id"] != target.ID || payload["action"] != req.Action ||
				payload["reason"] != req.Reason || payload["set_by"] != changed.SetBy || payload["revision"] != float64(changed.Revision) {
				t.Fatalf("event=%+v payload=%v err=%v", event, payload, err)
			}
		})
	}
}

func TestDispatchAskOwnerAndTerminalIssues(t *testing.T) {
	s, issue, claim, _, _, _ := controlFixture(t)
	ctx := t.Context()
	if _, err := s.CloseIssue(ctx, issue.ID, core.CloseIssueRequest{
		LeaseToken: claim.LeaseToken, LeaseGeneration: claim.LeaseGeneration,
		Resolution: "done", ExpectedVersion: claim.Version,
	}); err != nil {
		t.Fatal(err)
	}
	candidate := createDispatchIssue(t, s, "", "")
	// ask_owner is reserved in the operator API but can exist in control state.
	if _, err := s.db.ExecContext(ctx, `INSERT INTO control_changes(target_kind,target_id,action,reason,actor,set_at)
		VALUES('global','','ask_owner','operator_requested','owner','2026-12-01T00:00:00Z')`); err != nil {
		t.Fatal(err)
	}
	done, _, err := s.GetIssue(ctx, issue.ID)
	if err != nil || done.DispatchBlock != nil {
		t.Fatalf("terminal issue=%+v err=%v", done, err)
	}
	open, _, err := s.GetIssue(ctx, candidate.ID)
	if err != nil || open.DispatchBlock == nil ||
		open.DispatchBlock.Summary != "owner attention requested by operator (global, operator_requested)" {
		t.Fatalf("open issue=%+v err=%v", open, err)
	}
	_, err = s.ClaimIssue(ctx, candidate.ID, "worker", 30)
	requireCoordinationErrorCode(t, err, core.ErrControlRestricted)
}
