package github

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestParseIssueRef(t *testing.T) {
	tests := []struct {
		input, key string
	}{
		{"Acme/App#42", "github:acme/app#42"},
		{"https://github.com/Acme/App/issues/42?foo=bar#comment", "github:acme/app#42"},
		{"https://github.com/Acme/App/issues/42/?foo=bar#comment", "github:acme/app#42"},
	}
	for _, tc := range tests {
		t.Run(tc.input, func(t *testing.T) {
			ref, err := ParseIssueRef(tc.input)
			if err != nil || ref.ExternalKey() != tc.key {
				t.Fatalf("ParseIssueRef(%q) = %v, %v", tc.input, ref, err)
			}
		})
	}
	for _, input := range []string{"https://github.com/o/r/pull/1", "https://evil.example/o/r/issues/1", "o/r#0", "o/r#no", "o/r#1/extra", "https://github.com/o/r/issues/1/extra", "https://github.com/o/r/issues/1//", "https://github.com/o/r/issues%2f1", "o/#1", "o/r#99999999999999999999"} {
		t.Run("invalid "+input, func(t *testing.T) {
			if _, err := ParseIssueRef(input); err == nil {
				t.Fatalf("accepted %q", input)
			}
		})
	}
}

func TestCLIWithFakeGH(t *testing.T) {
	dir := t.TempDir()
	script := `#!/bin/sh
case "$*" in
  'api repos/o/r/issues/7') printf '%s' '{"title":"T","body":"B","state":"open","html_url":"https://github.com/o/r/issues/7","comments_url":"https://api.github.com/repos/new/repo/issues/7/comments"}' ;;
  'api repos/new/repo/issues/7/comments --paginate --slurp') printf '%s' '[[{"body":"one"}],[{"body":"two"}]]' ;;
  'api repos/new/repo/issues/7/comments --method POST --input -') /bin/cat ;;
  *) echo 'unexpected arguments' >&2; exit 1 ;;
esac
`
	if err := os.WriteFile(filepath.Join(dir, "gh"), []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
	ref := IssueRef{"o", "r", 7}
	client := CLI{}
	issue, err := client.GetIssue(context.Background(), ref)
	if err != nil || issue.Title != "T" {
		t.Fatalf("GetIssue = %+v, %v", issue, err)
	}
	comments, err := client.ListComments(context.Background(), issue.CommentsURL)
	if err != nil || len(comments) != 2 || comments[1].Body != "two" {
		t.Fatalf("ListComments = %+v, %v", comments, err)
	}
	comment, err := client.CreateComment(context.Background(), issue.CommentsURL, "a secret-looking string")
	if err != nil || !strings.Contains(comment.Body, "a secret-looking string") {
		t.Fatalf("CreateComment = %+v, %v", comment, err)
	}
}

func TestCommentsEndpointRejectsUntrustedURL(t *testing.T) {
	for _, raw := range []string{"", "https://evil.test/repos/o/r/issues/1/comments", "https://api.github.com.evil.test/repos/o/r/issues/1/comments", "https://api.github.com@evil.test/repos/o/r/issues/1/comments", "https://api.github.com/repos/o/r/issues/1/comments?token=x"} {
		if _, err := commentsEndpoint(raw); err == nil {
			t.Fatalf("accepted %q", raw)
		}
	}
}

func TestClassifyError(t *testing.T) {
	tests := []struct{ message, code string }{
		{"HTTP 404 Not Found", "not_found"},
		{"Bad credentials", "gh_auth"},
		{"API rate limit exceeded", "rate_limited"},
		{"connection refused", "github"},
	}
	for _, tc := range tests {
		err := classifyError(errors.New(tc.message), nil)
		var ghErr *Error
		if !errors.As(err, &ghErr) || ghErr.Code != tc.code {
			t.Fatalf("classify %q = %v", tc.message, err)
		}
	}
}

func TestCLIErrorsWithFakeGH(t *testing.T) {
	for _, tc := range []struct{ name, stderr, code string }{
		{"auth", "gh: Bad credentials", "gh_auth"},
		{"private or missing", "gh: Not Found (HTTP 404)", "not_found"},
		{"rate limit", "gh: API rate limit exceeded", "rate_limited"},
		{"other", "gh: connection refused", "github"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			script := "#!/bin/sh\necho '" + tc.stderr + "' >&2\nexit 1\n"
			if err := os.WriteFile(filepath.Join(dir, "gh"), []byte(script), 0o700); err != nil {
				t.Fatal(err)
			}
			t.Setenv("PATH", dir)
			_, err := (CLI{}).GetIssue(context.Background(), IssueRef{"o", "r", 1})
			var ghErr *Error
			if !errors.As(err, &ghErr) || ghErr.Code != tc.code || !strings.Contains(ghErr.Message(), tc.stderr) {
				t.Fatalf("GetIssue error = %v, want %s", err, tc.code)
			}
		})
	}
	t.Run("missing gh", func(t *testing.T) {
		t.Setenv("PATH", t.TempDir())
		_, err := (CLI{}).GetIssue(context.Background(), IssueRef{"o", "r", 1})
		var ghErr *Error
		if !errors.As(err, &ghErr) || ghErr.Code != "gh_missing" {
			t.Fatalf("GetIssue error = %v", err)
		}
	})
	t.Run("timeout", func(t *testing.T) {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "gh"), []byte("#!/bin/sh\n/bin/sleep 5\n"), 0o700); err != nil {
			t.Fatal(err)
		}
		t.Setenv("PATH", dir)
		ctx, cancel := context.WithTimeout(context.Background(), time.Millisecond)
		defer cancel()
		_, err := (CLI{}).GetIssue(ctx, IssueRef{"o", "r", 1})
		var ghErr *Error
		if !errors.As(err, &ghErr) || ghErr.Code != "timeout" {
			t.Fatalf("GetIssue error = %v", err)
		}
	})
}

