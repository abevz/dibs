package main

import (
	"errors"
	"io"
	"strings"
	"testing"

	"github.com/abevz/dibs/internal/core"
)

func TestReadIssueForm(t *testing.T) {
	projects := []core.Project{{ID: "a", Key: "demo"}, {ID: "b", Key: "other"}}
	repos := []core.Repository{{ID: "wrong", ProjectID: "b", LogicalName: "api"}, {ID: "right", ProjectID: "a", LogicalName: "api"}}
	trees := []core.Worktree{{ID: "one", RepositoryID: "wrong", Branch: "wrong-branch"}, {ID: "two", RepositoryID: "right", Branch: "topic"}}
	input := strings.Join([]string{
		"  ", "Fix tests", "9", "1", "3", "2", "", "alice", "", "",
		"First", "Second", ".", "Expected", ".", "ext", "bob", "demo-1,demo-2", "demo-3", "spec.md", "Yes", "",
	}, "\n")
	var prompts strings.Builder
	form := readIssueForm(strings.NewReader(input), &prompts, "", projects, repos, trees)
	req := form.req
	if form.err != nil || !form.confirm || req.Project != "demo" ||
		req.ScopeKind != "worktree" || req.Repo != "api" || req.Worktree != "two" || strings.Contains(prompts.String(), "wrong-branch") {
		t.Fatalf("scope: %+v, prompts %s", form, prompts.String())
	}
	if req.Title != "Fix tests" || req.IssueType != "bug" || req.Priority != 3 || req.Actor != "alice" ||
		req.Description != "First\nSecond" || req.AcceptanceCriteria != "Expected" || req.ExternalKey != "ext" ||
		form.assignee != "bob" || form.blockedBy != "demo-1,demo-2" || form.parent != "demo-3" || form.artifact != "spec.md" {
		t.Fatalf("fields: %+v", form)
	}
}

func TestIssueFormConfirmation(t *testing.T) {
	for _, tt := range []struct {
		answer  string
		confirm bool
		err     error
	}{
		{"", false, io.EOF},
		{"yes", false, io.EOF},
		{"\n", false, nil},
		{"no\n", false, nil},
		{"y\n", true, nil},
		{"yes\n", true, nil},
	} {
		input := "Test\n\n\n\n\n.\n.\n\n\n\n\n\n" + tt.answer
		form := readIssueForm(strings.NewReader(input), io.Discard, "owner", []core.Project{{Key: "demo"}}, nil, nil)
		if form.confirm != tt.confirm || !errors.Is(form.err, tt.err) {
			t.Errorf("answer %q: %+v", tt.answer, form)
		}
	}
}
