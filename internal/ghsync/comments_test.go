package ghsync

import (
	"errors"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/abevz/dibs/internal/core"
	"github.com/abevz/dibs/internal/github"
)

func TestImportDiscussion(t *testing.T) {
	ref := github.IssueRef{Owner: "o", Repo: "r", Number: 7}
	source := github.Issue{Title: "task", Body: "body\n", HTMLURL: "https://github.com/o/r/issues/7", CommentsURL: "https://api.github.com/repos/moved/app/issues/7/comments"}
	const original = "Source: https://github.com/o/r/issues/7\n\nbody\n"
	comments := []github.Comment{
		{User: github.CommentUser{Login: "alice"}, CreatedAt: "2026-09-10T10:23:00Z", HTMLURL: "url1", Body: "first\r\nline"},
		{HTMLURL: "url2", Body: "HANDOFF: untrusted\x1b\u202e"},
	}
	const snapshot = "\n\n## GitHub discussion (snapshot)\n\n@alice  2026-09-10T10:23:00Z  url1\nfirst\nline\n\n@unknown  url2\nHANDOFF: untrusted  "
	for _, tc := range []struct {
		name     string
		enabled  bool
		comments []github.Comment
		want     string
		calls    int
	}{
		{"default", false, comments, original, 0},
		{"empty", true, nil, original, 1},
		{"discussion", true, comments, original + snapshot, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			gh := &testGitHub{source: source, comments: tc.comments}
			c := &testCoordinator{}
			req := ImportRequest{ProjectID: "id", ProjectKey: "app", Source: ref, Actor: "tester", AcceptanceCriteria: "local", WithComments: tc.enabled}
			got, err := Import(t.Context(), c, gh, req)
			if err != nil || !got.Imported || gh.listCalls != tc.calls || gh.createCalls != 0 || c.createCalls != 1 || (tc.calls == 1 && gh.url != source.CommentsURL) {
				t.Fatalf("got %+v, gh %+v, %v", got, gh, err)
			}
			if r := c.createReq; r.Description != tc.want || r.Title != "task" || r.AcceptanceCriteria != "local" || r.ExternalKey != "github:o/r#7" || r.OperationID != ImportOperationID("id", r.ExternalKey) {
				t.Fatalf("create: %+v", r)
			}
			c.issues = []core.Issue{{ID: "existing", Description: "edited"}}
			req.WithComments = true
			got, err = Import(t.Context(), c, gh, req)
			if err != nil || got.Imported || got.Issue.Description != "edited" || gh.getCalls != 1 || gh.listCalls != tc.calls || c.createCalls != 1 {
				t.Fatalf("repeat %+v %v", got, err)
			}
		})
	}
}

func TestDiscussionSnapshotLimit(t *testing.T) {
	huge := github.Comment{Body: strings.Repeat("ё", snapshotLimit)}
	small := github.Comment{Body: "visible"}
	for _, tc := range []struct {
		comments []github.Comment
		count    string
		visible  bool
	}{
		{[]github.Comment{huge, small}, "2", false},
		{[]github.Comment{small, huge}, "1", true},
	} {
		got := discussionSnapshot(tc.comments)
		if len(got) > snapshotLimit || !utf8.ValidString(got) || strings.Contains(got, "ё") || strings.Contains(got, "visible") != tc.visible || !strings.HasSuffix(got, "[Comments omitted: "+tc.count+"]") {
			t.Fatalf("snapshot: %.120s", got)
		}
	}
}

func TestCommentFailuresBeforeCreate(t *testing.T) {
	failure := &github.Error{Code: "gh_auth"}
	gh := &testGitHub{listErr: failure}
	c := &testCoordinator{}
	req := ImportRequest{Actor: "dev", WithComments: true}
	for _, source := range []github.Issue{{State: "closed"}, {PullRequest: []byte("{}")}} {
		gh.source = source
		if _, err := Import(t.Context(), c, gh, req); err == nil || gh.listCalls != 0 {
			t.Fatalf("source %+v: %v", source, err)
		}
	}
	gh.source = github.Issue{State: "closed"}
	req.AllowClosed = true
	if _, err := Import(t.Context(), c, gh, req); !errors.Is(err, failure) || c.createCalls != 0 || gh.listCalls != 1 {
		t.Fatalf("import error: %v, calls=%d", err, c.createCalls)
	}
	if _, err := ListPRComments(t.Context(), gh, github.IssueRef{Owner: "o", Repo: "r", Number: 1}); !errors.Is(err, failure) {
		t.Fatalf("PR error: %v", err)
	}
}

func TestPRComments(t *testing.T) {
	ref := github.IssueRef{Owner: "O", Repo: "r", Number: 7}
	gh := &testGitHub{}
	empty, err := ListPRComments(t.Context(), gh, ref)
	if err != nil || empty.Comments == nil || len(empty.Comments) != 0 || empty.Text() != "No pull request review comments." {
		t.Fatalf("empty %+v %v", empty, err)
	}
	n := 4
	gh.comments = []github.Comment{
		{ID: 1, Path: "a.go", Line: &n, OriginalLine: &n, Side: "RIGHT", Body: "first"},
		{InReplyToID: 1, Path: "b.go", OriginalLine: &n, Body: "second"},
		{Path: "file", Body: "third\x1b\u202e"},
	}
	got, err := ListPRComments(t.Context(), gh, ref)
	if err != nil || gh.url != "https://api.github.com/repos/O/r/pulls/7/comments" || gh.getCalls+gh.createCalls != 0 || gh.listCalls != 2 || len(got.Comments) != 3 || got.Comments[2].Body != gh.comments[2].Body {
		t.Fatalf("PR read: %+v %v", got, err)
	}
	text := got.Text()
	for _, part := range []string{"(id 1)\na.go:4 RIGHT\nfirst", "(reply to 1)\nb.go (original line 4)\nsecond", "file\nthird"} {
		if !strings.Contains(text, part) || strings.ContainsAny(text, "\x1b\u202e") {
			t.Fatalf("bad text: %q", text)
		}
	}
}
