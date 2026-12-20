package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/abevz/dibs/internal/core"
	"github.com/abevz/dibs/migrations"
)

func issueSearchDB(t *testing.T) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	db.SetMaxOpenConns(1)
	if _, err := db.ExecContext(t.Context(), "PRAGMA foreign_keys=ON"); err != nil {
		t.Fatal(err)
	}
	if err := Migrate(t.Context(), db, migrations.FS); err != nil {
		t.Fatal(err)
	}
	return db
}

func TestIssueSearchFieldsAndLiteralUnicode(t *testing.T) {
	st := NewStore(issueSearchDB(t))
	ctx := t.Context()
	if _, err := st.CreateProject(ctx, "needle", "Needle", ""); err != nil {
		t.Fatal(err)
	}
	i, err := st.CreateIssue(ctx, "needle", core.CreateIssueRequest{
		ScopeKind: "project", Title: "Needle", Tags: []string{"area/needle"},
		Description: "Needle Ärger %_", AcceptanceCriteria: "Needle",
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.ClaimIssue(ctx, i.ID, "needle", 3600); err != nil {
		t.Fatal(err)
	}
	if _, err := st.db.ExecContext(ctx, "UPDATE issues SET assignee = 'needle' WHERE id = ?", i.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := st.db.ExecContext(ctx, `INSERT INTO notes(id, issue_id, author, body, created_at)
		VALUES ('fixed-note', ?, 'tester', 'HANDOFF: Needle', '2026-07-03T19:35:00Z')`, i.ID); err != nil {
		t.Fatal(err)
	}
	check := func(term string, want ...core.IssueMatchField) {
		t.Helper()
		page, err := st.SearchIssues(ctx, core.IssueSearchParams{Query: term})
		if err != nil || page.NextCursor != "" {
			t.Fatalf("search %q = %+v, %v", term, page, err)
		}
		if len(want) == 0 && len(page.Matches) == 0 {
			return
		}
		if len(page.Matches) != 1 || page.Matches[0].IssueID != i.ID ||
			!slices.Equal(page.Matches[0].MatchedFields, want) {
			t.Fatalf("search %q = %+v, want %v", term, page, want)
		}
	}
	check("  nEEdLe ", core.IssueMatchID, core.IssueMatchTitle, core.IssueMatchAssignee, core.IssueMatchHolder,
		core.IssueMatchTag, core.IssueMatchDesc, core.IssueMatchAC, core.IssueMatchNote)
	check("äRgEr", core.IssueMatchDesc)
	check("%_", core.IssueMatchDesc)
	check("Need_e")
	check("HANDOFF:", core.IssueMatchNote)
	check("tester") // Authors are excluded.
	if _, err := st.db.ExecContext(ctx, "UPDATE leases SET expires_at = '2026-07-03T19:35:00Z'"); err != nil {
		t.Fatal(err)
	}
	check("needle", core.IssueMatchID, core.IssueMatchTitle, core.IssueMatchAssignee,
		core.IssueMatchTag, core.IssueMatchDesc, core.IssueMatchAC, core.IssueMatchNote)
}

func TestIssueSearchCandidateWindowsAndPlan(t *testing.T) {
	db := issueSearchDB(t)
	st := NewStore(db)
	ctx := t.Context()
	project, err := st.CreateProject(ctx, "demo", "Demo", "")
	if err != nil {
		t.Fatal(err)
	}
	// Match only on the third window and the final row.
	const issueCount = 601
	issueID := func(n int) string { return fmt.Sprintf("00000000-0000-4000-8000-%012x", n) }
	_, err = db.ExecContext(ctx, `
		WITH RECURSIVE fixture(n) AS (SELECT 1 UNION ALL SELECT n+1 FROM fixture WHERE n < ?)
		INSERT INTO issues(id, short_id, project_id, scope_kind, title, status, created_at, updated_at)
		SELECT printf('00000000-0000-4000-8000-%012x', n), printf('demo-%d', n), ?, 'project',
			CASE WHEN n IN (401, 599, ?) THEN 'term' ELSE 'other' END, 'open',
			'2026-07-03T19:35:00Z','2026-07-03T19:35:00Z' FROM fixture`, issueCount, project.ID, issueCount)
	if err != nil {
		t.Fatal(err)
	}
	plan, err := db.QueryContext(ctx, "EXPLAIN QUERY PLAN "+issueSearchSQL, issueID(200), 201, 200, "term", "2026-07-03T19:35:00Z")
	if err != nil {
		t.Fatal(err)
	}
	var lines []string
	for plan.Next() {
		var id, parent, unused int
		var line string
		if err := plan.Scan(&id, &parent, &unused, &line); err != nil {
			t.Fatal(err)
		}
		lines = append(lines, line)
	}
	if err := plan.Err(); err != nil {
		t.Fatal(err)
	}
	plan.Close()
	detail := strings.Join(lines, "\n")
	for _, step := range []string{"MATERIALIZE candidates", "MATERIALIZE examined",
		"SEARCH issues USING COVERING INDEX", "(id>?)", "SEARCH n USING INDEX idx_notes_issue_id",
		"SEARCH n USING INDEX idx_discussion_notes_issue_round"} {
		if !strings.Contains(detail, step) {
			t.Fatalf("missing %q in plan:\n%s", step, detail)
		}
	}
	t.Logf("bounded search plan:\n%s", detail)
	params := core.IssueSearchParams{Query: "term"}
	for _, want := range []struct {
		cursor string
		hits   []int
	}{
		{issueID(200), nil}, {issueID(400), nil}, {issueID(600), []int{401, 599}}, {"", []int{601}},
	} {
		page, err := st.SearchIssues(ctx, params)
		if err != nil || page.NextCursor != want.cursor || len(page.Matches) != len(want.hits) || page.Matches == nil {
			t.Fatalf("page after %q = %+v, %v, want %+v", params.After, page, err, want)
		}
		for i, hit := range page.Matches {
			if hit.IssueID != issueID(want.hits[i]) || !slices.Equal(hit.MatchedFields, []core.IssueMatchField{core.IssueMatchTitle}) {
				t.Fatalf("unexpected hit: %+v", hit)
			}
		}
		params.After = page.NextCursor
	}
	page, err := st.SearchIssues(ctx, core.IssueSearchParams{Query: "term", After: issueID(0), Limit: 1})
	if err != nil || page.NextCursor != issueID(1) || len(page.Matches) != 0 {
		t.Fatalf("absent cursor boundary: %+v, %v", page, err)
	}
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if page, err := st.SearchIssues(canceled, params); !errors.Is(err, context.Canceled) || page.Matches != nil {
		t.Fatalf("canceled search returned %+v, %v", page, err)
	}
}