func TestShortStderr(t *testing.T) {
	got := shortStderr("  first line\nsecond   line  ")
	if got != "first line second line" {
		t.Fatalf("shortStderr = %q", got)
	}
	got = shortStderr(strings.Repeat("é", 300))
	if len([]rune(got)) != 241 || !strings.HasSuffix(got, "…") {
		t.Fatalf("long stderr not truncated at rune boundary: %q", got)
	}
}

func TestParsePullRef(t *testing.T) {
	for _, source := range []string{"Org/Repo#7", "https://github.com/Org/Repo/pull/7", "https://GITHUB.COM/Org/Repo/pull/7/?x=1#discussion_r42"} {
		if got, err := ParsePullRef(source); err != nil || got != (IssueRef{"Org", "Repo", 7}) {
			t.Errorf("parse %q = %+v, %v", source, got, err)
		}
	}
	for _, source := range []string{"", "Org/Repo#0", "o/..#7", "o/.#7", "o/r#9223372036854775808", "--help", "http://github.com/o/r/pull/7", "https://other.example/o/r/pull/7", "https://github.com:443/o/r/pull/7", "https://u@github.com/o/r/pull/7", "https://github.com/o/r/issues/7", "https://github.com/o/r/pull/7/files", "https://github.com/o/r/pull%2F7"} {
		if _, err := ParsePullRef(source); err == nil {
			t.Errorf("accepted %q", source)
		}
	}
}

func TestReviewCommentPages(t *testing.T) {
	dir := t.TempDir()
	const script = `#!/bin/sh
case "$*" in
 'api repos/o/r/pulls/7/comments --paginate --slurp')
 printf '%s' '[[{"id":12,"user":{"login":"dev"},"created_at":"2026-09-10T10:23:00Z","path":"a.go","line":3,"side":"RIGHT","commit_id":"abc","body":"first","html_url":"url"}],[{"id":13,"user":null,"line":null,"original_line":7,"original_commit_id":"old","in_reply_to_id":12,"body":"second"}]]' ;;
 'api repos/o/r/pulls/8/comments --paginate --slurp') echo invalid ;;
 *) echo 'gh: API rate limit exceeded' >&2; exit 1 ;;
esac
`
	if err := os.WriteFile(filepath.Join(dir, "gh"), []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
	list := func(n string) ([]Comment, error) {
		return (CLI{}).ListComments(t.Context(), "https://api.github.com/repos/o/r/pulls/"+n+"/comments")
	}
	got, err := list("7")
	if err != nil || len(got) != 2 {
		t.Fatalf("%+v %v", got, err)
	}
	a, b := got[0], got[1]
	if a.ID != 12 || a.User.Login != "dev" || a.Path != "a.go" || a.CreatedAt != "2026-09-10T10:23:00Z" || a.Body != "first" || a.HTMLURL != "url" || a.Line == nil || *a.Line != 3 || a.Side != "RIGHT" || a.CommitID != "abc" ||
		b.ID != 13 || b.User.Login != "" || b.Line != nil || b.OriginalLine == nil || *b.OriginalLine != 7 || b.OriginalCommitID != "old" || b.InReplyToID != 12 || b.Body != "second" {
		t.Fatalf("pages: %+v", got)
	}
	if _, err := list("8"); err == nil || !strings.Contains(err.Error(), "invalid comments response") {
		t.Fatalf("bad JSON: %v", err)
	}
	var ghErr *Error
	if _, err := list("9"); !errors.As(err, &ghErr) || ghErr.Code != "rate_limited" {
		t.Fatalf("rate limit: %v", err)
	}
	if _, err := (CLI{}).ListComments(t.Context(), "https://evil.example/repos/o/r/pulls/7/comments"); err == nil || !strings.Contains(err.Error(), "invalid comments_url") {
		t.Fatalf("host: %v", err)
	}
}
