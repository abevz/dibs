package doctor

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/abevz/dibs/internal/core"
)

type fixtureCoordinatorState struct {
	repos      []core.Repository
	worktrees  []core.Worktree
	issuePages [][]core.Issue
	issueCalls []core.IssueListParams
	listCalls  int
}

func (f *fixtureCoordinatorState) ListRepos(context.Context, string) ([]core.Repository, error) {
	f.listCalls++
	return f.repos, nil
}

func (f *fixtureCoordinatorState) ListWorktrees(context.Context, string) ([]core.Worktree, error) {
	f.listCalls++
	return f.worktrees, nil
}

func (f *fixtureCoordinatorState) ListIssuesWithFilters(_ context.Context, req core.IssueListParams) ([]core.Issue, error) {
	i := len(f.issueCalls)
	f.issueCalls = append(f.issueCalls, req)
	if i >= len(f.issuePages) {
		return nil, nil
	}
	return f.issuePages[i], nil
}

func TestEvaluateRegisteredWorktrees(t *testing.T) {
	dir := t.TempDir()
	f := &fixtureCoordinatorState{repos: []core.Repository{{ID: "one", LogicalName: "app"}, {ID: "two", LogicalName: "tools"}}}
	if got := EvaluateRegisteredWorktrees(t.Context(), f, true, os.Stat); got.Status != "ok" || got.Message != "No registered worktrees" {
		t.Fatalf("empty worktrees = %+v", got)
	}
	f.worktrees = append(f.worktrees, core.Worktree{RepositoryID: "one", AbsolutePath: dir})
	if got := EvaluateRegisteredWorktrees(t.Context(), f, true, os.Stat); got.Status != "ok" || got.Message != "All 1 registered worktrees exist on disk" {
		t.Fatalf("present worktree = %+v", got)
	}
	notDir := filepath.Join(dir, "regular-file")
	if err := os.WriteFile(notDir, nil, 0600); err != nil {
		t.Fatal(err)
	}
	for i := 6; i > 0; i-- {
		f.worktrees = append(f.worktrees, core.Worktree{RepositoryID: "one", AbsolutePath: filepath.Join(dir, fmt.Sprintf("missing-%d", i))})
	}
	f.worktrees = append(f.worktrees, core.Worktree{RepositoryID: "two", AbsolutePath: notDir})
	got := EvaluateRegisteredWorktrees(t.Context(), f, true, os.Stat)
	var want []string
	for i := 1; i <= 6; i++ {
		want = append(want, "app:"+filepath.Join(dir, fmt.Sprintf("missing-%d", i)))
	}
	want = append(want, "tools:"+notDir)
	if got.Status != "WARN" || !reflect.DeepEqual(got.Details["missing"], want) ||
		!strings.Contains(got.Message, "+2 more") || strings.Contains(got.Message, "missing-6") ||
		!strings.Contains(got.Hint, "dibs worktree prune --repo app; dibs worktree prune --repo tools") {
		t.Fatalf("worktrees = %+v", got)
	}
}

func TestWorktreePruneHintUsesUnambiguousCLIReference(t *testing.T) {
	f := &fixtureCoordinatorState{repos: []core.Repository{
		{ID: "flag-id", LogicalName: "--help"},
		{ID: "query-id", LogicalName: "repo+tools"},
		{ID: "shell-id", LogicalName: "~root"},
		{ID: "collision-id", LogicalName: "shell-id"},
		{ID: "duplicate-one", LogicalName: "app"},
		{ID: "duplicate-two", LogicalName: "app"},
	}}
	for _, repo := range f.repos {
		f.worktrees = append(f.worktrees, core.Worktree{RepositoryID: repo.ID, AbsolutePath: filepath.Join(t.TempDir(), "missing")})
	}
	got := EvaluateRegisteredWorktrees(t.Context(), f, true, os.Stat)
	for _, repo := range f.repos {
		if !strings.Contains(got.Hint, "dibs worktree prune --repo "+repo.ID) {
			t.Errorf("missing unambiguous prune command for %q: %+v", repo.LogicalName, got)
		}
	}
}

func TestDoctorCoordinatorChecksWithoutDaemon(t *testing.T) {
	f := &fixtureCoordinatorState{}
	w := EvaluateRegisteredWorktrees(t.Context(), f, false, os.Stat)
	l := EvaluateStaleLeases(t.Context(), f, false, time.Time{})
	if w.Name != "Registered worktrees" || w.Status != "WARN" || w.Message != "Daemon unreachable; could not check registered worktrees" ||
		l.Name != "Stale leases" || l.Status != "WARN" || l.Message != "Daemon unreachable; could not check stale in_progress issues" {
		t.Fatalf("worktrees = %+v; leases = %+v", w, l)
	}
	if f.listCalls != 0 || len(f.issueCalls) != 0 {
		t.Fatal("unreachable daemon should not be queried")
	}
}

func TestEvaluateStaleLeasesPaginatesAndFilters(t *testing.T) {
	now := time.Date(2026, 12, 8, 13, 30, 0, 0, time.UTC)
	live := core.Issue{Status: "in_progress", ShortID: "live-1", Holder: "active", LeaseExpiresAt: now.Add(time.Minute).Format(time.RFC3339)}
	first := make([]core.Issue, 1000)
	for i := range first {
		first[i] = live
	}
	first[999] = core.Issue{Status: "in_progress", ShortID: "demo-3", Holder: "expired", LeaseExpiresAt: now.Format(time.RFC3339)}
	f := &fixtureCoordinatorState{issuePages: [][]core.Issue{first, {
		{Status: "in_progress", ShortID: "afc-12", LeaseExpiresAt: live.LeaseExpiresAt},
		{Status: "in_progress", ShortID: "bad-1", Holder: "worker", LeaseExpiresAt: "invalid"},
		{Status: "in_progress", ShortID: "missing-1", Holder: "worker"},
		{Status: "blocked", ShortID: "blocked-1", Holder: "old", LeaseExpiresAt: now.Add(-time.Hour).Format(time.RFC3339)},
		live,
	}}}
	got := EvaluateStaleLeases(t.Context(), f, true, now)
	want := []string{"afc-12", "bad-1", "demo-3", "missing-1"}
	if got.Status != "WARN" || !reflect.DeepEqual(got.Details["issues"], want) ||
		!strings.Contains(got.Message, "4 stale in_progress issue(s) with no active lease: afc-12, bad-1, demo-3, missing-1") ||
		!strings.Contains(got.Hint, "dibs-op issue operator-release <id> --expected-version latest --reason <why>") {
		t.Fatalf("leases = %+v", got)
	}
	if wantCalls := []core.IssueListParams{{Status: "in_progress", Limit: 1000}, {Status: "in_progress", Limit: 1000, Offset: 1000}}; !reflect.DeepEqual(f.issueCalls, wantCalls) {
		t.Fatalf("requests = %+v", f.issueCalls)
	}
	f = &fixtureCoordinatorState{issuePages: [][]core.Issue{{live}}}
	if got := EvaluateStaleLeases(t.Context(), f, true, now); got.Status != "ok" || got.Message != "No stale in_progress issues without an active lease" {
		t.Fatalf("live leases = %+v", got)
	}
}
